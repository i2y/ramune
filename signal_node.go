package ramune

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// Signals as Node.js has them: the handles of internalBinding('signal_wrap')
// (nodebinding/signal_wrap.js, a port of src/signal_wrap.cc), on which
// lib/internal/process/signal.js gives process its signal events; process's
// _kill (src/node_process_methods.cc); and what the process of a program
// does with a signal no script listens for (SignalExit in src/node.cc).
//
// A handle's watch is libuv's uv_signal_t: os/signal's Notify on a channel
// of the watch's own, whose signals a goroutine queues for the event loop,
// as libuv's signal handler writes them to the loop's pipe. A signal the
// handle stopped watching before the loop took it is dropped
// (uv__signal_event). A started handle that is ref'd keeps the event loop
// alive; process's handles are not (signal.js unrefs them).

// signalManager holds a Runtime's signal handles.
type signalManager struct {
	r        *Runtime
	mu       sync.Mutex
	watches  map[int]*signalWatch
	nextID   int
	events   []signalEvent
	onSignal *JSFunc
	closed   bool
}

// signalWatch is a handle: the signal it watches (0 for none), and the
// channel and goroutine of the watch.
type signalWatch struct {
	signum int
	refed  bool
	ch     chan os.Signal
	done   chan struct{}
}

type signalEvent struct{ id, signum int }

// The process's started handles by signal, in all its Runtimes: Node's
// handled_signals, which HasSignalJSHandler reads.
var handledSignals struct {
	mu    sync.Mutex
	count map[int]int
}

func addHandledSignal(signum int) {
	handledSignals.mu.Lock()
	if handledSignals.count == nil {
		handledSignals.count = map[int]int{}
	}
	handledSignals.count[signum]++
	handledSignals.mu.Unlock()
}

func removeHandledSignal(signum int) {
	handledSignals.mu.Lock()
	if handledSignals.count[signum]--; handledSignals.count[signum] <= 0 {
		delete(handledSignals.count, signum)
	}
	handledSignals.mu.Unlock()
}

// hasSignalJSHandler reports whether a script of the process watches
// signum (HasSignalJSHandler).
func hasSignalJSHandler(signum int) bool {
	handledSignals.mu.Lock()
	defer handledSignals.mu.Unlock()
	return handledSignals.count[signum] > 0
}

// installSignalsLocked registers __go_signal, the native of
// nodebinding/signal_wrap.js and of process.kill.
func (r *Runtime) installSignalsLocked() error {
	m := &signalManager{r: r, watches: map[int]*signalWatch{}}
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_signal", func(args []any) (any, error) {
		op, _ := goFuncArg(args, 0).(string)
		return m.call(op, args[1:])
	})
}

func (m *signalManager) call(op string, args []any) (any, error) {
	switch op {
	case "onSignal":
		// onSignal(fn): fn(id, signum) receives the handles' signals.
		fn, _ := goFuncArg(args, 0).(*JSFunc)
		m.mu.Lock()
		old := m.onSignal
		m.onSignal = fn
		m.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "mainThread":
		// Worker threads do not receive signals: Node listens for them on
		// the main thread only (lib/internal/bootstrap/switches/is_main_thread.js).
		return m.r.workerSelf == nil, nil
	case "open":
		// open() makes a handle (uv_signal_init): its number.
		m.mu.Lock()
		defer m.mu.Unlock()
		m.nextID++
		m.watches[m.nextID] = &signalWatch{refed: true}
		return float64(m.nextID), nil
	case "start":
		return float64(m.start(goFuncIntArg(args, 0), goFuncIntArg(args, 1))), nil
	case "stop":
		m.mu.Lock()
		if w := m.watches[goFuncIntArg(args, 0)]; w != nil {
			m.stopLocked(w)
		}
		m.mu.Unlock()
		return float64(0), nil
	case "ref":
		on, _ := goFuncArg(args, 1).(bool)
		m.mu.Lock()
		if w := m.watches[goFuncIntArg(args, 0)]; w != nil {
			w.refed = on
		}
		m.mu.Unlock()
		if on {
			m.r.Wake()
		}
		return nil, nil
	case "close":
		// close(id) is uv_close: the watch stops and the handle goes.
		m.mu.Lock()
		id := goFuncIntArg(args, 0)
		if w := m.watches[id]; w != nil {
			m.stopLocked(w)
			delete(m.watches, id)
		}
		m.mu.Unlock()
		return nil, nil
	case "kill":
		// kill(pid, sig) is process._kill: 0, or libuv's error.
		pid, sig := goFuncIntArg(args, 0), goFuncIntArg(args, 1)
		if err := m.r.checkKill(pid); err != nil {
			return nil, err
		}
		return float64(processKill(pid, sig)), nil
	}
	return nil, errors.New("signal: unknown operation " + op)
}

// start is uv_signal_start: 0, or libuv's error for a signal no handler can
// be installed for.
func (m *signalManager) start(id, signum int) int {
	if signum == 0 {
		return uvErrorCode(syscall.EINVAL)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.watches[id]
	if w == nil || m.closed {
		return uvErrorCode(syscall.EINVAL)
	}
	// A handle that watches signum already goes on watching it; one that
	// watches another signal stops watching that first.
	if w.signum == signum {
		return 0
	}
	if w.signum != 0 {
		m.stopLocked(w)
	}
	if err := signalStartError(signum); err != 0 {
		return err
	}
	w.signum = signum
	addHandledSignal(signum)
	if sig := notifySignal(signum); sig != nil {
		w.ch = make(chan os.Signal, 1)
		w.done = make(chan struct{})
		signal.Notify(w.ch, sig)
		go m.relay(id, signum, w.ch, w.done)
	}
	return 0
}

// relay queues the signals of a watch for the event loop.
func (m *signalManager) relay(id, signum int, ch chan os.Signal, done chan struct{}) {
	for {
		select {
		case <-ch:
			m.mu.Lock()
			if !m.closed {
				m.events = append(m.events, signalEvent{id, signum})
			}
			m.mu.Unlock()
			m.r.Wake()
		case <-done:
			return
		}
	}
}

// stopLocked is uv_signal_stop.
func (m *signalManager) stopLocked(w *signalWatch) {
	if w.signum == 0 {
		return
	}
	if w.ch != nil {
		signal.Stop(w.ch)
		close(w.done)
		w.ch, w.done = nil, nil
	}
	removeHandledSignal(w.signum)
	w.signum = 0
}

// ProcessEvents gives the handles their signals, in the order they came.
func (m *signalManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	events := m.events
	m.events = nil
	onSignal := m.onSignal
	m.mu.Unlock()
	for _, ev := range events {
		m.mu.Lock()
		w := m.watches[ev.id]
		current := w != nil && w.signum == ev.signum
		m.mu.Unlock()
		if current && onSignal != nil {
			_, _ = onSignal.callLocked(float64(ev.id), float64(ev.signum))
		}
	}
}

// HasActive: a started handle that is ref'd keeps the event loop alive, as
// an active libuv handle does.
func (m *signalManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.watches {
		if w.signum != 0 && w.refed {
			return true
		}
	}
	return false
}

// Close stops the Runtime's watches: the process stops catching the signals
// no other watch has.
func (m *signalManager) Close() {
	m.mu.Lock()
	m.closed = true
	for id, w := range m.watches {
		m.stopLocked(w)
		delete(m.watches, id)
	}
	m.events = nil
	onSignal := m.onSignal
	m.onSignal = nil
	m.mu.Unlock()
	if onSignal != nil {
		_ = onSignal.Close()
	}
}

// checkKill: a Runtime whose policy does not let scripts run every command
// may signal its own process only, as Deno's --allow-run guards Deno.kill.
func (r *Runtime) checkKill(pid int) error {
	p := r.perms
	if p == nil || (p.Run == PermGranted && len(p.RunCmds) == 0) || pid == os.Getpid() {
		return nil
	}
	return fmt.Errorf("PermissionDenied: run 'kill'. Use --allow-run to grant")
}

// processKill is process._kill (Kill in src/node_process_methods.cc):
// uv_kill(pid, sig). A signal that reaches this process when no script
// watches it most likely ends it, and Node runs the at-exit hooks of the
// environment first. Ramune has none; but where the program's process
// ends on that signal (armSignalExit), it ends here, as the signal ends
// Node's process before kill returns: Linux and macOS deliver a signal
// sent to the own process to its main thread, Node's JavaScript thread.
func processKill(pid, sig int) int {
	own := os.Getpid()
	if sig > 0 && (pid == 0 || pid == own || pid == -own) && !hasSignalJSHandler(sig) &&
		signalExitArmed(sig) && signalReachesSelf(pid) {
		if pid != own {
			if err := uvKill(pid, sig); err != 0 {
				return err
			}
		}
		signalExit(sig)
	}
	return uvKill(pid, sig)
}

// The signals the program's process ends on when no script watches them,
// while armSignalExit has them.
var signalExitState struct {
	mu    sync.Mutex
	armed map[int]bool
}

func signalExitArmed(signum int) bool {
	signalExitState.mu.Lock()
	defer signalExitState.mu.Unlock()
	return signalExitState.armed[signum]
}

// armSignalExit makes the process end as Node's does on a signal no script
// watches, until disarm is called: on SIGINT and SIGTERM, Node's SignalExit
// resets the standard streams (ResetStdio) and ends the process by the
// signal; on the other signals whose default action ends a process, which
// Go's runtime ignores or turns into a crash report, the process ends by
// the signal (Node leaves them at their default action). The ramune command
// arms it for the program it runs; an embedding program keeps its own way.
func armSignalExit() (disarm func()) {
	signums := signalExitSignals()
	if len(signums) == 0 {
		return func() {}
	}
	signalExitState.mu.Lock()
	signalExitState.armed = map[int]bool{}
	sigs := make([]os.Signal, len(signums))
	for i, s := range signums {
		signalExitState.armed[s] = true
		sigs[i] = syscall.Signal(s)
	}
	signalExitState.mu.Unlock()
	ch := make(chan os.Signal, len(sigs))
	done := make(chan struct{})
	signal.Notify(ch, sigs...)
	go func() {
		for {
			select {
			case sig := <-ch:
				signum := int(sig.(syscall.Signal))
				if !hasSignalJSHandler(signum) {
					signalExit(signum)
				}
			case <-done:
				return
			}
		}
	}()
	return func() {
		signalExitState.mu.Lock()
		signalExitState.armed = nil
		signalExitState.mu.Unlock()
		signal.Stop(ch)
		close(done)
	}
}

// signalExit ends the process by signum: SignalExit for SIGINT and SIGTERM,
// which resets the standard streams first, and the default action for the
// others.
func signalExit(signum int) {
	if signum == int(syscall.SIGINT) || signum == int(syscall.SIGTERM) {
		resetStdio()
	}
	dieBySignal(signum)
}

type signalName struct {
	name   string
	signal syscall.Signal
}

// signalNameTable maps the numbers of names to the first name of each.
func signalNameTable(names ...[]signalName) map[int]string {
	table := map[int]string{}
	for _, list := range names {
		for _, n := range list {
			if _, ok := table[int(n.signal)]; !ok {
				table[int(n.signal)] = n.name
			}
		}
	}
	return table
}

// signoString is Node's signo_string: the name of signal signo, or "" for
// 0 and the numbers it does not name.
func signoString(signo int) string { return signoNames[signo] }

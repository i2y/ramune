package ramune

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

// asyncProcess represents a running subprocess managed by the Runtime.
type asyncProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	mu       sync.Mutex
	events   []processEvent // pending events to deliver to JS
	exited   bool
	closed   bool // the last event, "close", is queued
	exitCode int
	// killSignal is the signal of the last kill that succeeded (0 for a
	// check that the process runs), which libuv reports as the signal of a
	// Windows process's exit.
	killSignal int
}

type processEvent struct {
	Kind      string // "stdout", "stderr", "exit", "close", "error"
	Data      string
	PayloadID int
	Code      int
	// Signal is the name of the signal that ended the process (libuv's
	// term_signal, as Node's signo_string names it), or "".
	Signal string
}

// processManager tracks all async processes for a Runtime.
type processManager struct {
	mu        sync.Mutex
	processes map[int]*asyncProcess
	nextID    int
	wakeFn    func() // wakes event loop when events arrive
	payloads  *bytePayloadStore
}

func newProcessManager(payloads *bytePayloadStore) *processManager {
	return &processManager{
		processes: make(map[int]*asyncProcess),
		nextID:    1,
		payloads:  payloads,
	}
}

// spawnProcess starts a new async subprocess: its number in pm, and its
// process id.
func (pm *processManager) spawnProcess(command string, args []string, opts childOptions) (int, int, error) {
	cmd := childCommand(command, args, opts)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, 0, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return 0, 0, err
	}

	if err := cmd.Start(); err != nil {
		return 0, 0, err
	}

	proc := &asyncProcess{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}

	pm.mu.Lock()
	id := pm.nextID
	pm.nextID++
	pm.processes[id] = proc
	pm.mu.Unlock()

	// The readers close their pipe at the end of the output.
	var ioWg sync.WaitGroup
	ioWg.Add(2)

	// Read stdout in background goroutine.
	go func() {
		defer ioWg.Done()
		defer stdout.Close()
		reader := bufio.NewReader(stdout)
		for {
			chunk, err := reader.ReadBytes('\n')
			if len(chunk) > 0 {
				payload := append([]byte(nil), chunk...)
				proc.mu.Lock()
				proc.events = append(proc.events, processEvent{Kind: "stdout", PayloadID: pm.payloads.add(payload)})
				proc.mu.Unlock()
				if pm.wakeFn != nil {
					pm.wakeFn()
				}
			}
			if err != nil {
				break
			}
		}
	}()

	// Read stderr in background goroutine.
	go func() {
		defer ioWg.Done()
		defer stderr.Close()
		reader := bufio.NewReader(stderr)
		for {
			chunk, err := reader.ReadBytes('\n')
			if len(chunk) > 0 {
				payload := append([]byte(nil), chunk...)
				proc.mu.Lock()
				proc.events = append(proc.events, processEvent{Kind: "stderr", PayloadID: pm.payloads.add(payload)})
				proc.mu.Unlock()
				if pm.wakeFn != nil {
					pm.wakeFn()
				}
			}
			if err != nil {
				break
			}
		}
	}()

	// Reap the process when it exits ("exit"), and end with "close" once
	// both outputs have ended, as Node's ChildProcess emits them. The
	// process is waited for with Process.Wait, not Cmd.Wait: Cmd.Wait closes
	// the pipes as soon as the process exits, which loses the output the
	// readers have not read yet (os/exec: it is incorrect to call Wait
	// before all reads from the pipe have completed).
	go func() {
		state, waitErr := cmd.Process.Wait()
		// The process can read no more of its input.
		stdin.Close()
		proc.mu.Lock()
		exitCode, signal := 0, 0
		if waitErr == nil {
			exitCode, signal = childExit(state, proc.killSignal)
		}
		proc.exited = true
		proc.exitCode = exitCode
		proc.events = append(proc.events, processEvent{Kind: "exit", Code: exitCode, Signal: signoString(signal)})
		proc.mu.Unlock()
		if pm.wakeFn != nil {
			pm.wakeFn()
		}
		ioWg.Wait()
		proc.mu.Lock()
		proc.closed = true
		proc.events = append(proc.events, processEvent{Kind: "close", Code: exitCode})
		proc.mu.Unlock()
		if pm.wakeFn != nil {
			pm.wakeFn()
		}
	}()

	return id, cmd.Process.Pid, nil
}

// drainEvents returns and clears pending events for a process.
func (pm *processManager) drainEvents(id int) []processEvent {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return nil
	}

	proc.mu.Lock()
	events := proc.events
	proc.events = nil
	closed := proc.closed
	proc.mu.Unlock()

	// A process whose last event is in this batch is done.
	if closed {
		pm.mu.Lock()
		delete(pm.processes, id)
		pm.mu.Unlock()
	}

	return events
}

// writeStdin writes data to the process's stdin.
func (pm *processManager) writeStdin(id int, data []byte) error {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return fmt.Errorf("process %d not found", id)
	}
	_, err := proc.stdin.Write(data)
	return err
}

// closeStdin closes the process's stdin.
func (pm *processManager) closeStdin(id int) error {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return fmt.Errorf("process %d not found", id)
	}
	return proc.stdin.Close()
}

// killProcess is uv_process_kill: it sends the process sig, 0 or libuv's
// error. A process that was reaped is gone (ESRCH).
func (pm *processManager) killProcess(id, sig int) int {
	pm.mu.Lock()
	proc, ok := pm.processes[id]
	pm.mu.Unlock()
	if !ok {
		return uvErrorCode(syscall.ESRCH)
	}
	proc.mu.Lock()
	exited := proc.exited
	proc.mu.Unlock()
	if exited {
		return uvErrorCode(syscall.ESRCH)
	}
	err := signalChild(proc.cmd.Process, sig)
	if err == 0 {
		proc.mu.Lock()
		proc.killSignal = sig
		proc.mu.Unlock()
	}
	return err
}

// hasActive returns true if any process is still running.
func (pm *processManager) hasActive() bool {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.processes) > 0
}

// processEvents drains events from all processes and delivers them to JS.
// Must be called on the dedicated JSC goroutine.
func (pm *processManager) processEvents(r *Runtime) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	if len(pm.processes) == 0 {
		pm.mu.Unlock()
		return
	}
	// Collect events from all processes.
	type pidEvents struct {
		id     int
		events []processEvent
	}
	var all []pidEvents
	var closed []int
	for id, proc := range pm.processes {
		proc.mu.Lock()
		if len(proc.events) > 0 {
			all = append(all, pidEvents{id, proc.events})
			proc.events = nil
			if proc.closed {
				closed = append(closed, id)
			}
		}
		proc.mu.Unlock()
	}
	for _, id := range closed {
		delete(pm.processes, id)
	}
	pm.mu.Unlock()

	if len(all) == 0 {
		return
	}

	// Deliver events to JS via __processDeliverEvents.
	evMap := make(map[string][]map[string]any, len(all))
	for _, pe := range all {
		key := itoa(pe.id)
		evs := make([]map[string]any, len(pe.events))
		for i, e := range pe.events {
			evs[i] = map[string]any{"Kind": e.Kind, "Data": e.Data, "PayloadID": e.PayloadID, "Code": e.Code, "Signal": e.Signal}
		}
		evMap[key] = evs
	}
	data, _ := json.Marshal(evMap)
	r.execLocked("if(typeof __processDeliverEvents==='function')__processDeliverEvents(" + string(data) + ")")
}

// --- Go callbacks for JS ---

func goAsyncSpawn(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("spawn: command required")
		}
		command, _ := args[0].(string)

		var cmdArgs []string
		if len(args) > 1 {
			if s, ok := args[1].(string); ok && s != "" {
				json.Unmarshal([]byte(s), &cmdArgs)
			}
		}

		var opts childOptions
		if len(args) > 2 {
			if s, ok := args[2].(string); ok && s != "" {
				json.Unmarshal([]byte(s), &opts)
			}
		}

		id, pid, err := pm.spawnProcess(command, cmdArgs, opts)
		if err != nil {
			return nil, err
		}
		// The process's number here, and its process id.
		return jsArray{float64(id), float64(pid)}, nil
	}
}

func goAsyncSpawnWrite(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("write: pid and data required")
		}
		id, _ := args[0].(float64)
		data, _ := args[1].([]byte)
		return nil, pm.writeStdin(int(id), data)
	}
}

func goAsyncSpawnCloseStdin(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("closeStdin: pid required")
		}
		id, _ := args[0].(float64)
		return nil, pm.closeStdin(int(id))
	}
}

// goAsyncSpawnKill is kill(id, signal): 0 or libuv's error.
func goAsyncSpawnKill(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		return float64(pm.killProcess(goFuncIntArg(args, 0), goFuncIntArg(args, 1))), nil
	}
}

func goAsyncSpawnDrain(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 1 {
			return "[]", nil
		}
		id, _ := args[0].(float64)
		events := pm.drainEvents(int(id))
		if len(events) == 0 {
			return "[]", nil
		}
		out, _ := json.Marshal(events)
		return string(out), nil
	}
}

func goAsyncSpawnHasActive(pm *processManager) GoFunc {
	return func(args []any) (any, error) {
		return pm.hasActive(), nil
	}
}

// installAsyncSpawn registers the async spawn callbacks.
// Must be called with rt.mu held.
func (r *Runtime) installAsyncSpawn() error {
	pm := newProcessManager(r.bytePayloads)
	pm.wakeFn = r.Wake
	r.procMgr = pm

	if err := r.registerFuncLocked("__go_async_spawn", r.withRunCheck(goAsyncSpawn(pm))); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_write", goAsyncSpawnWrite(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_close_stdin", goAsyncSpawnCloseStdin(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_kill", goAsyncSpawnKill(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_drain", goAsyncSpawnDrain(pm)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_async_spawn_has_active", goAsyncSpawnHasActive(pm)); err != nil {
		return err
	}

	return r.execLocked(asyncSpawnJSSource())
}

func asyncSpawnJSSource() string {
	return strings.TrimSpace(`
(function() {
	var requireNode = globalThis.__ramuneUtil.requireNode;
	var takeBytePayload = globalThis.__ramuneUtil.bytePayloadTake;
	var spawnEnvPairs = globalThis.__ramuneUtil.spawnEnvPairs;
	// Override spawn to use async process management.
	var cp = globalThis.require('child_process');
	// Node's events module loads on first use, not when the runtime starts.
	function newEventEmitter() {
		return new (requireNode('events'))();
	}

	// A child's stdout or stderr emits Buffers, or strings after
	// setEncoding, a character split between chunks waiting for the rest.
	function childOutput() {
		var out = newEventEmitter();
		out._decoder = null;
		out.setEncoding = function(encoding) {
			out._decoder = new (requireNode('string_decoder').StringDecoder)(encoding);
			return out;
		};
		return out;
	}
	function emitChildOutput(out, u8) {
		var buf = requireNode('buffer').Buffer.from(u8.buffer, u8.byteOffset, u8.byteLength);
		if (out._decoder === null) { out.emit('data', buf); return; }
		var text = out._decoder.write(buf);
		if (text.length !== 0) out.emit('data', text);
	}
	function endChildOutput(out) {
		if (out._decoder !== null) {
			var rest = out._decoder.end();
			if (rest.length !== 0) out.emit('data', rest);
		}
		out.emit('end');
	}

	var origSpawn = cp.spawn;
	cp.spawn = function(cmd, args, opts) {
		var argsJSON = args ? JSON.stringify(args) : '[]';
		var optsJSON = JSON.stringify({cwd: opts && opts.cwd || '', envPairs: spawnEnvPairs(opts)});

		// The process's number in the runtime, and its process id.
		var id, pid;
		try {
			var spawned = __go_async_spawn(cmd, argsJSON, optsJSON);
			id = spawned[0];
			pid = spawned[1];
		} catch(e) {
			// The permission policy refuses the command, as Node's
			// permission model does, at once.
			if (String(e).indexOf('PermissionDenied') === 0) throw e;
			// Fall back to deferred sync spawn if async spawn fails.
			if (typeof console !== 'undefined' && console.error) {
				console.error('[ramune] async spawn failed for ' + cmd + ': ' + String(e) + ', falling back to sync');
			}
			return origSpawn(cmd, args, opts);
		}

		var child = newEventEmitter();
		child.pid = pid;
		child.killed = false;
		child.exitCode = null;
		child.signalCode = null;
		child.connected = true;
		var exited = false;

		child.stdout = childOutput();
		child.stdout.pipe = function(dest) {
			child.stdout.on('data', function(chunk) { dest.write(chunk); });
			child.stdout.on('end', function() { dest.end(); });
			return dest;
		};

		child.stderr = childOutput();

		child.stdin = newEventEmitter();
		child.stdin.writable = true;
		child.stdin.write = function(data) {
			try { var B = requireNode('buffer').Buffer; __go_async_spawn_write(id, typeof data === 'string' ? B.from(data) : data); } catch(e) {}
			return true;
		};
		child.stdin.end = function(data) {
			if (data) child.stdin.write(data);
			try { __go_async_spawn_close_stdin(id); } catch(e) {}
		};

		// ChildProcess.prototype.kill (lib/internal/child_process.js): a
		// signal Node knows, sent as uv_process_kill sends it, until the
		// process exits.
		child.kill = function kill(sig) {
			var signal = sig === 0 ? sig :
				requireNode('internal/util').convertToValidSignal(sig === undefined ? 'SIGTERM' : sig);
			if (!exited) {
				var err = __go_async_spawn_kill(id, signal);
				if (err === 0) {
					/* Success. */
					child.killed = true;
					return true;
				}
				var uv = requireNode('binding:uv');
				var errors = requireNode('internal/errors');
				if (err === uv.UV_ESRCH) {
					/* Already dead. */
				} else if (err === uv.UV_EINVAL || err === uv.UV_ENOSYS) {
					/* The underlying platform doesn't support this signal. */
					throw new errors.ErrnoException(err, 'kill');
				} else {
					/* Other error, almost certainly EPERM. */
					child.emit('error', new errors.ErrnoException(err, 'kill'));
				}
			}
			/* Kill didn't succeed. */
			return false;
		};
		child.ref = function() { return child; };
		child.unref = function() { return child; };

		// Register in process registry for event delivery.
		__activeProcesses[String(id)] = { child: child, onExit: function() { exited = true; } };
		return child;
	};

	// Registry of active child processes by their number: each child, and
	// what marks it as exited.
	var __activeProcesses = {};

	// Called by Go during event loop tick to deliver events.
	globalThis.__processDeliverEvents = function(eventsMap) {
		var keys = Object.keys(eventsMap);
		for (var p = 0; p < keys.length; p++) {
			var key = keys[p];
			var entry = __activeProcesses[key];
			var child = entry && entry.child;
			var events = eventsMap[key];
			if (!child) {
				for (var d = 0; d < events.length; d++) if (events[d].PayloadID) takeBytePayload(events[d].PayloadID);
				continue;
			}
			for (var i = 0; i < events.length; i++) {
				var ev = events[i];
				if (ev.Kind === 'stdout') {
					emitChildOutput(child.stdout, takeBytePayload(ev.PayloadID));
				} else if (ev.Kind === 'stderr') {
					emitChildOutput(child.stderr, takeBytePayload(ev.PayloadID));
				} else if (ev.Kind === 'exit') {
					// The process's onexit (lib/internal/child_process.js):
					// the signal that ended it, or its exit code.
					if (ev.Signal) {
						child.signalCode = ev.Signal;
					} else {
						child.exitCode = ev.Code;
					}
					entry.onExit();
					child.emit('exit', child.exitCode, child.signalCode);
				} else if (ev.Kind === 'close') {
					endChildOutput(child.stdout);
					endChildOutput(child.stderr);
					child.emit('close', child.exitCode, child.signalCode);
					delete __activeProcesses[key];
				} else if (ev.Kind === 'error') {
					child.emit('error', new Error(ev.Data));
					delete __activeProcesses[key];
				}
			}
		}
	};
})();
`)
}

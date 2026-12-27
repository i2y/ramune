package ramune

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// pendingPollDefault is the wakeCh poll interval used when hasPendingLocked
// reports work in flight but no JS-side timer drives the next deadline. A
// task or timer that is ready, a delay of zero, runs in the next turn at once.
// Without it, the loop spins as fast as r.dispatch can complete (which is
// JS-eval bounded). Wake() is called by every async manager and the native
// Promise bridge, so this is mostly just a safety-net cap if Wake races.
const pendingPollDefault = 10 * time.Millisecond

// installEventLoop sets up the JavaScript event loop infrastructure.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) installEventLoop() error {
	if err := r.registerFuncLocked("__go_eventloop_now", func([]any) (any, error) {
		return monotonicMilliseconds(), nil
	}); err != nil {
		return err
	}
	return r.execLocked(eventLoopJSSource())
}

// Wake signals the event loop to process events immediately.
// Safe to call from any goroutine. Non-blocking.
func (r *Runtime) Wake() {
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

// Tick runs one iteration of the event loop without waiting: the events of
// the async managers and the tasks queued, the immediates, the callbacks of
// the handles closed, and the timers due (see runTurnLocked). It returns
// true if work is left.
func (r *Runtime) Tick() (bool, error) {
	if r.closed.Load() {
		return false, ErrAlreadyClosed
	}
	var pending bool
	err := r.overErr()
	r.dispatch(func() {
		if err = r.runTurnLocked(r.tickManagers); err != nil {
			return
		}
		r.drainMicrotasks()
		pending = r.hasPendingLocked()
	})
	return pending, err
}

// maxTimerWait bounds a wait for the next timer: a timer may be set for
// longer than a time.Duration holds, and the loop only needs to wake before
// it is due.
const maxTimerWait = time.Hour

// timerDelay is the wait for a timer due in ms milliseconds.
func timerDelay(ms float64) time.Duration {
	if ms >= float64(maxTimerWait/time.Millisecond) {
		return maxTimerWait
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// The phases of an iteration of the event loop: see runTurnLocked. The
// values are those of the event loop's JavaScript (runTask), where
// phaseTurn is the phases of an iteration after poll's events, in order:
// poll's tasks, check, close and timers.
const (
	phaseTimers = 0
	phasePoll   = 1
	phaseCheck  = 2
	phaseClose  = 3
	phaseTurn   = 4
)

// runTurnLocked runs an iteration of the event loop in the phases of
// libuv's loop, which Node.js runs on: the poll phase, which delivers the
// events of the async managers (poll) and runs the tasks queued; the check
// phase, which runs the immediates; the close phase, which runs the
// callbacks of the handles closed; and the timers phase, which runs the
// timers due. The loop's wait for events, between iterations, is libuv's
// poll. Each task runs in a call into the engine of its own, and the engine
// runs the microtasks a task queued before that call returns: HTML's event
// loop performs a microtask checkpoint after every task.
func (r *Runtime) runTurnLocked(poll func()) error {
	poll()
	// Unref'ed Node timers and immediates do not themselves start an
	// iteration. Active async managers make hasPendingLocked true, so work
	// they keep the process alive for still runs.
	if !r.hasPendingLocked() {
		return nil
	}
	return r.runPhaseLocked(phaseTurn)
}

// runTimersFirstLocked runs the timers due, as libuv's uv_run does before
// its first iteration, if work keeps the event loop alive. A program does
// so before its loop (runProgram), as Node.js does after the main script;
// a script an embedder runs does not: a timer due then waits for the tasks
// the script queued, as a browser's would.
func (r *Runtime) runTimersFirstLocked() error {
	if !r.hasPendingLocked() {
		return nil
	}
	return r.runPhaseLocked(phaseTimers)
}

// runPhaseLocked runs the tasks of a phase of the event loop, or of
// phaseTurn's phases.
func (r *Runtime) runPhaseLocked(phase int) error {
	for {
		// A worker that is stopping, or a program that ended, runs no more
		// tasks.
		if (r.workerSelf != nil && r.workerSelf.halted.Load()) || r.programEnded() {
			return nil
		}
		ran, err := r.runTaskLocked(phase)
		if err != nil || !ran {
			return err
		}
	}
}

// pollHandlerEvents delivers the events of the async I/O managers, as
// tickManagers does but for the HTTP server itself: the poll phase of the
// iterations an HTTP handler's Promise waits in. The server's own requests
// wait for the outer loop, or handling one request would start another.
func (r *Runtime) pollHandlerEvents() {
	r.pollIOEvents()
}

// pollIOEvents drains events from every async I/O manager but the HTTP
// server's.
func (r *Runtime) pollIOEvents() {
	if r.fsMgr != nil {
		r.fsMgr.processEvents(r)
	}
	if r.fswatchMgr != nil {
		r.fswatchMgr.processEvents(r)
	}
	if r.procMgr != nil {
		r.procMgr.processEvents(r)
	}
	// TCP server events must be processed before socket events so that
	// accepted connections are registered in __activeSockets before
	// their data events arrive.
	if r.tcpSrvMgr != nil {
		r.tcpSrvMgr.processEvents(r)
	}
	if r.sockMgr != nil {
		r.sockMgr.processEvents(r)
	}
	if r.udpMgr != nil {
		r.udpMgr.processEvents(r)
	}
	if r.webviewMgr != nil {
		r.webviewMgr.processEvents(r)
	}
	if r.http2Mgr != nil {
		r.http2Mgr.processEvents(r)
	}
	// Process fetch events before stream events so ReadableStream
	// controllers are registered before chunks arrive.
	if r.fetchMgr != nil {
		r.fetchMgr.processEvents(r)
	}
	if r.wsClientMgr != nil {
		r.wsClientMgr.processEvents(r)
	}
	if r.winterSockMgr != nil {
		r.winterSockMgr.processEvents(r)
	}
	if r.streamMgr != nil {
		r.streamMgr.processEvents(r)
	}
	for _, m := range r.customTickMgrs {
		m.ProcessEvents(r)
	}
}

// tickManagers drains events from all async I/O managers.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) tickManagers() {
	if r.bunSrv != nil {
		r.bunSrv.processRequests(r)
		if r.bunSrv.wsEnabled {
			r.bunSrv.processWSEvents(r)
		}
	}
	r.pollIOEvents()
}

// RunEventLoop processes the event loop until no work is left: no timer,
// task, I/O operation, server, worker or other source of events. It has no
// timeout: a server (Ramune.serve) keeps it running until the server stops.
// Use RunEventLoopFor or RunEventLoopWithContext to bound it.
func (r *Runtime) RunEventLoop() error {
	return r.runEventLoop(context.Background(), time.Time{})
}

// errEventLoopDeadline is runEventLoop's error once its deadline passes.
var errEventLoopDeadline = errors.New("ramune: event loop deadline passed")

// RunEventLoopFor processes the event loop until no work is left or the
// timeout is reached.
func (r *Runtime) RunEventLoopFor(timeout time.Duration) error {
	err := r.runEventLoop(context.Background(), time.Now().Add(timeout))
	if errors.Is(err, errEventLoopDeadline) {
		return fmt.Errorf("ramune: event loop timeout after %v", timeout)
	}
	return err
}

// RunEventLoopWithContext processes the event loop until no work is left or
// ctx is done, when it returns ctx.Err().
func (r *Runtime) RunEventLoopWithContext(ctx context.Context) error {
	return r.runEventLoop(ctx, time.Time{})
}

// runEventLoop processes the event loop until no work is left, ctx is done
// or deadline passes; a zero deadline is none.
func (r *Runtime) runEventLoop(ctx context.Context, deadline time.Time) error {
	for {
		// Close may run on another goroutine meanwhile.
		if r.closed.Load() {
			return ErrAlreadyClosed
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		var pending bool
		var delay time.Duration
		err := r.overErr()

		r.dispatch(func() {
			if err = r.runTurnLocked(r.tickManagers); err != nil {
				return
			}
			pending = r.hasPendingLocked()
			if pending {
				delay = r.nextDelayLocked()
				if delay < 0 {
					delay = pendingPollDefault
				}
			}
		})

		if err != nil {
			return err
		}
		if !pending {
			r.fireOnReady()
			return nil
		}
		if err := r.waitForEvents(ctx, deadline, delay); err != nil {
			return err
		}
	}
}

// waitForEvents waits delay, until an event wakes the loop, ctx is done or
// deadline passes (a zero deadline is none).
func (r *Runtime) waitForEvents(ctx context.Context, deadline time.Time, delay time.Duration) error {
	if !deadline.IsZero() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return errEventLoopDeadline
		}
		if delay > remaining {
			delay = remaining
		}
	}
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.wakeCh:
	case <-timer.C:
	}
	return nil
}

// waitHandlerEventsLocked waits as the event loop's wait phase does while
// an HTTP handler's Promise is unsettled: for a manager's wake or the next
// timer (pendingPollDefault when there is none), whichever comes first,
// bounded by deadline. Must be called on the engine goroutine, where the
// loops that await a handler's Promise run, so the wait does not spin a
// core while the handler awaits I/O with no timer pending.
func (r *Runtime) waitHandlerEventsLocked(deadline time.Time) {
	delay := r.nextDelayLocked()
	if delay < 0 {
		delay = pendingPollDefault
	}
	if remaining := time.Until(deadline); remaining < delay {
		delay = remaining
	}
	if delay <= 0 {
		return
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-r.wakeCh:
	case <-timer.C:
	}
}

// EvalAsync evaluates JavaScript code that may return a Promise, runs the
// event loop until the Promise settles, and returns its value. It has no
// timeout; it fails when nothing left in the event loop can settle the
// Promise. Use EvalAsyncWithContext to bound it.
func (r *Runtime) EvalAsync(code string) (*Value, error) {
	return r.evalAsync(context.Background(), code, "EvalAsync", r.Exec)
}

// EvalAsyncWithContext is EvalAsync, which also stops once ctx is done and
// then returns ctx.Err(). The script keeps running; only the wait stops.
func (r *Runtime) EvalAsyncWithContext(ctx context.Context, code string) (*Value, error) {
	return r.evalAsync(ctx, code, "EvalAsyncWithContext", r.Exec)
}

// evalAsync runs EvalAsync and EvalAsyncWithContext, and the runtime's own
// code (namedscript.EvalAsyncInternal): run runs the script that starts the
// call, as the caller's code. Each call has its own record in the event
// loop (__eventLoop.awaitAsync), so calls from several goroutines at once
// each get their own Promise's result.
func (r *Runtime) evalAsync(ctx context.Context, code, where string, run func(string) error) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := r.asyncCalls.Add(1)
	// The newline ends a line comment the code may end with.
	if err := run(fmt.Sprintf("__eventLoop.awaitAsync(%d, (%s\n));", id, code)); err != nil {
		return nil, err
	}
	state := fmt.Sprintf("__eventLoop.asyncState(%d)", id)
	take := fmt.Sprintf("__eventLoop.takeAsync(%d)", id)
	takeReason := fmt.Sprintf("__eventLoop.takeAsyncReason(%d)", id)
	settled := false
	defer func() {
		if !settled {
			r.dispatch(func() { r.evalIsUndefinedLocked(take) })
		}
	}()

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		var result *Value
		var reason string
		var outcome string
		evalErr := r.overErr()
		var pending bool
		var delay time.Duration

		r.dispatch(func() {
			evalErr = nil
			outcome = r.evalStringLocked(state)
			if outcome == "pending" {
				if e := r.runTurnLocked(r.tickManagers); e != nil {
					evalErr = e
					return
				}
				outcome = r.evalStringLocked(state)
			}
			switch outcome {
			case "fulfilled":
				result, evalErr = r.evalLocked(take)
			case "rejected":
				reason = r.evalStringLocked(takeReason)
			default:
				pending = r.hasPendingLocked()
				if pending {
					delay = r.nextDelayLocked()
					if delay < 0 {
						delay = pendingPollDefault
					}
				}
			}
		})

		switch {
		case outcome == "fulfilled":
			settled = true
			return result, evalErr
		case outcome == "rejected":
			settled = true
			return nil, &JSError{Context: where, Message: reason}
		case evalErr != nil:
			return nil, evalErr
		case !pending:
			return nil, &JSError{Context: where, Message: "Promise did not resolve and no pending timers"}
		}
		if err := r.waitForEvents(ctx, time.Time{}, delay); err != nil {
			return nil, err
		}
	}
}

// --- internal helpers (must be called on the dedicated JSC goroutine) ---

// hasPendingLocked returns true if there are pending timers, immediates,
// or active async processes.
func (r *Runtime) hasPendingLocked() bool {
	if r.evalBoolLocked("__eventLoop.hasPending()") {
		return true
	}
	// Check for active async processes.
	if r.procMgr != nil && r.procMgr.hasActive() {
		return true
	}
	// Check for active async sockets.
	if r.sockMgr != nil && r.sockMgr.hasActive() {
		return true
	}
	// Check for active TCP servers.
	if r.tcpSrvMgr != nil && r.tcpSrvMgr.hasActive() {
		return true
	}
	// Check for active UDP sockets.
	if r.udpMgr != nil && r.udpMgr.hasActive() {
		return true
	}
	// Check for active webview windows.
	if r.webviewMgr != nil && r.webviewMgr.hasActive() {
		return true
	}
	// Check for active Bun server.
	if r.bunSrv != nil && r.bunSrv.hasActive() {
		return true
	}
	// Check for active HTTP/2 sessions.
	if r.http2Mgr != nil && r.http2Mgr.hasActive() {
		return true
	}
	// Check for in-flight Go *promise.Promise[T] -> JS Promise bridges.
	// Without this, RunEventLoopFor can return before the bridge goroutine
	// dispatches its resolve/reject when the JS side has no other pending
	// timers/managers.
	if r.nativePromiseCount.Load() > 0 {
		return true
	}
	// Check for pending async fs operations.
	if r.fsMgr != nil && r.fsMgr.hasActive() {
		return true
	}
	// Check for active streams.
	if r.streamMgr != nil && r.streamMgr.hasActive() {
		return true
	}
	if r.winterSockMgr != nil && r.winterSockMgr.hasActive() {
		return true
	}
	// Check for active fetch requests.
	if r.fetchMgr != nil && r.fetchMgr.hasActive() {
		return true
	}
	if r.wsClientMgr != nil && r.wsClientMgr.hasActive() {
		return true
	}
	for _, m := range r.customTickMgrs {
		if m.HasActive() {
			return true
		}
	}
	return false
}

func eventLoopJSSource() string {
	return `
(function() {
	var __timers = {};
	var __nextId = 1;
	// HTML's timer nesting level of the task running: one more than the
	// level its setTimeout or setInterval was called at, and zero in every
	// other task.
	var __timerNestingLevel = 0;
	// The tasks running whose steps pause after each callback they invoke,
	// innermost last: see startSteps.
	var __stepsStack = [];
	var callFunction = Function.prototype.call.bind(Function.prototype.call);
	var generatorNext = Object.getPrototypeOf(function* () {}).prototype.next;
	// The event loop's clock is Go's monotonic clock, in milliseconds: a
	// wall-clock change must not make timers fire early or late.
	var monotonicNow = globalThis.__go_eventloop_now;
	delete globalThis.__go_eventloop_now;

	function report(exception) {
		if (globalThis.__webEvents && globalThis.__webEvents.reportException) {
			globalThis.__webEvents.reportException(exception);
		} else if (typeof console !== 'undefined' && console.error) {
			console.error('Uncaught', exception);
		}
	}

	function toTimeout(value) {
		var n = +value;
		if (isNaN(n)) n = 0;
		// Web IDL long conversion is modulo 2^32; HTML then clamps negative
		// timeouts to zero. This makes 2^32 mean zero as the standard requires.
		n = n | 0;
		return n < 0 ? 0 : n;
	}

	function toTimerString(value) {
		if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
		return '' + value;
	}

	function makeCallback(handler, args) {
		if (typeof handler === 'function') {
			return function() { handler.apply(undefined, args); };
		}
		// HTML's timer handler union historically accepts a string. Evaluate it
		// globally, like the browser's timer handler compilation step.
		var source = toTimerString(handler);
		return function() { (0, eval)(source); };
	}

	// HTML's timer initialization steps for setTimeout and setInterval. A
	// timer set in a timer task nested more than five deep waits at least
	// 4 ms, so that a chain of timers does not keep the loop busy.
	function initializeTimer(fn, timeout, repeat) {
		var id = __nextId++;
		setTimer({ id: id, fn: fn, interval: repeat, keepAlive: true, internal: false }, timeout, __timerNestingLevel);
		return id;
	}
	function setTimer(t, timeout, nesting) {
		if (nesting > 5 && timeout < 4) timeout = 4;
		t.fireAt = monotonicNow() + timeout;
		t.delay = timeout;
		t.nesting = nesting + 1;
		__timers[t.id] = t;
	}

	// schedule runs fn after delay milliseconds, as other standards' "run
	// steps after a timeout" does: without the nesting of timers, and out of
	// reach of clearTimeout. With steps, fn is a steps function: see
	// startSteps.
	function schedule(fn, delay, keepAlive, steps) {
		var id = __nextId++;
		__timers[id] = { id: id, fn: fn, fireAt: monotonicNow() + delay, delay: delay, interval: false, keepAlive: keepAlive !== false, internal: true, nesting: 0, steps: !!steps };
		return id;
	}

	// toDelay converts the milliseconds of a timeout another standard gives:
	// an integer, which may be past what setTimeout takes.
	function toDelay(value) {
		var n = Math.floor(+value);
		return n > 0 ? n : 0;
	}

	// A task of the platform's steps calls back into script, each callback the
	// only script running, and HTML's "clean up after running a callback"
	// performs a microtask checkpoint after each. Such a task is a steps
	// function: it returns an iterator, a generator's, that pauses after each
	// callback. runTask runs one step per call and the engine runs the
	// microtasks queued before the call returns; the task's steps run to their
	// end before any other task. A task can run inside another's callback when
	// the loop is run from there, so the running tasks form a stack.
	function startSteps(stepsFunction) {
		var record = { iterator: null, running: false };
		try {
			record.iterator = stepsFunction();
		} catch (e) {
			report(e);
			return;
		}
		__stepsStack.push(record);
		resumeSteps(record);
	}
	function resumeSteps(record) {
		var done = true;
		record.running = true;
		try {
			done = callFunction(generatorNext, record.iterator).done;
		} catch (e) {
			report(e);
		} finally {
			record.running = false;
			if (done) {
				var i = __stepsStack.lastIndexOf(record);
				if (i >= 0) __stepsStack.splice(i, 1);
			}
		}
	}
	// pausedSteps is the innermost task whose steps are paused, if it is not
	// running a callback of its own, which a task run from that callback
	// must not resume.
	function pausedSteps() {
		var top = __stepsStack.length > 0 ? __stepsStack[__stepsStack.length - 1] : null;
		return top !== null && !top.running ? top : null;
	}

	function clearTimer(id) {
		if (id !== null && (typeof id === 'object' || typeof id === 'function') && id._timeoutRecord) id = id._timeoutRecord.id;
		var key = +id | 0;
		var t = __timers[key];
		if (t && !t.internal) {
			t.cancelled = true;
			delete __timers[key];
		}
	}

	// An iteration of the event loop runs in the phases of libuv's loop, on
	// which Node.js runs (runTurnLocked): the poll phase, which delivers the
	// events of the Go side's async managers and runs the tasks queued; the
	// check phase, which runs the immediates; the close phase, which runs
	// the callbacks of the handles closed; and the timers phase, which runs
	// the timers due. The Go side calls runTask(PHASE_TURN) until it reports
	// none, each time in a call into the engine of its own, which runs the
	// microtasks the task queued before it returns: HTML's event loop
	// performs a microtask checkpoint after every task, as Node.js does
	// after every callback.
	var PHASE_TIMERS = 0;
	var PHASE_POLL = 1;
	var PHASE_CHECK = 2;
	var PHASE_CLOSE = 3;
	// PHASE_TURN is the phases of an iteration that follow the Go side's
	// events, in their order; __turnPhase is the index of the one running
	// in TURN_PHASES, -1 between iterations.
	var PHASE_TURN = 4;
	var TURN_PHASES = [PHASE_POLL, PHASE_CHECK, PHASE_CLOSE, PHASE_TIMERS];
	var __turnPhase = -1;

	// runQueuedTask runs a task of the poll or the close phase: a function,
	// or steps (see startSteps).
	function runQueuedTask(task) {
		if (typeof task === 'function') {
			try { task(); } catch (e) { report(e); }
		} else {
			startSteps(task.steps);
		}
	}

	// The tasks of the poll phase come from sources, as libuv's events come
	// from its handles: the environment's, which the platform's tasks use
	// unless they name another, and those createSource makes, such as each
	// MessagePort's. A pass of the poll phase serves the sources that have
	// tasks in the order they were made, each once, as libuv's uv__async_io
	// serves its async handles, the thread pool's first. A source runs its
	// tasks, those queued while it runs included, up to as many as it had
	// when its turn began or 1000, whichever is more, as Node.js's
	// MessagePort::OnMessage does; a task queued to a source the pass has
	// served waits for the next pass.
	function makeSource(seq) {
		return { seq: seq, tasks: [], head: 0, ready: false, budget: 0 };
	}
	var environmentSource = makeSource(0);
	var __nextSourceSeq = 1;
	// The sources that have tasks, by seq. The pass running serves those
	// after __pollPosition; __pollSource is the one it serves.
	var __readySources = [];
	var __pollPosition = -1;
	var __pollSource = null;

	// readySourceIndex is the index in __readySources of the first source
	// made after the one numbered seq.
	function readySourceIndex(seq) {
		var lo = 0;
		var hi = __readySources.length;
		while (lo < hi) {
			var mid = (lo + hi) >>> 1;
			if (__readySources[mid].seq <= seq) lo = mid + 1;
			else hi = mid;
		}
		return lo;
	}
	function queueSourceTask(source, task) {
		source.tasks.push(task);
		if (!source.ready) {
			source.ready = true;
			__readySources.splice(readySourceIndex(source.seq), 0, source);
		}
	}
	function runPollTask() {
		for (;;) {
			var source = __pollSource;
			if (source === null) {
				var next = readySourceIndex(__pollPosition);
				if (next === __readySources.length) {
					__pollPosition = -1;
					return false;
				}
				source = __pollSource = __readySources[next];
				__pollPosition = source.seq;
				var count = source.tasks.length - source.head;
				source.budget = count > 1000 ? count : 1000;
			}
			if (source.head < source.tasks.length && source.budget > 0) {
				source.budget--;
				var task = source.tasks[source.head];
				source.tasks[source.head++] = undefined;
				if (source.head === source.tasks.length) {
					source.tasks = [];
					source.head = 0;
				}
				runQueuedTask(task);
				return true;
			}
			__pollSource = null;
			if (source.head === source.tasks.length) {
				source.ready = false;
				__readySources.splice(readySourceIndex(source.seq - 1), 1);
			}
		}
	}

	// The immediates, which the check phase runs: those queued before it
	// began, so that an immediate queued by an immediate runs in the next
	// iteration, as in Node.js.
	// https://nodejs.org/api/timers.html#setimmediatecallback-args
	var __immediates = [];
	var __checkQueue = null;
	var __checkIndex = 0;

	function createImmediate(fn, args) {
		var record = {
			id: __nextId++, fn: fn, args: args, immediate: true,
			cancelled: false, active: true, keepAlive: true
		};
		__immediates.push(record);
		return record;
	}
	function clearImmediateRecord(record) {
		record.cancelled = true;
		record.active = false;
	}
	function clearImmediateValue(value) {
		if (value !== null && (typeof value === 'object' || typeof value === 'function') && value._immediateRecord) {
			clearImmediateRecord(value._immediateRecord);
			return;
		}
		var id = +value | 0;
		var queues = [__immediates, __checkQueue];
		for (var q = 0; q < queues.length; q++) {
			var queue = queues[q];
			if (queue === null) continue;
			for (var i = 0; i < queue.length; i++) {
				if (queue[i] !== null && queue[i].id === id) {
					clearImmediateRecord(queue[i]);
					return;
				}
			}
		}
	}
	function runImmediateTask() {
		if (__checkQueue === null) {
			if (__immediates.length === 0) return false;
			__checkQueue = __immediates;
			__immediates = [];
			__checkIndex = 0;
		}
		while (__checkIndex < __checkQueue.length) {
			var record = __checkQueue[__checkIndex];
			__checkQueue[__checkIndex++] = null;
			record.active = false;
			if (record.cancelled) continue;
			try { record.fn.apply(undefined, record.args); } catch (e) { report(e); }
			return true;
		}
		__checkQueue = null;
		return false;
	}
	// immediatesKeepAlive reports whether an immediate keeps the event loop
	// alive, as one does while it is active and ref'ed.
	// https://nodejs.org/api/timers.html#immediateunref
	function immediatesKeepAlive() {
		for (var i = 0; i < __immediates.length; i++) {
			var record = __immediates[i];
			if (record.active && !record.cancelled && record.keepAlive) return true;
		}
		return false;
	}

	// The callbacks of the handles closed, which the close phase runs: those
	// queued before it began, the last queued first, as libuv runs its
	// closing handles.
	var __closing = [];
	var __closeQueue = null;
	function runClosingTask() {
		if (__closeQueue === null) {
			if (__closing.length === 0) return false;
			__closeQueue = __closing;
			__closing = [];
		}
		if (__closeQueue.length > 0) {
			runQueuedTask(__closeQueue.pop());
			return true;
		}
		__closeQueue = null;
		return false;
	}

	// The timers the timers phase runs: those due when it began.
	var __timersDue = null;
	var __timersIndex = 0;
	function runTimerTask() {
		if (__timersDue === null) {
			__timersDue = dueTimers();
			__timersIndex = 0;
		}
		while (__timersIndex < __timersDue.length) {
			var snapshot = __timersDue[__timersIndex++];
			var t = snapshot.timer;
			// A timer cleared by an earlier callback of the phase does not
			// run. Neither does a Node timer that callback refreshed: the
			// snapshot's version does not change when refresh moves the timer.
			if (__timers[t.id] !== t) continue;
			if ((t.refreshVersion || 0) !== snapshot.refreshVersion) continue;
			runTimer(t);
			return true;
		}
		__timersDue = null;
		return false;
	}

	// Node.js's nextTick queue (process.nextTick, queueTick): the callbacks
	// it holds run once the callback that queued them returns, before the
	// microtasks that callback queued, and those the microtasks queue run
	// once all the microtasks have, before the next callback, as Node.js's
	// processTicksAndRejections runs after each callback it makes. The loop
	// drains the queue after each callback runTask runs, and before the
	// next task, so __loopDrainsTicks is set from the start of a callback of
	// runTask's until a call of runTask finds nothing to run. A tick queued
	// while it is not, such as by a script an embedder runs or an event the
	// Go side delivers, runs in a microtask, in the order of the microtasks.
	// The queue holds pairs: a callback and its arguments, or undefined.
	var __ticks = [];
	var __tickIndex = 0;
	var __loopDrainsTicks = false;
	var __tickMicrotaskQueued = false;
	var reflectApply = Reflect.apply;
	function queueTick(fn, args) {
		__ticks.push(fn, args);
		if (!__loopDrainsTicks && !__tickMicrotaskQueued) {
			__tickMicrotaskQueued = true;
			callFunction(promiseThen, callFunction(promiseResolve, PromiseConstructor, undefined), runTicksInMicrotask);
		}
	}
	// runTicksInMicrotask leaves the ticks to the loop once it drains them:
	// those a microtask queued then wait for all the microtasks.
	function runTicksInMicrotask() {
		__tickMicrotaskQueued = false;
		if (!__loopDrainsTicks) runTicks();
	}
	function ticksPending() {
		return __tickIndex < __ticks.length;
	}
	// runTicks runs the ticks queued, and those they queue.
	function runTicks() {
		while (__tickIndex < __ticks.length) {
			var fn = __ticks[__tickIndex];
			var args = __ticks[__tickIndex + 1];
			__ticks[__tickIndex] = __ticks[__tickIndex + 1] = undefined;
			__tickIndex += 2;
			try {
				if (args === undefined) fn();
				else reflectApply(fn, undefined, args);
			} catch (e) {
				report(e);
			}
		}
		__ticks = [];
		__tickIndex = 0;
	}

	// Node.js's processTicksAndRejections handles the rejections nothing
	// handled once a callback's ticks and microtasks have run, before the
	// next callback, all those reported by then together. queueRejections
	// queues steps (see startSteps) that handle them: runTask starts them
	// before any other task once the ticks have run, unless a task's steps
	// are paused, which go on to their end first.
	var __rejectionSteps = [];

	// runTask runs the next task of phase, beginning the phase if it is not
	// running, and reports whether there was one; for PHASE_TURN, the next
	// task of the iteration's phases, each begun once the one before has
	// none left. The ticks the microtasks of the last task queued run
	// first, as a task of their own; a task's own ticks run once it
	// returns. Steps paused after a callback (see startSteps) go on first,
	// whatever the phase: a task's steps run to their end before any other
	// task. A loop run from inside a task goes on with the phases its
	// iteration was in.
	function runTask(phase) {
		__loopDrainsTicks = true;
		if (ticksPending()) {
			runTicks();
			return true;
		}
		if (__rejectionSteps.length > 0 && pausedSteps() === null) {
			startSteps(__rejectionSteps.shift());
			__loopDrainsTicks = true;
			runTicks();
			return true;
		}
		if (runTaskOf(phase)) {
			// A loop the task ran inside itself may have left the flag unset.
			__loopDrainsTicks = true;
			runTicks();
			return true;
		}
		__loopDrainsTicks = false;
		return false;
	}
	function runTaskOf(phase) {
		var paused = pausedSteps();
		if (paused !== null) {
			resumeSteps(paused);
			return true;
		}
		if (phase !== PHASE_TURN) return runPhaseTask(phase);
		if (__turnPhase < 0) __turnPhase = 0;
		while (__turnPhase < TURN_PHASES.length) {
			if (runPhaseTask(TURN_PHASES[__turnPhase])) return true;
			__turnPhase++;
		}
		__turnPhase = -1;
		return false;
	}
	function runPhaseTask(phase) {
		switch (phase) {
		case PHASE_TIMERS: return runTimerTask();
		case PHASE_POLL: return runPollTask();
		case PHASE_CHECK: return runImmediateTask();
		case PHASE_CLOSE: return runClosingTask();
		}
		return false;
	}

	// dueTimers lists the timers due now in the order HTML runs them: the
	// earliest due first, and those due together in the order they were set.
	function dueTimers() {
		var now = monotonicNow();
		var due = [];
		var ids = Object.keys(__timers);
		for (var i = 0; i < ids.length; i++) {
			var t = __timers[ids[i]];
			if (now >= t.fireAt) due.push({ timer: t, refreshVersion: t.refreshVersion || 0 });
		}
		due.sort(function(a, b) { return a.timer.fireAt - b.timer.fireAt || a.timer.id - b.timer.id; });
		return due;
	}

	function runTimer(t) {
		if (t.steps) {
			delete __timers[t.id];
			startSteps(t.fn);
			return;
		}
		if (!t.interval) delete __timers[t.id];
		var refreshVersion = t.refreshVersion || 0;
		__timerNestingLevel = t.nesting;
		try {
			t.fn();
		} catch (e) {
			report(e);
		} finally {
			// An interval is set again once its callback has run, nested one
			// deeper, unless the callback cleared it. refresh() during the
			// callback has already chosen the next run.
			if (t.interval && __timers[t.id] === t && (t.refreshVersion || 0) === refreshVersion) setTimer(t, t.delay, t.nesting);
			__timerNestingLevel = 0;
		}
	}

	// queuedWorkPending reports whether a tick is queued, or a task for the
	// poll, the check or the close phase, or a task has steps left to run.
	// The timers due are not: the timers keep the event loop alive
	// themselves.
	function queuedWorkPending() {
		return pausedSteps() !== null || ticksPending() || __rejectionSteps.length > 0 || __readySources.length > 0 || __closing.length > 0 ||
			(__checkQueue !== null && __checkIndex < __checkQueue.length) ||
			(__closeQueue !== null && __closeQueue.length > 0);
	}

	// The Promises of the Go calls of EvalAsync: see awaitAsync.
	var asyncRecords = Object.create(null);
	var PromiseConstructor = Promise;
	var promiseResolve = Promise.resolve;
	var promiseThen = Promise.prototype.then;
	var objectToString = Object.prototype.toString;
	var StringConstructor = String;

	function takeAsyncRecord(id) {
		var record = asyncRecords[id];
		delete asyncRecords[id];
		return record;
	}

	globalThis.__eventLoop = {
		runTask: runTask,
		// awaitAsync(id, value) records how value, or the Promise it
		// resolves to, settles, for the EvalAsync call with the id:
		// asyncState(id) is "pending", "fulfilled" or "rejected"; takeAsync
		// returns the value or the reason and forgets the record, and
		// takeAsyncReason returns the reason as a string.
		awaitAsync: function(id, value) {
			var record = { state: 'pending', value: undefined };
			asyncRecords[id] = record;
			callFunction(promiseThen, callFunction(promiseResolve, PromiseConstructor, value), function(result) {
				record.state = 'fulfilled';
				record.value = result;
			}, function(reason) {
				record.state = 'rejected';
				record.value = reason;
			});
		},
		asyncState: function(id) {
			var record = asyncRecords[id];
			return record === undefined ? 'unknown' : record.state;
		},
		takeAsync: function(id) {
			var record = takeAsyncRecord(id);
			return record === undefined ? undefined : record.value;
		},
		takeAsyncReason: function(id) {
			var record = takeAsyncRecord(id);
			var reason = record === undefined ? undefined : record.value;
			try {
				return StringConstructor(reason);
			} catch (_) {
				return callFunction(objectToString, reason);
			}
		},
		// tick runs the phases of an iteration that follow the Go side's
		// events in one call, without the microtask checkpoints between its
		// tasks that runTask's caller performs.
		tick: function() {
			while (runTask(PHASE_TURN)) {}
		},
		hasPending: function() {
			if (queuedWorkPending() || immediatesKeepAlive()) return true;
			var ids = Object.keys(__timers);
			for (var i = 0; i < ids.length; i++) {
				if (__timers[ids[i]].keepAlive) return true;
			}
			return false;
		},
		nextDelay: function() {
			if (__immediates.length > 0 || queuedWorkPending()) return 0;
			var now = monotonicNow();
			var min = Infinity;
			var ids = Object.keys(__timers);
			for (var i = 0; i < ids.length; i++) {
				var t = __timers[ids[i]];
				if (t) {
					var d = t.fireAt - now;
					if (d < min) min = d;
				}
			}
			return min === Infinity ? -1 : Math.max(0, min);
		},
		// queueTask queues a task of the platform's for the poll phase, on
		// source (see createSource) or the environment's. A queued task keeps
		// the event loop alive; a disabled MessagePort's queue does not.
		queueTask: function(fn, source) {
			queueSourceTask(source || environmentSource, fn);
		},
		// queueSteps queues a task of the platform's whose steps call back
		// into script: stepsFunction returns an iterator that pauses after
		// each callback (see startSteps).
		queueSteps: function(stepsFunction, source) {
			queueSourceTask(source || environmentSource, { steps: stepsFunction });
		},
		// queueRejections queues the steps that handle rejections nothing
		// handled, which run before any other task (see __rejectionSteps).
		queueRejections: function(stepsFunction) {
			__rejectionSteps.push(stepsFunction);
		},
		// queueTick(fn, args) queues a tick: fn called with args, an array,
		// or none when undefined (see __ticks).
		queueTick: queueTick,
		// afterCallback runs the ticks a callback the loop did not run
		// queued, as a program's main script, once it returns; the loop
		// runs those its microtasks queue. resetTicks makes the ticks queued
		// from then on run in a microtask, once the program ended.
		afterCallback: function() {
			__loopDrainsTicks = true;
			runTicks();
		},
		resetTicks: function() {
			__loopDrainsTicks = false;
			if (ticksPending() && !__tickMicrotaskQueued) {
				__tickMicrotaskQueued = true;
				callFunction(promiseThen, callFunction(promiseResolve, PromiseConstructor, undefined), runTicksInMicrotask);
			}
		},
		// createSource makes a source of the poll phase's tasks, as libuv's
		// uv_async_init makes a handle: a pass serves it after every source
		// made before it.
		createSource: function() {
			return makeSource(__nextSourceSeq++);
		},
		// queueClose queues the callback of a handle closed for the close
		// phase, and queueCloseSteps steps.
		queueClose: function(fn) {
			__closing.push(fn);
		},
		queueCloseSteps: function(stepsFunction) {
			__closing.push({ steps: stepsFunction });
		},
		// schedule is internal. keepAlive=false implements the unref'ed timer
		// needed by AbortSignal.timeout without making timer objects public.
		schedule: function(fn, delay, keepAlive) {
			return schedule(fn, toDelay(delay), keepAlive, false);
		},
		// scheduleSteps is schedule for a steps function, as queueSteps is
		// queueTask for one.
		scheduleSteps: function(stepsFunction, delay, keepAlive) {
			return schedule(stepsFunction, toDelay(delay), keepAlive, true);
		},
		// cancelScheduled stops a timer of schedule, which clearTimeout does
		// not reach, and setScheduledKeepAlive sets whether it keeps the event
		// loop alive, as uv_timer_stop, uv_ref and uv_unref do a libuv timer's.
		cancelScheduled: function(id) {
			var key = +id | 0;
			var t = __timers[key];
			if (t && t.internal) {
				t.cancelled = true;
				delete __timers[key];
			}
		},
		setScheduledKeepAlive: function(id, keepAlive) {
			var t = __timers[+id | 0];
			if (t && t.internal) t.keepAlive = !!keepAlive;
		},
		// now is the event loop's monotonic clock, in milliseconds.
		now: function() {
			return monotonicNow();
		},
		// installNodeTimers constructs the Timeout and Immediate objects of
		// Node's timer API over this event loop's HTML-style task and timer
		// ordering. NodeCompat installs its result over the globals; a web
		// runtime never does, so its numeric timer handles are unchanged.
		// https://nodejs.org/api/timers.html#class-timeout
		// https://nodejs.org/api/timers.html#class-immediate
		installNodeTimers: function() {
			var disposeSymbol = Symbol.dispose;

			function timeoutRecordOf(object) {
				var record = object && object._timeoutRecord;
				if (!record) throw new TypeError('Timeout method called on an incompatible object');
				return record;
			}
			function immediateRecordOf(object) {
				var record = object && object._immediateRecord;
				if (!record) throw new TypeError('Immediate method called on an incompatible object');
				return record;
			}

			function Timeout(record) { this._timeoutRecord = record; }
			Timeout.prototype.ref = function ref() {
				timeoutRecordOf(this).keepAlive = true;
				return this;
			};
			Timeout.prototype.unref = function unref() {
				timeoutRecordOf(this).keepAlive = false;
				return this;
			};
			Timeout.prototype.hasRef = function hasRef() {
				return !!timeoutRecordOf(this).keepAlive;
			};
			Timeout.prototype.close = function close() {
				var record = timeoutRecordOf(this);
				record.cancelled = true;
				delete __timers[record.id];
				return this;
			};
			Timeout.prototype.refresh = function refresh() {
				var record = timeoutRecordOf(this);
				// A cancelled timer stays cancelled; after its callback has
				// run without cancellation, refresh reactivates it, as Node's
				// timeout.refresh() specifies.
				// https://nodejs.org/api/timers.html#timeoutrefresh
				if (!record.cancelled) {
					record.fireAt = monotonicNow() + record.refreshDelay;
					record.nesting = 0;
					record.refreshVersion = (record.refreshVersion || 0) + 1;
					__timers[record.id] = record;
				}
				return this;
			};
			Timeout.prototype[Symbol.toPrimitive] = function() {
				return timeoutRecordOf(this).id;
			};
			Timeout.prototype[disposeSymbol] = function() {
				var record = timeoutRecordOf(this);
				record.cancelled = true;
				delete __timers[record.id];
			};

			function Immediate(record) { this._immediateRecord = record; }
			Immediate.prototype.ref = function ref() {
				immediateRecordOf(this).keepAlive = true;
				return this;
			};
			Immediate.prototype.unref = function unref() {
				immediateRecordOf(this).keepAlive = false;
				return this;
			};
			Immediate.prototype.hasRef = function hasRef() {
				var record = immediateRecordOf(this);
				return !!(record.active && !record.cancelled && record.keepAlive);
			};
			Immediate.prototype[disposeSymbol] = function() {
				clearImmediateRecord(immediateRecordOf(this));
			};

			// Node's timeout conversion is numeric, not Web IDL's modulo-2^32
			// long conversion: zero, negative, NaN, infinite and overflowing
			// values become one millisecond, while finite values in range keep
			// their magnitude. https://nodejs.org/api/timers.html#settimeoutcallback-delay-args
			function toNodeTimeout(timeout) {
				if (timeout === undefined || timeout === null) return 1;
				var n = Number(timeout);
				if (isNaN(n) || n < 1 || n > 2147483647) return 1;
				return n;
			}
			function createNodeTimer(handler, timeout, repeat, args) {
				var timeoutValue = toNodeTimeout(timeout);
				var record = {
					id: __nextId++, fn: makeCallback(handler, args), interval: repeat,
					keepAlive: true, internal: false, cancelled: false,
					refreshDelay: timeoutValue, refreshVersion: 0
				};
				setTimer(record, timeoutValue, __timerNestingLevel);
				return new Timeout(record);
			}
			function nodeSetTimeout(handler, timeout) {
				if (arguments.length === 0) throw new TypeError("Failed to execute 'setTimeout': 1 argument required");
				return createNodeTimer(handler, timeout, false, Array.prototype.slice.call(arguments, 2));
			}
			function nodeSetInterval(handler, timeout) {
				if (arguments.length === 0) throw new TypeError("Failed to execute 'setInterval': 1 argument required");
				return createNodeTimer(handler, timeout, true, Array.prototype.slice.call(arguments, 2));
			}
			// The entire immediate queue of a turn is a snapshot: an immediate
			// queued by an immediate therefore runs on the next turn.
			// https://nodejs.org/api/timers.html#setimmediatecallback-args
			function nodeSetImmediate(fn) {
				if (typeof fn !== 'function') throw new TypeError('The "callback" argument must be of type function');
				return new Immediate(createImmediate(fn, Array.prototype.slice.call(arguments, 1)));
			}

			return {
				setTimeout: nodeSetTimeout,
				setInterval: nodeSetInterval,
				clearTimeout: function clearTimeout(id) { clearTimer(id); },
				clearInterval: function clearInterval(id) { clearTimer(id); },
				setImmediate: nodeSetImmediate,
				clearImmediate: function clearImmediate(immediate) { clearImmediateValue(immediate); },
				Timeout: Timeout,
				Immediate: Immediate
			};
		}
	};

	globalThis.setTimeout = function setTimeout(handler, timeout) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'setTimeout': 1 argument required");
		var args = Array.prototype.slice.call(arguments, 2);
		var fn = makeCallback(handler, args);
		return initializeTimer(fn, toTimeout(timeout), false);
	};
	globalThis.clearTimeout = function clearTimeout(id) { clearTimer(id); };

	globalThis.setInterval = function setInterval(handler, timeout) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'setInterval': 1 argument required");
		var args = Array.prototype.slice.call(arguments, 2);
		var fn = makeCallback(handler, args);
		return initializeTimer(fn, toTimeout(timeout), true);
	};
	globalThis.clearInterval = function clearInterval(id) { clearTimer(id); };

	globalThis.setImmediate = function setImmediate(fn) {
		if (typeof fn !== 'function') return 0;
		var args = Array.prototype.slice.call(arguments, 1);
		return createImmediate(fn, args).id;
	};
	globalThis.clearImmediate = function clearImmediate(id) { clearImmediateValue(id); };

	if (typeof globalThis.queueMicrotask === 'undefined') {
		globalThis.queueMicrotask = function(fn) {
			if (typeof fn !== 'function') throw new TypeError('Failed to execute queueMicrotask: parameter 1 is not of type Function');
			Promise.resolve().then(fn);
		};
	}
})();
`
}

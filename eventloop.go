package ramune

import (
	"context"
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

// Tick processes one round of the event loop (immediates + ready timers).
// Returns true if there are still pending timers or immediates.
func (r *Runtime) Tick() (bool, error) {
	if r.closed.Load() {
		return false, ErrAlreadyClosed
	}
	var pending bool
	var err error
	r.dispatch(func() {
		r.tickManagers()
		if e := r.runTasksLocked(); e != nil {
			err = e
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

// runTasksLocked runs a turn of the event loop: the tasks queued before it
// began, then the timers due. Each task runs in a call into the engine of its
// own, and the engine runs the microtasks a task queued before that call
// returns: HTML's event loop performs a microtask checkpoint after every task.
func (r *Runtime) runTasksLocked() error {
	// Unref'ed Node timers and immediates do not themselves start an event-loop
	// turn. Once a turn is running, JavaScript's turnPending keeps it alive;
	// active async managers also make hasPendingLocked true here, so work they
	// keep the process alive for still runs.
	if !r.hasPendingLocked() {
		return nil
	}
	for {
		ran, err := r.runTaskLocked()
		if err != nil || !ran {
			return err
		}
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
	if r.workerMgr != nil {
		r.workerMgr.processEvents(r)
	}
	if r.http2Mgr != nil {
		r.http2Mgr.processEvents(r)
	}
	// Process fetch events before stream events so ReadableStream
	// controllers are registered before chunks arrive.
	if r.fetchMgr != nil {
		r.fetchMgr.processEvents(r)
	}
	if r.streamMgr != nil {
		r.streamMgr.processEvents(r)
	}
	for _, m := range r.customTickMgrs {
		m.ProcessEvents(r)
	}
}

// RunEventLoop processes the event loop until all pending operations complete.
// For short-lived scripts (timers, promises), the default timeout is 30 seconds.
// If an HTTP server (Ramune.serve) is active, the loop runs indefinitely.
func (r *Runtime) RunEventLoop() error {
	timeout := 30 * time.Second
	if r.bunSrv != nil && r.bunSrv.hasActive() {
		timeout = 365 * 24 * time.Hour
	}
	return r.RunEventLoopFor(timeout)
}

// RunEventLoopFor processes the event loop until all timers complete
// or the timeout is reached.
func (r *Runtime) RunEventLoopFor(timeout time.Duration) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	deadline := time.Now().Add(timeout)

	for {
		var pending bool
		var delay time.Duration
		var err error

		r.dispatch(func() {
			r.tickManagers()
			if e := r.runTasksLocked(); e != nil {
				err = e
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
		if time.Now().After(deadline) {
			return fmt.Errorf("ramune: event loop timeout after %v", timeout)
		}

		if delay > 0 {
			remaining := time.Until(deadline)
			if delay > remaining {
				delay = remaining
			}
			timer := time.NewTimer(delay)
			select {
			case <-r.wakeCh:
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

// EvalAsync evaluates JavaScript code that may return a Promise,
// runs the event loop until the Promise resolves, and returns the result.
func (r *Runtime) EvalAsync(code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}

	// Set up promise resolution tracking and wrap in Promise.resolve
	// so both sync values and Promises are handled uniformly.
	setup := fmt.Sprintf(
		`globalThis.__asyncDone=false;globalThis.__asyncResult=undefined;globalThis.__asyncError=undefined;`+
			`Promise.resolve(%s).then(`+
			`function(v){globalThis.__asyncResult=v;globalThis.__asyncDone=true;},`+
			`function(e){globalThis.__asyncError=String(e);globalThis.__asyncDone=true;});`,
		code)
	if err := r.Exec(setup); err != nil {
		return nil, err
	}

	return r.awaitAsyncResult(30 * time.Second)
}

// awaitAsyncResult polls the event loop until __asyncDone is true.
func (r *Runtime) awaitAsyncResult(timeout time.Duration) (*Value, error) {
	deadline := time.Now().Add(timeout)

	for {
		var done bool
		var hasErr bool
		var errMsg string
		var result *Value
		var evalErr error
		var pending bool
		var delay time.Duration
		var needRecheck bool

		r.dispatch(func() {
			r.tickManagers()
			done = r.evalBoolLocked("globalThis.__asyncDone")
			if done {
				hasErr = !r.evalIsUndefinedLocked("globalThis.__asyncError")
				if hasErr {
					errMsg = r.evalStringLocked("globalThis.__asyncError")
				} else {
					result, evalErr = r.evalLocked("globalThis.__asyncResult")
				}
				return
			}

			if e := r.runTasksLocked(); e != nil {
				evalErr = e
				return
			}

			done = r.evalBoolLocked("globalThis.__asyncDone")
			if done {
				needRecheck = true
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

		if evalErr != nil {
			return nil, evalErr
		}
		if done && !needRecheck {
			if hasErr {
				return nil, &JSError{Context: "EvalAsync", Message: errMsg}
			}
			return result, evalErr
		}
		if needRecheck {
			continue
		}
		if !pending {
			return nil, &JSError{Context: "EvalAsync", Message: "Promise did not resolve and no pending timers"}
		}

		if time.Now().After(deadline) {
			return nil, &JSError{Context: "EvalAsync", Message: "timeout waiting for Promise"}
		}

		if delay > 0 {
			remaining := time.Until(deadline)
			if delay > remaining {
				delay = remaining
			}
			timer := time.NewTimer(delay)
			select {
			case <-r.wakeCh:
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

// RunEventLoopWithContext processes the event loop until all timers complete
// or the context is cancelled/expired.
func (r *Runtime) RunEventLoopWithContext(ctx context.Context) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		var pending bool
		var delay time.Duration
		var err error

		r.dispatch(func() {
			r.tickManagers()
			if e := r.runTasksLocked(); e != nil {
				err = e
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

		if time.Now().After(deadline) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("ramune: event loop timeout")
		}

		if delay > 0 {
			remaining := time.Until(deadline)
			if delay > remaining {
				delay = remaining
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-r.wakeCh:
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

// EvalAsyncWithContext evaluates JavaScript code that may return a Promise,
// runs the event loop until the Promise resolves or the context is
// cancelled/expired, and returns the result.
func (r *Runtime) EvalAsyncWithContext(ctx context.Context, code string) (*Value, error) {
	if r.closed.Load() {
		return nil, ErrAlreadyClosed
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	// Set up promise resolution tracking and wrap in Promise.resolve
	// so both sync values and Promises are handled uniformly.
	setup := fmt.Sprintf(
		`globalThis.__asyncDone=false;globalThis.__asyncResult=undefined;globalThis.__asyncError=undefined;`+
			`Promise.resolve(%s).then(`+
			`function(v){globalThis.__asyncResult=v;globalThis.__asyncDone=true;},`+
			`function(e){globalThis.__asyncError=String(e);globalThis.__asyncDone=true;});`,
		code)
	if err := r.Exec(setup); err != nil {
		return nil, err
	}

	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(30 * time.Second)
	}
	timeout := time.Until(deadline)

	return r.awaitAsyncResultWithContext(ctx, timeout)
}

// awaitAsyncResultWithContext polls the event loop until __asyncDone is true
// or the context is cancelled/expired.
func (r *Runtime) awaitAsyncResultWithContext(ctx context.Context, timeout time.Duration) (*Value, error) {
	deadline := time.Now().Add(timeout)

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		var done bool
		var hasErr bool
		var errMsg string
		var result *Value
		var evalErr error
		var pending bool
		var delay time.Duration
		var needRecheck bool

		r.dispatch(func() {
			r.tickManagers()
			done = r.evalBoolLocked("globalThis.__asyncDone")
			if done {
				hasErr = !r.evalIsUndefinedLocked("globalThis.__asyncError")
				if hasErr {
					errMsg = r.evalStringLocked("globalThis.__asyncError")
				} else {
					result, evalErr = r.evalLocked("globalThis.__asyncResult")
				}
				return
			}

			if e := r.runTasksLocked(); e != nil {
				evalErr = e
				return
			}

			done = r.evalBoolLocked("globalThis.__asyncDone")
			if done {
				needRecheck = true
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

		if evalErr != nil {
			return nil, evalErr
		}
		if done && !needRecheck {
			if hasErr {
				return nil, &JSError{Context: "EvalAsyncWithContext", Message: errMsg}
			}
			return result, evalErr
		}
		if needRecheck {
			continue
		}
		if !pending {
			return nil, &JSError{Context: "EvalAsyncWithContext", Message: "Promise did not resolve and no pending timers"}
		}

		if time.Now().After(deadline) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// deadline comes from ctx.Deadline() when ctx has one, and the
			// context's own timer may fire a moment after ours, before
			// ctx.Err() is set.
			if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
				return nil, context.DeadlineExceeded
			}
			return nil, &JSError{Context: "EvalAsyncWithContext", Message: "timeout waiting for Promise"}
		}

		if delay > 0 {
			remaining := time.Until(deadline)
			if delay > remaining {
				delay = remaining
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-r.wakeCh:
				timer.Stop()
			case <-timer.C:
			}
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
	// Check for active workers.
	if r.workerMgr != nil && r.workerMgr.hasActive() {
		return true
	}
	// Check for active HTTP/2 sessions.
	if r.http2Mgr != nil && r.http2Mgr.hasActive() {
		return true
	}
	// Check for pending Atomics.waitAsync operations.
	if r.waitAsyncCount.Load() > 0 {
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
	// Check for active fetch requests.
	if r.fetchMgr != nil && r.fetchMgr.hasActive() {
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
	var __immediates = [];
	// HTML's timer nesting level of the task running: one more than the
	// level its setTimeout or setInterval was called at, and zero in every
	// other task.
	var __timerNestingLevel = 0;
	// The turn of the event loop running: the tasks queued before it began,
	// then the timers due once those have run. __turnTasks is null between
	// turns, and __turnTimers until the timers' part of the turn.
	var __turnTasks = null;
	var __turnTimers = null;
	var __turnIndex = 0;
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
		for (var i = 0; i < __immediates.length; i++) {
			if (__immediates[i].immediate && __immediates[i].id === id) {
				clearImmediateRecord(__immediates[i]);
				return;
			}
		}
		if (__turnTasks !== null) {
			for (var j = 0; j < __turnTasks.length; j++) {
				if (__turnTasks[j] && __turnTasks[j].immediate && __turnTasks[j].id === id) {
					clearImmediateRecord(__turnTasks[j]);
					return;
				}
			}
		}
	}
	// queuedWorkKeepsAlive reports whether the task queue itself keeps the
	// event loop alive. Platform tasks always do; an immediate does only while
	// it is active and ref'ed. https://nodejs.org/api/timers.html#immediateunref
	function queuedWorkKeepsAlive() {
		for (var i = 0; i < __immediates.length; i++) {
			var task = __immediates[i];
			if (!task.immediate) return true;
			if (task.active && !task.cancelled && task.keepAlive) return true;
		}
		return false;
	}

	// runTask runs the next task of the event loop's turn, beginning a turn
	// if none is running, and reports whether there was one. A turn runs the
	// tasks queued before it began, in order, then the timers due, the
	// earliest due first. The Go side calls runTask until it reports none,
	// each time in a call into the engine of its own, which runs the
	// microtasks the task queued before it returns: HTML's event loop
	// performs a microtask checkpoint after every task.
	function runTask() {
		var paused = pausedSteps();
		if (paused !== null) {
			resumeSteps(paused);
			return true;
		}
		if (__turnTasks === null) {
			__turnTasks = __immediates;
			__immediates = [];
			__turnTimers = null;
			__turnIndex = 0;
		}
		if (__turnTimers === null) {
			if (__turnIndex < __turnTasks.length) {
				var task = __turnTasks[__turnIndex];
				__turnTasks[__turnIndex++] = null;
				if (typeof task === 'function') {
					try { task(); } catch (e) { report(e); }
				} else if (task.immediate) {
					task.active = false;
					if (!task.cancelled) {
						try { task.fn.apply(undefined, task.args); } catch (e) { report(e); }
					}
				} else {
					startSteps(task.steps);
				}
				return true;
			}
			__turnTimers = dueTimers();
			__turnIndex = 0;
		}
		while (__turnIndex < __turnTimers.length) {
			var snapshot = __turnTimers[__turnIndex++];
			var t = snapshot.timer;
			// A timer cleared by an earlier task of the turn does not run.
			// Neither does a Node timer that task refreshed: the snapshot's
			// version does not change when refresh moves the timer.
			if (__timers[t.id] !== t) continue;
			if ((t.refreshVersion || 0) !== snapshot.refreshVersion) continue;
			runTimer(t);
			return true;
		}
		__turnTasks = null;
		__turnTimers = null;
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

	// turnPending reports whether the turn running has queued tasks left, or
	// a task with steps left to run.
	function turnPending() {
		return pausedSteps() !== null || __turnTasks !== null && __turnTimers === null && __turnIndex < __turnTasks.length;
	}

	globalThis.__eventLoop = {
		runTask: runTask,
		// tick runs a whole turn in one call, without the microtask
		// checkpoints between its tasks that runTask's caller performs.
		tick: function() {
			while (runTask()) {}
		},
		hasPending: function() {
			if (queuedWorkKeepsAlive() || turnPending()) return true;
			var ids = Object.keys(__timers);
			for (var i = 0; i < ids.length; i++) {
				if (__timers[ids[i]].keepAlive) return true;
			}
			return false;
		},
		nextDelay: function() {
			if (__immediates.length > 0 || turnPending()) return 0;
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
		// queueTask is Ramune's HTML-style task queue. queueing a task keeps the
		// event loop alive; merely having a disabled MessagePort queue does not.
		queueTask: function(fn) {
			__immediates.push(fn);
		},
		// queueSteps queues a task of the platform's whose steps call back into
		// script: stepsFunction returns an iterator that pauses after each
		// callback (see startSteps).
		queueSteps: function(stepsFunction) {
			__immediates.push({ steps: stepsFunction });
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

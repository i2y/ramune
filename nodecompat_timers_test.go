package ramune_test

import (
	"testing"
	"time"

	"github.com/i2y/ramune"
)

func newNodeTimerRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("engine unavailable: %v", err)
	}
	return r
}

func mustEvalAsyncString(t *testing.T, r *ramune.Runtime, code string) string {
	t.Helper()
	v, err := r.EvalAsync(code)
	if err != nil {
		t.Fatalf("EvalAsync failed: %v\ncode: %s", err, code)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatalf("GoString failed: %v", err)
	}
	return s
}

func TestNodeTimeoutObjectAPI(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.timerObjectFired = [];
		globalThis.timerObjectCheck = (function() {
			var results = [];
			var fired = globalThis.timerObjectFired;
			var t = setTimeout(function() { fired.push('close'); }, 5);
			var id = +t;
			var key = {};
			key[t] = 'ok';
			results.push(typeof t === 'object');
			results.push(typeof id === 'number' && id > 0);
			results.push(t.hasRef() === true);
			results.push(t.unref() === t && t.hasRef() === false);
			results.push(t.ref() === t && t.hasRef() === true);
			results.push(t.refresh() === t && +t === id);
			results.push(key[id] === 'ok');
			results.push(t.close() === t);
			var disposed = setTimeout(function() { fired.push('dispose'); }, 5);
			results.push(disposed[Symbol.dispose]() === undefined);
			setTimeout(function() { fired.push('done'); }, 20);
			return results.every(Boolean) ? 'ok' : JSON.stringify(results);
		})();
	`); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "timerObjectCheck"); got != "ok" {
		t.Fatalf("Timeout object API check: %s", got)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(timerObjectFired)"); got != `["done"]` {
		t.Fatalf("fired callbacks = %s, want [\"done\"]", got)
	}
}

func TestNodeClearTimeoutAndIntervalAcceptObjectsAndPrimitiveIDs(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.clearMatrixFired = 0;
		globalThis.clearMatrixDone = false;
		var clearMatrixProbe = setTimeout(function() {}, 100);
		globalThis.clearMatrixHandlesAreObjects = typeof clearMatrixProbe === 'object';
		clearTimeout(clearMatrixProbe);
		function failClearMatrix() { clearMatrixFired++; }
		var a = setTimeout(failClearMatrix, 1); clearTimeout(a);
		var b = setTimeout(failClearMatrix, 1); clearInterval(b);
		var c = setInterval(failClearMatrix, 1); clearTimeout(c);
		var d = setInterval(failClearMatrix, 1); clearInterval(d);
		var e = setTimeout(failClearMatrix, 1); clearTimeout(String(+e));
		var f = setInterval(failClearMatrix, 1); clearTimeout(String(+f));
		var g = setTimeout(failClearMatrix, 1); clearInterval(+g);
		setTimeout(function() { clearMatrixDone = true; }, 20);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "clearMatrixFired + '/' + clearMatrixDone + '/' + clearMatrixHandlesAreObjects"); got != "0/true/true" {
		t.Fatalf("got %s, want no cleared timer to fire and the sentinel to finish", got)
	}
}

func TestNodeUnrefedIntervalDoesNotKeepEventLoopAlive(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.unrefedIntervalCount = 0;
		setInterval(function() { unrefedIntervalCount++; }, 5).unref();
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoopFor(150 * time.Millisecond); err != nil {
		t.Fatalf("unref'ed interval should not keep the loop alive: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("event loop stayed alive for %v", elapsed)
	}
	if got := mustEvalString(t, r, "String(unrefedIntervalCount)"); got != "0" {
		t.Fatalf("unref'ed interval ran %s times", got)
	}
}

func TestNodeRefAfterUnrefRestoresKeepAlive(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.refedIntervalCount = 0;
		var interval = setInterval(function() { refedIntervalCount++; }, 8);
		interval.unref();
		interval.ref();
		setTimeout(function() { clearInterval(interval); }, 30);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoopFor(150 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "String(refedIntervalCount)"); got == "0" {
		t.Fatal("ref() after unref() did not keep the interval alive")
	}
}

func TestNodeImmediateLifecycle(t *testing.T) {
	t.Run("unref does not keep alive", func(t *testing.T) {
		r := newNodeTimerRuntime(t)
		defer r.Close()
		if err := r.Exec(`
			globalThis.unrefedImmediateFired = false;
			setImmediate(function() { unrefedImmediateFired = true; }).unref();
		`); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := r.RunEventLoopFor(100 * time.Millisecond); err != nil {
			t.Fatalf("unref'ed immediate should not keep the loop alive: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 80*time.Millisecond {
			t.Fatalf("event loop stayed alive for %v", elapsed)
		}
		if got := mustEvalString(t, r, "String(unrefedImmediateFired)"); got != "false" {
			t.Fatal("unref'ed immediate ran")
		}
	})

	t.Run("ref after unref", func(t *testing.T) {
		r := newNodeTimerRuntime(t)
		defer r.Close()
		if err := r.Exec(`
			globalThis.refedImmediateFired = false;
			var immediate = setImmediate(function() { refedImmediateFired = true; });
			immediate.unref();
			immediate.ref();
			globalThis.refedImmediateStates = [immediate.hasRef()];
		`); err != nil {
			t.Fatal(err)
		}
		if err := r.RunEventLoop(); err != nil {
			t.Fatal(err)
		}
		if got := mustEvalString(t, r, "String(refedImmediateFired)"); got != "true" {
			t.Fatal("ref() after unref() did not run the immediate")
		}
	})

	t.Run("clear cancels", func(t *testing.T) {
		r := newNodeTimerRuntime(t)
		defer r.Close()
		if err := r.Exec(`
			globalThis.clearedImmediateFired = false;
			var immediate = setImmediate(function() { clearedImmediateFired = true; });
			clearImmediate(immediate);
		`); err != nil {
			t.Fatal(err)
		}
		if err := r.RunEventLoop(); err != nil {
			t.Fatal(err)
		}
		if got := mustEvalString(t, r, "String(clearedImmediateFired)"); got != "false" {
			t.Fatal("clearImmediate did not cancel the immediate")
		}
	})

	t.Run("dispose cancels", func(t *testing.T) {
		r := newNodeTimerRuntime(t)
		defer r.Close()
		if err := r.Exec(`
			globalThis.disposedImmediateFired = false;
			var immediate = setImmediate(function() { disposedImmediateFired = true; });
			immediate[Symbol.dispose]();
		`); err != nil {
			t.Fatal(err)
		}
		if err := r.RunEventLoop(); err != nil {
			t.Fatal(err)
		}
		if got := mustEvalString(t, r, "String(disposedImmediateFired)"); got != "false" {
			t.Fatal("Symbol.dispose did not cancel the immediate")
		}
	})
}

func TestNodeImmediateFIFOAndNextTurn(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.immediateOrder = [];
		var first = setImmediate(function() {
			immediateOrder.push('a');
			setImmediate(function() { immediateOrder.push('c'); });
		});
		setImmediate(function(value) { immediateOrder.push(value); }, 'b');
		globalThis.immediateFirstType = typeof first;
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(immediateOrder)"); got != `["a","b","c"]` {
		t.Fatalf("immediate order = %s, want a,b,c", got)
	}
	if got := mustEvalString(t, r, "immediateFirstType"); got != "object" {
		t.Fatalf("setImmediate returned %s, want object", got)
	}
}

func TestNodeTimeoutRefreshDelaysCallbackAndKeepsID(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	// Without the refresh the target would run before the probe. There is no
	// deadline after the probe: on a slow machine the refresh runs late and
	// moves the target with it.
	if err := r.Exec(`
		globalThis.timeoutRefreshOrder = [];
		var target = setTimeout(function() { timeoutRefreshOrder.push('target'); }, 40);
		globalThis.timeoutRefreshID = +target;
		setTimeout(function() { timeoutRefreshOrder.push('refresh'); target.refresh(); }, 20);
		setTimeout(function() { timeoutRefreshOrder.push('probe'); }, 50);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(timeoutRefreshOrder)"); got != `["refresh","probe","target"]` {
		t.Fatalf("refresh order = %s", got)
	}
	if got := mustEvalString(t, r, "String(typeof timeoutRefreshID === 'number' && timeoutRefreshID > 0)"); got != "true" {
		t.Fatal("refresh did not keep a numeric Timeout id")
	}
}

func TestNodeIntervalRefreshMovesNextRun(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	// As in TestNodeTimeoutRefreshDelaysCallbackAndKeepsID; the interval
	// stops after its first run.
	if err := r.Exec(`
		globalThis.intervalRefreshOrder = [];
		var target = setInterval(function() { intervalRefreshOrder.push('target'); clearInterval(target); }, 40);
		setTimeout(function() { intervalRefreshOrder.push('refresh'); target.refresh(); }, 20);
		setTimeout(function() { intervalRefreshOrder.push('probe'); }, 50);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(intervalRefreshOrder)"); got != `["refresh","probe","target"]` {
		t.Fatalf("interval refresh order = %s", got)
	}
}

func TestNodeRefreshReactivatesFiredTimeout(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.reactivatedFires = [];
		var target;
		target = setTimeout(function() {
			reactivatedFires.push('fire' + (reactivatedFires.length + 1));
			if (reactivatedFires.length === 1) target.refresh();
		}, 5);
		setTimeout(function() { clearTimeout(target); }, 35);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(reactivatedFires)"); got != `["fire1","fire2"]` {
		t.Fatalf("reactivated fires = %s", got)
	}
}

func TestNodeProcessHrtimeMonotonicBigintAndValidation(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalString(t, r, `(function() {
		var first = process.hrtime();
		var b1 = process.hrtime.bigint();
		var diff = process.hrtime(first);
		var b2 = process.hrtime.bigint();
		var invalid = [];
		[{}, [1], 'time'].forEach(function(value) {
			try { process.hrtime(value); invalid.push(false); } catch (e) {
				invalid.push((Array.isArray(value) && value.length === 1) ? e instanceof RangeError : e instanceof TypeError);
			}
		});
		var stringElement = process.hrtime([1, 'x']);
		return JSON.stringify([
			Array.isArray(first) && first.length === 2,
			Number.isInteger(first[0]) && Number.isInteger(first[1]),
			first[0] >= 0 && first[1] >= 0 && first[1] < 1e9,
			diff[0] >= 0 && diff[1] >= 0 && diff[1] < 1e9,
			typeof b1 === 'bigint' && b2 >= b1,
			invalid.every(Boolean) && Number.isNaN(stringElement[1])
		]);
	})()`)
	if got != "[true,true,true,true,true,true]" {
		t.Fatalf("hrtime checks = %s", got)
	}
}

func TestNodeTimersModuleExports(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalString(t, r, `JSON.stringify((function() {
		var timers = require('timers');
		var nodeTimers = require('node:timers');
		return [
			timers.setTimeout === setTimeout,
			timers.setInterval === setInterval,
			timers.clearTimeout === clearTimeout,
			timers.clearInterval === clearInterval,
			timers.setImmediate === setImmediate,
			timers.clearImmediate === clearImmediate,
			nodeTimers.setTimeout === setTimeout,
			nodeTimers.promises === require('node:timers/promises')
		];
	})())`)
	if got != "[true,true,true,true,true,true,true,true]" {
		t.Fatalf("timers module exports = %s", got)
	}
}

func TestNodeTimersPromisesSetTimeoutImmediateAndScheduler(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var timers = require('timers/promises');
		var timeoutValue = await timers.setTimeout(1, 'timeout-value');
		var immediateValue = await timers.setImmediate('immediate-value');
		await timers.scheduler.wait(1);
		await timers.scheduler.yield();
		return JSON.stringify([timeoutValue, immediateValue, typeof timers.scheduler.wait, typeof timers.scheduler.yield]);
	})()`)
	if got != `["timeout-value","immediate-value","function","function"]` {
		t.Fatalf("timers/promises values = %s", got)
	}
}

func TestNodeTimersPromisesAbort(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var timers = require('timers/promises');
		var results = [];
		var preReason = new Error('pre');
		var pre = new AbortController();
		pre.abort(preReason);
		try {
			await timers.setTimeout(1, 'x', { signal: pre.signal });
			results.push('missing-pre');
		} catch (e) {
			results.push(e.name === 'AbortError' && e.cause === preReason);
		}

		var laterReason = new Error('later');
		var later = new AbortController();
		var pending = timers.setImmediate('x', { signal: later.signal });
		later.abort(laterReason);
		try {
			await pending;
			results.push('missing-later');
		} catch (e) {
			results.push(e.name === 'AbortError' && e.cause === laterReason);
		}

		var waitReason = new Error('wait');
		var wait = new AbortController();
		var waiting = timers.scheduler.wait(50, { signal: wait.signal });
		wait.abort(waitReason);
		try {
			await waiting;
			results.push('missing-wait');
		} catch (e) {
			results.push(e.name === 'AbortError' && e.cause === waitReason);
		}
		return JSON.stringify(results);
	})()`)
	if got != "[true,true,true]" {
		t.Fatalf("timers/promises abort results = %s", got)
	}
}

func TestNodeTimersPromisesSetIntervalIteratesAndStopsOnAbort(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var reason = new Error('stop');
		var controller = new AbortController();
		var iterator = require('timers/promises').setInterval(5, 'tick', { signal: controller.signal });
		var first = await iterator.next();
		var second = await iterator.next();
		var pending = iterator.next();
		controller.abort(reason);
		var rejection = null;
		try { await pending; } catch (e) { rejection = e; }
		// The generator threw the AbortError, so it is done.
		var later = await iterator.next();
		return JSON.stringify([
			first.value === 'tick' && first.done === false,
			second.value === 'tick' && second.done === false,
			rejection !== null && rejection instanceof Error && rejection.name === 'AbortError' && rejection.code === 'ABORT_ERR' && rejection.cause === reason,
			later.done === true && later.value === undefined,
			iterator[Symbol.asyncIterator]() === iterator,
			Object.prototype.toString.call(iterator) === '[object AsyncGenerator]'
		]);
	})()`)
	if got != "[true,true,true,true,true,true]" {
		t.Fatalf("timers/promises setInterval results = %s", got)
	}
}

func TestNodeTimersPromisesRefFalse(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.unrefedPromiseSettled = false;
		require('timers/promises').setTimeout(200, 'x', { ref: false }).then(function() {
			unrefedPromiseSettled = true;
		});
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoopFor(300 * time.Millisecond); err != nil {
		t.Fatalf("ref:false timer should not keep the loop alive: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("ref:false timer kept the loop alive for %v", elapsed)
	}
	if got := mustEvalString(t, r, "String(unrefedPromiseSettled)"); got != "false" {
		t.Fatal("ref:false timer promise settled")
	}
}

func TestNodeUtilPromisifyTimers(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var util = require('util');
		var promises = require('timers/promises');
		var timeout = util.promisify(setTimeout);
		var immediate = util.promisify(setImmediate);
		if (timeout !== promises.setTimeout || immediate !== promises.setImmediate) return 'not-custom';
		return JSON.stringify([
			await timeout(1, 'timeout-value'),
			await immediate('immediate-value')
		]);
	})()`)
	if got != `["timeout-value","immediate-value"]` {
		t.Fatalf("util.promisify timers = %s", got)
	}
}

func TestWinterTCHTMLTimersStayNumericOrderedClampedAndMonotonic(t *testing.T) {
	r, err := ramune.New(ramune.WithWinterTC())
	if err != nil {
		t.Skipf("engine unavailable: %v", err)
	}
	defer r.Close()

	if err := r.Exec(`
		globalThis.htmlTimerOrder = [];
		var timeoutProbe = setTimeout(function() {}, 100);
		var intervalProbe = setInterval(function() {}, 100);
		globalThis.htmlTimerTypes = [typeof timeoutProbe, typeof intervalProbe];
		clearTimeout(timeoutProbe);
		clearInterval(intervalProbe);
		setTimeout(function() { htmlTimerOrder.push('5ms'); }, 5);
		setTimeout(function() { htmlTimerOrder.push('10ms'); }, 10);
		globalThis.htmlNestedHops = 0;
		(function hop() { if (++htmlNestedHops < 12) setTimeout(hop, 0); })();
		// If due times came from Date.now, moving the wall clock backwards
		// here would make every timer above fire late or never. The event
		// loop's monotonic clock is independent of this change.
		Date.now = function() { return 0; };
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoopFor(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(htmlTimerOrder)"); got != `["5ms","10ms"]` {
		t.Fatalf("HTML timer order = %s", got)
	}
	if got := mustEvalString(t, r, "JSON.stringify(htmlTimerTypes)"); got != `["number","number"]` {
		t.Fatalf("HTML timer handle types = %s", got)
	}
	if got := mustEvalString(t, r, "String(htmlNestedHops)"); got != "12" {
		t.Fatalf("nested hops = %s, want 12", got)
	}
	if elapsed := time.Since(start); elapsed < 16*time.Millisecond {
		t.Fatalf("nested zero-delay timers were not clamped: %v", elapsed)
	}
}

func TestNodeTimeoutOverflowUsesOneMillisecond(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.overflowTimerOrder = [];
		setTimeout(function() { overflowTimerOrder.push('overflow'); }, Math.pow(2, 32) + 100);
		setTimeout(function() { overflowTimerOrder.push('infinite'); }, Infinity);
		setTimeout(function() { overflowTimerOrder.push('sentinel'); }, 10);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(overflowTimerOrder)"); got != `["overflow","infinite","sentinel"]` {
		t.Fatalf("overflow timer order = %s", got)
	}
}

func TestNodeSetImmediateRejectsNonFunction(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalString(t, r, `(function() {
		try { setImmediate(1); return 'missing'; } catch (e) { return String(e instanceof TypeError); }
	})()`)
	if got != "true" {
		t.Fatalf("setImmediate(1) result = %s, want a TypeError", got)
	}
}

func TestNodeTimersPromisesValidationErrorsAreRejected(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var timers = require('timers/promises');
		async function rejectionOf(promise) {
			try { await promise; return null; } catch (e) { return e; }
		}
		var badOptions = [null, [], function() {}, 1];
		var results = [];
		for (var i = 0; i < badOptions.length; i++) {
			var promise = timers.setTimeout(1, 'x', badOptions[i]);
			var error = await rejectionOf(promise);
			results.push(promise instanceof Promise && error instanceof TypeError && error.code === 'ERR_INVALID_ARG_TYPE');
		}
		results.push((await rejectionOf(timers.setImmediate('x', { signal: {} }))).code === 'ERR_INVALID_ARG_TYPE');
		results.push((await rejectionOf(timers.setTimeout(1, 'x', { ref: 1 }))).code === 'ERR_INVALID_ARG_TYPE');
		var iterator = timers.setInterval(1, 'x', null);
		results.push((await rejectionOf(iterator.next())).code === 'ERR_INVALID_ARG_TYPE');
		results.push(await timers.setTimeout('1.5', 'coerced') === 'coerced');
		return JSON.stringify(results);
	})()`)
	if got != "[true,true,true,true,true,true,true,true]" {
		t.Fatalf("timers/promises validation results = %s", got)
	}
}

func TestNodeUnrefedTimerRunsWhenLoopIsOtherwiseAlive(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.unrefedWithRefOrder = [];
		setTimeout(function() { unrefedWithRefOrder.push('unref'); }, 5).unref();
		setTimeout(function() { unrefedWithRefOrder.push('ref'); }, 15);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(unrefedWithRefOrder)"); got != `["unref","ref"]` {
		t.Fatalf("unref'ed timer order = %s", got)
	}
}

func TestNodeImmediateUnrefRunsInSnapshotWithRefImmediate(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.mixedImmediateOrder = [];
		setImmediate(function() { mixedImmediateOrder.push('ref'); });
		setImmediate(function() { mixedImmediateOrder.push('unref'); }).unref();
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(mixedImmediateOrder)"); got != `["ref","unref"]` {
		t.Fatalf("mixed immediate order = %s", got)
	}
}

func TestNodeUnrefedImmediateQueuedByImmediateWaitsForOtherRefWork(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.childImmediateOrder = [];
		setImmediate(function() {
			childImmediateOrder.push('parent');
			setImmediate(function() { childImmediateOrder.push('child'); }).unref();
		});
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(childImmediateOrder)"); got != `["parent"]` {
		t.Fatalf("child immediate order = %s", got)
	}
}

func TestNodeTimersPromisesIntervalReturnFinishes(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var iterator = require('timers/promises').setInterval(1, 'x');
		var first = await iterator.next();
		var returned = await iterator.return();
		var after = await iterator.next();
		return JSON.stringify([first.value, returned.done, after.done]);
	})()`)
	if got != `["x",true,true]` {
		t.Fatalf("iterator return results = %s", got)
	}
}

func TestNodeTimersPromisesRefFalseIntervalDoesNotKeepAlive(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.unrefedIntervalIteratorSettled = false;
		var iterator = require('timers/promises').setInterval(200, 'x', { ref: false });
		iterator.next().then(function() { unrefedIntervalIteratorSettled = true; }, function() { unrefedIntervalIteratorSettled = true; });
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoopFor(300 * time.Millisecond); err != nil {
		t.Fatalf("ref:false interval should not keep the loop alive: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("ref:false interval kept the loop alive for %v", elapsed)
	}
	if got := mustEvalString(t, r, "String(unrefedIntervalIteratorSettled)"); got != "false" {
		t.Fatal("ref:false interval iterator settled")
	}
}

func TestNodeTimeoutCloseAfterFireDoesNotReviveWhenCancelled(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.cancelRefreshCount = 0;
		var target = setTimeout(function() { cancelRefreshCount++; }, 5);
		clearTimeout(target);
		target.refresh();
		setTimeout(function() {}, 15);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "String(cancelRefreshCount)"); got != "0" {
		t.Fatalf("cancelled timer ran %s times after refresh", got)
	}
}

func TestNodeTimersPromisesAbortCauseDefaultReason(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var controller = new AbortController();
		controller.abort();
		try {
			await require('timers/promises').setTimeout(1, 'x', { signal: controller.signal });
			return 'missing';
		} catch (e) {
			return JSON.stringify([e.name, e.cause === controller.signal.reason]);
		}
	})()`)
	if got != `["AbortError",true]` {
		t.Fatalf("default abort cause = %s", got)
	}
}

func TestNodeTimersPromisesIntervalAccumulatesTicks(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var timers = require('timers/promises');
		var iterator = timers.setInterval(10, 'tick');
		await iterator.next();
		await timers.setTimeout(35);
		var start = process.hrtime.bigint();
		var values = [];
		for (var i = 0; i < 3; i++) values.push((await iterator.next()).value);
		var elapsedMs = Number((process.hrtime.bigint() - start) / 1000000n);
		await iterator.return();
		return JSON.stringify([values.join(','), elapsedMs < 15]);
	})()`)
	if got != `["tick,tick,tick",true]` {
		t.Fatalf("accumulated interval results = %s", got)
	}
}

// Ticks that accumulated before an abort are still yielded; the AbortError
// comes after them, as in Node.
func TestNodeTimersPromisesIntervalYieldsAccumulatedTicksAfterAbort(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalAsyncString(t, r, `(async function() {
		var timers = require('timers/promises');
		var controller = new AbortController();
		var iterator = timers.setInterval(5, 'tick', { signal: controller.signal });
		await iterator.next();
		await timers.setTimeout(30);
		controller.abort();
		var values = [];
		var error = null;
		try {
			for (;;) {
				var result = await iterator.next();
				if (result.done) break;
				values.push(result.value);
			}
		} catch (e) { error = e; }
		return JSON.stringify([values.length >= 2, values.every(function(v) { return v === 'tick'; }), error !== null && error.code === 'ABORT_ERR']);
	})()`)
	if got != "[true,true,true]" {
		t.Fatalf("accumulated ticks after abort = %s", got)
	}
}

func TestNodeTimersPromisesSchedulerBrandCheck(t *testing.T) {
	r := newNodeTimerRuntime(t)
	defer r.Close()

	got := mustEvalString(t, r, `(function() {
		var scheduler = require('timers/promises').scheduler;
		var results = [];
		['wait', 'yield'].forEach(function(name) {
			try { scheduler[name].call({}); results.push(false); } catch (e) { results.push(e instanceof TypeError && e.code === 'ERR_INVALID_THIS'); }
		});
		return JSON.stringify(results);
	})()`)
	if got != "[true,true]" {
		t.Fatalf("scheduler brand results = %s", got)
	}
}

func TestWinterTCClearImmediateCancels(t *testing.T) {
	r, err := ramune.New(ramune.WithWinterTC())
	if err != nil {
		t.Skipf("engine unavailable: %v", err)
	}
	defer r.Close()

	if err := r.Exec(`
		globalThis.winterImmediateFired = false;
		clearImmediate(setImmediate(function() { winterImmediateFired = true; }));
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "String(winterImmediateFired)"); got != "false" {
		t.Fatal("clearImmediate did not cancel a WinterTC immediate")
	}
}

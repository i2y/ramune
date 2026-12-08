package ramune_test

import (
	"errors"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

func TestSetTimeout(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.fired = false;
		setTimeout(function() { globalThis.fired = true; }, 10);
	`); err != nil {
		t.Fatal(err)
	}

	// Before running the event loop, the callback hasn't fired.
	v, err := r.Eval("globalThis.fired")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := v.Bool()
	v.Close()
	if b {
		t.Fatal("callback should not have fired yet")
	}

	// Run the event loop.
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}

	v2, err := r.Eval("globalThis.fired")
	if err != nil {
		t.Fatal(err)
	}
	defer v2.Close()
	b2, _ := v2.Bool()
	if !b2 {
		t.Fatal("callback should have fired after RunEventLoop")
	}
}

func TestSetInterval(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.count = 0;
		var id = setInterval(function() {
			globalThis.count++;
			if (globalThis.count >= 3) clearInterval(id);
		}, 10);
	`); err != nil {
		t.Fatal(err)
	}

	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval("globalThis.count")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	n, _ := v.Float64()
	if n != 3.0 {
		t.Fatalf("got count=%f, want 3", n)
	}
}

func TestClearTimeout(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.fired = false;
		var id = setTimeout(function() { globalThis.fired = true; }, 10);
		clearTimeout(id);
	`); err != nil {
		t.Fatal(err)
	}

	// Event loop should exit immediately (no pending timers).
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval("globalThis.fired")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	b, _ := v.Bool()
	if b {
		t.Fatal("cleared timeout should not fire")
	}
}

func TestTick(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.order = [];
		setTimeout(function() { globalThis.order.push('a'); }, 0);
		setTimeout(function() { globalThis.order.push('b'); }, 50);
	`); err != nil {
		t.Fatal(err)
	}

	// First tick should fire the immediate timer.
	pending, err := r.Tick()
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("should still have pending timers")
	}

	v, err := r.Eval("JSON.stringify(globalThis.order)")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := v.GoString()
	v.Close()
	if s != `["a"]` {
		t.Fatalf("after first tick got %s, want [\"a\"]", s)
	}

	// Run the rest.
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}

	v2, err := r.Eval("JSON.stringify(globalThis.order)")
	if err != nil {
		t.Fatal(err)
	}
	defer v2.Close()
	s2, _ := v2.GoString()
	if s2 != `["a","b"]` {
		t.Fatalf("after RunEventLoop got %s, want [\"a\",\"b\"]", s2)
	}
}

func TestEvalAsync(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// EvalAsync with a setTimeout-based Promise.
	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			setTimeout(function() { resolve(42); }, 10);
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 42.0 {
		t.Fatalf("got %f, want 42", f)
	}
}

func TestEvalAsyncReject(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	_, err := r.EvalAsync(`
		new Promise(function(resolve, reject) {
			setTimeout(function() { reject(new Error('boom')); }, 10);
		})
	`)
	if err == nil {
		t.Fatal("expected error from rejected promise")
	}
	var jsErr *ramune.JSError
	if !errors.As(err, &jsErr) {
		t.Fatalf("expected *JSError, got %T: %v", err, err)
	}
	if jsErr.Message == "" {
		t.Fatal("expected non-empty error message")
	}
}

func TestEvalAsyncSyncValue(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// EvalAsync should also work with non-Promise values.
	v, err := r.EvalAsync(`1 + 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 3.0 {
		t.Fatalf("got %f, want 3", f)
	}
}

func TestSetImmediate(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// The immediates run in the check phase, which follows the poll phase
	// and comes before the timers phase: an immediate set by a timer's
	// callback runs before a timer set there, which waits for the next
	// timers phase, as in Node.js.
	if err := r.Exec(`
		globalThis.order = [];
		setTimeout(function() {
			setTimeout(function() { globalThis.order.push('timeout'); }, 0);
			setImmediate(function() { globalThis.order.push('immediate'); });
		}, 0);
	`); err != nil {
		t.Fatal(err)
	}

	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}

	v, err := r.Eval("JSON.stringify(globalThis.order)")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `["immediate","timeout"]` {
		t.Fatalf("got %s, want [\"immediate\",\"timeout\"]", s)
	}
}

func TestEventLoopTimeout(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	// setInterval without clearInterval should hit the timeout.
	if err := r.Exec(`setInterval(function() {}, 10)`); err != nil {
		t.Fatal(err)
	}

	err := r.RunEventLoopFor(100 * time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestEvalAsyncChainedPromises(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			setTimeout(function() { resolve(10); }, 10);
		}).then(function(x) {
			return x * 2;
		}).then(function(x) {
			return x + 1;
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatal(err)
	}
	if f != 21.0 {
		t.Fatalf("got %f, want 21 (10*2+1)", f)
	}
}

// HTML's event loop performs a microtask checkpoint after every task: the
// promise jobs a timer or a queued task schedules run before the next task.
func TestMicrotaskCheckpointAfterEachTask(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.order = [];
		setTimeout(function() {
			order.push('timeout 1');
			Promise.resolve().then(function() { order.push('microtask 1'); });
		}, 0);
		setTimeout(function() {
			order.push('timeout 2');
			Promise.resolve().then(function() { order.push('microtask 2'); });
		}, 0);
		setImmediate(function() {
			order.push('immediate 1');
			queueMicrotask(function() { order.push('microtask 3'); });
		});
		setImmediate(function() { order.push('immediate 2'); });
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	want := `["immediate 1","microtask 3","immediate 2","timeout 1","microtask 1","timeout 2","microtask 2"]`
	if got := mustEvalString(t, r, "JSON.stringify(order)"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// A task queued by a task, or a timer due at once, runs without the loop
// waiting for a poll interval in between.
func TestReadyTasksRunWithoutWaiting(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.hops = 0;
		(function hop() { if (++hops < 200) setImmediate(hop); })();
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("200 chained immediates took %v", elapsed)
	}
	if got := mustEvalString(t, r, "String(hops)"); got != "200" {
		t.Fatalf("hops = %s, want 200", got)
	}
}

// HTML clamps a timer set in a timer task nested more than five deep to at
// least 4 ms, so a chain of zero-delay timers does not keep the loop busy.
func TestNestedTimersAreClamped(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.hops = 0;
		(function hop() { if (++hops < 20) setTimeout(hop, 0); })();
	`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	// HTML clamps a timer to 4 ms when the timer task that sets it is nested
	// more than five deep: the timers the 7th to the 19th hop set, 13 of them.
	if elapsed := time.Since(start); elapsed < 13*4*time.Millisecond {
		t.Fatalf("20 nested zero-delay timers took %v, want at least 52ms", elapsed)
	}
	if got := mustEvalString(t, r, "String(hops)"); got != "20" {
		t.Fatalf("hops = %s, want 20", got)
	}
}

// Timers due together run the earliest due first, not in the order they were
// set, and a timer an earlier one clears does not run.
func TestTimersDueTogetherRunEarliestFirst(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.order = [];
		var cleared;
		setTimeout(function() { order.push('20ms'); }, 20);
		setTimeout(function() { order.push('10ms'); clearTimeout(cleared); }, 10);
		cleared = setTimeout(function() { order.push('cleared'); }, 15);
	`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "JSON.stringify(order)"); got != `["10ms","20ms"]` {
		t.Fatalf("got %s, want [\"10ms\",\"20ms\"]", got)
	}
}

// clearTimeout and clearInterval reach only the timers scripts set: the
// timer behind AbortSignal.timeout() is the runtime's own.
func TestClearTimeoutLeavesInternalTimers(t *testing.T) {
	r, err := ramune.New(ramune.WithWinterTC())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer r.Close()

	if err := r.Exec(`
		globalThis.aborted = false;
		var signal = AbortSignal.timeout(10);
		signal.onabort = function() { aborted = true; };
		for (var id = 0; id < 1000; id++) { clearTimeout(id); clearInterval(id); }
		setTimeout(function() {}, 50);
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	if got := mustEvalString(t, r, "String(aborted)"); got != "true" {
		t.Fatal("AbortSignal.timeout() did not abort after clearTimeout of every id")
	}
}

// TestCloseWhileEventLoopRuns closes runtimes whose event loop another
// goroutine runs: once Close has released the engine, the loop's next
// turn must not reach it.
func TestCloseWhileEventLoopRuns(t *testing.T) {
	for i := 0; i < 100; i++ {
		r := newOrSkip(t)
		if err := r.Exec(`setInterval(() => {}, 0);`); err != nil {
			r.Close()
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- r.RunEventLoop() }()
		time.Sleep(time.Duration(i%5) * time.Millisecond)
		r.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, ramune.ErrAlreadyClosed) {
				t.Fatalf("RunEventLoop: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("RunEventLoop still runs after Close")
		}
	}
}

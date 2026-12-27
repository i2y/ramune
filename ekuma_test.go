//go:build !jsc

package ramune_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// On Ekuma, MaxExecutionTime stops a running script once the runtime's time
// is up, and every later call fails because the time counts from New.
func TestEkumaMaxExecutionTime(t *testing.T) {
	r, err := ramune.New(ramune.WithResourceLimits(ramune.ResourceLimits{
		MaxExecutionTime: 200 * time.Millisecond,
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	start := time.Now()
	if _, err := r.Eval(`for (;;) {}`); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Eval of an endless loop: got %v, want an error wrapping context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the loop ran for %v under a 200ms limit", d)
	}
	if _, err := r.Eval(`1 + 1`); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Eval after the limit: got %v, want an error wrapping context.DeadlineExceeded", err)
	}
}

// On Ekuma, EvalWithContext stops a running script when its context ends.
// The Runtime is over then: every operation returns, and fails with
// ErrAlreadyClosed where it returns an error.
func TestEkumaEvalWithContextStopsScript(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	object, err := r.Eval(`({a: 1})`)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := r.EvalWithContext(ctx, `for (;;) {}`); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("EvalWithContext of an endless loop: got %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the loop ran for %v under a 100ms deadline", d)
	}

	expectOver(t, r, object, ramune.ErrAlreadyClosed)
}

// expectOver checks that operations on r, whose script was stopped, and on
// object, a value of r, fail with want or do nothing.
func expectOver(t *testing.T, r *ramune.Runtime, object *ramune.Value, want error) {
	t.Helper()
	ops := map[string]func() error{
		"Eval":            func() error { _, err := r.Eval(`1 + 1`); return err },
		"Exec":            func() error { return r.Exec(`1 + 1`) },
		"EvalWithContext": func() error { _, err := r.EvalWithContext(context.Background(), `1 + 1`); return err },
		"EvalAsync":       func() error { _, err := r.EvalAsync(`Promise.resolve(1)`); return err },
		"RunEventLoop":    func() error { return r.RunEventLoop() },
		"Tick":            func() error { _, err := r.Tick(); return err },
		"RegisterFunc":    func() error { return r.RegisterFunc("late", func([]any) (any, error) { return nil, nil }) },
		"Set":             func() error { return object.SetAttr("a", 1.0) },
	}
	for name, op := range ops {
		done := make(chan error, 1)
		go func() { done <- op() }()
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Errorf("%s: got %v, want %v", name, err, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s hangs", name)
		}
	}
	// These report no such error, on a closed Runtime either: no panic.
	_ = object.Attr("a")
	_, _ = object.Float64()
	_, _ = object.GoString()
	if err := object.Close(); err != nil {
		t.Errorf("Close of a value: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, err := r.Eval(`1`); !errors.Is(err, ramune.ErrAlreadyClosed) {
		t.Errorf("Eval after Close: got %v, want ErrAlreadyClosed", err)
	}
}

// A script that MaxExecutionTime stops in the event loop is reported by the
// loop, and the Runtime is over with the reason in each error.
func TestEkumaMaxExecutionTimeInEventLoop(t *testing.T) {
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithResourceLimits(ramune.ResourceLimits{MaxExecutionTime: 3 * time.Second}))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	object, err := r.Eval(`({a: 1})`)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Exec(`setTimeout(function() { for (;;) {} }, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err == nil {
		t.Error("RunEventLoop with a stopped timer: no error")
	}
	expectOver(t, r, object, context.DeadlineExceeded)
}

// A Go function that a script calls may run scripts too. When one of them is
// stopped, so is the script around it, and nothing panics.
func TestEkumaNestedEvalWithContextStops(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	object, err := r.Eval(`({a: 1})`)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("inner", func([]any) (any, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := r.EvalWithContext(ctx, `for (;;) {}`)
		return nil, err
	}); err != nil {
		t.Fatal(err)
	}
	if v, err := r.Eval(`try { inner() } catch (e) {} "went on"`); err == nil {
		t.Errorf("the script around a stopped one: %v, want an error", v)
	}
	expectOver(t, r, object, ramune.ErrAlreadyClosed)
}

// A panic of a Go function is the program's own, and is not taken for a
// stopped script.
func TestEkumaHostPanicGoesOn(t *testing.T) {
	if os.Getenv("RAMUNE_TEST_HOST_PANIC") != "" {
		r := newOrSkip(t)
		_ = r.RegisterFunc("boom", func([]any) (any, error) { panic("host panic") })
		_, _ = r.Eval(`boom()`)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestEkumaHostPanicGoesOn$")
	cmd.Env = append(os.Environ(), "RAMUNE_TEST_HOST_PANIC=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "host panic") {
		t.Errorf("a panic of a Go function was swallowed: %v\n%s", err, out)
	}
}

// Deep recursion throws a RangeError that the script can catch.
func TestEkumaDeepRecursion(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		function f(n) { return f(n + 1) + 1 }
		try { f(0); "no error" } catch (e) { e instanceof RangeError ? "RangeError" : String(e) }
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s := v.String(); s != "RangeError" {
		t.Errorf("got %q, want RangeError", s)
	}
}

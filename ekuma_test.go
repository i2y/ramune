//go:build ekuma

package ramune_test

import (
	"context"
	"errors"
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

// On Ekuma, EvalWithContext stops a running script when its context ends,
// and the runtime stays usable.
func TestEkumaEvalWithContextStopsScript(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := r.EvalWithContext(ctx, `for (;;) {}`); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("EvalWithContext of an endless loop: got %v, want context.DeadlineExceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("the loop ran for %v under a 100ms deadline", d)
	}

	v, err := r.Eval(`1 + 1`)
	if err != nil {
		t.Fatalf("Eval after the deadline: %v", err)
	}
	defer v.Close()
	if f, _ := v.Float64(); f != 2 {
		t.Errorf("Eval after the deadline: got %v, want 2", f)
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

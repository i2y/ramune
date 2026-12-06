//go:build !ekuma

package ramune

import (
	"io"
	"testing"
	"time"
)

// JSC's collector thread can finish a collection, and arm the
// FinalizationRegistry cleanup timer, after the engine thread went idle. The
// engine thread sleeps in the native run loop, so the cleanup runs without
// another operation: this test posts none while it waits.
func TestFinalizationRegistryCallbacksRunWhileIdle(t *testing.T) {
	r, err := New(WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	notified := make(chan struct{}, 1)
	if err := r.RegisterFunc("__frNotify", func(args []any) (any, error) {
		select {
		case notified <- struct{}{}:
		default:
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Exec(`
		const idleRegistry = new FinalizationRegistry(() => __frNotify());
		for (let i = 0; i < 3000; i++) idleRegistry.register({ i }, i);
	`); err != nil {
		t.Fatal(err)
	}
	// JSGarbageCollect only asks for a collection; JSC runs it from a timer,
	// after a delay it sizes from the heap: about 1 s on macOS, 7 s on Linux.
	r.dispatch(func() { r.jsGarbageCollect(r.ctx) })
	select {
	case <-notified:
	case <-time.After(30 * time.Second):
		t.Fatal("no FinalizationRegistry cleanup callback ran while the runtime was idle")
	}
}

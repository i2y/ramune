//go:build !ekuma

package ramune

import (
	"io"
	"testing"
	"time"
)

// A collection during an operation arms JSC's FinalizationRegistry cleanup
// timer, which the engine thread's native run loop runs once the operation
// has ended, while the engine thread waits for the next one: this test posts
// none while it waits. (Only allocation collects, inside the operation:
// JSC's collection timers are off, jscLoadedLocked.)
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
	// The registered objects die young, and the allocation after them
	// collects them before the script returns. It keeps each object
	// reachable for a while, so that the JIT cannot leave it unallocated.
	if err := r.Exec(`
		const idleRegistry = new FinalizationRegistry(() => __frNotify());
		for (let i = 0; i < 3000; i++) idleRegistry.register({ i }, i);
		let garbage = [];
		for (let i = 0; i < 200000; i++) {
			garbage.push({ i, pad: new Array(16) });
			if (garbage.length === 1000) garbage = [];
		}
	`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-notified:
	case <-time.After(10 * time.Second):
		t.Fatal("no FinalizationRegistry cleanup callback ran while the runtime was idle")
	}
}

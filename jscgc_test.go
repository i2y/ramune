//go:build !ekuma

package ramune_test

import (
	"os"
	"testing"
	"time"
)

// JSC's concurrent collector used to abort the process (SIGTRAP) when it
// scanned the engine thread while that thread ran Go code in a RegisterFunc
// callback. A large live heap makes JSC finish collections concurrently, and
// the callback keeps the thread in Go code while JSC has dropped its lock.
func TestJSCGCWhileGoCallbackRuns(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	if os.Getenv("JSC_useConcurrentGC") != "" {
		t.Skip("JSC_useConcurrentGC is set in the environment")
	}

	var spins int
	r.RegisterFunc("spin", func(args []any) (any, error) {
		for deadline := time.Now().Add(200 * time.Microsecond); time.Now().Before(deadline); {
			spins++
		}
		return nil, nil
	})
	if err := r.Exec(`globalThis.live = [];
		for (var i = 0; i < 2000000; i++) live.push({ i: i, s: 'v' + i });`); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 40; round++ {
		if err := r.Exec(`(function() {
			var garbage = [];
			for (var i = 0; i < 200; i++) {
				for (var j = 0; j < 50; j++) garbage.push({ a: [i, j, 'x' + i + j], b: new Array(64).fill(j) });
				spin();
			}
		})()`); err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("JSC_useConcurrentGC") != "" {
		t.Error("JSC_useConcurrentGC was left in the environment")
	}
}

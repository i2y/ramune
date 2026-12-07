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

	// The variables Ramune sets for JSC while it initializes (jscgc_jsc*.go).
	jscVars := []string{"JSC_useConcurrentGC", "JSC_usePollingTraps"}
	for _, name := range jscVars {
		if os.Getenv(name) != "" {
			t.Skipf("%s is set in the environment", name)
		}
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
	for _, name := range jscVars {
		if os.Getenv(name) != "" {
			t.Errorf("%s was left in the environment", name)
		}
	}
}

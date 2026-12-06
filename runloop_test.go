package ramune

import (
	"io"
	"runtime"
	"testing"
	"time"
)

// JavaScriptCore runs FinalizationRegistry cleanup from the engine thread's
// run loop (runloop_jsc_*.go); Ekuma runs it after Go's garbage collector.
func TestFinalizationRegistryCallbacksRun(t *testing.T) {
	if !testBackendEkuma && runtime.GOOS != "darwin" {
		t.Skip("Ramune does not run JavaScriptCore's run loop on this platform yet")
	}
	r, err := New(WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(`
		globalThis.__frCalls = 0;
		globalThis.__fr = new FinalizationRegistry(() => { globalThis.__frCalls++; });
		globalThis.__frChurn = () => {
			for (let i = 0; i < 20000; i++) __fr.register({ i, pad: new Array(16) }, i);
		};
	`); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if err := r.Exec("__frChurn()"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		v, err := r.Eval("__frCalls")
		if err != nil {
			t.Fatal(err)
		}
		n, err := v.Float64()
		v.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
	}
	t.Fatal("no FinalizationRegistry cleanup callback ran")
}

package ramune_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// An fs callback is Node's MakeCallback: process.nextTick callbacks it
// queues run before the promise reactions it queues. This holds both for
// the nodefs port and for the legacy polyfill Windows uses.
func TestFSCallbackNextTickBeforePromise(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	file := filepath.Join(t.TempDir(), "ordering.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := r.EvalAsync(`new Promise(function(resolve, reject) {
		var fs = require('fs');
		var out = [];
		fs.stat(` + strconvJSON(file) + `, function() {
			Promise.resolve().then(function() { out.push('promise'); });
			process.nextTick(function() { out.push('tick'); });
			setImmediate(function() {
				out.push('immediate');
				resolve(out.join(','));
			});
		});
	})`)
	if err != nil {
		t.Fatalf("EvalAsync failed: %v", err)
	}
	defer v.Close()
	got, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if want := "tick,promise,immediate"; got != want {
		t.Fatalf("callback order: got %q, want %q", got, want)
	}
}

// strconvJSON is a tiny JSON string quoting helper for the script above.
func strconvJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

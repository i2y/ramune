package ramune

import "testing"

func TestOSNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "os", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "os", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func TestProcessNodeCorpus2(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "process", "cases2.js", "node2.json", "pinned_ekuma2.json")
	} else {
		runNodeCorpus(t, "process", "cases2.js", "node2.json", "pinned_jsc2.json")
	}
}

// TestNodePlatform checks process.platform's names: Node's, where they
// differ from Go's.
func TestNodePlatform(t *testing.T) {
	for goos, want := range map[string]string{
		"windows": "win32",
		"solaris": "sunos",
		"illumos": "sunos",
		"darwin":  "darwin",
		"linux":   "linux",
		"freebsd": "freebsd",
		"openbsd": "openbsd",
		"netbsd":  "netbsd",
		"aix":     "aix",
		"android": "android",
	} {
		if got := nodePlatform(goos); got != want {
			t.Errorf("nodePlatform(%q) = %q, want %q", goos, got, want)
		}
	}
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(`process.platform + ' ' + require('os').platform()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	if want := guessPlatform() + " " + guessPlatform(); got != want {
		t.Errorf("process.platform and os.platform() = %q, want %q", got, want)
	}
}

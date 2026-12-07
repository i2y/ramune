package ramune

import (
	"runtime"
	"testing"
)

func TestChildProcessNodeCorpus1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("corpus spawns shell commands")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "child_process", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "child_process", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func TestChildProcessNodeCorpus2(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("corpus spawns shell commands")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "child_process", "cases2.js", "node2.json", "pinned_ekuma2.json")
	} else {
		runNodeCorpus(t, "child_process", "cases2.js", "node2.json", "pinned_jsc2.json")
	}
}

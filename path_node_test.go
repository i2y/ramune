package ramune

import (
	"runtime"
	"testing"
)

func TestPathNodeCorpus1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's paths relative to the working directory are those of a POSIX host")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "path", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "path", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

package ramune

import (
	"runtime"
	"testing"
)

func TestReadlineNodeCorpus1(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fs cases use the ported POSIX file system")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "readline", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "readline", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

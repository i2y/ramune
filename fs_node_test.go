package ramune

import (
	"testing"

	"github.com/i2y/ramune/internal/nodefs"
)

func TestFsNodeCorpus1(t *testing.T) {
	if !nodefs.Supported {
		t.Skip("require('fs') is the polyfill where internal/nodefs has no port of libuv's file system")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "fs", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "fs", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

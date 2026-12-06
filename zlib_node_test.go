package ramune

import "testing"

func TestZlibNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "zlib", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "zlib", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

package ramune

import "testing"

func TestSharedArrayBufferNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "sharedarraybuffer", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "sharedarraybuffer", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

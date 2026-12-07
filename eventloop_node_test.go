package ramune

import "testing"

func TestEventLoopNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "eventloop", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "eventloop", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

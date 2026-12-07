package ramune

import "testing"

func TestLocksNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "locks", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "locks", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

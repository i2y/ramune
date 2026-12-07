package ramune

import "testing"

func TestAssertNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "assert", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "assert", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

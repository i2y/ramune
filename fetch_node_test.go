package ramune

import "testing"

func TestFetchNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "fetch", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "fetch", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

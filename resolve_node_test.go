package ramune

import "testing"

func TestResolveNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "resolve", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "resolve", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

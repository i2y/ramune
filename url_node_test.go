package ramune

import "testing"

func TestURLNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "url", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "url", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

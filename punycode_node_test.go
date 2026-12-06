package ramune

import "testing"

func TestPunycodeNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "punycode", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "punycode", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

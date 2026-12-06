package ramune

import "testing"

func TestModuleNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "module", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "module", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

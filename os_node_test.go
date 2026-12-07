package ramune

import "testing"

func TestOSNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "os", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "os", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func TestProcessNodeCorpus2(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "process", "cases2.js", "node2.json", "pinned_ekuma2.json")
	} else {
		runNodeCorpus(t, "process", "cases2.js", "node2.json", "pinned_jsc2.json")
	}
}

package ramune

import "testing"

func TestEnvNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "env", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "env", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

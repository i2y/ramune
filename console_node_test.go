package ramune

import "testing"

func TestConsoleNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "console", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "console", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

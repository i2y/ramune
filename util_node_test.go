package ramune

import "testing"

func TestUtilNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "util", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "util", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

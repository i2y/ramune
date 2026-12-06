package ramune

import "testing"

func TestImportNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "import", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "import", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

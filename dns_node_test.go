package ramune

import "testing"

func TestDNSNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "dns", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "dns", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

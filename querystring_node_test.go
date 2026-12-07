package ramune

import "testing"

func TestQueryStringNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "querystring", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "querystring", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

package ramune

import "testing"

func TestWebMessagingNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "webmessaging", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "webmessaging", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

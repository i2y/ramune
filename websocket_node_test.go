package ramune

import "testing"

func TestWebSocketNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "websocket", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "websocket", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

package ramune

import "testing"

func TestDiagnosticsChannelNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "diagnostics_channel", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "diagnostics_channel", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

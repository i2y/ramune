package ramune

import "testing"

func TestNetNodeCorpus1(t *testing.T) {
	if !nodeNetPorted {
		t.Skip("require('net') is Node's where the Unix stream translation is built (darwin, linux)")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "net", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "net", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

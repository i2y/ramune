package ramune

import "testing"

func TestHTTPNodeCorpus1(t *testing.T) {
	if !nodeNetPorted {
		t.Skip("require('http') is Node's where Node's net is (darwin, linux)")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "http", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "http", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

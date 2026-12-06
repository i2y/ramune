package ramune

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func readBufferTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "buffer", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func runBufferCorpus(t *testing.T, corpus, nodeJSON, pinnedJSON string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("corpus spawns printf/cat and writes temporary files")
	}
	casesPath, err := filepath.Abs(filepath.Join("testdata", "buffer", corpus))
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	r, err := New(NodeCompat(), WithStdout(&stdout), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec("process.argv[2] = " + strconv.Quote(casesPath) + ";"); err != nil {
		t.Fatalf("set corpus path: %v", err)
	}
	if err := r.Exec(string(readBufferTestdata(t, "run.js"))); err != nil {
		t.Fatalf("run harness: %v", err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatalf("run event loop: %v", err)
	}
	var got []any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("harness output is not JSON: %v\n%s", err, stdout.String())
	}
	var want []any
	if err := json.Unmarshal(readBufferTestdata(t, nodeJSON), &want); err != nil {
		t.Fatalf("node fixture: %v", err)
	}
	type pinnedResult struct {
		Result any    `json:"result"`
		Reason string `json:"reason"`
	}
	pinned := map[string]pinnedResult{}
	if err := json.Unmarshal(readBufferTestdata(t, pinnedJSON), &pinned); err != nil {
		t.Fatalf("pinned fixture: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("result count got %d, want %d", len(got), len(want))
	}
	mismatches := 0
	for i := range want {
		expected := want[i]
		if pin, ok := pinned[strconv.Itoa(i)]; ok {
			expected = pin.Result
		}
		gotJSON, _ := json.Marshal(got[i])
		wantJSON, _ := json.Marshal(expected)
		if !bytes.Equal(gotJSON, wantJSON) {
			mismatches++
			t.Errorf("case %d mismatch\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}
	if mismatches != 0 {
		t.Fatalf("%d corpus mismatches", mismatches)
	}
}

func TestBufferNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runBufferCorpus(t, "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runBufferCorpus(t, "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

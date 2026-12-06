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

func readTestdata(t *testing.T, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// runNodeCorpus runs the cases in testdata/<dir>/<corpus> with the harness
// testdata/buffer/run.js and compares each result with Node's, which
// `node run.js <corpus>` wrote to <nodeJSON>, or with the result <pinnedJSON>
// gives, with its reason, for a case where Ramune differs.
func runNodeCorpus(t *testing.T, dir, corpus, nodeJSON, pinnedJSON string) {
	t.Helper()
	casesPath, err := filepath.Abs(filepath.Join("testdata", dir, corpus))
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	r, err := New(NodeCompat(), WithStdout(&stdout), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	// The harness exits once its output is written, which inside a test
	// would end the test binary.
	if err := r.Exec("process.exit = function() {}; process.argv[2] = " + strconv.Quote(casesPath) + ";"); err != nil {
		t.Fatalf("set corpus path: %v", err)
	}
	if err := r.Exec(string(readTestdata(t, "buffer", "run.js"))); err != nil {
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
	if err := json.Unmarshal(readTestdata(t, dir, nodeJSON), &want); err != nil {
		t.Fatalf("node fixture: %v", err)
	}
	type pinnedResult struct {
		Result any    `json:"result"`
		Reason string `json:"reason"`
	}
	pinned := map[string]pinnedResult{}
	if err := json.Unmarshal(readTestdata(t, dir, pinnedJSON), &pinned); err != nil {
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
	if runtime.GOOS == "windows" {
		t.Skip("corpus spawns printf/cat and writes temporary files")
	}
	if testBackendEkuma {
		runNodeCorpus(t, "buffer", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "buffer", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

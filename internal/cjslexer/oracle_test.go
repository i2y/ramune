package cjslexer

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestParseMatchesNode compares Parse with Node.js's own merve lexer for every
// file in a corpus. To make an oracle, run:
//
//	node --expose-internals --no-warnings internal/cjslexer/testdata/oracle.js <dir> > oracle.jsonl
//
// and set RAMUNE_CJS_LEXER_ORACLE to the oracle file and
// RAMUNE_CJS_LEXER_CORPUS to <dir>.
func TestParseMatchesNode(t *testing.T) {
	oraclePath := os.Getenv("RAMUNE_CJS_LEXER_ORACLE")
	corpusDir := os.Getenv("RAMUNE_CJS_LEXER_CORPUS")
	if oraclePath == "" || corpusDir == "" {
		t.Skip("RAMUNE_CJS_LEXER_ORACLE and RAMUNE_CJS_LEXER_CORPUS are not set")
	}

	oracleFile, err := os.Open(oraclePath)
	if err != nil {
		t.Fatalf("open oracle: %v", err)
	}
	defer oracleFile.Close()

	type oracleLine struct {
		File      string   `json:"file"`
		Exports   []string `json:"exports"`
		Reexports []string `json:"reexports"`
	}
	type parseResult struct {
		exports   []string
		reexports []string
	}

	scanner := bufio.NewScanner(oracleFile)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	files := 0
	mismatches := 0
	var details string
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var entry oracleLine
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("decode oracle line %d: %v", files+1, err)
		}
		files++

		source, err := os.ReadFile(filepath.Join(corpusDir, filepath.FromSlash(entry.File)))
		if err != nil {
			t.Fatalf("read corpus file %q: %v", entry.File, err)
		}
		exports, reexports, ok := Parse(string(source))
		if !ok {
			exports, reexports = nil, nil
		} else {
			exports = dedupeFirst(exports)
		}
		got := parseResult{exports: canonicalStrings(exports), reexports: canonicalStrings(reexports)}
		want := parseResult{exports: canonicalStrings(entry.Exports), reexports: canonicalStrings(entry.Reexports)}

		if !reflect.DeepEqual(got, want) {
			mismatches++
			if mismatches <= 20 {
				details += fmt.Sprintf("\n%s: got exports=%q reexports=%q, want exports=%q reexports=%q",
					entry.File, got.exports, got.reexports, want.exports, want.reexports)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan oracle: %v", err)
	}
	if mismatches != 0 {
		t.Fatalf("%d of %d files mismatch%s", mismatches, files, details)
	}
	t.Logf("%d files match", files)
}

func canonicalStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func dedupeFirst(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, value := range in {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

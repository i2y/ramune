package ramune

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"
)

// TestParsePackageJSONNode checks parsePackageJSON against what Node's
// package.json reader makes of each text of testdata/packagejson/node1.json,
// which testdata/packagejson/gen.js writes, but for the texts of
// pinned1.json: the local Node links simdjson 5.3.0, whose parser rejects
// more malformed texts than 5.1.1, which Node v26.14.0 bundles and
// parsePackageJSON follows.
func TestParsePackageJSONNode(t *testing.T) {
	var entries []struct {
		Text   *string         `json:"text"`
		Base64 string          `json:"base64"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(readTestdata(t, "packagejson", "node1.json"), &entries); err != nil {
		t.Fatal(err)
	}
	var pinned map[string]struct {
		Result json.RawMessage `json:"result"`
		Reason string          `json:"reason"`
	}
	if err := json.Unmarshal(readTestdata(t, "packagejson", "pinned1.json"), &pinned); err != nil {
		t.Fatal(err)
	}
	mismatches := 0
	for i, entry := range entries {
		data := []byte(nil)
		if entry.Text != nil {
			data = []byte(*entry.Text)
		} else {
			var err error
			if data, err = base64.StdEncoding.DecodeString(entry.Base64); err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
		}
		var got any = "invalid"
		if c, ok := parsePackageJSON("/p/package.json", data); ok {
			fields := c.serialize()
			got = []any{fields[0], fields[1], fields[2], fields[3], fields[4], fields[6]}
		}
		expected := entry.Result
		if pin, ok := pinned[strconv.Itoa(i)]; ok {
			expected = pin.Result
		}
		var want any
		if err := json.Unmarshal(expected, &want); err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if !bytes.Equal(gotJSON, wantJSON) {
			mismatches++
			t.Errorf("case %d %q:\ngot:  %s\nwant: %s", i, data, gotJSON, wantJSON)
		}
	}
	if mismatches != 0 {
		t.Fatalf("%d of %d texts differ from Node", mismatches, len(entries))
	}
}

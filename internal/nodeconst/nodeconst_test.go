package nodeconst

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// nodeFixture is what testdata/gen.js prints.
type nodeFixture struct {
	Version  string  `json:"version"`
	OS       [][]any `json:"os"`
	Dlopen   [][]any `json:"dlopen"`
	Errno    [][]any `json:"errno"`
	Signals  [][]any `json:"signals"`
	Priority [][]any `json:"priority"`
	Fs       [][]any `json:"fs"`
	UVMap    [][]any `json:"uvMap"`
	UVKeys   [][]any `json:"uvKeys"`
}

// constants returns the [name, value] entries of a fixture list whose value
// is a number.
func constants(t *testing.T, list [][]any) []Constant {
	t.Helper()
	var out []Constant
	for _, e := range list {
		if len(e) != 2 {
			t.Fatalf("malformed entry %v", e)
		}
		if v, ok := e[1].(float64); ok {
			out = append(out, Constant{e[0].(string), int64(v)})
		}
	}
	return out
}

// TestNodeFixture compares the tables of the platform the test runs on with
// what Node holds there, for the platforms with a fixture.
func TestNodeFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/node_" + runtime.GOOS + ".json")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no fixture of Node on %s", runtime.GOOS)
	}
	if err != nil {
		t.Fatal(err)
	}
	var node nodeFixture
	if err := json.Unmarshal(b, &node); err != nil {
		t.Fatal(err)
	}
	if node.Version != "v26.14.0" {
		t.Fatalf("the fixture is of Node %s, the tables of v26.14.0", node.Version)
	}
	tables := Current()
	if tables == nil {
		t.Fatal("no tables")
	}
	for _, c := range []struct {
		name string
		got  []Constant
		want [][]any
	}{
		{"os", tables.OS, node.OS},
		{"dlopen", tables.Dlopen, node.Dlopen},
		{"errno", tables.Errno, node.Errno},
		{"signals", tables.Signals, node.Signals},
		{"priority", tables.Priority, node.Priority},
		{"fs", tables.Fs, node.Fs},
	} {
		if want := constants(t, c.want); !slices.Equal(c.got, want) {
			t.Errorf("%s:\n got %v\nwant %v", c.name, c.got, want)
		}
	}

	// The binding's UV_ properties, in UV_ERRNO_MAP's order.
	var keys []Constant
	for _, c := range constants(t, node.UVKeys) {
		if name, ok := strings.CutPrefix(c.Name, "UV_"); ok {
			keys = append(keys, Constant{name, c.Value})
		}
	}
	var uv []Constant
	for _, e := range tables.UV {
		uv = append(uv, Constant{e.Name, e.Value})
	}
	if !slices.Equal(uv, keys) {
		t.Errorf("uv codes:\n got %v\nwant %v", uv, keys)
	}

	// getErrorMap(): a Map from code to [name, message], in the map's order.
	var got [][]any
	for _, e := range tables.UV {
		got = append(got, []any{float64(e.Value), e.Name, e.Message})
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(node.UVMap)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("uv map:\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

// TestUVCodes checks that no two of libuv's errors have one code, which
// libuv's uv_err_name_r and uv_strerror_r, switches over the codes, need.
func TestUVCodes(t *testing.T) {
	tables := Current()
	if tables == nil {
		t.Skip("no tables")
	}
	seen := map[int64]string{}
	for _, e := range tables.UV {
		if name, ok := seen[e.Value]; ok {
			t.Errorf("%s and %s are both %d", name, e.Name, e.Value)
		}
		seen[e.Value] = e.Name
	}
}

// TestJSON checks the form of JSON's parts.
func TestJSON(t *testing.T) {
	var fsPart [][2]any
	var osPart map[string][][2]any
	var uvPart [][3]any
	for _, p := range []struct {
		name string
		into any
	}{{"fs", &fsPart}, {"os", &osPart}, {"uv", &uvPart}} {
		text, ok := JSON(p.name)
		if !ok {
			t.Fatalf("no part %q", p.name)
		}
		if err := json.Unmarshal([]byte(text), p.into); err != nil {
			t.Fatalf("%s: %v", p.name, err)
		}
	}
	if _, ok := JSON("crypto"); ok {
		t.Error("a part crypto")
	}
	for _, key := range []string{"os", "dlopen", "errno", "signals", "priority"} {
		if _, ok := osPart[key]; !ok {
			t.Errorf("os has no %q", key)
		}
	}
	tables := Current()
	if tables == nil {
		tables = &Tables{}
	}
	if len(fsPart) != len(tables.Fs) || len(osPart["errno"]) != len(tables.Errno) || len(uvPart) != len(tables.UV) {
		t.Errorf("fs %d, errno %d, uv %d entries; want %d, %d, %d",
			len(fsPart), len(osPart["errno"]), len(uvPart), len(tables.Fs), len(tables.Errno), len(tables.UV))
	}
}

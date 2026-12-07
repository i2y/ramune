package nodepath

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// nodeResults is testdata/node.json, which testdata/gen.js writes with
// Node: each function's result for each input.
type nodeResults struct {
	Node  string            `json:"node"`
	Cwd   map[string]string `json:"cwd"`
	Env   map[string]string `json:"env"`
	Posix flavorResults     `json:"posix"`
	Win32 flavorResults     `json:"win32"`
}

type flavorResults struct {
	Normalize  [][2]string     `json:"normalize"`
	IsAbsolute []stringAndBool `json:"isAbsolute"`
	Dirname    [][2]string     `json:"dirname"`
	Basename   [][2]string     `json:"basename"`
	Extname    [][2]string     `json:"extname"`
	Join       []listAndString `json:"join"`
	Resolve    []listAndString `json:"resolve"`
	// OddCwd holds, for working directories that are empty or not
	// absolute, resolve's results for a few lists.
	OddCwd []oddCwdResults `json:"oddCwd"`
}

type stringAndBool struct {
	input string
	want  bool
}

func (e *stringAndBool) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&e.input, &e.want})
}

type listAndString struct {
	args []string
	want string
}

func (e *listAndString) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&e.args, &e.want})
}

type oddCwdResults struct {
	cwd     string
	results []listAndString
}

func (e *oddCwdResults) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&e.cwd, &e.results})
}

func loadNodeResults(t *testing.T) *nodeResults {
	t.Helper()
	b, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var results nodeResults
	if err := json.Unmarshal(b, &results); err != nil {
		t.Fatal(err)
	}
	if len(results.Posix.Resolve) == 0 || len(results.Win32.Resolve) == 0 {
		t.Fatal("testdata/node.json has no results")
	}
	return &results
}

// resolve runs Resolve as Ramune's loader does (nodecompat.go): when Node
// reads a working directory, it hands Resolve the one Node would read,
// with process.cwd() returning cwd and process.env holding env.
func resolve(t *testing.T, p Path, args []string, cwd string, env map[string]string) string {
	t.Helper()
	resolved, device, ok := p.Resolve(args, nil)
	if ok {
		return resolved
	}
	if !p.win32 && device != "" {
		t.Errorf("posix.resolve(%q) asks for device %q", args, device)
	}
	dir := cwd
	if device != "" {
		// path.win32.resolve: the drive's directory, unless it is on another
		// drive.
		if d := env["="+device]; d != "" {
			dir = d
		}
		if !strings.EqualFold(dir[:min(2, len(dir))], device) && len(dir) > 2 && dir[2] == '\\' {
			dir = device + `\`
		}
	}
	resolved, _, ok = p.Resolve(args, &dir)
	if !ok {
		t.Fatalf("resolve(%q) with directory %q did not finish", args, dir)
	}
	return resolved
}

func TestNodeResults(t *testing.T) {
	results := loadNodeResults(t)
	for _, flavor := range []struct {
		name    string
		path    Path
		results flavorResults
	}{
		{"posix", Posix, results.Posix},
		{"win32", Win32, results.Win32},
	} {
		t.Run(flavor.name, func(t *testing.T) {
			p, r := flavor.path, flavor.results
			for _, functions := range []struct {
				name    string
				fn      func(string) string
				entries [][2]string
			}{
				{"normalize", p.Normalize, r.Normalize},
				{"dirname", p.Dirname, r.Dirname},
				{"basename", p.Basename, r.Basename},
				{"extname", p.Extname, r.Extname},
			} {
				for _, e := range functions.entries {
					if got := functions.fn(e[0]); got != e[1] {
						t.Errorf("%s.%s(%q) = %q, Node gives %q", flavor.name, functions.name, e[0], got, e[1])
					}
				}
			}
			for _, e := range r.IsAbsolute {
				if got := p.IsAbsolute(e.input); got != e.want {
					t.Errorf("%s.isAbsolute(%q) = %v, Node gives %v", flavor.name, e.input, got, e.want)
				}
			}
			for _, e := range r.Join {
				if got := p.Join(e.args); got != e.want {
					t.Errorf("%s.join(%q) = %q, Node gives %q", flavor.name, e.args, got, e.want)
				}
			}
			for _, e := range r.Resolve {
				if got := resolve(t, p, e.args, results.Cwd[flavor.name], results.Env); got != e.want {
					t.Errorf("%s.resolve(%q) = %q, Node gives %q", flavor.name, e.args, got, e.want)
				}
			}
			for _, odd := range r.OddCwd {
				for _, e := range odd.results {
					if got := resolve(t, p, e.args, odd.cwd, results.Env); got != e.want {
						t.Errorf("%s.resolve(%q) in %q = %q, Node gives %q", flavor.name, e.args, odd.cwd, got, e.want)
					}
				}
			}
		})
	}
}

// TestResolveReadsDirectoryOnlyWhereNodeDoes checks that Resolve asks for
// a working directory exactly where Node's path.resolve reads one.
func TestResolveReadsDirectoryOnlyWhereNodeDoes(t *testing.T) {
	for _, c := range []struct {
		path   Path
		args   []string
		device string // "-" when Node reads none
	}{
		{Posix, nil, ""},
		{Posix, []string{"."}, ""},
		{Posix, []string{"a"}, ""},
		{Posix, []string{"/a", "b"}, "-"},
		{Posix, []string{"a", "/b"}, "-"},
		{Posix, []string{"/a", ""}, "-"},
		{Win32, nil, ""},
		{Win32, []string{"a"}, ""},
		{Win32, []string{`\a`}, ""},
		{Win32, []string{`C:\a`}, "-"},
		{Win32, []string{`c:a`}, "c:"},
		{Win32, []string{`C:\a`, `D:b`}, "D:"},
		{Win32, []string{`D:b`, `\\s\h\x`}, "-"},
		{Win32, []string{`\\s\h`}, "-"},
		{Win32, []string{`\\.\pipe`}, "-"},
	} {
		resolved, device, ok := c.path.Resolve(c.args, nil)
		switch {
		case c.device == "-" && !ok:
			t.Errorf("win32=%v resolve(%q) asks for device %q's directory", c.path.win32, c.args, device)
		case c.device != "-" && ok:
			t.Errorf("win32=%v resolve(%q) = %q without the directory", c.path.win32, c.args, resolved)
		case c.device != "-" && device != c.device:
			t.Errorf("win32=%v resolve(%q) asks for device %q, want %q", c.path.win32, c.args, device, c.device)
		}
	}
}

func TestSeparators(t *testing.T) {
	if Posix.Sep() != "/" || Posix.Delimiter() != ":" || Win32.Sep() != `\` || Win32.Delimiter() != ";" {
		t.Errorf("sep and delimiter: posix %q %q, win32 %q %q", Posix.Sep(), Posix.Delimiter(), Win32.Sep(), Win32.Delimiter())
	}
}

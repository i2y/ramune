package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallTreesAsNpm installs the dependency graphs of the layout tests
// with Ramune and with npm (RAMUNE_NPM names its command, e.g. npm), both
// from the same fake registry, step by step, and compares the trees: npm's
// package-lock.json with node_modules. It is how those tests' layouts were
// made.
func TestInstallTreesAsNpm(t *testing.T) {
	npm := os.Getenv("RAMUNE_NPM")
	if npm == "" {
		t.Skip("RAMUNE_NPM is not set")
	}
	overrides := map[string]map[string]string{"send@0.18.0": {"debug": "2.6.9", "ms": "2.1.3"}, "finalhandler@1.2.0": {"debug": "2.6.9"},
		"debug@2.6.9": {"ms": "2.0.0"}, "ms@2.0.0": nil, "ms@2.1.1": nil, "ms@2.1.2": nil, "ms@2.1.3": nil}
	for _, sc := range []struct {
		name  string
		pkgs  map[string]map[string]string
		steps []string
	}{
		{"override every dependency", overrides, []string{`{"dependencies": {"debug": "2.6.9"}, "overrides": {"ms": "2.1.3"}}`}},
		{"override under a package", overrides, []string{`{"dependencies": {"send": "0.18.0", "ms": "2.0.0"}, "overrides": {"send": {"ms": "2.1.1"}}}`}},
		{"override the most specific set", overrides, []string{`{"dependencies": {"debug": "2.6.9", "send": "0.18.0"}, "overrides": {"send": {"ms": "2.1.2"}}}`}},
		{"override versions of a key", overrides, []string{`{"dependencies": {"debug": "2.6.9", "send": "0.18.0"}, "overrides": {"ms@2.0.0": "2.1.1"}}`}},
		{"override with a reference", overrides, []string{`{"dependencies": {"debug": "2.6.9"}, "devDependencies": {"ms": "2.1.2"}, "overrides": {"ms": "$ms"}}`}},
		{"override with dot and nested rules", overrides, []string{`{"dependencies": {"send": "0.18.0"}, "overrides": {"debug": {".": "2.6.9", "ms": "2.1.1"}}}`}},
		{"conflicting override sets", overrides, []string{`{"dependencies": {"send": "0.18.0", "finalhandler": "1.2.0"}, "overrides": {"send": {"ms": "2.1.1"}, "finalhandler": {"ms": "2.1.2"}}}`}},
		{"override of a direct dependency", overrides, []string{`{"dependencies": {"ms": "2.0.0"}, "overrides": {"ms": "2.1.3"}}`}},
		{"overrides added and removed", overrides, []string{
			`{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}}`,
			`{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}, "overrides": {"send": {"debug": {"ms": "2.1.1"}}, "ms@2.1.3": "2.1.2"}}`,
			`{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}}`,
		}},
		{"dedupe after replacing at the root",
			map[string]map[string]string{"x@1.0.0": {"c": "1.0.0"}, "x@2.0.0": {"c": "^2.0.0"}, "y@1.0.0": {"c": "2.0.0"}, "c@1.0.0": nil, "c@2.0.0": nil},
			[]string{`{"dependencies": {"x": "1.0.0", "y": "1.0.0"}}`, `{"dependencies": {"x": "2.0.0", "y": "1.0.0"}}`}},
		{"replacement prunes an invalid dependency",
			map[string]map[string]string{"a@1.0.0": {"b": "1.0.0"}, "a@2.0.0": {"b": "2.0.0"}, "b@1.0.0": nil, "b@2.0.0": nil},
			[]string{`{"dependencies": {"a": "2.0.0"}}`, `{"dependencies": {"a": "1.0.0"}}`}},
		{"replacement prunes a dependency of the old version only",
			map[string]map[string]string{"a@1.0.0": {"d": "1.0.0"}, "a@2.0.0": {"c": "2.0.0"}, "d@1.0.0": {"c": "1.0.0"}, "c@1.0.0": nil, "c@2.0.0": nil},
			[]string{`{"dependencies": {"a": "2.0.0"}}`, `{"dependencies": {"a": "1.0.0"}}`}},
		{"replacement keeps a dependency another package needs",
			map[string]map[string]string{"a@1.0.0": {"b": "1.0.0"}, "a@2.0.0": {"b": "2.0.0"}, "e@1.0.0": {"b": "^2.0.0"}, "b@1.0.0": nil, "b@2.0.0": nil},
			[]string{`{"dependencies": {"a": "2.0.0", "e": "1.0.0"}}`, `{"dependencies": {"a": "1.0.0", "e": "1.0.0"}}`}},
	} {
		t.Run(sc.name, func(t *testing.T) {
			r := newFakeRegistry(t)
			for id, deps := range sc.pkgs {
				name, version, _ := strings.Cut(id, "@")
				r.add(name, version, &fakePkg{deps: deps})
			}
			rdir, ndir, cache := t.TempDir(), t.TempDir(), t.TempDir()
			for i, pj := range sc.steps {
				for _, dir := range []string{rdir, ndir} {
					if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pj), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				var got, want string
				if _, err := Install(t.Context(), Options{Dir: rdir}); err != nil {
					got = "error"
				} else {
					got = fmt.Sprint(layout(t, rdir))
				}
				cmd := exec.Command(npm, "install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund",
					"--no-update-notifier", "--registry", r.srv.URL+"/", "--cache", cache)
				cmd.Dir = ndir
				// npm reads no configuration of the environment's.
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Logf("step %d: npm: %v\n%s", i+1, err, out)
					want = "error"
				} else {
					want = fmt.Sprint(npmLockLayout(t, ndir))
				}
				if got != want {
					t.Errorf("step %d:\n ramune %s\n    npm %s", i+1, got, want)
				}
			}
		})
	}
}

// npmLockLayout returns the packages of npm's package-lock.json as
// location → name@version.
func npmLockLayout(t *testing.T, dir string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "package-lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var lock struct {
		Packages map[string]struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for loc, p := range lock.Packages {
		if loc == "" {
			continue
		}
		name := p.Name
		if name == "" {
			name = loc[strings.LastIndex(loc, "node_modules/")+len("node_modules/"):]
		}
		out[loc] = name + "@" + p.Version
	}
	return out
}

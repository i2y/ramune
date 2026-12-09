package registry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The layouts these tests want are npm 11.21.3's for the same dependency
// graphs of real packages (send@0.18.0, finalhandler@1.2.0, debug@2.6.9
// and ms), which the fake registry reduces to what overrides act on, and
// for the fake registry's graphs (TestInstallTreesAsNpm).

func overrideRegistry(t *testing.T) *fakeRegistry {
	r := newFakeRegistry(t)
	r.add("send", "0.18.0", &fakePkg{deps: map[string]string{"debug": "2.6.9", "ms": "2.1.3"}})
	r.add("finalhandler", "1.2.0", &fakePkg{deps: map[string]string{"debug": "2.6.9"}})
	r.add("debug", "2.6.9", &fakePkg{deps: map[string]string{"ms": "2.0.0"}})
	for _, v := range []string{"2.0.0", "2.1.1", "2.1.2", "2.1.3"} {
		r.add("ms", v, nil)
	}
	return r
}

func TestInstallOverridesEveryDependency(t *testing.T) {
	r := overrideRegistry(t)
	dir := writeProject(t, `{"dependencies": {"debug": "2.6.9"}, "overrides": {"ms": "2.1.3"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug": "debug@2.6.9",
		"node_modules/ms":    "ms@2.1.3",
	})
	// The lockfile records the dependency as the package gives it, as
	// npm's does.
	if got := readLock(t, dir).Packages["node_modules/debug"].Dependencies["ms"]; got != "2.0.0" {
		t.Fatalf("lockfile: debug's ms is %q", got)
	}
	before := len(r.requests)
	if res := install(t, Options{Dir: dir}); res.Added+res.Changed+res.Removed != 0 || len(r.requests) != before {
		t.Fatalf("second install: %+v, %d requests", res, len(r.requests)-before)
	}
}

func TestInstallOverridesUnderAPackage(t *testing.T) {
	overrideRegistry(t)
	// Only what send needs, directly or not, gets ms@2.1.1.
	dir := writeProject(t, `{"dependencies": {"send": "0.18.0", "ms": "2.0.0"}, "overrides": {"send": {"ms": "2.1.1"}}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                 "debug@2.6.9",
		"node_modules/debug/node_modules/ms": "ms@2.1.1",
		"node_modules/ms":                    "ms@2.0.0",
		"node_modules/send":                  "send@0.18.0",
		"node_modules/send/node_modules/ms":  "ms@2.1.1",
	})
}

func TestInstallOverridesTheMostSpecificSet(t *testing.T) {
	overrideRegistry(t)
	// debug is the project's dependency and send's: it takes the rules
	// under send, the more specific set, as Arborist's nodes do.
	dir := writeProject(t, `{"dependencies": {"debug": "2.6.9", "send": "0.18.0"}, "overrides": {"send": {"ms": "2.1.2"}}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug": "debug@2.6.9",
		"node_modules/ms":    "ms@2.1.2",
		"node_modules/send":  "send@0.18.0",
	})
}

func TestInstallOverridesVersionsOfAKey(t *testing.T) {
	overrideRegistry(t)
	// The rule is for the dependencies on ms whose range meets 2.0.0:
	// debug's, not send's.
	dir := writeProject(t, `{"dependencies": {"debug": "2.6.9", "send": "0.18.0"}, "overrides": {"ms@2.0.0": "2.1.1"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                "debug@2.6.9",
		"node_modules/ms":                   "ms@2.1.1",
		"node_modules/send":                 "send@0.18.0",
		"node_modules/send/node_modules/ms": "ms@2.1.3",
	})
}

func TestInstallOverridesWithAReference(t *testing.T) {
	overrideRegistry(t)
	dir := writeProject(t, `{"dependencies": {"debug": "2.6.9"}, "devDependencies": {"ms": "2.1.2"}, "overrides": {"ms": "$ms"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug": "debug@2.6.9",
		"node_modules/ms":    "ms@2.1.2",
	})
}

func TestInstallOverridesDotAndNestedRules(t *testing.T) {
	overrideRegistry(t)
	dir := writeProject(t, `{"dependencies": {"send": "0.18.0"}, "overrides": {"debug": {".": "2.6.9", "ms": "2.1.1"}}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                 "debug@2.6.9",
		"node_modules/debug/node_modules/ms": "ms@2.1.1",
		"node_modules/ms":                    "ms@2.1.3",
		"node_modules/send":                  "send@0.18.0",
	})
}

func TestInstallOverridesConflictingSets(t *testing.T) {
	overrideRegistry(t)
	// debug comes to the tree under finalhandler's rules; send's, which
	// conflict with them, cannot apply to it, so Arborist leaves send's
	// edge to debug invalid, and Ramune warns.
	dir := writeProject(t, `{"dependencies": {"send": "0.18.0", "finalhandler": "1.2.0"}, "overrides": {"send": {"ms": "2.1.1"}, "finalhandler": {"ms": "2.1.2"}}}`)
	res := install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                "debug@2.6.9",
		"node_modules/finalhandler":         "finalhandler@1.2.0",
		"node_modules/ms":                   "ms@2.1.2",
		"node_modules/send":                 "send@0.18.0",
		"node_modules/send/node_modules/ms": "ms@2.1.1",
	})
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "debug") || !strings.Contains(res.Warnings[0], "send@0.18.0") {
		t.Fatalf("warnings: %q", res.Warnings)
	}
}

func TestInstallOverridesAddedAndRemoved(t *testing.T) {
	overrideRegistry(t)
	dir := writeProject(t, `{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                "debug@2.6.9",
		"node_modules/ms":                   "ms@2.0.0",
		"node_modules/send":                 "send@0.18.0",
		"node_modules/send/node_modules/ms": "ms@2.1.3",
	})
	// The lockfile's tree gets the rules added...
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}, "overrides": {"send": {"debug": {"ms": "2.1.1"}}, "ms@2.1.3": "2.1.2"}}`), 0o644)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                "debug@2.6.9",
		"node_modules/ms":                   "ms@2.1.1",
		"node_modules/send":                 "send@0.18.0",
		"node_modules/send/node_modules/ms": "ms@2.1.2",
	})
	// ...and loses them: debug's ms@2.0.0 cannot replace the root's
	// ms@2.1.1 and nests; send's ms@2.1.3 then replaces it at the root and
	// the copy under send, which it can stand in for, goes.
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies": {"send": "0.18.0", "debug": "2.6.9"}}`), 0o644)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/debug":                 "debug@2.6.9",
		"node_modules/debug/node_modules/ms": "ms@2.0.0",
		"node_modules/ms":                    "ms@2.1.3",
		"node_modules/send":                  "send@0.18.0",
	})
}

func TestInstallRefusesOverridingADirectDependency(t *testing.T) {
	overrideRegistry(t)
	dir := writeProject(t, `{"dependencies": {"ms": "2.0.0"}, "overrides": {"ms": "2.1.3"}}`)
	_, err := Install(context.Background(), Options{Dir: dir})
	if err == nil || err.Error() != "Override for ms@2.0.0 conflicts with direct dependency" {
		t.Fatalf("err = %v", err)
	}
	// The same spec, or a reference to it, is allowed.
	for _, pkg := range []string{
		`{"dependencies": {"ms": "2.1.3"}, "overrides": {"ms": "2.1.3"}}`,
		`{"dependencies": {"ms": "2.1.3"}, "overrides": {"ms": "$ms"}}`,
	} {
		dir := writeProject(t, pkg)
		install(t, Options{Dir: dir})
		wantLayout(t, dir, map[string]string{"node_modules/ms": "ms@2.1.3"})
	}
}

func TestOverrideSetParse(t *testing.T) {
	parse := func(src string) (*overrideSet, error) {
		v, err := parseJSON([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return parseOverrides(v, &manifest{})
	}
	s, err := parse(`{"b": "1", "@s/a@^2.0.0": {"c@npm:d@1": "2", ".": ""}, "e@ latest ": {}}`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range s.ruleset() {
		got = append(got, r.key+"|"+r.name+"|"+r.keySpec+"|"+r.value)
	}
	want := "b|b|*|1 @s/a@^2.0.0|@s/a|^2.0.0|* e@ latest |e|latest|latest"
	if strings.Join(got, " ") != want {
		t.Fatalf("rules:\n got %q\nwant %q", strings.Join(got, " "), want)
	}
	c := s.byKey["@s/a@^2.0.0"].children[0]
	if c.name != "c" || c.keySpec != "npm:d@1" || c.value != "2" {
		t.Fatalf("nested rule %+v", c)
	}
	for src, msg := range map[string]string{
		`{"./x": "1"}`:    "Override without name: ./x",
		`{"a": null}`:     `invalid override "a": null`,
		`{"a": {".": 1}}`: `invalid override "a": its value must be a string`,
	} {
		if _, err := parse(src); err == nil || err.Error() != msg {
			t.Errorf("%s: err = %v, want %s", src, err, msg)
		}
	}
	if s, err := parse(`{}`); s != nil || err != nil {
		t.Fatalf("empty overrides: %v, %v", s, err)
	}
}

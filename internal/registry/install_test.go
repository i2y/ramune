package registry

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// fakePkg is a version of a package the fake registry serves.
type fakePkg struct {
	deps, optDeps, peerDeps map[string]string
	peerOptional            []string
	os, cpu                 []string
	bin                     any
	bundled                 []string
	files                   map[string]string
	modes                   map[string]int64
	deprecated              string
	engines                 map[string]string
	corrupt                 bool
}

type fakeRegistry struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	pkgs     map[string]map[string]*fakePkg
	tags     map[string]map[string]string
	requests map[string]int
	// seen is each request as "host path authorization".
	seen []string
	// token, when set, is the bearer token packument requests need.
	token string
	// tarballBase, when set, replaces the server's URL in tarball URLs.
	tarballBase string
	// prefixes are path prefixes the server serves below as well.
	prefixes []string
}

// newFakeRegistryServer starts a fake registry without making it the
// configured one.
func newFakeRegistryServer(t *testing.T) *fakeRegistry {
	r := &fakeRegistry{t: t, pkgs: map[string]map[string]*fakePkg{}, tags: map[string]map[string]string{}, requests: map[string]int{}}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	return r
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	r := newFakeRegistryServer(t)
	// Both spellings, as the client reads either; on Windows they are one
	// variable, whose names are case-insensitive.
	t.Setenv("NPM_CONFIG_REGISTRY", r.srv.URL)
	t.Setenv("npm_config_registry", r.srv.URL)
	isolateNPMConfig(t)
	return r
}

// isolateNPMConfig keeps the developer's npm configuration from the
// tests: npm_config_* variables (npm sets them for scripts) are emptied,
// which npm reads as unset, the user's and global npmrc files are files
// that do not exist, no builtin npmrc is found, and no proxy is set.
func isolateNPMConfig(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); len(k) > 11 && strings.EqualFold(k[:11], "npm_config_") && !strings.EqualFold(k, "npm_config_registry") {
			t.Setenv(k, "")
		}
	}
	dir := t.TempDir()
	for _, k := range []string{"npm_config_userconfig", "npm_config_globalconfig"} {
		t.Setenv(k, filepath.Join(dir, k))
		t.Setenv(strings.ToUpper(k), filepath.Join(dir, k))
	}
	for _, k := range []string{"https_proxy", "http_proxy", "proxy", "no_proxy"} {
		t.Setenv(k, "")
		t.Setenv(strings.ToUpper(k), "")
	}
	lookPath := npmLookPath
	npmLookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	t.Cleanup(func() { npmLookPath = lookPath })
}

func (r *fakeRegistry) add(name, version string, p *fakePkg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pkgs[name] == nil {
		r.pkgs[name] = map[string]*fakePkg{}
	}
	if p == nil {
		p = &fakePkg{}
	}
	r.pkgs[name][version] = p
}

func (r *fakeRegistry) tag(name, tag, version string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tags[name] == nil {
		r.tags[name] = map[string]string{}
	}
	r.tags[name][tag] = version
}

func (r *fakeRegistry) packageJSON(name, version string, p *fakePkg) map[string]any {
	m := map[string]any{"name": name, "version": version}
	if p.deps != nil {
		m["dependencies"] = p.deps
	}
	if p.optDeps != nil {
		m["optionalDependencies"] = p.optDeps
	}
	if p.peerDeps != nil {
		m["peerDependencies"] = p.peerDeps
	}
	if len(p.peerOptional) > 0 {
		meta := map[string]any{}
		for _, n := range p.peerOptional {
			meta[n] = map[string]bool{"optional": true}
		}
		m["peerDependenciesMeta"] = meta
	}
	if p.os != nil {
		m["os"] = p.os
	}
	if p.cpu != nil {
		m["cpu"] = p.cpu
	}
	if p.bin != nil {
		m["bin"] = p.bin
	}
	if p.bundled != nil {
		m["bundleDependencies"] = p.bundled
	}
	if p.engines != nil {
		m["engines"] = p.engines
	}
	return m
}

func (r *fakeRegistry) tarball(name, version string, p *fakePkg) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	pj, _ := json.Marshal(r.packageJSON(name, version, p))
	files := map[string]string{"package.json": string(pj), "index.js": fmt.Sprintf("module.exports = %q;\n", name+"@"+version)}
	for f, c := range p.files {
		files[f] = c
	}
	names := make([]string, 0, len(files))
	for f := range files {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		mode := int64(0o644)
		if m, ok := p.modes[f]; ok {
			mode = m
		}
		tw.WriteHeader(&tar.Header{Name: "package/" + f, Mode: mode, Size: int64(len(files[f])), Typeflag: tar.TypeReg})
		tw.Write([]byte(files[f]))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func tarballName(name, version string) string {
	base := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		base = name[i+1:]
	}
	return base + "-" + version + ".tgz"
}

func (r *fakeRegistry) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := strings.TrimPrefix(req.URL.EscapedPath(), "/")
	r.requests[path]++
	r.seen = append(r.seen, req.Host+" "+path+" "+req.Header.Get("Authorization"))
	for _, p := range r.prefixes {
		if rest, ok := strings.CutPrefix(path, p); ok {
			path = rest
			break
		}
	}
	if name, file, ok := strings.Cut(path, "/-/"); ok {
		name = strings.Replace(name, "%2f", "/", 1)
		for version, p := range r.pkgs[name] {
			if tarballName(name, version) == file {
				data := r.tarball(name, version, p)
				if p.corrupt {
					data = append(data, 0)
				}
				w.Write(data)
				return
			}
		}
		http.NotFound(w, req)
		return
	}
	if r.token != "" && req.Header.Get("Authorization") != "Bearer "+r.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	name := strings.Replace(path, "%2f", "/", 1)
	versions := r.pkgs[name]
	if versions == nil {
		http.NotFound(w, req)
		return
	}
	doc := map[string]any{"name": name}
	vs := map[string]any{}
	var latest *semVer
	for version, p := range versions {
		m := r.packageJSON(name, version, p)
		data := r.tarball(name, version, p)
		sum := sha512.Sum512(data)
		m["dist"] = map[string]string{
			"tarball":   r.tarballURL() + "/" + strings.Replace(name, "/", "%2f", 1) + "/-/" + tarballName(name, version),
			"integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:]),
		}
		if p.deprecated != "" {
			m["deprecated"] = p.deprecated
		}
		vs[version] = m
		if v, err := parseVersion(version, false); err == nil && len(v.prerelease) == 0 && (latest == nil || compareVersions(v, latest) > 0) {
			latest = v
		}
	}
	tags := map[string]string{}
	if latest != nil {
		tags["latest"] = latest.version
	}
	for k, v := range r.tags[name] {
		tags[k] = v
	}
	doc["dist-tags"] = tags
	doc["versions"] = vs
	w.Header().Set("Content-Type", "application/vnd.npm.install-v1+json")
	json.NewEncoder(w).Encode(doc)
}

func (r *fakeRegistry) tarballURL() string {
	if r.tarballBase != "" {
		return r.tarballBase
	}
	return r.srv.URL
}

func writeProject(t *testing.T, pkg string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func install(t *testing.T, opts Options) *Result {
	t.Helper()
	res, err := Install(context.Background(), opts)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	return res
}

// layout returns node_modules' packages as location → name@version.
func layout(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for loc, a := range scanNodeModules(filepath.Join(dir, "node_modules")) {
		switch {
		case a.link != "":
			out[loc] = "-> " + filepath.ToSlash(a.link)
		case a.notDir:
			out[loc] = "file"
		default:
			out[loc] = a.name + "@" + a.version
		}
	}
	return out
}

func wantLayout(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	got := layout(t, dir)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("node_modules:\n got %v\nwant %v", got, want)
	}
}

func readLock(t *testing.T, dir string) *lockfile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, LockfileName))
	if err != nil {
		t.Fatal(err)
	}
	var lf lockfile
	if err := json.Unmarshal(data, &lf); err != nil {
		t.Fatal(err)
	}
	return &lf
}

func TestInstallNestsConflictingVersions(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("chalk", "4.1.2", &fakePkg{deps: map[string]string{"ansi-styles": "^4.1.0", "supports-color": "^7.1.0"}})
	r.add("ansi-styles", "4.3.0", nil)
	r.add("ansi-styles", "6.2.1", nil)
	r.add("supports-color", "7.2.0", nil)
	dir := writeProject(t, `{"dependencies": {"chalk": "^4", "ansi-styles": "^6"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/ansi-styles":                    "ansi-styles@6.2.1",
		"node_modules/chalk":                          "chalk@4.1.2",
		"node_modules/chalk/node_modules/ansi-styles": "ansi-styles@4.3.0",
		"node_modules/supports-color":                 "supports-color@7.2.0",
	})
	lf := readLock(t, dir)
	if lf.Version != 2 || lf.Packages["node_modules/chalk/node_modules/ansi-styles"].Version != "4.3.0" {
		t.Fatalf("lockfile: %+v", lf.Packages)
	}
	// A second install with the lockfile changes nothing and fetches no
	// packument.
	before := len(r.requests)
	res := install(t, Options{Dir: dir})
	if res.Added+res.Changed+res.Removed != 0 {
		t.Fatalf("second install changed node_modules: %+v", res)
	}
	if len(r.requests) != before {
		t.Fatalf("second install made requests: %v", r.requests)
	}
}

func TestInstallDedupesToHighestSatisfying(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"c": "^1.0.0"}})
	r.add("b", "1.0.0", &fakePkg{deps: map[string]string{"c": "^1.1.0"}})
	r.add("c", "1.0.0", nil)
	r.add("c", "1.1.0", nil)
	r.add("c", "1.2.0", nil)
	r.add("c", "2.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"a": "1", "b": "1"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/a": "a@1.0.0",
		"node_modules/b": "b@1.0.0",
		"node_modules/c": "c@1.2.0",
	})
}

func TestInstallReplacesWhenEveryDependentAccepts(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"c": "^1.0.0"}})
	r.add("c", "1.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"a": "1"}}`)
	install(t, Options{Dir: dir})
	r.add("b", "1.0.0", &fakePkg{deps: map[string]string{"c": "^1.2.0"}})
	r.add("c", "1.2.0", nil)
	r.add("x", "1.0.0", &fakePkg{deps: map[string]string{"c": "1.0.0"}})
	install(t, Options{Dir: dir, Add: []string{"b"}})
	wantLayout(t, dir, map[string]string{
		"node_modules/a": "a@1.0.0",
		"node_modules/b": "b@1.0.0",
		"node_modules/c": "c@1.2.0",
	})
	// x pins c@1.0.0, which the root's c no longer is: x gets its own.
	install(t, Options{Dir: dir, Add: []string{"x"}})
	wantLayout(t, dir, map[string]string{
		"node_modules/a":                "a@1.0.0",
		"node_modules/b":                "b@1.0.0",
		"node_modules/c":                "c@1.2.0",
		"node_modules/x":                "x@1.0.0",
		"node_modules/x/node_modules/c": "c@1.0.0",
	})
}

func TestInstallExplicitAddReplacesRootVersion(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"c": "^1.0.0"}})
	r.add("c", "1.5.0", nil)
	r.add("c", "2.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"a": "1"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{"node_modules/a": "a@1.0.0", "node_modules/c": "c@1.5.0"})
	// Adding c@2 puts it at the root; a gets its c@1 nested.
	res := install(t, Options{Dir: dir, Add: []string{"c@2"}})
	if fmt.Sprint(res.Saved) != "[c@2.0.0]" {
		t.Fatalf("saved %v", res.Saved)
	}
	wantLayout(t, dir, map[string]string{
		"node_modules/a":                "a@1.0.0",
		"node_modules/a/node_modules/c": "c@1.5.0",
		"node_modules/c":                "c@2.0.0",
	})
	data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	// The file was on one line, so it stays on one line, as npm keeps it.
	if string(data) != `{"dependencies":{"a":"1","c":"^2.0.0"}}` {
		t.Fatalf("package.json:\n%s", data)
	}
}

func TestInstallPeerDependencyBesideDependent(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("wrapper", "1.0.0", &fakePkg{deps: map[string]string{"plugin": "^1.0.0"}})
	r.add("plugin", "1.0.0", &fakePkg{peerDeps: map[string]string{"host": "^2.0.0", "maybe": "*"}, peerOptional: []string{"maybe"}})
	r.add("host", "2.1.0", nil)
	r.add("maybe", "1.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"wrapper": "1"}}`)
	res := install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/host":    "host@2.1.0",
		"node_modules/plugin":  "plugin@1.0.0",
		"node_modules/wrapper": "wrapper@1.0.0",
	})
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	lf := readLock(t, dir)
	if !lf.Packages["node_modules/host"].Peer || lf.Packages["node_modules/plugin"].Peer {
		t.Fatalf("peer flags: %+v %+v", lf.Packages["node_modules/host"], lf.Packages["node_modules/plugin"])
	}
}

func TestInstallSkipsOptionalForOtherPlatforms(t *testing.T) {
	r := newFakeRegistry(t)
	other := "linux"
	if runtime.GOOS == "linux" {
		other = "darwin"
	}
	r.add("tool", "1.0.0", &fakePkg{optDeps: map[string]string{"tool-native-other": "1.0.0", "tool-native-here": "1.0.0"}})
	r.add("tool-native-other", "1.0.0", &fakePkg{os: []string{other}, deps: map[string]string{"only-for-other": "1"}})
	r.add("only-for-other", "1.0.0", nil)
	r.add("tool-native-here", "1.0.0", &fakePkg{os: []string{"!" + other}})
	dir := writeProject(t, `{"dependencies": {"tool": "1"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/tool":             "tool@1.0.0",
		"node_modules/tool-native-here": "tool-native-here@1.0.0",
	})
	lf := readLock(t, dir)
	for _, loc := range []string{"node_modules/tool-native-other", "node_modules/only-for-other"} {
		if e := lf.Packages[loc]; e == nil || !e.Optional {
			t.Fatalf("%s is not an optional lockfile entry: %+v", loc, e)
		}
	}
	if e := lf.Packages["node_modules/tool-native-other"]; fmt.Sprint(e.OS) != "["+other+"]" {
		t.Fatalf("os not recorded: %+v", e)
	}
}

func TestInstallRefusesRequiredPackageForOtherPlatform(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("native", "1.0.0", &fakePkg{os: []string{"plan9"}})
	dir := writeProject(t, `{"dependencies": {"native": "1"}}`)
	_, err := Install(context.Background(), Options{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "unsupported platform for native@1.0.0") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err == nil {
		t.Fatal("node_modules was made")
	}
}

func TestInstallBinsAndModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no .bin links on Windows")
	}
	r := newFakeRegistry(t)
	r.add("cli", "1.0.0", &fakePkg{
		bin:   map[string]string{"cli": "bin/cli.js", "../evil": "../../x"},
		files: map[string]string{"bin/cli.js": "#!/usr/bin/env node\n", "native/tool": "binary", "lib/a.js": ""},
		modes: map[string]int64{"native/tool": 0o755, "lib/a.js": 0o600},
	})
	r.add("single", "1.0.0", &fakePkg{bin: "main.js", files: map[string]string{"main.js": ""}})
	dir := writeProject(t, `{"dependencies": {"cli": "1", "single": "1"}}`)
	install(t, Options{Dir: dir})
	nm := filepath.Join(dir, "node_modules")
	for file, want := range map[string]os.FileMode{
		"cli/bin/cli.js":  0o755,
		"cli/native/tool": 0o755,
		"cli/lib/a.js":    0o644,
		"cli/index.js":    0o644,
		"single/main.js":  0o755,
	} {
		fi, err := os.Stat(filepath.Join(nm, file))
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm() &^ 0o022; got != want&^0o022 {
			t.Errorf("%s: mode %o, want %o", file, fi.Mode().Perm(), want)
		}
	}
	links := map[string]string{}
	entries, _ := os.ReadDir(filepath.Join(nm, ".bin"))
	for _, e := range entries {
		dest, _ := os.Readlink(filepath.Join(nm, ".bin", e.Name()))
		links[e.Name()] = dest
	}
	want := map[string]string{"cli": "../cli/bin/cli.js", "evil": "../cli/x", "single": "../single/main.js"}
	if fmt.Sprint(links) != fmt.Sprint(want) {
		t.Fatalf(".bin = %v, want %v", links, want)
	}
	// Removing the package removes its links.
	install(t, Options{Dir: dir, Remove: []string{"cli"}})
	entries, _ = os.ReadDir(filepath.Join(nm, ".bin"))
	if len(entries) != 1 || entries[0].Name() != "single" {
		t.Fatalf(".bin after remove: %v", entries)
	}
}

func TestInstallRemovesAndPrunes(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"a-dep": "1"}})
	r.add("a-dep", "1.0.0", nil)
	r.add("b", "1.0.0", nil)
	dir := writeProject(t, `{
  "name": "app",
  "dependencies": {
    "a": "1",
    "b": "1"
  }
}
`)
	install(t, Options{Dir: dir})
	os.MkdirAll(filepath.Join(dir, "node_modules", "stray"), 0o755)
	os.MkdirAll(filepath.Join(dir, "node_modules", ".cache", "x"), 0o755)
	res := install(t, Options{Dir: dir, Remove: []string{"a"}})
	if res.Removed != 3 {
		t.Fatalf("removed %d, want 3 (a, a-dep, stray)", res.Removed)
	}
	wantLayout(t, dir, map[string]string{"node_modules/b": "b@1.0.0"})
	if _, err := os.Stat(filepath.Join(dir, "node_modules", ".cache", "x")); err != nil {
		t.Fatal("a dot directory of node_modules was removed")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if string(data) != "{\n  \"name\": \"app\",\n  \"dependencies\": {\n    \"b\": \"1\"\n  }\n}\n" {
		t.Fatalf("package.json:\n%s", data)
	}
	if lf := readLock(t, dir); len(lf.Packages) != 1 {
		t.Fatalf("lockfile: %v", lf.Packages)
	}
	// Removing the last dependency removes the emptied object, as npm
	// does.
	install(t, Options{Dir: dir, Remove: []string{"b"}})
	data, _ = os.ReadFile(filepath.Join(dir, "package.json"))
	if string(data) != "{\n  \"name\": \"app\"\n}\n" {
		t.Fatalf("package.json:\n%s", data)
	}
}

func TestInstallReplacesChangedVersion(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"b": "1"}})
	r.add("a", "2.0.0", &fakePkg{deps: map[string]string{"b": "2"}})
	r.add("b", "1.0.0", nil)
	r.add("b", "2.0.0", nil)
	r.add("z", "1.0.0", &fakePkg{deps: map[string]string{"b": "1"}})
	dir := writeProject(t, `{"dependencies": {"a": "^1", "z": "1"}}`)
	install(t, Options{Dir: dir})
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies": {"a": "^2", "z": "1"}}`), 0o644)
	res := install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/a":                "a@2.0.0",
		"node_modules/a/node_modules/b": "b@2.0.0",
		"node_modules/b":                "b@1.0.0",
		"node_modules/z":                "z@1.0.0",
	})
	if res.Changed != 1 || res.Added != 1 {
		t.Fatalf("result %+v", res)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "node_modules", "a", "index.js"))
	if !strings.Contains(string(data), "a@2.0.0") {
		t.Fatalf("a's files are not 2.0.0's: %s", data)
	}
}

// The layouts of the next two tests are npm 11.21.3's for the same steps
// from the same fake registry (TestInstallTreesAsNpm).

func TestInstallDedupesAfterReplacingAtTheRoot(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("x", "1.0.0", &fakePkg{deps: map[string]string{"c": "1.0.0"}})
	r.add("x", "2.0.0", &fakePkg{deps: map[string]string{"c": "^2.0.0"}})
	r.add("y", "1.0.0", &fakePkg{deps: map[string]string{"c": "2.0.0"}})
	r.add("c", "1.0.0", nil)
	r.add("c", "2.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"x": "1.0.0", "y": "1.0.0"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/c":                "c@1.0.0",
		"node_modules/x":                "x@1.0.0",
		"node_modules/y":                "y@1.0.0",
		"node_modules/y/node_modules/c": "c@2.0.0",
	})
	// x@2 needs c@2, which replaces c@1 at the root; the copy under y is
	// then the same package, and goes.
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"dependencies": {"x": "2.0.0", "y": "1.0.0"}}`), 0o644)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/c": "c@2.0.0",
		"node_modules/x": "x@2.0.0",
		"node_modules/y": "y@1.0.0",
	})
}

// A package that replaces another takes the packages only the old one
// needed out of the tree at once, as npm's PlaceDep does, so what the new
// one needs can go where they were: an older version, which cannot replace
// a newer one above the place it must nest in, would else nest.
func TestInstallReplacementPrunesWhatOnlyTheOldVersionNeeded(t *testing.T) {
	for _, tc := range []struct {
		name          string
		pkgs          map[string]map[string]string
		before, after string
		want          map[string]string
	}{{
		// b@2, which a@2 needed and a@1 does not accept.
		name:   "an invalid dependency",
		pkgs:   map[string]map[string]string{"a@1.0.0": {"b": "1.0.0"}, "a@2.0.0": {"b": "2.0.0"}, "b@1.0.0": nil, "b@2.0.0": nil},
		before: `{"dependencies": {"a": "2.0.0"}}`,
		after:  `{"dependencies": {"a": "1.0.0"}}`,
		want:   map[string]string{"node_modules/a": "a@1.0.0", "node_modules/b": "b@1.0.0"},
	}, {
		// c@2, which a@2 needed and a@1 does not depend on: d's c@1 takes
		// its place.
		name:   "a dependency of the old version only",
		pkgs:   map[string]map[string]string{"a@1.0.0": {"d": "1.0.0"}, "a@2.0.0": {"c": "2.0.0"}, "d@1.0.0": {"c": "1.0.0"}, "c@1.0.0": nil, "c@2.0.0": nil},
		before: `{"dependencies": {"a": "2.0.0"}}`,
		after:  `{"dependencies": {"a": "1.0.0"}}`,
		want:   map[string]string{"node_modules/a": "a@1.0.0", "node_modules/c": "c@1.0.0", "node_modules/d": "d@1.0.0"},
	}, {
		// e still needs b@2, which stays; a@1's b@1 nests.
		name:   "a dependency another package needs",
		pkgs:   map[string]map[string]string{"a@1.0.0": {"b": "1.0.0"}, "a@2.0.0": {"b": "2.0.0"}, "e@1.0.0": {"b": "^2.0.0"}, "b@1.0.0": nil, "b@2.0.0": nil},
		before: `{"dependencies": {"a": "2.0.0", "e": "1.0.0"}}`,
		after:  `{"dependencies": {"a": "1.0.0", "e": "1.0.0"}}`,
		want:   map[string]string{"node_modules/a": "a@1.0.0", "node_modules/a/node_modules/b": "b@1.0.0", "node_modules/b": "b@2.0.0", "node_modules/e": "e@1.0.0"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRegistry(t)
			for id, deps := range tc.pkgs {
				name, version, _ := strings.Cut(id, "@")
				r.add(name, version, &fakePkg{deps: deps})
			}
			dir := writeProject(t, tc.before)
			install(t, Options{Dir: dir})
			os.WriteFile(filepath.Join(dir, "package.json"), []byte(tc.after), 0o644)
			install(t, Options{Dir: dir})
			wantLayout(t, dir, tc.want)
		})
	}
}

// npm links each workspace into node_modules and installs its
// dependencies; a project with workspaces is refused before anything is
// written, where its workspaces were ignored.
func TestInstallRefusesWorkspaces(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", nil)
	for pkg, msg := range map[string]string{
		`{"dependencies": {"a": "1"}, "workspaces": ["packages/*"]}`:             "package.json declares workspaces (packages/*), which ramune install does not support",
		`{"dependencies": {"a": "1"}, "workspaces": {"packages": ["x", "y/*"]}}`: "package.json declares workspaces (x, y/*), which ramune install does not support",
		`{"dependencies": {"a": "1"}, "workspaces": "packages/*"}`:               "package.json: workspaces config expects an Array",
		`{"dependencies": {"a": "1"}, "workspaces": {"nohoist": ["x"]}}`:         "package.json: workspaces config expects an Array",
	} {
		dir := writeProject(t, pkg)
		if _, err := Install(context.Background(), Options{Dir: dir, Add: []string{"a"}}); err == nil || err.Error() != msg {
			t.Errorf("%s: err = %v, want %s", pkg, err, msg)
		}
		if data, _ := os.ReadFile(filepath.Join(dir, "package.json")); string(data) != pkg {
			t.Errorf("%s: package.json changed: %s", pkg, data)
		}
		for _, f := range []string{"node_modules", LockfileName} {
			if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
				t.Errorf("%s: %s written", pkg, f)
			}
		}
	}
	// No patterns are no workspaces, as for npm.
	dir := writeProject(t, `{"dependencies": {"a": "1"}, "workspaces": []}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{"node_modules/a": "a@1.0.0"})
}

func TestInstallKeepsVersion1LockfilePins(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", nil)
	r.add("a", "1.1.0", nil)
	dir := writeProject(t, `{"dependencies": {"a": "^1.0.0"}}`)
	os.WriteFile(filepath.Join(dir, LockfileName), []byte(`{"version":1,"packages":{"a@1.0.0":{"name":"a","version":"1.0.0","integrity":"","tarball":"x"}}}`), 0o644)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{"node_modules/a": "a@1.0.0"})
	if lf := readLock(t, dir); lf.Version != 2 || lf.Packages["node_modules/a"].Version != "1.0.0" {
		t.Fatalf("lockfile %+v", lf)
	}
}

func TestInstallReinstallsWhatItDidNotPutThere(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", nil)
	dir := writeProject(t, `{"dependencies": {"a": "1"}}`)
	pkgDir := filepath.Join(dir, "node_modules", "a")
	os.MkdirAll(pkgDir, 0o755)
	os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"a","version":"1.0.0"}`), 0o644)
	res := install(t, Options{Dir: dir})
	if res.Changed != 1 {
		t.Fatalf("result %+v", res)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "index.js")); err != nil {
		t.Fatal("a was not installed again")
	}
}

func TestAddSavesAsNpmExactDev(t *testing.T) {
	r := newFakeRegistry(t)
	for _, v := range []string{"1.0.0", "1.2.3", "1.3.0", "2.0.0"} {
		r.add("a", v, nil)
		r.add("b", v, nil)
		r.add("c", v, nil)
		r.add("d", v, nil)
	}
	r.add("zz", "1.0.0", nil)
	r.tag("a", "next", "2.0.0")
	dir := writeProject(t, "{\r\n    \"name\": \"app\",\r\n    \"version\": \"1.0.0\",\r\n    \"dependencies\": {\r\n        \"zz\": \"*\",\r\n        \"d\": \"1\"\r\n    },\r\n    \"scripts\": {}\r\n}\r\n")
	res := install(t, Options{Dir: dir, Add: []string{"a@next", "b@~1.2.0", "c@>=1.2"}})
	if fmt.Sprint(res.Saved) != "[a@2.0.0 b@1.2.3 c@2.0.0]" {
		t.Fatalf("saved %v", res.Saved)
	}
	install(t, Options{Dir: dir, Add: []string{"d@1.2.3"}, SaveType: "dev", SaveExact: true})
	data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	want := "{\r\n    \"name\": \"app\",\r\n    \"version\": \"1.0.0\",\r\n    \"dependencies\": {\r\n        \"a\": \"^2.0.0\",\r\n        \"b\": \"~1.2.0\",\r\n        \"c\": \"^2.0.0\",\r\n        \"zz\": \"*\"\r\n    },\r\n    \"scripts\": {},\r\n    \"devDependencies\": {\r\n        \"d\": \"1.2.3\"\r\n    }\r\n}\r\n"
	if string(data) != want {
		t.Fatalf("package.json:\n%q\nwant\n%q", data, want)
	}
}

func TestAddToMissingPackageJSON(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", nil)
	dir := t.TempDir()
	install(t, Options{Dir: dir, Add: []string{"a"}})
	data, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if string(data) != "{\n  \"dependencies\": {\n    \"a\": \"^1.0.0\"\n  }\n}\n" {
		t.Fatalf("package.json:\n%s", data)
	}
}

func TestInstallRejectsBadIntegrity(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{corrupt: true})
	dir := writeProject(t, `{"dependencies": {"a": "1"}}`)
	_, err := Install(context.Background(), Options{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "integrity check failed") {
		t.Fatalf("err = %v", err)
	}
	wantLayout(t, dir, map[string]string{})
	if _, err := os.Stat(filepath.Join(dir, LockfileName)); err == nil {
		t.Fatal("the lockfile was written")
	}
}

func TestInstallAlias(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("string-width", "4.2.3", nil)
	r.add("string-width", "5.1.2", nil)
	r.add("cliui", "8.0.0", &fakePkg{deps: map[string]string{"string-width": "^5.1.2", "string-width-cjs": "npm:string-width@^4.2.0"}})
	dir := writeProject(t, `{"dependencies": {"cliui": "8"}}`)
	install(t, Options{Dir: dir})
	wantLayout(t, dir, map[string]string{
		"node_modules/cliui":            "cliui@8.0.0",
		"node_modules/string-width":     "string-width@5.1.2",
		"node_modules/string-width-cjs": "string-width@4.2.3",
	})
	if e := readLock(t, dir).Packages["node_modules/string-width-cjs"]; e.Name != "string-width" {
		t.Fatalf("alias entry %+v", e)
	}
	install(t, Options{Dir: dir})
}

func TestInstallCycleOfConflictingVersions(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"b": "1"}})
	r.add("b", "1.0.0", &fakePkg{deps: map[string]string{"a": "2"}})
	r.add("a", "2.0.0", &fakePkg{deps: map[string]string{"b": "2"}})
	r.add("b", "2.0.0", &fakePkg{deps: map[string]string{"a": "1"}})
	dir := writeProject(t, `{"dependencies": {"a": "1"}}`)
	install(t, Options{Dir: dir})
	// As Arborist lays it out: b@1's a@2 nests, a@2's b@2 goes beside it,
	// b@2's a@1 nests, and that a@1's b@1 is a link to the b@1 above.
	wantLayout(t, dir, map[string]string{
		"node_modules/a":                               "a@1.0.0",
		"node_modules/b":                               "b@1.0.0",
		"node_modules/b/node_modules/a":                "a@2.0.0",
		"node_modules/b/node_modules/b":                "b@2.0.0",
		"node_modules/b/node_modules/b/node_modules/a": "a@1.0.0",
		"node_modules/b/node_modules/b/node_modules/b": "-> ../../..",
	})
	// Every package resolves its dependencies to the versions it wants.
	res := install(t, Options{Dir: dir})
	if res.Added+res.Changed+res.Removed != 0 {
		t.Fatalf("second install changed node_modules: %+v", res)
	}
}

func TestInstallIsDeterministic(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{deps: map[string]string{"c": "1", "d": "1"}})
	r.add("b", "1.0.0", &fakePkg{deps: map[string]string{"c": "2", "d": "2"}})
	r.add("e", "1.0.0", &fakePkg{deps: map[string]string{"c": "2"}})
	for _, n := range []string{"c", "d"} {
		r.add(n, "1.0.0", nil)
		r.add(n, "2.0.0", nil)
	}
	var first []byte
	for i := 0; i < 5; i++ {
		dir := writeProject(t, `{"dependencies": {"a": "1", "b": "1", "e": "1"}}`)
		install(t, Options{Dir: dir})
		data, _ := os.ReadFile(filepath.Join(dir, LockfileName))
		if first == nil {
			first = data
		} else if !bytes.Equal(first, data) {
			t.Fatalf("lockfiles differ:\n%s\n%s", first, data)
		}
	}
	// a, b and e: c@1 and d@1 go to the root first (a sorts first), so b
	// and e nest their c@2.
	if !strings.Contains(string(first), `"node_modules/b/node_modules/c"`) || !strings.Contains(string(first), `"node_modules/e/node_modules/c"`) {
		t.Fatalf("lockfile:\n%s", first)
	}
}

func TestInstallBundledDependencies(t *testing.T) {
	r := newFakeRegistry(t)
	r.add("bundler", "1.0.0", &fakePkg{
		deps:    map[string]string{"inner": "1"},
		bundled: []string{"inner"},
		files:   map[string]string{"node_modules/inner/package.json": `{"name":"inner","version":"1.0.0"}`},
	})
	dir := writeProject(t, `{"dependencies": {"bundler": "1"}}`)
	install(t, Options{Dir: dir})
	if r.requests["inner"] != 0 {
		t.Fatal("a bundled dependency was fetched")
	}
	install(t, Options{Dir: dir})
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "bundler", "node_modules", "inner", "package.json")); err != nil {
		t.Fatal("the bundled dependency is gone")
	}
}

func TestInstallFailsForMissingPackage(t *testing.T) {
	newFakeRegistry(t)
	dir := writeProject(t, `{"dependencies": {"nope": "1"}}`)
	_, err := Install(context.Background(), Options{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
	r := newFakeRegistry(t)
	r.add("a", "1.0.0", &fakePkg{optDeps: map[string]string{"gone": "1"}})
	dir = writeProject(t, `{"dependencies": {"a": "1"}}`)
	res := install(t, Options{Dir: dir})
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "gone") {
		t.Fatalf("warnings %v", res.Warnings)
	}
	_, err = Install(context.Background(), Options{Dir: dir, Add: []string{"a@^9"}})
	if err == nil || !strings.Contains(err.Error(), "no matching version found for a@^9") {
		t.Fatalf("err = %v", err)
	}
}

func TestPickManifestAsNpm(t *testing.T) {
	f := loadSemverFixture(t)
	for _, c := range f.Pick {
		p := f.Packuments[c.Packument]
		pk := &packument{name: "p", distTags: map[string]string{}, versions: map[string]json.RawMessage{}}
		if p.Latest != nil {
			pk.distTags["latest"] = *p.Latest
		}
		for tag, v := range p.Tags {
			pk.distTags[tag] = v
		}
		for _, v := range p.Versions {
			m := map[string]any{"name": "p", "version": v, "dist": map[string]string{"tarball": "https://r/p-" + v + ".tgz"}}
			for _, d := range p.Deprecated {
				if d == v {
					m["deprecated"] = "old"
				}
			}
			if e, ok := p.Engines[v]; ok {
				m["engines"] = map[string]string{"node": e}
			}
			pk.versions[v], _ = json.Marshal(m)
		}
		got := ""
		if m, err := pickManifest(pk, c.Spec); err != nil {
			got = "error"
		} else {
			got = m.Version
		}
		want := c.Result
		if strings.HasPrefix(want, "error:") {
			want = "error"
		}
		if got != want {
			t.Errorf("%s: pick(%q) = %s, want %s", c.Packument, c.Spec, got, c.Result)
		}
	}
}

func TestLocaleCompareAsNode(t *testing.T) {
	// Node's ["a","A",...].sort((a, b) => a.localeCompare(b, 'en')).
	want := []string{"@babel/core", "@types/node", "@x/y", "7z", "a", "A", "a_b", "a-b", "a.b", "a~b", "ab", "abc_def", "abc-def", "lodash", "lodash.merge", "zod", "Zod"}
	got := append([]string(nil), want...)
	sort.Slice(got, func(i, j int) bool { return got[len(got)-1-i] < got[len(got)-1-j] })
	sort.Slice(got, func(i, j int) bool { return localeCompare(got[i], got[j]) < 0 })
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	paths := []string{"node_modules/abc", "node_modules/a/node_modules/b", "node_modules/@babel/core", "node_modules/a-b", "a1", "a10", "a2", "aB", "Ab", "AB", "ab", "x\tz", "x z", "x!z"}
	sort.Slice(paths, func(i, j int) bool { return localeCompare(paths[i], paths[j]) < 0 })
	if fmt.Sprint(paths) != fmt.Sprint([]string{"a1", "a10", "a2", "ab", "aB", "Ab", "AB", "node_modules/@babel/core", "node_modules/a-b", "node_modules/a/node_modules/b", "node_modules/abc", "x\tz", "x z", "x!z"}) {
		t.Fatalf("paths %q", paths)
	}
}

func TestPackageJSONRoundTrip(t *testing.T) {
	for _, c := range []struct{ in, out string }{
		{"{\n  \"b\": 1,\n  \"a\": [1, 2.50, 1e21, 1e-7, 0.000001, -0, 123456789012345678901234],\n  \"2\": \"x\",\n  \"1\": null\n}\n", "{\n  \"1\": null,\n  \"2\": \"x\",\n  \"b\": 1,\n  \"a\": [\n    1,\n    2.5,\n    1e+21,\n    1e-7,\n    0.000001,\n    0,\n    1.2345678901234569e+23\n  ]\n}\n"},
		{`{"a":{"b":"\u2028<&>\u0001"},"a":2}`, `{"a":2}`},
		{"{}", "{}\n"},
		{"\uFEFF{\n\t\"x\": \"y\"\n}", "{\n\t\"x\": \"y\"\n}\n"},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, "package.json")
		os.WriteFile(p, []byte(c.in), 0o644)
		pj, err := loadPackageJSON(p, false)
		if err != nil {
			t.Fatal(err)
		}
		pj.exists = false
		if err := pj.save(); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(p)
		if string(data) != c.out {
			t.Errorf("%q:\n got %q\nwant %q", c.in, data, c.out)
		}
	}
}

package main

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
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/ramune/internal/registry"
)

// fakeRegistry is an httptest server faking the npm registry: packuments
// in the corgi form and tarballs with their integrity.
type fakeRegistry struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	requests int
}

type fakePackage struct {
	version  string            // the version that has deps
	deps     map[string]string // dependencies of version
	versions []string          // all versions, newest last
	bin      map[string]string // bin of every version: name -> file
	files    map[string]string // files of every version
}

func newFakeRegistry(t *testing.T, packages map[string]fakePackage) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{t: t}
	tarballs := map[string][]byte{}
	docs := map[string]map[string]any{}
	for name, pkg := range packages {
		versions := map[string]any{}
		for _, v := range pkg.versions {
			manifest := map[string]any{"name": name, "version": v}
			if v == pkg.version && pkg.deps != nil {
				manifest["dependencies"] = pkg.deps
			}
			if pkg.bin != nil {
				manifest["bin"] = pkg.bin
			}
			tarPath := "/" + name + "/-/" + name + "-" + v + ".tgz"
			tarballs[tarPath] = makeTarball(t, manifest, pkg.files)
			sum := sha512.Sum512(tarballs[tarPath])
			dist := map[string]any{"tarball": "PLACEHOLDER" + tarPath, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}
			versions[v] = map[string]any{"name": name, "version": v, "dependencies": manifest["dependencies"], "bin": manifest["bin"], "dist": dist}
		}
		docs[name] = map[string]any{"name": name, "dist-tags": map[string]string{"latest": pkg.version}, "versions": versions}
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests++
		f.mu.Unlock()
		if data, ok := tarballs[r.URL.Path]; ok {
			w.Write(data)
			return
		}
		doc, ok := docs[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		data, _ := json.Marshal(doc)
		// The tarball URLs need the server URL, known only after start.
		w.Write(bytes.ReplaceAll(data, []byte("PLACEHOLDER"), []byte(f.server.URL)))
	}))
	t.Cleanup(f.server.Close)
	// Both spellings, as the client reads either; on Windows they are one
	// variable, whose names are case-insensitive.
	t.Setenv("NPM_CONFIG_REGISTRY", f.server.URL)
	t.Setenv("npm_config_registry", f.server.URL)
	// The developer's npm configuration must not reach the tests: npm
	// reads empty npm_config_* variables as unset.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); len(k) > 11 && strings.EqualFold(k[:11], "npm_config_") && !strings.EqualFold(k, "npm_config_registry") {
			t.Setenv(k, "")
		}
	}
	npmrcDir := t.TempDir()
	for _, k := range []string{"npm_config_userconfig", "npm_config_globalconfig"} {
		t.Setenv(k, filepath.Join(npmrcDir, k))
		t.Setenv(strings.ToUpper(k), filepath.Join(npmrcDir, k))
	}
	for _, k := range []string{"https_proxy", "http_proxy", "proxy", "no_proxy"} {
		t.Setenv(k, "")
		t.Setenv(strings.ToUpper(k), "")
	}
	return f
}

func (f *fakeRegistry) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
}

func makeTarball(t *testing.T, manifest map[string]any, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	pkgJSON, _ := json.Marshal(manifest)
	all := map[string]string{"package.json": string(pkgJSON), "index.js": "module.exports = 1;\n"}
	for name, content := range files {
		all[name] = content
	}
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		tw.WriteHeader(&tar.Header{Name: "package/" + name, Mode: 0o644, Size: int64(len(all[name])), Typeflag: tar.TypeReg})
		tw.Write([]byte(all[name]))
	}
	tw.Close()
	gw.Close()
	return buf.Bytes()
}

// readLockfile reads ramune.lock's packages: location -> version.
func readLockfile(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading lockfile: %v", err)
	}
	var lf struct {
		Version  int `json:"version"`
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &lf); err != nil {
		t.Fatal(err)
	}
	if lf.Version != 2 {
		t.Fatalf("lockfile version %d", lf.Version)
	}
	out := map[string]string{}
	for loc, e := range lf.Packages {
		out[loc] = e.Version
	}
	return out
}

// ramune add resolves a new package into an existing ramune.lock, keeping
// the versions it pins (here a lockfile of the earlier format), so the
// package is installed.
func TestAddUpdatesExistingLockfile(t *testing.T) {
	newFakeRegistry(t, map[string]fakePackage{
		"alpha": {version: "1.1.0", versions: []string{"1.0.0", "1.1.0"}},
		"beta":  {version: "2.0.0", versions: []string{"2.0.0"}, deps: map[string]string{"alpha": "^1.0.0"}},
	})

	dir := t.TempDir()
	chdir(t, dir)

	// Existing project: alpha pinned at 1.0.0 in package.json and the lock.
	writeJSON(t, "package.json", map[string]any{
		"name": "app", "version": "1.0.0",
		"dependencies": map[string]string{"alpha": "^1.0.0"},
	})
	writeJSON(t, "ramune.lock", map[string]any{
		"version": 1,
		"packages": map[string]any{
			"alpha@1.0.0": map[string]any{
				"name": "alpha", "version": "1.0.0",
				"tarball": os.Getenv("npm_config_registry") + "/alpha/-/alpha-1.0.0.tgz",
			},
		},
	})

	// add beta: the lock must gain beta (and keep alpha at 1.0.0).
	addCmd([]string{"beta"})

	lock := readLockfile(t, filepath.Join(dir, "ramune.lock"))
	if fmt.Sprint(lock) != "map[node_modules/alpha:1.0.0 node_modules/beta:2.0.0]" {
		t.Errorf("lockfile %v", lock)
	}
	for _, pkg := range []string{"alpha", "beta"} {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", pkg, "package.json")); err != nil {
			t.Errorf("%s not installed: %v", pkg, err)
		}
	}
	data, _ := os.ReadFile("package.json")
	if !strings.Contains(string(data), `"beta": "^2.0.0"`) {
		t.Errorf("package.json:\n%s", data)
	}
}

// ramune install with a lockfile that lacks a dependency of package.json
// resolves the missing one and updates the lockfile.
func TestInstallResolvesDependenciesMissingFromLockfile(t *testing.T) {
	newFakeRegistry(t, map[string]fakePackage{
		"alpha": {version: "1.1.0", versions: []string{"1.0.0", "1.1.0"}},
		"gamma": {version: "3.1.0", versions: []string{"3.0.0", "3.1.0"}},
	})

	dir := t.TempDir()
	chdir(t, dir)

	writeJSON(t, "package.json", map[string]any{
		"name": "app", "version": "1.0.0",
		"dependencies": map[string]string{"alpha": "^1.0.0", "gamma": "^3.0.0"},
	})
	writeJSON(t, "ramune.lock", map[string]any{
		"version": 2,
		"packages": map[string]any{
			"node_modules/alpha": map[string]any{
				"version":  "1.0.0",
				"resolved": os.Getenv("npm_config_registry") + "/alpha/-/alpha-1.0.0.tgz",
			},
		},
	})

	installCmd(nil)

	lock := readLockfile(t, filepath.Join(dir, "ramune.lock"))
	if fmt.Sprint(lock) != "map[node_modules/alpha:1.0.0 node_modules/gamma:3.1.0]" {
		t.Errorf("lockfile %v", lock)
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "gamma", "package.json")); err != nil {
		t.Errorf("gamma not installed: %v", err)
	}
}

// ramune add's flags choose the dependency type and the saved spec, and
// ramune remove takes a package out of package.json and node_modules.
func TestAddFlagsAndRemove(t *testing.T) {
	newFakeRegistry(t, map[string]fakePackage{
		"alpha": {version: "1.1.0", versions: []string{"1.0.0", "1.1.0"}},
		"beta":  {version: "2.0.0", versions: []string{"2.0.0"}},
	})
	dir := t.TempDir()
	chdir(t, dir)
	addCmd([]string{"-D", "--exact", "alpha@1.0.0"})
	addCmd([]string{"-O", "beta"})
	data, _ := os.ReadFile("package.json")
	want := "{\n  \"devDependencies\": {\n    \"alpha\": \"1.0.0\"\n  },\n  \"optionalDependencies\": {\n    \"beta\": \"^2.0.0\"\n  }\n}\n"
	if string(data) != want {
		t.Fatalf("package.json:\n%s\nwant\n%s", data, want)
	}
	removeCmd([]string{"alpha"})
	data, _ = os.ReadFile("package.json")
	if strings.Contains(string(data), "alpha") || strings.Contains(string(data), "devDependencies") {
		t.Fatalf("package.json after remove:\n%s", data)
	}
	if _, err := os.Stat(filepath.Join("node_modules", "alpha")); err == nil {
		t.Fatal("alpha is still in node_modules")
	}
	if lock := readLockfile(t, "ramune.lock"); fmt.Sprint(lock) != "map[node_modules/beta:2.0.0]" {
		t.Fatalf("lockfile %v", lock)
	}
}

// ramune init names the package after its directory as npm init does.
func TestInitPackageName(t *testing.T) {
	for in, want := range map[string]string{"My App": "my-app", "node-thing.js": "thing", "foo-js": "foo", "x": "x"} {
		if got := initPackageName(in); got != want {
			t.Errorf("initPackageName(%q) = %q, want %q", in, got, want)
		}
	}
}

// ramune x installs a package into its cache and runs its bin with the
// arguments; a second run of a version installs nothing and asks the
// registry nothing. A bin in the project's node_modules/.bin runs first.
func TestExecRunsPackageBin(t *testing.T) {
	f := newFakeRegistry(t, map[string]fakePackage{
		"hello": {
			version: "1.2.0", versions: []string{"1.0.0", "1.2.0"},
			bin:   map[string]string{"hello": "cli.js"},
			files: map[string]string{"cli.js": "#!/usr/bin/env node\nconst path = require('path');\nprocess.exitCode = process.argv.slice(2).join(',') === 'a,b' && (path.basename(process.argv[1]) === (process.platform === 'win32' ? 'cli.js' : 'hello')) && path.basename(__filename) === 'cli.js' ? 7 : 1;\n"},
		},
	})
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir := t.TempDir()
	chdir(t, dir)

	bin, res, err := registry.ExecBin(context.Background(), dir, pkgExecCacheDir(), "hello@1")
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.Added != 1 {
		t.Fatalf("result %+v", res)
	}
	if code := runBinFile(bin, []string{"a", "b"}); code != 7 {
		t.Fatalf("exit code %d", code)
	}
	before := f.requestCount()
	bin2, res, err := registry.ExecBin(context.Background(), dir, pkgExecCacheDir(), "hello@1")
	if err != nil || bin2 != bin || res.Added+res.Changed+res.Removed != 0 {
		t.Fatalf("second run: %v %v %+v", bin2, err, res)
	}
	if f.requestCount() != before {
		t.Fatal("the second run asked the registry")
	}

	// A command of node_modules/.bin runs without the registry.
	if err := os.MkdirAll(filepath.Join("node_modules", "local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join("node_modules", "local", "package.json"), []byte(`{"name":"local","version":"1.0.0","bin":{"lc":"bin/lc.js"}}`), 0o644)
	os.WriteFile(filepath.Join("node_modules", "local", "bin", "lc.js"), []byte("process.exitCode = 5;\n"), 0o644)
	if runtime.GOOS != "windows" {
		os.MkdirAll(filepath.Join("node_modules", ".bin"), 0o755)
		if err := os.Symlink(filepath.Join("..", "local", "bin", "lc.js"), filepath.Join("node_modules", ".bin", "lc")); err != nil {
			t.Fatal(err)
		}
	}
	bin, res, err = registry.ExecBin(context.Background(), dir, pkgExecCacheDir(), "lc")
	if err != nil || res != nil {
		t.Fatalf("lc: %v %+v", err, res)
	}
	if code := runBinFile(bin, nil); code != 5 {
		t.Fatalf("lc exit code %d", code)
	}
	// So does the bin of an installed package that meets the spec.
	bin, res, err = registry.ExecBin(context.Background(), dir, pkgExecCacheDir(), "local@^1")
	if err != nil || res != nil || filepath.Base(bin) != "lc.js" && filepath.Base(bin) != "lc" {
		t.Fatalf("local@^1: %s %v %+v", bin, err, res)
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(prev) })
}

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune/internal/registry"
)

// fakeRegistry is an httptest server faking the npm registry: metadata for
// each package and tarballs of one package.json each.
type fakeRegistry struct {
	t        *testing.T
	server   *httptest.Server
	tarballs map[string][]byte // URL path -> tarball bytes
}

type fakePackage struct {
	version  string
	deps     map[string]string
	versions []string // all versions, newest last
}

func newFakeRegistry(t *testing.T, packages map[string]fakePackage) *fakeRegistry {
	t.Helper()
	f := &fakeRegistry{t: t, tarballs: map[string][]byte{}}

	mux := http.NewServeMux()
	for name, pkg := range packages {
		name, pkg := name, pkg
		// Metadata document.
		versions := map[string]any{}
		for _, v := range pkg.versions {
			tarPath := "/" + name + "/-/" + v + ".tgz"
			deps := pkg.deps
			if v != pkg.version {
				deps = nil // only the newest version carries dependencies in the fake
			}
			versions[v] = map[string]any{
				"version":      v,
				"dependencies": deps,
				"dist": map[string]any{
					"tarball": "PLACEHOLDER" + tarPath,
				},
			}
		}
		meta := map[string]any{
			"name":      name,
			"dist-tags": map[string]string{"latest": pkg.version},
			"versions":  versions,
		}
		mux.HandleFunc("/"+name, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/-/") {
				http.NotFound(w, r)
				return
			}
			data, _ := json.Marshal(meta)
			// The tarball URLs need the server URL, known only after start.
			w.Write(bytes.ReplaceAll(data, []byte("PLACEHOLDER"), []byte(f.server.URL)))
		})
		for _, v := range pkg.versions {
			v := v
			tarPath := "/" + name + "/-/" + v + ".tgz"
			f.tarballs[tarPath] = makeTarball(t, name, v)
			mux.HandleFunc(tarPath, func(w http.ResponseWriter, r *http.Request) {
				w.Write(f.tarballs[tarPath])
			})
		}
	}
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	t.Setenv("npm_config_registry", f.server.URL)
	return f
}

func makeTarball(t *testing.T, name, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	pkgJSON := fmt.Sprintf(`{"name":%q,"version":%q}`, name, version)
	for path, content := range map[string]string{
		"package/package.json": pkgJSON,
		"package/index.js":     "module.exports = 1;\n",
	} {
		tw.WriteHeader(&tar.Header{Name: path, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
		tw.Write([]byte(content))
	}
	tw.Close()
	gw.Close()
	return buf.Bytes()
}

// ramune add resolves a new package into an existing ramune.lock, keeping
// the versions it pins, so the package is installed.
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
				"tarball": os.Getenv("npm_config_registry") + "/alpha/-/1.0.0.tgz",
			},
		},
	})

	// add beta: the lock must gain beta (and keep alpha at 1.0.0).
	addCmd([]string{"beta"})

	lf, err := registry.ReadLockfile(filepath.Join(dir, "ramune.lock"))
	if err != nil || lf == nil {
		t.Fatalf("reading lockfile: %v", err)
	}
	if _, ok := lf.Packages["beta@2.0.0"]; !ok {
		t.Errorf("lockfile lacks beta@2.0.0, has %v", lockKeys(lf))
	}
	if _, ok := lf.Packages["alpha@1.0.0"]; !ok {
		t.Errorf("lockfile lost the alpha@1.0.0 pin, has %v", lockKeys(lf))
	}
	for _, pkg := range []string{"alpha", "beta"} {
		if _, err := os.Stat(filepath.Join(dir, "node_modules", pkg, "package.json")); err != nil {
			t.Errorf("%s not installed: %v", pkg, err)
		}
	}
}

// ramune install with a lockfile that lacks a dependency of package.json
// resolves the missing one and updates the lockfile.
func TestInstallResolvesDependenciesMissingFromLockfile(t *testing.T) {
	newFakeRegistry(t, map[string]fakePackage{
		"alpha": {version: "1.0.0", versions: []string{"1.0.0"}},
		"gamma": {version: "3.1.0", versions: []string{"3.0.0", "3.1.0"}},
	})

	dir := t.TempDir()
	chdir(t, dir)

	writeJSON(t, "package.json", map[string]any{
		"name": "app", "version": "1.0.0",
		"dependencies": map[string]string{"alpha": "^1.0.0", "gamma": "^3.0.0"},
	})
	writeJSON(t, "ramune.lock", map[string]any{
		"version": 1,
		"packages": map[string]any{
			"alpha@1.0.0": map[string]any{
				"name": "alpha", "version": "1.0.0",
				"tarball": os.Getenv("npm_config_registry") + "/alpha/-/1.0.0.tgz",
			},
		},
	})

	installCmd()

	lf, err := registry.ReadLockfile(filepath.Join(dir, "ramune.lock"))
	if err != nil || lf == nil {
		t.Fatalf("reading lockfile: %v", err)
	}
	if _, ok := lf.Packages["gamma@3.1.0"]; !ok {
		t.Errorf("lockfile lacks gamma@3.1.0, has %v", lockKeys(lf))
	}
	if _, ok := lf.Packages["alpha@1.0.0"]; !ok {
		t.Errorf("lockfile lost the alpha@1.0.0 pin, has %v", lockKeys(lf))
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "gamma", "package.json")); err != nil {
		t.Errorf("gamma not installed: %v", err)
	}
}

func lockKeys(lf *registry.Lockfile) []string {
	keys := make([]string, 0, len(lf.Packages))
	for k := range lf.Packages {
		keys = append(keys, k)
	}
	return keys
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

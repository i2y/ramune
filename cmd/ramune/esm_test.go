package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/runmain"
)

// runModule runs code as ramune run runs an ES module entry: bundleESM's
// code, as the program whose entry is filename, and returns
// globalThis.__result.
func runModule(t *testing.T, filename string, code []byte) string {
	t.Helper()
	bundle, async, err := bundleESM(filename, code)
	if err != nil {
		t.Fatalf("bundleESM(%s): %v", filename, err)
	}
	rt, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer rt.Close()
	name := filename
	if filename == "-" {
		name = "[stdin]"
	}
	exitCode, err := runmain.Run(rt, name, string(bundle), runmain.Module, async)
	if err != nil || exitCode != 0 {
		t.Fatalf("running %s: exit code %d, %v", filename, exitCode, err)
	}
	v, err := rt.Eval("String(globalThis.__result)")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	return s
}

// metaWant expands the placeholders of want, an expected import.meta in
// JSON: <url:name> becomes the file URL of the file name in dir, <path:name>
// its path, and <dir> dir itself, each as a JSON string. Expectations so
// written hold on Windows too, where paths have a drive letter and
// backslashes and file URLs a third slash.
func metaWant(want, dir string) string {
	return metaPlaceholder.ReplaceAllStringFunc(want, func(m string) string {
		sub := metaPlaceholder.FindStringSubmatch(m)
		v := dir
		switch sub[1] {
		case "url":
			v = fileURL(filepath.Join(dir, sub[2]))
		case "path":
			v = filepath.Join(dir, sub[2])
		}
		b, _ := json.Marshal(v)
		return string(b)
	})
}

var metaPlaceholder = regexp.MustCompile(`<(url|path):([^>]+)>|<dir>`)

// fileURL returns the file URL of the absolute path p as Node's
// pathToFileURL gives it: file:///C:/dir/file for C:\dir\file on Windows.
func fileURL(p string) string {
	s := filepath.ToSlash(p)
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return (&url.URL{Scheme: "file", Path: s}).String()
}

// TestRunModuleImportMeta checks import.meta in the code ramune run makes of
// an ES module entry (bundleESM), as Node v26 gives it: the entry's is the
// main module's, a module it imports has its own, and the source on
// standard input has the URL Node gives it and is not the main module.
func TestRunModuleImportMeta(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"sibling.mjs": "export const meta = import.meta;\n",
		"entry.mjs": `import { meta as sibling } from "./sibling.mjs";
globalThis.__result = JSON.stringify([import.meta.url, import.meta.filename, import.meta.dirname, import.meta.main, sibling.url, sibling.main]);
`,
		// The bundle of an entry with top-level await is an ES module.
		"tla.mjs": `import { meta as sibling } from "./sibling.mjs";
await Promise.resolve();
globalThis.__result = JSON.stringify([import.meta.url, import.meta.main, sibling.url, sibling.main]);
`,
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ entry, want string }{
		{"entry.mjs", `[<url:entry.mjs>,<path:entry.mjs>,<dir>,true,<url:sibling.mjs>,false]`},
		{"tla.mjs", `[<url:tla.mjs>,true,<url:sibling.mjs>,false]`},
	} {
		path := filepath.Join(dir, c.entry)
		if got, want := runModule(t, path, []byte(files[c.entry])), metaWant(c.want, dir); got != want {
			t.Errorf("%s: got  %s\nwant %s", c.entry, got, want)
		}
	}

	// node - names the module [eval1] in the working directory
	// (getEvalModuleUrl).
	stdin := `import { pathToFileURL } from 'node:url';
import { join } from 'node:path';
const cwd = process.cwd();
globalThis.__result = JSON.stringify([import.meta.url === pathToFileURL(cwd).href + '/[eval1]', import.meta.filename === join(cwd, '[eval1]'),
  import.meta.dirname === cwd, import.meta.main]);
`
	if got, want := runModule(t, "-", []byte(stdin)), `[true,true,true,false]`; got != want {
		t.Errorf("standard input: got %s, want %s", got, want)
	}
}

// packageResolutionFixtures are the files of a program whose ES module entry
// imports packages, and requires them through a CommonJS package (wrapper):
// dual has an "import" and a "require" entry, sync a "module-sync" and a
// "default" one, and importonly only an "import" one; not-installed is
// missing. wrapper requires the last two in functions the entry calls.
// mainmodule has no exports, and a "main" and a "module" field.
// entry-tla.mjs, with top-level await, is bundled as an ES module.
func packageResolutionFixtures() map[string]string {
	entry := `import dualESM from "dual";
import { v as syncESM } from "sync";
import w from "wrapper";
import mainESM from "mainmodule";
@await@
let importOnly;
try { w.importOnly(); importOnly = "loaded"; } catch (e) { importOnly = e.code; }
let missing;
try { w.missing(); missing = "loaded"; } catch (e) { missing = e.code; }
globalThis.__result = JSON.stringify([dualESM, w.dual, syncESM, w.sync, importOnly, missing, mainESM, w.main]);
`
	return map[string]string{
		"node_modules/dual/package.json":       `{"name":"dual","exports":{"import":"./esm.mjs","require":"./cjs.cjs"}}`,
		"node_modules/dual/esm.mjs":            `export default "import";`,
		"node_modules/dual/cjs.cjs":            `module.exports = "require";`,
		"node_modules/sync/package.json":       `{"name":"sync","exports":{"module-sync":"./sync.mjs","default":"./default.cjs"}}`,
		"node_modules/sync/sync.mjs":           `export const v = "module-sync";`,
		"node_modules/sync/default.cjs":        `exports.v = "default";`,
		"node_modules/importonly/package.json": `{"name":"importonly","exports":{"import":"./index.mjs"}}`,
		"node_modules/importonly/index.mjs":    `export default "import";`,
		"node_modules/mainmodule/package.json": `{"name":"mainmodule","main":"index.cjs","module":"index.mjs"}`,
		"node_modules/mainmodule/index.cjs":    `module.exports = "main";`,
		"node_modules/mainmodule/index.mjs":    `export default "module";`,
		"node_modules/wrapper/package.json":    `{"name":"wrapper","main":"index.js"}`,
		"node_modules/wrapper/index.js": `exports.dual = require("dual");
exports.sync = require("sync").v;
exports.importOnly = function () { return require("importonly"); };
exports.missing = function () { return require("not-installed"); };
exports.main = require("mainmodule");
`,
		"entry.mjs":     strings.Replace(entry, "@await@\n", "", 1),
		"entry-tla.mjs": strings.Replace(entry, "@await@", "await Promise.resolve();", 1),
	}
}

// nodePackageResolution is what Node v26 gives for packageResolutionFixtures'
// entries: a require() takes a package's "require" entry, not its "import"
// one; the "module-sync" entry is on for imports and require() calls; and a
// require() of a package whose exports have only an "import" entry, or of a
// package that is not installed, throws when it runs and does not keep the
// program from being bundled; and imports and require() calls of a package
// without exports take its "main" field, not its "module" one, which Node
// does not read.
const nodePackageResolution = `["import","require","module-sync","module-sync","ERR_PACKAGE_PATH_NOT_EXPORTED","MODULE_NOT_FOUND","main","main"]`

// TestRunModuleResolvesPackagesAsNodeDoes checks how bundleESM resolves
// packages (nodePackageResolution).
func TestRunModuleResolvesPackagesAsNodeDoes(t *testing.T) {
	dir := t.TempDir()
	for name, source := range packageResolutionFixtures() {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []string{"entry.mjs", "entry-tla.mjs"} {
		path := filepath.Join(dir, entry)
		code, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := runModule(t, path, code); got != nodePackageResolution {
			t.Errorf("%s: got  %s\nwant %s", entry, got, nodePackageResolution)
		}
	}
}

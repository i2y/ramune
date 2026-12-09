package ramune_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/tsgo/nativepath"
)

// realPath is the canonical path Node's fs.realpath.native gives: on Windows
// it also expands an 8.3 short name in a temporary path.
func realPath(path string) (string, error) {
	return nativepath.Realpath(path)
}

func newRunFileRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	probe := newOrSkip(t)
	if err := probe.Close(); err != nil {
		t.Fatalf("closing availability probe: %v", err)
	}
	rt, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Fatalf("ramune.New(NodeCompat): %v", err)
	}
	return rt
}

func writeRunFileFixtures(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, source := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}
	return dir
}

func evalRunFileString(t *testing.T, rt *ramune.Runtime, expr string) string {
	t.Helper()
	v, err := rt.Eval(expr)
	if err != nil {
		t.Fatalf("Eval(%q): %v", expr, err)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatalf("GoString for %q: %v", expr, err)
	}
	return s
}

func runFileExpectGlobal(t *testing.T, entryName string, files map[string]string, want string) {
	t.Helper()
	rt := newRunFileRuntime(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, files)
	entry := filepath.Join(dir, entryName)
	if err := ramune.RunFile(rt, entry, ramune.RunFileOptions{}); err != nil {
		t.Fatalf("RunFile(%s): %v", entryName, err)
	}
	if got := evalRunFileString(t, rt, "globalThis.__result"); got != want {
		t.Fatalf("globalThis.__result = %q, want %q", got, want)
	}
}

func runFileExpectError(t *testing.T, entryName string, files map[string]string, wantErr string) {
	t.Helper()
	rt := newRunFileRuntime(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, files)
	entry := filepath.Join(dir, entryName)
	err := ramune.RunFile(rt, entry, ramune.RunFileOptions{})
	if err == nil {
		t.Fatalf("RunFile(%s) succeeded, want error containing %q", entryName, wantErr)
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("RunFile(%s) error = %q, want substring %q", entryName, err.Error(), wantErr)
	}
	if got := evalRunFileString(t, rt, "String(globalThis.__result)"); got != "undefined" {
		t.Fatalf("String(globalThis.__result) = %q, want %q", got, "undefined")
	}
}

func TestRunFilePlainScript(t *testing.T) {
	runFileExpectGlobal(t, "plain.js", map[string]string{
		"plain.js": `const v = 41;
globalThis.__result = String(v + 1);
`,
	}, "42")
}

func TestRunFileESMWithoutTopLevelAwait(t *testing.T) {
	runFileExpectGlobal(t, "plain.mjs", map[string]string{
		"plain.mjs": `import * as path from "node:path";
async function later() { return path.sep; }
globalThis.__result = path.basename("/a/b") + typeof later;
`,
	}, "bfunction")
}

func TestRunFileTypeScriptTopLevelAwait(t *testing.T) {
	runFileExpectGlobal(t, "a.ts", map[string]string{
		"a.ts": `import * as path from "node:path";
const v = await Promise.resolve(path.basename("/a/b"));
globalThis.__result = v;
`,
	}, "b")
}

func TestRunFilePlainScriptTopLevelAwait(t *testing.T) {
	runFileExpectGlobal(t, "b.js", map[string]string{
		"b.js": `const v = await Promise.resolve(41);
globalThis.__result = String(v + 1);
`,
	}, "42")
}

func TestRunFileESMNamespaceImportTopLevelAwait(t *testing.T) {
	runFileExpectGlobal(t, "c.mjs", map[string]string{
		"c.mjs": `import * as path from "node:path";
const v = await Promise.resolve(path.basename("/a/b"));
globalThis.__result = v;
`,
	}, "b")
}

func TestRunFileESMTopLevelAwaitSiblingModule(t *testing.T) {
	runFileExpectGlobal(t, "entry.mjs", map[string]string{
		"entry.mjs": `import { answer } from "./sibling.mjs";
const v = await Promise.resolve(answer);
globalThis.__result = String(v + 1);
`,
		"sibling.mjs": `export const answer = 41;
`,
	}, "42")
}

// An ES module bundle cannot run as a script while it still mentions
// import.meta, so the top-level await path must replace it as the
// CommonJS path does.
func TestRunFileESMTopLevelAwaitImportMeta(t *testing.T) {
	runFileExpectGlobal(t, "entry.mjs", map[string]string{
		"entry.mjs": `const v = await Promise.resolve(1);
globalThis.__result = String(v) + ":" + typeof import.meta;
`,
	}, "1:object")
}

func TestRunFileTopLevelAwaitRejection(t *testing.T) {
	runFileExpectError(t, "reject.js", map[string]string{
		"reject.js": `const v = await Promise.reject(new Error("rejection boom"));
globalThis.__result = String(v);
`,
	}, "rejection boom")
}

func TestRunFileTopLevelAwaitSynchronousThrow(t *testing.T) {
	runFileExpectError(t, "throw.js", map[string]string{
		"throw.js": `throw new Error("sync throw boom");
await Promise.resolve(1);
`,
	}, "sync throw boom")
}

func TestRunFileESMNestedAwaitSynchronousThrow(t *testing.T) {
	runFileExpectError(t, "entry.mjs", map[string]string{
		"entry.mjs": `import * as path from "node:path";
async function f() { await Promise.resolve(path.sep); }
f();
throw new Error("sync esm throw boom");
`,
	}, "sync esm throw boom")
}

// runFileImportMeta runs the entry of files with RunFile and returns
// globalThis.__result and the real path of the fixtures' directory.
func runFileImportMeta(t *testing.T, entryName string, files map[string]string) (string, string) {
	t.Helper()
	rt := newRunFileRuntime(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, files)
	if err := ramune.RunFile(rt, filepath.Join(dir, entryName), ramune.RunFileOptions{}); err != nil {
		t.Fatalf("RunFile(%s): %v", entryName, err)
	}
	real, err := realPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	return evalRunFileString(t, rt, "globalThis.__result"), real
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

// TestRunFileImportMeta checks import.meta of a program's ES modules as
// Node v26 gives it: an object without a prototype whose url, filename and
// dirname are the module's, whose resolve resolves from the module, and
// whose main is true for the entry only. Each module has its own.
func TestRunFileImportMeta(t *testing.T) {
	sibling := "export const meta = import.meta;\n"
	for _, c := range []struct {
		name, entry, source, want string
	}{
		{"module", "entry.mjs", `import { meta as sibling } from "./sibling.mjs";
const meta = import.meta;
globalThis.__result = JSON.stringify([Reflect.ownKeys(meta), Object.getPrototypeOf(meta), meta.url, meta.filename, meta.dirname, meta.main,
  meta.resolve("./sibling.mjs"), import.meta === meta, sibling.url, sibling.main, sibling === meta]);
`, `[["dirname","filename","main","resolve","url"],null,<url:entry.mjs>,<path:entry.mjs>,<dir>,true,<url:sibling.mjs>,true,<url:sibling.mjs>,false,false]`},
		// The bundle of an entry with top-level await is an ES module.
		{"awaits", "tla.mjs", `import { meta as sibling } from "./sibling.mjs";
await Promise.resolve();
globalThis.__result = JSON.stringify([import.meta.url, import.meta.main, sibling.url, sibling.main]);
`, `[<url:tla.mjs>,true,<url:sibling.mjs>,false]`},
		{"typescript", "typed.mts", `const meta: ImportMeta = import.meta;
(globalThis as any).__result = JSON.stringify([meta.url, meta.filename, meta.dirname, meta.main]);
`, `[<url:typed.mts>,<path:typed.mts>,<dir>,true]`},
		// import.meta is module syntax: a file whose format nothing else
		// decides is an ES module.
		{"detected", "detect.js", `globalThis.__result = JSON.stringify([import.meta.url, import.meta.main]);
`, `[<url:detect.js>,true]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, dir := runFileImportMeta(t, c.entry, map[string]string{c.entry: c.source, "sibling.mjs": sibling})
			if want := metaWant(c.want, dir); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// TestRunFileSyntaxErrorArrow checks the SyntaxError of an ES module that
// does not parse: uncaught, it ends the program, and the console shows the
// arrow Node prints above it, the module's URL and line, the source line
// and carets.
func TestRunFileSyntaxErrorArrow(t *testing.T) {
	probe := newOrSkip(t)
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{
		"entry.cjs": "require('./bad.mjs');\n",
		"bad.mjs":   "export default 1;\nlet x = ;\n",
	})
	err = ramune.RunFile(rt, filepath.Join(dir, "entry.cjs"), ramune.RunFileOptions{})
	if err == nil || !strings.Contains(err.Error(), "SyntaxError") {
		t.Fatalf("RunFile returned %v, want the SyntaxError", err)
	}
	real, err := realPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(stderr.String(), real, "<dir>")
	want := strings.ReplaceAll(fileURL(filepath.Join(real, "bad.mjs")), real, "<dir>") + ":2\nlet x = ;\n        ^\n\nUncaught SyntaxError: "
	if !strings.HasPrefix(got, want) {
		t.Fatalf("stderr is\n%s\nwant it to start with\n%s", got, want)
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

// TestRunFileResolvesPackagesAsNodeDoes checks how the bundle of an ES module
// entry resolves packages (nodePackageResolution).
func TestRunFileResolvesPackagesAsNodeDoes(t *testing.T) {
	files := packageResolutionFixtures()
	for _, entry := range []string{"entry.mjs", "entry-tla.mjs"} {
		t.Run(entry, func(t *testing.T) { runFileExpectGlobal(t, entry, files, nodePackageResolution) })
	}
}

// TestRunFileTypeScriptStrictness runs TypeScript as strict as Node runs it
// once the types are stripped: a CommonJS file, the entry or a required
// one, is sloppy code unless its source has a "use strict" directive, also
// one that only type declarations precede, and an ES module is strict code,
// also one without import or export (a .mts file, a .ts file of a "module"
// package). TypeScript 7's emit makes every file strict.
func TestRunFileTypeScriptStrictness(t *testing.T) {
	isStrict := "function isStrict(this: unknown): boolean { return this === undefined; }\n"
	runFileExpectGlobal(t, "main.ts", map[string]string{
		"main.ts": `interface Result { strict: boolean }
` + isStrict + `const lib: Result = require("./lib.ts");
const own: Result = require("./own.ts");
Promise.all([import("./esm.mts"), import("./pkg/mod.ts")]).then(() => {
	globalThis.__result = [isStrict(), lib.strict, own.strict, globalThis.__esmStrict, globalThis.__modStrict].join(" ");
});
`,
		"lib.ts": isStrict + "module.exports = { strict: isStrict() };\n",
		"own.ts": `type Flag = boolean;
"use strict";
function isStrict(this: unknown): Flag { return this === undefined; }
module.exports = { strict: isStrict() };
`,
		"esm.mts":          isStrict + "globalThis.__esmStrict = isStrict();\n",
		"pkg/package.json": `{"type": "module"}`,
		"pkg/mod.ts":       isStrict + "globalThis.__modStrict = isStrict();\n",
	}, "false false true true true")
}

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/ramune"
)

// TestCompileBundleResolvesPackagesAsNodeDoes bundles a program as compile
// does and runs the bundle as the binary runs it. Packages resolve as Node
// resolves them: a require() takes a package's "require" entry, not its
// "import" one; the "module-sync" entry is on; a package without exports
// gives its "main" field, not its "module" one. A require() that esbuild
// cannot resolve (importonly has only an "import" entry, not-installed is
// missing) does not keep the program from being bundled, and throws when it
// runs: the binary holds no node_modules.
func TestCompileBundleResolvesPackagesAsNodeDoes(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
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
		"entry.mjs": `import dualESM from "dual";
import { v as syncESM } from "sync";
import w from "wrapper";
import mainESM from "mainmodule";
let importOnly;
try { w.importOnly(); importOnly = "loaded"; } catch (e) { importOnly = e.code; }
let missing;
try { w.missing(); missing = "loaded"; } catch (e) { missing = e.code; }
globalThis.__result = JSON.stringify([dualESM, w.dual, syncESM, w.sync, importOnly, missing, mainESM, w.main]);
`,
	}
	for name, source := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bundled, ok := bundleForCompile(filepath.Join(dir, "entry.mjs"), false)
	if !ok {
		t.Fatal("esbuild did not bundle the program")
	}

	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer r.Close()
	if err := r.Exec(bundled); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval("globalThis.__result")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	const want = `["import","require","module-sync","module-sync","MODULE_NOT_FOUND","MODULE_NOT_FOUND","main","main"]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

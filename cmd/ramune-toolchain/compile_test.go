package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	bundled, ok := bundleForCompile(filepath.Join(dir, "entry.mjs"), true, false, "")
	if !ok {
		t.Fatal("esbuild did not bundle the program")
	}
	code, stdout, stderr := runCompiledBundle(t, bundled, "entry.mjs", "console.log(globalThis.__result)")
	const want = `["import","require","module-sync","module-sync","MODULE_NOT_FOUND","MODULE_NOT_FOUND","main","main"]`
	if code != 0 || strings.TrimSpace(stdout) != want {
		t.Errorf("exit code %d, stdout %q, stderr %q\nwant %s", code, stdout, stderr, want)
	}
}

// writeFiles writes files, by their slash-separated paths, under dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, source := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// runCompiledBundle runs bundled as the binary that compile makes runs it:
// as the module of the file entryName in a directory of its own, which
// holds none of the program's files, with RunProgram and the arguments
// args. after runs once the program has, as a script. It returns the exit
// code and what the program wrote to standard output and standard error.
func runCompiledBundle(t *testing.T, bundled, entryName, after string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithStdout(&stdout), ramune.WithStderr(&stderr))
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer r.Close()
	entry := filepath.Join(t.TempDir(), entryName)
	// process.argv as the binary makes it.
	argv := append([]string{"ramune", entry}, args...)
	code, err := ramune.RunProgram(r, entry, ramune.RunFileOptions{Source: []byte(bundled), Argv: argv})
	if err != nil {
		t.Fatalf("RunProgram: %v", err)
	}
	if after != "" {
		if err := r.Exec(after); err != nil {
			t.Fatal(err)
		}
	}
	return code, stdout.String(), stderr.String()
}

// TestCompileBundleESModule bundles an ES module entry as compile does, as
// an ES module with top-level await, and runs the bundle as the binary
// does: the entry's own require, __filename and __dirname are its own, the
// CommonJS packages it bundles find require (Node's builtins, which stay
// out of the bundle) and their __dirname, and process.argv and the exit
// code are the program's.
func TestCompileBundleESModule(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"node_modules/cjsdep/package.json": `{"name":"cjsdep","main":"index.js"}`,
		"node_modules/cjsdep/index.js": `const path = require("path");
exports.sep = path.sep === require("node:path").sep;
exports.dirname = typeof __dirname + " " + typeof __filename;
`,
		"lib.mts": `export const answer: number = await Promise.resolve(42);
`,
		"entry.ts": `import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";
import path from "node:path";
import { answer } from "./lib.mts";
import dep from "cjsdep";
const require = createRequire(import.meta.url);
const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
await new Promise((resolve) => setTimeout(resolve, 1));
console.log(JSON.stringify([answer, dep.sep, dep.dirname, typeof require("node:fs").readFileSync,
	path.basename(__filename), __dirname === path.dirname(process.argv[1]), import.meta.main, process.argv.slice(2)]));
process.exitCode = 7;
`,
	})
	bundled, ok := bundleForCompile(filepath.Join(dir, "entry.ts"), true, false, "")
	if !ok {
		t.Fatal("esbuild did not bundle the program")
	}
	code, stdout, stderr := runCompiledBundle(t, bundled, compiledEntryName("entry.ts", true), "", "--flag")
	const want = `[42,true,"string string","function","entry.mjs",true,true,["--flag"]]`
	if code != 7 || strings.TrimSpace(stdout) != want {
		t.Errorf("exit code %d, stdout %q, stderr %q\nwant 7 and %s", code, stdout, stderr, want)
	}
}

// TestCompileBundleCommonJS bundles a CommonJS entry as CommonJS, which the
// binary runs as the main module.
func TestCompileBundleCommonJS(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lib.js":   "exports.value = 'lib';\n",
		"entry.js": "const { value } = require('./lib.js');\nconsole.log([value, typeof module, typeof exports, require('path').basename(__filename)].join());\n",
	})
	bundled, ok := bundleForCompile(filepath.Join(dir, "entry.js"), false, false, "")
	if !ok {
		t.Fatal("esbuild did not bundle the program")
	}
	code, stdout, stderr := runCompiledBundle(t, bundled, compiledEntryName("entry.js", false), "")
	if want := "lib,object,object,entry.cjs"; code != 0 || strings.TrimSpace(stdout) != want {
		t.Errorf("exit code %d, stdout %q, stderr %q\nwant 0 and %s", code, stdout, stderr, want)
	}
}

// TestCompileBundleBannerAfterHashbang checks that the banner the hybrid
// shim is runs before the program's code but after its hashbang, which must
// stay first, in both formats.
func TestCompileBundleBannerAfterHashbang(t *testing.T) {
	for _, esm := range []bool{true, false} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"entry.js": "#!/usr/bin/env ramune\nconsole.log(globalThis.__banner);\n"})
		bundled, ok := bundleForCompile(filepath.Join(dir, "entry.js"), esm, false, "globalThis.__banner = 'banner ran';\n")
		if !ok {
			t.Fatal("esbuild did not bundle the program")
		}
		if !strings.HasPrefix(bundled, "#!/usr/bin/env ramune\n") {
			t.Fatalf("esm %v: the bundle does not begin with the hashbang: %q", esm, bundled[:min(len(bundled), 80)])
		}
		code, stdout, stderr := runCompiledBundle(t, bundled, compiledEntryName("entry.js", esm), "")
		if code != 0 || strings.TrimSpace(stdout) != "banner ran" {
			t.Errorf("esm %v: exit code %d, stdout %q, stderr %q", esm, code, stdout, stderr)
		}
	}
}

func TestPrependScript(t *testing.T) {
	for _, tt := range []struct{ code, want string }{
		{"a();\n", "s;\na();\n"},
		{"#!/usr/bin/env ramune\na();\n", "#!/usr/bin/env ramune\ns;\na();\n"},
		{"#!/usr/bin/env ramune", "#!/usr/bin/env ramune\ns;\n"},
	} {
		if got := prependScript(tt.code, "s;\n"); got != tt.want {
			t.Errorf("prependScript(%q) = %q, want %q", tt.code, got, tt.want)
		}
	}
}

// TestCompileTopLevelAwaitProgram compiles a TypeScript ES module program
// with top-level await, with --hybrid, and runs the binary as a user does:
// from another directory, with arguments, once the program's files are
// gone. The binary runs its bundle as ramune run runs the program and exits
// with the program's exit code, and the hybrid shim installs the native
// functions in the ES module bundle.
func TestCompileTopLevelAwaitProgram(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"math.ts": "export function add(a: number, b: number): number {\n\treturn a + b;\n}\n",
		"app.ts": `import { add } from "./math.ts";
const config = await Promise.resolve({ base: 40 });
console.log(add(config.base, 2), import.meta.main, typeof (globalThis as any).__ramuneNativeExports, process.argv.slice(2).join(" "));
process.exitCode = 3;
`,
	})
	output := filepath.Join(dir, "app-bin")
	compileCmd([]string{filepath.Join(dir, "app.ts"), "--hybrid", "-o", output})
	for _, name := range []string{"math.ts", "app.ts"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(output, "one", "two")
	cmd.Dir = t.TempDir()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Fatalf("binary: %v, want exit code 3; stdout %q, stderr %q", err, out, stderr.String())
	}
	if got, want := strings.TrimSpace(string(out)), "42 true object one two"; got != want {
		t.Errorf("stdout = %q, want %q; stderr %q", got, want, stderr.String())
	}
}

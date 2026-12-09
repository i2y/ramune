package ramune_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

// runProgramFile runs the entry of files with RunFile, in a Runtime whose
// console's stderr is returned, and returns RunFile's error and the value of
// expr afterwards.
func runProgramFile(t *testing.T, entryName string, files map[string]string, expr string) (string, error, string) {
	t.Helper()
	probe := newOrSkip(t)
	if err := probe.Close(); err != nil {
		t.Fatalf("closing availability probe: %v", err)
	}
	var stderr bytes.Buffer
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	defer rt.Close()
	dir := writeRunFileFixtures(t, files)
	runErr := ramune.RunFile(rt, filepath.Join(dir, entryName), ramune.RunFileOptions{})
	return evalRunFileString(t, rt, expr), runErr, stderr.String()
}

// A program's event loop ends as Node's does: beforeExit each time it has no
// work left, which its listeners may give it, then exit.
func TestRunFileEmitsBeforeExitAndExit(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `globalThis.__log = [];
let n = 0;
process.on('beforeExit', (code) => {
	__log.push('beforeExit ' + code);
	if (n++ < 2) setTimeout(() => __log.push('timer ' + n), 1);
});
process.on('exit', (code) => {
	__log.push('exit ' + code + ' ' + process._exiting);
	process.exitCode = 3;
});
process.exitCode = 2;
`,
	}, "__log.join() + ' / ' + process.exitCode")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	want := "beforeExit 2,timer 1,beforeExit 2,timer 2,beforeExit 2,exit 2 true / 3"
	if got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

// An exception that nothing handles ends the program: exit is emitted with
// 1, no later task runs, the exception is reported on the console, and
// RunFile returns it.
func TestRunFileUncaughtExceptionEndsProgram(t *testing.T) {
	got, err, stderr := runProgramFile(t, "main.js", map[string]string{
		"main.js": `globalThis.__log = [];
process.on('exit', (code) => __log.push('exit ' + code));
setTimeout(() => { throw new Error('late boom'); }, 1);
setTimeout(() => __log.push('later task'), 50);
`,
	}, "__log.join() + ' / ' + process.exitCode")
	if err == nil || !strings.Contains(err.Error(), "late boom") {
		t.Fatalf("RunFile error = %v, want the uncaught exception", err)
	}
	if got != "exit 1 / 1" {
		t.Fatalf("events = %q, want %q", got, "exit 1 / 1")
	}
	if !strings.Contains(stderr, "Uncaught Error: late boom") {
		t.Fatalf("stderr = %q, want the report of the exception", stderr)
	}
}

// process's uncaughtException listeners get what the entry throws, and the
// program goes on; a rejection that is not an error reaches them as Node's
// UnhandledPromiseRejection.
func TestRunFileUncaughtExceptionListener(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `globalThis.__log = [];
process.on('uncaughtException', (e, origin) => __log.push([e.name, e.code, e.message.slice(0, 20), origin].join(' ')));
setTimeout(() => __log.push('later task'), 5);
Promise.reject(42);
throw new Error('top');
`,
	}, "__log.join(' | ')")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	want := "Error  top uncaughtException | UnhandledPromiseRejection ERR_UNHANDLED_REJECTION This error originate unhandledRejection | later task"
	if got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

// Rejections nothing handled are handled as Node's processTicksAndRejections
// handles them: once a callback's ticks and microtasks have run, before any
// other callback, even a timer already due, and all those a callback left
// together, before the ticks and microtasks their listeners queue. want is
// node's output.
func TestRunFileRejectionsBeforeNextCallback(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `globalThis.__log = [];
process.on('unhandledRejection', (r) => {
	__log.push('rejection ' + r);
	process.nextTick(() => __log.push('tick after rejection ' + r));
	Promise.resolve().then(() => __log.push('microtask after rejection ' + r));
});
setTimeout(() => { __log.push('A'); Promise.reject(1); Promise.reject(2); }, 1);
setTimeout(() => { __log.push('B'); }, 1);
setImmediate(() => __log.push('immediate'));
const start = Date.now();
while (Date.now() - start < 20);
Promise.reject(0);
`,
	}, "__log.join(' | ')")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	want := "rejection 0 | tick after rejection 0 | microtask after rejection 0 | A | rejection 1 | rejection 2 | " +
		"tick after rejection 1 | tick after rejection 2 | microtask after rejection 1 | microtask after rejection 2 | B | immediate"
	if got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

// An uncaughtException listener that throws ends the program with that
// exception, without exit, as Node's process does (exit code 7).
func TestRunFileUncaughtExceptionListenerThrows(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `globalThis.__log = [];
process.on('uncaughtException', () => { throw new Error('in handler'); });
process.on('exit', (code) => __log.push('exit ' + code));
setTimeout(() => { throw new Error('first'); }, 1);
`,
	}, "__log.join()")
	if err == nil || !strings.Contains(err.Error(), "in handler") {
		t.Fatalf("RunFile error = %v, want the listener's exception", err)
	}
	if got != "" {
		t.Fatalf("events = %q, want none", got)
	}
}

// A CommonJS entry is the main module, as in Node: require.main,
// process.mainModule, module.id '.', this, and the modules it requires.
func TestRunFileMainModule(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `const child = require('./child.js');
globalThis.__result = [require.main === module, module.id, process.mainModule === module, this === module.exports,
	module.loaded, module.parent, module.filename === __filename, module.path === __dirname,
	child.isMain, child.mainId, child.parentId, module.children.length, require.cache[__filename] === module].join();
setTimeout(() => { globalThis.__result += ' loaded ' + module.loaded; }, 0);
`,
		"child.js": `module.exports = { isMain: require.main === module, mainId: require.main.id, parentId: module.parent.id };
`,
	}, "__result")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	want := "true,.,true,true,false,,true,true,false,.,.,1,true loaded true"
	if got != want {
		t.Fatalf("main module = %q, want %q", got, want)
	}
}

// An entry with top-level await that never settles makes the exit code 13,
// with a warning, unless process.exitCode is set.
func TestRunFileUnsettledTopLevelAwait(t *testing.T) {
	got, err, stderr := runProgramFile(t, "main.mjs", map[string]string{
		"main.mjs": `globalThis.__log = [];
process.on('exit', (code) => __log.push('exit ' + code));
await new Promise(() => {});
`,
	}, "__log.join()")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if got != "exit 13" {
		t.Fatalf("events = %q, want %q", got, "exit 13")
	}
	if !strings.Contains(stderr, "Detected unsettled top-level await") {
		t.Fatalf("stderr = %q, want the warning", stderr)
	}
}

// A Runtime made without NodeCompat has no process; RunFile still runs a
// plain script in it, and its event loop.
func TestRunFileWithoutNodeCompat(t *testing.T) {
	rt := newOrSkip(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{
		"plain.js": `const v = 41;
setTimeout(() => { globalThis.__result = String(v + 1); }, 1);
`,
	})
	if err := ramune.RunFile(rt, filepath.Join(dir, "plain.js"), ramune.RunFileOptions{}); err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if got := evalRunFileString(t, rt, "globalThis.__result"); got != "42" {
		t.Fatalf("globalThis.__result = %q, want %q", got, "42")
	}
}

// An ES module entry is a module of the loader: each frame names the module
// it is in, by the module's file URL.
func TestRunFileESMEntryStackFramesNameTheirModules(t *testing.T) {
	got, dir := runFileImportMeta(t, "entry.mjs", map[string]string{
		"entry.mjs": `import { helper } from "./lib.mjs";
function main() { helper(); }
main();
`,
		"lib.mjs": `export function helper() {
	globalThis.__result = new Error("here").stack;
}
`,
	})
	helperFrame := "at helper (" + fileURL(filepath.Join(dir, "lib.mjs")) + ":"
	mainFrame := "at main (" + fileURL(filepath.Join(dir, "entry.mjs")) + ":"
	jscHelperFrame := "helper@" + fileURL(filepath.Join(dir, "lib.mjs")) + ":"
	jscMainFrame := "main@" + fileURL(filepath.Join(dir, "entry.mjs")) + ":"
	helperOK := strings.Contains(got, helperFrame) || strings.Contains(got, jscHelperFrame)
	mainOK := strings.Contains(got, mainFrame) || strings.Contains(got, jscMainFrame)
	if !helperOK || !mainOK {
		t.Fatalf("stack =\n%s\nwant helper and main frames in lib.mjs and entry.mjs", got)
	}
}

// A cycle back to an ES module entry sees its live bindings, as in Node.
func TestRunFileESMEntryCycleLiveBindings(t *testing.T) {
	runFileExpectGlobal(t, "entry.mjs", map[string]string{
		"entry.mjs": `import { b, readEntry } from "./b.mjs";
export let a = "initial";
const before = b();
a = "updated";
globalThis.__result = before + " / " + readEntry();
`,
		"b.mjs": `import { a } from "./entry.mjs";
export function b() { return "b sees " + a; }
export function readEntry() { return "b later sees " + a; }
`,
	}, "b sees initial / b later sees updated")
}

// Importing the entry from inside its graph returns the entry's module and
// namespace. A CommonJS module it imports has no main module.
func TestRunFileESMEntrySelfImportAndNoCommonJSMain(t *testing.T) {
	runFileExpectGlobal(t, "entry.mjs", map[string]string{
		"entry.mjs": `import "./child.cjs";
export const n = 42;
export const meta = import.meta;
import("./entry.mjs").then((dynamic) => {
	import("./entry.mjs").then((again) => {
		globalThis.__result = [again === dynamic, dynamic.n === n, dynamic.meta.main, globalThis.__main].join();
	});
});
`,
		"child.cjs": `globalThis.__main = String(require.main) + "/" + String(process.mainModule);
`,
	}, "true,true,true,undefined/undefined")
}

// The self-import cycle of an entry with top-level await never settles. The
// warning is Node's: the file URL, the pending await's line and source, and
// a caret under await.
func TestRunFileESMEntryUnsettledTopLevelAwaitWarning(t *testing.T) {
	source := `export const n = Math.random();
const again = await import("./entry.mjs");
console.log("same module:", again.n === n, "main:", import.meta.main);
`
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
	dir := writeRunFileFixtures(t, map[string]string{"entry.mjs": source})
	if err := ramune.RunFile(rt, filepath.Join(dir, "entry.mjs"), ramune.RunFileOptions{}); err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "Warning: Detected unsettled top-level await at " + fileURL(filepath.Join(real, "entry.mjs")) + ":2\n" +
		"const again = await import(\"./entry.mjs\");\n" +
		"              ^\n\n\n\n"
	if stderr.String() != want {
		t.Fatalf("stderr = %q, want %q", stderr.String(), want)
	}
	if got := evalRunFileString(t, rt, "String(process.exitCode)"); got != "13" {
		t.Fatalf("process.exitCode = %q, want 13", got)
	}
}

// Errors of the entry graph are uncaught: a throw reports the throwing
// module's arrow and frames, and a missing module is Node's
// ERR_MODULE_NOT_FOUND with Node's message.
func TestRunFileESMEntryGraphErrors(t *testing.T) {
	t.Run("throw", func(t *testing.T) {
		_, runErr, stderr := runProgramFile(t, "entry.mjs", map[string]string{
			"entry.mjs": "import { boom } from './lib.mjs';\nboom();\n",
			"lib.mjs":   "export function boom() {\n\tthrow new Error('graph boom');\n}\n",
		}, "String(globalThis.__result)")
		if runErr == nil || !strings.Contains(runErr.Error(), "graph boom") {
			t.Fatalf("RunFile error = %v, want graph boom", runErr)
		}
		if !strings.Contains(stderr, "throw new Error('graph boom')") || !strings.Contains(stderr, "lib.mjs") {
			t.Fatalf("stderr = %q, want the throwing module's arrow and frames", stderr)
		}
	})
	t.Run("not found", func(t *testing.T) {
		_, runErr, stderr := runProgramFile(t, "entry.mjs", map[string]string{
			"entry.mjs": "import './does-not-exist.mjs';\n",
		}, "String(globalThis.__result)")
		if runErr == nil {
			t.Fatalf("RunFile succeeded")
		}
		if !strings.Contains(stderr, "ERR_MODULE_NOT_FOUND") || !strings.Contains(stderr, "Cannot find module") || !strings.Contains(stderr, "imported from") {
			t.Fatalf("stderr = %q, want Node's ERR_MODULE_NOT_FOUND", stderr)
		}
	})
}

// runSourceProgram runs source as the file entryName of a directory holding
// files, which does not hold entryName itself, with RunProgram, in a Runtime
// whose console's stderr is returned, and returns RunProgram's exit code and
// error and the value of expr afterwards.
func runSourceProgram(t *testing.T, entryName, source string, files map[string]string, expr string) (string, int, error, string) {
	t.Helper()
	probe := newOrSkip(t)
	if err := probe.Close(); err != nil {
		t.Fatalf("closing availability probe: %v", err)
	}
	var stderr bytes.Buffer
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	defer rt.Close()
	dir := writeRunFileFixtures(t, files)
	if real, err := realPath(dir); err == nil {
		dir = real
	}
	entry := filepath.Join(dir, entryName)
	code, runErr := ramune.RunProgram(rt, entry, ramune.RunFileOptions{Source: []byte(source), Argv: []string{"--flag"}})
	got := evalRunFileString(t, rt, expr)
	return strings.ReplaceAll(got, dir, "<dir>"), code, runErr, stderr.String()
}

// An ES module entry whose source is given runs as the module of its file,
// which need not exist: its URL is the file's, it is the main module, its
// imports resolve from the file's directory, and it has top-level await.
func TestRunProgramSourceESModule(t *testing.T) {
	got, code, err, stderr := runSourceProgram(t, "app.mjs", `import { value } from './sibling.mjs';
import path from 'node:path';
const fromURL = new URL(import.meta.url).pathname.split('/').pop();
await new Promise((resolve) => setTimeout(resolve, 1));
globalThis.__result = [value, fromURL, import.meta.main, path.basename(import.meta.filename), typeof require, process.argv.slice(2).join()].join();
`, map[string]string{"sibling.mjs": "export const value = 'sibling';\n"}, "globalThis.__result")
	if err != nil || code != 0 {
		t.Fatalf("RunProgram = %d, %v; stderr %q", code, err, stderr)
	}
	if want := "sibling,app.mjs,true,app.mjs,undefined,--flag"; got != want {
		t.Fatalf("result = %q, want %q", got, want)
	}
}

// A CommonJS entry whose source is given is the main module of its file.
func TestRunProgramSourceCommonJS(t *testing.T) {
	got, code, err, stderr := runSourceProgram(t, "app.cjs", `const { value } = require('./sibling.cjs');
globalThis.__result = [value, require.main === module, __filename, process.argv[1]].join();
`, map[string]string{"sibling.cjs": "exports.value = 'sibling';\n"}, "globalThis.__result")
	if err != nil || code != 0 {
		t.Fatalf("RunProgram = %d, %v; stderr %q", code, err, stderr)
	}
	if want := "sibling,true,<dir>" + string(filepath.Separator) + "app.cjs,<dir>" + string(filepath.Separator) + "app.cjs"; got != want {
		t.Fatalf("result = %q, want %q", got, want)
	}
}

// A TypeScript ES module entry whose source is given compiles as the file's.
func TestRunProgramSourceTypeScriptModule(t *testing.T) {
	got, code, err, stderr := runSourceProgram(t, "app.mts", `const n: number = await Promise.resolve(41);
globalThis.__result = String(n + 1);
`, nil, "globalThis.__result")
	if err != nil || code != 0 {
		t.Fatalf("RunProgram = %d, %v; stderr %q", code, err, stderr)
	}
	if got != "42" {
		t.Fatalf("result = %q, want 42", got)
	}
}

// RunProgram returns the exit code the program decides: process.exitCode,
// 13 for top-level await that never settles, and 1 for an exception
// nothing handled, which the console reports.
func TestRunProgramExitCode(t *testing.T) {
	for _, tt := range []struct {
		name, entry, source string
		want                int
		stderr              string
	}{
		{"exitCode", "a.mjs", "process.exitCode = 3;\n", 3, ""},
		{"unsettled await", "b.mjs", "await new Promise(() => {});\n", 13, "Detected unsettled top-level await"},
		{"uncaught", "c.cjs", "setTimeout(() => { throw new Error('boom'); }, 1);\n", 1, "Error: boom"},
		{"rejection", "d.mjs", "await Promise.reject(new TypeError('nope'));\n", 1, "TypeError: nope"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, code, err, stderr := runSourceProgram(t, tt.entry, tt.source, nil, "''")
			if err != nil {
				t.Fatalf("RunProgram: %v", err)
			}
			if code != tt.want {
				t.Fatalf("exit code = %d, want %d; stderr %q", code, tt.want, stderr)
			}
			if !strings.Contains(stderr, tt.stderr) {
				t.Fatalf("stderr = %q, want %q in it", stderr, tt.stderr)
			}
		})
	}
}

// RunProgram returns an error the console did not report, such as a file
// that cannot be read, with the exit code 1.
func TestRunProgramMissingFile(t *testing.T) {
	rt := newRunFileRuntime(t)
	defer rt.Close()
	code, err := ramune.RunProgram(rt, filepath.Join(t.TempDir(), "missing.js"), ramune.RunFileOptions{})
	if err == nil || code != 1 {
		t.Fatalf("RunProgram = %d, %v; want 1 and an error", code, err)
	}
	if !strings.Contains(err.Error(), "ramune: RunProgram:") {
		t.Fatalf("error = %q, want it to name RunProgram", err)
	}
}

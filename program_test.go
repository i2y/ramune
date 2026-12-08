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

package ramune_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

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

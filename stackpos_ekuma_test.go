//go:build !jsc

package ramune

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runStackFixture runs the entry of files with RunFile and returns what it
// printed on standard error and RunFile's error.
func runStackFixture(t *testing.T, entry string, files map[string]string) (string, error) {
	t.Helper()
	var stderr bytes.Buffer
	rt, err := New(NodeCompat(), WithStderr(&stderr))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer rt.Close()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runErr := RunFile(rt, filepath.Join(dir, entry), RunFileOptions{})
	return stderr.String(), runErr
}

// A CommonJS TypeScript entry's frames show the file's lines and columns,
// whatever the types and casts before them.
func TestRunFileTypeScriptEntryStackPositions(t *testing.T) {
	stderr, err := runStackFixture(t, "main.ts", map[string]string{
		"main.ts": "type X = { a: number };\nfunction fail(x: X): void {\n  const y = (x as X)!.a;\n  throw new Error(\"boom\" + y);\n}\nfail({ a: 1 });\n",
	})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("RunFile error = %v, want the uncaught exception", err)
	}
	if !strings.Contains(stderr, "main.ts:4:9)") || !strings.Contains(stderr, "main.ts:6:1)") {
		t.Fatalf("the frames are not at the source's positions:\n%s", stderr)
	}
}

// An uncaught error of an ES module shows the source's line above it, with
// the caret under the frame's column, as Node's does, and the module's
// top-level frame is its URL.
func TestRunFileESModuleArrowShowsSource(t *testing.T) {
	stderr, err := runStackFixture(t, "entry.mjs", map[string]string{
		"lib.mjs":   "export function helper() {\n  throw new Error('here');\n}\n",
		"entry.mjs": "import { helper } from './lib.mjs';\n\nfunction main() {\n  helper();\n}\nmain();\n",
	})
	if err == nil || !strings.Contains(err.Error(), "here") {
		t.Fatalf("RunFile error = %v, want the uncaught exception", err)
	}
	if !strings.Contains(stderr, "/lib.mjs:2\n  throw new Error('here');\n        ^\n") {
		t.Fatalf("no arrow of the source:\n%s", stderr)
	}
	for _, frame := range []string{"at helper (file://", "/lib.mjs:2:9)", "at main (file://", "/entry.mjs:4:3)"} {
		if !strings.Contains(stderr, frame) {
			t.Fatalf("no %q in the frames:\n%s", frame, stderr)
		}
	}
	top := ""
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "/entry.mjs:6:1") {
			top = strings.TrimSpace(line)
		}
	}
	if !strings.HasPrefix(top, "at file://") {
		t.Fatalf("the module's top-level frame is %q, want its URL:\n%s", top, stderr)
	}
}

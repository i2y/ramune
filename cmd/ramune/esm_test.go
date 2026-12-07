package main

import (
	"os"
	"path/filepath"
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
		{"entry.mjs", `["file://<dir>/entry.mjs","<dir>/entry.mjs","<dir>",true,"file://<dir>/sibling.mjs",false]`},
		{"tla.mjs", `["file://<dir>/tla.mjs",true,"file://<dir>/sibling.mjs",false]`},
	} {
		path := filepath.Join(dir, c.entry)
		if got := strings.ReplaceAll(runModule(t, path, []byte(files[c.entry])), dir, "<dir>"); got != c.want {
			t.Errorf("%s: got  %s\nwant %s", c.entry, got, c.want)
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

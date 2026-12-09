package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/modformat"
	"github.com/i2y/ramune/internal/runmain"
)

// writeFile writes data to the file path under dir, making its directories.
func writeFile(t *testing.T, dir, path, data string) string {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	return full
}

// TestRunTypeScriptModuleExtensions runs .cts and .mts entries as ramune run
// does: they are TypeScript, so their types are removed before they run.
func TestRunTypeScriptModuleExtensions(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"entry.cts", "const n: number = 40;\nmodule.exports = { n };\nglobalThis.__result = String(n + 2);\n"},
		{"entry.mts", "const n: number = 40;\nglobalThis.__result = String(n + 2);\n"},
		{"exports.mts", "export const n: number = 40;\nglobalThis.__result = String(n + 2);\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !isTypeScript(tc.name) {
				t.Fatalf("isTypeScript(%s) = false", tc.name)
			}
			file := writeFile(t, t.TempDir(), tc.name, tc.src)
			code, err := transformTypeScript(file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if modformat.IsESM(file, code) {
				t.Fatalf("modformat.IsESM(%s) = true for tsgo's CommonJS output", tc.name)
			}
			rt, err := ramune.New(ramune.NodeCompat())
			if err != nil {
				t.Skipf("engine not available: %v", err)
			}
			defer rt.Close()
			exitCode, err := runmain.Run(rt, file, string(code), runmain.Main, false)
			if err != nil || exitCode != 0 {
				t.Fatalf("running %s: exit code %d, %v", tc.name, exitCode, err)
			}
			v, err := rt.Eval("String(globalThis.__result)")
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			if s, _ := v.GoString(); s != "42" {
				t.Errorf("__result = %q, want \"42\"", s)
			}
		})
	}
}

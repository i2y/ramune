package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/i2y/ramune"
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

// TestPackageScopeType checks that the package scope of a file is found as
// Node's GetPackageScopeConfig finds it: the nearest package.json, read as
// JSON, not one inside node_modules or past it.
func TestPackageScopeType(t *testing.T) {
	for _, tc := range []struct {
		name, pkg, file, want string
	}{
		{"parent", `{"type":"module"}`, "a/b/main.js", "module"},
		{"spaced", "{\n  \"type\" : \"module\"\n}", "main.js", "module"},
		{"commonjs", `{"type":"commonjs"}`, "main.js", "commonjs"},
		{"nested field", `{"name":"p","config":{"type":"module"}}`, "main.js", ""},
		{"invalid", `{"type":"module",`, "main.js", ""},
		// The package.json of the package in node_modules is missing: the
		// search stops at node_modules, as Node's does.
		{"node_modules", `{"type":"module"}`, "node_modules/dep/index.js", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, root, "package.json", tc.pkg)
			file := writeFile(t, root, tc.file, "")
			if got := packageScopeType(file); got != tc.want {
				t.Errorf("packageScopeType(%s) = %q, want %q", tc.file, got, tc.want)
			}
		})
	}

	t.Run("nearest", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "package.json", `{"type":"module"}`)
		writeFile(t, root, "sub/package.json", `{"name":"sub"}`)
		file := writeFile(t, root, "sub/main.js", "")
		if got := packageScopeType(file); got != "" {
			t.Errorf("packageScopeType = %q, want the nearer package.json's \"\"", got)
		}
	})

	// A relative path is the working directory's file: its package.json is
	// the working directory's.
	t.Run("relative", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "package.json", `{"type":"module"}`)
		writeFile(t, root, "main.js", "")
		t.Chdir(root)
		if got := packageScopeType("main.js"); got != "module" {
			t.Errorf("packageScopeType(main.js) = %q, want \"module\"", got)
		}
		if !isESM("main.js", []byte("globalThis.x = 1;\n")) {
			t.Error("isESM(main.js) = false in a \"type\": \"module\" package")
		}
	})

	// With no package.json in the file's directory or any parent, the search
	// ends at the root: on Windows, filepath.Dir of a volume such as C:\ is
	// that volume, and a walk that stopped only at "/" never ended.
	t.Run("terminates", func(t *testing.T) {
		file := writeFile(t, t.TempDir(), "main.js", "")
		done := make(chan struct{})
		go func() {
			packageScopeType(file)
			isESM(file, nil)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the package scope search did not end")
		}
	})
}

// TestIsESMExtensions checks that .mjs is always an ES module, and .cjs and
// .cts are CommonJS whatever the package scope's type.
func TestIsESMExtensions(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "package.json", `{"type":"module"}`)
	for name, want := range map[string]bool{"a.mjs": true, "a.cjs": false, "a.cts": false, "a.js": true} {
		if got := isESM(writeFile(t, root, name, ""), nil); got != want {
			t.Errorf("isESM(%s) = %v, want %v", name, got, want)
		}
	}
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
			if isESM(file, code) {
				t.Fatalf("isESM(%s) = true for tsgo's CommonJS output", tc.name)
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

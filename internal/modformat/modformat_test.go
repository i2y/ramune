package modformat

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
			if got := PackageScopeType(file); got != tc.want {
				t.Errorf("PackageScopeType(%s) = %q, want %q", tc.file, got, tc.want)
			}
		})
	}

	t.Run("nearest", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, root, "package.json", `{"type":"module"}`)
		writeFile(t, root, "sub/package.json", `{"name":"sub"}`)
		file := writeFile(t, root, "sub/main.js", "")
		if got := PackageScopeType(file); got != "" {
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
		if got := PackageScopeType("main.js"); got != "module" {
			t.Errorf("PackageScopeType(main.js) = %q, want \"module\"", got)
		}
		if !IsESM("main.js", []byte("globalThis.x = 1;\n")) {
			t.Error("IsESM(main.js) = false in a \"type\": \"module\" package")
		}
	})

	// With no package.json in the file's directory or any parent, the search
	// ends at the root: on Windows, filepath.Dir of a volume such as C:\ is
	// that volume, and a walk that stopped only at "/" never ended.
	t.Run("terminates", func(t *testing.T) {
		file := writeFile(t, t.TempDir(), "main.js", "")
		done := make(chan struct{})
		go func() {
			PackageScopeType(file)
			IsESM(file, nil)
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
		if got := IsESM(writeFile(t, root, name, ""), nil); got != want {
			t.Errorf("IsESM(%s) = %v, want %v", name, got, want)
		}
	}
}

// TestIsTypeScriptModule checks that .mts is always an ES module and .cts
// always CommonJS, and that other TypeScript files are decided as IsESM
// decides JavaScript ones.
func TestIsTypeScriptModule(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "package.json", `{"type":"commonjs"}`)
	for name, want := range map[string]bool{"a.mts": true, "a.cts": false, "a.ts": false} {
		if got := IsTypeScriptModule(writeFile(t, root, name, ""), nil); got != want {
			t.Errorf("IsTypeScriptModule(%s) = %v, want %v", name, got, want)
		}
	}
	if !IsTypeScriptModule(writeFile(t, root, "b.ts", ""), []byte("export const n: number = 1;\n")) {
		t.Error("IsTypeScriptModule(b.ts) = false for a file with an export statement")
	}
	if !IsTypeScriptModule(writeFile(t, root, "c.ts", ""), []byte("const u: string = import.meta.url;\n")) {
		t.Error("IsTypeScriptModule(c.ts) = false for a file that uses import.meta")
	}
}

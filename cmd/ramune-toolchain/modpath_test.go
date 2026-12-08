package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFindRamuneModDir checks the search for Ramune's own module, which
// compile and transpile use to build against a checkout: the module path
// must match exactly, and the search ends at the root (on Windows,
// filepath.Dir of a volume such as C:\ is that volume).
func TestFindRamuneModDir(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module github.com/i2y/ramune // the runtime\n\ngo 1.27.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findRamuneModDir(sub); got != root {
		t.Errorf("findRamuneModDir(%s) = %q, want %q", sub, got, root)
	}

	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "go.mod"), []byte("module github.com/i2y/ramune-extra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findRamuneModDir(other); got == other {
		t.Errorf("findRamuneModDir took the module github.com/i2y/ramune-extra for Ramune's")
	}

	for data, want := range map[string]string{
		"module github.com/i2y/ramune\n":           "github.com/i2y/ramune",
		"// x\nmodule \"github.com/i2y/ramune\"\n": "github.com/i2y/ramune",
		"go 1.27.1\n": "",
	} {
		if got := goModulePath([]byte(data)); got != want {
			t.Errorf("goModulePath(%q) = %q, want %q", data, got, want)
		}
	}
}

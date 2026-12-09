package gotranspiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Element accesses of typed slices and maps have their elements' static
// types: no type assertion follows them (which Go refuses on a type
// parameter's value and on concrete types), a map's key keeps its type,
// and a slice index is converted to int unless it is an integer literal.
// The program must build and print what JavaScript prints.
func TestElementAccessCompiles(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the transpiled program")
	}
	path := writeTempTS(t, `import { Println } from "go:fmt";

function first<T>(xs: T[]): T {
  return xs[0];
}

function at(xs: number[], i: number): number {
  return xs[i];
}

function lookup(m: Record<string, number>, k: string): number {
  return m[k];
}

const nums = [1, 2, 3];
const rec: Record<string, number> = { a: 1, b: 2 };
Println("first:", first(["a", "b"]));
Println("at:", at(nums, 1));
Println("lookup:", lookup(rec, "b"));
`)
	outDir := t.TempDir()
	if err := TranspileToDir(path, outDir, "main", "v0.0.0-test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "test.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	for _, want := range []string{"return xs[0]\n", "return xs[int(i)]\n", "return m[k]\n"} {
		if !strings.Contains(src, want) {
			t.Errorf("output lacks %q:\n%s", want, src)
		}
	}

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	goMod := "module elementaccess\n\ngo " + GoDirective + "\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => " + root + "\n"
	if err := os.WriteFile(filepath.Join(outDir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "go.sum"), sum, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = outDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go run: %v\n%s\nsource:\n%s", err, out, src)
	}
	if got, want := string(out), "first: a\nat: 2\nlookup: 2\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

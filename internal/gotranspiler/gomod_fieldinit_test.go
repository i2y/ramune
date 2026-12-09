package gotranspiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTranspileWritesToolchainGoMod covers the go.mod that
// TranspileToDir writes: the go directive must track this repository's
// own (1.27.x, not the previously hard-coded 1.26) and the ramune
// requirement must come from the shared helper so compile and transpile
// cannot drift apart.
func TestTranspileWritesToolchainGoMod(t *testing.T) {
	path := writeTempTS(t, `export function add(a: number, b: number): number { return a + b; }
`)
	outDir := t.TempDir()
	if err := TranspileToDir(path, outDir, "main", "v0.0.0-test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(outDir, "go.mod"))
	if err != nil {
		t.Fatalf("go.mod not written: %v", err)
	}
	gomod := string(data)
	if !strings.Contains(gomod, "go "+GoDirective) {
		t.Errorf("go.mod lacks %q:\n%s", "go "+GoDirective, gomod)
	}
	if strings.Contains(gomod, "go 1.26\n") {
		t.Errorf("go.mod still pins the hard-coded go 1.26:\n%s", gomod)
	}
	if !strings.Contains(gomod, "require github.com/i2y/ramune") {
		t.Errorf("go.mod lacks the ramune requirement:\n%s", gomod)
	}
}

// TestFieldInitializersTranspile covers declaration-order field
// initializers in a base class: they must run inside the constructor
// before the constructor body, as JavaScript's [[DefineField]] does.
func TestFieldInitializersTranspile(t *testing.T) {
	path := writeTempTS(t, `
class C {
  count: number = 10;
  label: string = "x";
  constructor() {
    this.count = this.count + 1;
  }
}
`)
	result, err := TranspileFile(path, "main")
	if err != nil {
		t.Fatal(err)
	}
	src := result.GoSource
	t.Logf("output:\n%s", src)
	initIdx := strings.Index(src, "s.Count = 10")
	bodyIdx := strings.Index(src, "s.Count = s.Count + float64(1)")
	labelIdx := strings.Index(src, `s.Label = "x"`)
	if initIdx < 0 {
		t.Errorf("field initializer s.Count = 10 missing")
	}
	if labelIdx < 0 {
		t.Errorf("field initializer s.Label missing")
	}
	if bodyIdx < 0 {
		t.Errorf("constructor body assignment missing")
	}
	if initIdx >= 0 && bodyIdx >= 0 && initIdx > bodyIdx {
		t.Errorf("initializer runs after the constructor body")
	}
	if initIdx >= 0 && labelIdx >= 0 && initIdx > labelIdx {
		t.Errorf("declaration order not preserved (count before label)")
	}
}

// TestFieldInitializersDerivedOrder covers the derived-class ordering:
// super() first, then the instance field initializers, then the rest of
// the constructor body.
func TestFieldInitializersDerivedOrder(t *testing.T) {
	path := writeTempTS(t, `
class B {
  base: number = 1;
  constructor() {}
}
class D extends B {
  own: number = 5;
  constructor() {
    super();
    this.own = this.own + 1000;
  }
}
`)
	result, err := TranspileFile(path, "main")
	if err != nil {
		t.Fatal(err)
	}
	src := result.GoSource
	t.Logf("output:\n%s", src)
	newD := src[strings.Index(src, "func NewD"):]
	superIdx := strings.Index(newD, "s.B = *NewB()")
	initIdx := strings.Index(newD, "s.Own = 5")
	bodyIdx := strings.Index(newD, "s.Own = s.Own + float64(1000)")
	if superIdx < 0 || initIdx < 0 || bodyIdx < 0 {
		t.Fatalf("expected super call, initializer and body assignment in NewD:\n%s", newD)
	}
	if !(superIdx < initIdx && initIdx < bodyIdx) {
		t.Errorf("order is super (%d) then initializers (%d) then body (%d)", superIdx, initIdx, bodyIdx)
	}
}

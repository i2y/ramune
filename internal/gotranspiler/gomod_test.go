package gotranspiler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGoModModulePath(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"simple", "module github.com/i2y/ramune\n\ngo 1.27\n", "github.com/i2y/ramune"},
		{"fork rejected by callers using exact match", "module github.com/i2y/ramune-fork\n\ngo 1.27\n", "github.com/i2y/ramune-fork"},
		{"indented", "module\tgithub.com/i2y/ramune\n", "github.com/i2y/ramune"},
		{"none", "// no module here\ngo 1.27\n", ""},
	}
	for _, tc := range cases {
		if got := goModModulePath([]byte(tc.body)); got != tc.want {
			t.Errorf("%s: goModModulePath = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestGoModModulePathUnquote(t *testing.T) {
	for data, want := range map[string]string{
		"module github.com/i2y/ramune\n":           "github.com/i2y/ramune",
		"// x\nmodule \"github.com/i2y/ramune\"\n": "github.com/i2y/ramune",
		"go 1.27.1\n": "",
		"module github.com/i2y/ramune // the runtime\n": "github.com/i2y/ramune",
	} {
		if got := goModModulePath([]byte(data)); got != want {
			t.Errorf("goModulePath(%q) = %q, want %q", data, got, want)
		}
	}
}

func TestFindModuleUpward(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "go.mod")
	if err := os.WriteFile(mod, []byte("module github.com/i2y/ramune\n\ngo 1.27.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findModuleUpward(deep, "github.com/i2y/ramune"); got != root {
		t.Errorf("findModuleUpward = %q, want %q", got, root)
	}
	// A fork's go.mod must not satisfy the ramune search: the walk may
	// legitimately find a real ramune checkout further up (as when the
	// test runs inside one), but it must never answer the fork's tree.
	if err := os.WriteFile(mod, []byte("module github.com/i2y/ramune-fork\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findModuleUpward(deep, "github.com/i2y/ramune"); got == root {
		t.Errorf("fork matched: findModuleUpward answered the fork tree %q", got)
	}
	// The walk terminates at the filesystem root instead of spinning on
	// the root being its own parent (Windows).
	if got := findModuleUpward(string(filepath.Separator), "github.com/i2y/ramune"); got != "" {
		t.Errorf("root search = %q, want empty", got)
	}
}

func TestRamuneModuleFile(t *testing.T) {
	// Outside a checkout: the toolchain's version, with a v, under
	// GoDirective; a toolchain without a version requires the fallback.
	want := "module app\n\ngo " + GoDirective + "\n\nrequire github.com/i2y/ramune v1.2.3\n"
	if got := ramuneModuleFile("", "app", "v9.9.9", "1.2.3"); got != want {
		t.Errorf("released toolchain: got %q, want %q", got, want)
	}
	want = "module app\n\ngo " + GoDirective + "\n\nrequire github.com/i2y/ramune v9.9.9\n"
	if got := ramuneModuleFile("", "app", "v9.9.9", "dev"); got != want {
		t.Errorf("dev toolchain: got %q, want %q", got, want)
	}

	// Inside a checkout: a replace by it, under the checkout's go line,
	// which may be newer than GoDirective.
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "go.mod"), []byte("module github.com/i2y/ramune\n\ngo 1.99.1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want = "module app\n\ngo 1.99.1\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => " + local + "\n"
	if got := ramuneModuleFile(local, "app", "v9.9.9", "1.2.3"); got != want {
		t.Errorf("checkout: got %q, want %q", got, want)
	}
}

// A released toolchain writes GoDirective as the go line of the modules
// that require the ramune it was built from, so the constant must follow
// this module's own go line.
func TestGoDirectiveIsTheModules(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if got := goModGoVersion(data); got != GoDirective {
		t.Errorf("go.mod's go line is %q, GoDirective is %q", got, GoDirective)
	}
}

// The tests run inside this checkout, as a toolchain built from it does:
// the search finds its root.
func TestFindRamuneModPathInCheckout(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if got := FindRamuneModPath(); got != root {
		t.Errorf("FindRamuneModPath() = %q, want %q", got, root)
	}
}

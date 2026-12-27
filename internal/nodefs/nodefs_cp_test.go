//go:build darwin || linux

package nodefs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// lexically_normal results of libc++ (std::filesystem::path on POSIX).
func TestLexicallyNormal(t *testing.T) {
	for _, c := range [][2]string{
		{"", ""},
		{"/", "/"},
		{"//a//b/", "/a/b/"},
		{"a/./b/..", "a/"},
		{"foo/.///bar/../", "foo/"},
		{"/a/b/../..", "/"},
		{"/..", "/"},
		{"../a", "../a"},
		{"a/../..", ".."},
		{".", "."},
		{"./", "."},
		{"a/..", "."},
		{"a/.", "a/"},
		{"a/b/c/../../d", "a/d"},
	} {
		if got := lexicallyNormal(c[0]); got != c[1] {
			t.Errorf("lexicallyNormal(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

// fs.cp()'s job makes everything fresh: an existing entry is EEXIST, a
// relative link target resolves lexically beside the source, and a FIFO
// ends the copy by kind and destination.
func TestCopyDirRecursiveFresh(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, "sub", "f"), "data", 0640)
	if err := os.Symlink("sub/../sub/f", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "dest")
	opts := CpDirOptions{FreshDestination: true}
	if err := CopyDirRecursive(src, dest, dest, opts); err != nil {
		t.Fatalf("copy: %+v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "sub", "f")); err != nil || string(data) != "data" {
		t.Fatalf("copied file = %q, %v", data, err)
	}
	if st, err := os.Stat(filepath.Join(dest, "sub", "f")); err != nil || st.Mode().Perm() != 0640 {
		t.Fatalf("copied mode = %v, %v", st, err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "link")); err != nil || target != filepath.Join(src, "sub", "f") {
		t.Fatalf("link target = %q, %v", target, err)
	}
	// The destination exists now: mkdir fails with EEXIST and names it.
	err := CopyDirRecursive(src, dest, dest, opts)
	if err == nil || err.Kind != "uv" || err.Code != neg(syscall.EEXIST) || err.Syscall != "mkdir" || err.Path != dest {
		t.Fatalf("second copy = %+v", err)
	}
	if err := syscall.Mkfifo(filepath.Join(src, "pipe"), 0644); err != nil {
		t.Fatal(err)
	}
	dest2 := filepath.Join(dir, "dest2")
	err = CopyDirRecursive(src, dest2, dest2, opts)
	if err == nil || err.Kind != "fifo" || err.Path != filepath.Join(dest2, "pipe") {
		t.Fatalf("fifo copy = %+v", err)
	}
	// cpSync skips it.
	dest3 := filepath.Join(dir, "dest3")
	if err := CpSyncCopyDir(src, dest3, CpDirOptions{}); err != nil {
		t.Fatalf("cpSync with a fifo = %+v", err)
	}
}

// Check is asked about what a copy reads through a link and writes, and its
// error ends the copy; an entry copied as a link is not asked about.
func TestCopyDirRecursiveCheck(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "outside"), filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		fresh, dereference, refused bool
	}{{true, true, true}, {false, true, true}, {true, false, false}, {false, false, false}} {
		dest := filepath.Join(dir, "dest")
		opts := CpDirOptions{Dereference: c.dereference, FreshDestination: c.fresh, Check: func(from, to string) *Error {
			if from != filepath.Join(src, "link") || to != filepath.Join(dest, "link") {
				t.Errorf("Check(%q, %q)", from, to)
			}
			return AccessDenied("no", "FileSystemRead", from)
		}}
		err := CopyDirRecursive(src, dest, dest, opts)
		if refused := err != nil && err.Kind == "denied"; refused != c.refused || !refused && err != nil {
			t.Errorf("%+v: %v", c, err)
		}
		if _, statErr := os.Lstat(filepath.Join(dest, "link")); (statErr != nil) != c.refused {
			t.Errorf("%+v: the entry: %v", c, statErr)
		}
		if err := os.RemoveAll(dest); err != nil {
			t.Fatal(err)
		}
	}
}

package nodefs

import (
	"path/filepath"
	"syscall"
	"testing"
)

// realpath(3) of glibc 2.42, as ctypes calls it on openSUSE Tumbleweed: a
// file followed by a slash, "/." or "/.." must be a directory.
func TestRealpathMatchesGlibc(t *testing.T) {
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "file"), "", 0644)
	for _, c := range []struct {
		name, want string
		code       int
	}{
		{"file", "file", 0},
		{"file/", "", neg(syscall.ENOTDIR)},
		{"file/.", "", neg(syscall.ENOTDIR)},
		{"file/..", "", neg(syscall.ENOTDIR)},
		{"missing/..", "", neg(syscall.ENOENT)},
		{"missing/", "", neg(syscall.ENOENT)},
		{".", ".", 0},
		{"./file//", "", neg(syscall.ENOTDIR)},
		{"file/x", "", neg(syscall.ENOTDIR)},
	} {
		got, code := Realpath(dir + "/" + c.name)
		want := ""
		if c.code == 0 {
			want = filepath.Join(realDir, c.want)
		}
		if got != want || code != c.code {
			t.Errorf("realpath(%q) = %q, %d; want %q, %d", c.name, got, code, want, c.code)
		}
	}
}

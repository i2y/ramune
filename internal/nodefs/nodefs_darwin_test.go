package nodefs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// mkdtemp(3) of Apple's Libc replaces every trailing X, the prefix's
// included, as Node v26.14.0 shows on macOS: mkdtempSync('fooX') is foo and
// seven random characters.
func TestMkdtempReplacesEveryTrailingX(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "fooX")
	path, code := Mkdtemp(prefix + "XXXXXX")
	requireCode(t, code, 0, "mkdtemp")
	base := filepath.Base(path)
	if len(base) != len("fooX")+6 || !strings.HasPrefix(base, "foo") {
		t.Fatalf("mkdtemp(%q) = %q", prefix, path)
	}
	// The seven characters after foo are random letters and digits (an X
	// among them only by chance).
	for _, c := range []byte(base[3:]) {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z') {
			t.Fatalf("mkdtemp(%q) = %q: %q is not a letter or digit", prefix, path, c)
		}
	}
}

// realpath(3) of macOS's libc, as ctypes calls it on macOS 27: a file
// followed by a slash or "/." is the file, and every name has the case the
// file system stores.
func TestRealpathMatchesLibc(t *testing.T) {
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "file"), "", 0644)
	if err := os.Mkdir(filepath.Join(dir, "CaseDir"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, want string
		code       int
	}{
		{"file", "file", 0},
		{"file/", "file", 0},
		{"file/.", "file", 0},
		{"file/..", ".", 0},
		{"missing/..", "", neg(syscall.ENOENT)},
		{"missing/", "", neg(syscall.ENOENT)},
		{".", ".", 0},
		{"./file//", "file", 0},
		{"file/x", "", neg(syscall.ENOTDIR)},
		{"casedir", "CaseDir", 0},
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

// An opendir(3) stream reads each entry once while entries are removed, as
// rimraf-style code does with fs.opendir.
func TestDirReadWhileRemoving(t *testing.T) {
	dir := t.TempDir()
	want := map[string]bool{}
	for i := 0; i < 300; i++ {
		name := fmt.Sprintf("f%03d", i)
		writeTestFile(t, filepath.Join(dir, name), "", 0644)
		want[name] = true
	}
	d, code := Opendir(dir)
	requireCode(t, code, 0, "opendir")
	defer d.Close()
	seen := map[string]bool{}
	for {
		ents, code := d.Read(7)
		requireCode(t, code, 0, "readdir")
		if len(ents) == 0 {
			break
		}
		for _, e := range ents {
			if seen[e.Name] {
				t.Fatalf("%s read twice", e.Name)
			}
			seen[e.Name] = true
			requireCode(t, Unlink(filepath.Join(dir, e.Name)), 0, "unlink")
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("read %d of %d entries", len(seen), len(want))
	}
}

// libuv copies a file on macOS with copyfile(3), which does not copy a
// directory without COPYFILE_RECURSIVE: Node v26.14.0's copyFileSync of a
// directory fails with ENOTSUP there. (On Linux the result depends on the
// file system: a directory whose size is 0 copies as an empty file.)
func TestCopyfileFromDirectory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source-dir")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	requireCode(t, CopyFile(src, filepath.Join(dir, "dest"), 0), -int(syscall.ENOTSUP), "copyfile")
}

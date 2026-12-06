//go:build darwin || linux

package nodefs

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func neg(errno syscall.Errno) int { return -int(errno) }

func requireCode(t *testing.T, got, want int, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s code = %d, want %d", what, got, want)
	}
}

func writeTestFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func TestAccessOpenClose(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "abc", 0644)
	requireCode(t, Access(p, 0), 0, "access existing")
	requireCode(t, Access(filepath.Join(dir, "missing"), 0), neg(syscall.ENOENT), "access missing")

	fd, code := Open(p, os.O_RDONLY, 0)
	requireCode(t, code, 0, "open existing")
	requireCode(t, Close(fd), 0, "close")
	requireCode(t, Close(fd), neg(syscall.EBADF), "close again")
	fd, code = Open(filepath.Join(dir, "missing"), os.O_RDONLY, 0)
	if fd != -1 || code != neg(syscall.ENOENT) {
		t.Fatalf("open missing = fd %d code %d", fd, code)
	}
	fd, code = Open(filepath.Join(dir, "created"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	requireCode(t, code, 0, "create")
	_ = Close(fd)
	st, err := os.Stat(filepath.Join(dir, "created"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("created mode = %o", st.Mode().Perm())
	}
}

func TestReadWritePositionsAndVectors(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "abcdef", 0644)
	fd, code := Open(p, os.O_RDWR, 0)
	requireCode(t, code, 0, "open")
	defer Close(fd)

	buf := make([]byte, 2)
	n, code := Read(fd, buf, 2)
	if n != 2 || code != 0 || string(buf) != "cd" {
		t.Fatalf("pread = %d,%d,%q", n, code, buf)
	}
	// pread does not move the file position.
	n, code = Read(fd, buf, -1)
	if n != 2 || code != 0 || string(buf) != "ab" {
		t.Fatalf("read after pread = %d,%d,%q", n, code, buf)
	}
	n, code = Write(fd, []byte("XY"), 1)
	if n != 2 || code != 0 {
		t.Fatalf("pwrite = %d,%d", n, code)
	}
	data, err := os.ReadFile(p)
	if err != nil || string(data) != "aXYdef" {
		t.Fatalf("data %q err %v", data, err)
	}

	_, _ = Writev(fd, [][]byte{[]byte("12"), []byte("34")}, 0)
	out := make([][]byte, 2)
	out[0], out[1] = make([]byte, 2), make([]byte, 2)
	n, code = Readv(fd, out, 0)
	if n != 4 || code != 0 || string(out[0]) != "12" || string(out[1]) != "34" {
		t.Fatalf("vectors = %d,%d,%q,%q", n, code, out[0], out[1])
	}
	if n, code := Readv(fd, nil, 0); n != -1 || code != neg(syscall.EINVAL) {
		t.Fatalf("empty readv = %d,%d", n, code)
	}
	if n, code := Writev(fd, nil, 0); n != -1 || code != neg(syscall.EINVAL) {
		t.Fatalf("empty writev = %d,%d", n, code)
	}
	if n, code := Read(-1, buf, -1); n != 0 || code != neg(syscall.EBADF) {
		t.Fatalf("bad read = %d,%d", n, code)
	}
	if n, code := Write(-1, []byte("x"), -1); n != -1 || code != neg(syscall.EBADF) {
		t.Fatalf("bad write = %d,%d", n, code)
	}
}

func TestStatLstatFstatAndStatfs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "abc", 0640)
	if err := os.Symlink("file", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	st, code := StatPath(p)
	requireCode(t, code, 0, "stat")
	if st.Size != 3 || st.Mode&uint64(os.ModePerm) != 0640 || st.Mode&unix.S_IFMT != unix.S_IFREG {
		t.Fatalf("stat = %+v", st)
	}
	lst, code := Lstat(filepath.Join(dir, "link"))
	requireCode(t, code, 0, "lstat")
	if lst.Mode&unix.S_IFMT != unix.S_IFLNK {
		t.Fatalf("lstat mode = %o", lst.Mode)
	}
	fst, code := Lstat(p)
	requireCode(t, code, 0, "lstat file")
	if fst.Ino != st.Ino {
		t.Fatalf("inode mismatch")
	}
	fd, code := Open(p, os.O_RDONLY, 0)
	requireCode(t, code, 0, "open")
	fstat, code := Fstat(fd)
	_ = Close(fd)
	requireCode(t, code, 0, "fstat")
	if fstat.Ino != st.Ino || fstat.Size != 3 {
		t.Fatalf("fstat = %+v", fstat)
	}
	if _, code := StatPath(filepath.Join(dir, "missing")); code != neg(syscall.ENOENT) {
		t.Fatalf("stat missing = %d", code)
	}
	if _, code := StatPath(filepath.Join(p, "child")); code != neg(syscall.ENOTDIR) {
		t.Fatalf("stat notdir = %d", code)
	}
	sfs, code := Statfs(dir)
	requireCode(t, code, 0, "statfs")
	if sfs.Bsize == 0 || sfs.Blocks == 0 {
		t.Fatalf("statfs = %+v", sfs)
	}
	if _, code := Statfs(filepath.Join(dir, "missing")); code != neg(syscall.ENOENT) {
		t.Fatalf("statfs missing = %d", code)
	}
}

func TestScandirAndDir(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "z"), "", 0644)
	writeTestFile(t, filepath.Join(dir, "a"), "", 0644)
	if err := os.Mkdir(filepath.Join(dir, "d"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("z", filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	entries, code := Scandir(dir)
	requireCode(t, code, 0, "scandir")
	var names []string
	types := map[string]int{}
	for _, ent := range entries {
		names = append(names, ent.Name)
		types[ent.Name] = ent.Type
	}
	if !reflect.DeepEqual(names, []string{"a", "d", "l", "z"}) {
		t.Fatalf("scandir names = %v", names)
	}
	if types["a"] != UV_DIRENT_FILE || types["d"] != UV_DIRENT_DIR || types["l"] != UV_DIRENT_LINK {
		t.Fatalf("types = %v", types)
	}
	if _, code := Scandir(filepath.Join(dir, "missing")); code != neg(syscall.ENOENT) {
		t.Fatalf("scandir missing = %d", code)
	}
	if _, code := Scandir(filepath.Join(dir, "a")); code != neg(syscall.ENOTDIR) {
		t.Fatalf("scandir file = %d", code)
	}

	d, code := Opendir(dir)
	requireCode(t, code, 0, "opendir")
	var all []string
	for {
		part, c := d.Read(2)
		requireCode(t, c, 0, "readdir")
		if len(part) == 0 {
			break
		}
		for _, ent := range part {
			all = append(all, ent.Name)
		}
	}
	requireCode(t, d.Close(), 0, "closedir")
	sort.Strings(all)
	if !reflect.DeepEqual(all, []string{"a", "d", "l", "z"}) {
		t.Fatalf("readdir all = %v", all)
	}
	if _, code := Opendir(filepath.Join(dir, "a")); code != neg(syscall.ENOTDIR) {
		t.Fatalf("opendir file = %d", code)
	}
}

func TestMkdirRmdirUnlinkRenameLink(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	requireCode(t, Mkdir(sub, 0750), 0, "mkdir")
	requireCode(t, Mkdir(sub, 0750), neg(syscall.EEXIST), "mkdir existing")
	writeTestFile(t, filepath.Join(sub, "f"), "x", 0644)
	requireCode(t, Rmdir(sub), neg(syscall.ENOTEMPTY), "rmdir nonempty")
	requireCode(t, Rmdir(filepath.Join(dir, "missing")), neg(syscall.ENOENT), "rmdir missing")
	requireCode(t, Unlink(filepath.Join(sub, "f")), 0, "unlink")
	requireCode(t, Unlink(filepath.Join(sub, "f")), neg(syscall.ENOENT), "unlink missing")
	requireCode(t, Rmdir(sub), 0, "rmdir")

	writeTestFile(t, filepath.Join(dir, "a"), "x", 0644)
	requireCode(t, Rename(filepath.Join(dir, "a"), filepath.Join(dir, "b")), 0, "rename")
	requireCode(t, Rename(filepath.Join(dir, "a"), filepath.Join(dir, "c")), neg(syscall.ENOENT), "rename missing")
	requireCode(t, Link(filepath.Join(dir, "b"), filepath.Join(dir, "hard")), 0, "link")
	requireCode(t, Symlink("b", filepath.Join(dir, "sym"), 0), 0, "symlink")
	target, code := Readlink(filepath.Join(dir, "sym"))
	if code != 0 || target != "b" {
		t.Fatalf("readlink = %q,%d", target, code)
	}
	if _, code := Readlink(filepath.Join(dir, "b")); code != neg(syscall.EINVAL) {
		t.Fatalf("readlink nonlink = %d", code)
	}
	requireCode(t, Unlink(filepath.Join(dir, "sub2")), neg(syscall.ENOENT), "unlink missing 2")
}

func TestMkdtempAndMkstemp(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "tmp-")
	path1, code := Mkdtemp(prefix + "XXXXXX")
	requireCode(t, code, 0, "mkdtemp")
	path2, code := Mkdtemp(prefix + "XXXXXX")
	requireCode(t, code, 0, "mkdtemp second")
	if path1 == path2 || !strings.HasPrefix(path1, prefix) || len(path1) != len(prefix)+6 {
		t.Fatalf("mkdtemp paths %q %q", path1, path2)
	}
	st, err := os.Stat(path1)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		t.Fatalf("mkdtemp stat %v %v", st, err)
	}
	// A failure leaves the template as mkdtemp(3) left it: its X's replaced.
	missing := filepath.Join(dir, "missing", "x-")
	left, code := Mkdtemp(missing + "XXXXXX")
	requireCode(t, code, neg(syscall.ENOENT), "mkdtemp missing parent")
	if !strings.HasPrefix(left, missing) || len(left) != len(missing)+6 || strings.HasSuffix(left, "XXXXXX") {
		t.Fatalf("mkdtemp missing parent left %q", left)
	}
	file1, fd1, code := Mkstemp(prefix + "XXXXXX")
	requireCode(t, code, 0, "mkstemp")
	if !strings.HasPrefix(file1, prefix) || len(file1) != len(prefix)+6 {
		t.Fatalf("mkstemp path %q", file1)
	}
	fst, err := os.Stat(file1)
	if err != nil || fst.Mode().Perm() != 0600 {
		t.Fatalf("mkstemp mode %v %v", fst, err)
	}
	n, code := Write(fd1, []byte("x"), -1)
	if n != 1 || code != 0 {
		t.Fatalf("mkstemp write = %d,%d", n, code)
	}
	_ = Close(fd1)
	// uv__fs_mkstemp clobbers the template of a failed request.
	if path, _, code := Mkstemp(missing + "XXXXXX"); code != neg(syscall.ENOENT) || path != "" {
		t.Fatalf("mkstemp missing parent = %q, %d", path, code)
	}
	if _, _, code := Mkstemp(prefix + "XXXXX"); code != neg(syscall.EINVAL) {
		t.Fatalf("mkstemp short template = %d", code)
	}
}

func TestRealpath(t *testing.T) {
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "", 0644)
	got, code := Realpath(p)
	if code != 0 || got != filepath.Join(realDir, "file") {
		t.Fatalf("realpath = %q,%d want %q", got, code, filepath.Join(realDir, "file"))
	}
	if _, code := Realpath(filepath.Join(dir, "missing")); code != neg(syscall.ENOENT) {
		t.Fatalf("realpath missing = %d", code)
	}
	if _, code := Realpath(""); code != neg(syscall.ENOENT) {
		t.Fatalf("realpath empty = %d", code)
	}
	_ = os.Symlink("loop2", filepath.Join(dir, "loop1"))
	_ = os.Symlink("loop1", filepath.Join(dir, "loop2"))
	if _, code := Realpath(filepath.Join(dir, "loop1")); code != neg(syscall.ELOOP) {
		t.Fatalf("realpath loop = %d", code)
	}
	if _, code := Realpath(filepath.Join(p, "child")); code != neg(syscall.ENOTDIR) {
		t.Fatalf("realpath notdir = %d", code)
	}
}

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, src, "copy me", 0751)
	requireCode(t, CopyFile(src, dst, 0), 0, "copyfile")
	data, err := os.ReadFile(dst)
	if err != nil || string(data) != "copy me" {
		t.Fatalf("copied %q %v", data, err)
	}
	st, err := os.Stat(dst)
	if err != nil || st.Mode().Perm() != 0751 {
		t.Fatalf("copied mode %v %v", st, err)
	}
	requireCode(t, CopyFile(src, dst, UV_FS_COPYFILE_EXCL), neg(syscall.EEXIST), "copyfile excl")
	requireCode(t, CopyFile(filepath.Join(dir, "missing"), dst, 0), neg(syscall.ENOENT), "copyfile missing")
	requireCode(t, CopyFile(src, filepath.Join(dir, "missing", "dst"), 0), neg(syscall.ENOENT), "copyfile missing parent")
	requireCode(t, CopyFile(src, dst, 8), neg(syscall.EINVAL), "copyfile bad flags")
	requireCode(t, CopyFile(src, src, 0), 0, "same file")
	data, _ = os.ReadFile(src)
	if string(data) != "copy me" {
		t.Fatalf("same file truncated: %q", data)
	}
	if runtime.GOOS == "darwin" {
		requireCode(t, CopyFile(src, filepath.Join(dir, "clone"), UV_FS_COPYFILE_FICLONE_FORCE), enosys(), "ficlone force")
	}
}

func TestChmodChownTruncateSync(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "abcdef", 0644)
	requireCode(t, Chmod(p, 0600), 0, "chmod")
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0600 {
		t.Fatalf("chmod mode %o", st.Mode().Perm())
	}
	requireCode(t, Chmod(filepath.Join(dir, "missing"), 0600), neg(syscall.ENOENT), "chmod missing")
	fd, code := Open(p, os.O_RDWR, 0)
	requireCode(t, code, 0, "open")
	requireCode(t, Fchmod(fd, 0640), 0, "fchmod")
	requireCode(t, Ftruncate(fd, 3), 0, "ftruncate")
	requireCode(t, Fsync(fd), 0, "fsync")
	requireCode(t, Fdatasync(fd), 0, "fdatasync")
	_ = Close(fd)
	st, _ = os.Stat(p)
	if st.Size() != 3 || st.Mode().Perm() != 0640 {
		t.Fatalf("after fchmod/ftruncate %v", st)
	}
	requireCode(t, Ftruncate(-1, 1), neg(syscall.EBADF), "bad ftruncate")
	requireCode(t, Fsync(-1), neg(syscall.EBADF), "bad fsync")
	requireCode(t, Fdatasync(-1), neg(syscall.EBADF), "bad fdatasync")
	requireCode(t, Fchmod(-1, 0644), neg(syscall.EBADF), "bad fchmod")

	uid, gid := os.Getuid(), os.Getgid()
	requireCode(t, Chown(p, uid, gid), 0, "chown self")
	requireCode(t, Fchown(fd, uid, gid), neg(syscall.EBADF), "closed fchown")
	if err := os.Symlink("file", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	requireCode(t, Lchown(filepath.Join(dir, "link"), uid, gid), 0, "lchown")
	requireCode(t, Chown(filepath.Join(dir, "missing"), uid, gid), neg(syscall.ENOENT), "chown missing")
}

func TestUtimeFutimeLutime(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	writeTestFile(t, p, "", 0644)
	requireCode(t, Utime(p, 1000000000.123456789, 1111111111.222222222), 0, "utime")
	st, code := StatPath(p)
	requireCode(t, code, 0, "stat")
	if st.Atim.Sec != 1000000000 || st.Mtim.Sec != 1111111111 {
		t.Fatalf("times %+v", st)
	}
	// uv__fs_to_timespec turns -0.25 into (-1, 750000000).
	requireCode(t, Utime(p, -0.25, -1.25), 0, "negative utime")
	st, _ = StatPath(p)
	if st.Atim.Sec != -1 || st.Atim.Nsec != 750000000 || st.Mtim.Sec != -2 || st.Mtim.Nsec != 750000000 {
		t.Fatalf("negative times %+v", st)
	}
	requireCode(t, Utime(filepath.Join(dir, "missing"), 1, 1), neg(syscall.ENOENT), "utime missing")

	fd, code := Open(p, os.O_RDWR, 0)
	requireCode(t, code, 0, "open")
	requireCode(t, Futime(fd, 1200000000.25, 1300000000.5), 0, "futime")
	requireCode(t, Futime(fd, math.Inf(1), math.NaN()), 0, "futime now omit")
	requireCode(t, Futime(-1, 1, 1), neg(syscall.EBADF), "bad futime")
	_ = Close(fd)
	if err := os.Symlink("missing-target", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	requireCode(t, Lutime(filepath.Join(dir, "link"), 1400000000, 1500000000), 0, "lutime")
	lst, code := Lstat(filepath.Join(dir, "link"))
	requireCode(t, code, 0, "lstat link")
	if lst.Mtim.Sec != 1500000000 {
		t.Fatalf("lutime did not change symlink: %+v", lst)
	}
}

func TestReadFileWriteFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	data := bytes.Repeat([]byte("abcdefgh"), 25000) // 200000 bytes exercises repeated heap-buffer growth.
	if err := WriteFile(p, data, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644); err != nil {
		t.Fatalf("WriteFile path: %+v", err)
	}
	got, err := ReadFile(p, os.O_RDONLY)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("ReadFile len %d err %+v", len(got), err)
	}
	if _, err := ReadFile(filepath.Join(dir, "missing"), os.O_RDONLY); err == nil || err.Kind != "uv" || err.Code != neg(syscall.ENOENT) || err.Syscall != "open" || err.Path == "" || !err.HasPath {
		t.Fatalf("ReadFile open error %+v", err)
	}
	// An empty path is a path: open('') fails, and its error names ''.
	if _, err := ReadFile("", os.O_RDONLY); err == nil || err.Code != neg(syscall.ENOENT) || err.Syscall != "open" || !err.HasPath || err.Path != "" {
		t.Fatalf("ReadFile empty path error %+v", err)
	}

	fd, code := Open(p, os.O_RDONLY, 0)
	requireCode(t, code, 0, "open")
	prefix := make([]byte, 3)
	_, _ = Read(fd, prefix, -1)
	part, err := ReadFileFD(fd)
	_ = Close(fd)
	if err != nil || !bytes.Equal(part, data[3:]) {
		t.Fatalf("ReadFile fd len %d err %+v", len(part), err)
	}

	fd, code = Open(p, os.O_WRONLY, 0)
	requireCode(t, code, 0, "open write")
	if err := WriteFileFD(fd, []byte("Z")); err != nil {
		t.Fatalf("WriteFile fd %+v", err)
	}
	// The fd form must not close the descriptor.
	if c := Close(fd); c != 0 {
		t.Fatalf("fd was closed or invalid: %d", c)
	}
}

func TestMkdirp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a", "b", "c")
	first, err := Mkdirp(target, 0755)
	if err != nil || first != filepath.Join(dir, "a") {
		t.Fatalf("Mkdirp first %q err %+v", first, err)
	}
	for _, p := range []string{filepath.Join(dir, "a"), filepath.Join(dir, "a", "b"), target} {
		if st, e := os.Stat(p); e != nil || !st.IsDir() {
			t.Fatalf("missing mkdirp component %s", p)
		}
	}
	first, err = Mkdirp(target, 0755)
	if err != nil || first != "" {
		t.Fatalf("existing first %q err %+v", first, err)
	}
	file := filepath.Join(dir, "file")
	writeTestFile(t, file, "", 0644)
	_, err = Mkdirp(filepath.Join(file, "child"), 0755)
	if err == nil || err.Kind != "uv" || err.Code != neg(syscall.ENOTDIR) || err.Syscall != "mkdir" || err.Path != filepath.Join(file, "child") {
		t.Fatalf("file mkdirp error %+v", err)
	}
}

func TestReadDirRecursive(t *testing.T) {
	dir := t.TempDir()
	// Creation order intentionally differs from lexical order.
	writeTestFile(t, filepath.Join(dir, "z"), "", 0644)
	if err := os.Mkdir(filepath.Join(dir, "b"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "b", "x"), "", 0644)
	if err := os.Mkdir(filepath.Join(dir, "a"), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "a", "y"), "", 0644)
	if err := os.Symlink("b", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	walk, err := ReadDirRecursive(dir)
	if err != nil {
		t.Fatalf("ReadDirRecursive %+v", err)
	}
	var names, dirs []string
	var types, counts []int
	for _, d := range walk {
		dirs = append(dirs, d.Relative)
		counts = append(counts, len(d.Entries))
		for _, e := range d.Entries {
			names = append(names, AppendPathComponent(d.Relative, e.Name))
			types = append(types, e.Type)
		}
	}
	wantNames := []string{"a", "b", "link", "z", "a/y", "b/x", "link/x"}
	wantTypes := []int{UV_DIRENT_DIR, UV_DIRENT_DIR, UV_DIRENT_LINK, UV_DIRENT_FILE, UV_DIRENT_FILE, UV_DIRENT_FILE, UV_DIRENT_FILE}
	// The breadth-first order above is the C++ tree traversal. link is followed
	// but remains a LINK entry in its parent's listing.
	if !reflect.DeepEqual(names, wantNames) || !reflect.DeepEqual(types, wantTypes) {
		t.Fatalf("names %v types %v", names, types)
	}
	if want := []string{"", "a", "b", "link"}; !reflect.DeepEqual(dirs, want) || !reflect.DeepEqual(counts, []int{4, 1, 1, 1}) {
		t.Fatalf("dirs %v counts %v", dirs, counts)
	}
	if _, err := ReadDirRecursive(filepath.Join(dir, "missing")); err == nil || err.Code != neg(syscall.ENOENT) || err.Syscall != "scandir" {
		t.Fatalf("missing recursive error %+v", err)
	}
}

func TestRmAndExistsSync(t *testing.T) {
	dir := t.TempDir()
	if err := Rm(filepath.Join(dir, "missing"), 0, true, 0); err != nil {
		t.Fatalf("rm missing %+v", err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(sub, "f"), "", 0644)
	if err := Rm(sub, 0, false, 0); err == nil || err.Kind != "node" || err.NodeCode != "ERR_FS_EISDIR" || err.Message != "Path is a directory: "+sub {
		t.Fatalf("rm dir error %+v", err)
	}
	if err := Rm(sub, 0, true, 0); err != nil {
		t.Fatalf("rm recursive %+v", err)
	}
	if ExistsSync(sub) {
		t.Fatal("removed path still exists")
	}
	writeTestFile(t, filepath.Join(dir, "f"), "", 0644)
	if !ExistsSync(filepath.Join(dir, "f")) {
		t.Fatal("ExistsSync false for file")
	}
}

func TestCpSyncCheckPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	writeTestFile(t, file, "", 0644)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}
	if err := CpSyncCheckPaths(file, filepath.Join(dir, "out"), true, true); err != nil {
		t.Fatalf("check file %+v", err)
	}
	if err := CpSyncCheckPaths(file, file, true, true); err == nil || err.NodeCode != "ERR_FS_CP_EINVAL" || err.Message != "src and dest cannot be the same "+file {
		t.Fatalf("same error %+v", err)
	}
	if err := CpSyncCheckPaths(file, sub, true, true); err == nil || err.NodeCode != "ERR_FS_CP_NON_DIR_TO_DIR" {
		t.Fatalf("file to dir error %+v", err)
	}
	if err := CpSyncCheckPaths(sub, file, true, true); err == nil || err.NodeCode != "ERR_FS_CP_DIR_TO_NON_DIR" {
		t.Fatalf("dir to file error %+v", err)
	}
	if err := CpSyncCheckPaths(sub, filepath.Join(sub, "inside"), true, true); err == nil || err.NodeCode != "ERR_FS_CP_EINVAL" || !strings.Contains(err.Message, "subdirectory of self") {
		t.Fatalf("subdir error %+v", err)
	}
	if err := CpSyncCheckPaths(sub, filepath.Join(dir, "out"), true, false); err == nil || err.NodeCode != "ERR_FS_EISDIR" || !strings.Contains(err.Message, "Recursive option not enabled") {
		t.Fatalf("nonrecursive error %+v", err)
	}
	if err := CpSyncCheckPaths(filepath.Join(dir, "missing"), filepath.Join(dir, "out"), true, true); err == nil || err.Kind != "uv" || err.Code != neg(syscall.ENOENT) {
		t.Fatalf("missing source %+v", err)
	}
}

func TestCpSyncOverrideFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, src, "abc", 0644)
	err := CpSyncOverrideFile(src, dst, 0, false)
	if err == nil || err.Kind != "errno" || err.Code != 0 || err.Syscall != "unlink" || err.Path != dst {
		t.Fatalf("missing dest override error %+v", err)
	}
	writeTestFile(t, dst, "old", 0644)
	if err := CpSyncOverrideFile(src, dst, 0, false); err != nil {
		t.Fatalf("override existing %+v", err)
	}
	data, _ := os.ReadFile(dst)
	if string(data) != "abc" {
		t.Fatalf("override content %q", data)
	}
}

func TestCpSyncCopyDir(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, "f"), "data", 0640)
	if err := os.Mkdir(filepath.Join(src, "sub"), 0750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(src, "sub", "g"), "nested", 0600)
	dst := filepath.Join(dir, "dst")
	if err := CpSyncCopyDir(src, dst, true, false, false, false, false); err != nil {
		t.Fatalf("copy dir %+v", err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "sub", "g"))
	if err != nil || string(data) != "nested" {
		t.Fatalf("copied nested %q %v", data, err)
	}
	st, err := os.Stat(filepath.Join(dst, "sub"))
	if err != nil || st.Mode().Perm() != 0750 {
		t.Fatalf("copied dir mode %v %v", st, err)
	}

	// skip_existing leaves the destination file unchanged.
	writeTestFile(t, filepath.Join(dst, "f"), "old", 0644)
	writeTestFile(t, filepath.Join(src, "f"), "new", 0640)
	if err := CpSyncCopyDir(src, dst, false, false, false, false, false); err != nil {
		t.Fatalf("copy skip %+v", err)
	}
	data, _ = os.ReadFile(filepath.Join(dst, "f"))
	if string(data) != "old" {
		t.Fatalf("skip copied %q", data)
	}
	// errorOnExist reports Node's special ERR_FS_CP_EEXIST object.
	if err := CpSyncCopyDir(src, dst, false, false, true, false, false); err == nil || err.NodeCode != "ERR_FS_CP_EEXIST" || !strings.Contains(err.Message, "already exists") {
		t.Fatalf("errorOnExist %+v", err)
	}
	// force overwrites.
	if err := CpSyncCopyDir(src, dst, true, false, false, false, false); err != nil {
		t.Fatalf("copy force %+v", err)
	}
	data, _ = os.ReadFile(filepath.Join(dst, "f"))
	if string(data) != "new" {
		t.Fatalf("force copied %q", data)
	}
}

func TestCopyTimestampsQuick(t *testing.T) {
	// Keep a timestamp-sensitive copy case small and deterministic: copy
	// completes before checking whether the destination time is close to the
	// source rather than exactly equal at filesystem precision.
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	writeTestFile(t, src, "x", 0644)
	past := time.Unix(1200000000, 0)
	if err := os.Chtimes(src, past, past); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dst, "old", 0644)
	if err := CpSyncOverrideFile(src, dst, 0, true); err != nil {
		t.Fatalf("override preserve %+v", err)
	}
	st, code := StatPath(dst)
	requireCode(t, code, 0, "stat dst")
	if st.Mtim.Sec != 1200000000 {
		t.Fatalf("mtime sec %d", st.Mtim.Sec)
	}
}

// MKDirpAsync's steps: the first directory made, an existing directory
// settled by its stat, and errors that name the path that failed.
func TestMkdirpAsync(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a", "b", "c")
	first, code, _ := MkdirpAsync(target, 0777)
	if code != 0 || first != filepath.Join(dir, "a") {
		t.Fatalf("mkdirp = %q, %d", first, code)
	}
	first, code, _ = MkdirpAsync(target, 0777)
	if code != 0 || first != "" {
		t.Fatalf("mkdirp existing = %q, %d", first, code)
	}
	file := filepath.Join(dir, "file")
	writeTestFile(t, file, "", 0644)
	if _, code, path := MkdirpAsync(file, 0777); code != neg(syscall.EEXIST) || path != file {
		t.Fatalf("mkdirp over a file = %d, %q", code, path)
	}
	// Below a file: mkdir is ENOTDIR, which names the path it made.
	below := filepath.Join(file, "x", "y")
	if _, code, path := MkdirpAsync(below, 0777); code != neg(syscall.ENOTDIR) || path != below {
		t.Fatalf("mkdirp below a file = %d, %q", code, path)
	}
}

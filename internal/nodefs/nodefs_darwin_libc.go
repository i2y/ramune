//go:build darwin

package nodefs

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// libc holds the C library functions libuv calls on macOS for which Go's
// packages have no counterpart: realpath(3), which gives each name the case
// the file system stores (getattrlist), opendir(3), readdir_r(3) and
// closedir(3) on one stream, futimens(2), and mkdtemp(3) and mkostemp(3),
// which leave the template as they changed it.
var libc struct {
	once                        sync.Once
	realpath, free              uintptr
	opendir, readdirR, closedir uintptr
	futimens, mkdtemp, mkostemp uintptr
}

func loadLibc() {
	libc.once.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic("nodefs: " + err.Error())
		}
		for _, f := range []struct {
			addr *uintptr
			name string
		}{
			{&libc.realpath, symRealpath},
			{&libc.free, "free"},
			{&libc.opendir, symOpendir},
			{&libc.readdirR, symReaddirR},
			{&libc.closedir, "closedir"},
			{&libc.futimens, "futimens"},
			{&libc.mkdtemp, "mkdtemp"},
			{&libc.mkostemp, "mkostemp"},
		} {
			addr, err := purego.Dlsym(lib, f.name)
			if err != nil {
				panic("nodefs: " + err.Error())
			}
			*f.addr = addr
		}
	})
}

// cString is s as a NUL-terminated C string. A C function sees s up to its
// first NUL byte.
func cString(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// goString copies the NUL-terminated C string at p.
func goString(p uintptr) string {
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	n := 0
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

// libcCode is the libuv code of the errno a libc call left. purego reads
// errno as a machine word; errno is an int.
func libcCode(errno uintptr) int { return -int(int32(errno)) }

// Realpath follows uv__fs_realpath: realpath(3) with a NULL buffer, whose
// result libuv copies and frees.
func Realpath(path string) (string, int) {
	loadLibc()
	p := cString(path)
	for {
		r, _, errno := purego.SyscallN(libc.realpath, uintptr(unsafe.Pointer(&p[0])), 0)
		if r == 0 {
			if code := libcCode(errno); code != -int(syscall.EINTR) {
				return "", code
			}
			continue
		}
		resolved := goString(r)
		purego.SyscallN(libc.free, r)
		return resolved, 0
	}
}

// Mkdtemp follows uv_fs_mkdtemp: mkdtemp(3) on libuv's copy of the template,
// which it changes in place. It returns the directory's path, or the error
// and the template as mkdtemp(3) left it, which the error of an asynchronous
// request names. uv__fs_work retries EINTR with the changed template.
func Mkdtemp(template string) (string, int) {
	loadLibc()
	p := cString(template)
	for {
		r, _, errno := purego.SyscallN(libc.mkdtemp, uintptr(unsafe.Pointer(&p[0])))
		code := 0
		if r == 0 {
			code = libcCode(errno)
			if code == -int(syscall.EINTR) {
				continue
			}
		}
		return goString(uintptr(unsafe.Pointer(&p[0]))), code
	}
}

// Mkstemp follows uv__fs_mkstemp: a template that does not end in XXXXXX is
// EINVAL; mkostemp(3) with O_CLOEXEC makes the file. On an error libuv
// clobbers the template to the empty string, which the error of an
// asynchronous request names, and uv__fs_work's retry of EINTR finds that
// empty template.
func Mkstemp(template string) (path string, fd int, code int) {
	loadLibc()
	p := cString(template)
	for {
		path, fd, code = mkstemp(p)
		if code != -int(syscall.EINTR) {
			return path, fd, code
		}
	}
}

func mkstemp(p []byte) (string, int, int) {
	n := 0
	for p[n] != 0 {
		n++
	}
	if n < 6 || string(p[n-6:n]) != "XXXXXX" {
		p[0] = 0
		return "", -1, -int(syscall.EINVAL)
	}
	r, _, errno := purego.SyscallN(libc.mkostemp, uintptr(unsafe.Pointer(&p[0])), uintptr(unix.O_CLOEXEC))
	if int32(r) < 0 {
		p[0] = 0
		return "", -1, libcCode(errno)
	}
	return goString(uintptr(unsafe.Pointer(&p[0]))), int(int32(r)), 0
}

// futimensFile is futimens(2), which libuv calls for uv_fs_futime and in
// uv__fs_copyfile.
func futimensFile(fd int, times [2]Timespec) error {
	loadLibc()
	ts := [2]unix.Timespec{{Sec: times[0].Sec, Nsec: times[0].Nsec}, {Sec: times[1].Sec, Nsec: times[1].Nsec}}
	r, _, errno := purego.SyscallN(libc.futimens, uintptr(fd), uintptr(unsafe.Pointer(&ts[0])))
	runtime.KeepAlive(&ts)
	if int32(r) != 0 {
		return syscall.Errno(int32(errno))
	}
	return nil
}

// A dirStream is an opendir(3) stream, which libuv reads with readdir(3).
// readdir_r(3) returns the same entries with its error as its result.
type dirStream struct {
	dir uintptr // DIR *
}

func openDirStream(path string) (*dirStream, int) {
	loadLibc()
	p := cString(path)
	dir, _, errno := purego.SyscallN(libc.opendir, uintptr(unsafe.Pointer(&p[0])))
	if dir == 0 {
		return nil, libcCode(errno)
	}
	return &dirStream{dir: dir}, 0
}

// next returns the stream's next entry, or false at its end.
func (s *dirStream) next() (Dirent, bool, int) {
	var entry unix.Dirent
	var result uintptr // struct dirent *, set to &entry or NULL
	e, _, _ := purego.SyscallN(libc.readdirR, s.dir, uintptr(unsafe.Pointer(&entry)), uintptr(unsafe.Pointer(&result)))
	if int32(e) != 0 {
		return Dirent{}, false, -int(int32(e))
	}
	if result == 0 {
		return Dirent{}, false, 0
	}
	name := make([]byte, entry.Namlen)
	for i := range name {
		name[i] = byte(entry.Name[i])
	}
	return Dirent{Name: string(name), Type: direntType(entry.Type)}, true, 0
}

func (s *dirStream) close() {
	purego.SyscallN(libc.closedir, s.dir)
}

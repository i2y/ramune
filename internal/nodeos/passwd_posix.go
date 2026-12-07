//go:build darwin || linux

package nodeos

import (
	"runtime"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

func cStringAt(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Pointer(ptr + uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), n))
}

func passwdFromMemory(pwd []byte) Passwd {
	ptr := func(off int) uintptr { return *(*uintptr)(unsafe.Pointer(&pwd[off])) }
	u32 := func(off int) uint32 { return *(*uint32)(unsafe.Pointer(&pwd[off])) }
	homeOff, shellOff := 48, 56
	if runtime.GOOS == "linux" {
		homeOff, shellOff = 32, 40
	}
	return Passwd{UID: u32(16), GID: u32(20), Username: cStringAt(ptr(0)), HomeDir: cStringAt(ptr(homeOff)), Shell: cStringAt(ptr(shellOff)), ShellValid: ptr(shellOff) != 0}
}

// PasswdEntry is uv_os_get_passwd2: getpwuid_r, retrying EINTR and doubling
// the buffer while it answers ERANGE, as uv__getpwuid_r does.
func PasswdEntry(uid uint32) (Passwd, error) {
	loadLibcDB()
	if libcDB.getpwuid == 0 {
		return Passwd{}, syscall.ENOSYS
	}
	pwd := make([]byte, 96)
	for size := 2000; ; size *= 2 {
		buf := make([]byte, size)
		var result uintptr
		var rc uintptr
		for {
			rc, _, _ = purego.SyscallN(libcDB.getpwuid, uintptr(uid), uintptr(unsafe.Pointer(&pwd[0])), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&result)))
			if rc != uintptr(syscall.EINTR) {
				break
			}
		}
		if rc == uintptr(syscall.ERANGE) {
			continue
		}
		if rc != 0 {
			return Passwd{}, syscall.Errno(rc)
		}
		if result == 0 {
			return Passwd{}, syscall.ENOENT
		}
		entry := passwdFromMemory(pwd)
		// The entry's strings point into buf: keep it alive until they are
		// copied.
		runtime.KeepAlive(buf)
		return entry, nil
	}
}

func lookupName(fn uintptr, name string, pwd []byte, parse func([]byte) (uint32, string)) (uint32, string, bool) {
	if fn == 0 || name == "" {
		return 0, "", false
	}
	cname, err := syscall.BytePtrFromString(name)
	if err != nil {
		return 0, "", false
	}
	for size := 2000; ; size *= 2 {
		buf := make([]byte, size)
		var result uintptr
		var rc uintptr
		for {
			rc, _, _ = purego.SyscallN(fn, uintptr(unsafe.Pointer(cname)), uintptr(unsafe.Pointer(&pwd[0])), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&result)))
			if rc != uintptr(syscall.EINTR) {
				break
			}
		}
		if rc == uintptr(syscall.ERANGE) {
			continue
		}
		if rc != 0 || result == 0 {
			return 0, "", false
		}
		id, text := parse(pwd)
		return id, text, true
	}
}

// UserUID resolves a user name as getpwnam_r does.
func UserUID(name string) (uint32, bool) {
	loadLibcDB()
	pwd := make([]byte, 96)
	id, _, ok := lookupName(libcDB.getpwnam, name, pwd, func(p []byte) (uint32, string) {
		return *(*uint32)(unsafe.Pointer(&p[16])), ""
	})
	return id, ok
}

// UserName resolves a uid as getpwuid_r does.
func UserName(uid uint32) (string, bool) {
	p, err := PasswdEntry(uid)
	if err != nil {
		return "", false
	}
	return p.Username, true
}

// GroupGID resolves a group name as getgrnam_r does. struct group has the
// name pointer at 0 and gr_gid at 16 on both LP64 unix targets.
func GroupGID(name string) (uint32, bool) {
	loadLibcDB()
	grp := make([]byte, 32)
	id, _, ok := lookupName(libcDB.getgrnam, name, grp, func(p []byte) (uint32, string) {
		return *(*uint32)(unsafe.Pointer(&p[16])), ""
	})
	return id, ok
}

// initGroups is initgroups(3), through the C library.
func initGroups(user string, gid uint32) error {
	loadLibcDB()
	if libcDB.initgroups == 0 {
		return syscall.ENOSYS
	}
	cuser, err := syscall.BytePtrFromString(user)
	if err != nil {
		return syscall.EINVAL
	}
	r, _, errno := purego.SyscallN(libcDB.initgroups, uintptr(unsafe.Pointer(cuser)), uintptr(gid))
	if r != 0 {
		if errno != 0 {
			return syscall.Errno(errno)
		}
		return syscall.EIO
	}
	return nil
}

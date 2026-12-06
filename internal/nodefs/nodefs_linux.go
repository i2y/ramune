//go:build linux

package nodefs

import (
	"crypto/rand"
	"encoding/binary"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	utimeNow  = unix.UTIME_NOW
	utimeOmit = unix.UTIME_OMIT
)

func statFromLinux(st *unix.Stat_t) Stat {
	return Stat{
		Dev: st.Dev, Mode: uint64(st.Mode), Nlink: uint64(st.Nlink), UID: uint64(st.Uid), GID: uint64(st.Gid),
		Rdev: st.Rdev, Blksize: uint64(st.Blksize), Ino: st.Ino, Size: uint64(st.Size), Blocks: uint64(st.Blocks),
		Atim: Timespec{st.Atim.Sec, st.Atim.Nsec}, Mtim: Timespec{st.Mtim.Sec, st.Mtim.Nsec},
		Ctim: Timespec{st.Ctim.Sec, st.Ctim.Nsec}, Birthtim: Timespec{st.Ctim.Sec, st.Ctim.Nsec},
	}
}

func statFromStatx(sx *unix.Statx_t) Stat {
	return Stat{
		Dev: unix.Mkdev(sx.Dev_major, sx.Dev_minor), Mode: uint64(sx.Mode), Nlink: uint64(sx.Nlink),
		UID: uint64(sx.Uid), GID: uint64(sx.Gid), Rdev: unix.Mkdev(sx.Rdev_major, sx.Rdev_minor),
		Blksize: uint64(sx.Blksize), Ino: sx.Ino, Size: sx.Size, Blocks: sx.Blocks,
		Atim: Timespec{sx.Atime.Sec, int64(sx.Atime.Nsec)}, Mtim: Timespec{sx.Mtime.Sec, int64(sx.Mtime.Nsec)},
		Ctim: Timespec{sx.Ctime.Sec, int64(sx.Ctime.Nsec)}, Birthtim: Timespec{sx.Btime.Sec, int64(sx.Btime.Nsec)},
	}
}

var noStatx atomic.Bool

func statxOrFallback(fd int, path string, isFstat, isLstat bool) (Stat, int) {
	if !noStatx.Load() {
		var sx unix.Statx_t
		dirfd := unix.AT_FDCWD
		flags := 0
		if isFstat {
			dirfd = fd
			flags |= unix.AT_EMPTY_PATH
		}
		if isLstat {
			flags |= unix.AT_SYMLINK_NOFOLLOW
		}
		err := unix.Statx(dirfd, path, flags, 0xfff, &sx)
		if err == nil {
			return statFromStatx(&sx), 0
		}
		if err != syscall.EINVAL && err != syscall.EPERM && err != syscall.ENOSYS && err != unix.EOPNOTSUPP {
			return Stat{}, negativeErrno(err)
		}
		noStatx.Store(true)
	}
	if isFstat {
		return fstatFallback(fd)
	}
	if isLstat {
		return lstatFallback(path)
	}
	return statFallback(path)
}

func statFallback(path string) (Stat, int) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return Stat{}, negativeErrno(err)
	}
	return statFromLinux(&st), 0
}
func lstatFallback(path string) (Stat, int) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return Stat{}, negativeErrno(err)
	}
	return statFromLinux(&st), 0
}
func fstatFallback(fd int) (Stat, int) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return Stat{}, negativeErrno(err)
	}
	return statFromLinux(&st), 0
}

func statPathPlatform(path string) (Stat, int) {
	for {
		st, code := statxOrFallback(-1, path, false, false)
		if code == -int(syscall.EINTR) {
			continue
		}
		return st, code
	}
}
func lstatPlatform(path string) (Stat, int) {
	for {
		st, code := statxOrFallback(-1, path, false, true)
		if code == -int(syscall.EINTR) {
			continue
		}
		return st, code
	}
}
func fstatPlatform(fd int) (Stat, int) {
	for {
		st, code := statxOrFallback(fd, "", true, false)
		if code == -int(syscall.EINTR) {
			continue
		}
		return st, code
	}
}

func statfsPlatform(path string) (StatFs, int) {
	for {
		var st unix.Statfs_t
		err := unix.Statfs(path, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return StatFs{}, negativeErrno(err)
		}
		return StatFs{Type: uint64(st.Type), Bsize: uint64(st.Bsize), Frsize: uint64(st.Frsize), Blocks: st.Blocks, Bfree: st.Bfree, Bavail: st.Bavail, Files: st.Files, Ffree: st.Ffree}, 0
	}
}

func direntType(dt byte) int {
	switch dt {
	case unix.DT_REG:
		return UV_DIRENT_FILE
	case unix.DT_DIR:
		return UV_DIRENT_DIR
	case unix.DT_LNK:
		return UV_DIRENT_LINK
	case unix.DT_FIFO:
		return UV_DIRENT_FIFO
	case unix.DT_SOCK:
		return UV_DIRENT_SOCKET
	case unix.DT_CHR:
		return UV_DIRENT_CHAR
	case unix.DT_BLK:
		return UV_DIRENT_BLOCK
	default:
		return UV_DIRENT_UNKNOWN
	}
}

func parseOneDirent(buf []byte) (Dirent, int, int) {
	if len(buf) < 19 {
		return Dirent{}, 0, -int(syscall.EIO)
	}
	reclen := int(binary.NativeEndian.Uint16(buf[16:18]))
	if reclen < 19 || reclen > len(buf) {
		return Dirent{}, 0, -int(syscall.EIO)
	}
	name := buf[19:reclen]
	z := byteIndex0(name)
	if z < 0 {
		return Dirent{}, 0, -int(syscall.EIO)
	}
	name = name[:z]
	return Dirent{Name: string(name), Type: direntType(buf[18])}, reclen, 0
}

func byteIndex0(b []byte) int {
	for i, c := range b {
		if c == 0 {
			return i
		}
	}
	return -1
}

func pathMax(path string) int { return 4096 }

func futimensFile(fd int, times [2]Timespec) error {
	ts := []unix.Timespec{{Sec: times[0].Sec, Nsec: times[0].Nsec}, {Sec: times[1].Sec, Nsec: times[1].Nsec}}
	return unix.UtimesNanoAt(fd, "", ts, unix.AT_EMPTY_PATH)
}

func fsyncFile(fd int) error     { return unix.Fsync(fd) }
func fdatasyncFile(fd int) error { return unix.Fdatasync(fd) }

var noCopyFileRange atomic.Bool

func isCIFSOrSMB(fd int) bool {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return false
	}
	switch uint32(st.Type) {
	case 0x0000517b, 0xfe534d42, 0xff534d42:
		return true
	}
	return false
}

func kernelVersion() int {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return 0
	}
	var b []byte
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	parts := strings.SplitN(string(b), ".", 3)
	if len(parts) < 2 {
		return 0
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	return major<<16 | minor<<8
}

func isBuggyCephFS(fd int) bool {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return false
	}
	return uint32(st.Type) == 0x00c36400 && kernelVersion() < 0x041400
}

func sendfileOne(outFD, inFD int, offset int64, length int64) (int, int) {
	off := offset
	trySendfile := true
	if !noCopyFileRange.Load() {
		_, err := unix.CopyFileRange(inFD, &off, outFD, nil, int(length), 0)
		if err == nil {
			return int(off - offset), 0
		}
		switch err {
		case syscall.ENOSYS:
			noCopyFileRange.Store(true)
		case unix.ENOTSUP, syscall.EXDEV:
			// Use the sendfile fallback.
		case syscall.EPERM:
			if !isCIFSOrSMB(outFD) {
				return -1, negativeErrno(err)
			}
		case syscall.EACCES:
			if !isBuggyCephFS(inFD) {
				return -1, negativeErrno(err)
			}
		default:
			return -1, negativeErrno(err)
		}
		trySendfile = true
	}
	if trySendfile {
		off = offset
		_, err := unix.Sendfile(outFD, inFD, &off, int(length))
		if err == nil || off > offset {
			return int(off - offset), 0
		}
		if err == syscall.EINVAL || err == syscall.EIO || err == unix.ENOTSOCK || err == syscall.EXDEV {
			return sendfileEmul(outFD, inFD, offset, length)
		}
		return -1, negativeErrno(err)
	}
	return sendfileEmul(outFD, inFD, offset, length)
}

func tryCopyfileFICLONE(dstfd, srcfd, flags int) (bool, int) {
	const ficclone = 0x40049409
	if flags&(UV_FS_COPYFILE_FICLONE|UV_FS_COPYFILE_FICLONE_FORCE) == 0 {
		return false, 0
	}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(dstfd), ficclone, uintptr(srcfd))
	if errno == 0 {
		return true, 0
	}
	if flags&UV_FS_COPYFILE_FICLONE_FORCE != 0 {
		return true, -int(errno)
	}
	return false, 0
}

func ignoreCopyfileFchmodError(fd, code int) bool {
	return code == -int(syscall.EPERM) && isCIFSOrSMB(fd)
}

// A dirStream is an opendir(3) stream of glibc: the directory opened as
// __opendir opens it, read with getdents64 into a buffer, as readdir(3)
// reads it.
type dirStream struct {
	fd   int
	buf  []byte
	n, p int
}

func openDirStream(path string) (*dirStream, int) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_DIRECTORY|unix.O_LARGEFILE|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errnoResult(err)
	}
	return &dirStream{fd: fd, buf: make([]byte, 32768)}, 0
}

// next returns the stream's next entry, or false at its end.
func (s *dirStream) next() (Dirent, bool, int) {
	if s.p >= s.n {
		n, err := unix.Getdents(s.fd, s.buf)
		if err != nil {
			return Dirent{}, false, errnoResult(err)
		}
		if n <= 0 {
			return Dirent{}, false, 0
		}
		s.n, s.p = n, 0
	}
	ent, size, code := parseOneDirent(s.buf[s.p:s.n])
	if code != 0 {
		return Dirent{}, false, code
	}
	s.p += size
	return ent, true, 0
}

func (s *dirStream) close() { _ = unix.Close(s.fd) }

// minELoopThreshold is glibc's MIN_ELOOP_THRESHOLD: how many symbolic links
// realpath(3) follows before ELOOP.
const minELoopThreshold = 40

// Realpath follows uv__fs_realpath: realpath(3) with a NULL buffer, which is
// glibc 2.42's realpath_stk (stdlib/canonicalize.c). Each component is
// appended to the resolved prefix and read with readlink(2): a link's target
// replaces it (an absolute one the whole prefix), EINVAL means it is no
// link, and a component followed only by slashes, "/." or "/.." must be a
// searchable directory. uv__fs_work retries EINTR.
func Realpath(name string) (string, int) {
	for {
		resolved, code := realpath(name)
		if code != -int(syscall.EINTR) {
			return resolved, code
		}
	}
}

func realpath(name string) (string, int) {
	if name == "" {
		return "", -int(syscall.ENOENT)
	}
	var rname []byte
	if name[0] != '/' {
		cwd, err := unix.Getwd()
		if err != nil {
			return "", errnoResult(err)
		}
		rname = []byte(cwd)
	} else {
		rname = []byte{'/'}
	}
	numLinks := 0
	rest := name
	for len(rest) > 0 {
		// Skip a sequence of slashes, then find the end of the component.
		start := 0
		for start < len(rest) && rest[start] == '/' {
			start++
		}
		end := start
		for end < len(rest) && rest[end] != '/' {
			end++
		}
		component := rest[start:end]
		rest = rest[end:]
		switch component {
		case "":
			rest = ""
		case ".":
		case "..":
			rname = backUp(rname)
		default:
			if rname[len(rname)-1] != '/' {
				rname = append(rname, '/')
			}
			rname = append(rname, component...)
			target, code := readlinkFull(string(rname))
			switch {
			case code == 0:
				numLinks++
				if numLinks > minELoopThreshold {
					return "", -int(syscall.ELOOP)
				}
				rest = target + rest
				if target != "" && target[0] == '/' {
					rname = append(rname[:0], '/')
				} else {
					rname = backUp(rname)
				}
			case suffixRequiresDirCheck(rest):
				if err := unix.Faccessat(unix.AT_FDCWD, string(rname)+"/", unix.F_OK, unix.AT_EACCESS); err != nil {
					return "", errnoResult(err)
				}
			case code != -int(syscall.EINVAL):
				return "", code
			}
		}
	}
	if len(rname) > 1 && rname[len(rname)-1] == '/' {
		rname = rname[:len(rname)-1]
	}
	return string(rname), 0
}

// backUp removes the last component of a resolved prefix, which stays "/"
// at the root, as realpath_stk backs up for "..".
func backUp(rname []byte) []byte {
	if len(rname) > 1 {
		n := len(rname) - 1
		for n > 0 && rname[n-1] != '/' {
			n--
		}
		rname = rname[:n]
	}
	return rname
}

// readlinkFull is realpath_stk's readlink(2) into a buffer that grows until
// the target fits with room to spare.
func readlinkFull(path string) (string, int) {
	for size := 1024; ; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlink(path, buf[:size-1])
		if err != nil {
			return "", errnoResult(err)
		}
		if n < size-1 {
			return string(buf[:n]), 0
		}
	}
}

// suffixRequiresDirCheck is glibc's suffix_requires_dir_check: whether the
// rest of the name after a component makes it a directory to check (only
// slashes, or "/." or "/.." with nothing or a slash after them).
func suffixRequiresDirCheck(end string) bool {
	for len(end) > 0 && end[0] == '/' {
		for len(end) > 0 && end[0] == '/' {
			end = end[1:]
		}
		if len(end) == 0 {
			return true
		}
		if end[0] != '.' {
			return false
		}
		end = end[1:]
		if len(end) == 0 || end[0] == '/' || end[0] == '.' && (len(end) == 1 || end[1] == '/') {
			return true
		}
	}
	return false
}

// tempLetters is letters of glibc's tempname.c.
const tempLetters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// gettemp is glibc's try_tempname_len (tempname.c), which mkdtemp(3) and
// mkostemp(3) call: the template must end in six X's, which become random
// letters, again for each name that exists already, up to 62^3 tries.
// action makes the file or directory and returns 0 or a libuv code. path
// holds the last name tried.
func gettemp(path []byte, action func(string) int) int {
	n := len(path)
	if n < 6 || string(path[n-6:]) != "XXXXXX" {
		return -int(syscall.EINVAL)
	}
	xs := path[n-6:]
	for count := 0; count < 62*62*62; count++ {
		for i := range xs {
			xs[i] = tempLetters[randomIndex(len(tempLetters))]
		}
		code := action(string(path))
		if code != -int(syscall.EEXIST) {
			return code
		}
	}
	return -int(syscall.EEXIST)
}

// randomIndex returns a uniformly random index below n, as glibc's
// tempname.c rejects unfair random values.
func randomIndex(n int) int {
	limit := 256 - 256%n
	var b [1]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			return 0
		}
		if int(b[0]) < limit {
			return int(b[0]) % n
		}
	}
}

// Mkdtemp follows uv_fs_mkdtemp: mkdtemp(3) on libuv's copy of the template,
// which glibc changes in place (gettemp), making the directory with mode
// 0700. It returns the directory's path, or the error and the template as
// mkdtemp(3) left it, which the error of an asynchronous request names.
// uv__fs_work retries EINTR with the changed template.
func Mkdtemp(template string) (string, int) {
	path := []byte(template)
	for {
		code := gettemp(path, func(candidate string) int {
			return errnoResult(unix.Mkdir(candidate, 0700))
		})
		if code != -int(syscall.EINTR) {
			return string(path), code
		}
	}
}

// Mkstemp follows uv__fs_mkstemp: a template that does not end in XXXXXX is
// EINVAL; mkostemp(3) with O_CLOEXEC opens the file with O_RDWR, O_CREAT,
// O_EXCL and mode 0600. On an error libuv clobbers the template to the empty
// string, which the error of an asynchronous request names, and
// uv__fs_work's retry of EINTR finds that empty template.
func Mkstemp(template string) (path string, fd int, code int) {
	buf := []byte(template)
	for {
		path, fd, code = mkstemp(buf)
		if code != -int(syscall.EINTR) {
			return path, fd, code
		}
		buf = buf[:0]
	}
}

func mkstemp(buf []byte) (string, int, int) {
	if len(buf) < 6 || string(buf[len(buf)-6:]) != "XXXXXX" {
		return "", -1, -int(syscall.EINVAL)
	}
	fd := -1
	code := gettemp(buf, func(candidate string) int {
		f, err := unix.Open(candidate, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC, 0600)
		if err != nil {
			return errnoResult(err)
		}
		fd = f
		return 0
	})
	if code != 0 {
		return "", -1, code
	}
	return string(buf), fd, 0
}

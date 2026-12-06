//go:build darwin || linux

package nodefs

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"syscall"

	"golang.org/x/sys/unix"
)

// Supported reports whether the package ports libuv's file system on this
// platform. Where it does not, Ramune's require('fs') is its polyfill.
const Supported = true

const iovMax = 1024

func errnoResult(err error) int { return negativeErrno(err) }

// ErrorCode is libuv's code for the system error err carries (UV__ERR of
// its errno), for errors of other packages' system calls.
func ErrorCode(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return -int(errno)
	}
	return -int(syscall.EIO)
}

func retryErrno(op func() error) int {
	for {
		err := op()
		if err == syscall.EINTR {
			continue
		}
		return errnoResult(err)
	}
}

// Access follows uv_fs_access: access(2), with uv__fs_work's EINTR retry.
func Access(path string, mode int) int {
	return retryErrno(func() error { return unix.Access(path, uint32(mode)) })
}

// Open follows uv_fs_open: open(2) with O_CLOEXEC added, with uv__fs_work's
// EINTR retry.
func Open(path string, flags, mode int) (fd int, code int) {
	for {
		fd, err := unix.Open(path, flags|unix.O_CLOEXEC, uint32(mode))
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return -1, errnoResult(err)
		}
		return fd, 0
	}
}

// Close follows uv_fs_close. uv__fs_close treats EINTR and EINPROGRESS as a
// close already in progress, and uv__fs_work does not retry close.
func Close(fd int) int {
	err := unix.Close(fd)
	if err == syscall.EINTR || err == unix.EINPROGRESS {
		return 0
	}
	return errnoResult(err)
}

// Read follows uv_fs_read with one buffer: read(2) when pos is negative and
// pread(2) otherwise. Reads are not retried on EINTR.
func Read(fd int, buf []byte, pos int64) (n int, code int) {
	var err error
	if pos < 0 {
		n, err = unix.Read(fd, buf)
	} else {
		n, err = unix.Pread(fd, buf, pos)
	}
	if err != nil {
		return 0, errnoResult(err)
	}
	return n, 0
}

func trimBufs(bufs [][]byte) [][]byte {
	if len(bufs) > iovMax {
		return bufs[:iovMax]
	}
	return bufs
}

// Readv follows uv_fs_read: readv(2) when pos is negative and preadv(2)
// otherwise, with the single-buffer cases using read(2) and pread(2).
func Readv(fd int, bufs [][]byte, pos int64) (n int, code int) {
	if len(bufs) == 0 {
		return -1, -int(syscall.EINVAL)
	}
	bufs = trimBufs(bufs)
	if len(bufs) == 1 {
		return Read(fd, bufs[0], pos)
	}
	var err error
	if pos < 0 {
		n, err = unix.Readv(fd, bufs)
	} else {
		n, err = unix.Preadv(fd, bufs, pos)
	}
	if err != nil {
		return 0, errnoResult(err)
	}
	return n, 0
}

func writeOnce(fd int, bufs [][]byte, pos int64) (int, error) {
	if len(bufs) == 1 {
		if pos < 0 {
			return unix.Write(fd, bufs[0])
		}
		return unix.Pwrite(fd, bufs[0], pos)
	}
	if pos < 0 {
		return unix.Writev(fd, bufs)
	}
	return unix.Pwritev(fd, bufs, pos)
}

// writeAll follows uv__fs_write_all, including its inner EINTR retry, its
// positional adjustment, and its rule that an error after a partial write is
// hidden by the partial byte count.
func writeAll(fd int, bufs [][]byte, pos int64) (int, int) {
	total := 0
	bufi := 0
	boff := 0
	for bufi < len(bufs) {
		end := bufi + iovMax
		if end > len(bufs) {
			end = len(bufs)
		}
		chunk := bufs[bufi:end]
		if boff != 0 {
			chunk = append([][]byte{chunk[0][boff:]}, chunk[1:]...)
		}
		var result int
		var err error
		for {
			result, err = writeOnce(fd, chunk, pos)
			if err != syscall.EINTR {
				break
			}
		}
		if err != nil || result <= 0 {
			if total == 0 {
				if err != nil {
					return -1, errnoResult(err)
				}
				return result, 0
			}
			break
		}
		if pos >= 0 {
			pos += int64(result)
		}
		total += result
		left := result
		for left > 0 && bufi < len(bufs) {
			avail := len(bufs[bufi]) - boff
			if avail <= left {
				left -= avail
				bufi++
				boff = 0
			} else {
				boff += left
				left = 0
			}
		}
	}
	return total, 0
}

// Write follows uv_fs_write with one buffer, which libuv implements through
// uv__fs_write_all.
func Write(fd int, data []byte, pos int64) (n int, code int) {
	return writeAll(fd, [][]byte{data}, pos)
}

// Writev follows uv_fs_write with several buffers, through uv__fs_write_all.
func Writev(fd int, bufs [][]byte, pos int64) (n int, code int) {
	if len(bufs) == 0 {
		return -1, -int(syscall.EINVAL)
	}
	return writeAll(fd, append([][]byte(nil), bufs...), pos)
}

// StatPath follows uv_fs_stat. Linux uses statx with libuv's fallback.
func StatPath(path string) (Stat, int) { return statPathPlatform(path) }

// Lstat follows uv_fs_lstat. Linux uses statx with libuv's fallback.
func Lstat(path string) (Stat, int) { return lstatPlatform(path) }

// Fstat follows uv_fs_fstat. Linux uses statx with libuv's fallback.
func Fstat(fd int) (Stat, int) { return fstatPlatform(fd) }

// Statfs follows uv_fs_statfs: statfs(2) and libuv's field selection.
func Statfs(path string) (StatFs, int) { return statfsPlatform(path) }

// Scandir follows uv_fs_scandir: scandir(3) with libuv's filter, which
// drops '.' and '..', and its comparison, strcmp.
func Scandir(path string) ([]Dirent, int) {
	for {
		entries, code := scandir(path)
		if code == -int(syscall.EINTR) {
			continue
		}
		return entries, code
	}
}

func scandir(path string) ([]Dirent, int) {
	s, code := openDirStream(path)
	if code != 0 {
		return nil, code
	}
	defer s.close()
	var out []Dirent
	for {
		ent, ok, code := s.next()
		if code != 0 {
			return nil, code
		}
		if !ok {
			break
		}
		if ent.Name != "." && ent.Name != ".." {
			out = append(out, ent)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, 0
}

// A Dir is libuv's uv_dir_t: an opendir(3) stream.
type Dir struct {
	stream *dirStream
}

// Opendir follows uv_fs_opendir: opendir(3).
func Opendir(path string) (*Dir, int) {
	for {
		s, code := openDirStream(path)
		if code == -int(syscall.EINTR) {
			continue
		}
		if code != 0 {
			return nil, code
		}
		return &Dir{stream: s}, 0
	}
}

// Read follows uv_fs_readdir (uv__fs_readdir): up to n entries in the
// stream's order, without '.' and '..'; none at the end of the directory.
// An error loses the entries read before it, which libuv frees. A closed Dir
// is EINVAL, as uv_fs_readdir finds no stream.
func (d *Dir) Read(n int) ([]Dirent, int) {
	if d.stream == nil {
		return nil, -int(syscall.EINVAL)
	}
	for {
		entries, code := d.read(n)
		if code == -int(syscall.EINTR) {
			continue
		}
		return entries, code
	}
}

func (d *Dir) read(n int) ([]Dirent, int) {
	out := make([]Dirent, 0, n)
	for len(out) < n {
		ent, ok, code := d.stream.next()
		if code != 0 {
			return nil, code
		}
		if !ok {
			break
		}
		if ent.Name == "." || ent.Name == ".." {
			continue
		}
		out = append(out, ent)
	}
	return out, 0
}

// Close follows uv_fs_closedir, which ignores closedir(3)'s result.
func (d *Dir) Close() int {
	if d.stream != nil {
		d.stream.close()
		d.stream = nil
	}
	return 0
}

// Mkdir follows uv_fs_mkdir: mkdir(2), retried on EINTR.
func Mkdir(path string, mode int) int {
	return retryErrno(func() error { return unix.Mkdir(path, uint32(mode)) })
}

// Rmdir follows uv_fs_rmdir.
func Rmdir(path string) int {
	return retryErrno(func() error { return unix.Rmdir(path) })
}

// Unlink follows uv_fs_unlink.
func Unlink(path string) int {
	return retryErrno(func() error { return unix.Unlink(path) })
}

// Rename follows uv_fs_rename.
func Rename(from, to string) int {
	return retryErrno(func() error { return unix.Rename(from, to) })
}

// Link follows uv_fs_link.
func Link(from, to string) int {
	return retryErrno(func() error { return unix.Link(from, to) })
}

// Symlink follows uv_fs_symlink. The flags argument is Windows-only in
// libuv and ignored by uv__fs_work on Unix.
func Symlink(target, path string, flags int) int {
	return retryErrno(func() error { return unix.Symlink(target, path) })
}

// Readlink follows uv__fs_readlink: a buffer of pathconf(path,
// _PC_PATH_MAX), or UV__PATH_MAX when pathconf fails, and one readlink(2).
func Readlink(path string) (string, int) {
	for {
		max := pathMax(path)
		buf := make([]byte, max)
		n, err := unix.Readlink(path, buf)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return "", errnoResult(err)
		}
		return string(buf[:n]), 0
	}
}

// Chmod follows uv_fs_chmod.
func Chmod(path string, mode int) int {
	return retryErrno(func() error { return unix.Chmod(path, uint32(mode)) })
}

// Fchmod follows uv_fs_fchmod.
func Fchmod(fd, mode int) int {
	return retryErrno(func() error { return unix.Fchmod(fd, uint32(mode)) })
}

// Chown follows uv_fs_chown.
func Chown(path string, uid, gid int) int {
	return retryErrno(func() error { return unix.Chown(path, uid, gid) })
}

// Fchown follows uv_fs_fchown.
func Fchown(fd, uid, gid int) int {
	return retryErrno(func() error { return unix.Fchown(fd, uid, gid) })
}

// Lchown follows uv_fs_lchown.
func Lchown(path string, uid, gid int) int {
	return retryErrno(func() error { return unix.Lchown(path, uid, gid) })
}

func toTimespec(time float64) Timespec {
	if math.IsInf(time, 0) {
		return Timespec{utimeNow, utimeNow}
	}
	if math.IsNaN(time) {
		return Timespec{utimeOmit, utimeOmit}
	}
	sec := int64(time)
	nsec := int64((time - float64(sec)) * 1e9)
	if nsec < 0 {
		nsec += 1e9
		sec--
	}
	return Timespec{sec, nsec}
}

// Utime follows uv_fs_utime and uv__fs_to_timespec, including negative
// fractional seconds and the UTIME_NOW/UTIME_OMIT representation of infinity
// and NaN.
func Utime(path string, atime, mtime float64) int {
	ts := []unix.Timespec{{Sec: toTimespec(atime).Sec, Nsec: toTimespec(atime).Nsec}, {Sec: toTimespec(mtime).Sec, Nsec: toTimespec(mtime).Nsec}}
	return retryErrno(func() error { return unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, 0) })
}

// Futime follows uv_fs_futime: futimens(2) with uv__fs_to_timespec's values.
func Futime(fd int, atime, mtime float64) int {
	ts := [2]Timespec{toTimespec(atime), toTimespec(mtime)}
	return retryErrno(func() error { return futimensFile(fd, ts) })
}

// Lutime follows uv_fs_lutime: utimensat with AT_SYMLINK_NOFOLLOW.
func Lutime(path string, atime, mtime float64) int {
	ts := []unix.Timespec{{Sec: toTimespec(atime).Sec, Nsec: toTimespec(atime).Nsec}, {Sec: toTimespec(mtime).Sec, Nsec: toTimespec(mtime).Nsec}}
	return retryErrno(func() error { return unix.UtimesNanoAt(unix.AT_FDCWD, path, ts, unix.AT_SYMLINK_NOFOLLOW) })
}

// Ftruncate follows uv_fs_ftruncate.
func Ftruncate(fd int, length int64) int {
	return retryErrno(func() error { return unix.Ftruncate(fd, length) })
}

// Fsync follows uv__fs_fsync, including macOS's F_FULLFSYNC fallbacks.
func Fsync(fd int) int {
	return retryErrno(func() error { return fsyncFile(fd) })
}

// Fdatasync follows uv__fs_fdatasync.
func Fdatasync(fd int) int {
	return retryErrno(func() error { return fdatasyncFile(fd) })
}

// errnoMessage is strerror(3)'s message for an errno, which
// std::error_code's message() returns for the generic category and
// node_file.cc passes to ErrnoException for the errors of its
// std::filesystem helpers: the C library's message (zstrerror_*.go), not
// libuv's.
func errnoMessage(code int) string {
	if code >= 0 && code < len(libcErrnoMessages) && libcErrnoMessages[code] != "" {
		return libcErrnoMessages[code]
	}
	return fmt.Sprintf(libcUnknownErrnoFormat, code)
}

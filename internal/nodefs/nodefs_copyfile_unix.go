//go:build darwin || linux

package nodefs

import (
	"math"
	"syscall"

	"golang.org/x/sys/unix"
)

func closeNoCheck(fd int) int {
	return negativeErrno(unix.Close(fd))
}

// sendfileEmul follows uv__fs_sendfile_emul for the cases where the native
// sendfile or copy_file_range cannot be used.
func sendfileEmul(outFD, inFD int, offset int64, length int64) (int, int) {
	buf := make([]byte, 8192)
	nsent := 0
	usePread := true
	for int64(nsent) < length {
		buflen := int64(len(buf))
		if left := length - int64(nsent); left < buflen {
			buflen = left
		}
		var nread int
		var err error
		for {
			if usePread {
				nread, err = unix.Pread(inFD, buf[:buflen], offset)
			} else {
				nread, err = unix.Read(inFD, buf[:buflen])
			}
			if err != syscall.EINTR {
				break
			}
		}
		if nread == 0 && err == nil {
			return nsent, 0
		}
		if err != nil {
			if usePread && nsent == 0 && (err == syscall.EIO || err == unix.ESPIPE) {
				usePread = false
				continue
			}
			if nsent == 0 {
				return -1, negativeErrno(err)
			}
			return nsent, 0
		}
		for nwritten := 0; nwritten < nread; {
			var n int
			for {
				n, err = unix.Write(outFD, buf[nwritten:nread])
				if err != syscall.EINTR {
					break
				}
			}
			if err == nil {
				nwritten += n
				continue
			}
			if err != syscall.EAGAIN && err != unix.EWOULDBLOCK {
				return -1, negativeErrno(err)
			}
			fds := []unix.PollFd{{Fd: int32(outFD), Events: unix.POLLOUT}}
			var pr int
			for {
				pr, err = unix.Poll(fds, -1)
				if err != syscall.EINTR {
					break
				}
			}
			if err != nil || pr == -1 || fds[0].Revents&^unix.POLLOUT != 0 {
				return -1, -int(syscall.EIO)
			}
		}
		offset += int64(nread)
		nsent += nread
	}
	return nsent, 0
}

func copyfileOnce(src, dst string, flags int) (result int) {
	srcfd, code := Open(src, unix.O_RDONLY, 0)
	if code != 0 {
		return code
	}
	dstfd := -1
	defer func() {
		if err := closeNoCheck(srcfd); err != 0 && result == 0 {
			result = err
		}
		if dstfd >= 0 {
			if err := closeNoCheck(dstfd); err != 0 && result == 0 {
				result = err
			}
		}
		if result != 0 && dstfd >= 0 {
			_ = Unlink(dst)
		}
	}()

	srcst, code := Fstat(srcfd)
	if code != 0 {
		result = code
		return result
	}
	dstflags := unix.O_WRONLY | unix.O_CREAT
	if flags&UV_FS_COPYFILE_EXCL != 0 {
		dstflags |= unix.O_EXCL
	}
	dstfd, code = Open(dst, dstflags, int(srcst.Mode))
	if code != 0 {
		result = code
		return result
	}
	if flags&UV_FS_COPYFILE_EXCL == 0 {
		dstst, c := Fstat(dstfd)
		if c != 0 {
			result = c
			return result
		}
		// libuv's same-file check leaves the file untouched and succeeds.
		if srcst.Dev == dstst.Dev && srcst.Ino == dstst.Ino {
			return 0
		}
		if err := unix.Ftruncate(dstfd, 0); err != nil {
			result = negativeErrno(err)
			if result != -int(syscall.EACCES) || dstst.Size > 0 {
				return result
			}
			result = 0
		}
	}

	// futimens and fchown errors are deliberately ignored, as in
	// uv__fs_copyfile. fchmod errors are errors except for Linux CIFS.
	_ = futimensFile(dstfd, [2]Timespec{srcst.Atim, srcst.Mtim})
	_ = unix.Fchown(dstfd, int(srcst.UID), int(srcst.GID))
	if err := unix.Fchmod(dstfd, uint32(srcst.Mode)); err != nil {
		result = negativeErrno(err)
		if !ignoreCopyfileFchmodError(dstfd, result) {
			return result
		}
		result = 0
	}

	if handled, c := tryCopyfileFICLONE(dstfd, srcfd, flags); handled {
		result = c
		return result
	}

	bytesToSend := int64(srcst.Size)
	inOffset := int64(0)
	for bytesToSend != 0 {
		chunk := int64(math.MaxInt64)
		if bytesToSend < chunk {
			chunk = bytesToSend
		}
		written, c := sendfileOne(dstfd, srcfd, inOffset, chunk)
		if c != 0 {
			result = c
			return result
		}
		if written == 0 {
			// libuv would make no progress here; this can only happen when the
			// source is truncated after its size was read. Stop rather than
			// spinning forever.
			break
		}
		bytesToSend -= int64(written)
		inOffset += int64(written)
	}
	return 0
}

// CopyFile follows uv_fs_copyfile: its flag validation, same-file check,
// truncation, metadata copying, optional FICLONE, sendfile copy loop, close
// error propagation, and destination unlink after an error.
func CopyFile(src, dst string, flags int) int {
	if flags&^(UV_FS_COPYFILE_EXCL|UV_FS_COPYFILE_FICLONE|UV_FS_COPYFILE_FICLONE_FORCE) != 0 {
		return -int(syscall.EINVAL)
	}
	for {
		code := copyfileOnce(src, dst, flags)
		if code == -int(syscall.EINTR) {
			continue
		}
		return code
	}
}

//go:build darwin

package nodefs

import (
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	utimeNow  = -1 // UTIME_NOW of <sys/stat.h>
	utimeOmit = -2 // UTIME_OMIT
)

func statFrom(st *unix.Stat_t) Stat {
	return Stat{
		Dev: uint64(uint32(st.Dev)), Mode: uint64(st.Mode), Nlink: uint64(st.Nlink),
		UID: uint64(st.Uid), GID: uint64(st.Gid), Rdev: uint64(uint32(st.Rdev)),
		Blksize: uint64(uint32(st.Blksize)), Ino: st.Ino, Size: uint64(st.Size), Blocks: uint64(st.Blocks),
		Atim: Timespec{st.Atim.Sec, st.Atim.Nsec}, Mtim: Timespec{st.Mtim.Sec, st.Mtim.Nsec},
		Ctim: Timespec{st.Ctim.Sec, st.Ctim.Nsec}, Birthtim: Timespec{st.Btim.Sec, st.Btim.Nsec},
		Flags: uint64(st.Flags), Gen: uint64(st.Gen),
	}
}

func statPathPlatform(path string) (Stat, int) {
	for {
		var st unix.Stat_t
		err := unix.Stat(path, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return Stat{}, negativeErrno(err)
		}
		return statFrom(&st), 0
	}
}

func lstatPlatform(path string) (Stat, int) {
	for {
		var st unix.Stat_t
		err := unix.Lstat(path, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return Stat{}, negativeErrno(err)
		}
		return statFrom(&st), 0
	}
}

func fstatPlatform(fd int) (Stat, int) {
	for {
		var st unix.Stat_t
		err := unix.Fstat(fd, &st)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return Stat{}, negativeErrno(err)
		}
		return statFrom(&st), 0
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
		return StatFs{Type: uint64(st.Type), Bsize: uint64(st.Bsize), Frsize: uint64(st.Bsize), Blocks: st.Blocks, Bfree: st.Bfree, Bavail: st.Bavail, Files: st.Files, Ffree: st.Ffree}, 0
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

func pathMax(path string) int {
	n, err := unix.Pathconf(path, 5) // _PC_PATH_MAX
	if err != nil || n <= 0 {
		return 1024 // PATH_MAX on Darwin, libuv's UV__PATH_MAX
	}
	return n
}

func fsyncFile(fd int) error {
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_FULLFSYNC, 0); err == nil {
		return nil
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_BARRIERFSYNC, 0); err == nil {
		return nil
	}
	return unix.Fsync(fd)
}

func fdatasyncFile(fd int) error { return fsyncFile(fd) }

func sendfileOne(outFD, inFD int, offset int64, length int64) (int, int) {
	off := offset
	written, err := unix.Sendfile(outFD, inFD, &off, int(length))
	if err == nil || ((err == syscall.EAGAIN || err == syscall.EINTR) && written != 0) {
		return written, 0
	}
	if err == syscall.EINVAL || err == syscall.EIO || err == unix.ENOTSOCK || err == syscall.EXDEV {
		return sendfileEmul(outFD, inFD, offset, length)
	}
	return -1, negativeErrno(err)
}

func tryCopyfileFICLONE(dstfd, srcfd, flags int) (bool, int) {
	if flags&UV_FS_COPYFILE_FICLONE_FORCE != 0 {
		return true, enosys()
	}
	return false, 0
}

func ignoreCopyfileFchmodError(fd, code int) bool { return false }

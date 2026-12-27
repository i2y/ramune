// Package nodefs implements the Unix file-system requests of libuv 1.52.1
// and the synchronous file-system helpers of Node.js v26.14.0's
// src/node_file.cc. Functions return zero on success or a negative libuv
// error code; on Unix that code is the negated errno.
package nodefs

import (
	"strings"
	"syscall"

	"github.com/i2y/ramune/internal/nodeconst"
)

const (
	// Dirent types, the values of libuv's uv_dirent_type_t.
	UV_DIRENT_UNKNOWN = 0
	UV_DIRENT_FILE    = 1
	UV_DIRENT_DIR     = 2
	UV_DIRENT_LINK    = 3
	UV_DIRENT_FIFO    = 4
	UV_DIRENT_SOCKET  = 5
	UV_DIRENT_CHAR    = 6
	UV_DIRENT_BLOCK   = 7
)

const (
	// Copyfile flags, the values of libuv's uv_fs_copyfile flags.
	UV_FS_COPYFILE_EXCL          = 1
	UV_FS_COPYFILE_FICLONE       = 2
	UV_FS_COPYFILE_FICLONE_FORCE = 4
)

// A Timespec is a struct timespec.
type Timespec struct{ Sec, Nsec int64 }

// A Stat is libuv's uv_stat_t. Fields follows node_file.h's FsStatsOffset
// order.
type Stat struct {
	Dev, Mode, Nlink, UID, GID, Rdev, Blksize, Ino, Size, Blocks uint64
	Atim, Mtim, Ctim, Birthtim                                   Timespec
	// Flags and Gen are st_flags and st_gen: the file's flags (chflags(2))
	// and generation number on macOS, 0 on Linux, as uv__to_stat and
	// uv__fs_statx fill them. Node exposes neither, but fs.watchFile's
	// poller (uv_fs_poll's statbuf_eq) compares them.
	Flags, Gen uint64
}

// Fields returns the fields in node_file.h's FsStatsOffset order.
func (s *Stat) Fields() [18]int64 {
	return [18]int64{
		int64(s.Dev), int64(s.Mode), int64(s.Nlink), int64(s.UID), int64(s.GID),
		int64(s.Rdev), int64(s.Blksize), int64(s.Ino), int64(s.Size), int64(s.Blocks),
		s.Atim.Sec, s.Atim.Nsec, s.Mtim.Sec, s.Mtim.Nsec,
		s.Ctim.Sec, s.Ctim.Nsec, s.Birthtim.Sec, s.Birthtim.Nsec,
	}
}

// CpDirOptions are node_file.cc's CpDirOptions.
type CpDirOptions struct {
	Force, Dereference, ErrorOnExist, VerbatimSymlinks, PreserveTimestamps bool
	// FreshDestination is set for fs.cp(), whose destination did not exist:
	// directories are made with mkdir(2) and files with an exclusive
	// uv_fs_copyfile, so anything that appears in their place is EEXIST;
	// sockets, FIFOs and unknown entries end the copy (an Error of Kind
	// "socket", "fifo" or "unknown" whose Path is the destination); relative
	// link targets resolve lexically. fs.cpSync() merges into existing
	// directories, skips those entries and canonicalizes link targets.
	FreshDestination bool
	// CopyfileFlags are fs.copyFile()'s mode flags for FreshDestination.
	CopyfileFlags int
	// Check, when set, is asked before an entry is copied through src, whose
	// links the copy follows, or written through dest, where a link may be
	// already; its error ends the copy. An entry copied as a link is not
	// asked about, as neither end is followed.
	Check func(src, dest string) *Error
}

// A StatFs is libuv's uv_statfs_t, in node_file.h's FsStatFsOffset order.
type StatFs struct{ Type, Bsize, Frsize, Blocks, Bfree, Bavail, Files, Ffree uint64 }

// A Dirent is libuv's uv_dirent_t.
type Dirent struct {
	Name string
	Type int
}

// A RecursiveDir is a directory of ReadDirRecursive's walk: its path below
// the root ("" for the root) and its entries.
type RecursiveDir struct {
	Relative string
	Entries  []Dirent
}

// AppendPathComponent is node_file.cc's AppendPathComponent: name joined to
// path with a separator unless path is empty or ends in one.
func AppendPathComponent(path, name string) string { return appendPathComponent(path, name) }

func appendPathComponent(p, name string) string {
	if name == "" {
		return p
	}
	if p != "" && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p + name
}

// Error describes a failure the way node_file.cc reports it. A nil Error is
// success.
type Error struct {
	Kind     string // "uv" (UVException), "errno" (ErrnoException), "node" (THROW_ERR_*) or "denied" (AccessDenied)
	Code     int    // uv: the libuv code; errno: the positive errno
	Syscall  string
	Path     string // the path, when HasPath
	Dest     string // the destination, when HasDest
	HasPath  bool   // node_file.cc passes a path, which may be empty
	HasDest  bool   // node_file.cc passes a destination
	Message  string // errno: the message argument; node: the whole message
	NodeCode string // node: for example ERR_FS_EISDIR or ERR_FS_CP_EINVAL
	Type     string // node: "Error", "TypeError" or "RangeError"
}

// AccessDenied is the error of an access to path that the runtime's
// permissions refuse, with the permission's name in NodeCode.
func AccessDenied(message, permission, path string) *Error {
	return &Error{Kind: "denied", Message: message, NodeCode: permission, Path: path, HasPath: true}
}

// uvError is a UVException with a path, and a destination unless dest is
// empty.
func uvError(code int, syscallName, path, dest string) *Error {
	return &Error{Kind: "uv", Code: code, Syscall: syscallName, Path: path, Dest: dest, HasPath: true, HasDest: dest != ""}
}

// uvErrorNoPath is a UVException that names no path.
func uvErrorNoPath(code int, syscallName string) *Error {
	return &Error{Kind: "uv", Code: code, Syscall: syscallName}
}

func errnoError(code int, syscallName, message, path string) *Error {
	return &Error{Kind: "errno", Code: code, Syscall: syscallName, Message: message, Path: path, HasPath: true}
}

func nodeError(nodeCode, message string) *Error {
	return &Error{Kind: "node", NodeCode: nodeCode, Message: message, Type: "Error"}
}

// negativeErrno converts the Errno returned by x/sys/unix to a libuv code.
func negativeErrno(err error) int {
	if err == nil {
		return 0
	}
	if errno, ok := err.(syscall.Errno); ok {
		return -int(errno)
	}
	return -int(syscall.EIO)
}

func positiveErrno(err error) int {
	if err == nil {
		return 0
	}
	if errno, ok := err.(syscall.Errno); ok {
		return int(errno)
	}
	return int(syscall.EIO)
}

// enosys is libuv's ENOSYS on the platform the binary is built for.
func enosys() int {
	if tables := nodeconst.Current(); tables != nil {
		for _, uv := range tables.UV {
			if uv.Name == "ENOSYS" {
				return int(uv.Value)
			}
		}
	}
	return -int(syscall.ENOSYS)
}

//go:build !darwin && !linux

package nodefs

// This file is libuv's unsupported-platform behavior for the initial Unix
// port: every request fails with the platform's ENOSYS value.

// Supported reports whether the package ports libuv's file system on this
// platform. Where it does not, Ramune's require('fs') is its polyfill.
const Supported = false

func Access(path string, mode int) int { return enosys() }

func Open(path string, flags, mode int) (fd int, code int) { return -1, enosys() }
func Close(fd int) int                                     { return enosys() }
func Read(fd int, buf []byte, pos int64) (n int, code int) { return -1, enosys() }
func Readv(fd int, bufs [][]byte, pos int64) (n int, code int) {
	return -1, enosys()
}
func Write(fd int, data []byte, pos int64) (n int, code int) { return -1, enosys() }
func Writev(fd int, bufs [][]byte, pos int64) (n int, code int) {
	return -1, enosys()
}
func StatPath(path string) (Stat, int) { return Stat{}, enosys() }
func Lstat(path string) (Stat, int)    { return Stat{}, enosys() }
func Fstat(fd int) (Stat, int)         { return Stat{}, enosys() }
func Statfs(path string) (StatFs, int) { return StatFs{}, enosys() }
func Scandir(path string) ([]Dirent, int) {
	return nil, enosys()
}
func Mkdir(path string, mode int) int              { return enosys() }
func Mkdtemp(template string) (string, int)        { return template, enosys() }
func Mkstemp(template string) (string, int, int)   { return "", -1, enosys() }
func Rmdir(path string) int                        { return enosys() }
func Unlink(path string) int                       { return enosys() }
func Rename(from, to string) int                   { return enosys() }
func Link(from, to string) int                     { return enosys() }
func Symlink(target, path string, flags int) int   { return enosys() }
func Readlink(path string) (string, int)           { return "", enosys() }
func Realpath(path string) (string, int)           { return "", enosys() }
func CopyFile(src, dst string, flags int) int      { return enosys() }
func Chmod(path string, mode int) int              { return enosys() }
func Fchmod(fd, mode int) int                      { return enosys() }
func Chown(path string, uid, gid int) int          { return enosys() }
func Fchown(fd, uid, gid int) int                  { return enosys() }
func Lchown(path string, uid, gid int) int         { return enosys() }
func Utime(path string, atime, mtime float64) int  { return enosys() }
func Futime(fd int, atime, mtime float64) int      { return enosys() }
func Lutime(path string, atime, mtime float64) int { return enosys() }
func Ftruncate(fd int, length int64) int           { return enosys() }
func Fsync(fd int) int                             { return enosys() }
func Fdatasync(fd int) int                         { return enosys() }

type Dir struct{}

func Opendir(path string) (*Dir, int)     { return nil, enosys() }
func (d *Dir) Read(n int) ([]Dirent, int) { return nil, enosys() }
func (d *Dir) Close() int                 { return enosys() }

func unsupportedError() *Error { return uvErrorNoPath(enosys(), "unsupported") }

func Mkdirp(path string, mode int) (string, *Error) { return "", unsupportedError() }
func MkdirpAsync(path string, mode int) (string, int, string) {
	return "", enosys(), path
}
func ReadDirRecursive(path string) ([]RecursiveDir, *Error) {
	return nil, unsupportedError()
}
func ReadFile(path string, flags int) ([]byte, *Error) { return nil, unsupportedError() }
func ReadFileFD(fd int) ([]byte, *Error)               { return nil, unsupportedError() }
func WriteFile(path string, data []byte, flags, mode int) *Error {
	return unsupportedError()
}
func WriteFileFD(fd int, data []byte) *Error { return unsupportedError() }
func Rm(path string, maxRetries int, recursive bool, retryDelay int) *Error {
	return unsupportedError()
}
func ExistsSync(path string) bool { return false }
func CpSyncCheckPaths(src, dest string, dereference, recursive bool) *Error {
	return unsupportedError()
}
func CpSyncOverrideFile(src, dest string, mode int, preserveTimestamps bool) *Error {
	return unsupportedError()
}
func CopyDirRecursive(src, dest, destDisplay string, opts CpDirOptions) *Error {
	return unsupportedError()
}
func CpSyncCopyDir(src, dest string, force, dereference, errorOnExist, verbatimSymlinks, preserveTimestamps bool) *Error {
	return unsupportedError()
}

// ErrorCode is libuv's code for the system error err carries.
func ErrorCode(err error) int { return enosys() }

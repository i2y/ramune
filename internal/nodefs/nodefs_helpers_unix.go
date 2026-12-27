//go:build darwin || linux

package nodefs

import (
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	fileTypeNone = iota
	fileTypeNotFound
	fileTypeRegular
	fileTypeDirectory
	fileTypeSymlink
	fileTypeBlock
	fileTypeCharacter
	fileTypeFIFO
	fileTypeSocket
	fileTypeUnknown
)

func direntTypeFromMode(mode uint64) int {
	switch mode & unix.S_IFMT {
	case unix.S_IFREG:
		return UV_DIRENT_FILE
	case unix.S_IFDIR:
		return UV_DIRENT_DIR
	case unix.S_IFLNK:
		return UV_DIRENT_LINK
	case unix.S_IFCHR:
		return UV_DIRENT_CHAR
	case unix.S_IFIFO:
		return UV_DIRENT_FIFO
	case unix.S_IFSOCK:
		return UV_DIRENT_SOCKET
	case unix.S_IFBLK:
		return UV_DIRENT_BLOCK
	default:
		return UV_DIRENT_UNKNOWN
	}
}

func statusType(st Stat) int {
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return fileTypeRegular
	case unix.S_IFDIR:
		return fileTypeDirectory
	case unix.S_IFLNK:
		return fileTypeSymlink
	case unix.S_IFBLK:
		return fileTypeBlock
	case unix.S_IFCHR:
		return fileTypeCharacter
	case unix.S_IFIFO:
		return fileTypeFIFO
	case unix.S_IFSOCK:
		return fileTypeSocket
	default:
		return fileTypeUnknown
	}
}

// statusPath follows the useful part of std::filesystem::status and
// symlink_status on Unix: follow selects stat over lstat, and the positive
// errno is retained for callers because libc++ does so in its error_code
// overloads.
func statusPath(p string, follow bool) (typ int, mode uint32, errno int) {
	var st Stat
	var code int
	if follow {
		st, code = StatPath(p)
	} else {
		st, code = Lstat(p)
	}
	if code != 0 {
		if code == -int(syscall.ENOENT) || code == -int(syscall.ENOTDIR) {
			return fileTypeNotFound, 0, -code
		}
		return fileTypeNone, 0, -code
	}
	return statusType(st), uint32(st.Mode), 0
}

func existsPath(p string) bool {
	typ, _, _ := statusPath(p, true)
	return typ != fileTypeNotFound && typ != fileTypeNone
}

func equivalentPaths(a, b string) (bool, int) {
	sa, ca := StatPath(a)
	if ca != 0 {
		return false, -ca
	}
	sb, cb := StatPath(b)
	if cb != 0 {
		return false, -cb
	}
	return sa.Dev == sb.Dev && sa.Ino == sb.Ino, 0
}

func parentPath(p string) string {
	if p == "" {
		return ""
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	if i == 0 {
		return "/"
	}
	return p[:i]
}

func hasParentPath(p string) bool { return parentPath(p) != p }

func absoluteLexical(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	cwd, err := unix.Getwd()
	if err != nil || cwd == "/" {
		return "/" + p
	}
	return cwd + "/" + p
}

func normalizePathToArray(p string) []string {
	abs := absoluteLexical(p)
	parts := strings.Split(abs, "/")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		if i == 0 {
			out = append(out, "/")
			continue
		}
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func isInsideDir(src, dest string) bool {
	s, d := normalizePathToArray(src), normalizePathToArray(dest)
	if len(s) > len(d) {
		return false
	}
	for i := range s {
		if s[i] != d[i] {
			return false
		}
	}
	return true
}

func createDirectory(p string) (bool, int) {
	code := Mkdir(p, 0777)
	if code == 0 {
		return true, 0
	}
	if code == -int(syscall.EEXIST) {
		typ, _, errno := statusPath(p, true)
		if errno == 0 && typ == fileTypeDirectory {
			return false, 0
		}
	}
	return false, -code
}

func createDirectories(p string) int {
	if p == "" || p == "/" {
		return 0
	}
	typ, _, errno := statusPath(p, true)
	if errno == 0 {
		if typ == fileTypeDirectory {
			return 0
		}
		return int(syscall.EEXIST)
	}
	if errno != int(syscall.ENOENT) && errno != int(syscall.ENOTDIR) {
		return errno
	}
	parent := parentPath(p)
	if parent != p && parent != "" {
		if e := createDirectories(parent); e != 0 {
			return e
		}
	}
	code := Mkdir(p, 0777)
	if code == 0 {
		return 0
	}
	if code == -int(syscall.EEXIST) {
		typ, _, errno := statusPath(p, true)
		if errno == 0 && typ == fileTypeDirectory {
			return 0
		}
	}
	return -code
}

func removeStd(p string) (bool, int) {
	typ, _, errno := statusPath(p, false)
	if errno == int(syscall.ENOENT) || errno == int(syscall.ENOTDIR) {
		return false, 0
	}
	if errno != 0 {
		return false, errno
	}
	var code int
	if typ == fileTypeDirectory {
		code = Rmdir(p)
	} else {
		code = Unlink(p)
	}
	if code != 0 {
		return false, -code
	}
	return true, 0
}

func readDirUnsorted(p string) ([]Dirent, int) {
	d, code := Opendir(p)
	if code != 0 {
		return nil, -code
	}
	defer d.Close()
	var out []Dirent
	for {
		ents, c := d.Read(128)
		if c != 0 {
			return nil, -c
		}
		if len(ents) == 0 {
			return out, 0
		}
		out = append(out, ents...)
	}
}

func removeAllStd(p string) int {
	typ, _, errno := statusPath(p, false)
	if errno == int(syscall.ENOENT) || errno == int(syscall.ENOTDIR) {
		return 0
	}
	if errno != 0 {
		return errno
	}
	if typ != fileTypeDirectory {
		_, e := removeStd(p)
		return e
	}
	ents, e := readDirUnsorted(p)
	if e != 0 {
		return e
	}
	for _, ent := range ents {
		if e := removeAllStd(appendPathComponent(p, ent.Name)); e != 0 {
			return e
		}
	}
	return -Rmdir(p)
}

func copyUtimes(src, dest string) *Error {
	st, code := StatPath(src)
	if code != 0 {
		return uvError(code, "stat", src, "")
	}
	atime := float64(st.Atim.Sec) + float64(st.Atim.Nsec)/1e9
	mtime := float64(st.Mtim.Sec) + float64(st.Mtim.Nsec)/1e9
	if code := Utime(dest, atime, mtime); code != 0 {
		return uvError(code, "utime", dest, "")
	}
	return nil
}

func stdError(code int, syscallName, p string) *Error {
	return errnoError(code, syscallName, errnoMessage(code), p)
}

func setPermissions(p string, mode uint32) int {
	return -Chmod(p, int(mode&07777))
}

// Mkdirp follows node_file.cc's MKDirpSync, including its retry-once ENOENT
// stack and its EEXIST/ENOTDIR choices. first is the first directory created.
func Mkdirp(input string, mode int) (first string, err *Error) {
	paths := []string{input}
	enoent := map[string]bool{}
	for len(paths) > 0 {
		next := paths[len(paths)-1]
		paths = paths[:len(paths)-1]
		code := Mkdir(next, mode)
		for {
			switch code {
			case 0:
				if first == "" {
					first = next
				}
				if len(paths) == 0 {
					return first, nil
				}
			case -int(syscall.EACCES), -int(syscall.ENOSPC), -int(syscall.ENOTDIR), -int(syscall.EPERM):
				return "", uvError(code, "mkdir", input, "")
			case -int(syscall.ENOENT):
				idx := strings.LastIndexByte(next, '/')
				dirname := next
				if idx >= 0 {
					dirname = next[:idx]
				}
				if dirname != next {
					if enoent[next] {
						return "", uvError(code, "mkdir", input, "")
					}
					enoent[next] = true
					paths = append(paths, next, dirname)
				} else if len(paths) == 0 {
					code = -int(syscall.EEXIST)
					continue
				}
			default:
				orig := code
				st, statCode := StatPath(next)
				if statCode == 0 && st.Mode&unix.S_IFMT != unix.S_IFDIR {
					if orig == -int(syscall.EEXIST) && len(paths) > 0 {
						return "", uvError(-int(syscall.ENOTDIR), "mkdir", input, "")
					}
					return "", uvError(-int(syscall.EEXIST), "mkdir", input, "")
				}
				if statCode < 0 {
					return "", uvError(statCode, "mkdir", input, "")
				}
			}
			break
		}
	}
	return first, nil
}

type scannedDirectory struct {
	relative string
	entries  []Dirent
	subdirs  []int
}

// MkdirpAsync follows node_file.cc's MKDirpAsync, the steps of an
// asynchronous recursive mkdir, which differ from MKDirpSync's: an error
// other than those it handles is settled by a stat of the path, which ends
// the request even when the path is a directory (then with success), and
// the error names the path of the request that failed (req->path), not the
// path asked for. It returns the first directory it made ("" if none), the
// result (0 or a libuv code) and the path the result names.
func MkdirpAsync(input string, mode int) (first string, code int, path string) {
	paths := []string{input}
	var enoent []string
	for {
		path = paths[len(paths)-1]
		paths = paths[:len(paths)-1]
		err := Mkdir(path, mode)
	retry:
		switch err {
		case 0:
			if first == "" {
				first = path
			}
			if len(paths) == 0 {
				return first, 0, path
			}
		case -int(syscall.EACCES), -int(syscall.ENOSPC), -int(syscall.ENOTDIR), -int(syscall.EPERM):
			return first, err, path
		case -int(syscall.ENOENT):
			dirname := path
			if i := strings.LastIndexByte(path, '/'); i >= 0 {
				dirname = path[:i]
			}
			if dirname != path {
				for _, p := range enoent {
					if p == path {
						return first, err, path
					}
				}
				enoent = append(enoent, path)
				paths = append(paths, path, dirname)
			} else if len(paths) == 0 {
				err = -int(syscall.EEXIST)
				goto retry
			}
		default:
			st, statErr := StatPath(path)
			if err == -int(syscall.EEXIST) && len(paths) > 0 {
				if statErr == 0 && st.Mode&unix.S_IFMT == unix.S_IFDIR {
					continue
				}
				statErr = -int(syscall.ENOTDIR)
			}
			if statErr == 0 && st.Mode&unix.S_IFMT != unix.S_IFDIR {
				statErr = -int(syscall.EEXIST)
			}
			return first, statErr, path
		}
	}
}

func scanRecursiveDir(fullpath string, dir *scannedDirectory, mayFollow func(link string) bool) ([]string, int) {
	ents, code := Scandir(fullpath)
	if code != 0 {
		return nil, code
	}
	dir.entries = append(dir.entries, ents...)
	var subdirRel []string
	for i := range dir.entries {
		ent := &dir.entries[i]
		isDir := false
		if ent.Type == UV_DIRENT_UNKNOWN || ent.Type == UV_DIRENT_LINK {
			child := appendPathComponent(fullpath, ent.Name)
			if ent.Type == UV_DIRENT_UNKNOWN {
				if st, c := Lstat(child); c == 0 {
					ent.Type = direntTypeFromMode(st.Mode)
				}
			}
			if ent.Type == UV_DIRENT_LINK && (mayFollow == nil || mayFollow(child)) {
				if st, c := StatPath(child); c == 0 {
					isDir = st.Mode&unix.S_IFMT == unix.S_IFDIR
				}
			}
		}
		if ent.Type == UV_DIRENT_DIR {
			isDir = true
		}
		if isDir {
			subdirRel = append(subdirRel, appendPathComponent(dir.relative, ent.Name))
		}
	}
	return subdirRel, 0
}

// ReadDirRecursive follows node_file.cc's RecursiveReadDir: the directories
// of the tree below root in BreadthFirstOrder, each with its entries in
// uv_fs_scandir order. The walk descends into directories and symbolic
// links to directories; the type of an entry the file system does not
// report is lstat's, and an error resolving a type is ignored. The error of
// a directory that cannot be read names it. A link that mayFollow, when it
// is not nil, refuses is an entry like a link to a file: the walk neither
// descends into it nor looks at what it points to.
func ReadDirRecursive(root string, mayFollow func(link string) bool) ([]RecursiveDir, *Error) {
	dirs := []*scannedDirectory{{relative: ""}}
	for next := 0; next < len(dirs); next++ {
		dir := dirs[next]
		full := appendPathComponent(root, dir.relative)
		subs, code := scanRecursiveDir(full, dir, mayFollow)
		if code != 0 {
			return nil, uvError(code, "scandir", full, "")
		}
		for _, rel := range subs {
			dir.subdirs = append(dir.subdirs, len(dirs))
			dirs = append(dirs, &scannedDirectory{relative: rel})
		}
	}
	// With a single scan loop dirs is already breadth-first, but use the
	// explicit child indices as BreadthFirstOrder does.
	order := []int{0}
	for i := 0; i < len(order); i++ {
		order = append(order, dirs[order[i]].subdirs...)
	}
	out := make([]RecursiveDir, len(order))
	for i, index := range order {
		out[i] = RecursiveDir{Relative: dirs[index].relative, Entries: dirs[index].entries}
	}
	return out, nil
}

// ReadFile follows node_file.cc's ReadFileUtf8 for a path: open with flags
// and mode 0666, whose error names the path, then readFileAll, and close.
func ReadFile(p string, flags int) ([]byte, *Error) {
	file, code := Open(p, flags, 0666)
	if code != 0 {
		return nil, uvError(code, "open", p, "")
	}
	defer Close(file)
	return readFileAll(file)
}

// ReadFileFD follows node_file.cc's ReadFileUtf8 for a file descriptor:
// readFileAll, from the descriptor's current position.
func ReadFileFD(fd int) ([]byte, *Error) {
	return readFileAll(fd)
}

// readFileAll is ReadFileUtf8's read loop: until EOF, from the file's
// current position. A read error names no path.
func readFileAll(file int) ([]byte, *Error) {

	const smallSize = 8192
	const minChunk = 64 * 1024
	const maxChunk = 8 * 1024 * 1024
	result := make([]byte, 0, smallSize)
	var big []byte
	bigLen, bigCap := 0, 0
	sized := false
	for {
		var buf []byte
		if big == nil {
			buf = make([]byte, smallSize)
		} else {
			avail := bigCap - bigLen
			if avail > maxChunk {
				avail = maxChunk
			}
			buf = big[bigLen : bigLen+avail : bigCap]
		}
		n, code := Read(file, buf, -1)
		if code != 0 {
			return nil, uvErrorNoPath(code, "read")
		}
		if n <= 0 {
			break
		}
		if big == nil {
			result = append(result, buf[:n]...)
			if n < smallSize {
				continue
			}
			bigCap = minChunk
			if len(result) > bigCap {
				bigCap = len(result)
			}
			big = make([]byte, len(result), bigCap)
			copy(big, result)
			bigLen = len(result)
			result = nil
		} else {
			bigLen += n
		}
		if bigLen == bigCap {
			// big_cap + min(kMaxChunk, max(kMinChunk, big_cap))
			increment := bigCap
			if increment < minChunk {
				increment = minChunk
			}
			if increment > maxChunk {
				increment = maxChunk
			}
			newCap := bigCap + increment
			if !sized {
				sized = true
				if st, c := Fstat(file); c == 0 && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Size > uint64(bigLen) && st.Size < 1<<30 {
					newCap = int(st.Size) + 1
				}
			}
			grown := make([]byte, bigLen, newCap)
			copy(grown, big[:bigLen])
			big = grown
			bigCap = newCap
		}
	}
	if big != nil {
		return append([]byte(nil), big[:bigLen]...), nil
	}
	return result, nil
}

// WriteFile follows node_file.cc's WriteFileUtf8 for a path: open with
// flags and mode, whose error names the path, writeFileAll, and close, whose
// error replaces an earlier write error as the synchronous C++ path's second
// exception does.
func WriteFile(p string, data []byte, flags, mode int) *Error {
	file, code := Open(p, flags, mode)
	if code != 0 {
		return uvError(code, "open", p, "")
	}
	writeErr := writeFileAll(file, data)
	if code := Close(file); code != 0 {
		return uvErrorNoPath(code, "close")
	}
	return writeErr
}

// WriteFileFD follows node_file.cc's WriteFileUtf8 for a file descriptor.
func WriteFileFD(fd int, data []byte) *Error {
	return writeFileAll(fd, data)
}

// writeFileAll is WriteFileUtf8's write loop, at the file's current
// position. A write error names no path.
func writeFileAll(file int, data []byte) *Error {
	for offset := 0; offset < len(data); {
		n, code := Write(file, data[offset:], -1)
		if code != 0 {
			return uvErrorNoPath(code, "write")
		}
		if n <= 0 {
			break
		}
		offset += n
	}
	return nil
}

// ExistsSync follows node_file.cc's ExistsSync on Unix: access(path, 0).
func ExistsSync(path string) bool { return Access(path, 0) == 0 }

// Rm follows node_file.cc's RmSync and std::filesystem's Unix remove and
// remove_all behavior, including the retryable error set and exact messages.
func Rm(p string, maxRetries int, recursive bool, retryDelay int) *Error {
	typ, _, _ := statusPath(p, false)
	if typ == fileTypeNotFound {
		return nil
	}
	if typ == fileTypeDirectory && !recursive {
		return nodeError("ERR_FS_EISDIR", "Path is a directory: "+p)
	}
	canRetry := func(e int) bool {
		switch e {
		case int(syscall.EBUSY), int(syscall.EMFILE), int(syscall.ENFILE), int(syscall.ENOTEMPTY), int(syscall.EPERM):
			return true
		}
		return false
	}
	err := 0
	attempt := 1
	for remaining := maxRetries; remaining >= 0; remaining-- {
		if recursive {
			err = removeAllStd(p)
		} else {
			_, err = removeStd(p)
		}
		if err == 0 || err == int(syscall.ENOENT) {
			return nil
		}
		if !canRetry(err) {
			break
		}
		if retryDelay > 0 {
			time.Sleep(time.Duration(attempt*retryDelay/1000) * time.Second)
		}
		attempt++
	}
	switch err {
	case int(syscall.EPERM):
		return errnoError(int(syscall.EPERM), "rm", "Operation not permitted:", p)
	case int(syscall.ENOTEMPTY):
		return errnoError(int(syscall.ENOTEMPTY), "rm", "Directory not empty:", p)
	case int(syscall.ENOTDIR):
		return errnoError(int(syscall.ENOTDIR), "rm", "Not a directory:", p)
	case int(syscall.EACCES):
		return errnoError(int(syscall.EACCES), "rm", "Permission denied:", p)
	default:
		return errnoError(-4094, "rm", "Unknown error: "+errnoMessage(err), p)
	}
}

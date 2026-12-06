//go:build darwin || linux

package nodefs

import (
	"fmt"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func cpNodeError(code, format string, args ...any) *Error {
	return nodeError(code, fmt.Sprintf(format, args...))
}

func weaklyCanonical(p string) string {
	lex := absoluteLexical(p)
	if r, code := Realpath(lex); code == 0 {
		return r
	}
	rest := []string{}
	cur := strings.TrimRight(lex, "/")
	if cur == "" {
		cur = "/"
	}
	for cur != "/" && cur != "" {
		if r, code := Realpath(cur); code == 0 {
			for i := len(rest) - 1; i >= 0; i-- {
				r = appendPathComponent(r, rest[i])
			}
			return pathClean(r)
		}
		base := cur[strings.LastIndexByte(cur, '/')+1:]
		rest = append(rest, base)
		cur = parentPath(cur)
	}
	return pathClean(lex)
}

func pathClean(p string) string {
	if p == "" {
		return "."
	}
	abs := strings.HasPrefix(p, "/")
	parts := []string{}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(parts) > 0 && parts[len(parts)-1] != ".." {
				parts = parts[:len(parts)-1]
			} else if !abs {
				parts = append(parts, "..")
			}
		default:
			parts = append(parts, part)
		}
	}
	out := strings.Join(parts, "/")
	if abs {
		out = "/" + out
	}
	if out == "" {
		if abs {
			return "/"
		}
		return "."
	}
	return out
}

// CpSyncCheckPaths follows node_file.cc's CpSyncCheckPaths. Its dereference
// argument chooses the status operation in the same non-obvious way as the
// C++: true uses symlink_status and false uses status.
func CpSyncCheckPaths(src, dest string, dereference, recursive bool) *Error {
	srcType, _, srcErrno := statusPath(src, !dereference)
	if srcErrno != 0 {
		syscallName := "lstat"
		if dereference {
			syscallName = "stat"
		}
		return uvError(-srcErrno, syscallName, src, "")
	}
	destType, _, destErrno := statusPath(dest, dereference)
	destExists := destErrno == 0 && destType != fileTypeNotFound
	srcIsDir := srcType == fileTypeDirectory || (dereference && srcType == fileTypeSymlink)

	if destErrno == 0 {
		if eq, errno := equivalentPaths(src, dest); errno == 0 && eq {
			return cpNodeError("ERR_FS_CP_EINVAL", "src and dest cannot be the same %s", dest)
		}
		destIsDir := destType == fileTypeDirectory
		if srcIsDir && !destIsDir {
			return cpNodeError("ERR_FS_CP_DIR_TO_NON_DIR", "Cannot overwrite non-directory %s with directory %s", dest, src)
		}
		if !srcIsDir && destIsDir {
			return cpNodeError("ERR_FS_CP_NON_DIR_TO_DIR", "Cannot overwrite directory %s with non-directory %s", dest, src)
		}
	}

	srcPathStr := src
	if !strings.HasSuffix(srcPathStr, "/") {
		srcPathStr += "/"
	}
	if srcIsDir && strings.HasPrefix(dest, srcPathStr) {
		return cpNodeError("ERR_FS_CP_EINVAL", "Cannot copy %s to a subdirectory of self %s", srcPathStr, dest)
	}
	destParent := parentPath(dest)
	for parentPath(src) != destParent && destParent != "" && parentPath(destParent) != destParent {
		eq, errno := equivalentPaths(src, parentPath(dest))
		if errno == 0 && eq {
			return cpNodeError("ERR_FS_CP_EINVAL", "Cannot copy %s to a subdirectory of self %s", srcPathStr, dest)
		}
		if errno != 0 {
			break
		}
		destParent = parentPath(destParent)
	}

	if srcIsDir && !recursive {
		return cpNodeError("ERR_FS_EISDIR", "Recursive option not enabled, cannot copy a directory: %s", srcPathStr)
	}
	switch srcType {
	case fileTypeSocket:
		return cpNodeError("ERR_FS_CP_SOCKET", "Cannot copy a socket file: %s", dest)
	case fileTypeFIFO:
		return cpNodeError("ERR_FS_CP_FIFO_PIPE", "Cannot copy a FIFO pipe: %s", dest)
	case fileTypeUnknown:
		return cpNodeError("ERR_FS_CP_UNKNOWN", "Cannot copy an unknown file type: %s", dest)
	}

	// node_file.cc deliberately ignores create_directories errors here.
	if !destExists || !existsPath(parentPath(dest)) {
		_ = createDirectories(parentPath(dest))
	}
	return nil
}

const (
	copyOptionNone = iota
	copyOptionOverwrite
	copyOptionSkip
)

func copyFileStd(src, dest string, option int) (bool, int) {
	srcType, _, srcErrno := statusPath(src, true)
	if srcErrno != 0 {
		return false, srcErrno
	}
	if srcType != fileTypeRegular {
		if srcType == fileTypeDirectory {
			return false, int(syscall.EISDIR)
		}
		return false, int(syscall.EINVAL)
	}
	destType, _, destErrno := statusPath(dest, true)
	if destErrno != 0 && destType != fileTypeNotFound {
		return false, destErrno
	}
	if destType != fileTypeNotFound {
		if eq, errno := equivalentPaths(src, dest); errno == 0 && eq {
			return false, int(syscall.EEXIST)
		}
		if option == copyOptionSkip {
			return false, 0
		}
		if option == copyOptionNone {
			return false, int(syscall.EEXIST)
		}
	}
	if code := CopyFile(src, dest, 0); code != 0 {
		return false, -code
	}
	return true, 0
}

func copySymlinkStd(src, dest string) int {
	target, code := Readlink(src)
	if code != 0 {
		return -code
	}
	if c := Symlink(target, dest, 0); c != 0 {
		return -c
	}
	return 0
}

// CpSyncOverrideFile follows node_file.cc's CpSyncOverrideFile, including the
// surprising errno-0 unlink error when the destination does not exist.
func CpSyncOverrideFile(src, dest string, mode int, preserveTimestamps bool) *Error {
	removed, errno := removeStd(dest)
	if !removed {
		return errnoError(errno, "unlink", errnoMessage(errno), dest)
	}
	if mode == 0 {
		copied, errno := copyFileStd(src, dest, copyOptionOverwrite)
		_ = copied
		if errno != 0 {
			return errnoError(errno, "cp", errnoMessage(errno), dest)
		}
	} else if code := CopyFile(src, dest, mode); code != 0 {
		return uvError(code, "cp", src, dest)
	}
	if preserveTimestamps {
		return copyUtimes(src, dest)
	}
	return nil
}

// CpSyncCopyDir follows node_file.cc's CpSyncCopyDir: CopyDirRecursive
// without FreshDestination.
func CpSyncCopyDir(src, dest string, force, dereference, errorOnExist, verbatimSymlinks, preserveTimestamps bool) *Error {
	return CopyDirRecursive(src, dest, dest, CpDirOptions{
		Force: force, Dereference: dereference, ErrorOnExist: errorOnExist,
		VerbatimSymlinks: verbatimSymlinks, PreserveTimestamps: preserveTimestamps,
	})
}

// CopyDirRecursive follows node_file.cc's CopyDirRecursive, which CpDirJob
// runs on the thread pool for fs.cp() with FreshDestination. destDisplay is
// the destination its errors name. cpDirContents is its copy_dir_contents
// lambda.
func CopyDirRecursive(src, dest, destDisplay string, opts CpDirOptions) *Error {
	destExisted := false
	if opts.FreshDestination {
		if err := makeFreshDirectory(dest); err != nil {
			return err
		}
	} else {
		destExisted = existsPath(dest)
		if errno := createDirectories(dest); errno != 0 {
			return stdError(errno, "cp", destDisplay)
		}
	}
	if err := cpDirContents(src, dest, &opts); err != nil {
		return err
	}
	if !destExisted {
		_, srcMode, errno := statusPath(src, true)
		if errno != 0 {
			return stdError(errno, "cp", destDisplay)
		}
		if errno := setPermissions(dest, srcMode); errno != 0 {
			return stdError(errno, "cp", destDisplay)
		}
	}
	if opts.PreserveTimestamps {
		return copyUtimes(src, dest)
	}
	return nil
}

// makeFreshDirectory is node_file.cc's MakeFreshDirectory: uv_fs_mkdir with
// mode 0777, which neither follows nor accepts anything already there.
func makeFreshDirectory(p string) *Error {
	if code := Mkdir(p, 0777); code != 0 {
		return uvError(code, "mkdir", p, "")
	}
	return nil
}

// copyFileFresh is node_file.cc's CopyFileFresh: an exclusive
// uv_fs_copyfile, whose error names the destination.
func copyFileFresh(src, dest string, flags int) *Error {
	if code := CopyFile(src, dest, flags|UV_FS_COPYFILE_EXCL); code != 0 {
		return uvError(code, "copyfile", dest, "")
	}
	return nil
}

func cpEexist(destFile string) *Error {
	return &Error{Kind: "node", Syscall: "cp", Message: fmt.Sprintf("[ERR_FS_CP_EEXIST]: Target already exists: cp returned EEXIST (%s already exists)", destFile), NodeCode: "ERR_FS_CP_EEXIST", Type: "Error"}
}

func cpDirContents(src, dest string, opts *CpDirOptions) *Error {
	option := copyOptionSkip
	if opts.Force {
		option = copyOptionOverwrite
	} else if opts.ErrorOnExist {
		option = copyOptionNone
	}

	entries, errno := readDirUnsorted(src)
	if errno != 0 {
		return stdError(errno, "cp", src)
	}
	for _, ent := range entries {
		entry := appendPathComponent(src, ent.Name)
		destFile := appendPathComponent(dest, ent.Name)
		srcType, _, srcErrno := statusPath(entry, false)
		if srcErrno != 0 {
			return stdError(srcErrno, "cp", src)
		}
		isSymlink := srcType == fileTypeSymlink
		followType, followMode, _ := statusPath(entry, true)
		if isSymlink && opts.Dereference {
			if _, code := StatPath(entry); code != 0 {
				return uvError(code, "stat", entry, "")
			}
		}

		if isSymlink && !opts.Dereference {
			if opts.VerbatimSymlinks {
				if errno := copySymlinkStd(entry, destFile); errno != 0 {
					return stdError(errno, "cp", dest)
				}
				continue
			}
			linkTarget, code := Readlink(entry)
			if code != 0 {
				return stdError(-code, "cp", dest)
			}
			if existsPath(destFile) {
				dt, _, _ := statusPath(destFile, false)
				if dt == fileTypeSymlink {
					currentTarget, c := Readlink(destFile)
					if c != 0 {
						return stdError(-c, "cp", dest)
					}
					// As in the C++, these two is_directory calls use the
					// link text as written, not text resolved beside the link.
					linkDirType, _, _ := statusPath(linkTarget, true)
					if !opts.Dereference && linkDirType == fileTypeDirectory && isInsideDir(linkTarget, currentTarget) {
						return cpNodeError("ERR_FS_CP_EINVAL", "Cannot copy %s to a subdirectory of self %s", linkTarget, currentTarget)
					}
					destDirType, _, _ := statusPath(destFile, true)
					if destDirType == fileTypeDirectory && isInsideDir(currentTarget, linkTarget) {
						return cpNodeError("ERR_FS_CP_SYMLINK_TO_SUBDIRECTORY", "cannot overwrite %s with %s", currentTarget, linkTarget)
					}
					_, errno := removeStd(destFile)
					if errno != 0 {
						return stdError(errno, "cp", dest)
					}
				} else {
					destRegular, _, _ := statusPath(destFile, true)
					if destRegular == fileTypeRegular {
						return errnoError(int(syscall.EEXIST), "cp", errnoMessage(int(syscall.EEXIST)), destFile)
					}
				}
			}
			var absoluteTarget string
			switch {
			case opts.FreshDestination && strings.HasPrefix(linkTarget, "/"):
				absoluteTarget = linkTarget
			case opts.FreshDestination:
				absoluteTarget = lexicallyNormal(absolutePath(joinPath(src, linkTarget)))
			default:
				base := linkTarget
				if !strings.HasPrefix(base, "/") {
					base = appendPathComponent(src, base)
				}
				absoluteTarget = weaklyCanonical(base)
			}
			if errno := copySymlinkStdTarget(absoluteTarget, destFile); errno != 0 {
				return stdError(errno, "cp", dest)
			}
			continue
		}

		if followType == fileTypeDirectory {
			created := true
			switch {
			case opts.FreshDestination:
				if err := makeFreshDirectory(destFile); err != nil {
					return err
				}
			case isSymlink:
				// Mirror the JavaScript walk: create the destination only
				// when it does not exist, otherwise recurse into it.
				created = !existsPath(destFile)
				if created {
					if _, errno := createDirectory(destFile); errno != 0 {
						return stdError(errno, "cp", destFile)
					}
				}
			default:
				var errno int
				created, errno = createDirectory(destFile)
				if errno != 0 {
					return stdError(errno, "cp", destFile)
				}
			}
			if err := cpDirContents(entry, destFile, opts); err != nil {
				return err
			}
			// A directory the copy created gets its source's mode once its
			// contents are in (the source may be read-only).
			if created {
				if errno := setPermissions(destFile, followMode); errno != 0 {
					return stdError(errno, "cp", destFile)
				}
			}
			if opts.PreserveTimestamps {
				if err := copyUtimes(entry, destFile); err != nil {
					return err
				}
			}
			continue
		}

		if followType == fileTypeRegular {
			if isSymlink && !opts.FreshDestination {
				// Only a dereferenced link reaches this branch as a link:
				// an occupied destination is replaced under force and left
				// alone otherwise.
				if existsPath(destFile) {
					if !opts.Force {
						if opts.ErrorOnExist {
							return cpEexist(destFile)
						}
						continue
					}
					_, errno := removeStd(destFile)
					if errno != 0 {
						return stdError(errno, "cp", destFile)
					}
				}
			}
			copied := true
			if opts.FreshDestination {
				if err := copyFileFresh(entry, destFile, opts.CopyfileFlags); err != nil {
					return err
				}
			} else {
				var errno int
				copied, errno = copyFileStd(entry, destFile, option)
				if errno != 0 {
					if errno == int(syscall.EEXIST) {
						return cpEexist(destFile)
					}
					return stdError(errno, "cp", dest)
				}
			}
			if copied && opts.PreserveTimestamps {
				if err := copyUtimes(entry, destFile); err != nil {
					return err
				}
			}
			// Both copies set the mode before writing the data, which
			// clears setuid and setgid; the source's mode goes back on once
			// the data is in.
			if copied {
				if errno := setPermissions(destFile, followMode); errno != 0 {
					return stdError(errno, "cp", destFile)
				}
			}
			continue
		}

		if opts.FreshDestination {
			kind := "unknown"
			switch followType {
			case fileTypeSocket:
				kind = "socket"
			case fileTypeFIFO:
				kind = "fifo"
			}
			return &Error{Kind: kind, Code: -int(syscall.EINVAL), Syscall: "cp", Path: destFile, HasPath: true}
		}
	}
	return nil
}

// joinPath is std::filesystem::path's operator/ on POSIX for a relative p:
// base and p with one separator between them.
func joinPath(base, p string) string {
	if base == "" {
		return p
	}
	if strings.HasSuffix(base, "/") {
		return base + p
	}
	return base + "/" + p
}

// absolutePath is std::filesystem::absolute on POSIX: p itself when it is
// absolute, else the working directory joined with it.
func absolutePath(p string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	cwd, err := unix.Getwd()
	if err != nil {
		return p
	}
	return joinPath(cwd, p)
}

// lexicallyNormal is std::filesystem::path::lexically_normal of libc++ on
// POSIX: runs of separators become one, "." elements go, a ".." removes the
// filename before it (and is dropped right after the root), a trailing
// separator stays after a filename, and an empty result is ".".
func lexicallyNormal(p string) string {
	if p == "" {
		return ""
	}
	const (
		kindFilename = iota
		kindRootSep
		kindDotDot
	)
	type part struct {
		s    string
		kind int
	}
	var parts []part
	last := func() int {
		if len(parts) == 0 {
			return -1
		}
		return parts[len(parts)-1].kind
	}
	maybeTrailingSep := false
	rest := p
	if rest[0] == '/' {
		parts = append(parts, part{"/", kindRootSep})
		for len(rest) > 0 && rest[0] == '/' {
			rest = rest[1:]
		}
	}
	var elems []string
	for len(rest) > 0 {
		i := strings.IndexByte(rest, '/')
		if i < 0 {
			elems = append(elems, rest)
			break
		}
		elems = append(elems, rest[:i])
		for i < len(rest) && rest[i] == '/' {
			i++
		}
		rest = rest[i:]
		if rest == "" {
			elems = append(elems, "") // a trailing separator
		}
	}
	for _, e := range elems {
		switch e {
		case "", ".":
			maybeTrailingSep = true
		case "..":
			lastKind := last()
			if lastKind == kindFilename {
				parts = parts[:len(parts)-1]
			} else if lastKind != kindRootSep {
				parts = append(parts, part{"..", kindDotDot})
			}
			maybeTrailingSep = lastKind == kindFilename
		default:
			parts = append(parts, part{e, kindFilename})
			maybeTrailingSep = false
		}
	}
	if len(parts) == 0 {
		return "."
	}
	needTrailingSep := maybeTrailingSep && last() == kindFilename
	result := ""
	for _, pt := range parts {
		switch {
		case pt.kind == kindRootSep:
			result = "/"
		case result == "" || strings.HasSuffix(result, "/"):
			result += pt.s
		default:
			result += "/" + pt.s
		}
	}
	if needTrailingSep {
		result += "/"
	}
	return result
}

func copySymlinkStdTarget(target, dest string) int {
	if c := Symlink(target, dest, 0); c != 0 {
		return -c
	}
	return 0
}

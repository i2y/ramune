//go:build unix

package ramune

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// defaultPath is _PATH_DEFPATH, where uv_spawn looks for a file when the
// child's environment has no PATH.
const defaultPath = "/usr/bin:/bin"

// lookCommand is the command that runs file with args, file looked up as
// uv_spawn looks it up (uv__spawn_resolve_and_spawn and uv__execvpe, after
// musl's execvp): a name with a slash is the file itself; otherwise each
// directory of the first PATH of env, or of _PATH_DEFPATH, in order, an
// empty one naming the working directory, until one has the file. A file
// that may not be executed, or a directory, does not end the search, but
// makes it fail with EACCES when no later directory has the file; an error
// other than a missing file ends it. A relative path is the child's working
// directory's, cwd or else the process's.
func lookCommand(file string, args []string, cwd string, env []string) *exec.Cmd {
	cmd := &exec.Cmd{Args: append([]string{file}, args...)}
	if strings.Contains(file, "/") {
		cmd.Path = file
		return cmd
	}
	path := defaultPath
	for _, pair := range env {
		if strings.HasPrefix(pair, "PATH=") {
			path = pair[len("PATH="):]
			break
		}
	}
	var failure error = exec.ErrNotFound
	for dir := range strings.SplitSeq(path, ":") {
		candidate := file
		if dir != "" {
			candidate = dir + "/" + file
		}
		at := candidate
		if cwd != "" && !filepath.IsAbs(at) {
			at = filepath.Join(cwd, at)
		}
		info, err := os.Stat(at)
		switch {
		case err == nil && !info.IsDir() && unix.Access(at, unix.X_OK) == nil:
			cmd.Path = candidate
			return cmd
		case err == nil || errors.Is(err, fs.ErrPermission):
			failure = fs.ErrPermission
		case errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR):
		default:
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) {
				err = pathErr.Err
			}
			cmd.Err = &exec.Error{Name: file, Err: err}
			return cmd
		}
	}
	cmd.Err = &exec.Error{Name: file, Err: failure}
	return cmd
}

// dupChildStdioFD duplicates a descriptor a child inherits. The duplicate
// is closed after Start; the parent's descriptor is never wrapped directly.
// It is close-on-exec from the start, so a child another goroutine starts
// meanwhile does not inherit it.
func dupChildStdioFD(fd int) (int, error) {
	return unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
}

// clearChildStdioNonblock clears O_NONBLOCK on an inherited standard
// descriptor, as libuv's child initialization effectively does.
func clearChildStdioNonblock(fd int) {
	for {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil || flags&unix.O_NONBLOCK == 0 {
			return
		}
		for {
			_, setErr := unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags&^unix.O_NONBLOCK)
			if setErr == unix.EINTR {
				continue
			}
			return
		}
	}
}

// childPipePair makes one pipe connection. The ends are a socket pair, as
// libuv's Unix pipes are: either end can read and write, even when the stdio
// flags use only one direction. The result names the ends as a pipe's for
// platforms whose implementation is directional.
func childPipePair() (readEnd *os.File, writeEnd *os.File, err error) {
	// The ends are close-on-exec before any child can be started, as Go's
	// own descriptors are: ForkLock keeps a fork of another goroutine from
	// running in between, where SOCK_CLOEXEC is not available. A child that
	// inherited an end would hold the pipe open, and its reader would never
	// see the end of the output.
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	readEnd = os.NewFile(uintptr(fds[0]), "child-pipe-read")
	writeEnd = os.NewFile(uintptr(fds[1]), "child-pipe-write")
	if readEnd == nil || writeEnd == nil {
		if readEnd != nil {
			_ = readEnd.Close()
		}
		if writeEnd != nil {
			_ = writeEnd.Close()
		}
		return nil, nil, syscall.EBADF
	}
	return readEnd, writeEnd, nil
}

// closeChildPipeEnd shuts down a socket pair before closing it. The shutdown
// makes a blocked read on the same end return even though another process can
// still hold the peer open; the close itself cannot be relied on to do so.
func closeChildPipeEnd(file *os.File) error {
	_ = unix.Shutdown(int(file.Fd()), unix.SHUT_RDWR)
	return file.Close()
}

// shutdownChildPipeWrite is the half-close SyncProcessRunner performs after
// writing input: the child sees EOF, while the parent's handle stays open
// until the process ends.
func shutdownChildPipeWrite(file *os.File) error {
	return unix.Shutdown(int(file.Fd()), unix.SHUT_WR)
}

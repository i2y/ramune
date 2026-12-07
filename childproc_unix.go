//go:build unix

package ramune

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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

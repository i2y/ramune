//go:build !unix

package ramune

import "os/exec"

// lookCommand is the command that runs file with args, file looked up as
// os/exec looks it up, in the PATH of the process (libuv's search_path for
// Windows is not ported).
func lookCommand(file string, args []string, cwd string, env []string) *exec.Cmd {
	return exec.Command(file, args...)
}

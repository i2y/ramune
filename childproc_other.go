//go:build !unix

package ramune

import (
	"os"
	"os/exec"
	"syscall"
)

// lookCommand is the command that runs file with args, file looked up as
// os/exec looks it up, in the PATH of the process (libuv's search_path for
// Windows is not ported).
func lookCommand(file string, args []string, cwd string, env []string) *exec.Cmd {
	return exec.Command(file, args...)
}

// dupChildStdioFD: numeric descriptor inheritance is Unix's; other
// platforms report the spawn preparation error instead of wrapping a
// descriptor the parent owns.
func dupChildStdioFD(fd int) (int, error) {
	return 0, syscall.EBADF
}

func clearChildStdioNonblock(fd int) {}

// childPipePair is os.Pipe where Unix socket pairs do not exist. Its ends
// are directional; the unusual directions a skipped synchronous input entry
// can produce are Unix behavior.
func childPipePair() (readEnd *os.File, writeEnd *os.File, err error) {
	return os.Pipe()
}

func closeChildPipeEnd(file *os.File) error {
	return file.Close()
}

func shutdownChildPipeWrite(file *os.File) error {
	// A plain pipe has no half-close; closing its write end is the EOF.
	return file.Close()
}

//go:build !darwin && !linux && !windows

package ramune

import (
	"os"
	"syscall"
)

// stdinDescriptor is the descriptor of the process's standard input.
func stdinDescriptor() int { return int(os.Stdin.Fd()) }

// guessHandle: the platform has no port of uv_guess_handle.
func guessHandle(fd int) int { return handleTypeUnknown }

func uvErrorCode(errno syscall.Errno) int { return -int(errno) }

// openReadFile: the platform reads the standard input with blocking reads.
func openReadFile(fd int, tty bool) (readFile, int) {
	if fd != stdinDescriptor() {
		return nil, uvErrorCode(syscall.EBADF)
	}
	return &blockingReadFile{file: os.Stdin, fd: fd, shared: true}, 0
}

func resetStdio() {}

type ttyHandle struct{ fd int }

func (t *ttyHandle) setMode(mode int) int { return uvErrorCode(syscall.ENOTSUP) }

func (t *ttyHandle) close() {}

func ttyResetMode() {}

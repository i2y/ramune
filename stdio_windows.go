//go:build windows

package ramune

import (
	"errors"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/i2y/ramune/internal/nodeconst"
)

// osHandle is the handle of a standard descriptor (uv__get_osfhandle).
func osHandle(fd int) (windows.Handle, bool) {
	switch fd {
	case 0:
		return windows.Handle(os.Stdin.Fd()), true
	case 1:
		return windows.Handle(os.Stdout.Fd()), true
	case 2:
		return windows.Handle(os.Stderr.Fd()), true
	}
	return 0, false
}

// stdinDescriptor is the descriptor of the process's standard input.
func stdinDescriptor() int { return 0 }

// guessHandle is libuv's uv_guess_handle (src/win/handle.c).
func guessHandle(fd int) int {
	h, ok := osHandle(fd)
	if !ok {
		return handleTypeUnknown
	}
	t, err := windows.GetFileType(h)
	if err != nil {
		return handleTypeUnknown
	}
	switch t {
	case windows.FILE_TYPE_CHAR:
		var mode uint32
		if windows.GetConsoleMode(h, &mode) == nil {
			return handleTypeTTY
		}
		return handleTypeFile
	case windows.FILE_TYPE_PIPE:
		return handleTypePipe
	case windows.FILE_TYPE_DISK:
		return handleTypeFile
	}
	return handleTypeUnknown
}

// uvErrorCode is libuv's uv_translate_sys_error (src/win/error.c) for a
// Windows system or Winsock error. A negative input is already a libuv error;
// a positive error the translation does not list is UV_UNKNOWN. Errors libuv
// produces itself, without a system call (EINVAL for an argument, for
// example), are uvNamedCode's, not input to this function.
func uvErrorCode(errno syscall.Errno) int {
	if errno <= 0 {
		return int(errno)
	}
	// syscall's own values for POSIX errors (its invented errnos, from
	// APPLICATION_ERROR up), which Go's packages return without a Windows
	// error behind them, translate by their names.
	switch errno {
	case syscall.EINVAL:
		return uvNamedCode("EINVAL")
	case syscall.EBADF:
		return uvNamedCode("EBADF")
	case syscall.ENOSYS:
		return uvNamedCode("ENOSYS")
	}
	if name, ok := uvWindowsErrorName(uint32(errno)); ok {
		return uvNamedCode(name)
	}
	return uvNamedCode("UNKNOWN")
}

// uvSystemCode is libuv's code for a Windows error.
func uvSystemCode(err error) int {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return uvNamedCode("UNKNOWN")
	}
	return uvErrorCode(errno)
}

// uvNamedCode is the value of libuv's error code UV_<name> on Windows.
func uvNamedCode(name string) int {
	if t := nodeconst.Current(); t != nil {
		for _, e := range t.UV {
			if e.Name == name {
				return int(e.Value)
			}
		}
	}
	return -4070 // UV_EIO
}

// openReadFile opens the file a handle reads: the standard input, which
// it reads with blocking reads. libuv's Windows handles read a pipe after
// a read of zero bytes has waited for data, and a console's input events.
func openReadFile(fd int, tty bool) (readFile, int) {
	if fd != 0 {
		return nil, uvNamedCode("EBADF")
	}
	return &blockingReadFile{file: os.Stdin, fd: 0, shared: true}, 0
}

// resetStdio is the part of Node's ResetStdio that concerns the read
// handles, which Node runs as the process exits: the console gets back its
// input mode.
func resetStdio() { ttyResetMode() }

var (
	consoleModeMu   sync.Mutex
	consoleOrigMode uint32
	consoleOrigFd   = -1
)

// ttyHandle is a console's side of a handle: its input mode, as
// uv_tty_set_mode sets it (src/win/tty.c).
type ttyHandle struct {
	fd       int
	mode     int
	origMode uint32
}

func (t *ttyHandle) setMode(mode int) int {
	if mode == t.mode {
		return 0
	}
	h, ok := osHandle(t.fd)
	if !ok {
		return uvNamedCode("EBADF")
	}
	var flags uint32
	switch mode {
	case ttyModeNormal:
		flags = windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	case ttyModeRawVT:
		flags = windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_WINDOW_INPUT
	case ttyModeRaw:
		flags = windows.ENABLE_WINDOW_INPUT
	case ttyModeIO:
		return uvErrorCode(windows.ERROR_NOT_SUPPORTED)
	default:
		return uvNamedCode("EINVAL")
	}
	if t.mode == ttyModeNormal {
		var orig uint32
		if err := windows.GetConsoleMode(h, &orig); err != nil {
			return uvErrorCode(errnoOf(err))
		}
		t.origMode = orig
		consoleModeMu.Lock()
		if consoleOrigFd == -1 {
			consoleOrigMode = orig
			consoleOrigFd = t.fd
		}
		consoleModeMu.Unlock()
	}
	if err := windows.SetConsoleMode(h, flags); err != nil {
		return uvErrorCode(errnoOf(err))
	}
	t.mode = mode
	return 0
}

func (t *ttyHandle) close() {
	consoleModeMu.Lock()
	defer consoleModeMu.Unlock()
	if t.fd == consoleOrigFd {
		if h, ok := osHandle(t.fd); ok {
			_ = windows.SetConsoleMode(h, consoleOrigMode)
		}
		consoleOrigFd = -1
	}
}

// ttyResetMode is uv_tty_reset_mode.
func ttyResetMode() {
	consoleModeMu.Lock()
	defer consoleModeMu.Unlock()
	if consoleOrigFd != -1 {
		if h, ok := osHandle(consoleOrigFd); ok {
			_ = windows.SetConsoleMode(h, consoleOrigMode)
		}
	}
}

func errnoOf(err error) syscall.Errno {
	if errno, ok := err.(syscall.Errno); ok {
		return errno
	}
	return syscall.EIO
}

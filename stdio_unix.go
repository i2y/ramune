//go:build darwin || linux

package ramune

import (
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// stdinDescriptor is the descriptor of the process's standard input:
// os.Stdin's, which tests replace. It leaves the file's blocking mode as
// it is, where (*os.File).Fd would make it blocking.
func stdinDescriptor() int {
	fd := -1
	if rc, err := os.Stdin.SyscallConn(); err == nil {
		_ = rc.Control(func(s uintptr) { fd = int(s) })
	}
	return fd
}

// guessHandle is libuv's uv_guess_handle (src/unix/tty.c).
func guessHandle(fd int) int {
	if fd < 0 {
		return handleTypeUnknown
	}
	if term.IsTerminal(fd) {
		return handleTypeTTY
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return handleTypeUnknown
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG, unix.S_IFCHR:
		return handleTypeFile
	case unix.S_IFIFO:
		return handleTypePipe
	case unix.S_IFSOCK:
	default:
		return handleTypeUnknown
	}
	sa, err := unix.Getsockname(fd)
	if err != nil {
		return handleTypeUnknown
	}
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return handleTypeUnknown
	}
	inet := false
	switch sa.(type) {
	case *unix.SockaddrInet4, *unix.SockaddrInet6:
		inet = true
	}
	if typ == unix.SOCK_DGRAM && inet {
		return handleTypeUDP
	}
	if typ == unix.SOCK_STREAM {
		if inet {
			return handleTypeTCP
		}
		if _, ok := sa.(*unix.SockaddrUnix); ok {
			return handleTypePipe
		}
	}
	return handleTypeUnknown
}

// uvErrorCode is libuv's code for errno: UV__ERR, the negated errno.
func uvErrorCode(errno syscall.Errno) int { return -int(errno) }

// openReadFile opens the file a handle reads: fd's terminal for tty, as
// uv_tty_init opens it, and otherwise a pipe or socket, as uv_pipe_open
// and uv_tcp_open do. It returns libuv's error code when it fails.
func openReadFile(fd int, tty bool) (readFile, int) {
	flags, err := fcntlGetfl(fd)
	if err != nil {
		return nil, uvErrorCode(errnoOf(err))
	}
	if tty {
		return openTerminal(fd, flags)
	}
	// libuv puts the descriptor in non-blocking mode and waits for it to be
	// readable. The mode belongs to the file description fd shares with
	// its copies, in this process and in others, until the last handle
	// closes or the process exits (resetStdio).
	if err := acquireNonblock(fd); err != nil {
		return nil, uvErrorCode(errnoOf(err))
	}
	dup, err := dupCloexec(fd)
	if err != nil {
		releaseNonblock(fd)
		return nil, uvErrorCode(errnoOf(err))
	}
	file := os.NewFile(uintptr(dup), "fd")
	if f := pollable(file, dup); f != nil {
		f.shared = true
		f.release = func() { releaseNonblock(fd) }
		return f, 0
	}
	_ = file.Close()
	releaseNonblock(fd)
	return blockingDup(fd)
}

// openTerminal opens fd's terminal as uv_tty_init does: a new file
// description of the terminal, which it can put in non-blocking mode
// without changing the mode of the processes that share fd ("node | cat"
// shares the terminal's description with cat). A pseudoterminal's master
// side cannot be reopened, and a terminal the poller does not take gets
// blocking reads.
//
// Ramune: libuv puts the new description in fd's place (dup2); the handle
// keeps it to itself here, so fd stays as it was for the process's other
// readers, in Go and in child processes.
func openTerminal(fd, flags int) (readFile, int) {
	if ttyIsSlave(fd) {
		if name, ok := ttyName(fd); ok {
			newfd, err := openCloexec(name, flags&unix.O_ACCMODE|unix.O_NOCTTY)
			if err == nil {
				if err := unix.SetNonblock(newfd, true); err != nil {
					_ = unix.Close(newfd)
					return nil, uvErrorCode(errnoOf(err))
				}
				file := os.NewFile(uintptr(newfd), name)
				if f := pollable(file, newfd); f != nil {
					return f, 0
				}
				// The description is the handle's own: its reads block.
				_ = unix.SetNonblock(newfd, false)
				return &blockingReadFile{file: file, fd: newfd}, 0
			}
		}
	}
	return blockingDup(fd)
}

// blockingDup is a file that reads a copy of fd with blocking reads.
func blockingDup(fd int) (readFile, int) {
	dup, err := dupCloexec(fd)
	if err != nil {
		return nil, uvErrorCode(errnoOf(err))
	}
	return &blockingReadFile{file: os.NewFile(uintptr(dup), "fd"), fd: dup}, 0
}

// pollable returns a pollReadFile of file, whose descriptor fd is in
// non-blocking mode, if the runtime's poller takes it, and nil otherwise.
func pollable(file *os.File, fd int) *pollReadFile {
	if file.SetReadDeadline(time.Time{}) != nil {
		return nil
	}
	rc, err := file.SyscallConn()
	if err != nil {
		return nil
	}
	return &pollReadFile{file: file, rc: rc, fd: fd}
}

// pollReadFile reads a descriptor in non-blocking mode, waiting on the
// runtime's poller (epoll, kqueue) until it is readable, as libuv's
// handles wait on the event loop's. It reads only while the handle wants
// a chunk.
type pollReadFile struct {
	file *os.File
	rc   syscall.RawConn
	fd   int
	// shared: the file description is fd's, whose blocking mode others
	// can change (libuv's uv_spawn puts a child's standard input back in
	// blocking mode), so a read waits for poll(2) to find it readable.
	shared  bool
	release func()
}

func (f *pollReadFile) read(buf []byte, mu *sync.Mutex, want func() bool) (n int, err error, did bool) {
	werr := f.rc.Read(func(s uintptr) bool {
		mu.Lock()
		defer mu.Unlock()
		if !want() {
			return true
		}
		if f.shared && !readable(int(s)) {
			return false
		}
		for {
			n, err = unix.Read(int(s), buf)
			if err != unix.EINTR {
				break
			}
		}
		if err == unix.EAGAIN {
			n, err = 0, nil
			return false
		}
		did = true
		return true
	})
	if !did {
		return 0, werr, false
	}
	switch {
	case err != nil:
		n = 0
	case n == 0:
		err = io.EOF
	}
	return n, err, true
}

// readable reports whether poll(2) finds fd readable, at its end, or
// failing, so that a read of it does not block.
func readable(fd int) bool {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		n, err := unix.Poll(fds, 0)
		if err != unix.EINTR {
			return err != nil || n > 0
		}
	}
}

func (f *pollReadFile) desc() int { return f.fd }

func (f *pollReadFile) close() {
	_ = f.file.Close()
	if f.release != nil {
		f.release()
	}
}

// nonblockFds are the descriptors whose file descriptions the handles put
// in non-blocking mode: the number of handles on each, and whether its
// description was in blocking mode before the first. The last handle's
// close gives it back its mode, and so does resetStdio.
var nonblockFds = struct {
	sync.Mutex
	m map[int]*nonblockUse
}{m: map[int]*nonblockUse{}}

type nonblockUse struct {
	handles int
	set     bool // the description was in blocking mode
}

func acquireNonblock(fd int) error {
	nonblockFds.Lock()
	defer nonblockFds.Unlock()
	u := nonblockFds.m[fd]
	if u == nil {
		flags, err := fcntlGetfl(fd)
		if err != nil {
			return err
		}
		u = &nonblockUse{}
		if flags&unix.O_NONBLOCK == 0 {
			if err := fcntlSetfl(fd, flags|unix.O_NONBLOCK); err != nil {
				return err
			}
			u.set = true
		}
		nonblockFds.m[fd] = u
	}
	u.handles++
	return nil
}

func releaseNonblock(fd int) {
	nonblockFds.Lock()
	defer nonblockFds.Unlock()
	u := nonblockFds.m[fd]
	if u == nil {
		return
	}
	if u.handles--; u.handles > 0 {
		return
	}
	delete(nonblockFds.m, fd)
	if u.set {
		clearNonblock(fd)
	}
}

func clearNonblock(fd int) {
	if flags, err := fcntlGetfl(fd); err == nil && flags&unix.O_NONBLOCK != 0 {
		_ = fcntlSetfl(fd, flags&^unix.O_NONBLOCK)
	}
}

// resetStdio is the part of Node's ResetStdio that concerns the read
// handles, which Node runs as the process exits: the terminal gets back
// its mode (uv_tty_reset_mode), and the descriptions the handles put in
// non-blocking mode their blocking mode. The handles must not read after
// it (closeReadHandlesLocked).
func resetStdio() {
	ttyResetMode()
	nonblockFds.Lock()
	defer nonblockFds.Unlock()
	for fd, u := range nonblockFds.m {
		if u.set {
			clearNonblock(fd)
			u.set = false
		}
	}
}

// The terminal modes libuv saves: the attributes of the first terminal
// whose mode a handle changed, which uv_tty_reset_mode restores
// (orig_termios and orig_termios_fd in src/unix/tty.c).
var (
	origTermiosMu sync.Mutex
	origTermios   unix.Termios
	origTermiosFd = -1
)

// ttyHandle is a terminal's side of a handle, a uv_tty_t's mode.
type ttyHandle struct {
	fd          int
	mode        int
	origTermios unix.Termios
}

// setMode is uv_tty_set_mode: 0, or libuv's error code.
func (t *ttyHandle) setMode(mode int) int {
	if mode == ttyModeRawVT {
		// There is only a single raw TTY mode on UNIX.
		mode = ttyModeRaw
	}
	if mode != ttyModeNormal && mode != ttyModeRaw && mode != ttyModeIO {
		return uvErrorCode(syscall.EINVAL)
	}
	if t.mode == mode {
		return 0
	}
	origTermiosMu.Lock()
	defer origTermiosMu.Unlock()
	if t.mode == ttyModeNormal {
		attrs, err := tcgetattr(t.fd)
		if err != nil {
			return uvErrorCode(errnoOf(err))
		}
		t.origTermios = *attrs
		// This is used for uv_tty_reset_mode().
		if origTermiosFd == -1 {
			origTermios = *attrs
			origTermiosFd = t.fd
		}
	}
	tmp := t.origTermios
	switch mode {
	case ttyModeRaw:
		tmp.Iflag &^= unix.BRKINT | unix.ICRNL | unix.INPCK | unix.ISTRIP | unix.IXON
		tmp.Oflag |= unix.ONLCR
		tmp.Cflag |= unix.CS8
		tmp.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN | unix.ISIG
		tmp.Cc[unix.VMIN] = 1
		tmp.Cc[unix.VTIME] = 0
	case ttyModeIO:
		cfmakeraw(&tmp)
	}
	// Apply changes after draining.
	if err := tcsetattr(t.fd, ioctlSetTermiosDrain, &tmp); err != nil {
		return uvErrorCode(errnoOf(err))
	}
	t.mode = mode
	return 0
}

// close is uv__tty_close's part for the mode: the terminal whose
// attributes uv_tty_reset_mode would restore gets them back.
func (t *ttyHandle) close() {
	origTermiosMu.Lock()
	defer origTermiosMu.Unlock()
	if t.fd == origTermiosFd {
		_ = tcsetattr(t.fd, ioctlSetTermiosNow, &origTermios)
		origTermiosFd = -1
	}
}

// ttyResetMode is uv_tty_reset_mode: the terminal whose mode a handle
// changed first gets its attributes back.
func ttyResetMode() {
	origTermiosMu.Lock()
	defer origTermiosMu.Unlock()
	if origTermiosFd != -1 {
		_ = tcsetattr(origTermiosFd, ioctlSetTermiosNow, &origTermios)
	}
}

func tcgetattr(fd int) (*unix.Termios, error) {
	for {
		attrs, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
		if err != unix.EINTR {
			return attrs, err
		}
	}
}

// tcsetattr is uv__tcsetattr: tcsetattr(3), retried on EINTR.
func tcsetattr(fd int, req uint, attrs *unix.Termios) error {
	for {
		err := unix.IoctlSetTermios(fd, req, attrs)
		if err != unix.EINTR {
			return err
		}
	}
}

func fcntlGetfl(fd int) (int, error) {
	for {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != unix.EINTR {
			return flags, err
		}
	}
}

func fcntlSetfl(fd, flags int) error {
	for {
		_, err := unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags)
		if err != unix.EINTR {
			return err
		}
	}
}

func dupCloexec(fd int) (int, error) {
	for {
		dup, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
		if err != unix.EINTR {
			return dup, err
		}
	}
}

func openCloexec(path string, flags int) (int, error) {
	for {
		fd, err := unix.Open(path, flags|unix.O_CLOEXEC, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// isTTYDevice reports whether path is the character device fd refers to,
// as ttyname(3) checks the name it finds.
func isTTYDevice(path string, fd int) bool {
	var st, pst unix.Stat_t
	if unix.Fstat(fd, &st) != nil || unix.Stat(path, &pst) != nil {
		return false
	}
	return pst.Mode&unix.S_IFMT == unix.S_IFCHR && pst.Rdev == st.Rdev
}

func errnoOf(err error) syscall.Errno {
	if errno, ok := err.(syscall.Errno); ok {
		return errno
	}
	return syscall.EIO
}

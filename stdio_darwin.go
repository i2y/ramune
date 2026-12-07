package ramune

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// The termios requests: tcgetattr, and tcsetattr with TCSANOW and TCSADRAIN.
const (
	ioctlGetTermios      = unix.TIOCGETA
	ioctlSetTermiosNow   = unix.TIOCSETA
	ioctlSetTermiosDrain = unix.TIOCSETAW
)

// cfmakeraw is macOS's cfmakeraw(3), which libuv's UV_TTY_MODE_IO uses
// (uv__tty_make_raw): FreeBSD's, from which macOS's libc comes.
func cfmakeraw(t *unix.Termios) {
	t.Iflag &^= unix.IMAXBEL | unix.IXOFF | unix.INPCK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON | unix.IGNPAR
	t.Iflag |= unix.IGNBRK
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHOE | unix.ECHOK | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN | unix.NOFLSH | unix.TOSTOP | unix.PENDIN
	t.Cflag &^= unix.CSIZE | unix.PARENB
	t.Cflag |= unix.CS8 | unix.CREAD
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
}

// ttyIsSlave is libuv's uv__tty_is_slave: a pseudoterminal's master side
// has a slave's name (TIOCPTYGNAME), and other terminals do not.
func ttyIsSlave(fd int) bool {
	var name [256]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0])))
	return errno != 0
}

// ttyName is ttyname(3): the path of the terminal fd refers to, which
// macOS gives for a descriptor (F_GETPATH).
func ttyName(fd int) (string, bool) {
	var buf [unix.PathMax]byte
	_, _, errno := unix.Syscall(unix.SYS_FCNTL, uintptr(fd), uintptr(unix.F_GETPATH), uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", false
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	path := string(buf[:n])
	return path, path != "" && isTTYDevice(path, fd)
}

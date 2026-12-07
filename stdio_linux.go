package ramune

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// The termios requests: tcgetattr, and tcsetattr with TCSANOW and TCSADRAIN.
const (
	ioctlGetTermios      = unix.TCGETS
	ioctlSetTermiosNow   = unix.TCSETS
	ioctlSetTermiosDrain = unix.TCSETSW
)

// cfmakeraw is glibc's cfmakeraw(3), which libuv's UV_TTY_MODE_IO uses
// (uv__tty_make_raw).
func cfmakeraw(t *unix.Termios) {
	t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	t.Oflag &^= unix.OPOST
	t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	t.Cflag &^= unix.CSIZE | unix.PARENB
	t.Cflag |= unix.CS8
	t.Cc[unix.VMIN] = 1
	t.Cc[unix.VTIME] = 0
}

// ttyIsSlave is libuv's uv__tty_is_slave: a pseudoterminal's master side
// has a slave's number (TIOCGPTN), and other terminals do not.
func ttyIsSlave(fd int) bool {
	_, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	return err != nil
}

// ttyName is ttyname(3) as glibc finds the name: the link of
// /proc/self/fd, checked against the device.
func ttyName(fd int) (string, bool) {
	buf := make([]byte, unix.PathMax)
	n, err := unix.Readlink("/proc/self/fd/"+strconv.Itoa(fd), buf)
	if err != nil || n <= 0 || buf[0] != '/' {
		return "", false
	}
	path := string(buf[:n])
	return path, isTTYDevice(path, fd)
}

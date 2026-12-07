package ramune_test

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

const getTermiosReq = unix.TIOCGETA

// openPTY opens a pseudoterminal: its master side, and its slave side and
// that side's name.
func openPTY(t *testing.T) (master, slave *os.File, name string) {
	t.Helper()
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudoterminals: %v", err)
	}
	ioctl := func(req uint, arg unsafe.Pointer) {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(m), uintptr(req), uintptr(arg)); errno != 0 {
			unix.Close(m)
			t.Fatalf("ioctl %#x: %v", req, errno)
		}
	}
	ioctl(unix.TIOCPTYGRANT, nil)
	ioctl(unix.TIOCPTYUNLK, nil)
	var buf [128]byte
	ioctl(unix.TIOCPTYGNAME, unsafe.Pointer(&buf[0]))
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	name = string(buf[:n])
	s, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		unix.Close(m)
		t.Fatalf("open %s: %v", name, err)
	}
	return os.NewFile(uintptr(m), "/dev/ptmx"), os.NewFile(uintptr(s), name), name
}

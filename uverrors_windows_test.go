//go:build windows

package ramune

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// Real Windows system errors reach the translation table: opening a missing
// file is ERROR_FILE_NOT_FOUND or ERROR_PATH_NOT_FOUND, a refused TCP
// connection is WSAECONNREFUSED, and a missing program is ENOENT.
func TestWindowsSystemErrorTranslation(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "file")
	if _, err := os.Open(missing); err == nil {
		t.Fatal("open of a missing file succeeded")
	} else if got, want := uvErrorOf(err), uvErrorNumber("ENOENT"); got != want {
		t.Errorf("open error: got %d, want %d (ENOENT)", got, want)
	}

	conn, err := net.Dial("tcp", "127.0.0.1:1")
	if err == nil {
		conn.Close()
		t.Fatal("connect to 127.0.0.1:1 succeeded")
	} else if got, want := uvErrorOf(err), uvErrorNumber("ECONNREFUSED"); got != want {
		t.Errorf("connect error: got %d, want %d (ECONNREFUSED)", got, want)
	}

	err = exec.Command("ramune-definitely-missing-program").Start()
	if err == nil {
		t.Fatal("spawn of a missing program succeeded")
	} else if got, want := childStartErrno(err), uvErrorNumber("ENOENT"); got != want {
		t.Errorf("spawn error: got %d, want %d (ENOENT)", got, want)
	}
}

// syscall's invented errnos for POSIX errors, which Go's packages return
// with no Windows error behind them, translate by their names rather than
// as unknown Windows errors.
func TestWindowsInventedErrnos(t *testing.T) {
	for _, c := range []struct {
		errno syscall.Errno
		name  string
	}{
		{syscall.EINVAL, "EINVAL"},
		{syscall.EBADF, "EBADF"},
		{syscall.ENOSYS, "ENOSYS"},
	} {
		if got, want := uvErrorCode(c.errno), uvErrorNumber(c.name); got != want {
			t.Errorf("uvErrorCode(%v): got %d, want %d (%s)", c.errno, got, want, c.name)
		}
	}
}

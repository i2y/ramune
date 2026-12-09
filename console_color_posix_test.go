//go:build darwin || linux

package ramune

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// withConsoleStdout points descriptor 1 at f while fn runs. The console's
// output writer is independent; only the terminal fact comes from fd 1.
func withConsoleStdout(t *testing.T, f *os.File, fn func()) {
	t.Helper()
	old, err := unix.Dup(1)
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		_ = unix.Dup2(old, 1)
		_ = unix.Close(old)
	}
	if err := unix.Dup2(int(f.Fd()), 1); err != nil {
		restore()
		t.Fatal(err)
	}
	defer restore()
	fn()
}

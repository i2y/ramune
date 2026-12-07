//go:build darwin

package nodeos

import (
	"os"

	"golang.org/x/sys/unix"
)

// Priority is uv_os_getpriority. Darwin's getpriority(2) already returns the
// nice value, unlike Linux's raw system call.
func Priority(pid int) (int, error) {
	if pid == 0 {
		pid = os.Getpid()
	}
	return unix.Getpriority(unix.PRIO_PROCESS, pid)
}

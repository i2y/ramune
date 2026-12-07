//go:build !unix && !windows

package ramune

import (
	"os"
	"syscall"
)

func debugProcessSignal(int) error { return syscall.ENOSYS }

func execveProcess(string, []string, []string) error { return syscall.ENOSYS }

func abortProcess() { os.Exit(134) }

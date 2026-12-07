//go:build unix

package ramune

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func debugProcessSignal(pid int) error { return syscall.Kill(pid, syscall.SIGUSR1) }

// execveProcess is Execve's persist_standard_streams dance: descriptors 0,
// 1 and 2 are made inheritable, and their flags are restored when execve
// fails (when it succeeds the process has become the executable).
func execveProcess(path string, argv, env []string) error {
	type savedFD struct{ fd, flags int }
	var saved []savedFD
	for fd := 0; fd < 3; fd++ {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil {
			continue
		}
		saved = append(saved, savedFD{fd, flags})
		_, _ = unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags&^unix.FD_CLOEXEC)
	}
	err := syscall.Exec(path, argv, env)
	for _, fd := range saved {
		_, _ = unix.FcntlInt(uintptr(fd.fd), unix.F_SETFD, fd.flags)
	}
	return err
}

func abortProcess() { dieBySignal(int(syscall.SIGABRT)) }

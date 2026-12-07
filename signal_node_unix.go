//go:build darwin || linux

package ramune

import (
	"errors"
	"os"
	"syscall"
)

// signalStartError is the error of libuv's sigaction(2) for a signal it
// cannot install its handler for (uv__signal_register_handler): one out of
// range, SIGKILL, SIGSTOP, and on Linux the two that glibc keeps for itself.
func signalStartError(signum int) int {
	if signum <= 0 || signum >= signalCount || signum == int(syscall.SIGKILL) ||
		signum == int(syscall.SIGSTOP) || libcSignal(signum) {
		return uvErrorCode(syscall.EINVAL)
	}
	return 0
}

// notifySignal is the signal os/signal reports a watch of signum with.
func notifySignal(signum int) os.Signal { return syscall.Signal(signum) }

// uvKill is uv_kill: kill(2), 0 or libuv's error.
func uvKill(pid, sig int) int {
	if err := syscall.Kill(pid, syscall.Signal(sig)); err != nil {
		if errno, ok := err.(syscall.Errno); ok {
			return uvErrorCode(errno)
		}
		return uvErrorCode(syscall.EINVAL)
	}
	return 0
}

// signalReachesSelf reports whether kill(pid, sig) signals this process: its
// own pid, its process group (0), or the group it leads (-pid). kill(-1, sig)
// signals every other process on Linux and macOS.
func signalReachesSelf(pid int) bool {
	own := os.Getpid()
	switch pid {
	case own, 0:
		return true
	case -own:
		return syscall.Getpgrp() == own
	}
	return false
}

// signalExitSignals are the signals armSignalExit ends the process on: SIGINT
// and SIGTERM (Node's SignalExit), and those whose default action ends a
// process but that Go's runtime ignores (SIGUSR2, SIGALRM, SIGVTALRM,
// SIGXCPU, and the platform's own) or turns into a crash report (SIGQUIT).
// SIGHUP already ends a Go program by the signal. SIGUSR1 starts Node's
// inspector, which Ramune does not have, and a Go program ignores it.
func signalExitSignals() []int {
	return append([]int{int(syscall.SIGINT), int(syscall.SIGTERM), int(syscall.SIGQUIT),
		int(syscall.SIGUSR2), int(syscall.SIGALRM), int(syscall.SIGVTALRM), int(syscall.SIGXCPU)},
		platformExitSignals...)
}

// signalChild is uv_process_kill on a child: kill(2) on its pid, which
// os.Process sends without reaching another process that took the pid of
// a child it reaped.
func signalChild(p *os.Process, sig int) int {
	err := p.Signal(syscall.Signal(sig))
	if err == nil {
		return 0
	}
	if errors.Is(err, os.ErrProcessDone) {
		return uvErrorCode(syscall.ESRCH)
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uvErrorCode(errno)
	}
	return uvErrorCode(syscall.EINVAL)
}

// childExit is the exit of a child as libuv's uv__wait_children reports it:
// its exit code, or 0 and the signal that ended it.
func childExit(state *os.ProcessState, killSignal int) (code, signal int) {
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 0, int(status.Signal())
	}
	return state.ExitCode(), 0
}

// signoNames are the names of Node's signo_string (src/api/utils.cc), in its
// order: a number two names share has the first.
var signoNames = signalNameTable(
	[]signalName{
		{"SIGHUP", syscall.SIGHUP}, {"SIGINT", syscall.SIGINT}, {"SIGQUIT", syscall.SIGQUIT},
		{"SIGILL", syscall.SIGILL}, {"SIGTRAP", syscall.SIGTRAP}, {"SIGABRT", syscall.SIGABRT},
		{"SIGIOT", syscall.SIGIOT}, {"SIGBUS", syscall.SIGBUS}, {"SIGFPE", syscall.SIGFPE},
		{"SIGKILL", syscall.SIGKILL}, {"SIGUSR1", syscall.SIGUSR1}, {"SIGSEGV", syscall.SIGSEGV},
		{"SIGUSR2", syscall.SIGUSR2}, {"SIGPIPE", syscall.SIGPIPE}, {"SIGALRM", syscall.SIGALRM},
		{"SIGTERM", syscall.SIGTERM}, {"SIGCHLD", syscall.SIGCHLD},
	},
	platformSignoNamesAfterChild,
	[]signalName{
		{"SIGCONT", syscall.SIGCONT}, {"SIGSTOP", syscall.SIGSTOP}, {"SIGTSTP", syscall.SIGTSTP},
		{"SIGTTIN", syscall.SIGTTIN}, {"SIGTTOU", syscall.SIGTTOU}, {"SIGURG", syscall.SIGURG},
		{"SIGXCPU", syscall.SIGXCPU}, {"SIGXFSZ", syscall.SIGXFSZ}, {"SIGVTALRM", syscall.SIGVTALRM},
		{"SIGPROF", syscall.SIGPROF}, {"SIGWINCH", syscall.SIGWINCH}, {"SIGIO", syscall.SIGIO},
	},
	platformSignoNamesAfterIO,
	[]signalName{{"SIGSYS", syscall.SIGSYS}},
)

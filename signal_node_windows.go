package ramune

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// signalStartError: libuv's Windows signal handles take every signal below
// its NSIG, SIGWINCH + 1 (uv__signal_start), and report the ones it emulates.
func signalStartError(signum int) int {
	if signum <= 0 || signum >= 29 {
		return uvErrorCode(syscall.EINVAL)
	}
	return 0
}

// notifySignal is the signal os/signal reports a watch of signum with. libuv
// reports a console's Ctrl+C as SIGINT and its closing as SIGHUP; Go's
// runtime reports the first as os.Interrupt and the second as SIGTERM. Go
// reports Ctrl+Break as os.Interrupt too, where libuv reports SIGBREAK, and
// libuv's SIGWINCH comes from its console reads, which Ramune does not
// have: a handle of SIGBREAK or SIGWINCH gets no signals.
func notifySignal(signum int) os.Signal {
	switch signum {
	case 2: // SIGINT
		return os.Interrupt
	case 1: // SIGHUP
		return syscall.SIGTERM
	}
	return nil
}

// stillActive is STILL_ACTIVE, the exit code of a process that runs.
const stillActive = 259

// uvKill is libuv's Windows uv_kill: pid 0 is the process itself.
func uvKill(pid, sig int) int {
	var process windows.Handle
	if pid == 0 {
		process = windows.CurrentProcess()
	} else {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			if err == windows.ERROR_INVALID_PARAMETER {
				return uvNamedCode("ESRCH")
			}
			return uvSystemCode(err)
		}
		defer windows.CloseHandle(h)
		process = h
	}
	return uvKillProcess(process, sig)
}

// uvKillProcess is uv__kill: SIGQUIT, SIGTERM, SIGKILL and SIGINT terminate
// the process with exit code 1, 0 tells whether it runs, and the other
// signals are not supported. (libuv also writes a dump of a process it
// sends SIGQUIT when Windows Error Reporting keeps local dumps; Ramune does
// not.)
func uvKillProcess(process windows.Handle, sig int) int {
	if sig < 0 || sig >= 29 {
		return uvErrorCode(syscall.EINVAL)
	}
	switch sig {
	case 3, 15, 9, 2:
		err := windows.TerminateProcess(process, 1)
		if err == nil {
			return 0
		}
		// A process that exited before TerminateProcess was called fails
		// it with ERROR_ACCESS_DENIED.
		if err == windows.ERROR_ACCESS_DENIED {
			var status uint32
			if windows.GetExitCodeProcess(process, &status) == nil && status != stillActive {
				return uvNamedCode("ESRCH")
			}
			if event, _ := windows.WaitForSingleObject(process, 0); event == windows.WAIT_OBJECT_0 {
				return uvNamedCode("ESRCH")
			}
		}
		return uvSystemCode(err)
	case 0:
		var status uint32
		if err := windows.GetExitCodeProcess(process, &status); err != nil {
			return uvSystemCode(err)
		}
		if status != stillActive {
			return uvNamedCode("ESRCH")
		}
		event, err := windows.WaitForSingleObject(process, 0)
		switch {
		case event == windows.WAIT_OBJECT_0:
			return uvNamedCode("ESRCH")
		case event == windows.WAIT_FAILED:
			return uvSystemCode(err)
		case event == uint32(windows.WAIT_TIMEOUT):
			return 0
		}
		return uvNamedCode("UNKNOWN")
	}
	return uvNamedCode("ENOSYS")
}

// uvSystemCode is libuv's code for a Windows error (uv_translate_sys_error).
func uvSystemCode(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uvErrorCode(errno)
	}
	return uvNamedCode("UNKNOWN")
}

// signalReachesSelf: uv_kill(0, sig) is the process itself.
func signalReachesSelf(pid int) bool { return pid == 0 || pid == os.Getpid() }

// signalExitSignals: Node's SignalExit is POSIX's. A console's Ctrl+C ends a
// process none of whose scripts watch SIGINT, as Go's runtime and libuv
// leave it to the next console handler, Windows's default.
func signalExitSignals() []int { return nil }

// dieBySignal is not reached: nothing arms SignalExit on Windows.
func dieBySignal(signum int) { os.Exit(128 + signum) }

// signalChild is uv_process_kill on a child: uv__kill on its handle, which
// os.Process holds. TerminateProcess ends the process with exit code 1, as
// os.Process.Kill does.
func signalChild(p *os.Process, sig int) int {
	if sig < 0 || sig >= 29 {
		return uvErrorCode(syscall.EINVAL)
	}
	switch sig {
	case 3, 15, 9, 2:
		if err := p.Kill(); err != nil {
			if errors.Is(err, os.ErrProcessDone) {
				return uvNamedCode("ESRCH")
			}
			return uvSystemCode(err)
		}
		return 0
	case 0:
		// Whether the process runs: os.Process keeps its handle to itself,
		// and one opened by the pid of a child not yet waited for is the
		// child's.
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, uint32(p.Pid))
		if err != nil {
			return uvNamedCode("ESRCH")
		}
		defer windows.CloseHandle(h)
		return uvKillProcess(h, 0)
	}
	return uvNamedCode("ENOSYS")
}

// childExit is a Windows child's exit as libuv reports it: its exit code,
// and the signal of the last kill that succeeded.
func childExit(state *os.ProcessState, killSignal int) (code, signal int) {
	return state.ExitCode(), killSignal
}

// signoNames are signo_string's names of the Windows signals: the C
// library's and those libuv defines (include/uv/win.h).
var signoNames = signalNameTable([]signalName{
	{"SIGHUP", 1}, {"SIGINT", 2}, {"SIGQUIT", 3}, {"SIGILL", 4}, {"SIGABRT", 22},
	{"SIGFPE", 8}, {"SIGKILL", 9}, {"SIGSEGV", 11}, {"SIGTERM", 15}, {"SIGBREAK", 21},
	{"SIGWINCH", 28},
})

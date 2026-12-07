package ramune

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

// libcSignal reports whether glibc keeps signum for itself (SIGCANCEL and
// SIGSETXID, 32 and 33), which its sigaction refuses.
func libcSignal(signum int) bool { return signum == 32 || signum == 33 }

// The signals whose default action ends a Linux process besides the
// portable ones: SIGIO (SIGPOLL) and SIGPWR.
var platformExitSignals = []int{int(syscall.SIGIO), int(syscall.SIGPWR)}

// The names signo_string has on Linux only after SIGIO: SIGPOLL (SIGIO's
// number, so SIGIO's name) and SIGPWR. (SIGSTKFLT, after SIGCHLD, is in
// platformSignoNamesAfterChild where the architecture has it.)
var platformSignoNamesAfterIO = []signalName{{"SIGPOLL", syscall.SIGPOLL}, {"SIGPWR", syscall.SIGPWR}}

// dieBySignal ends the process by signum, as raise(3) does with the signal's
// default action: rt_sigaction(signum, SIG_DFL), then the signal to this
// thread, which ends the process before tgkill returns. Go's runtime keeps
// its own handler otherwise.
func dieBySignal(signum int) {
	runtime.LockOSThread()
	setSignalDefault(signum)
	// The kernel's sigset_t, an array of unsigned longs, with signum.
	const wordBits = uint(unsafe.Sizeof(uint(0)) * 8)
	var set [kernelSigsetBytes / unsafe.Sizeof(uint(0))]uint
	set[uint(signum-1)/wordBits] |= 1 << (uint(signum-1) % wordBits)
	syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, sigUnblock, uintptr(unsafe.Pointer(&set)), 0, kernelSigsetBytes, 0, 0)
	_ = syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), syscall.Signal(signum))
	// As Go's runtime does when a signal it raises to die does not end the
	// process, exit.
	os.Exit(128 + signum)
}

// setSignalDefault gives signum its default action with rt_sigaction itself:
// Go's runtime does not uninstall a handler it installed at startup
// (signal.Reset only stops notifying).
func setSignalDefault(signum int) {
	// The kernel's struct sigaction, zeroed: SIG_DFL, no flags, an empty
	// mask. 32 bytes hold it on every architecture.
	var action [4]uint64
	syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(signum), uintptr(unsafe.Pointer(&action)), 0, kernelSigsetBytes, 0, 0)
}

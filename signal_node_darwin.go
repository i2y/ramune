package ramune

import (
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// signalCount is macOS's NSIG: signals are 1 to 31.
const signalCount = 32

func libcSignal(int) bool { return false }

var platformExitSignals []int

// The names signo_string has on macOS only: SIGINFO after SIGIO. It names
// no SIGEMT.
var (
	platformSignoNamesAfterChild []signalName
	platformSignoNamesAfterIO    = []signalName{{"SIGINFO", syscall.SIGINFO}}
)

// The C library's signal functions, for dieBySignal: Go's packages have no
// way to give a signal its default action back.
var libcSignals struct {
	once                          sync.Once
	signal, pthreadSigmask, raise uintptr
}

func loadLibcSignals() {
	libcSignals.once.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		libcSignals.signal, _ = purego.Dlsym(lib, "signal")
		libcSignals.pthreadSigmask, _ = purego.Dlsym(lib, "pthread_sigmask")
		libcSignals.raise, _ = purego.Dlsym(lib, "raise")
	})
}

// dieBySignal ends the process by signum, as raise(3) does with the signal's
// default action: signal(signum, SIG_DFL), then the signal to this thread
// (raise), which ends the process before raise returns. Go's runtime keeps
// its own handler otherwise.
func dieBySignal(signum int) {
	runtime.LockOSThread()
	loadLibcSignals()
	if libcSignals.signal != 0 && libcSignals.pthreadSigmask != 0 && libcSignals.raise != 0 {
		purego.SyscallN(libcSignals.signal, uintptr(signum), 0) // SIG_DFL
		set := new(uint32)
		*set = 1 << uint(signum-1)
		const sigUnblock = 2
		purego.SyscallN(libcSignals.pthreadSigmask, sigUnblock, uintptr(unsafe.Pointer(set)), 0)
		runtime.KeepAlive(set)
		purego.SyscallN(libcSignals.raise, uintptr(signum))
	}
	// As Go's runtime does when a signal it raises to die does not end the
	// process, exit.
	os.Exit(128 + signum)
}

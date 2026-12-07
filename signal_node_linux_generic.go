//go:build linux && !mips && !mipsle && !mips64 && !mips64le

package ramune

import "syscall"

// The kernel's signals are 1 to 64 (_NSIG), in a sigset_t of 8 bytes.
const (
	signalCount       = 65
	kernelSigsetBytes = 8
	sigUnblock        = 1 // SIG_UNBLOCK
)

// signo_string's name after SIGCHLD.
var platformSignoNamesAfterChild = []signalName{{"SIGSTKFLT", syscall.SIGSTKFLT}}

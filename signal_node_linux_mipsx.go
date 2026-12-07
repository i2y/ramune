//go:build linux && (mips || mipsle || mips64 || mips64le)

package ramune

// MIPS's kernel signals are 1 to 128 (_NSIG), in a sigset_t of 16 bytes, and
// its SIG_UNBLOCK is 2.
const (
	signalCount       = 129
	kernelSigsetBytes = 16
	sigUnblock        = 2 // SIG_UNBLOCK
)

// MIPS has no SIGSTKFLT.
var platformSignoNamesAfterChild []signalName

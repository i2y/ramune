//go:build darwin

package nodeos

import (
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

func rusageThreadWho() int { return unix.RUSAGE_SELF }

// macOS's ru_maxrss is in bytes; libuv normalizes it to kilobytes.
const maxRSSDivider = 1024

type threadBasicInfo struct {
	UserSeconds, UserMicroseconds     int32
	SystemSeconds, SystemMicroseconds int32
	CPUUsage, Policy                  int32
	RunState, Flags                   int32
	SuspendCount, SleepTime           int32
}

// rusageThreadInfo is uv_getrusage_thread on macOS: THREAD_BASIC_INFO of the
// current thread, with every other field zero. It reports the locked engine
// thread for JavaScriptCore; on Ekuma it reports whichever Go thread runs the
// call.
func rusageThreadInfo() (Rusage, bool) {
	loadMach()
	thread, _, _ := purego.SyscallN(mach.threadSelf)
	var info threadBasicInfo
	count := uint32(unsafe.Sizeof(info) / 4)
	kr, _, _ := purego.SyscallN(mach.threadInfo, thread, 3, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&count)))
	purego.SyscallN(mach.portDeallocate, machTaskSelf(), thread)
	if kr != 0 {
		return Rusage{}, true
	}
	return Rusage{UtimeSec: int64(info.UserSeconds), UtimeUsec: int64(info.UserMicroseconds), StimeSec: int64(info.SystemSeconds), StimeUsec: int64(info.SystemMicroseconds)}, true
}

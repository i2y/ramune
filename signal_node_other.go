//go:build !darwin && !linux && !windows

package ramune

import (
	"os"
	"syscall"
)

// The platform's signals are not supported: handles start with ENOSYS, and
// kill fails with it.
func signalStartError(int) int { return uvErrorCode(syscall.ENOSYS) }

func notifySignal(int) os.Signal { return nil }

func uvKill(int, int) int { return uvErrorCode(syscall.ENOSYS) }

func signalReachesSelf(int) bool { return false }

func signalExitSignals() []int { return nil }

func dieBySignal(signum int) { os.Exit(128 + signum) }

func signalChild(*os.Process, int) int { return uvErrorCode(syscall.ENOSYS) }

func childExit(state *os.ProcessState, _ int) (code, signal int) { return state.ExitCode(), 0 }

var signoNames = map[int]string{}

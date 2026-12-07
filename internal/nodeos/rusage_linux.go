//go:build linux

package nodeos

import "golang.org/x/sys/unix"

func rusageThreadWho() int { return unix.RUSAGE_THREAD }

// Linux's ru_maxrss is already in kilobytes.
const maxRSSDivider = 1

func rusageThreadInfo() (Rusage, bool) { return Rusage{}, false }

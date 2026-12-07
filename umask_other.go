//go:build !unix

package ramune

import "sync"

// Windows has no mask in its kernel: Node's process.umask there is the C
// runtime's _umask, which keeps the read and write bits of a mask (UCRT's
// umask.cpp) for the C runtime's own file functions, and libuv does not call
// them. processMask is that value.
var processMask struct {
	sync.Mutex
	mask uint32
}

// processUmask is process.umask's umask: with set, it sets the mask to mask
// and returns the mask it replaced; without, it returns the mask.
func processUmask(mask uint32, set bool) uint32 {
	processMask.Lock()
	defer processMask.Unlock()
	old := processMask.mask
	if set {
		processMask.mask = mask & 0o600
	}
	return old
}

//go:build unix

package ramune

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// umaskMu orders the umask calls of every Runtime.
var umaskMu sync.Mutex

// processUmask is process.umask's umask: with set, it sets the process's
// file mode creation mask to mask and returns the mask it replaced;
// without, it returns the mask.
func processUmask(mask uint32, set bool) uint32 {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	if set {
		return uint32(syscall.Umask(int(mask)))
	}
	if m, ok := readUmask(); ok {
		return m
	}
	// Node reads the mask so (src/node_process_methods.cc): files that
	// other threads create in between get the mask 0.
	old := syscall.Umask(0)
	syscall.Umask(old)
	return uint32(old)
}

// readUmask reads the mask without changing it, where Linux (4.7 and later)
// shows it in /proc/self/status.
func readUmask() (uint32, bool) {
	if runtime.GOOS != "linux" {
		return 0, false
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(status), "\n") {
		if v, ok := strings.CutPrefix(line, "Umask:"); ok {
			m, err := strconv.ParseUint(strings.TrimSpace(v), 8, 32)
			return uint32(m), err == nil
		}
	}
	return 0, false
}

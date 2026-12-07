//go:build darwin || linux

package ramune

import (
	"os"
	"sync"
)

var processTitleState struct {
	sync.Mutex
	title string
	set   bool
}

// libuv's uv_setup_args keeps argv[0] as the initial title. Ramune cannot
// reliably reconstruct the invoked argv[0] in an embedded runtime, so the
// first title is os.Args[0] where the process is a program, and the setter's
// value afterwards.
func processTitle() string {
	processTitleState.Lock()
	defer processTitleState.Unlock()
	if processTitleState.set {
		return processTitleState.title
	}
	return os.Args[0]
}

func processTitleCapacity() int {
	capacity := 0
	for _, arg := range os.Args {
		capacity += len(arg) + 1
	}
	return capacity
}

// setProcessTitle is uv_set_process_title's truncation: a title of the
// original argv capacity or more keeps capacity - 1 bytes.
func setProcessTitle(title string) {
	if capacity := processTitleCapacity(); len(title) >= capacity && capacity > 0 {
		title = title[:capacity-1]
	}
	processTitleState.Lock()
	processTitleState.title = title
	processTitleState.set = true
	processTitleState.Unlock()
	setPlatformProcessTitle(title)
}

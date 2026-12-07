//go:build linux

package ramune

import (
	"os"
	"strconv"
)

// uv__set_process_title is prctl(PR_SET_NAME) on the main thread. Writing
// /proc/self/task/<pid>/comm names that thread from any thread; the kernel
// keeps fifteen bytes of the name.
func setPlatformProcessTitle(title string) {
	_ = os.WriteFile("/proc/self/task/"+strconv.Itoa(os.Getpid())+"/comm", []byte(title), 0)
}

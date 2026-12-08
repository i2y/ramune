package ramune

import "syscall"

// disableCoreDumps keeps a process that ends by a signal from writing a core
// file.
func disableCoreDumps() {
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
}

package ramune

import "syscall"

// disableCoreDumps keeps a process that ends by a signal from dumping core.
// RLIMIT_CORE stops a core file, but a core_pattern that pipes the core to a
// program (apport, systemd-coredump) gets it whatever the limit, and the
// kernel writes the gigabytes of anonymous memory JavaScriptCore maps
// through the pipe: a process that is not dumpable is not dumped at all.
func disableCoreDumps() {
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0)
}

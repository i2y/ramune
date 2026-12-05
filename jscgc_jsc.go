//go:build !ekuma

package ramune

import "os"

// jscConcurrentGCVar turns off JSC's concurrent garbage collector.
//
// JSC drops its API lock while a C API callback runs and whenever an API
// call returns. While the lock is dropped, the concurrent collector thread
// may stop the world on its own and scan the stacks of the threads that use
// the VM: it suspends the engine thread, reads its stack pointer and copies
// the stack from there up to the thread's stack origin. While the engine
// thread runs Go code (a RegisterFunc callback, or the Go code between two
// API calls), its stack pointer is in a goroutine stack on the Go heap,
// outside the thread stack. The computed size then wraps around and JSC
// aborts the process with SIGTRAP in MachineThreads::gatherConservativeRoots
// (pas_panic_on_out_of_memory_error). A large live heap and long-running Go
// callbacks make this likely.
//
// Without the concurrent collector, each collection runs to completion on
// the engine thread inside the allocating API call, where the stack pointer
// is on the thread's own stack, and the collector thread never suspends the
// engine thread.
//
// JSC reads its options from JSC_* environment variables once per process,
// when the first VM is created. setJSCOptionsEnvLocked sets the variable
// before the library is loaded, unless the user has set it, and
// restoreJSCOptionsEnv removes it once a context exists, so that child
// processes and process.env do not see it. If something else in the process
// initialized JSC first (a WebKit view created before the first Runtime, for
// example), the setting has no effect.
const jscConcurrentGCVar = "JSC_useConcurrentGC"

// jscOptionsEnvSet reports that setJSCOptionsEnvLocked set
// jscConcurrentGCVar and it has not been removed yet. Guarded by
// sharedHandleMu.
var jscOptionsEnvSet bool

// setJSCOptionsEnvLocked must be called with sharedHandleMu held, before
// the first JSC call in the process.
func setJSCOptionsEnvLocked() {
	if _, ok := os.LookupEnv(jscConcurrentGCVar); ok {
		return
	}
	if os.Setenv(jscConcurrentGCVar, "false") == nil {
		jscOptionsEnvSet = true
	}
}

// unsetJSCOptionsEnvLocked removes the variable setJSCOptionsEnvLocked set.
// It must be called with sharedHandleMu held.
func unsetJSCOptionsEnvLocked() {
	if jscOptionsEnvSet {
		os.Unsetenv(jscConcurrentGCVar)
		jscOptionsEnvSet = false
	}
}

// restoreJSCOptionsEnv removes the variable once a JSC context group or
// context has been created: JSC has read its options by then.
func restoreJSCOptionsEnv() {
	sharedHandleMu.Lock()
	defer sharedHandleMu.Unlock()
	unsetJSCOptionsEnvLocked()
}

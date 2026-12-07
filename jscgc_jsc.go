//go:build !ekuma

package ramune

import (
	"os"

	"github.com/ebitengine/purego"
)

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
// Without the concurrent collector, and without the collection timers
// (jscLoadedLocked), each collection runs to completion on the engine thread
// inside the allocating API call, where the stack pointer is on the thread's
// own stack, and the collector thread never suspends the engine thread.
//
// JSC reads its options from JSC_* environment variables once per process,
// when it initializes. setJSCOptionsEnvLocked sets the variables of
// jscEnvOptions before the library is loaded, each unless the user has set
// it, and restoreJSCOptionsEnv removes them once a context exists, so that
// child processes and process.env do not see them. If something else in the
// process initialized JSC first (a WebKit view created before the first
// Runtime, for example), the settings have no effect.
const jscConcurrentGCVar = "JSC_useConcurrentGC"

// jscPollingTrapsVar makes JSC's VM traps poll a flag in the running code
// instead of interrupting the engine thread from another thread. JSC's
// watchdog stops a worker's script through a trap (interrupt_jsc.go), and in
// JIT code a trap that is not polled interrupts the engine thread. On Linux
// it sends the thread jscGCSignal, every millisecond until the trap is
// taken, also while the thread runs a Go function the script called, and
// the signal frame then lands on the goroutine's stack (see
// jscLoadedLocked). On macOS it suspends the thread and patches breakpoints
// into the JIT code, which did not stop a loop: with the JIT on, as in the
// ramune command, worker.terminate() never returned for a worker spinning in
// a loop. JSC's interpreter polls either way. Polling costs about 1 to 3% in
// loop-heavy and call-heavy JIT code (M4 Max).
const jscPollingTrapsVar = "JSC_usePollingTraps"

// jscEnvOption is a JSC_* environment variable Ramune sets before JSC
// initializes.
type jscEnvOption struct{ name, value string }

// jscEnvOptions are the variables setJSCOptionsEnvLocked sets: the
// concurrent collector off, and polling VM traps.
var jscEnvOptions = []jscEnvOption{
	{name: jscConcurrentGCVar, value: "false"},
	{name: jscPollingTrapsVar, value: "true"},
}

// jscOptionsEnvSet lists the variables setJSCOptionsEnvLocked set and has
// not removed yet. Guarded by sharedHandleMu.
var jscOptionsEnvSet []string

// setJSCOptionsEnvLocked must be called with sharedHandleMu held, before
// the first JSC call in the process.
func setJSCOptionsEnvLocked() {
	for _, opt := range jscEnvOptions {
		if _, ok := os.LookupEnv(opt.name); ok {
			continue
		}
		if os.Setenv(opt.name, opt.value) != nil {
			continue
		}
		jscOptionsEnvSet = append(jscOptionsEnvSet, opt.name)
	}
}

// unsetJSCOptionsEnvLocked removes the variables setJSCOptionsEnvLocked set.
// It must be called with sharedHandleMu held.
func unsetJSCOptionsEnvLocked() {
	for _, name := range jscOptionsEnvSet {
		os.Unsetenv(name)
	}
	jscOptionsEnvSet = nil
}

// restoreJSCOptionsEnv removes the variables once a JSC context group or
// context has been created: JSC has read its options by then.
func restoreJSCOptionsEnv() {
	sharedHandleMu.Lock()
	defer sharedHandleMu.Unlock()
	unsetJSCOptionsEnvLocked()
}

// jscLoadedLocked runs once the library is loaded, before the first VM
// exists, with sharedHandleMu held. It turns off JavaScriptCore's collection
// timers (JSDisableGCTimer, which applies to the VMs created after it) and
// makes the platform's settings (platformJSCLoadedLocked).
//
// A timer on the engine thread's run loop (runloop_jsc*.go) asks for a
// collection some time after allocation, and JavaScriptCore's collector
// thread runs it once the timer's callback returns and the engine thread lets
// go of the VM's lock: while the engine thread goes on, in Go code too. As
// with the concurrent collector (jscConcurrentGCVar), the collector thread
// then suspends the engine thread wherever it is to scan its stack. On macOS
// it copies the stack from the suspended stack pointer, which in Go code is
// in a goroutine stack above the thread's stack, and aborts the process
// (SIGTRAP in pas_panic_on_out_of_memory_error, every run of
// TestCallArgumentsSurviveCollection once the JIT is on, as it is in the
// ramune command, which is signed with the JIT entitlement). On Linux the
// signal it suspends with (jscGCSignal) arrives in Go code on the goroutine's
// stack: JavaScriptCore installs its handler without SA_ONSTACK, which Go
// requires of every handler, so the kernel writes the signal frame (4.6 KB on
// arm64) below the goroutine's stack pointer, past the end of its stack when
// the goroutine is deep in it, and Go's heap got corrupted. On Linux the full
// collection timer also crashed the process on its own: it reads WTF's
// MemoryPressureHandler, whose first use binds a timer to WTF's main run
// loop, which does not exist unless something made a thread WTF's main
// thread.
//
// Without the timers, JavaScriptCore collects when allocation calls for it,
// on the engine thread inside the API call that allocates, and the collector
// thread never suspends the engine thread. What the timers were for, a
// collection once a program stops allocating, the engine thread does itself
// when it has been idle for a while (runloop_jsc.go), with
// collectGarbageLocked.
func jscLoadedLocked(handle uintptr) {
	if disable, err := purego.Dlsym(handle, "JSDisableGCTimer"); err == nil {
		purego.SyscallN(disable)
	}
	platformJSCLoadedLocked(handle)
}

// collectGarbageLocked runs a full collection to completion on the engine
// thread, which must be the calling thread, before it returns
// (JSSynchronousGarbageCollectForDebugging). Like the collections that
// allocation calls for, it scans the engine thread's stack from inside the
// call and suspends no thread. It runs for GCConfig.GCInterval and when a
// Runtime is idle. JSGarbageCollect only tells the next collection that
// memory was abandoned, so that it comes sooner; without the synchronous
// function, which is in the private API that the macOS and WebKitGTK
// libraries export, that is all collectGarbageLocked can do.
func (r *Runtime) collectGarbageLocked() {
	if r.jsCollectGarbageSync != nil {
		r.jsCollectGarbageSync(r.ctx)
		return
	}
	r.jsGarbageCollect(r.ctx)
}

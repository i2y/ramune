//go:build !ekuma

package ramune

import (
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

// JavaScriptCore stops running JavaScript only through its watchdog: the
// execution time limit of a context group (JSContextGroupSetExecutionTimeLimit
// in JSContextRefPrivate.h). Once a script has run for the limit, in CPU time
// of the thread, the watchdog calls a callback. If the callback answers true,
// JavaScriptCore throws an uncatchable exception that ends the script; if it
// answers false, the script goes on, and the watchdog calls back again only
// after the limit is set again. A Runtime whose JavaScript can be interrupted
// gets a short limit and a callback that answers whether interruptJS was
// called, and sets the limit again when it was not.
//
// The limit counts the time of one script execution, from an outermost entry
// into the VM. JavaScriptCore 2.52 and later run a microtask checkpoint as one
// execution (WebKit a69a3f603c9a); earlier versions enter the VM anew for each
// microtask, so JavaScript that runs microtasks only never reaches the limit
// and cannot be interrupted there.
//
// Setting a limit takes the VM's lock, so it cannot be done from another
// thread while JavaScript runs; and with a limit set, every entry into the VM
// from Go starts a timer (about 0.1 µs more per call on an M4 Max).
// enableInterruptLocked sets it, on the engine thread, for the Runtimes that
// need it.

// interruptCheckInterval is how much CPU time running JavaScript spends
// between two checks of whether it was interrupted.
const interruptCheckInterval = 20 * time.Millisecond

var (
	interruptCallbackOnce sync.Once
	interruptCallback     uintptr

	interruptMu           sync.Mutex
	interruptibleRuntimes = map[uintptr]*Runtime{}
	interruptNextID       uintptr
)

// bindInterruptFunctions binds the watchdog's functions, or leaves them nil
// where the library lacks them.
func (r *Runtime) bindInterruptFunctions() {
	defer func() {
		if v := recover(); v != nil {
			r.jsContextGetGroup = nil
			r.jsContextGroupSetExecutionTimeLimit = nil
		}
	}()
	purego.RegisterLibFunc(&r.jsContextGetGroup, r.handle, "JSContextGetGroup")
	purego.RegisterLibFunc(&r.jsContextGroupSetExecutionTimeLimit, r.handle, "JSContextGroupSetExecutionTimeLimit")
}

// interruptCheck is the watchdog's callback. It runs on the engine thread,
// inside the script the watchdog checks.
func interruptCheck(_ uintptr, id uintptr) uintptr {
	interruptMu.Lock()
	rt := interruptibleRuntimes[id]
	interruptMu.Unlock()
	if rt == nil {
		return 0
	}
	if rt.interrupted.Load() {
		return 1
	}
	rt.setInterruptLimitLocked()
	return 0
}

// setInterruptLimitLocked gives the watchdog of r the limit of the next
// check. Must be called on the engine thread.
func (r *Runtime) setInterruptLimitLocked() {
	r.jsContextGroupSetExecutionTimeLimit(r.interruptGroup, interruptCheckInterval.Seconds(), interruptCallback, r.interruptID)
}

// enableInterruptLocked makes the JavaScript running in r stop when
// interruptJS is called. Must be called on the engine thread. Without the
// watchdog's functions, interruptJS stops nothing: the running script ends
// on its own.
func (r *Runtime) enableInterruptLocked() {
	if r.interruptID != 0 || r.jsContextGetGroup == nil || r.jsContextGroupSetExecutionTimeLimit == nil {
		return
	}
	// One callback serves every Runtime: purego has a fixed number of
	// callbacks per process.
	interruptCallbackOnce.Do(func() {
		puregoMu.Lock()
		interruptCallback = purego.NewCallback(interruptCheck)
		puregoMu.Unlock()
	})
	interruptMu.Lock()
	interruptNextID++
	r.interruptID = interruptNextID
	interruptibleRuntimes[r.interruptID] = r
	interruptMu.Unlock()
	r.interruptGroup = r.jsContextGetGroup(r.ctx)
	r.setInterruptLimitLocked()
}

// interruptJS stops the JavaScript running in r, if enableInterruptLocked
// was called: within interruptCheckInterval of CPU time, the script ends
// with an uncatchable exception. Every later script that runs that long
// ends the same way. Safe to call from any goroutine.
func (r *Runtime) interruptJS() {
	r.interrupted.Store(true)
	// An Atomics.wait waits in Go, where the watchdog does not reach.
	if m := r.sabMgr; m != nil {
		m.interrupt()
	}
}

// forgetInterruptLocked removes r from the callback's Runtimes. Must be
// called on the engine thread, before the context is released.
func (r *Runtime) forgetInterruptLocked() {
	if r.interruptID == 0 {
		return
	}
	interruptMu.Lock()
	delete(interruptibleRuntimes, r.interruptID)
	interruptMu.Unlock()
}

//go:build darwin && !ekuma

package ramune

// platformJSCLoadedLocked: nothing more to set. JavaScriptCore on macOS
// suspends a thread with Mach thread calls, not with a signal.
func platformJSCLoadedLocked(uintptr) {}

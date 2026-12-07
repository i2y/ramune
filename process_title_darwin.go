//go:build darwin

package ramune

// macOS has no process-title system call. libuv's darwin-proctitle uses a
// private CoreFoundation interface when it can; this port keeps the title in
// memory only when that interface is not available through purego.
func setPlatformProcessTitle(string) {}

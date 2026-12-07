//go:build linux && !ekuma

package ramune

import (
	"os"

	"github.com/ebitengine/purego"
)

// jscGCSignal is the signal JavaScriptCore suspends threads with, which
// Ramune chooses for it.
//
// JavaScriptCore on Linux suspends a thread by sending it a signal: SIGUSR1,
// unless the embedder chose another (JSConfigureSignalForGC) or
// JSC_SIGNAL_FOR_GC names one when it initializes. It installs its handler
// then, over any other, even though with polling traps and no collection
// timers (jscgc_jsc.go) it has no thread of a Runtime to suspend, and takes
// every delivery of the signal for one of its own suspensions: with SIGUSR1 a
// kill -USR1 from another process, or a script's
// process.kill(process.pid, 'SIGUSR1'), crashed the process, and scripts
// could not listen for SIGUSR1 as Node's can. A real-time signal has no name
// in os.constants.signals, and Go's runtime does not use 40, a real-time
// signal with every Linux C library (glibc keeps 32 and 33 for itself, musl
// 32 to 34). Sending it to the process still ends it.
const jscGCSignal = 40

// platformJSCLoadedLocked gives JavaScriptCore jscGCSignal, with the
// signal's default action, unless JSC_SIGNAL_FOR_GC is set or WTF has
// initialized already (a WebKit view on GTK 3 loads this library too).
// JavaScriptCore reads JSC_SIGNAL_FOR_GC itself, but it also reads every
// JSC_* variable as one of its options, and writes an error to stderr for
// one it does not know. The default action: Go's runtime installed a handler
// for every signal it may be asked to notify of, and JavaScriptCore writes a
// warning to stderr when it replaces a handler.
func platformJSCLoadedLocked(handle uintptr) {
	if _, set := os.LookupEnv("JSC_SIGNAL_FOR_GC"); set {
		return
	}
	configure, err := purego.Dlsym(handle, "JSConfigureSignalForGC")
	if err != nil {
		return
	}
	// It answers (a C bool) whether WTF still took the signal.
	if ok, _, _ := purego.SyscallN(configure, jscGCSignal); ok&0xff != 0 {
		setSignalDefault(jscGCSignal)
	}
}

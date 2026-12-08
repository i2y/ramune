//go:build !ekuma

package ramune

import (
	"fmt"

	"github.com/ebitengine/purego"
)

const testBackendEkuma = false

// collectGarbageForTest runs a full collection on the engine thread. A
// FinalizationRegistry callback of a collected object runs from the engine
// thread's run loop.
func collectGarbageForTest(r *Runtime) {
	r.dispatch(r.collectGarbageLocked)
}

// engineCorpusSkips gives the cases of testdata/<dir>/<corpus> that the
// engine cannot run, by index, with the reason.
//
// JavaScriptCore before 2.52 runs each job of a microtask checkpoint as a
// script execution of its own, and the time limit through which Ramune stops
// a worker (interrupt_jsc.go) counts the time of one execution: a worker that
// runs microtasks only never reaches it. WebKit a69a3f603c9a, first in 2.52,
// runs the checkpoint in one execution.
func engineCorpusSkips(dir, corpus string) map[int]string {
	major, minor, ok := gtkJSCVersion()
	if !ok || major > 2 || major == 2 && minor >= 52 {
		return nil
	}
	if dir == "worker_threads" && corpus == "cases1.js" {
		return map[int]string{52: fmt.Sprintf("JavaScriptCore %d.%d cannot stop a worker that runs microtasks only", major, minor)}
	}
	return nil
}

// gtkJSCVersion is the version of WebKitGTK's or WPE's JavaScriptCore, whose
// library exports jsc_get_major_version and jsc_get_minor_version (macOS's
// framework does not).
func gtkJSCVersion() (major, minor uint32, ok bool) {
	handle, err := getSharedHandle(config{})
	if err != nil {
		return 0, 0, false
	}
	majorSym, err := purego.Dlsym(handle, "jsc_get_major_version")
	if err != nil {
		return 0, 0, false
	}
	minorSym, err := purego.Dlsym(handle, "jsc_get_minor_version")
	if err != nil {
		return 0, 0, false
	}
	var getMajor, getMinor func() uint32
	purego.RegisterFunc(&getMajor, majorSym)
	purego.RegisterFunc(&getMinor, minorSym)
	return getMajor(), getMinor(), true
}

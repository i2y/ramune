//go:build ekuma

package ramune

import "runtime"

const testBackendEkuma = true

// collectGarbageForTest collects the objects that nothing references: Ekuma's
// objects are Go's. A FinalizationRegistry callback of one runs when the
// runtime next drains its jobs.
func collectGarbageForTest(r *Runtime) {
	runtime.GC()
	runtime.GC()
}

// engineCorpusSkips gives the cases of testdata/<dir>/<corpus> that the
// engine cannot run, by index, with the reason: none on Ekuma.
func engineCorpusSkips(dir, corpus string) map[int]string { return nil }

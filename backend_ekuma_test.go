//go:build ekuma

package ramune

const testBackendEkuma = true

// engineCorpusSkips gives the cases of testdata/<dir>/<corpus> that the
// engine cannot run, by index, with the reason: none on Ekuma.
func engineCorpusSkips(dir, corpus string) map[int]string { return nil }

//go:build jsc && ekuma

package ramune

// Ekuma is the default backend, and -tags jsc selects JavaScriptCore; the
// ekuma tag, which once selected Ekuma, now changes nothing. Both tags
// together would build JavaScriptCore without a word: the reference to the
// undefined symbol below makes that a build error instead.
var _ = backend_tags_jsc_and_ekuma_conflict_drop_one

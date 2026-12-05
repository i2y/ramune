//go:build quickjs || goja || qjswasm

package ramune

// The modernc.org/quickjs (-tags quickjs), goja (-tags goja) and QuickJS-NG
// on wazero (-tags qjswasm) backends were removed in favor of Ekuma, a
// JavaScript engine written in Go that runs faster than any of them. Use
// -tags ekuma for the pure-Go build, or drop the tag to get the JSC backend.
//
// The reference to the undefined symbol below forces a hard build error,
// so old scripts that pass a removed tag fail loudly instead of silently
// falling through to JSC.
var _ = backend_removed_use_tags_ekuma

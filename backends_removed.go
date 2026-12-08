//go:build quickjs || goja || qjswasm

package ramune

// The modernc.org/quickjs (-tags quickjs), goja (-tags goja) and QuickJS-NG
// on wazero (-tags qjswasm) backends were removed in favor of Ekuma, a
// JavaScript engine written in Go that runs faster than any of them. Ekuma
// is the default backend: drop the tag, or use -tags jsc for JavaScriptCore.
//
// The reference to the undefined symbol below forces a hard build error,
// so old scripts that pass a removed tag fail loudly instead of silently
// falling through to another backend.
var _ = backend_removed_drop_the_tag_for_ekuma

package cjslexer

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, inputs := range realWorldInputs {
		for _, input := range inputs {
			f.Add(input)
		}
	}
	for _, inputs := range cAPIInputs {
		for _, input := range inputs {
			f.Add(input)
		}
	}

	f.Fuzz(func(t *testing.T, input string) {
		exports1, reexports1, ok1 := Parse(input)
		exports2, reexports2, ok2 := Parse(input)
		if ok1 != ok2 || !reflect.DeepEqual(exports1, exports2) || !reflect.DeepEqual(reexports1, reexports2) {
			t.Fatalf("Parse is not deterministic: first (%q, %q, %v), second (%q, %q, %v)",
				exports1, reexports1, ok1, exports2, reexports2, ok2)
		}
	})
}

func BenchmarkParse(b *testing.B) {
	const module = "Object.defineProperty(exports, 'value', { enumerable: true, get: function () { return q.p; } });" +
		"exports.simple = 1; exports['bracketed'] = 2; module.exports = { alpha, beta, ...require('./reexport') };" +
		"const x = /regex[\\/]/.test('text') ? `template ${x}` : num / den;\n"
	base := strings.Repeat(module, 16)
	for _, multiplier := range []int{1, 10, 100} {
		input := strings.Repeat(base, multiplier)
		b.Run(fmt.Sprintf("bytes_%d", len(input)), func(b *testing.B) {
			b.SetBytes(int64(len(input)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _, _ = Parse(input)
			}
		})
	}
}

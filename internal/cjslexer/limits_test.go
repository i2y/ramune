package cjslexer

import (
	"reflect"
	"strings"
	"testing"
)

// Brackets and template literals nested deeper than merve's stacks (2048)
// give what Node's merve gives. At 65,535 open brackets merve reads outside
// its arrays and Node crashes; Parse returns.
func TestParseDeepNesting(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		exports []string
		ok      bool
	}{
		{"braces", strings.Repeat("{", 3000) + "exports.a = 1;" + strings.Repeat("}", 3000) + "exports.b = 2;", []string{"a", "b"}, true},
		{"parens", strings.Repeat("(", 3000) + "exports.a = 1" + strings.Repeat(")", 3000) + ";exports.b = 2;", []string{"a", "b"}, true},
		{"templates within the limit", strings.Repeat("`${", 2047) + "1" + strings.Repeat("}`", 2047) + ";exports.c = 3;", []string{"c"}, true},
		{"templates past the limit", strings.Repeat("`${", 2049) + "1" + strings.Repeat("}`", 2049) + ";exports.c = 3;", nil, false},
		{"65535 braces", strings.Repeat("{", 65535) + "}", nil, false},
		{"65535 parens", strings.Repeat("(", 65535) + "}", nil, false},
		{"65535 braces closed", strings.Repeat("{", 65535) + strings.Repeat("}", 65535) + "exports.a = 1;", []string{"a"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exports, _, ok := Parse(c.source)
			if ok != c.ok || !reflect.DeepEqual(exports, c.exports) {
				t.Fatalf("got %q %v, want %q %v", exports, ok, c.exports, c.ok)
			}
		})
	}
}

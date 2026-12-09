package tsgotranspile

import (
	"strings"
	"testing"

	"github.com/i2y/ramune/internal/tsgo/core"
)

// Under NoImplicitUseStrict a script keeps the strictness of its source:
// the "use strict" directive TypeScript 7 adds is blanked out in place, so
// the code and its source map keep their positions, and a directive of the
// source's own stays. A module's directive stays.
func TestNoImplicitUseStrict(t *testing.T) {
	const directive = `"use strict";`
	blank := strings.Repeat(" ", len(directive))
	cases := []struct {
		name   string
		src    string
		module core.ModuleKind
		added  bool // the emit adds a directive, which the option blanks
	}{
		{"script", "let z: number = 3", core.ModuleKindPreserve, true},
		{"CommonJS script", "const m = require('x');\nmodule.exports = m;", core.ModuleKindCommonJS, true},
		{"hashbang", "#!/usr/bin/env ramune\n// c\nconst a: number = 1;", core.ModuleKindCommonJS, true},
		{"header comment", "/*! license */\n\nlet z = 3", core.ModuleKindCommonJS, true},
		{"byte order mark", string(rune(0xFEFF)) + "let z = 3", core.ModuleKindCommonJS, true},
		{"another directive", "'use client';\nlet z = 3", core.ModuleKindPreserve, true},
		{"own directive after another", "'use client';\n'use strict';\nlet z = 3", core.ModuleKindPreserve, true},
		{"empty", "", core.ModuleKindCommonJS, true},
		{"own directive", "'use strict';\nlet z = 3", core.ModuleKindPreserve, false},
		{"own double-quoted directive", "\"use strict\";\nlet z = 3", core.ModuleKindCommonJS, false},
		{"own directive after a comment", "// c\n\"use strict\";\nlet z = 3", core.ModuleKindCommonJS, false},
		// tsgo adds a directive before the declarations it erases, and
		// keeps the source's after them: blanking the one it adds leaves
		// the source's first, as Node's stripping of the types does.
		{"own directive after erased declarations", "interface I { a: number }\ntype T = string;\ndeclare const d: I;\nnamespace N { export type U = T; }\nfunction f(a: string): void;\n\"use strict\";\nfunction f(this: any, a?: any) { return this; }", core.ModuleKindCommonJS, true},
		{"string after a statement", "let z = 3;\n\"use strict\";", core.ModuleKindPreserve, true},
		{"string after an instantiated namespace", "namespace N { export const v = 1; }\n\"use strict\";", core.ModuleKindCommonJS, true},
		{"string after a const enum", "const enum E { A }\n\"use strict\";\nlet z = E.A;", core.ModuleKindCommonJS, true},
		// Not a directive, which tsgo takes for one, so it adds none.
		{"escaped string", "\"use\\x20strict\";\nlet z = 3;", core.ModuleKindCommonJS, false},
		{"module", "export const q: number = 1;", core.ModuleKindCommonJS, false},
		{"module with its own directive", "\"use strict\";\nexport const q: number = 1;", core.ModuleKindCommonJS, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := Options{FileName: "s.ts", Target: core.ScriptTargetESNext, Module: c.module, SourceMap: true}
			plain, err := Transpile(c.src, opts)
			if err != nil {
				t.Fatal(err)
			}
			opts.NoImplicitUseStrict = true
			got, err := Transpile(c.src, opts)
			if err != nil {
				t.Fatal(err)
			}
			want := plain.JS
			if c.added {
				if !strings.Contains(plain.JS, directive) {
					t.Fatalf("the emit without the option has no directive: %q", plain.JS)
				}
				want = strings.Replace(plain.JS, directive, blank, 1)
			}
			if got.JS != want {
				t.Errorf("got  %q\nwant %q", got.JS, want)
			}
			if got.SourceMap != plain.SourceMap {
				t.Errorf("the source map changed:\n%s\n%s", got.SourceMap, plain.SourceMap)
			}
		})
	}
}

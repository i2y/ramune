package importcall

import (
	"strings"
	"testing"
)

func TestRewrite(t *testing.T) {
	tests := []struct {
		name     string
		fileName string
		source   string
		want     string
	}{
		{
			name:     "call",
			fileName: "main.js",
			source:   "const ns = import('./a.js');\n",
			want:     "const ns = __ramuneImport('./a.js');\n",
		},
		{
			name:     "options and trailing comma",
			fileName: "main.js",
			source:   "import(x, { with: { type: 'json' } },);\n",
			want:     "__ramuneImport(x, { with: { type: 'json' } },);\n",
		},
		{
			name:     "only calls, not text that looks like one",
			fileName: "main.js",
			source:   "function reimport(s) { return s; }\nreimport('import(x)'); // import(y)\nconst t = `import(${import('./b.js')})`;\n/* import(z) */ obj.import(1);\n",
			want:     "function reimport(s) { return s; }\nreimport('import(x)'); // import(y)\nconst t = `import(${__ramuneImport('./b.js')})`;\n/* import(z) */ obj.import(1);\n",
		},
		{
			name:     "comment between the keyword and the arguments",
			fileName: "main.js",
			source:   "import /* why */ ('./a.js');\nimport\n// line\n('./b.js');\n",
			want:     "__ramuneImport /* why */ ('./a.js');\n__ramuneImport\n// line\n('./b.js');\n",
		},
		{
			name:     "nested",
			fileName: "main.js",
			source:   "import(import('./a.js'));\n",
			want:     "__ramuneImport(__ramuneImport('./a.js'));\n",
		},
		{
			name:     "import.meta and import declarations stay",
			fileName: "main.mjs",
			source:   "import x from './x.js';\nexport { x };\nconsole.log(import.meta.url, await import('./y.js'));\n",
			want:     "import x from './x.js';\nexport { x };\nconsole.log(import.meta.url, await __ramuneImport('./y.js'));\n",
		},
		{
			name:     "TypeScript import types stay",
			fileName: "main.ts",
			source:   "type T = typeof import('./t.js');\nconst m: import('./t.js').M = await import('./t.js');\n",
			want:     "type T = typeof import('./t.js');\nconst m: import('./t.js').M = await __ramuneImport('./t.js');\n",
		},
		{
			name:     "non-ASCII text before the call",
			fileName: "main.js",
			source:   "const s = 'ラムネ 🍶';\nimport('./a.js');\n",
			want:     "const s = 'ラムネ 🍶';\n__ramuneImport('./a.js');\n",
		},
		{
			name:     "invalid calls stay for the engine to reject",
			fileName: "main.js",
			source:   "import('./a.js', {}, 3);\nimport(...specifiers);\n",
			want:     "import('./a.js', {}, 3);\nimport(...specifiers);\n",
		},
		{
			name:     "a source that names the binding stays",
			fileName: "main.js",
			source:   "var __ramuneImport = 1;\nimport('./a.js');\n",
			want:     "var __ramuneImport = 1;\nimport('./a.js');\n",
		},
		{
			name:     "a source that does not parse stays",
			fileName: "main.js",
			source:   "import('./a.js');\nlet = = 1;\n",
			want:     "import('./a.js');\nlet = = 1;\n",
		},
		{
			name:     "no file name is JavaScript",
			fileName: "",
			source:   "import('./a.js').then(console.log);\n",
			want:     "__ramuneImport('./a.js').then(console.log);\n",
		},
		{
			name:     "JSON",
			fileName: "data.json",
			source:   "{\"import\": \"import('./a.js')\"}",
			want:     "{\"import\": \"import('./a.js')\"}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Rewrite(tt.source, tt.fileName); got != tt.want {
				t.Fatalf("Rewrite(%q) =\n%q\nwant\n%q", tt.source, got, tt.want)
			}
		})
	}
}

func TestRewriteModule(t *testing.T) {
	tests := []struct {
		name          string
		fileName      string
		metaArguments string
		source        string
		want          string
	}{
		{
			name:     "import.meta and import()",
			fileName: "main.mjs",
			source:   "console.log(import.meta.url, await import('./y.js'));\n",
			want:     "console.log(__ramuneMeta().url, await __ramuneImport('./y.js'));\n",
		},
		{
			name:          "arguments",
			fileName:      "main.mjs",
			metaArguments: `"/a/main.mjs", true`,
			source:        "export const here = import.meta;\n",
			want:          "export const here = __ramuneMeta(\"/a/main.mjs\", true);\n",
		},
		{
			name:     "only import.meta, not text that looks like it",
			fileName: "main.mjs",
			source:   "const s = 'import.meta'; // import.meta\nconst t = `${import.meta.dirname}/import.meta`;\n/* import.meta */ obj.import.meta;\n",
			want:     "const s = 'import.meta'; // import.meta\nconst t = `${__ramuneMeta().dirname}/import.meta`;\n/* import.meta */ obj.import.meta;\n",
		},
		{
			name:     "white space and comments inside",
			fileName: "main.mjs",
			source:   "import /* a */ . /* b */ meta.url;\nimport\n.meta;\n",
			want:     "__ramuneMeta().url;\n__ramuneMeta();\n",
		},
		{
			name:     "an argument of import()",
			fileName: "main.mjs",
			source:   "import(new URL('./a.js', import.meta.url).href);\n",
			want:     "__ramuneImport(new URL('./a.js', __ramuneMeta().url).href);\n",
		},
		{
			name:     "new.target stays",
			fileName: "main.mjs",
			source:   "function F() { return new.target; }\nimport.meta.resolve('x');\n",
			want:     "function F() { return new.target; }\n__ramuneMeta().resolve('x');\n",
		},
		{
			name:     "TypeScript",
			fileName: "main.mts",
			source:   "const u: string = import.meta.url as string;\ntype T = typeof import('./t.js');\n",
			want:     "const u: string = __ramuneMeta().url as string;\ntype T = typeof import('./t.js');\n",
		},
		{
			name:     "a source that names the meta binding keeps its import.meta",
			fileName: "main.mjs",
			source:   "var __ramuneMeta = 1;\nimport.meta.url;\nimport('./a.js');\n",
			want:     "var __ramuneMeta = 1;\nimport.meta.url;\n__ramuneImport('./a.js');\n",
		},
		{
			name:     "a source that names the import binding keeps its import() calls",
			fileName: "main.mjs",
			source:   "var __ramuneImport = 1;\nimport.meta.url;\nimport('./a.js');\n",
			want:     "var __ramuneImport = 1;\n__ramuneMeta().url;\nimport('./a.js');\n",
		},
		{
			name:     "a source that does not parse stays",
			fileName: "main.mjs",
			source:   "import.meta.url;\nlet = = 1;\n",
			want:     "import.meta.url;\nlet = = 1;\n",
		},
		{
			name:     "non-ASCII text before import.meta",
			fileName: "main.mjs",
			source:   "const s = 'ラムネ 🍶';\nimport.meta.url;\n",
			want:     "const s = 'ラムネ 🍶';\n__ramuneMeta().url;\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RewriteModule(tt.source, tt.fileName, tt.metaArguments); got != tt.want {
				t.Fatalf("RewriteModule(%q) =\n%q\nwant\n%q", tt.source, got, tt.want)
			}
		})
	}
}

func TestRewriteMeta(t *testing.T) {
	source := "const u = import.meta.url;\nconst m = await import('./a.js');\n"
	want := "const u = __ramuneMeta(\"/a/b.mjs\").url;\nconst m = await import('./a.js');\n"
	if got := RewriteMeta(source, "b.mjs", `"/a/b.mjs"`); got != want {
		t.Fatalf("RewriteMeta(%q) =\n%q\nwant\n%q", source, got, want)
	}
	// Rewrite leaves import.meta, which only an ES module has.
	if got := Rewrite(source, "b.mjs"); got != "const u = import.meta.url;\nconst m = await __ramuneImport('./a.js');\n" {
		t.Fatalf("Rewrite(%q) = %q", source, got)
	}
}

func TestUsesImportMeta(t *testing.T) {
	for source, want := range map[string]bool{
		"console.log(import.meta.url);\n":         true,
		"import /* c */ .meta;\n":                 true,
		"const s = 'import.meta'; // import.meta": false,
		"import('./a.js');\n":                     false,
		"new.target;\n":                           false,
		"import.meta.url;\nlet = = 1;\n":          false,
	} {
		if got := UsesImportMeta(source, "main.js"); got != want {
			t.Errorf("UsesImportMeta(%q) = %v, want %v", source, got, want)
		}
	}
}

// TestRewriteModuleCommonJSNames checks the renaming of an ES module's own
// uses of the names a CommonJS module's wrapper binds: every use of a name in
// the module's scopes takes the same fresh name, a property's name or another
// module's export name stays, and what the module exports keeps its name.
func TestRewriteModuleCommonJSNames(t *testing.T) {
	tests := []struct {
		name, fileName, source, want string
	}{
		{"declarations", "a.mjs",
			"const __filename = f(import.meta.url);\nconst __dirname = d(__filename);\nconst require = c(import.meta.url);\nrequire('x');",
			"const __filename$ = f(__ramuneMeta().url);\nconst __dirname$ = d(__filename$);\nconst require$ = c(__ramuneMeta().url);\nrequire$('x');"},
		{"free uses and properties", "a.mjs",
			"if (typeof module !== 'undefined' && module.exports) module.exports = 1;\nconst o = { module, require: 1, exports() {} };\no.module; o?.require;",
			"if (typeof module$ !== 'undefined' && module$.exports) module$.exports = 1;\nconst o = { module: module$, require: 1, exports() {} };\no.module; o?.require;"},
		{"exports", "a.mjs",
			"export const require = 1, x = 2;\nexport function module() {}\nexport { exports };\nlet exports = 3;\nexport { exports as e, x as module2 };\nexport { module as m } from 'y';\nexport * as module3 from 'z';",
			" const require$ = 1, x = 2;\n function module$() {}\nexport { exports$ as exports };\nlet exports$ = 3;\nexport { exports$ as e, x as module2 };\nexport { module as m } from 'y';\nexport * as module3 from 'z';\nexport { require$ as require, x, module$ as module };\n"},
		{"imports, patterns and labels", "a.mjs",
			"import module, { require, a as exports, __dirname as d } from 'x';\nconst { module: mm, require: rr = 1, exports: { __filename } } = o;\nconst [module2, ...__dirname] = arr;\nmodule: for (;;) { continue module; }",
			"import module$, { require as require$, a as exports$, __dirname as d } from 'x';\nconst { module: mm, require: rr = 1, exports: { __filename: __filename$ } } = o;\nconst [module2, ...__dirname$] = arr;\nmodule: for (;;) { continue module; }"},
		{"class members and a default export", "a.mjs",
			"export default function require() {}\nclass C { module = 1; require() {} get exports() { return 1 } static __dirname = 2 }",
			"export default function require$() {}\nclass C { module = 1; require() {} get exports() { return 1 } static __dirname = 2 }"},
		{"jsx", "a.jsx",
			"const el = <module require={1}><require.x /></module>;\nconst el2 = <__dirname></__dirname>;",
			"const el = <module require={1}><require$.x /></module>;\nconst el2 = <__dirname$></__dirname$>;"},
		{"typescript", "a.mts",
			"declare const __dirname: string;\nlet t: typeof module;\nimport fs = require('fs');",
			"declare const __dirname$: string;\nlet t: typeof module$;\nimport fs = require('fs');"},
		{"a fresh name the source has", "a.mjs",
			"const module = 1; const module$ = 2;",
			"const module$1 = 1; const module$ = 2;"},
		{"names only in strings", "a.mjs",
			"import { createRequire } from 'module';",
			"import { createRequire } from 'module';"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RewriteModule(tt.source, tt.fileName, ""); got != tt.want {
				t.Fatalf("RewriteModule(%q) =\n%q\nwant\n%q", tt.source, got, tt.want)
			}
		})
	}
}

func TestRewriteModuleWithEditsReportsEdits(t *testing.T) {
	source := "const u = import.meta.url; const p = require('x');\nthrow new Error('x');\n"
	rewritten, edits := RewriteModuleWithEdits(source, "m.mjs", "")
	if rewritten != RewriteModule(source, "m.mjs", "") {
		t.Fatalf("RewriteModuleWithEdits rewrote differently:\n%s", rewritten)
	}
	if len(edits) != 2 {
		t.Fatalf("RewriteModuleWithEdits reported %d edits, want 2: %#v", len(edits), edits)
	}
	metaStart := strings.Index(source, "import.meta")
	if edits[0].Start != metaStart || edits[0].End != metaStart+len("import.meta") || !strings.HasPrefix(edits[0].Text, MetaBinding+"(") {
		t.Errorf("import.meta edit = %#v", edits[0])
	}
	requireStart := strings.Index(source, "require")
	if edits[1].Start != requireStart || edits[1].End != requireStart+len("require") || edits[1].Text != "require$" {
		t.Errorf("require edit = %#v", edits[1])
	}
}

func TestRewriteWithEditsReportsEdits(t *testing.T) {
	source := "const p = import('x'); throw new Error('x');\n"
	rewritten, edits := RewriteWithEdits(source, "m.cjs")
	if rewritten != Rewrite(source, "m.cjs") {
		t.Fatalf("RewriteWithEdits rewrote differently:\n%s", rewritten)
	}
	if len(edits) != 1 {
		t.Fatalf("RewriteWithEdits reported %d edits, want 1: %#v", len(edits), edits)
	}
	start := strings.Index(source, "import(")
	if edits[0].Start != start || edits[0].End != start+len("import") || edits[0].Text != Binding {
		t.Errorf("import() edit = %#v", edits[0])
	}
}

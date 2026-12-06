package importcall

import "testing"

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

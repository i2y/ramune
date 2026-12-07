package importcall

import (
	"reflect"
	"testing"
)

func TestModuleRequests(t *testing.T) {
	none := map[string]string{}
	tests := []struct {
		name     string
		fileName string
		source   string
		want     []ModuleRequest
	}{
		{
			name:     "imports and re-exports in source order",
			fileName: "main.mjs",
			source: "console.log(1);\nimport './side.js';\nimport a, { b } from './ab.js';\nimport * as ns from 'pkg';\n" +
				"export { c } from './c.js';\nexport * from './star.js';\nexport * as all from 'node:fs';\nexport const d = 1;\nimport('./dynamic.js');\n",
			want: []ModuleRequest{
				{"./side.js", none}, {"./ab.js", none}, {"pkg", none}, {"./c.js", none},
				{"./star.js", none}, {"node:fs", none},
			},
		},
		{
			name:     "each once, attributes in any order",
			fileName: "main.mjs",
			source: "import './a.js';\nimport { x } from './a.js';\nexport { y } from './a.js';\n" +
				"import j from './j.json' with { type: 'json' };\nimport k from './j.json' with { 'type': \"json\" };\n" +
				"import './j.json';\nimport './m.js' with { a: '1', b: '2' };\nimport './m.js' with { b: '2', a: '1' };\n",
			want: []ModuleRequest{
				{"./a.js", none}, {"./j.json", map[string]string{"type": "json"}}, {"./j.json", none},
				{"./m.js", map[string]string{"a": "1", "b": "2"}},
			},
		},
		{
			name:     "type-only imports and exports are not requests",
			fileName: "main.mts",
			source: "import type { T } from './types.js';\nimport type D from './d.js';\nexport type { U } from './u.js';\n" +
				"import { type V } from './v.js';\nexport { type W } from './w.js';\nimport x = require('./cjs.js');\nimport { y } from './y.js';\n",
			want: []ModuleRequest{{"./v.js", none}, {"./w.js", none}, {"./y.js", none}},
		},
		{
			name:     "none",
			fileName: "main.mjs",
			source:   "export default 1;\n",
			want:     nil,
		},
		{
			name:     "does not parse",
			fileName: "main.mjs",
			source:   "import './a.js';\nlet x = ;\n",
			want:     nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ModuleRequests(tt.source, tt.fileName); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ModuleRequests() = %v, want %v", got, tt.want)
			}
		})
	}
}

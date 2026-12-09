package ramune_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

// importFixtures are modules whose import() calls resolve from their own
// files: lib/a.js loads lib/b.js.
var importFixtures = map[string]string{
	"lib/a.js": `exports.load = () => import('./b.js');
`,
	"lib/b.js": `exports.where = 'lib/b';
`,
}

func withImportFixtures(files map[string]string) map[string]string {
	all := map[string]string{}
	for name, source := range importFixtures {
		all[name] = source
	}
	for name, source := range files {
		all[name] = source
	}
	return all
}

// The import() calls of each kind of entry load modules relative to the
// entry, and those of a module relative to the module.
func TestRunFileImport(t *testing.T) {
	entries := map[string]string{
		"main.js":  `import('./lib/a.js').then((a) => a.load()).then((b) => { globalThis.__result = b.where; });`,
		"main.cjs": `import('./lib/a.js').then((a) => a.load()).then((b) => { globalThis.__result = b.where; });`,
		"main.mjs": `import { sep } from 'path';
const a = await import('./lib/a.js');
globalThis.__result = (await a.load()).where + (sep === '/' || sep === '\\' ? '' : ' no sep');`,
		"main.ts": `type Loader = { load(): Promise<{ where: string }> };
const a: Loader = await import('./lib/a.js');
(globalThis as any).__result = (await a.load()).where;`,
		"esm.js": `export const unused = 1;
import('./lib/a.js').then((a) => a.load()).then((b) => { globalThis.__result = b.where; });`,
	}
	for name, source := range entries {
		t.Run(name, func(t *testing.T) {
			got, err, _ := runProgramFile(t, name, withImportFixtures(map[string]string{name: source}), "String(globalThis.__result)")
			if err != nil {
				t.Fatalf("RunFile: %v", err)
			}
			if got != "lib/b" {
				t.Fatalf("__result = %q, want %q", got, "lib/b")
			}
		})
	}
}

// A worker's import() calls load modules relative to its file, or to the
// current directory for eval code.
func TestWorkerImport(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", withImportFixtures(map[string]string{
		"main.js": `const path = require('path');
const { Worker } = require('worker_threads');
const results = [];
function collect(message) {
	results.push(message);
	if (results.length === 2) globalThis.__result = results.sort().join();
}
new Worker(path.join(__dirname, 'lib', 'worker.js')).on('message', collect);
const b = JSON.stringify(require('url').pathToFileURL(path.join(__dirname, 'lib', 'b.js')).href);
new Worker("import(" + b + ").then((ns) => require('worker_threads').parentPort.postMessage('eval ' + ns.where))", { eval: true }).on('message', collect);
`,
		"lib/worker.js": `const { parentPort } = require('worker_threads');
import('./b.js').then((ns) => parentPort.postMessage('file ' + ns.where));
`,
	}), "String(globalThis.__result)")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if want := "eval lib/b,file lib/b"; got != want {
		t.Fatalf("__result = %q, want %q", got, want)
	}
}

// A required module runs as a script named after its file, which its stack
// traces show.
func TestRequiredModuleStackTraceNamesFile(t *testing.T) {
	got, err, _ := runProgramFile(t, "main.js", map[string]string{
		"main.js": `const path = require('path');
try {
	require('./boom.js')();
} catch (e) {
	globalThis.__result = String(e.stack.includes(path.join(__dirname, 'boom.js') + ':2:'));
}
`,
		"boom.js": `module.exports = function boom() {
	throw new Error('boom');
};
`,
	}, "String(globalThis.__result)")
	if err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if got != "true" {
		t.Fatalf("the stack trace names boom.js:2 = %q, want %q", got, "true")
	}
}

// A Runtime made without NodeCompat has no module loader: import() rejects.
func TestRunFileImportWithoutNodeCompat(t *testing.T) {
	rt := newOrSkip(t)
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{
		"plain.js": `import('./plain.js').then(() => { globalThis.__result = 'loaded'; }, (e) => { globalThis.__result = e.message; });
`,
	})
	if err := ramune.RunFile(rt, filepath.Join(dir, "plain.js"), ramune.RunFileOptions{}); err != nil {
		t.Fatalf("RunFile: %v", err)
	}
	if got := evalRunFileString(t, rt, "String(globalThis.__result)"); !strings.Contains(got, "NodeCompat") {
		t.Fatalf("__result = %q, want the rejection that names NodeCompat", got)
	}
}

package ramune

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func readInspectTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "inspect", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func runInspectCorpus(t *testing.T, corpus, nodeJSON, pinnedJSON string) {
	t.Helper()
	casesPath, err := filepath.Abs(filepath.Join("testdata", "inspect", corpus))
	if err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	r, err := New(NodeCompat(), WithStdout(&stdout), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec("process.argv[2] = " + strconv.Quote(casesPath) + ";"); err != nil {
		t.Fatalf("set corpus path: %v", err)
	}
	if err := r.Exec(string(readInspectTestdata(t, "run.js"))); err != nil {
		t.Fatalf("run harness: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("harness output is not JSON: %v\n%s", err, stdout.String())
	}
	var want []string
	if err := json.Unmarshal(readInspectTestdata(t, nodeJSON), &want); err != nil {
		t.Fatalf("node fixture: %v", err)
	}
	pinned := map[string]string{}
	if err := json.Unmarshal(readInspectTestdata(t, pinnedJSON), &pinned); err != nil {
		t.Fatalf("pinned fixture: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("result count got %d, want %d", len(got), len(want))
	}
	// The SharedArrayBuffer polyfill shows its buffer id, and ids are
	// process-wide: the value depends on the tests that ran before.
	sabID := regexp.MustCompile(`_sabId: \d+`)
	mismatches := 0
	for i := range want {
		expected := want[i]
		if pin, ok := pinned[strconv.Itoa(i)]; ok {
			expected = pin
		}
		if sabID.ReplaceAllString(got[i], "_sabId: N") != sabID.ReplaceAllString(expected, "_sabId: N") {
			mismatches++
			t.Errorf("case %d mismatch\ngot:  %q\nwant: %q", i, got[i], expected)
		}
	}
	if mismatches != 0 {
		t.Fatalf("%d corpus mismatches", mismatches)
	}
}

func TestInspectNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runInspectCorpus(t, "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runInspectCorpus(t, "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

func TestInspectNodeCorpus2(t *testing.T) {
	if testBackendEkuma {
		runInspectCorpus(t, "cases2.js", "node2.json", "pinned_ekuma2.json")
	} else {
		runInspectCorpus(t, "cases2.js", "node2.json", "pinned_jsc2.json")
	}
}

func TestInspectPatchedBuiltins(t *testing.T) {
	var stdout bytes.Buffer
	r, err := New(NodeCompat(), WithStdout(&stdout), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(`(function(){
		Array.prototype.push = null;
		Array.prototype.pop = null;
		Array.prototype.includes = null;
		Object.keys = null;
		Map.prototype.forEach = null;
		String.prototype.slice = null;
		Function.prototype.bind = null;
		const value = { a: [1, 2], m: new Map([[1, 2]]), s: new Set([3]) };
		const inspected = require('util').inspect(value);
		console.log(value);
		return inspected + '|' + require('util').format('%o', {x: 1});
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	want := "{ a: [ 1, 2 ], m: Map(1) { 1 => 2 }, s: Set(1) { 3 } }|{ x: 1 }"
	if v.String() != want {
		t.Fatalf("patched builtins inspect mismatch\ngot:  %q\nwant: %q", v.String(), want)
	}
	if stdout.String() != "{ a: [ 1, 2 ], m: Map(1) { 1 => 2 }, s: Set(1) { 3 } }\n" {
		t.Fatalf("patched builtins console.log mismatch: %q", stdout.String())
	}
}

func TestInspectConsoleDirDisablesCustomInspect(t *testing.T) {
	var stdout bytes.Buffer
	r, err := New(WithStdout(&stdout), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(`console.dir({ [Symbol.for('nodejs.util.inspect.custom')]() { return 'CUSTOM'; }, x: 1 });`); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if !strings.Contains(stdout.String(), "x: 1") || strings.Contains(stdout.String(), "CUSTOM\n") {
		t.Fatalf("console.dir used custom inspect or missed object: %q", stdout.String())
	}
}

func TestInspectTypesVmSerializationBoundary(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function(){
		const vm = require('vm');
		const types = require('util').types;
		// Ramune's vm bridge currently serializes object results. This pins that
		// boundary while exercising the predicates on the value vm returns.
		const value = vm.runInNewContext('new Map([[1, 2]])');
		return typeof value + ',' + types.isMap(value) + ',' + types.isNativeError(value);
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if v.String() != "object,false,false" {
		t.Fatalf("vm boundary types mismatch: %q", v.String())
	}
}

// Bound functions inherit their target's prototype, and any object can carry
// a Symbol.toStringTag, so the function-kind predicates must not trust the tag
// alone. Expected values are Node v26.14.0's.
func TestInspectFunctionKindBrand(t *testing.T) {
	r, err := New(NodeCompat(), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got, err := r.Eval(`(() => {
		const util = require('util');
		const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
		return JSON.stringify([
			util.inspect((async function af() {}).bind(null)),
			util.inspect((function* gen() {}).bind(null)),
			util.inspect((async function* ag() {}).bind(null)),
			util.types.isAsyncFunction((async function af() {}).bind(null)),
			util.types.isGeneratorFunction((function* g() {}).bind(null)),
			util.types.isAsyncFunction({ [Symbol.toStringTag]: 'AsyncFunction' }),
			util.types.isGeneratorFunction(Object.assign(function () {}, { [Symbol.toStringTag]: 'GeneratorFunction' })),
			util.types.isAsyncFunction(async () => 1),
			util.types.isAsyncFunction(new AsyncFunction('return 1')),
			util.types.isAsyncFunction(({ async *m() {} }).m),
			util.types.isGeneratorFunction(({ async *m() {} }).m),
			util.types.isAsyncFunction(Math.max),
		]);
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer got.Close()
	const want = `["[Function: bound af] AsyncFunction","[Function: bound gen] GeneratorFunction","[Function: bound ag] AsyncGeneratorFunction",false,false,false,false,true,true,true,true,false]`
	if got.String() != want {
		t.Fatalf("got  %s\nwant %s", got.String(), want)
	}
}

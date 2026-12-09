package ramune

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func bufferTestRuntime(t *testing.T, nodeCompat bool) (*Runtime, *bytes.Buffer) {
	t.Helper()
	var stdout bytes.Buffer
	opts := []Option{WithStdout(&stdout), WithStderr(io.Discard)}
	if nodeCompat {
		opts = append([]Option{NodeCompat()}, opts...)
	}
	r, err := New(opts...)
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	return r, &stdout
}

func TestBufferLazyLoading(t *testing.T) {
	for _, nodeCompat := range []bool{false, true} {
		r, _ := bufferTestRuntime(t, nodeCompat)
		v, err := r.Eval(`(function(){
			var before = globalThis.__ramuneUtil.isNodeLoaded('buffer');
			var d = Object.getOwnPropertyDescriptor(globalThis, 'Buffer');
			var accessor = !d || (typeof d.get === 'function' && typeof d.set === 'function' && d.value === undefined);
			if (accessor) void globalThis.Buffer;
			return JSON.stringify({before:before, after:globalThis.__ramuneUtil.isNodeLoaded('buffer'), accessor:accessor});
		})()`)
		if err != nil {
			r.Close()
			t.Fatalf("Eval NodeCompat=%v: %v", nodeCompat, err)
		}
		got := v.String()
		v.Close()
		r.Close()
		if !strings.Contains(got, `"before":false`) {
			t.Fatalf("buffer module evaluated during New NodeCompat=%v: %s", nodeCompat, got)
		}
		if nodeCompat && !strings.Contains(got, `"accessor":true`) {
			t.Fatalf("global Buffer is not a lazy accessor before first use: %s", got)
		}
	}
}

// TestBufferGlobalDescriptorAndAssignment checks Node's global Buffer: an
// accessor that stays one, whose getter loads the buffer module and whose
// setter replaces the value the getter returns.
func TestBufferGlobalDescriptorAndAssignment(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`(function(){
		function accessor(d) {
			return typeof d.get === 'function' && typeof d.set === 'function' && d.enumerable === false && d.configurable === true;
		}
		var first = Object.getOwnPropertyDescriptor(globalThis, 'Buffer');
		var B = globalThis.Buffer;
		var loaded = Object.getOwnPropertyDescriptor(globalThis, 'Buffer');
		return JSON.stringify({
			first: accessor(first) && first.get.name === 'get' && first.set.name === 'set' && first.get.length === 0 && first.set.length === 1,
			loaded: accessor(loaded) && loaded.get === first.get && B === require('buffer').Buffer
		});
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if v.String() != `{"first":true,"loaded":true}` {
		t.Fatalf("descriptor mismatch: %s", v.String())
	}
	r2, _ := bufferTestRuntime(t, true)
	defer r2.Close()
	v2, err := r2.Eval(`(function(){
		function Custom() {}
		globalThis.Buffer = Custom;
		var d = Object.getOwnPropertyDescriptor(globalThis, 'Buffer');
		return JSON.stringify({
			accessor: typeof d.get === 'function' && typeof d.set === 'function',
			value: globalThis.Buffer === Custom,
			loaded: globalThis.__ramuneUtil.isNodeLoaded('buffer')
		});
	})()`)
	if err != nil {
		t.Fatalf("Eval assignment: %v", err)
	}
	defer v2.Close()
	if v2.String() != `{"accessor":true,"value":true,"loaded":false}` {
		t.Fatalf("assignment before first use mismatch: %s", v2.String())
	}
}

func TestBufferPatchedBuiltinsBeforeFirstUse(t *testing.T) {
	patches := []string{
		`Array.prototype.push = null; Array.prototype.join = null;`,
		`String.prototype.charCodeAt = null; String.prototype.slice = null;`,
		`Uint8Array.prototype.set = null; Uint8Array.prototype.subarray = null; Uint8Array.prototype.fill = null;`,
		`Object.prototype.get = 1; Object.prototype.set = 2; Object.prototype.value = 3;`,
		`Object.defineProperty(Symbol.prototype, 'description', { get: function() { return null; } });`,
		`globalThis.Uint8Array = function() { throw new Error('replaced'); };`,
		`globalThis.Buffer = function() { throw new Error('reassigned'); };`,
	}
	script := func(patch string) string {
		return `(function(){` + patch + `
			delete globalThis.Buffer;
			var B = require('buffer').Buffer;
			var b = B.from('abc');
			return JSON.stringify([b[0], b.toString(), ArrayBuffer.isView(b), B.concat([b, B.from('d')]).toString()]);
		})()`
	}
	r0, _ := bufferTestRuntime(t, true)
	defer r0.Close()
	want, err := r0.Eval(script(""))
	if err != nil {
		t.Fatalf("baseline Eval: %v", err)
	}
	defer want.Close()
	for _, patch := range patches {
		r, _ := bufferTestRuntime(t, true)
		v, err := r.Eval(script(patch))
		if err != nil {
			r.Close()
			t.Fatalf("Eval after %s: %v", patch, err)
		}
		if v.String() != want.String() {
			t.Fatalf("patched result after %s: got %s want %s", patch, v.String(), want.String())
		}
		v.Close()
		r.Close()
	}
}

func TestBufferInspectAndIdentity(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`(function(){
		var util = require('util');
		var buffer = require('buffer');
		var b = buffer.Buffer.from('abc');
		b.extra = 1;
		return JSON.stringify({
			inspect: util.inspect(b),
			identity: buffer.Buffer === require('node:buffer').Buffer && buffer.Buffer === globalThis.Buffer,
			types: require('util/types').isUint8Array(b)
		});
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	got := v.String()
	if !strings.Contains(got, `"inspect":"<Buffer 61 62 63`) || !strings.Contains(got, `"identity":true`) || !strings.Contains(got, `"types":true`) {
		t.Fatalf("inspect/identity mismatch: %s", got)
	}
}

func TestStringDecoderChunkBoundaries(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`(function(){
		var StringDecoder = require('string_decoder').StringDecoder;
		var out = [];
		var d = new StringDecoder('utf8');
		out.push(d.write(Buffer.from([0xe2])), d.write(Buffer.from([0x82])), d.write(Buffer.from([0xac])), d.end());
		d = new StringDecoder('utf16le');
		out.push(d.write(Buffer.from([0x3d])), d.write(Buffer.from([0xd8, 0x00])), d.write(Buffer.from([0xde])), d.end());
		d = new StringDecoder('base64');
		out.push(d.write(Buffer.from('ab')), d.write(Buffer.from('c')), d.write(Buffer.from('d')), d.end());
		return JSON.stringify(out);
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	// Node v26.14.0's decoder gives the halves of a surrogate pair split
	// within its first code unit separately.
	if v.String() != `["","","€","","","\ud83d","\ude00","","","YWJj","","ZA=="]` {
		t.Fatalf("decoder mismatch: %s", v.String())
	}
}

func TestBufferBinaryRoundTrips(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	path := strconv.Quote(filepath.Join(t.TempDir(), "roundtrip.bin"))
	v, err := r.Eval(`(function(){
		var fs = require('fs'), crypto = require('crypto'), zlib = require('zlib'), cp = require('child_process');
		var path = ` + path + `;
		var input = Buffer.from([0, 255, 128, 10, 233]);
		fs.writeFileSync(path, input);
		var read = fs.readFileSync(path);
		fs.unlinkSync(path);
		var hash = crypto.createHash('sha256').update(input).digest();
		var round = zlib.gunzipSync(zlib.gzipSync(input));
		var helperEnv = Object.assign({}, process.env, { RAMUNE_TEST_CHILD_HELPER: 'print-binary' });
		var execed = cp.execFileSync(` + strconv.Quote(os.Args[0]) + `, [], { env: helperEnv });
		return JSON.stringify([
			Buffer.isBuffer(read), read.equals(input),
			Buffer.isBuffer(hash), hash.length,
			round.equals(input),
			Buffer.isBuffer(execed), execed[0], execed[1], execed[2]
		]);
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if v.String() != `[true,true,true,32,true,true,97,255,98]` {
		t.Fatalf("binary round trip mismatch: %s", v.String())
	}
}

// TestBufferPrimordialsPresent checks that every primordial an embedded Node
// module destructures exists: a misspelled one is undefined and fails only on
// the path that calls it.
func TestBufferPrimordialsPresent(t *testing.T) {
	// Present only on engines with the feature (a JSC context has no
	// SharedArrayBuffer); the modules check for them.
	optional := map[string]bool{
		"ArrayBufferPrototypeGetImmutable":        true,
		"SharedArrayBufferPrototypeGetByteLength": true,
	}
	block := regexp.MustCompile(`(?s)const \{([^}]*)\} = primordials;`)
	comment := regexp.MustCompile(`//[^\n]*`)
	used := map[string][]string{}
	scan := func(path, src string) {
		for _, m := range block.FindAllStringSubmatch(src, -1) {
			for _, field := range strings.Split(comment.ReplaceAllString(m[1], ""), ",") {
				name, _, _ := strings.Cut(field, ":")
				if name = strings.TrimSpace(name); name != "" && !optional[name] {
					used[name] = append(used[name], path)
				}
			}
		}
	}
	scan("internal/util/inspect", inspectNodeJS)
	err := fs.WalkDir(nodeLibFiles, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		src, err := nodeLibFiles.ReadFile(path)
		if err == nil {
			scan(path, string(src))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) < 100 {
		t.Fatalf("found only %d primordial names; the pattern no longer matches the sources", len(used))
	}
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`require('buffer'); JSON.stringify(globalThis.__ramuneUtil.primordialKeys())`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	var keys []string
	if err := json.Unmarshal([]byte(v.String()), &keys); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, k := range keys {
		have[k] = true
	}
	for name, paths := range used {
		if !have[name] {
			t.Errorf("primordial %s, used by %v, does not exist", name, paths)
		}
	}
}

// TestBufferBindingsNotReachableFromUserCode checks that user code cannot
// get the binding modules, whose functions (and the Go natives behind them on
// Ekuma) take only the arguments Node's modules pass them.
func TestBufferBindingsNotReachableFromUserCode(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	v, err := r.Eval(`(function(){
		var out = [];
		require('buffer');
		['binding:string_bytes', 'node:binding:buffer', 'binding:icu'].forEach(function(id) {
			try { globalThis.__ramuneUtil.requireNode(id); out.push(id + ' served'); } catch (e) { out.push(id + ' refused'); }
		});
		try { require('binding:buffer'); out.push('require served'); } catch (e) { out.push('require refused'); }
		return out.join(',');
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if v.String() != "binding:string_bytes refused,node:binding:buffer refused,binding:icu refused,require refused" {
		t.Fatalf("bindings reachable: %s", v.String())
	}
}

func TestBufferESMIdentity(t *testing.T) {
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	dir := t.TempDir()
	filename := filepath.Join(dir, "buffer-user.mjs")
	if err := os.WriteFile(filename, []byte("import { Buffer as ImportedBuffer } from 'node:buffer';\nimport { createRequire } from 'node:module';\n// An ES module has no require of its own, as in Node.\nconst require = createRequire(import.meta.url);\nexport default ImportedBuffer === require('buffer').Buffer && ImportedBuffer === globalThis.Buffer;\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	v, err := r.Eval(`require(` + strconv.Quote(filename) + `)`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	defaultValue := v.Attr("default")
	if same, err := defaultValue.Bool(); err != nil || !same {
		t.Fatalf("ESM Buffer identity = %v, %v", same, err)
	}
}

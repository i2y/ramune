package ramune_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

var wasmAddModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 7, 1, 96, 2, 127, 127, 1, 127, 3, 2, 1, 0, 7, 7, 1, 3, 97, 100, 100, 0, 0, 10, 9, 1, 7, 0, 32, 0, 32, 1, 106, 11}

func wasmArrayLiteral(b []byte) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = fmt.Sprint(x)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func evalOrDie(t *testing.T, r *ramune.Runtime, source string) *ramune.Value {
	t.Helper()
	v, err := r.Eval(source)
	if err != nil {
		t.Fatalf("eval failed: %v\nsource: %s", err, source)
	}
	return v
}

var wasmMemoryModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 16, 3, 96, 2, 127, 127, 0, 96, 1, 127, 1, 127, 96, 1, 127, 1, 127, 3, 4, 3, 0, 1, 2, 5, 4, 1, 1, 1, 2, 7, 34, 4, 3, 109, 101, 109, 2, 0, 6, 115, 116, 111, 114, 101, 56, 0, 0, 5, 108, 111, 97, 100, 56, 0, 1, 7, 103, 114, 111, 119, 109, 101, 109, 0, 2, 10, 26, 3, 9, 0, 32, 0, 32, 1, 54, 2, 0, 11, 7, 0, 32, 0, 45, 0, 0, 11, 6, 0, 32, 0, 64, 0, 11}
var wasmImportModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 6, 1, 96, 1, 127, 1, 127, 2, 7, 1, 1, 109, 1, 102, 0, 0, 3, 2, 1, 0, 7, 8, 1, 4, 99, 97, 108, 108, 0, 1, 10, 8, 1, 6, 0, 32, 0, 16, 0, 11}
var wasmTrapModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 4, 1, 96, 0, 0, 3, 2, 1, 0, 7, 8, 1, 4, 116, 114, 97, 112, 0, 0, 10, 5, 1, 3, 0, 0, 11}
var wasmExternModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 6, 1, 96, 1, 111, 1, 111, 3, 2, 1, 0, 7, 6, 1, 2, 105, 100, 0, 0, 10, 6, 1, 4, 0, 32, 0, 11}
var wasmI64Module = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 6, 1, 96, 1, 126, 1, 126, 3, 2, 1, 0, 7, 6, 1, 2, 105, 100, 0, 0, 10, 6, 1, 4, 0, 32, 0, 11}

func wasmEvalBytes(t *testing.T, r *ramune.Runtime, name string, b []byte) {
	t.Helper()
	evalOrDie(t, r, `globalThis.`+name+` = new Uint8Array(`+wasmArrayLiteral(b)+`).buffer`)
}

func TestWebAssemblyValuesAndImports(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmI64", wasmI64Module)
	wasmEvalBytes(t, r, "__wasmExt", wasmExternModule)
	wasmEvalBytes(t, r, "__wasmImp", wasmImportModule)
	if got := evalOrDie(t, r, `new WebAssembly.Instance(new WebAssembly.Module(__wasmI64)).exports.id(123n)`).String(); got != "123" {
		t.Fatalf("i64 identity = %q", got)
	}
	if got := evalOrDie(t, r, `(()=>{const x={a:1};return new WebAssembly.Instance(new WebAssembly.Module(__wasmExt)).exports.id(x)===x})()`).String(); got != "true" {
		t.Fatalf("externref identity = %q", got)
	}
	if got := evalOrDie(t, r, `new WebAssembly.Instance(new WebAssembly.Module(__wasmImp),{m:{f:x=>x+1}}).exports.call(41)`).String(); got != "42" {
		t.Fatalf("host import = %q", got)
	}
	if got := evalOrDie(t, r, `(()=>{const e=new Error('sentinel');try{new WebAssembly.Instance(new WebAssembly.Module(__wasmImp),{m:{f(){throw e}}}).exports.call(1)}catch(x){return x===e}return false})()`).String(); got != "true" {
		t.Fatalf("exception identity = %q", got)
	}
}

func TestWebAssemblyMemoryAndTrap(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmMem", wasmMemoryModule)
	wasmEvalBytes(t, r, "__wasmTrap", wasmTrapModule)
	if got := evalOrDie(t, r, `(()=>{const i=new WebAssembly.Instance(new WebAssembly.Module(__wasmMem));const m=i.exports.mem;const b=m.buffer;i.exports.store8(0,77);if(new Uint8Array(b)[0]!==77)return 'alias';const old=m.grow(1);if(old!==1)return 'old';if(b.byteLength!==0)return 'detach';if(m.buffer.byteLength!==131072)return 'newsize';i.exports.store8(65536,3);return new Uint8Array(m.buffer)[65536]})()`).String(); got != "3" {
		t.Fatalf("memory behavior = %q", got)
	}
	if got := evalOrDie(t, r, `(()=>{try{new WebAssembly.Instance(new WebAssembly.Module(__wasmTrap)).exports.trap()}catch(e){return e instanceof WebAssembly.RuntimeError}return false})()`).String(); got != "true" {
		t.Fatalf("trap behavior = %q", got)
	}
}

// growcall grows its memory by a page, then calls the import m.f.
var wasmGrowImportModule = []byte{0, 97, 115, 109, 1, 0, 0, 0,
	1, 4, 1, 96, 0, 0,
	2, 7, 1, 1, 109, 1, 102, 0, 0,
	3, 2, 1, 0,
	5, 3, 1, 0, 1,
	7, 18, 2, 3, 109, 101, 109, 2, 0, 8, 103, 114, 111, 119, 99, 97, 108, 108, 0, 1,
	10, 11, 1, 9, 0, 65, 1, 64, 0, 26, 16, 0, 11}

// A buffer taken before wasm grows its memory is detached by the time an
// import the same call makes runs, and the memory's buffer has the new size.
func TestWebAssemblyMemoryGrowthInsideImport(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmGrowImport", wasmGrowImportModule)
	got := evalOrDie(t, r, `(() => {
		let before, seen;
		const inst = new WebAssembly.Instance(new WebAssembly.Module(__wasmGrowImport), { m: { f() {
			seen = before.byteLength + ',' + inst.exports.mem.buffer.byteLength;
		} } });
		before = inst.exports.mem.buffer;
		if (before.byteLength !== 65536) return 'initial ' + before.byteLength;
		inst.exports.growcall();
		return seen + ',' + inst.exports.mem.buffer.byteLength;
	})()`).String()
	if got != "0,131072,131072" {
		t.Fatalf("buffer lengths (old in the import, new in the import, new after) = %s", got)
	}
}

// WebAssembly.compile and WebAssembly.instantiate settle in tasks of the event
// loop, which keeps running while they are pending. instantiate reads the
// imports when it is given a Module, and once the bytes have compiled.
func TestWebAssemblyAsyncCompileAndInstantiate(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmImp", wasmImportModule)
	v, err := r.EvalAsync(`(async () => {
		const log = [];
		const imports = { m: { get f() { log.push('get f'); return x => x * 2; } } };
		const p = WebAssembly.instantiate(__wasmImp, imports);
		log.push('called');
		const { module, instance } = await p;
		log.push('call ' + instance.exports.call(21));
		const compiled = await WebAssembly.compile(new Uint8Array(__wasmImp));
		const p2 = WebAssembly.instantiate(compiled, imports);
		log.push('called with a module');
		const instance2 = await p2;
		log.push((module instanceof WebAssembly.Module) + ' ' + (instance2 instanceof WebAssembly.Instance) + ' ' + instance2.exports.call(5));
		try { await WebAssembly.compile(new Uint8Array(0)); log.push('empty compiled'); } catch (e) { log.push('empty ' + e.name); }
		try { await WebAssembly.instantiate(__wasmImp, { m: { f: 1 } }); log.push('linked'); } catch (e) { log.push('not callable ' + e.name); }
		try { await WebAssembly.instantiate(__wasmImp); log.push('no imports linked'); } catch (e) { log.push('no imports ' + e.name); }
		return log.join('; ');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	want := "called; get f; call 42; get f; called with a module; true true 10; empty CompileError; not callable LinkError; no imports TypeError"
	if got := v.String(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestWebAssemblySmoke(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	evalOrDie(t, r, `globalThis.__wasmBytes = new Uint8Array(`+wasmArrayLiteral(wasmAddModule)+`).buffer`)
	v := evalOrDie(t, r, `WebAssembly.validate(__wasmBytes)`)
	ok, err := v.Bool()
	if err != nil || !ok {
		t.Fatalf("validate = %v, %v", ok, err)
	}
	v = evalOrDie(t, r, `new WebAssembly.Instance(new WebAssembly.Module(__wasmBytes)).exports.add(20,22)`)
	n, err := v.Float64()
	if err != nil || n != 42 {
		t.Fatalf("add = %v, %v", n, err)
	}
	if got := evalOrDie(t, r, `WebAssembly.Module.exports(new WebAssembly.Module(__wasmBytes))[0].kind`).String(); got != "function" {
		t.Fatalf("export kind = %q", got)
	}
}

var wasmInfiniteModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 4, 1, 96, 0, 0, 3, 2, 1, 0, 7, 7, 1, 3, 114, 117, 110, 0, 0, 10, 9, 1, 7, 0, 3, 64, 12, 0, 11, 11}

func TestWebAssemblyEvalContextCancellation(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	if r.Engine() != "ekuma" {
		t.Skip("JavaScriptCore does not expose cancellation of native wasm")
	}
	wasmEvalBytes(t, r, "__wasmLoop", wasmInfiniteModule)
	evalOrDie(t, r, `globalThis.__loop = new WebAssembly.Instance(new WebAssembly.Module(__wasmLoop)).exports.run`)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := r.EvalWithContext(ctx, `__loop()`); done <- err }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("infinite wasm loop: got %v, want an error wrapping context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation timed out")
	}
	if _, err := r.Eval(`1+1`); !errors.Is(err, ramune.ErrAlreadyClosed) {
		t.Fatalf("Eval after the cancellation: got %v, want ErrAlreadyClosed", err)
	}
}

func TestWebAssemblyReentrancy(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmImp", wasmImportModule)
	wasmEvalBytes(t, r, "__wasmAdd", wasmAddModule)
	got := evalOrDie(t, r, `(()=>{
		const inner = new WebAssembly.Instance(new WebAssembly.Module(__wasmAdd));
		const outer = new WebAssembly.Instance(new WebAssembly.Module(__wasmImp), {m:{f:x=>inner.exports.add(x,1)}});
		return outer.exports.call(41);
	})()`).String()
	if got != "42" {
		t.Fatalf("re-entrant call = %q", got)
	}
}

func TestWebAssemblyTablesAndGlobals(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmAdd", wasmAddModule)
	got := evalOrDie(t, r, `(()=>{
		const f = new WebAssembly.Instance(new WebAssembly.Module(__wasmAdd)).exports.add;
		const t = new WebAssembly.Table({element:'anyfunc',initial:1});
		t.set(0,f);
		if(t.get(0)!==f)return 'identity';
		if(t.get(0)(20,22)!==42)return 'call';
		const g = new WebAssembly.Global({value:'i64',mutable:true},-2n);
		g.value = -9223372036854775808n;
		if(g.value !== -9223372036854775808n)return 'i64';
		return 'ok';
	})()`).String()
	if got != "ok" {
		t.Fatalf("tables/globals = %q", got)
	}
}

func TestWebAssemblyConstructorOrder(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	got := evalOrDie(t, r, `(()=>{
		const order=[];
		new WebAssembly.Global({
			get value(){order.push('value');return {toString(){order.push('value toString');return 'f64'}}},
			get mutable(){order.push('mutable');return false},
		},{valueOf(){order.push('valueOf')}});
		return order.join(',');
	})()`).String()
	if got != "mutable,value,value toString,valueOf" {
		t.Fatalf("global constructor order = %q", got)
	}
}

// wasmMultiResultModule imports m.f, a function of two i32 results, and
// exports call, which returns the first minus the second.
var wasmMultiResultModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 10, 2, 96, 0, 2, 127, 127, 96, 0, 1, 127, 2, 7, 1, 1, 109, 1, 102, 0, 0, 3, 2, 1, 1, 7, 8, 1, 4, 99, 97, 108, 108, 0, 1, 10, 7, 1, 5, 0, 16, 0, 107, 11}

// wasmCustomSectionModule has one custom section, named "na�me".
var wasmCustomSectionModule = []byte{0, 97, 115, 109, 1, 0, 0, 0, 0, 11, 7, 110, 97, 239, 191, 189, 109, 101, 1, 2, 3}

// TestWebAssemblyHostResultsAndSectionNames checks two steps of the JS API:
// a host function's several results come from iterating what it returns to
// the end before they are counted and converted, and customSections compares
// its DOMString argument, lone surrogates included, with the UTF-8 names.
func TestWebAssemblyHostResultsAndSectionNames(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()
	wasmEvalBytes(t, r, "__wasmMulti", wasmMultiResultModule)
	wasmEvalBytes(t, r, "__wasmCustom", wasmCustomSectionModule)
	got := evalOrDie(t, r, `(()=>{
		const order = [];
		const results = {
			[Symbol.iterator]() {
				order.push('iterator');
				let i = 0;
				return {
					get next() {
						order.push('next getter');
						return function() {
							const k = ++i;
							order.push('next ' + k);
							return {
								get done() { order.push('done ' + k); return k > 2; },
								get value() { order.push('value ' + k); return { valueOf() { order.push('valueOf ' + k); return k === 1 ? 10 : 3; } }; },
							};
						};
					},
				};
			},
		};
		const module = new WebAssembly.Module(__wasmMulti);
		const call = (f) => new WebAssembly.Instance(module, { m: { f } }).exports.call();
		const out = [call(() => results), order.join(',')];
		for (const wrong of [[1], [1, 2, 3], 5]) {
			try { call(() => wrong); out.push('no error'); } catch (e) { out.push(e.constructor.name); }
		}
		const custom = new WebAssembly.Module(__wasmCustom);
		out.push(WebAssembly.Module.customSections(custom, 'na�me').length);
		out.push(WebAssembly.Module.customSections(custom, 'na\uDC01me').length);
		try { WebAssembly.Module.customSections(custom, Symbol()); out.push('no error'); } catch (e) { out.push(e.constructor.name); }
		return out.join(' | ');
	})()`).String()
	want := "7 | iterator,next getter,next 1,done 1,value 1,next 2,done 2,value 2,next 3,done 3,valueOf 1,valueOf 2 | TypeError | TypeError | TypeError | 1 | 0 | TypeError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestWebAssemblyMaxExecutionTime(t *testing.T) {
	r, err := ramune.New(ramune.WithResourceLimits(ramune.ResourceLimits{MaxExecutionTime: 150 * time.Millisecond}))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if r.Engine() != "ekuma" {
		t.Skip("MaxExecutionTime is Ekuma-only")
	}
	wasmEvalBytes(t, r, "__wasmLoop", wasmInfiniteModule)
	evalOrDie(t, r, `globalThis.__loop = new WebAssembly.Instance(new WebAssembly.Module(__wasmLoop)).exports.run`)
	_, err = r.Eval(`__loop()`)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("infinite wasm loop: got %v, want an error wrapping context.DeadlineExceeded", err)
	}
}

func TestWebAssemblyCloseWhileRunning(t *testing.T) {
	r := newOrSkip(t)
	if r.Engine() != "ekuma" {
		r.Close()
		t.Skip("Close cancellation of native JSC wasm is outside the Ekuma integration")
	}
	wasmEvalBytes(t, r, "__wasmLoop", wasmInfiniteModule)
	evalOrDie(t, r, `globalThis.__loop = new WebAssembly.Instance(new WebAssembly.Module(__wasmLoop)).exports.run`)
	done := make(chan struct{})
	go func() { _, _ = r.Eval(`__loop()`); close(done) }()
	time.Sleep(80 * time.Millisecond)
	closed := make(chan struct{})
	go func() { _ = r.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hung while wasm ran")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("wasm evaluation did not stop")
	}
}

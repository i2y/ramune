//go:build !jsc

package ramune

import (
	"strings"
	"testing"
)

// The results V8 (Node v26.14.0) gives for the same scripts.
func TestStackTraceAPIAsV8(t *testing.T) {
	r, err := New()
	if err != nil {
		t.Skipf("New: %v", err)
	}
	defer r.Close()
	for _, tc := range []struct{ name, expr, want string }{
		{"stackTraceLimit", `(() => { const d = Object.getOwnPropertyDescriptor(Error, 'stackTraceLimit'); return [d.value, d.writable, d.enumerable, d.configurable].join(); })()`, "10,true,true,true"},
		{"captureStackTrace", `(() => { const d = Object.getOwnPropertyDescriptor(Error, 'captureStackTrace'); return [d.value.name, d.value.length, d.writable, d.enumerable, d.configurable].join(); })()`, "captureStackTrace,2,true,false,true"},
		{"invalid argument", `[1, 'x', null, undefined, true].map((v) => { try { Error.captureStackTrace(v); return 'ok'; } catch (e) { return e.name + ': ' + e.message; } }).join()`, strings.Repeat("TypeError: invalid_argument,", 4) + "TypeError: invalid_argument"},
		{"not extensible", `(() => { try { Error.captureStackTrace(Object.freeze({})); return 'ok'; } catch (e) { return e.message; } })()`, "Cannot define property stack, object is not extensible"},
		{"accessor", `(() => { const a = {}, b = {}; Error.captureStackTrace(a); Error.captureStackTrace(b); const da = Object.getOwnPropertyDescriptor(a, 'stack'), db = Object.getOwnPropertyDescriptor(b, 'stack'); return [da.get === db.get, da.set === db.set, JSON.stringify(da.get.name), da.get.length, da.set.length, da.enumerable, da.configurable, String(da.get.call({}))].join(); })()`, `true,true,"",0,1,false,true,undefined`},
		{"error accessor", `(() => { const e = new Error('x'); const o = {}; Error.captureStackTrace(o); e.stack = 's'; return Object.getOwnPropertyDescriptor(e, 'stack').get === Object.getOwnPropertyDescriptor(o, 'stack').get; })()`, "true"},
		// The first line is formatted when stack is first read.
		{"lazy header", `(() => { const o = { message: 'before' }; Error.captureStackTrace(o); o.message = 'after'; const first = o.stack.split('\n')[0]; o.message = 'third'; return first + '|' + o.stack.split('\n')[0]; })()`, "Error: after|Error: after"},
		{"headers", `[{}, { name: 'X' }, { message: 'm' }, { name: '', message: 'm' }, new TypeError('te'), function fn() {}].map((t) => { Error.captureStackTrace(t); return t.stack.split('\n')[0]; }).join('|')`, "Error|X|Error: m|m|TypeError: te|fn"},
		{"subclass name", `(() => { class MyError extends Error { constructor(m) { super(m); this.name = 'MyError'; } } return new MyError('boom').stack.split('\n')[0]; })()`, "MyError: boom"},
		{"frames", `(() => { function f() { const o = {}; Error.captureStackTrace(o); return o; } return f().stack.split('\n')[1].trim().split(' ')[1]; })()`, "f"},
		{"constructorOpt", `(() => { function inner() { const o = {}; Error.captureStackTrace(o, inner); return o.stack; } function outer() { const s = inner(); return s; } return outer().split('\n')[1].trim().split(' ')[1]; })()`, "outer"},
		{"constructorOpt class", `(() => { class MyErr extends Error { constructor(m) { super(m); Error.captureStackTrace(this, MyErr); } } function thrower() { const e = new MyErr('boom'); return e; } return thrower().stack.split('\n').slice(0, 2).map((l) => l.trim().split(' ').slice(0, 2).join(' ')).join('|'); })()`, "Error: boom|at thrower"},
		{"constructorOpt method", `(() => { const api = { query() { const h = {}; Error.captureStackTrace(h, api.query); return h.stack; } }; function callsQuery() { const s = api.query(); return s; } return callsQuery().split('\n')[1].trim().split(' ')[1]; })()`, "callsQuery"},
		{"constructorOpt not running", `(() => { function notCalled() {} const o = {}; Error.captureStackTrace(o, notCalled); return JSON.stringify(o.stack); })()`, `"Error"`},
		{"limit", `(() => { function f() { const o = { name: 'N', message: 'M' }; Error.captureStackTrace(o); return o; } const out = []; for (const limit of [1, 0, -5, 2.7, 'x']) { Error.stackTraceLimit = limit; out.push(String(f().stack).split('\n').length); } Error.stackTraceLimit = 10; return out.join(); })()`, "2,1,1,3,1"},
		{"recapture", `(() => { function first() { const o = {}; Error.captureStackTrace(o); return o; } const o = first(); const s1 = o.stack; function second() { Error.captureStackTrace(o); return o.stack; } return s1 !== second(); })()`, "true"},
		{"assignment", `(() => { const e = new Error('x'); e.stack = 42; const p = new Error('np'); p.stack = 'Error: np\n    at n (n:1:1)'; Object.setPrototypeOf(p, null); return [e.stack, Object.keys(e).length, p.stack.split('\n')[1]].join(); })()`, "42,0,    at n (n:1:1)"},
		{"prepareStackTrace", `(() => { let receiver, count; Error.prepareStackTrace = function (e, sites) { receiver = this; count = arguments.length; return 7; }; const v = new Error('x').stack; Error.prepareStackTrace = undefined; return [receiver === Error, count, v].join(); })()`, "true,2,7"},
		{"prepareStackTrace recursion", `(() => { Error.prepareStackTrace = function () { return 'outer:' + new Error('inner').stack.split('\n')[0]; }; const v = new Error('o').stack; Error.prepareStackTrace = undefined; return v; })()`, "outer:Error: inner"},
		{"prepareStackTrace throws", `(() => { Error.prepareStackTrace = function () { throw new Error('boom'); }; const e = new Error('t'); let first; try { e.stack; first = 'no throw'; } catch (x) { first = x.message; } Error.prepareStackTrace = undefined; return first + '|' + e.stack.split('\n')[0]; })()`, "boom|Error: t"},
		{"header throws", `(() => { const bad = { get name() { throw new Error('nm'); } }; Error.captureStackTrace(bad); return bad.stack.split('\n')[0]; })()`, "<error: Error: nm>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalString(t, r, tc.expr); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// depd (express, body-parser) reads the caller's file and position through
// Error.prepareStackTrace's CallSite objects.
func TestPrepareStackTraceCallSites(t *testing.T) {
	r, err := New()
	if err != nil {
		t.Skipf("New: %v", err)
	}
	defer r.Close()
	got := evalString(t, r, `(() => {
		function getStack() {
			const limit = Error.stackTraceLimit;
			const obj = {};
			const prep = Error.prepareStackTrace;
			Error.prepareStackTrace = (o, stack) => stack;
			Error.stackTraceLimit = Math.max(10, limit);
			Error.captureStackTrace(obj);
			const stack = obj.stack.slice(1);
			Error.prepareStackTrace = prep;
			Error.stackTraceLimit = limit;
			return stack;
		}
		function caller() { const s = getStack(); return s; }
		const site = caller()[0];
		const proto = Object.getPrototypeOf(site);
		const d = Object.getOwnPropertyDescriptor(proto, 'getFileName');
		return [site.getFunctionName(), typeof site.getFileName(), site.getLineNumber() > 0, site.getColumnNumber() > 0,
			site.isEval(), site.isNative(), site.isToplevel(), site.getTypeName(), site.toString().startsWith('caller ('),
			proto.constructor.name, d.writable, d.enumerable, d.configurable, Reflect.ownKeys(site).length].join();
	})()`)
	if want := "caller,string,true,true,false,false,true,,true,CallSite,false,false,false,0"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	got = evalString(t, r, `(() => {
		Error.prepareStackTrace = (e, s) => s;
		const sites = [1].map(function inMap() { return new Error().stack; })[0];
		const method = { m() { return new Error().stack; } }.m();
		Error.prepareStackTrace = undefined;
		const native = sites[1];
		return [native.getFunctionName(), native.getTypeName(), native.getMethodName(), native.getFileName(), native.getLineNumber(), native.isToplevel(),
			method[0].getTypeName(), method[0].getMethodName(), method[0].isToplevel()].join();
	})()`)
	if want := "map,Array,map,,,false,Object,m,false"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// Node's errors are formatted by Node's prepareStackTraceCallback, and the
// frames of Node's own functions are left out (hideStackFrames). path.posix
// is Node's lib/path.js on every platform (fs on Windows is not Node's yet).
func TestNodeErrorStackOnEkuma(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("New: %v", err)
	}
	defer r.Close()
	got := evalString(t, r, `(() => { try { require('path').posix.join({}); } catch (e) { return e.stack.split('\n').slice(0, 2).join('|'); } })()`)
	if !strings.HasPrefix(got, `TypeError [ERR_INVALID_ARG_TYPE]: The "path" argument must be of type string. Received an instance of Object|    at Object.join (node:path:`) {
		t.Fatalf("stack = %q", got)
	}
	if got := evalString(t, r, `require('vm').runInNewContext('typeof Error.captureStackTrace + typeof Error.stackTraceLimit')`); got != "functionnumber" {
		t.Fatalf("vm context: %q", got)
	}
	if got := evalString(t, r, `typeof globalThis.__ramuneStackTrace`); got != "undefined" {
		t.Fatalf("hooks left on the global: %q", got)
	}
}

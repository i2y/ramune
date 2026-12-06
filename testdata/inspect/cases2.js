// Second differential corpus. Kinds: { expr, opts } runs util.inspect (opts as
// an array is the legacy (showHidden, depth, colors) signature), { format }
// util.format, { formatWithOptions } util.formatWithOptions, { types } the
// util.types predicates that return true. Errors get fixed stacks.
var C = [];
function add(expr, opts) { C.push({ expr: expr, opts: opts === undefined ? null : opts }); }
function fmt(args) { C.push({ format: args }); }
function fwo(args) { C.push({ formatWithOptions: args }); }
function types(expr) { C.push({ types: expr }); }
function err(name, msg, frames) { return '(() => { const e = new ' + name + '(' + JSON.stringify(msg) + '); e.stack = ' + JSON.stringify(name + (msg ? ': ' + msg : '') + frames) + '; return e; })()'; }

// Functions and classes.
['(() => { const X = class {}; return X; })()', '(() => { const o = { m: class {} }; return o.m; })()', '(class {})',
 '(() => { class A {} class B extends A {} return B; })()',
 '(() => { function mixin(B) { return class extends B {}; } class Base {} return class M extends mixin(Base) {}; })()',
 '(() => { class A {} Object.defineProperty(A, "name", { value: "Renamed" }); return A; })()',
 '(() => { class A { static name = "Static"; } return A; })()', '(() => { class A { static x = 1; } return A; })()',
 '(() => { class A {} A.prop = { deep: { er: {} } }; return A; })()', 'Object.setPrototypeOf(class A {}, null)',
 '(() => { class F extends Function {} return new F("return 1"); })()', 'Object.setPrototypeOf(function f() {}, Object.prototype)',
 'Object.setPrototypeOf(function () {}, null)', 'Object.defineProperty(function f() {}, Symbol.toStringTag, { value: "Tagged" })',
 'async () => {}', '(async function* () {})', '({ async m() {} }).m', '({ *g() {} }).g', '({ async *ag() {} }).ag',
 'Object.getOwnPropertyDescriptor({ get x() { return 1; } }, "x").get', 'Symbol', 'Array', 'Promise', 'Map',
 '(function named() {}).bind(null)', 'Object.assign(() => {}, { a: { b: { c: {} } } })', 'Object.assign(function f() {}, { g() {} })',
 '(() => { class A { method() {} static s() {} } return [A.prototype.method, A.s]; })()',
 '(() => { const o = { f: function () {} }; return o.f; })()', '(() => { let fn; fn = () => {}; return fn; })()',
 '[function () {}, () => {}, async function () {}]'].forEach(function(e) { add(e); });
add('(() => { class A { constructor() { this.x = 1; } get g() { return 2; } m() {} } return new A(); })()', { showHidden: true });
add('function foo() {}', { showHidden: true });
add('(() => { class A {} return A; })()', { showHidden: true });

// Depth limits.
['({ a: { b: { c: { fn() {} } } } })', '({ a: { b: { c: function f() {} } } })', '({ a: { b: { c: new Date(0) } } })',
 '({ a: { b: { c: new Map([[1, 2]]) } } })', '({ a: { b: { c: new Map() } } })', '({ a: { b: { c: new Set([1]) } } })',
 '({ a: { b: { c: [1, 2] } } })', '({ a: { b: { c: new (class Foo { constructor() { this.x = 1; } })() } } })',
 '({ a: { b: { c: new (class Foo {})() } } })', '({ a: { b: { c: Object.create(null) } } })',
 '({ a: { b: { c: Object.assign(Object.create(null), { x: 1 }) } } })', '({ a: { b: { c: /re/g } } })',
 '({ a: { b: { c: new Uint8Array(2) } } })', '({ a: { b: { c: ' + err('Error', 'deep', '\n    at d (d:1:1)') + ' } } })',
 '({ a: { b: { c: { [Symbol.for("nodejs.util.inspect.custom")](d) { return "custom at " + d; } } } } })',
 '({ a: { b: { c: { [Symbol.toStringTag]: "T", x: 1 } } } })',
 '({ a: { b: { c: new (class Foo { get [Symbol.toStringTag]() { return "Bar"; } constructor() { this.x = 1; } })() } } })',
 '({ a: { b: { c: new String("boxed") } } })', '({ a: { b: { c: Object.assign(new Number(1), { p: 1 }) } } })',
 '({ a: { b: { c: (function () { return arguments; })(1) } } })', '({ a: { b: { c: new ArrayBuffer(2) } } })',
 '({ a: { b: { c: Promise.resolve(1) } } })', '({ a: { b: { c: new WeakMap() } } })'].forEach(function(e) { add(e); });
add('({ a: 1 })', { depth: -1 });
add('[]', { depth: -1 });
add('new Map([[1, { a: 1 }]])', { depth: 0 });
add('({ a: [{ b: 1 }] })', { depth: 1 });
add('({ a: { b: { c: { d: { e: {} } } } } })', { depth: null });
add('({ a: { b: { c: {} } } })', [false, 0]);
add('({ a: { b: 1 } })', [true]);

// Circular structures.
['(() => { const o = { name: "o" }; o.a = [o, { o }]; return o; })()', '(() => { const a = [1]; const b = [a]; a.push(b); return { a, b }; })()',
 '(() => { const m = new Map(); const o = { m }; m.set("o", o); return o; })()', '(() => { const s = new Set(); s.add(s); return s; })()',
 '(() => { const o = {}; o.o = o; return [o, o]; })()', '(() => { const o = { a: { b: { c: {} } } }; o.a.b.c.o = o; return o; })()',
 '(() => { const e = new Error("c"); e.stack = "Error: c\\n    at c (c:1:1)"; e.self = e; return e; })()',
 '(() => { const a = {}; const b = { a }; const c = { b }; a.c = c; return [a, b, c]; })()',
 '(() => { const o = {}; o.x = { y: { z: o } }; o.w = o.x; return o; })()'].forEach(function(e) { add(e); });

// Arrays and grouping.
['Array.from({ length: 8 }, (_, i) => "x".repeat(i))', 'Array.from({ length: 30 }, (_, i) => i % 3 ? i : "str" + i)',
 'Array.from({ length: 12 }, (_, i) => -i * 1.5)', 'Array.from({ length: 50 }, (_, i) => i ** 3)', '[1, , , 4, , 6]',
 'Object.assign(new Array(3), { 1: "b" })', 'new Array(200)', 'Array.from({ length: 101 }, (_, i) => i)', '[[]]', '[{}]', '[[[]]]',
 '["a\\nb"]', '["\'"]', '[\'"\']', 'Object.assign([1], { [Symbol.toStringTag]: "Arr" })',
 '(() => { const a = [1, 2]; Object.defineProperty(a, Symbol.toStringTag, { value: "Tagged" }); return a; })()',
 'Object.create(Array.prototype)', 'new (class MyArr extends Array {})(1, 2, 3)', 'Object.setPrototypeOf([1, 2], null)',
 'Array.from({ length: 7 }, () => "a".repeat(44))', 'Array.from({ length: 27 }, (_, i) => ({ id: i }))',
 'Array.from({ length: 16 }, (_, i) => [i, i * 2])', 'Array.from({ length: 10 }, (_, i) => i === 5 ? "long string ".repeat(5) : i)',
 '[1.5, -0, 0, NaN, -Infinity, 1e100, 5e-324]', '[true, false, null, undefined, 1n, Symbol("s")]'].forEach(function(e) { add(e); });
add('[1, 2]', { maxArrayLength: 0 });
add('new Set([1, 2, 3])', { maxArrayLength: 1 });
add('new Map([[1, 2], [3, 4]])', { maxArrayLength: 1 });
add('["abcdefghij", "klmnopqrstuvwxyz"]', { maxStringLength: 3 });
add('Array.from({ length: 6 }, (_, i) => i)', { breakLength: 3, compact: 3 });
add('new Map([["b", 1], ["a", 2]])', { sorted: true });
add('new Set(["b", "a", "c"])', { sorted: true });
add('({ b: 1, a: 2, c: 3 })', { sorted: function (a, b) { return a < b ? 1 : a > b ? -1 : 0; } });
add('Array.from({ length: 30 }, (_, i) => ({ k: i }))', { compact: false });
add('Array.from({ length: 30 }, (_, i) => i)', { compact: true });
add('[[1, [2, [3, [4]]]]]', { compact: 1 });
add('[1, 2, 3]', { breakLength: 0 });

// Objects and keys.
['({ "a b": 1, "1a": 2, a1: 3, "\\u00f1": 4, $_: 5, class: 6, _x: 7, "": 8 })', '({ [Symbol("a\'b")]: 1, [Symbol()]: 2, [Symbol.for("")]: 3 })',
 '({ 2: "b", 1: "a", x: "c", [-1]: "d", 1.5: "e" })', 'Object.freeze({ a: 1 })', '({ a: "x".repeat(70) })',
 '({ a: [1, 2, 3], b: { c: [4, 5, { d: 6 }] } })', '({ a: 1n, b: -0, c: 1e-7, d: 2 ** 64, e: -1e21 })', '({ a: undefined, b: null })',
 '({ [Symbol.iterator]: function* () {} })', '({ "key\\nwith newline": 1, "quote\'s": 2 })',
 '({ a: 1, b: 2, c: 3, d: 4 })', '({ a: { a: { a: 1, b: 2 }, b: 3 }, b: 4 })', '({ a: [], b: {}, c: new Map(), d: new Set() })',
 '({ get a() { return 1; }, set b(v) {}, get c() { return 2; }, set c(v) {} })',
 'Object.defineProperty({}, Symbol("hidden"), { value: 1, enumerable: false })',
 '({ toString() { return "x"; } })', '({ constructor: "fake" })', '({ constructor: { name: "Fake" } })',
 'Object.create({ constructor: function Ctor() {} })', 'Object.create(Object.create(null))',
 '(() => { function Legacy() { this.a = 1; } return new Legacy(); })()', '(() => { function Legacy() {} Legacy.prototype.p = 1; return new Legacy(); })()',
 '"str"', '"a\'b"', '"a\'b\\"c"', '"a\'b\\"c`d"', '"\\ud800x"', '"\\x7f\\u2028\\u00a0"', '"\\\\"', '"a\\tb\\rc\\bd\\fe\\vf"'].forEach(function(e) { add(e); });
add('Object.defineProperty({ v: 1 }, Symbol("hidden"), { value: 2, enumerable: false })', { showHidden: true });
add('"x".repeat(10)', { maxStringLength: 0 });
add('({ a: "x".repeat(20), b: "y".repeat(20), c: "z".repeat(20) })', { breakLength: 50 });
add('({ a: 1, b: { c: { d: 1 } } })', { compact: true });
add('({ a: 1 })', { compact: 0 });

// Errors (fixed stacks).
['(() => { const e = new Error("line1\\nline2"); e.stack = "Error: line1\\nline2\\n    at f (f:1:1)"; return e; })()',
 '(() => { const e = new Error("x"); e.stack = ""; return e; })()',
 '(() => { const e = new Error("m"); e.name = "Custom"; e.stack = "Custom: m\\n    at a (a:1:1)"; return e; })()',
 '(() => { class ValidationError extends Error { constructor(m) { super(m); this.name = "ValidationError"; } } const e = new ValidationError("bad"); e.stack = "ValidationError: bad\\n    at v (v:1:1)"; return e; })()',
 '(() => { const e = new Error("props"); e.stack = "Error: props\\n    at p (p:1:1)"; e.status = 404; e.details = { path: "/x", tries: [1, 2] }; return e; })()',
 '(() => { const c = new Error("inner"); c.stack = "Error: inner\\n    at a (x:1:1)\\n    at b (x:2:1)\\n    at c (x:3:1)"; const e = new Error("outer", { cause: c }); e.stack = "Error: outer\\n    at z (x:9:1)\\n    at b (x:2:1)\\n    at c (x:3:1)"; return e; })()',
 '(() => { const e = new Error("x", { cause: "str" }); e.stack = "Error: x\\n    at x (x:1:1)"; return e; })()',
 '(() => { const e = new Error("x", { cause: undefined }); e.stack = "Error: x\\n    at x (x:1:1)"; return e; })()',
 '(() => { const a = new Error("a"); a.stack = "Error: a\\n    at a (a:1:1)"; const b = new TypeError("b"); b.stack = "TypeError: b\\n    at b (b:1:1)"; const e = new AggregateError([a, b], "many"); e.stack = "AggregateError: many\\n    at m (m:1:1)"; return e; })()',
 '[[' + err('Error', 'nested twice', '\n    at n (n:1:1)\n    at m (m:2:2)') + ']]',
 'new Map([["k", ' + err('RangeError', 'in map', '\n    at r (r:1:1)') + ']])',
 '(() => { const e = new Error("orig"); e.stack = "Error: orig\\n    at a (a:1:1)"; Object.defineProperty(e, "message", { value: "changed", enumerable: true }); return e; })()',
 '(() => { const e = new Error("r"); e.stack = "Error: r\\n" + Array.from({ length: 12 }, () => "    at rec (r:1:1)").join("\\n"); return e; })()',
 '(() => { const e = new Error("r"); e.stack = "Error: r\\n" + Array.from({ length: 12 }, (_, i) => "    at " + (i % 2 ? "a" : "b") + " (r:1:1)").join("\\n"); return e; })()',
 '(() => { const e = new Error("tagged"); e.stack = "Error: tagged\\n    at t (t:1:1)"; Object.defineProperty(e, Symbol.toStringTag, { value: "Tag" }); return e; })()',
 '(() => { const e = new Error("np"); e.stack = "Error: np\\n    at n (n:1:1)"; Object.setPrototypeOf(e, null); return e; })()',
 '(() => { const e = new TypeError("t"); e.stack = "TypeError: t\\n    at t (t:1:1)"; e.name = "Other"; return e; })()',
 '(() => { const e = new Error("msg"); e.stack = "Error: msg\\n    at a (a:1:1)"; e.name = "Error"; return e; })()',
 '(() => { class E2 extends TypeError {} const e = new E2("sub"); e.stack = "TypeError: sub\\n    at s (s:1:1)"; return e; })()',
 '(() => { const e = new Error("no frames but name"); e.stack = "Error: no frames but name"; e.extra = 1; return e; })()',
 '(() => { const e = new Error("x"); e.stack = "Something else entirely\\n    at q (q:1:1)"; return e; })()',
 '({ e: ' + err('Error', 'in obj', '\n    at o (o:1:1)') + ', n: 1 })'].forEach(function(e) { add(e); });
add(err('Error', 'shown hidden', '\n    at h (h:1:1)'), { showHidden: true });
add(err('Error', 'compact false', '\n    at c (c:1:1)'), { compact: false });

// Collections and binary data.
['new Map([[{ a: 1 }, [1, 2]], [NaN, "nan"]])', 'new Map([["k", new Map([["k2", new Map([["k3", 1]])]])]])',
 'new Set([[1, 2], { a: new Set([1]) }])', 'new Float32Array([0.1, -0, Infinity])', 'new BigUint64Array(2)', 'new Uint8ClampedArray([300, -5])',
 'new Int8Array([-1, 127])', 'new Uint16Array(3).subarray(1)', 'new ArrayBuffer(0)', 'new ArrayBuffer(3, { maxByteLength: 8 })',
 '(() => { const b = new ArrayBuffer(4); b.transfer(); return b; })()', 'new SharedArrayBuffer(2)', 'new DataView(new ArrayBuffer(8), 2, 4)',
 'new Uint8Array(new ArrayBuffer(60))', 'Object.assign(new Map([[1, 2]]), { extra: true })', 'Object.assign(new Set(), { extra: true })',
 'new (class M2 extends Map {})()', 'new (class extends Set {})([1])', 'new (class TA extends Uint8Array {})(2)',
 'new Map([[1, "a"]]).entries()', 'new Set([1]).values()', '[1, 2][Symbol.iterator]()', '"ab"[Symbol.iterator]()', '"ab".matchAll(/a/g)',
 '(function* () {})()', '(async function* () {})()', 'new WeakRef({})'].forEach(function(e) { add(e); });
add('new Uint8Array(2)', { showHidden: true });
add('new ArrayBuffer(2)', { showHidden: true });
add('new Map([[1, 2]])', { showHidden: true });
add('new WeakMap()', { showHidden: true });
add('new Uint8Array(new ArrayBuffer(10))', { maxArrayLength: 3 });
add('new ArrayBuffer(10)', { maxArrayLength: 3 });

// Boxed primitives, promises, proxies and other objects.
['Object.assign(Object(Symbol("s")), { p: 1 })', 'Object.assign(Object(1n), { p: 1 })', 'new Number(NaN)', 'Object.assign(new Boolean(true), { x: 1 })',
 '(function () { return arguments; })(1, "a")', '(function () { return arguments; })()', 'Math', 'JSON', 'Reflect', 'Atomics',
 'new Proxy({ a: 1 }, {})', 'new Proxy([1, 2], {})', 'new Proxy(function f() {}, {})', 'Promise.resolve({ a: 1 })', 'new Promise(() => {})',
 '(() => { const p = Promise.reject(3); p.catch(() => {}); return p; })()', 'Object.assign(Promise.resolve(1), { x: 1 })',
 'new (class P extends Promise {})(() => {})', 'new (class D extends Date {})(0)', 'new (class R extends RegExp {})("x", "g")',
 'new Date(8.64e15 + 1)', 'new Date(-1)', 'Object.create(Date.prototype)', 'Symbol.for("")', 'Symbol("multi\\nline")',
 'Object.assign(new Date(NaN), { y: 2 })', '/a\\/b/', 'new RegExp("a/b")', '/[\\u{1F600}]/u', '/x/dgimsuy'].forEach(function(e) { add(e); });
add('new String("abc")', { showHidden: true });
add('new Proxy({ a: 1 }, {})', { showProxy: true });
add('Promise.resolve([1, { a: 2 }])', { depth: 0 });

// Colors and numeric separators.
add('({ s: "str", n: 1, b: true, u: undefined, nl: null, sym: Symbol("s"), big: 1n, d: new Date(0), re: /ab+c/gi, f: function f() {}, arr: [1, "a"], m: new Map([[1, 2]]), g: Object.defineProperty({}, "x", { get() { return 1; }, enumerable: true }) })', { colors: true });
add('(() => { const o = {}; o.o = o; return o; })()', { colors: true });
add(err('Error', 'colored', '\n    at c (c:1:1)'), { colors: true });
add('[/(?<name>a|b)+[c-e]\\d{2,3}(?=x)/g, /^\\s*$/m]', { colors: true });
add('[1234.5678, -1234567, 1234567n, 0.0001234, 123456789012]', { numericSeparator: true });
add('({ a: 12345, b: [1e21, 123456.789] })', { numericSeparator: true });

// util.format and util.formatWithOptions.
fmt(['%s', { [Symbol.toPrimitive]() { return 'prim'; } }]); fmt(['%s', new (class A { toString() { return 'A!'; } })()]);
fmt(['%s', [{ a: 1 }]]); fmt(['%s', new Number(5)]); fmt(['%s', Symbol('s')]); fmt(['%s', new (class B {})()]);
fmt(['%s', Object.assign(new TypeError('t'), { stack: 'TypeError: t\n    at t (t:1:1)' })]); fmt(['%s', { a: { b: { c: 1 } } }]);
fmt(['%s', new Set([1])]); fmt(['%s', Promise.resolve(2)]); fmt(['%s', /re/]); fmt(['%s', function () {}]); fmt(['%s', [1, [2, [3]]]]);
fmt(['%d', { valueOf() { return 42; } }]); fmt(['%d', '1e3']); fmt(['%d', '']); fmt(['%d', null]); fmt(['%d', undefined]); fmt(['%d', [5]]);
fmt(['%i', '42abc']); fmt(['%i', 1e21]); fmt(['%i', -0.5]); fmt(['%f', '1e3x']); fmt(['%f', -0]); fmt(['%f', null]);
fmt(['%j', { toJSON() { return 'J'; } }]); fmt(['%j', 1n]); fmt(['%j', undefined]); fmt(['%j', function () {}]); fmt(['%j', [undefined]]);
fmt(['%o', function foo() {}]); fmt(['%o', [1, { a: [2] }]]); fmt(['%o', 'str']); fmt(['%O', { a: { b: { c: { d: { e: 1 } } } } }]);
fmt(['%s', 'a', 'b']); fmt(['%%s', 'x']); fmt(['%', 'x']); fmt(['%z', 'x']); fmt(['a%sb%sc', 1]); fmt(['%s']); fmt(['%d %d', 1]);
fmt([Object.assign(new Error('first'), { stack: 'Error: first\n    at f (f:1:1)' }), 'x']); fmt(['%s%', 'a']); fmt(['%%%s%%', 'mid']);
fmt(['%c%s%c', 'color: red', 'x', 'color: blue']); fmt(['%s %j %d', 'a', { b: 1 }, '7', 'rest', { r: 1 }]); fmt([null, undefined, 'x']);
fmt(['%s', -0]); fmt(['%s', 1234567]); fmt(['%s', 'x'.repeat(5)]); fmt(['x', Symbol('y')]); fmt(['%s', { toString: null }]);
fwo([{ colors: true }, '%s %o', 'x', { a: 1 }]); fwo([{ numericSeparator: true }, '%d %i %s', 1234567, 7654321, 1234.5678]);
fwo([{ compact: false }, { a: 1 }]); fwo([{ depth: 0 }, '%O', { a: { b: 1 } }]); fwo([{ colors: true }, 1, 'two', null]);
fwo([{ breakLength: 10 }, { aaaa: 1, bbbb: 2, cccc: 3 }]);

// util.types.
['new Map()', 'new Set()', 'new WeakMap()', 'new WeakSet()', 'new Date()', '/x/', 'Promise.resolve()', '({ then() {} })',
 'async () => {}', 'function* () {}', 'async function* () {}', '(function* () {})()', 'new Map().keys()', 'new Set().entries()',
 '[][Symbol.iterator]()', 'new Uint8Array(1)', 'new Float64Array(1)', 'new BigInt64Array(1)', 'new DataView(new ArrayBuffer(1))',
 'new ArrayBuffer(1)', 'new SharedArrayBuffer(1)', 'new Number(1)', 'new String("")', 'new Boolean(false)', 'Object(Symbol())', 'Object(1n)',
 '(function () { return arguments; })()', 'new Error()', 'new (class E extends Error {})()', 'Object.create(Error.prototype)',
 'Object.create(Map.prototype)', 'new (class M extends Map {})()', 'Object.create(Promise.prototype)', 'new Proxy({}, {})',
 '({ [Symbol.toStringTag]: "Map" })', 'function () {}', '[]', 'null', '1'].forEach(function(e) { types(e); });

if (typeof module !== 'undefined') module.exports = C; else globalThis.__cases = C;

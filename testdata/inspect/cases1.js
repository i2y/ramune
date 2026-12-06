// Differential cases for util.inspect and util.format: each is an expression
// evaluated in a fresh function scope, and options for inspect. Errors get a
// fixed stack so that engine stack frames do not differ.
var C = [];
function add(expr, opts) { C.push({ expr: expr, opts: opts || null }); }
function fmt(args) { C.push({ format: args }); }

// Primitives and strings.
['undefined', 'null', 'true', 'false', '0', '-0', '1.5', '-1e21', '1e21', 'NaN', 'Infinity', '-Infinity',
 '123456789', '0.1+0.2', '2**53', '10n', '-123456789012345678901234567890n', 'Symbol()', 'Symbol("a b")',
 'Symbol.iterator', 'Symbol.for("x")', '""', '"a"', '"it\'s"', '"say \\"hi\\""', '"both \' and \\""',
 '"both \' \\" and `"', '"line\\nbreak"', '"tab\\there"', '"\\u0000\\u0007\\u001b"', '"\\u00e9\\u4e2d"',
 '"\\ud83d\\ude00"', '"\\ud800"', '"x".repeat(200)', '"a\\nb\\nc\\nd".repeat(5)'].forEach(function(e) { add(e); });
add('1234567.891', { numericSeparator: true });
add('-1234567n', { numericSeparator: true });
add('"x".repeat(50)', { maxStringLength: 10 });
add('["x".repeat(30)]', { maxStringLength: 4 });

// Arrays.
['[]', '[1, 2, 3]', '[,]', '[1, , 3]', '[, , , 4]', 'new Array(5)', '[[1, [2, [3, [4, [5]]]]]]',
 'Array.from({ length: 120 }, (_, i) => i)', 'Array.from({ length: 30 }, (_, i) => "item" + i)',
 'Array.from({ length: 7 }, (_, i) => ({ i: i }))', 'Object.assign([1, 2], { extra: true })',
 '(() => { const a = [1]; a[-1] = 2; a.x = 3; return a; })()', '[undefined, null, NaN]',
 '(() => { const a = [1, 2]; a.push(a); return a; })()', '[function f() {}, class A {}]',
 'Array.from({ length: 26 }, (_, i) => String.fromCharCode(97 + i).repeat(i % 5 + 1))',
 'Array.from({ length: 101 }, () => 0)'].forEach(function(e) { add(e); });
add('Array.from({ length: 10 }, (_, i) => i)', { maxArrayLength: 3 });
add('[1, [2, [3]]]', { depth: 0 });
add('Array.from({ length: 30 }, (_, i) => i * 1000)', { compact: false });
add('Array.from({ length: 30 }, (_, i) => i)', { breakLength: 40 });

// Objects.
['({})', '({ a: 1 })', '({ a: 1, b: "two", c: [3], d: { e: { f: { g: { h: 1 } } } } })',
 '({ "a-b": 1, "0": 2, "valid_id": 3, "": 4, "with space": 5, "1e3": 6, "__proto__x": 7 })',
 '({ [Symbol("s")]: 1, [Symbol.iterator]: 2 })', 'Object.create(null)', '(() => { const o = Object.create(null); o.x = 1; return o; })()',
 '({ get a() { return 1; } })', '({ set a(v) {} })', '({ get a() { return 1; }, set a(v) {} })',
 '(() => { const o = { a: 1 }; o.self = o; return o; })()', '(() => { const a = {}; const b = { a: a }; a.b = b; return [a, b]; })()',
 '({ f() {}, g: function () {}, h: () => {}, i: async function () {}, j: function* () {} })',
 'Object.defineProperty({}, "hidden", { value: 1, enumerable: false })',
 '({ a: { b: { c: {} } } })', '({ a: [{ b: [{ c: [{}] }] }] })',
 '({ [Symbol.toStringTag]: "Tagged", x: 1 })', 'new (class Foo { constructor() { this.x = 1; } })()',
 'new (class Foo { get [Symbol.toStringTag]() { return "Bar"; } })()', 'new (class extends Array {})(3)',
 'new (class Foo extends Map {})([[1, 2]])', 'new (class Foo {})()', 'Object.create({ inherited: 1 })',
 '(() => { function F() {} F.prototype = null; return new F(); })()',
 '(() => { class A {} const a = new A(); Object.setPrototypeOf(a, null); return a; })()',
 '({ a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8, i: 9, j: 10, k: 11, l: 12, m: 13, n: 14, o: 15, p: 16, q: 17, r: 18, s: 19, t: 20, u: 21, v: 22, w: 23, x: 24, y: 25, z: 26 })',
 '({ longPropertyNameNumberOne: "some value", longPropertyNameNumberTwo: "another value", third: 3 })'].forEach(function(e) { add(e); });
add('({ a: { b: { c: { d: { e: 1 } } } } })', { depth: Infinity });
add('({ a: { b: { c: { d: 1 } } } })', { depth: 1 });
add('({ b: 1, a: 2, c: { z: 1, y: 2 } })', { sorted: true });
add('Object.defineProperty({ v: 1 }, "hidden", { value: 2, enumerable: false })', { showHidden: true });
add('({ get a() { return 1; } })', { getters: true });
add('({ get a() { return null; } })', { getters: true });
add('({ get a() { return { x: 1 }; } })', { getters: true });
add('({ get a() { throw new Error("boom"); } })', { getters: true });
add('({ get a() { return 1; }, set a(v) {}, get b() { return 2; } })', { getters: 'set' });
add('({ get a() { return 1; }, set a(v) {}, get b() { return 2; } })', { getters: 'get' });
add('({ a: 1, b: { c: 2 } })', { compact: false });
add('({ a: 1, b: { c: 2 } })', { compact: 1 });
add('({ a: "x".repeat(60), b: "y".repeat(60) })', { breakLength: Infinity });
add('({ [Symbol.for("nodejs.util.inspect.custom")]() { return "CUSTOM"; } })');
add('({ [Symbol.for("nodejs.util.inspect.custom")]() { return { replaced: true }; } })');
add('({ inner: { [Symbol.for("nodejs.util.inspect.custom")](depth, options) { return "depth=" + depth; } } })');
add('({ [Symbol.for("nodejs.util.inspect.custom")]() { return "CUSTOM"; } })', { customInspect: false });

// Collections and binary data.
['new Map()', 'new Map([[1, "a"], ["b", { c: 2 }]])', 'new Set()', 'new Set([1, "two", [3]])',
 'new Map([[new Map([[1, 2]]), new Set([3])]])', 'new WeakMap()', 'new WeakSet()',
 'new Uint8Array([1, 2, 3])', 'new Float64Array([1.5, -0, NaN])', 'new BigInt64Array([1n, -1n])',
 'new Uint8Array(200)', 'new ArrayBuffer(4)', 'new Uint8Array([1, 2, 3, 4]).buffer', 'new DataView(new ArrayBuffer(3))',
 'Object.assign(new Uint8Array(2), { x: 1 })', 'new Int16Array(0)',
 '(() => { const m = new Map(); m.set(m, m); return m; })()', 'new Map(Array.from({ length: 120 }, (_, i) => [i, i]))',
 'new Set(Array.from({ length: 120 }, (_, i) => i))'].forEach(function(e) { add(e); });
add('new Map([[1, { a: { b: {} } }]])', { depth: 0 });
add('new Uint8Array(20)', { maxArrayLength: 5 });

// Dates, RegExps, boxed primitives, functions, errors.
['new Date(0)', 'new Date(NaN)', 'new Date(Date.UTC(2020, 1, 29, 12, 30, 45, 678))',
 'Object.assign(new Date(0), { x: 1 })', '/ab+c/gi', '/[/]\\d/y', 'new RegExp("")', 'Object.assign(/x/, { y: 1 })',
 'new Number(3)', 'new Number(-0)', 'new String("abc")', 'new Boolean(false)', 'Object(Symbol("s"))', 'Object(10n)',
 'Object.assign(new String("ab"), { x: 1 })', 'function namedFn() {}', '(function () {})', '(() => {})',
 'async function af() {}', 'function* gf() {}', 'async function* agf() {}', 'class Klass {}', 'class extends Object {}',
 '(class Sub extends Error {})', 'Object.assign(function withProps() {}, { a: 1 })', 'Math.max', 'Function.prototype',
 '(function () {}).bind(null)', 'Object.defineProperty(function f() {}, "name", { value: "renamed" })',
 'Object.defineProperty(function f() {}, "name", { value: "" })', 'Object.setPrototypeOf(function f() {}, null)',
 '(() => { const e = new Error("msg"); e.stack = "Error: msg\\n    at fixed (file.js:1:1)"; return e; })()',
 '(() => { const e = new TypeError("bad"); e.stack = "TypeError: bad\\n    at x (y.js:2:3)"; return e; })()',
 '(() => { const e = new Error("with props"); e.stack = "Error: with props\\n    at a (b:1:1)"; e.code = "E_CODE"; e.extra = { n: 1 }; return e; })()',
 '(() => { const c = new Error("inner"); c.stack = "Error: inner\\n    at c (c:1:1)"; const e = new Error("outer", { cause: c }); e.stack = "Error: outer\\n    at o (o:1:1)"; return e; })()',
 '(() => { const e = new Error("no stack"); e.stack = undefined; return e; })()',
 '(() => { const e = new Error("custom name"); e.name = "MyError"; e.stack = "MyError: custom name\\n    at m (m:1:1)"; return e; })()',
 '(() => { class MyErr extends Error {} const e = new MyErr("sub"); e.stack = "Error: sub\\n    at s (s:1:1)"; return e; })()',
 '(() => { const e = new AggregateError([new Error("a")], "agg"); e.stack = "AggregateError: agg\\n    at g (g:1:1)"; e.errors[0].stack = "Error: a\\n    at a (a:1:1)"; return e; })()',
 '(() => { const e = new Error(""); e.stack = "Error\\n    at e (e:1:1)"; return e; })()',
 '(() => { const e = new RangeError("r"); e.stack = "RangeError: r"; return [e]; })()',
 '({ err: (() => { const e = new Error("nested"); e.stack = "Error: nested\\n    at n (n:1:1)"; return e; })() })',
 'Object.create(Error.prototype)'].forEach(function(e) { add(e); });

// Colors and other options.
add('({ a: 1, b: "s", c: null, d: undefined, e: true, f: Symbol("x"), g: 10n, h: [1], i: new Date(0), j: /r/ })', { colors: true });
add('[1, "a", null]', { colors: true, compact: false });
add('new Map([["k", 1]])', { colors: true });

// util.format.
fmt(['%s', 'str']); fmt(['%s', 42]); fmt(['%s', { a: 1 }]); fmt(['%s', [1, [2]]]); fmt(['%s', 10n]); fmt(['%s', Symbol('s')]);
fmt(['%s', null]); fmt(['%s', undefined]); fmt(['%s', -0]); fmt(['%s', Object.assign(new Error('e'), { stack: 'Error: e\n    at f (f:1:1)' })]);
fmt(['%d', '42']); fmt(['%d', 42.5]); fmt(['%d', '0x10']); fmt(['%d', {}]); fmt(['%d', 10n]); fmt(['%d', -0]);
fmt(['%i', 42.9]); fmt(['%i', '-7.5']); fmt(['%i', 10n]); fmt(['%f', '3.25']); fmt(['%f', 'abc']); fmt(['%f', 10n]);
fmt(['%j', { a: 1 }]); fmt(['%j', 'str']); fmt(['%o', { a: [1, 2] }]); fmt(['%O', { a: { b: { c: { d: 1 } } } }]);
fmt(['%c styled', 'color: red']); fmt(['100%']); fmt(['%% %s', 'x']); fmt(['%s %s', 'only one']); fmt(['%x', 1]);
fmt(['a', 'b', 1, { c: 2 }]); fmt([1, 2, '3']); fmt([{ a: 1 }, 'b']); fmt(['%s', 'a', 'extra', { o: 1 }]); fmt([]);
fmt(['%s:%s', 'a']); fmt(['%', 1]); fmt(['%s', function f() {}]); fmt(['%s', class A {}]); fmt(['%s', new Date(0)]);
fmt(['%s', Object.create(null)]); fmt(['%s', new Map([[1, 2]])]); fmt(['%d', Symbol('s')]); fmt(['%s', 'x'.repeat(3)]);
fmt(['%O', 'str']); fmt(['%o', 'str']); fmt(['%s', { toString() { return 'custom toString'; } }]);
fmt(['%s', new (class Foo { toString() { return 'Foo!'; } })()]);

if (typeof module !== 'undefined') module.exports = C; else globalThis.__cases = C;

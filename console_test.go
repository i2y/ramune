package ramune

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type inspectNodeCase struct {
	name       string
	expr       string
	opts       string
	formatArgs string
	node       string
}

var inspectNodeCases = []inspectNodeCase{
	{name: "case 0", expr: "undefined", opts: "", node: "undefined"},
	{name: "case 1", expr: "null", opts: "", node: "null"},
	{name: "case 2", expr: "true", opts: "", node: "true"},
	{name: "case 3", expr: "false", opts: "", node: "false"},
	{name: "case 4", expr: "0", opts: "", node: "0"},
	{name: "case 5", expr: "-0", opts: "", node: "-0"},
	{name: "case 6", expr: "1.5", opts: "", node: "1.5"},
	{name: "case 7", expr: "-1e21", opts: "", node: "-1e+21"},
	{name: "case 8", expr: "1e21", opts: "", node: "1e+21"},
	{name: "case 9", expr: "NaN", opts: "", node: "NaN"},
	{name: "case 10", expr: "Infinity", opts: "", node: "Infinity"},
	{name: "case 11", expr: "-Infinity", opts: "", node: "-Infinity"},
	{name: "case 12", expr: "123456789", opts: "", node: "123456789"},
	{name: "case 13", expr: "0.1+0.2", opts: "", node: "0.30000000000000004"},
	{name: "case 14", expr: "2**53", opts: "", node: "9007199254740992"},
	{name: "case 15", expr: "10n", opts: "", node: "10n"},
	{name: "case 16", expr: "-123456789012345678901234567890n", opts: "", node: "-123456789012345678901234567890n"},
	{name: "case 17", expr: "Symbol()", opts: "", node: "Symbol()"},
	{name: "case 18", expr: "Symbol(\"a b\")", opts: "", node: "Symbol(a b)"},
	{name: "case 19", expr: "Symbol.iterator", opts: "", node: "Symbol(Symbol.iterator)"},
	{name: "case 20", expr: "Symbol.for(\"x\")", opts: "", node: "Symbol(x)"},
	{name: "case 21", expr: "\"\"", opts: "", node: "''"},
	{name: "case 22", expr: "\"a\"", opts: "", node: "'a'"},
	{name: "case 23", expr: "\"it's\"", opts: "", node: "\"it's\""},
	{name: "case 24", expr: "\"say \\\"hi\\\"\"", opts: "", node: "'say \"hi\"'"},
	{name: "case 25", expr: "\"both ' and \\\"\"", opts: "", node: "`both ' and \"`"},
	{name: "case 26", expr: "\"both ' \\\" and `\"", opts: "", node: "'both \\' \" and `'"},
	{name: "case 27", expr: "\"line\\nbreak\"", opts: "", node: "'line\\nbreak'"},
	{name: "case 28", expr: "\"tab\\there\"", opts: "", node: "'tab\\there'"},
	{name: "case 29", expr: "\"\\u0000\\u0007\\u001b\"", opts: "", node: "'\\x00\\x07\\x1B'"},
	{name: "case 30", expr: "\"\\u00e9\\u4e2d\"", opts: "", node: "'é中'"},
	{name: "case 31", expr: "\"\\ud83d\\ude00\"", opts: "", node: "'😀'"},
	{name: "case 32", expr: "\"\\ud800\"", opts: "", node: "'\\ud800'"},
	{name: "case 33", expr: "\"x\".repeat(200)", opts: "", node: "'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx'"},
	{name: "case 34", expr: "\"a\\nb\\nc\\nd\".repeat(5)", opts: "", node: "'a\\nb\\nc\\nda\\nb\\nc\\nda\\nb\\nc\\nda\\nb\\nc\\nda\\nb\\nc\\nd'"},
	{name: "case 35", expr: "1234567.891", opts: "{\"numericSeparator\":true}", node: "1_234_567.891"},
	{name: "case 36", expr: "-1234567n", opts: "{\"numericSeparator\":true}", node: "-1_234_567n"},
	{name: "case 37", expr: "\"x\".repeat(50)", opts: "{\"maxStringLength\":10}", node: "'xxxxxxxxxx'... 40 more characters"},
	{name: "case 38", expr: "[\"x\".repeat(30)]", opts: "{\"maxStringLength\":4}", node: "[ 'xxxx'... 26 more characters ]"},
	{name: "case 39", expr: "[]", opts: "", node: "[]"},
	{name: "case 40", expr: "[1, 2, 3]", opts: "", node: "[ 1, 2, 3 ]"},
	{name: "case 41", expr: "[,]", opts: "", node: "[ <1 empty item> ]"},
	{name: "case 42", expr: "[1, , 3]", opts: "", node: "[ 1, <1 empty item>, 3 ]"},
	{name: "case 43", expr: "[, , , 4]", opts: "", node: "[ <3 empty items>, 4 ]"},
	{name: "case 44", expr: "new Array(5)", opts: "", node: "[ <5 empty items> ]"},
	{name: "case 45", expr: "[[1, [2, [3, [4, [5]]]]]]", opts: "", node: "[ [ 1, [ 2, [Array] ] ] ]"},
	{name: "case 46", expr: "Array.from({ length: 120 }, (_, i) => i)", opts: "", node: "[\n   0,  1,  2,  3,  4,  5,  6,  7,  8,  9, 10, 11,\n  12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23,\n  24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35,\n  36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47,\n  48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59,\n  60, 61, 62, 63, 64, 65, 66, 67, 68, 69, 70, 71,\n  72, 73, 74, 75, 76, 77, 78, 79, 80, 81, 82, 83,\n  84, 85, 86, 87, 88, 89, 90, 91, 92, 93, 94, 95,\n  96, 97, 98, 99,\n  ... 20 more items\n]"},
	{name: "case 47", expr: "Array.from({ length: 30 }, (_, i) => \"item\" + i)", opts: "", node: "[\n  'item0',  'item1',  'item2',\n  'item3',  'item4',  'item5',\n  'item6',  'item7',  'item8',\n  'item9',  'item10', 'item11',\n  'item12', 'item13', 'item14',\n  'item15', 'item16', 'item17',\n  'item18', 'item19', 'item20',\n  'item21', 'item22', 'item23',\n  'item24', 'item25', 'item26',\n  'item27', 'item28', 'item29'\n]"},
	{name: "case 48", expr: "Array.from({ length: 7 }, (_, i) => ({ i: i }))", opts: "", node: "[\n  { i: 0 }, { i: 1 },\n  { i: 2 }, { i: 3 },\n  { i: 4 }, { i: 5 },\n  { i: 6 }\n]"},
	{name: "case 49", expr: "Object.assign([1, 2], { extra: true })", opts: "", node: "[ 1, 2, extra: true ]"},
	{name: "case 50", expr: "(() => { const a = [1]; a[-1] = 2; a.x = 3; return a; })()", opts: "", node: "[ 1, '-1': 2, x: 3 ]"},
	{name: "case 51", expr: "[undefined, null, NaN]", opts: "", node: "[ undefined, null, NaN ]"},
	{name: "case 52", expr: "(() => { const a = [1, 2]; a.push(a); return a; })()", opts: "", node: "<ref *1> [ 1, 2, [Circular *1] ]"},
	{name: "case 53", expr: "[function f() {}, class A {}]", opts: "", node: "[ [Function: f], [class A] ]"},
	{name: "case 54", expr: "Array.from({ length: 26 }, (_, i) => String.fromCharCode(97 + i).repeat(i % 5 + 1))", opts: "", node: "[\n  'a',     'bb',    'ccc',   'dddd',\n  'eeeee', 'f',     'gg',    'hhh',\n  'iiii',  'jjjjj', 'k',     'll',\n  'mmm',   'nnnn',  'ooooo', 'p',\n  'qq',    'rrr',   'ssss',  'ttttt',\n  'u',     'vv',    'www',   'xxxx',\n  'yyyyy', 'z'\n]"},
	{name: "case 55", expr: "Array.from({ length: 101 }, () => 0)", opts: "", node: "[\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0,\n  ... 1 more item\n]"},
	{name: "case 56", expr: "Array.from({ length: 10 }, (_, i) => i)", opts: "{\"maxArrayLength\":3}", node: "[ 0, 1, 2, ... 7 more items ]"},
	{name: "case 57", expr: "[1, [2, [3]]]", opts: "{\"depth\":0}", node: "[ 1, [Array] ]"},
	{name: "case 58", expr: "Array.from({ length: 30 }, (_, i) => i * 1000)", opts: "{\"compact\":false}", node: "[\n  0,\n  1000,\n  2000,\n  3000,\n  4000,\n  5000,\n  6000,\n  7000,\n  8000,\n  9000,\n  10000,\n  11000,\n  12000,\n  13000,\n  14000,\n  15000,\n  16000,\n  17000,\n  18000,\n  19000,\n  20000,\n  21000,\n  22000,\n  23000,\n  24000,\n  25000,\n  26000,\n  27000,\n  28000,\n  29000\n]"},
	{name: "case 59", expr: "Array.from({ length: 30 }, (_, i) => i)", opts: "{\"breakLength\":40}", node: "[\n   0,  1,  2,  3,  4,  5,  6,  7,  8,\n   9, 10, 11, 12, 13, 14, 15, 16, 17,\n  18, 19, 20, 21, 22, 23, 24, 25, 26,\n  27, 28, 29\n]"},
	{name: "case 60", expr: "({})", opts: "", node: "{}"},
	{name: "case 61", expr: "({ a: 1 })", opts: "", node: "{ a: 1 }"},
	{name: "case 62", expr: "({ a: 1, b: \"two\", c: [3], d: { e: { f: { g: { h: 1 } } } } })", opts: "", node: "{ a: 1, b: 'two', c: [ 3 ], d: { e: { f: [Object] } } }"},
	{name: "case 63", expr: "({ \"a-b\": 1, \"0\": 2, \"valid_id\": 3, \"\": 4, \"with space\": 5, \"1e3\": 6, \"__proto__x\": 7 })", opts: "", node: "{\n  '0': 2,\n  'a-b': 1,\n  valid_id: 3,\n  '': 4,\n  'with space': 5,\n  '1e3': 6,\n  __proto__x: 7\n}"},
	{name: "case 64", expr: "({ [Symbol(\"s\")]: 1, [Symbol.iterator]: 2 })", opts: "", node: "{ Symbol(s): 1, Symbol(Symbol.iterator): 2 }"},
	{name: "case 65", expr: "Object.create(null)", opts: "", node: "[Object: null prototype] {}"},
	{name: "case 66", expr: "(() => { const o = Object.create(null); o.x = 1; return o; })()", opts: "", node: "[Object: null prototype] { x: 1 }"},
	{name: "case 67", expr: "({ get a() { return 1; } })", opts: "", node: "{ a: [Getter] }"},
	{name: "case 68", expr: "({ set a(v) {} })", opts: "", node: "{ a: [Setter] }"},
	{name: "case 69", expr: "({ get a() { return 1; }, set a(v) {} })", opts: "", node: "{ a: [Getter/Setter] }"},
	{name: "case 70", expr: "(() => { const o = { a: 1 }; o.self = o; return o; })()", opts: "", node: "<ref *1> { a: 1, self: [Circular *1] }"},
	{name: "case 71", expr: "(() => { const a = {}; const b = { a: a }; a.b = b; return [a, b]; })()", opts: "", node: "[\n  <ref *1> { b: { a: [Circular *1] } },\n  <ref *2> { a: <ref *1> { b: [Circular *2] } }\n]"},
	{name: "case 72", expr: "({ f() {}, g: function () {}, h: () => {}, i: async function () {}, j: function* () {} })", opts: "", node: "{\n  f: [Function: f],\n  g: [Function: g],\n  h: [Function: h],\n  i: [AsyncFunction: i],\n  j: [GeneratorFunction: j]\n}"},
	{name: "case 73", expr: "Object.defineProperty({}, \"hidden\", { value: 1, enumerable: false })", opts: "", node: "{}"},
	{name: "case 74", expr: "({ a: { b: { c: {} } } })", opts: "", node: "{ a: { b: { c: {} } } }"},
	{name: "case 75", expr: "({ a: [{ b: [{ c: [{}] }] }] })", opts: "", node: "{ a: [ { b: [Array] } ] }"},
	{name: "case 76", expr: "({ [Symbol.toStringTag]: \"Tagged\", x: 1 })", opts: "", node: "{ x: 1, Symbol(Symbol.toStringTag): 'Tagged' }"},
	{name: "case 77", expr: "new (class Foo { constructor() { this.x = 1; } })()", opts: "", node: "Foo { x: 1 }"},
	{name: "case 78", expr: "new (class Foo { get [Symbol.toStringTag]() { return \"Bar\"; } })()", opts: "", node: "Foo [Bar] {}"},
	{name: "case 79", expr: "new (class extends Array {})(3)", opts: "", node: "[ <3 empty items> ]"},
	{name: "case 80", expr: "new (class Foo extends Map {})([[1, 2]])", opts: "", node: "Foo(1) [Map] { 1 => 2 }"},
	{name: "case 81", expr: "new (class Foo {})()", opts: "", node: "Foo {}"},
	{name: "case 82", expr: "Object.create({ inherited: 1 })", opts: "", node: "{}"},
	{name: "case 83", expr: "(() => { function F() {} F.prototype = null; return new F(); })()", opts: "", node: "{}"},
	{name: "case 84", expr: "(() => { class A {} const a = new A(); Object.setPrototypeOf(a, null); return a; })()", opts: "", node: "[A: null prototype] {}"},
	{name: "case 85", expr: "({ a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8, i: 9, j: 10, k: 11, l: 12, m: 13, n: 14, o: 15, p: 16, q: 17, r: 18, s: 19, t: 20, u: 21, v: 22, w: 23, x: 24, y: 25, z: 26 })", opts: "", node: "{\n  a: 1,\n  b: 2,\n  c: 3,\n  d: 4,\n  e: 5,\n  f: 6,\n  g: 7,\n  h: 8,\n  i: 9,\n  j: 10,\n  k: 11,\n  l: 12,\n  m: 13,\n  n: 14,\n  o: 15,\n  p: 16,\n  q: 17,\n  r: 18,\n  s: 19,\n  t: 20,\n  u: 21,\n  v: 22,\n  w: 23,\n  x: 24,\n  y: 25,\n  z: 26\n}"},
	{name: "case 86", expr: "({ longPropertyNameNumberOne: \"some value\", longPropertyNameNumberTwo: \"another value\", third: 3 })", opts: "", node: "{\n  longPropertyNameNumberOne: 'some value',\n  longPropertyNameNumberTwo: 'another value',\n  third: 3\n}"},
	{name: "case 87", expr: "({ a: { b: { c: { d: { e: 1 } } } } })", opts: "{\"depth\":null}", node: "{\n  a: {\n    b: { c: { d: { e: 1 } } }\n  }\n}"},
	{name: "case 88", expr: "({ a: { b: { c: { d: 1 } } } })", opts: "{\"depth\":1}", node: "{ a: { b: [Object] } }"},
	{name: "case 89", expr: "({ b: 1, a: 2, c: { z: 1, y: 2 } })", opts: "{\"sorted\":true}", node: "{ a: 2, b: 1, c: { y: 2, z: 1 } }"},
	{name: "case 90", expr: "Object.defineProperty({ v: 1 }, \"hidden\", { value: 2, enumerable: false })", opts: "{\"showHidden\":true}", node: "{ v: 1, [hidden]: 2 }"},
	{name: "case 91", expr: "({ get a() { return 1; } })", opts: "{\"getters\":true}", node: "{ a: [Getter: 1] }"},
	{name: "case 92", expr: "({ get a() { return null; } })", opts: "{\"getters\":true}", node: "{ a: [Getter: null] }"},
	{name: "case 93", expr: "({ get a() { return { x: 1 }; } })", opts: "{\"getters\":true}", node: "{ a: [Getter] { x: 1 } }"},
	{name: "case 94", expr: "({ get a() { throw new Error(\"boom\"); } })", opts: "{\"getters\":true}", node: "{\n  a: [Getter: <Inspection threw (Error: boom\n      at get a (eval at <anonymous> (/private/tmp/claude-501/s/209488408349/scratchpad/inspectdiff/run.js:8:31), <anonymous>:1:21)\n      at formatProperty (node:internal/util/inspect:2582:21)\n      at formatRaw (node:internal/util/inspect:1443:9)\n      at formatValue (node:internal/util/inspect:1190:19)\n      at Object.inspect (node:internal/util/inspect:409:10)\n      at Object.<anonymous> (/private/tmp/claude-501/s/209488408349/scratchpad/inspectdiff/run.js:8:71)\n      at Module._compile (node:internal/modules/cjs/loader:1968:14)\n      at Object..js (node:internal/modules/cjs/loader:2108:10)\n      at Module.load (node:internal/modules/cjs/loader:1690:32)\n      at Module._load (node:internal/modules/cjs/loader:1480:12))>]\n}"},
	{name: "case 95", expr: "({ get a() { return 1; }, set a(v) {}, get b() { return 2; } })", opts: "{\"getters\":\"set\"}", node: "{ a: [Getter/Setter: 1], b: [Getter] }"},
	{name: "case 96", expr: "({ get a() { return 1; }, set a(v) {}, get b() { return 2; } })", opts: "{\"getters\":\"get\"}", node: "{ a: [Getter/Setter], b: [Getter: 2] }"},
	{name: "case 97", expr: "({ a: 1, b: { c: 2 } })", opts: "{\"compact\":false}", node: "{\n  a: 1,\n  b: {\n    c: 2\n  }\n}"},
	{name: "case 98", expr: "({ a: 1, b: { c: 2 } })", opts: "{\"compact\":1}", node: "{\n  a: 1,\n  b: { c: 2 }\n}"},
	{name: "case 99", expr: "({ a: \"x\".repeat(60), b: \"y\".repeat(60) })", opts: "{\"breakLength\":null}", node: "{ a: 'xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx', b: 'yyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyyy' }"},
	{name: "case 100", expr: "({ [Symbol.for(\"nodejs.util.inspect.custom\")]() { return \"CUSTOM\"; } })", opts: "", node: "CUSTOM"},
	{name: "case 101", expr: "({ [Symbol.for(\"nodejs.util.inspect.custom\")]() { return { replaced: true }; } })", opts: "", node: "{ replaced: true }"},
	{name: "case 102", expr: "({ inner: { [Symbol.for(\"nodejs.util.inspect.custom\")](depth, options) { return \"depth=\" + depth; } } })", opts: "", node: "{ inner: depth=1 }"},
	{name: "case 103", expr: "({ [Symbol.for(\"nodejs.util.inspect.custom\")]() { return \"CUSTOM\"; } })", opts: "{\"customInspect\":false}", node: "{\n  Symbol(nodejs.util.inspect.custom): [Function: [nodejs.util.inspect.custom]]\n}"},
	{name: "case 104", expr: "new Map()", opts: "", node: "Map(0) {}"},
	{name: "case 105", expr: "new Map([[1, \"a\"], [\"b\", { c: 2 }]])", opts: "", node: "Map(2) { 1 => 'a', 'b' => { c: 2 } }"},
	{name: "case 106", expr: "new Set()", opts: "", node: "Set(0) {}"},
	{name: "case 107", expr: "new Set([1, \"two\", [3]])", opts: "", node: "Set(3) { 1, 'two', [ 3 ] }"},
	{name: "case 108", expr: "new Map([[new Map([[1, 2]]), new Set([3])]])", opts: "", node: "Map(1) { Map(1) { 1 => 2 } => Set(1) { 3 } }"},
	{name: "case 109", expr: "new WeakMap()", opts: "", node: "WeakMap { <items unknown> }"},
	{name: "case 110", expr: "new WeakSet()", opts: "", node: "WeakSet { <items unknown> }"},
	{name: "case 111", expr: "new Uint8Array([1, 2, 3])", opts: "", node: "Uint8Array(3) [ 1, 2, 3 ]"},
	{name: "case 112", expr: "new Float64Array([1.5, -0, NaN])", opts: "", node: "Float64Array(3) [ 1.5, -0, NaN ]"},
	{name: "case 113", expr: "new BigInt64Array([1n, -1n])", opts: "", node: "BigInt64Array(2) [ 1n, -1n ]"},
	{name: "case 114", expr: "new Uint8Array(200)", opts: "", node: "Uint8Array(200) [\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,\n  0, 0, 0, 0,\n  ... 100 more items\n]"},
	{name: "case 115", expr: "new ArrayBuffer(4)", opts: "", node: "ArrayBuffer { [Uint8Contents]: <00 00 00 00>, [byteLength]: 4 }"},
	{name: "case 116", expr: "new Uint8Array([1, 2, 3, 4]).buffer", opts: "", node: "ArrayBuffer { [Uint8Contents]: <01 02 03 04>, [byteLength]: 4 }"},
	{name: "case 117", expr: "new DataView(new ArrayBuffer(3))", opts: "", node: "DataView {\n  [byteLength]: 3,\n  [byteOffset]: 0,\n  [buffer]: ArrayBuffer { [Uint8Contents]: <00 00 00>, [byteLength]: 3 }\n}"},
	{name: "case 118", expr: "Object.assign(new Uint8Array(2), { x: 1 })", opts: "", node: "Uint8Array(2) [ 0, 0, x: 1 ]"},
	{name: "case 119", expr: "new Int16Array(0)", opts: "", node: "Int16Array(0) []"},
	{name: "case 120", expr: "(() => { const m = new Map(); m.set(m, m); return m; })()", opts: "", node: "<ref *1> Map(1) { [Circular *1] => [Circular *1] }"},
	{name: "case 121", expr: "new Map(Array.from({ length: 120 }, (_, i) => [i, i]))", opts: "", node: "Map(120) {\n  0 => 0,\n  1 => 1,\n  2 => 2,\n  3 => 3,\n  4 => 4,\n  5 => 5,\n  6 => 6,\n  7 => 7,\n  8 => 8,\n  9 => 9,\n  10 => 10,\n  11 => 11,\n  12 => 12,\n  13 => 13,\n  14 => 14,\n  15 => 15,\n  16 => 16,\n  17 => 17,\n  18 => 18,\n  19 => 19,\n  20 => 20,\n  21 => 21,\n  22 => 22,\n  23 => 23,\n  24 => 24,\n  25 => 25,\n  26 => 26,\n  27 => 27,\n  28 => 28,\n  29 => 29,\n  30 => 30,\n  31 => 31,\n  32 => 32,\n  33 => 33,\n  34 => 34,\n  35 => 35,\n  36 => 36,\n  37 => 37,\n  38 => 38,\n  39 => 39,\n  40 => 40,\n  41 => 41,\n  42 => 42,\n  43 => 43,\n  44 => 44,\n  45 => 45,\n  46 => 46,\n  47 => 47,\n  48 => 48,\n  49 => 49,\n  50 => 50,\n  51 => 51,\n  52 => 52,\n  53 => 53,\n  54 => 54,\n  55 => 55,\n  56 => 56,\n  57 => 57,\n  58 => 58,\n  59 => 59,\n  60 => 60,\n  61 => 61,\n  62 => 62,\n  63 => 63,\n  64 => 64,\n  65 => 65,\n  66 => 66,\n  67 => 67,\n  68 => 68,\n  69 => 69,\n  70 => 70,\n  71 => 71,\n  72 => 72,\n  73 => 73,\n  74 => 74,\n  75 => 75,\n  76 => 76,\n  77 => 77,\n  78 => 78,\n  79 => 79,\n  80 => 80,\n  81 => 81,\n  82 => 82,\n  83 => 83,\n  84 => 84,\n  85 => 85,\n  86 => 86,\n  87 => 87,\n  88 => 88,\n  89 => 89,\n  90 => 90,\n  91 => 91,\n  92 => 92,\n  93 => 93,\n  94 => 94,\n  95 => 95,\n  96 => 96,\n  97 => 97,\n  98 => 98,\n  99 => 99,\n  ... 20 more items\n}"},
	{name: "case 122", expr: "new Set(Array.from({ length: 120 }, (_, i) => i))", opts: "", node: "Set(120) {\n  0,\n  1,\n  2,\n  3,\n  4,\n  5,\n  6,\n  7,\n  8,\n  9,\n  10,\n  11,\n  12,\n  13,\n  14,\n  15,\n  16,\n  17,\n  18,\n  19,\n  20,\n  21,\n  22,\n  23,\n  24,\n  25,\n  26,\n  27,\n  28,\n  29,\n  30,\n  31,\n  32,\n  33,\n  34,\n  35,\n  36,\n  37,\n  38,\n  39,\n  40,\n  41,\n  42,\n  43,\n  44,\n  45,\n  46,\n  47,\n  48,\n  49,\n  50,\n  51,\n  52,\n  53,\n  54,\n  55,\n  56,\n  57,\n  58,\n  59,\n  60,\n  61,\n  62,\n  63,\n  64,\n  65,\n  66,\n  67,\n  68,\n  69,\n  70,\n  71,\n  72,\n  73,\n  74,\n  75,\n  76,\n  77,\n  78,\n  79,\n  80,\n  81,\n  82,\n  83,\n  84,\n  85,\n  86,\n  87,\n  88,\n  89,\n  90,\n  91,\n  92,\n  93,\n  94,\n  95,\n  96,\n  97,\n  98,\n  99,\n  ... 20 more items\n}"},
	{name: "case 123", expr: "new Map([[1, { a: { b: {} } }]])", opts: "{\"depth\":0}", node: "Map(1) { 1 => [Object] }"},
	{name: "case 124", expr: "new Uint8Array(20)", opts: "{\"maxArrayLength\":5}", node: "Uint8Array(20) [ 0, 0, 0, 0, 0, ... 15 more items ]"},
	{name: "case 125", expr: "new Date(0)", opts: "", node: "1970-01-01T00:00:00.000Z"},
	{name: "case 126", expr: "new Date(NaN)", opts: "", node: "Invalid Date"},
	{name: "case 127", expr: "new Date(Date.UTC(2020, 1, 29, 12, 30, 45, 678))", opts: "", node: "2020-02-29T12:30:45.678Z"},
	{name: "case 128", expr: "Object.assign(new Date(0), { x: 1 })", opts: "", node: "1970-01-01T00:00:00.000Z { x: 1 }"},
	{name: "case 129", expr: "/ab+c/gi", opts: "", node: "/ab+c/gi"},
	{name: "case 130", expr: "/[/]\\d/y", opts: "", node: "/[/]\\d/y"},
	{name: "case 131", expr: "new RegExp(\"\")", opts: "", node: "/(?:)/"},
	{name: "case 132", expr: "Object.assign(/x/, { y: 1 })", opts: "", node: "/x/ { y: 1 }"},
	{name: "case 133", expr: "new Number(3)", opts: "", node: "[Number: 3]"},
	{name: "case 134", expr: "new Number(-0)", opts: "", node: "[Number: -0]"},
	{name: "case 135", expr: "new String(\"abc\")", opts: "", node: "[String: 'abc']"},
	{name: "case 136", expr: "new Boolean(false)", opts: "", node: "[Boolean: false]"},
	{name: "case 137", expr: "Object(Symbol(\"s\"))", opts: "", node: "[Symbol: Symbol(s)]"},
	{name: "case 138", expr: "Object(10n)", opts: "", node: "[BigInt: 10n]"},
	{name: "case 139", expr: "Object.assign(new String(\"ab\"), { x: 1 })", opts: "", node: "[String: 'ab'] { x: 1 }"},
	{name: "case 140", expr: "function namedFn() {}", opts: "", node: "[Function: namedFn]"},
	{name: "case 141", expr: "(function () {})", opts: "", node: "[Function (anonymous)]"},
	{name: "case 142", expr: "(() => {})", opts: "", node: "[Function (anonymous)]"},
	{name: "case 143", expr: "async function af() {}", opts: "", node: "[AsyncFunction: af]"},
	{name: "case 144", expr: "function* gf() {}", opts: "", node: "[GeneratorFunction: gf]"},
	{name: "case 145", expr: "async function* agf() {}", opts: "", node: "[AsyncGeneratorFunction: agf]"},
	{name: "case 146", expr: "class Klass {}", opts: "", node: "[class Klass]"},
	{name: "case 147", expr: "class extends Object {}", opts: "", node: "[class (anonymous) extends Object]"},
	{name: "case 148", expr: "(class Sub extends Error {})", opts: "", node: "[class Sub extends Error]"},
	{name: "case 149", expr: "Object.assign(function withProps() {}, { a: 1 })", opts: "", node: "[Function: withProps] { a: 1 }"},
	{name: "case 150", expr: "Math.max", opts: "", node: "[Function: max]"},
	{name: "case 151", expr: "Function.prototype", opts: "", node: "[Function (anonymous)] Object"},
	{name: "case 152", expr: "(function () {}).bind(null)", opts: "", node: "[Function: bound ]"},
	{name: "case 153", expr: "Object.defineProperty(function f() {}, \"name\", { value: \"renamed\" })", opts: "", node: "[Function: renamed]"},
	{name: "case 154", expr: "Object.defineProperty(function f() {}, \"name\", { value: \"\" })", opts: "", node: "[Function (anonymous)]"},
	{name: "case 155", expr: "Object.setPrototypeOf(function f() {}, null)", opts: "", node: "[Function (null prototype): f]"},
	{name: "case 156", expr: "(() => { const e = new Error(\"msg\"); e.stack = \"Error: msg\\n    at fixed (file.js:1:1)\"; return e; })()", opts: "", node: "Error: msg\n    at fixed (file.js:1:1)"},
	{name: "case 157", expr: "(() => { const e = new TypeError(\"bad\"); e.stack = \"TypeError: bad\\n    at x (y.js:2:3)\"; return e; })()", opts: "", node: "TypeError: bad\n    at x (y.js:2:3)"},
	{name: "case 158", expr: "(() => { const e = new Error(\"with props\"); e.stack = \"Error: with props\\n    at a (b:1:1)\"; e.code = \"E_CODE\"; e.extra = { n: 1 }; return e; })()", opts: "", node: "Error: with props\n    at a (b:1:1) {\n  code: 'E_CODE',\n  extra: { n: 1 }\n}"},
	{name: "case 159", expr: "(() => { const c = new Error(\"inner\"); c.stack = \"Error: inner\\n    at c (c:1:1)\"; const e = new Error(\"outer\", { cause: c }); e.stack = \"Error: outer\\n    at o (o:1:1)\"; return e; })()", opts: "", node: "Error: outer\n    at o (o:1:1) {\n  [cause]: Error: inner\n      at c (c:1:1)\n}"},
	{name: "case 160", expr: "(() => { const e = new Error(\"no stack\"); e.stack = undefined; return e; })()", opts: "", node: "[Error: no stack]"},
	{name: "case 161", expr: "(() => { const e = new Error(\"custom name\"); e.name = \"MyError\"; e.stack = \"MyError: custom name\\n    at m (m:1:1)\"; return e; })()", opts: "", node: "Error [MyError]: custom name\n    at m (m:1:1)"},
	{name: "case 162", expr: "(() => { class MyErr extends Error {} const e = new MyErr(\"sub\"); e.stack = \"Error: sub\\n    at s (s:1:1)\"; return e; })()", opts: "", node: "MyErr [Error]: sub\n    at s (s:1:1)"},
	{name: "case 163", expr: "(() => { const e = new AggregateError([new Error(\"a\")], \"agg\"); e.stack = \"AggregateError: agg\\n    at g (g:1:1)\"; e.errors[0].stack = \"Error: a\\n    at a (a:1:1)\"; return e; })()", opts: "", node: "AggregateError: agg\n    at g (g:1:1) {\n  [errors]: [\n    Error: a\n        at a (a:1:1)\n  ]\n}"},
	{name: "case 164", expr: "(() => { const e = new Error(\"\"); e.stack = \"Error\\n    at e (e:1:1)\"; return e; })()", opts: "", node: "Error\n    at e (e:1:1)"},
	{name: "case 165", expr: "(() => { const e = new RangeError(\"r\"); e.stack = \"RangeError: r\"; return [e]; })()", opts: "", node: "[ [RangeError: r] ]"},
	{name: "case 166", expr: "({ err: (() => { const e = new Error(\"nested\"); e.stack = \"Error: nested\\n    at n (n:1:1)\"; return e; })() })", opts: "", node: "{\n  err: Error: nested\n      at n (n:1:1)\n}"},
	{name: "case 167", expr: "Object.create(Error.prototype)", opts: "", node: "[Error]"},
	{name: "case 168", expr: "({ a: 1, b: \"s\", c: null, d: undefined, e: true, f: Symbol(\"x\"), g: 10n, h: [1], i: new Date(0), j: /r/ })", opts: "{\"colors\":true}", node: "{\n  a: \u001b[33m1\u001b[39m,\n  b: \u001b[32m's'\u001b[39m,\n  c: \u001b[1mnull\u001b[22m,\n  d: \u001b[90mundefined\u001b[39m,\n  e: \u001b[33mtrue\u001b[39m,\n  f: \u001b[32mSymbol(x)\u001b[39m,\n  g: \u001b[33m10n\u001b[39m,\n  h: [ \u001b[33m1\u001b[39m ],\n  i: \u001b[35m1970-01-01T00:00:00.000Z\u001b[39m,\n  j: \u001b[32m/\u001b[39m\u001b[33mr\u001b[39m\u001b[32m/\u001b[39m\n}"},
	{name: "case 169", expr: "[1, \"a\", null]", opts: "{\"colors\":true,\"compact\":false}", node: "[\n  \u001b[33m1\u001b[39m,\n  \u001b[32m'a'\u001b[39m,\n  \u001b[1mnull\u001b[22m\n]"},
	{name: "case 170", expr: "new Map([[\"k\", 1]])", opts: "{\"colors\":true}", node: "Map(1) { \u001b[32m'k'\u001b[39m => \u001b[33m1\u001b[39m }"},
	{name: "case 171", formatArgs: "'%s', 'str'", node: "str"},
	{name: "case 172", formatArgs: "'%s', 42", node: "42"},
	{name: "case 173", formatArgs: "'%s', { a: 1 }", node: "{ a: 1 }"},
	{name: "case 174", formatArgs: "'%s', [1, [2]]", node: "[ 1, [Array] ]"},
	{name: "case 175", formatArgs: "'%s', 10n", node: "10n"},
	{name: "case 176", formatArgs: "'%s', Symbol('s')", node: "Symbol(s)"},
	{name: "case 177", formatArgs: "'%s', null", node: "null"},
	{name: "case 178", formatArgs: "'%s', undefined", node: "undefined"},
	{name: "case 179", formatArgs: "'%s', -0", node: "-0"},
	{name: "case 180", formatArgs: "'%s', Object.assign(new Error('e'), { stack: 'Error: e\\n    at f (f:1:1)' })", node: "Error: e\n    at f (f:1:1)"},
	{name: "case 181", formatArgs: "'%d', '42'", node: "42"},
	{name: "case 182", formatArgs: "'%d', 42.5", node: "42.5"},
	{name: "case 183", formatArgs: "'%d', '0x10'", node: "16"},
	{name: "case 184", formatArgs: "'%d', {}", node: "NaN"},
	{name: "case 185", formatArgs: "'%d', 10n", node: "10n"},
	{name: "case 186", formatArgs: "'%d', -0", node: "-0"},
	{name: "case 187", formatArgs: "'%i', 42.9", node: "42"},
	{name: "case 188", formatArgs: "'%i', '-7.5'", node: "-7"},
	{name: "case 189", formatArgs: "'%i', 10n", node: "10n"},
	{name: "case 190", formatArgs: "'%f', '3.25'", node: "3.25"},
	{name: "case 191", formatArgs: "'%f', 'abc'", node: "NaN"},
	{name: "case 192", formatArgs: "'%f', 10n", node: "10"},
	{name: "case 193", formatArgs: "'%j', { a: 1 }", node: "{\"a\":1}"},
	{name: "case 194", formatArgs: "'%j', 'str'", node: "\"str\""},
	{name: "case 195", formatArgs: "'%o', { a: [1, 2] }", node: "{ a: [ 1, 2, [length]: 2 ] }"},
	{name: "case 196", formatArgs: "'%O', { a: { b: { c: { d: 1 } } } }", node: "{ a: { b: { c: [Object] } } }"},
	{name: "case 197", formatArgs: "'%c styled', 'color: red'", node: " styled"},
	{name: "case 198", formatArgs: "'100%'", node: "100%"},
	{name: "case 199", formatArgs: "'%% %s', 'x'", node: "% x"},
	{name: "case 200", formatArgs: "'%s %s', 'only one'", node: "only one %s"},
	{name: "case 201", formatArgs: "'%x', 1", node: "%x 1"},
	{name: "case 202", formatArgs: "'a', 'b', 1, { c: 2 }", node: "a b 1 { c: 2 }"},
	{name: "case 203", formatArgs: "1, 2, '3'", node: "1 2 3"},
	{name: "case 204", formatArgs: "{ a: 1 }, 'b'", node: "{ a: 1 } b"},
	{name: "case 205", formatArgs: "'%s', 'a', 'extra', { o: 1 }", node: "a extra { o: 1 }"},
	{name: "case 206", formatArgs: "", node: ""},
	{name: "case 207", formatArgs: "'%s:%s', 'a'", node: "a:%s"},
	{name: "case 208", formatArgs: "'%', 1", node: "% 1"},
	{name: "case 209", formatArgs: "'%s', function f() {}", node: "function f() {}"},
	{name: "case 210", formatArgs: "'%s', class A {}", node: "class A {}"},
	{name: "case 211", formatArgs: "'%s', new Date(0)", node: "1970-01-01T00:00:00.000Z"},
	{name: "case 212", formatArgs: "'%s', Object.create(null)", node: "[Object: null prototype] {}"},
	{name: "case 213", formatArgs: "'%s', new Map([[1, 2]])", node: "Map(1) { 1 => 2 }"},
	{name: "case 214", formatArgs: "'%d', Symbol('s')", node: "NaN"},
	{name: "case 215", formatArgs: "'%s', 'x'.repeat(3)", node: "xxx"},
	{name: "case 216", formatArgs: "'%O', 'str'", node: "'str'"},
	{name: "case 217", formatArgs: "'%o', 'str'", node: "'str'"},
	{name: "case 218", formatArgs: "'%s', { toString() { return 'custom toString'; } }", node: "custom toString"},
	{name: "case 219", formatArgs: "'%s', new (class Foo { toString() { return 'Foo!'; } })()", node: "Foo!"},
}

func consoleCaptureRuntime(t *testing.T, nodeCompat bool) (*Runtime, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	opts := []Option{WithStdout(stdout), WithStderr(stderr)}
	if nodeCompat {
		opts = append(opts, NodeCompat())
	}
	r, err := New(opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r, stdout, stderr
}

func execConsoleScript(t *testing.T, script string) (string, string) {
	t.Helper()
	r, stdout, stderr := consoleCaptureRuntime(t, false)
	if err := r.Exec(script); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	return stdout.String(), stderr.String()
}

func TestConsoleValuesAndStreams(t *testing.T) {
	stdout, stderr := execConsoleScript(t, `
		console.log('hello', {a: 1}, undefined, null, 10n, Symbol('x'));
		console.info('info');
		console.debug('debug');
		console.warn('warn');
		console.error('error');
	`)
	wantOut := "hello { a: 1 } undefined null 10n Symbol(x)\ninfo\ndebug\n"
	if stdout != wantOut {
		t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout, wantOut)
	}
	if stderr != "warn\nerror\n" {
		t.Fatalf("stderr mismatch: %q", stderr)
	}
}

func TestConsoleFormatSpecifiers(t *testing.T) {
	stdout, _ := execConsoleScript(t, `
		console.log('%s is %d %i %f', 'x', '12x', '12x', '1.5x');
		console.log('%o %O %c %% %q', {a: 1}, {b: 2}, 'red', 'tail');
		console.log('%s', Symbol('s'), 'extra', 7);
	`)
	want := "x is 12 12 1.5\n" +
		"{ a: 1 } { b: 2 }  % %q tail\n" +
		"Symbol(s) extra 7\n"
	if stdout != want {
		t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout, want)
	}
}

func TestConsoleGroupsIndentEveryLine(t *testing.T) {
	stdout, _ := execConsoleScript(t, `
		console.group('outer');
		console.log('one\ntwo');
		console.group('inner');
		console.info('three');
		console.groupEnd();
		console.log('four');
		console.groupEnd();
		console.log('five');
	`)
	want := "outer\n  one\n  two\n  inner\n    three\n  four\nfive\n"
	if stdout != want {
		t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout, want)
	}
}

func TestConsoleCountAndWarnings(t *testing.T) {
	stdout, stderr := execConsoleScript(t, `
		console.count();
		console.count('x');
		console.count('x');
		console.countReset('x');
		console.count('x');
		console.countReset('missing');
	`)
	wantOut := "default: 1\nx: 1\nx: 2\nx: 1\n"
	if stdout != wantOut {
		t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout, wantOut)
	}
	if !strings.Contains(stderr, "Count for 'missing' does not exist") {
		t.Fatalf("missing count warning in %q", stderr)
	}
}

func TestConsoleTimersAndWarnings(t *testing.T) {
	stdout, stderr := execConsoleScript(t, `
		console.time('x');
		console.time('x');
		console.timeLog('x', 'checkpoint');
		console.timeEnd('x');
		console.timeEnd('x');
		console.timeLog('missing');
	`)
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("timer stdout lines = %q", stdout)
	}
	if !regexp.MustCompile(`^x: [0-9]+(?:\.[0-9]+)?ms checkpoint$`).MatchString(lines[0]) {
		t.Fatalf("timeLog line mismatch: %q", lines[0])
	}
	if !regexp.MustCompile(`^x: [0-9]+(?:\.[0-9]+)?ms$`).MatchString(lines[1]) {
		t.Fatalf("timeEnd line mismatch: %q", lines[1])
	}
	for _, warning := range []string{
		"Label 'x' already exists for console.time()",
		"No such label 'x' for console.timeEnd()",
		"No such label 'missing' for console.timeLog()",
	} {
		if !strings.Contains(stderr, warning) {
			t.Fatalf("missing warning %q in stderr %q", warning, stderr)
		}
	}
}

func TestConsoleAssertDirAndClear(t *testing.T) {
	stdout, stderr := execConsoleScript(t, `
		console.assert(true, 'not printed');
		console.assert(false);
		console.assert(false, 'oops', 1);
		console.dir({a: {b: 1}});
		console.dirxml('xml', {x: 1});
		console.group('g');
		console.clear();
		console.log('after');
	`)
	wantOut := "{ a: { b: 1 } }\nxml { x: 1 }\ng\nafter\n"
	if stdout != wantOut {
		t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout, wantOut)
	}
	if stderr != "Assertion failed\nAssertion failed: oops 1\n" {
		t.Fatalf("stderr mismatch: %q", stderr)
	}
}

func TestConsoleTable(t *testing.T) {
	stdout, _ := execConsoleScript(t, `
		console.table([{a: 1, b: 'x'}, {a: 2, b: 'y'}]);
		console.table([1, 'x', null], []);
	`)
	want := "┌─────────┬───┬─────┐\n" +
		"│ (index) │ a │ b   │\n" +
		"├─────────┼───┼─────┤\n" +
		"│ 0       │ 1 │ 'x' │\n" +
		"│ 1       │ 2 │ 'y' │\n" +
		"└─────────┴───┴─────┘\n" +
		"┌─────────┐\n" +
		"│ (index) │\n" +
		"├─────────┤\n" +
		"│ 0       │\n" +
		"│ 1       │\n" +
		"│ 2       │\n" +
		"└─────────┘\n"
	if stdout != want {
		t.Fatalf("table mismatch\ngot:\n%s\nwant:\n%s", stdout, want)
	}
}

func TestConsoleNamespaceShape(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, false)
	v, err := r.Eval(`(function(){
		var d = Object.getOwnPropertyDescriptor(globalThis, 'console');
		var proto = Object.getPrototypeOf(console);
		var names = ['assert','clear','count','countReset','debug','dir','dirxml','error','group','groupCollapsed','groupEnd','info','log','table','time','timeEnd','timeLog','trace','warn'];
		// The standard's operations and the profile, profileEnd and
		// timeStamp of browsers and Node.js, in the order of Node's console
		// and the same on both engines.
		var keys = 'log,info,debug,warn,error,dir,time,timeEnd,timeLog,trace,assert,clear,count,countReset,group,groupEnd,table,dirxml,groupCollapsed,profile,profileEnd,timeStamp';
		return JSON.stringify({
			keys: Object.keys(console).join(',') === keys && Object.getOwnPropertyNames(console).join(',') === keys,
			extras: ['profile', 'profileEnd', 'timeStamp'].every(function(n) {
				var f = console[n];
				return f.length === 0 && f.name === n && f.prototype === undefined && f('label') === undefined;
			}),
			global: d && d.writable === true && d.enumerable === false && d.configurable === true,
			tag: console[Symbol.toStringTag],
			protoEmpty: proto !== Object.prototype && Object.getPrototypeOf(proto) === Object.prototype && Object.keys(proto).length === 0,
			operations: names.every(function(n) {
				var od = Object.getOwnPropertyDescriptor(console, n);
				return od && od.writable && od.enumerable && od.configurable && typeof od.value === 'function' && od.value.length === 0 && od.value.name === n;
			}),
			noConsoleConstructor: !('Console' in globalThis),
			historical: !('timeline' in console) && !('timelineEnd' in console) && !('markTimeline' in console)
		});
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	var got map[string]any
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatalf("shape JSON: %v", err)
	}
	for key, value := range got {
		if key == "tag" {
			if value != "console" {
				t.Errorf("namespace tag = %v", value)
			}
		} else if value != true {
			t.Errorf("namespace shape %s = %v (%v)", key, value, got)
		}
	}
}

func TestConsoleLabelConversion(t *testing.T) {
	r, stdout, _ := consoleCaptureRuntime(t, false)
	if err := r.Exec(`console.count({toString(){ return 'object label'; }})`); err != nil {
		t.Fatalf("object label Exec: %v", err)
	}
	if stdout.String() != "object label: 1\n" {
		t.Fatalf("object label output %q", stdout.String())
	}
	if err := r.Exec(`console.count(Symbol('x'))`); err == nil || !strings.Contains(err.Error(), "Symbol") {
		t.Fatalf("symbol label error = %v", err)
	}
	if err := r.Exec(`console.count({toString(){ throw new Error('boom'); }})`); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("toString exception did not propagate: %v", err)
	}
}

func TestConsoleTrace(t *testing.T) {
	_, stderr := execConsoleScript(t, `console.trace('message')`)
	if !strings.HasPrefix(stderr, "Trace: message") {
		t.Fatalf("trace prefix mismatch: %q", stderr)
	}
	if strings.Contains(stderr, "traceOp") {
		t.Fatalf("trace exposes implementation frame: %q", stderr)
	}
}

// console.log reads process.env, which asks the runtime on every read, only
// where colors change the output: not for strings, and for a stream that is
// not a terminal only FORCE_COLOR. FORCE_COLOR colors the other primitives.
func TestConsoleColorsReadEnvOnlyWhereTheyMatter(t *testing.T) {
	r, stdout, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function() {
		var real = process.env;
		var reads = [];
		process.env = new Proxy(real, { get: function(target, key) { reads.push(String(key)); return target[key]; } });
		try {
			console.log('strings', 'only');
			var afterStrings = reads.length;
			console.log('mixed', 1);
			return JSON.stringify([afterStrings, reads]);
		} finally {
			process.env = real;
		}
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if got := v.String(); got != `[0,["FORCE_COLOR"]]` {
		t.Fatalf("env reads = %s", got)
	}
	if err := r.Exec(`process.env.FORCE_COLOR = '1'; console.log('a', 1, 'b'); console.log('plain', 'strings');
		process.env.FORCE_COLOR = '0'; console.log('c', 2); delete process.env.FORCE_COLOR;`); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	want := "strings only\nmixed 1\na \x1b[33m1\x1b[39m b\nplain strings\nc 2\n"
	if stdout.String() != want {
		t.Fatalf("output = %q, want %q", stdout.String(), want)
	}
}

// console.table and console.dir print as the Printer prints, indented by the
// group stack.
func TestConsoleTableAndDirInGroup(t *testing.T) {
	stdout, _ := execConsoleScript(t, `console.group('g'); console.table([{ a: 1 }]); console.table(5); console.dir({ b: { c: 1 } }, { depth: 0 }); console.groupEnd(); console.table([2]);`)
	want := "g\n" +
		"  ┌─────────┬───┐\n  │ (index) │ a │\n  ├─────────┼───┤\n  │ 0       │ 1 │\n  └─────────┴───┘\n" +
		"  5\n" +
		"  { b: [Object] }\n" +
		"┌─────────┬────────┐\n│ (index) │ Values │\n├─────────┼────────┤\n│ 0       │ 2      │\n└─────────┴────────┘\n"
	if stdout != want {
		t.Fatalf("output = %q, want %q", stdout, want)
	}
}

// The frames of console.trace's caller stay whatever its name, trace too.
func TestConsoleTraceKeepsCallerNamedTrace(t *testing.T) {
	_, stderr := execConsoleScript(t, `function trace() { console.trace('x'); }
function outer() { trace(); }
outer();`)
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if len(lines) < 3 || lines[0] != "Trace: x" || !strings.HasPrefix(lines[1], "    at trace ") || !strings.HasPrefix(lines[2], "    at outer ") {
		t.Fatalf("trace frames = %q", stderr)
	}
}

func inspectCaseIndex(tc inspectNodeCase) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(tc.name, "case "))
	return n
}

func inspectDivergence(tc inspectNodeCase) (string, bool) {
	switch inspectCaseIndex(tc) {
	case 84:
		// The engine cannot recover the original class constructor after the
		// instance prototype is replaced with null.
		return "[Object: null prototype] {}", true
	}
	return tc.node, false
}

func TestUtilInspectNodeExpectations(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	mismatches := 0
	for _, tc := range inspectNodeCases {
		t.Run(tc.name, func(t *testing.T) {
			caseIndex := inspectCaseIndex(tc)
			var script string
			if tc.formatArgs != "" || caseIndex == 206 {
				script = "(function(){var args=[" + tc.formatArgs + "];return require('util').format.apply(null,args)})()"
			} else {
				opts := "undefined"
				if tc.opts != "" {
					opts = tc.opts
				}
				if caseIndex == 99 {
					opts = "({breakLength:Infinity})"
				}
				script = fmt.Sprintf("(function(){var value=(0,eval)(\"(\"+%s+\")\");return require('util').inspect(value,%s)})()", strconv.Quote(tc.expr), opts)
			}
			v, err := r.Eval(script)
			if caseIndex == 160 && testBackendEkuma {
				// Ekuma's Error.prototype.stack setter rejects undefined before
				// inspection begins.
				if err == nil || !strings.Contains(err.Error(), "stack setter") {
					t.Fatalf("expected Ekuma stack setter error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Eval: %v", err)
			}
			defer v.Close()
			if caseIndex == 94 {
				// Engine stack frames necessarily differ. Validate the getter
				// wrapper and fixed message without comparing volatile frames.
				got := v.String()
				if !strings.HasPrefix(got, "{\n  a: [Getter: <Inspection threw (Error: boom") || !strings.HasSuffix(got, ")>]\n}") {
					t.Errorf("documented throwing-getter shape mismatch: %q", got)
					mismatches++
				}
				return
			}
			want, _ := inspectDivergence(tc)
			if got := v.String(); got != want {
				mismatches++
				t.Errorf("inspect mismatch\ncase: %d\ngot:  %q\nwant: %q", caseIndex, got, want)
			}
		})
	}
	if mismatches != 0 {
		t.Fatalf("%d inspection mismatches", mismatches)
	}
}

func TestConsoleFormatterSymbolAndStringFallback(t *testing.T) {
	stdout, _ := execConsoleScript(t, `
		console.log('%d %i %f', Symbol('s'), Symbol('s'), Symbol('s'));
		console.log('%s', Object.create(null));
		console.log('%s', {toString(){ throw new Error('no string'); }});
	`)
	lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(lines) != 3 || lines[0] != "NaN NaN NaN" {
		t.Fatalf("symbol numeric conversion output %q", stdout)
	}
	if lines[1] != "[Object: null prototype] {}" {
		t.Fatalf("null-prototype fallback %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "{ toString: [Function: toString] }") {
		t.Fatalf("throwing toString fallback %q", lines[2])
	}
}

func TestUtilInspectIteratorDoesNotAdvance(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function(){
		var it = new Map([['a', 1], ['b', 2]]).entries();
		var inspected = require('util').inspect(it);
		var rest = Array.from(it).map(function(x) { return x[0] + ':' + x[1]; }).join(',');
		return inspected + '|' + rest;
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if v.String() != "[Map Iterator] { <items unknown> }|a:1,b:2" {
		t.Fatalf("iterator inspection advanced iterator: %q", v.String())
	}
}

func TestUtilInspectEngineLimitationsAreDocumented(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	script := `(function(){
		var p = Promise.resolve(1);
		var proxy = new Proxy({a: 1}, {});
		return require('util').inspect(p) + '|' + require('util').inspect(proxy);
	})()`
	v, err := r.Eval(script)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if testBackendEkuma {
		if v.String() != "Promise { 1 }|{ a: 1 }" {
			t.Fatalf("Ekuma documented output mismatch: %q", v.String())
		}
	} else if v.String() != "Promise { <unknown> }|{ a: 1 }" {
		t.Fatalf("JSC documented output mismatch: %q", v.String())
	}
}

func TestUtilFormat(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function(){
		var u = require('util');
		return [
			u.format('%s %d %i %f', 'x', '12x', '12x', '1.5x'),
			u.format('%j', {a: 1}),
			u.format('%o', {a: 1}),
			u.format('%O', {a: 1}),
			u.format('%c %% %q', 'red', 'tail'),
			u.formatWithOptions({colors: false}, '%s', 'x')
		].join('\n');
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	want := "x NaN 12 1.5\n{\"a\":1}\n{ a: 1 }\n{ a: 1 }\n % %q tail\nx"
	if v.String() != want {
		t.Fatalf("format mismatch\ngot:  %q\nwant: %q", v.String(), want)
	}
}

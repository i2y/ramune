// Differential cases for Node's querystring module (lib/querystring.js and
// lib/internal/querystring.js), run by testdata/buffer/run.js.
'use strict';

const qs = require('querystring');

const cases = [];
function add(fn) { cases.push(fn); }

function errorInfo(error) {
  return {
    name: error && error.name,
    code: error && error.code !== undefined ? error.code : null,
    message: String(error && error.message),
  };
}

// The error, without the message an engine writes (V8's, JavaScriptCore's
// and Ekuma's TypeErrors word theirs differently).
function errorName(error) {
  return { name: error && error.name, code: error && error.code !== undefined ? error.code : null };
}

function attempt(fn, describe = errorInfo) {
  try {
    return { value: fn() };
  } catch (error) {
    return { error: describe(error) };
  }
}

// A parse result as [key, value] pairs, in order, with its prototype.
function pairs(object) {
  return [Object.getPrototypeOf(object) === null, Object.keys(object).map((k) => [k, object[k]])];
}

// 0: the exports.
add(() => Object.keys(qs).sort().map((k) => [k, typeof qs[k]]));
add(() => [qs.decode === qs.parse, qs.encode === qs.stringify]);

// 2-9: parse.
add(() => pairs(qs.parse('a=1&b=2&a=3&c&d=&=e&&f=%20g+h')));
add(() => pairs(qs.parse('x=%E3%81%82&y=%zz&z=%E3%81&w=%F0%9F%98%80&v=%')));
add(() => pairs(qs.parse('a:1;b:2;a:3', ';', ':')));
add(() => pairs(qs.parse('a==1&&b=2==&c==', '&', '==')));
add(() => pairs(qs.parse('a=1&b=2&c=3&d=4', null, null, { maxKeys: 2 })));
add(() => pairs(qs.parse('a=1&b=2&c=3', null, null, { maxKeys: 0 })));
add(() => pairs(qs.parse('a=%41&b=x', null, null, { decodeURIComponent: (s) => s.toUpperCase() })));
add(() => pairs(qs.parse('a=%41&b=%ZZ', null, null, { decodeURIComponent: () => { throw new Error('boom'); } })));
// 10-14: parse of keys and unusual inputs.
add(() => pairs(qs.parse('__proto__=1&constructor=2&hasOwnProperty=3&toString=4')));
add(() => [pairs(qs.parse('')), pairs(qs.parse(undefined)), pairs(qs.parse(1)), pairs(qs.parse({})), pairs(qs.parse('&&&'))]);
add(() => pairs(qs.parse('a+b=c+d&%2B=%2B&e%3Df=g%26h')));
add(() => pairs(qs.parse('a[]=1&a[]=2&b[c]=3')));
add(() => pairs(qs.parse('a=1&a=2&a=3&b=1')));
// 15: separators longer than one character and empty ones.
add(() => [pairs(qs.parse('a=1--b=2', '--')), pairs(qs.parse('a=>1&b=>2', '&', '=>')), pairs(qs.parse('a=1&b=2', '', '')),
  pairs(qs.parse('a=1&b=2', 'x', 'y'))]);
// 16: a long value and many keys (the default maxKeys is 1000).
add(() => {
  const parsed = qs.parse(Array.from({ length: 1005 }, (_, i) => 'k' + i + '=' + i).join('&'));
  return [Object.keys(parsed).length, parsed.k999, parsed.k1000];
});

// 17-23: stringify.
add(() => qs.stringify({ a: 1, b: 'x y', c: [1, 2], d: '', e: null, f: undefined, g: true, h: 1n, i: NaN, j: Infinity, k: {} }));
add(() => qs.stringify({ 'k y': 'v&w', '=': '=', 'é': 'あ', '😀': '😀' }));
add(() => [qs.stringify({ a: 1, b: 2 }, ';', ':'), qs.stringify({ a: [1, 2] }, null, null), qs.stringify({ a: 'b' }, '', '')]);
add(() => [qs.stringify({ a: 'x y' }, null, null, { encodeURIComponent: (s) => s.toUpperCase() }),
  qs.stringify({ a: 'x' }, null, null, { encodeURIComponent: escape })]);
add(() => [qs.stringify(null), qs.stringify(undefined), qs.stringify('a=b'), qs.stringify(1), qs.stringify([1, 2]),
  qs.stringify(Object.create({ inherited: 1 }))]);
add(() => [qs.stringify({ a: 1 }, null, null, 'nope'), qs.stringify({ a: [] }), qs.stringify({ a: [[1, 2], { b: 1 }] }),
  qs.stringify({ a: -0 }), qs.stringify({ a: 1.5e300 })]);
add(() => ['\ud800', '\udc00', 'a\ud800b', '\ud83d'].map((s) => attempt(() => qs.stringify({ a: s }))));

// 24-28: escape and unescape.
add(() => [qs.escape('a b&c=d/e?f#g'), qs.escape('éあ😀'), qs.escape("-_.!~*'()"), qs.escape(1), qs.escape({ toString() { return 'x y'; } }),
  qs.escape(1n), qs.escape(Symbol.iterator.description)]);
add(() => [attempt(() => qs.escape('\ud800')), attempt(() => qs.escape(Symbol('s')), errorName)]);
add(() => [qs.unescape('a%20b+c'), qs.unescape('%E3%81%82'), qs.unescape('%zz'), qs.unescape('%E3%81'), qs.unescape('%')]);
add(() => {
  const b1 = qs.unescapeBuffer('a%20b+c%zz%');
  const b2 = qs.unescapeBuffer('a+b', true);
  return [Buffer.isBuffer(b1), b1.toString('hex'), b2.toString('latin1')];
});
// 28: replacing escape and unescape on the module changes what stringify and parse use.
add(() => {
  const saved = [qs.escape, qs.unescape];
  try {
    qs.escape = (s) => '<' + s + '>';
    qs.unescape = (s) => '[' + s + ']';
    return [qs.stringify({ a: 'b' }), pairs(qs.parse('a=b%41'))];
  } finally {
    [qs.escape, qs.unescape] = saved;
  }
});

module.exports = cases;

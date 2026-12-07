// Differential cases for Node's assert module (lib/assert.js,
// lib/assert/strict.js, lib/internal/assert/* and the source expressions of
// lib/internal/errors/error_source.js), run by testdata/buffer/run.js.
'use strict';

const assert = require('assert');

const cases = [];
function add(fn) { cases.push(fn); }

// An error as the fields assert gives it: AssertionError's own and the
// error's name, code and message.
function describe(error) {
  if (error === null || typeof error !== 'object') return { thrown: error };
  const out = {
    name: error.name,
    code: error.code === undefined ? null : error.code,
    message: String(error.message),
    assertion: error instanceof assert.AssertionError,
  };
  if (error instanceof assert.AssertionError) {
    out.generatedMessage = error.generatedMessage;
    out.operator = error.operator === undefined ? null : error.operator;
    out.actual = describeValue(error.actual);
    out.expected = describeValue(error.expected);
  }
  return out;
}

function describeValue(value) {
  if (value === undefined) return { undefined: true };
  if (typeof value === 'function') return { function: value.name };
  if (typeof value === 'symbol' || typeof value === 'bigint') return { [typeof value]: String(value) };
  if (value instanceof RegExp) return { regexp: String(value) };
  if (value instanceof Error) return { error: value.name, message: value.message };
  try {
    return JSON.parse(JSON.stringify(value === null ? null : value));
  } catch {
    return { unserializable: Object.prototype.toString.call(value) };
  }
}

function attempt(fn) {
  try {
    const value = fn();
    return { value: value === undefined ? null : describeValue(value) };
  } catch (error) {
    return { error: describe(error) };
  }
}

async function settle(fn) {
  try {
    const value = await fn();
    return { value: value === undefined ? null : describeValue(value) };
  } catch (error) {
    return { error: describe(error) };
  }
}

// The warnings emitted while fn runs.
async function warnings(fn) {
  const seen = [];
  const listener = (w) => seen.push([w.name, w.code === undefined ? null : w.code, w.message]);
  process.on('warning', listener);
  try {
    const value = fn();
    await new Promise((resolve) => setTimeout(resolve, 10));
    return { value, warnings: seen };
  } finally {
    process.removeListener('warning', listener);
  }
}

// 0-2: the module and its variants.
add(() => Object.keys(assert).sort().map((k) => [k, typeof assert[k]]));
add(() => Object.keys(assert.strict).sort().map((k) => [k, typeof assert.strict[k]]));
add(() => [require('assert/strict') === assert.strict, require('node:assert') === assert, require('node:assert/strict') === assert.strict,
  assert.strict.strict === assert.strict, assert.strict.equal === assert.strictEqual, assert.strict.deepEqual === assert.deepStrictEqual,
  assert.ok.name, assert.name, assert.strict.name, typeof assert.Assert, assert.AssertionError.name]);

// 3-9: ok and the messages it makes from the source of the call.
add(() => [attempt(() => assert(true)), attempt(() => assert.ok(1)), attempt(() => assert.ok('x'))]);
// The calls are not in tail position: JavaScriptCore and Ekuma run a
// strict-mode tail call in place of the caller's frame (see the last cases).
add(() => attempt(() => { assert.ok(0); }));
add(() => attempt(() => { assert(null, undefined); }));
add(() => attempt(() => { assert.ok(typeof 123 === 'string'); }));
add(() => [attempt(() => { assert['ok'](0); }), attempt(() => { assert.strict(false); })]);
add(() => attempt(() => {
  const value = 0;
  assert.ok(value === 1 && 'x');
}));
add(() => attempt(() => {
  assert.ok(
    false,
  );
}));
// 10-12: ok with a message, an error, a factory, printf-like arguments.
add(() => [attempt(() => assert.ok(0, 'custom message')), attempt(() => assert.ok(0, new TypeError('own error'))),
  attempt(() => assert.ok(0, (actual, expected) => 'factory ' + actual + ' ' + expected)),
  attempt(() => assert.ok(0, 'value %s is %d', 'x', 5)), attempt(() => assert.ok(0, () => 1))]);
add(() => [attempt(() => assert.ok()), attempt(() => assert.ok(0, 1)), attempt(() => assert.ok(0, new Error('e'), 1)),
  attempt(() => assert.ok(0, () => 'x', 1))]);
add(() => [attempt(() => { assert.ok(0, undefined); }), attempt(() => { assert.ok(false, null); })]);

// 13-17: equal, notEqual, strictEqual, notStrictEqual.
add(() => [attempt(() => assert.equal(1, '1')), attempt(() => assert.equal(NaN, NaN)), attempt(() => assert.equal(1, 2)),
  attempt(() => assert.equal('a', 'b', 'own')), attempt(() => assert.equal(null, undefined))]);
add(() => [attempt(() => assert.notEqual(1, 2)), attempt(() => assert.notEqual(1, '1')), attempt(() => assert.notEqual(NaN, NaN))]);
add(() => [attempt(() => assert.strictEqual(1, 1)), attempt(() => assert.strictEqual(1, 2)), attempt(() => assert.strictEqual(1, '1')),
  attempt(() => assert.strictEqual(NaN, NaN)), attempt(() => assert.strictEqual(0, -0))]);
add(() => [attempt(() => assert.strictEqual('a'.repeat(30), 'a'.repeat(29) + 'b')),
  attempt(() => assert.strictEqual('line1\nline2\nline3', 'line1\nlineX\nline3')),
  attempt(() => assert.strictEqual({ a: 1 }, { a: 1 })), attempt(() => assert.strictEqual([1, 2, 3], [1, 2, 4]))]);
add(() => [attempt(() => assert.notStrictEqual(1, 2)), attempt(() => assert.notStrictEqual(1, 1)),
  attempt(() => assert.notStrictEqual('long string here', 'long string here')), attempt(() => { const o = {}; assert.notStrictEqual(o, o); })]);

// 18-23: deepEqual, deepStrictEqual and their negations, with diffs.
add(() => [attempt(() => assert.deepEqual({ a: 1 }, { a: '1' })), attempt(() => assert.deepEqual([1, 2], [1, 3])),
  attempt(() => assert.deepEqual(new Set([1]), new Set(['1']))), attempt(() => assert.deepEqual(/a/g, /a/i))]);
add(() => [attempt(() => assert.deepStrictEqual({ a: 1, b: [1, 2] }, { a: 1, b: [1, 2] })),
  attempt(() => assert.deepStrictEqual({ a: 1, b: [1, 2] }, { a: 1, b: [1, 3] })),
  attempt(() => assert.deepStrictEqual({ a: 1 }, { a: '1' }))]);
add(() => [attempt(() => assert.deepStrictEqual(new Map([[1, { x: 1 }]]), new Map([[1, { x: 2 }]]))),
  attempt(() => assert.deepStrictEqual(new Set([1, 2]), new Set([1, 3]))),
  attempt(() => assert.deepStrictEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10], [1, 2, 3, 4, 5, 6, 7, 8, 9, 11]))]);
add(() => [attempt(() => assert.deepStrictEqual(Object.create(null), {})), attempt(() => assert.deepStrictEqual(new Date(0), new Date(1))),
  attempt(() => assert.deepStrictEqual(new Error('a'), new Error('b'))), attempt(() => assert.deepStrictEqual([1, [2, [3]]], [1, [2, [4]]]))]);
add(() => [attempt(() => assert.notDeepStrictEqual({ a: 1 }, { a: 1 })), attempt(() => assert.notDeepStrictEqual({ a: 1 }, { a: 2 })),
  attempt(() => assert.notDeepEqual({ a: 1 }, { a: '1' })), attempt(() => assert.notDeepEqual([1], [2]))]);
add(() => {
  const big = {};
  for (let i = 0; i < 60; i++) big['key' + i] = i;
  const other = { ...big, key30: -1 };
  return [attempt(() => assert.deepStrictEqual(big, other))];
});

// 24-25: partialDeepStrictEqual.
add(() => [attempt(() => assert.partialDeepStrictEqual({ a: 1, b: 2 }, { a: 1 })),
  attempt(() => assert.partialDeepStrictEqual({ a: 1 }, { a: 1, b: 2 })),
  attempt(() => assert.partialDeepStrictEqual([1, 2, 3], [1, 3])),
  attempt(() => assert.partialDeepStrictEqual(new Map([[1, { a: 1, b: 2 }]]), new Map([[1, { a: 2 }]])))]);
add(() => [attempt(() => assert.partialDeepStrictEqual({ a: { b: 1, c: 2 } }, { a: { b: 2 } }))]);

// 26-33: throws.
const thrower = (error) => () => { throw error; };
add(() => [attempt(() => assert.throws(thrower(new Error('boom')))), attempt(() => assert.throws(thrower(new TypeError('t')), TypeError)),
  attempt(() => assert.throws(thrower(new Error('boom')), /bo+m/)), attempt(() => assert.throws(thrower(new Error('boom')), { message: 'boom', name: 'Error' })),
  attempt(() => assert.throws(thrower(new Error('boom')), (e) => e.message === 'boom'))]);
add(() => [attempt(() => assert.throws(() => {})), attempt(() => assert.throws(() => {}, 'should throw')),
  attempt(() => assert.throws(() => {}, TypeError)), attempt(() => assert.throws(() => {}, /x/, 'own message'))]);
add(() => [attempt(() => assert.throws(thrower(new Error('boom')), TypeError)), attempt(() => assert.throws(thrower(new Error('boom')), /nope/)),
  attempt(() => assert.throws(thrower(new Error('boom')), () => false))]);
add(() => [attempt(() => assert.throws(thrower(Object.assign(new Error('boom'), { code: 'X' })), { message: 'boom', code: 'Y' })),
  attempt(() => assert.throws(thrower(new Error('boom')), { message: /^b/ })),
  attempt(() => assert.throws(thrower(new Error('boom')), { message: /^x/ }))]);
add(() => [attempt(() => assert.throws(1)), attempt(() => assert.throws(thrower(new Error('boom')), 'boom')),
  attempt(() => assert.throws(thrower(new Error('boom')), {})), attempt(() => assert.throws(thrower(new Error('boom')), 1))]);
add(() => [attempt(() => assert.throws(thrower('string thrown'))), attempt(() => assert.throws(thrower(undefined))),
  attempt(() => assert.throws(thrower(42), { message: 'x' })), attempt(() => assert.throws(thrower(null), TypeError))]);
add(() => [attempt(() => assert.throws(thrower(new Error('e')), Error, 'msg as third')), attempt(() => assert.throws(thrower(new Error('e')), { name: 'Error' }, 'unused'))]);
add(() => {
  class Custom extends Error {}
  return [attempt(() => assert.throws(thrower(new Custom('c')), Custom)), attempt(() => assert.throws(thrower(new Error('c')), Custom)),
    attempt(() => assert.throws(thrower(new Custom('c')), Error))];
});

// 34-35: doesNotThrow.
add(() => [attempt(() => assert.doesNotThrow(() => 1)), attempt(() => assert.doesNotThrow(thrower(new Error('bad')))),
  attempt(() => assert.doesNotThrow(thrower(new Error('bad')), 'own')), attempt(() => assert.doesNotThrow(thrower(new TypeError('bad')), TypeError)),
  attempt(() => assert.doesNotThrow(thrower(new TypeError('bad')), RangeError))]);
add(() => [attempt(() => assert.doesNotThrow(thrower(new Error('bad')), /bad/)), attempt(() => assert.doesNotThrow(thrower(new Error('bad')), /good/)),
  attempt(() => assert.doesNotThrow(1))]);

// 36-39: rejects and doesNotReject.
add(async () => [await settle(() => assert.rejects(Promise.reject(new Error('r')))), await settle(() => assert.rejects(async () => { throw new TypeError('t'); }, TypeError)),
  await settle(() => assert.rejects(Promise.resolve(1))), await settle(() => assert.rejects(async () => 1, 'should reject')),
  await settle(() => assert.rejects(Promise.reject(new Error('r')), /nope/))]);
add(async () => [await settle(() => assert.rejects(() => 1)), await settle(() => assert.rejects(1)),
  await settle(() => assert.rejects(() => { throw new Error('sync'); }))]);
add(async () => [await settle(() => assert.doesNotReject(Promise.resolve(1))), await settle(() => assert.doesNotReject(Promise.reject(new Error('r')))),
  await settle(() => assert.doesNotReject(async () => { throw new Error('r'); }, 'own')), await settle(() => assert.doesNotReject(() => 1))]);
add(async () => [await settle(() => assert.rejects(Promise.reject(new Error('r')), { message: 'r' })),
  await settle(() => assert.rejects(Promise.reject(new Error('r')), (e) => e.message === 'r'))]);

// 40-41: match and doesNotMatch.
add(() => [attempt(() => assert.match('abc', /b/)), attempt(() => assert.match('abc', /x/)), attempt(() => assert.match('abc', /x/, 'own')),
  attempt(() => assert.match(1, /x/)), attempt(() => assert.match('abc', 'b'))]);
add(() => [attempt(() => assert.doesNotMatch('abc', /x/)), attempt(() => assert.doesNotMatch('abc', /b/)), attempt(() => assert.doesNotMatch({}, /x/))]);

// 42-43: ifError.
add(() => [attempt(() => assert.ifError(null)), attempt(() => assert.ifError(undefined)), attempt(() => assert.ifError(0)),
  attempt(() => assert.ifError('string error')), attempt(() => assert.ifError(new Error('failed')))]);
add(() => {
  try {
    assert.ifError(new TypeError('origin'));
  } catch (error) {
    return [describe(error), error.actual instanceof TypeError, error.actual.message];
  }
});

// 44-46: fail.
add(() => [attempt(() => assert.fail()), attempt(() => assert.fail('own message')), attempt(() => assert.fail(new TypeError('given')))]);
add(async () => warnings(() => [attempt(() => assert.fail(1, 2)), attempt(() => assert.fail(1, 2, undefined, '>')),
  attempt(() => assert.fail(1, 2, 'msg', '>'))]));
add(() => [attempt(() => assert.fail(() => 'factory'))]);

// 47-50: AssertionError.
add(() => {
  const e = new assert.AssertionError({ actual: 1, expected: 2, operator: 'strictEqual' });
  return [describe(e), e instanceof Error, Object.prototype.toString.call(e), e.toString(), Object.keys(e)];
});
add(() => {
  const e = new assert.AssertionError({ message: 'given', actual: 'a', expected: 'b', operator: 'notStrictEqual' });
  return [describe(e), e.toString()];
});
add(() => [attempt(() => new assert.AssertionError()), attempt(() => new assert.AssertionError(1))]);
add(() => {
  const e = new assert.AssertionError({ actual: [1, 2], expected: [1, 3], operator: 'deepStrictEqual', diff: 'full' });
  return describe(e);
});

// 51-54: the Assert class.
add(() => {
  const a = new assert.Assert();
  return [attempt(() => a.equal(1, '1')), attempt(() => a.deepEqual({ a: 1 }, { a: '1' })), typeof a.ok, a.AssertionError === assert.AssertionError,
    Object.keys(a)];
});
add(() => {
  const a = new assert.Assert({ strict: false });
  return [attempt(() => a.equal(1, '1')), attempt(() => a.deepEqual({ a: 1 }, { a: '1' }))];
});
add(() => [attempt(() => assert.Assert()), attempt(() => new assert.Assert({ diff: 'none' })), attempt(() => new assert.Assert({ diff: 'full' }).ok(1))]);
add(() => {
  const a = new assert.Assert({ skipPrototype: true });
  class A { constructor() { this.x = 1; } }
  return [attempt(() => a.deepStrictEqual(new A(), { x: 1 })), attempt(() => assert.deepStrictEqual(new A(), { x: 1 }))];
});

// 55-56: strict mode.
add(() => [attempt(() => assert.strict.equal(1, '1')), attempt(() => assert.strict.notEqual(1, '1')),
  attempt(() => assert.strict.deepEqual({ a: 1 }, { a: '1' })), attempt(() => assert.strict.notDeepEqual({ a: 1 }, { a: '1' }))]);
add(() => [attempt(() => { assert.strict(0); }), attempt(() => { assert.strict.ok(0); })]);

// 57: values that inspect shows in messages.
add(() => [attempt(() => assert.strictEqual(Symbol('s'), Symbol('s'))), attempt(() => assert.strictEqual(1n, 2n)),
  attempt(() => assert.strictEqual(undefined, null)), attempt(() => assert.strictEqual(() => {}, function named() {})),
  attempt(() => assert.deepStrictEqual(new Uint8Array([1, 2]), new Uint8Array([1, 3]))),
  attempt(() => assert.deepStrictEqual(Buffer.from('ab'), Buffer.from('ac')))]);

// 58-62: the call's expression, for the shapes of calls whose positions
// V8, JavaScriptCore and Ekuma give differently.
add(() => {
  const o = { assert };
  const ü = 0;
  return [
    attempt(() => { assert?.ok(ü); }),
    attempt(() => { assert . ok (0); }),
    attempt(() => { o.assert.strict.ok(0); }),
    attempt(() => { (0, assert.ok)(0); }),
    attempt(() => { assert.ok.call(null, 0); }),
    attempt(() => { Reflect.apply(assert.ok, null, [0]); }),
    attempt(() => { if (ü === 0) assert(ü === 1); }),
    attempt(() => { assert.ok(true), assert.ok(false); }),
    attempt(() => { assert.ok('' === "\u0001"); }),
  ];
});
add(() => attempt(() => {
  assert.ok(0 ||
    0);
}));
// A call on the first line of a module, which shares its line with the
// module wrapper.
add(() => {
  const fs = require('fs');
  const path = require('path');
  const file = path.join(require('os').tmpdir(), 'ramune-assert-first-line-' + process.pid + '.js');
  fs.writeFileSync(file, "require('assert').ok(typeof 1 === 'string');\n");
  try {
    return attempt(() => { require(file); });
  } finally {
    fs.unlinkSync(file);
  }
});
// Code whose source Ramune does not keep, eval code: Node's message has the
// expression, Ramune's is AssertionError's own.
add(() => attempt(() => { eval('assert.ok(0)'); }));
// A tail call: JavaScriptCore and Ekuma have no frame for check, so the
// expression is the call of check.
add(() => {
  const check = (value) => assert.ok(value);
  return attempt(() => { check(0); });
});

module.exports = cases;

// Differential cases for Node's util module (lib/util.js and the internal
// modules it loads: comparisons, parse_args, mime, diff, debounce,
// throttle) and the util binding's natives (parseEnv, getCallSites,
// markPromiseAsHandled), run by testdata/buffer/run.js.
'use strict';

const util = require('util');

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

async function settle(promise) {
  try {
    return { value: await promise };
  } catch (error) {
    return { error: errorInfo(error) };
  }
}

function delay(ms) { return new Promise((resolve) => setTimeout(resolve, ms)); }

// libuv's errno numbers are platform values. Look one up by the error name
// instead of writing the POSIX number into the case.
function systemErrno(name) {
  for (const [errno, pair] of util.getSystemErrorMap()) {
    if (pair[0] === name) return errno;
  }
  throw new Error('missing system error ' + name);
}

// The warnings emitted while fn runs, by name, code and message.
async function warnings(fn) {
  const seen = [];
  const listener = (w) => seen.push([w.name, w.code === undefined ? null : w.code, w.message]);
  process.on('warning', listener);
  try {
    const value = fn();
    await delay(10);
    return { value, warnings: seen };
  } finally {
    process.removeListener('warning', listener);
  }
}

// 0: the exports and what they are.
add(() => Object.keys(util).sort().map((k) => [k, typeof util[k]]));
// 1: the property descriptors of the lazily defined exports.
add(() => ['parseArgs', 'TextDecoder', 'TextEncoder', 'MIMEType', 'MIMEParams', 'diff', 'setTraceSigInt', 'debounce', 'throttle',
  'transferableAbortSignal', 'aborted', 'isDeepStrictEqual'].map((k) => {
  const d = Object.getOwnPropertyDescriptor(util, k);
  return [k, 'value' in d ? 'value' : 'accessor', d.enumerable, d.configurable, d.writable === undefined ? null : d.writable];
}));
// 2: util.types is util/types, and TextEncoder and TextDecoder are the globals.
add(() => [util.types === require('util/types'), util.TextEncoder === TextEncoder, util.TextDecoder === TextDecoder,
  util.inspect === require('util').inspect, util.debug === util.debuglog]);

// 3-12: isDeepStrictEqual.
add(() => [
  util.isDeepStrictEqual(1, 1), util.isDeepStrictEqual(1, '1'), util.isDeepStrictEqual(NaN, NaN),
  util.isDeepStrictEqual(0, -0), util.isDeepStrictEqual(-0, -0), util.isDeepStrictEqual(null, undefined),
  util.isDeepStrictEqual('a', 'a'), util.isDeepStrictEqual(1n, 1n), util.isDeepStrictEqual(Symbol.iterator, Symbol.iterator),
]);
add(() => [
  util.isDeepStrictEqual({ a: 1, b: [1, 2] }, { b: [1, 2], a: 1 }),
  util.isDeepStrictEqual({ a: 1 }, { a: 1, b: undefined }),
  util.isDeepStrictEqual([1, , 3], [1, undefined, 3]),
  util.isDeepStrictEqual([1, 2], { 0: 1, 1: 2, length: 2 }),
  util.isDeepStrictEqual(Object.create(null), {}),
  util.isDeepStrictEqual(Object.create(null), {}, true),
  util.isDeepStrictEqual(new (class A {})(), new (class B {})()),
  util.isDeepStrictEqual(new (class A {})(), new (class B {})(), true),
]);
add(() => {
  const s1 = Symbol('s');
  const a = { [s1]: 1 };
  const b = { [s1]: 1 };
  const c = { [s1]: 2 };
  const hidden = {};
  Object.defineProperty(hidden, 'x', { value: 1, enumerable: false });
  return [util.isDeepStrictEqual(a, b), util.isDeepStrictEqual(a, c), util.isDeepStrictEqual(hidden, {}),
    util.isDeepStrictEqual({ get x() { return 1; } }, { x: 1 })];
});
add(() => [
  util.isDeepStrictEqual(new Map([[1, 'a'], [{ k: 1 }, 'b']]), new Map([[1, 'a'], [{ k: 1 }, 'b']])),
  util.isDeepStrictEqual(new Map([[1, 'a']]), new Map([[1, 'b']])),
  util.isDeepStrictEqual(new Set([1, { a: 1 }]), new Set([{ a: 1 }, 1])),
  util.isDeepStrictEqual(new Set([1, 2]), new Set([1, '2'])),
  util.isDeepStrictEqual(new Map([[NaN, 1]]), new Map([[NaN, 1]])),
  util.isDeepStrictEqual(new WeakMap(), new WeakMap()),
]);
add(() => [
  util.isDeepStrictEqual(new Date(0), new Date(0)), util.isDeepStrictEqual(new Date(0), new Date(1)),
  util.isDeepStrictEqual(new Date(NaN), new Date(NaN)),
  util.isDeepStrictEqual(/a/gi, /a/gi), util.isDeepStrictEqual(/a/g, /a/i), util.isDeepStrictEqual(/a/, /b/),
  (() => { const r = /a/g; r.lastIndex = 2; return util.isDeepStrictEqual(r, /a/g); })(),
  util.isDeepStrictEqual(new Error('x'), new Error('x')), util.isDeepStrictEqual(new Error('x'), new TypeError('x')),
  util.isDeepStrictEqual(new Error('x'), new Error('y')),
  util.isDeepStrictEqual(new Error('x', { cause: 1 }), new Error('x', { cause: 2 })),
]);
add(() => [
  util.isDeepStrictEqual(new Number(1), new Number(1)), util.isDeepStrictEqual(new Number(1), 1),
  util.isDeepStrictEqual(new String('a'), new String('a')), util.isDeepStrictEqual(Object(1n), Object(1n)),
  util.isDeepStrictEqual(Object(Symbol.iterator), Object(Symbol.iterator)),
  util.isDeepStrictEqual(new Boolean(true), new Boolean(false)),
]);
add(() => [
  util.isDeepStrictEqual(new Uint8Array([1, 2]), new Uint8Array([1, 2])),
  util.isDeepStrictEqual(new Uint8Array([1, 2]), new Int8Array([1, 2])),
  util.isDeepStrictEqual(Buffer.from('ab'), new Uint8Array([97, 98])),
  util.isDeepStrictEqual(Buffer.from('ab'), Buffer.from('ab')),
  util.isDeepStrictEqual(new Float64Array([NaN]), new Float64Array([NaN])),
  util.isDeepStrictEqual(new Float64Array([0]), new Float64Array([-0])),
  util.isDeepStrictEqual(new ArrayBuffer(2), new ArrayBuffer(2)),
  util.isDeepStrictEqual(new DataView(new ArrayBuffer(2)), new DataView(new ArrayBuffer(2))),
  util.isDeepStrictEqual(new ArrayBuffer(2), new SharedArrayBuffer(2)),
]);
add(() => {
  const a = { x: 1 }; a.self = a;
  const b = { x: 1 }; b.self = b;
  const c = { x: 1 }; c.self = { x: 1, self: c };
  const p1 = Promise.resolve(1);
  return [util.isDeepStrictEqual(a, b), util.isDeepStrictEqual(a, c), util.isDeepStrictEqual(p1, p1),
    util.isDeepStrictEqual(Promise.resolve(1), Promise.resolve(1)),
    util.isDeepStrictEqual(() => {}, () => {}), util.isDeepStrictEqual(new URL('http://a/b'), new URL('http://a/b')),
    util.isDeepStrictEqual(new URL('http://a/b'), new URL('http://a/c'))];
});
add(() => [
  util.isPartialDeepStrictEqual({ a: 1, b: 2 }, { a: 1 }),
  util.isPartialDeepStrictEqual({ a: 1 }, { a: 1, b: 2 }),
  util.isPartialDeepStrictEqual([1, 2, 3], [1, 3]),
  util.isPartialDeepStrictEqual(new Set([1, 2]), new Set([2])),
  util.isPartialDeepStrictEqual(new Map([[1, { a: 1, b: 2 }]]), new Map([[1, { a: 1 }]])),
]);
add(async () => {
  const subtle = globalThis.crypto.subtle;
  const raw = new Uint8Array(16).fill(7);
  const k1 = await subtle.importKey('raw', raw, 'AES-GCM', true, ['encrypt', 'decrypt']);
  const k2 = await subtle.importKey('raw', raw, 'AES-GCM', true, ['decrypt', 'encrypt']);
  const k3 = await subtle.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']);
  const k4 = await subtle.importKey('raw', new Uint8Array(16).fill(8), 'AES-GCM', true, ['encrypt', 'decrypt']);
  const k5 = await subtle.importKey('raw', raw, 'AES-GCM', true, ['encrypt']);
  return [util.isDeepStrictEqual(k1, k2), util.isDeepStrictEqual(k1, k3), util.isDeepStrictEqual(k1, k4),
    util.isDeepStrictEqual(k1, k5), util.isDeepStrictEqual(k1, {})];
});

// 13-19: parseArgs.
add(() => util.parseArgs({
  args: ['-f', '--bar', 'b', 'pos', '--', '--baz'],
  options: { foo: { type: 'boolean', short: 'f' }, bar: { type: 'string' } },
  allowPositionals: true,
}));
add(() => util.parseArgs({
  args: ['--multi', 'a', '--multi=b', '-abc', '--no-color', '--n=1'],
  options: {
    multi: { type: 'string', multiple: true },
    a: { type: 'boolean', short: 'a' }, b: { type: 'boolean', short: 'b' }, c: { type: 'boolean', short: 'c' },
    color: { type: 'boolean' }, n: { type: 'string', default: '0' }, d: { type: 'string', default: 'dd' },
  },
  allowNegative: true,
  tokens: true,
}));
add(() => [
  attempt(() => util.parseArgs({ args: ['--unknown'], options: {} })),
  attempt(() => util.parseArgs({ args: ['pos'], options: {} })),
  attempt(() => util.parseArgs({ args: ['--s'], options: { s: { type: 'string' } } })),
  attempt(() => util.parseArgs({ args: ['--b=x'], options: { b: { type: 'boolean' } } })),
  attempt(() => util.parseArgs({ args: [], options: { x: { type: 'number' } } })),
  attempt(() => util.parseArgs({ args: [], options: { x: { type: 'string', short: 'xy' } } })),
  attempt(() => util.parseArgs({ args: ['--unknown', 'p'], strict: false })),
]);
add(() => util.parseArgs({ args: ['-s', 'v', '-sv2', '--', '-x'], options: { s: { type: 'string', short: 's', multiple: true } }, allowPositionals: true }));
// 17: parseArgs reads process.argv after the script when given no args.
add(() => {
  const saved = process.argv;
  process.argv = [saved[0], saved[1], '--flag', 'p'];
  try {
    return util.parseArgs({ options: { flag: { type: 'boolean' } }, allowPositionals: true });
  } finally {
    process.argv = saved;
  }
});
add(() => attempt(() => util.parseArgs({ args: ['-x'], options: { x: { type: 'boolean', default: 'no' } } })));
add(() => util.parseArgs({ args: ['--a', '-', '--b', '--c'], options: { a: { type: 'string' }, b: { type: 'string' }, c: { type: 'boolean' } }, strict: false }));

// 20-24: MIMEType and MIMEParams.
add(() => {
  const m = new util.MIMEType('Text/HTML; Charset="utf-8"; foo=bar;x="a\\"b"');
  return [String(m), m.type, m.subtype, m.essence, m.params.get('charset'), m.params.has('foo'), [...m.params.keys()],
    JSON.stringify(m), m.toString() === `${m}`];
});
add(() => {
  const m = new util.MIMEType('application/json');
  m.type = 'Text';
  m.subtype = 'Plain';
  m.params.set('Charset', 'UTF-8');
  m.params.set('q', 'a b');
  m.params.delete('missing');
  return [String(m), [...m.params.entries()], [...m.params.values()], String(m.params), Object.prototype.toString.call(m.params)];
});
add(() => ['', 'text', 'text/', '/plain', 'te xt/plain', 'text/pl@in', 'text/plain;', 'text/plain;a', 'text/plain;a=', 'text/plain; a="b'].map((s) => attempt(() => String(new util.MIMEType(s)))));
add(() => [attempt(() => { const m = new util.MIMEType('a/b'); m.type = ''; return String(m); }),
  attempt(() => { const m = new util.MIMEType('a/b'); m.subtype = 'x y'; return String(m); }),
  attempt(() => { const m = new util.MIMEType('a/b'); m.params.set('k', 'v\n'); return String(m); }),
  attempt(() => { const m = new util.MIMEType('a/b'); m.params.set('k y', 'v'); return String(m); })]);
add(() => {
  const p = new util.MIMEParams();
  p.set('a', '1');
  p.set('b', '');
  return [String(p), p.get('missing'), util.inspect(new util.MIMEType('a/b;c=d'))];
});

// 25-32: parseEnv (src/node_dotenv.cc).
add(() => util.parseEnv('A=1\nB=two words\nC = spaced \n# comment\nD="quoted"\nE=\'single\'\nF=`back`\n'));
add(() => util.parseEnv('A="multi\\nline"\nB=\'no\\nexpand\'\nC="unclosed\nD=after\nE=v # comment\nF="v # not a comment"\n'));
add(() => util.parseEnv('export A=1\nexport  B = 2\nexportC=3\n=nokey\n  =x\nG\nH=\nI= \nJ=last'));
add(() => util.parseEnv('A=1\r\nB=2\r\n\r\nC=3\rD=4'));
add(() => util.parseEnv('Z=1\nb=2\na=3\n10=x\n2=y\né=e\n😀=emoji\n￿=ff\nA=4\nA=5'));
add(() => util.parseEnv('A="a"trailing\nB=\'x\' # c\nC="dq\nD=`bt\nE=e'));
add(() => [util.parseEnv(''), util.parseEnv('\n\n   \n'), util.parseEnv('#only\n#comments'), util.parseEnv('K=\ud800v'), util.parseEnv('=\nA=1')]);
add(() => [attempt(() => util.parseEnv(1)), Object.getPrototypeOf(util.parseEnv('A=1')) === null]);

// 33-35: toUSVString, stripVTControlCharacters, styleText.
add(() => [util.toUSVString('a\ud800b\udc00'), util.toUSVString('😀'), util.toUSVString(12),
  util.stripVTControlCharacters('\u001b[31mred\u001b[39m \u001b]8;;http://x\u0007link\u001b]8;;\u0007'),
  attempt(() => util.stripVTControlCharacters(1))]);
add(() => [
  util.styleText('red', 'x', { validateStream: false }),
  util.styleText(['bold', 'underline'], 'y', { validateStream: false }),
  util.styleText('none', 'z', { validateStream: false }),
  util.styleText('red', 'plain'),
  attempt(() => util.styleText('nocolor', 'x', { validateStream: false })),
  attempt(() => util.styleText('red', 1)),
  attempt(() => util.styleText('red', 'x', { stream: {} })),
  util.styleText('#ff8800', 'hex', { validateStream: false }),
  util.styleText(['dim', 'bold'], 'db', { validateStream: false }),
]);
add(() => util.styleText(['red', 'green'], 'nested ' + util.styleText('blue', 'inner', { validateStream: false }) + ' end', { validateStream: false }));

// 36-37: diff.
add(() => [util.diff('kitten', 'sitting'), util.diff(['a', 'b', 'c'], ['a', 'c', 'd']), util.diff('', 'x')]);
add(() => [attempt(() => util.diff(1, 'a')), attempt(() => util.diff(['a', 1], ['a']))]);

// 38-41: inherits, deprecate, _extend, isArray.
add(() => {
  function A() {}
  A.prototype.hello = function() { return 'hi'; };
  function B() { A.call(this); }
  util.inherits(B, A);
  const b = new B();
  return [B.super_ === A, b.hello(), b instanceof A, Object.getPrototypeOf(B.prototype) === A.prototype,
    attempt(() => util.inherits(B, null)), attempt(() => util.inherits(null, A)), attempt(() => util.inherits(B, {}))];
});
add(async () => {
  const fn = util.deprecate(function original(a, b) { return a + b; }, 'original is deprecated', 'DEP_RMN_1');
  const fn2 = util.deprecate(() => 1, 'arrow is deprecated');
  const r = await warnings(() => [fn(1, 2), fn(3, 4), fn.name, fn.length, fn2()]);
  return r;
});
add(async () => warnings(() => [util._extend({ a: 1 }, { b: 2 }), util.isArray([]), util.isArray({})]));
add(() => [attempt(() => util.deprecate('x', 'msg'), errorName), attempt(() => util.deprecate(() => {}, 1)),
  attempt(() => util.deprecate(() => {}, 'm', 1))]);

// 42-45: callbackify and promisify.
add(async () => {
  async function original(a) { return a * 2; }
  const cb = util.callbackify(original);
  const result = await new Promise((resolve) => cb(21, (err, value) => resolve([err, value])));
  return [cb.name, cb.length, result];
});
add(async () => {
  const falsy = util.callbackify(() => Promise.reject(null));
  const thrown = util.callbackify(() => Promise.reject(new Error('boom')));
  const r1 = await new Promise((resolve) => falsy((err) => resolve(errorInfo(err))));
  const r2 = await new Promise((resolve) => thrown((err) => resolve(errorInfo(err))));
  const r3 = await new Promise((resolve) => util.callbackify(() => Promise.reject(null))((err) => resolve(err.reason)));
  return [r1, r2, r3, attempt(() => util.callbackify(1)), attempt(() => util.callbackify(async () => {})(1))];
});
add(async () => {
  function cbStyle(a, b, callback) { setTimeout(() => callback(null, a + b), 0); }
  function cbError(callback) { callback(new Error('failed')); }
  const p = util.promisify(cbStyle);
  const custom = function() {};
  custom[util.promisify.custom] = () => 'custom';
  return [await p(1, 2), await settle(util.promisify(cbError)()), util.promisify(custom) === custom[util.promisify.custom],
    util.promisify.custom === Symbol.for('nodejs.util.promisify.custom'), util.promisify(p) === p, p.name,
    attempt(() => util.promisify(1))];
});
add(async () => {
  const sleep = util.promisify(setTimeout);
  const imm = util.promisify(setImmediate);
  return [await sleep(1, 'slept'), await imm('immediate'), sleep === require('timers/promises').setTimeout];
});

// 46-47: debuglog.
add(() => {
  const log = util.debuglog('rmnutiltest');
  return [typeof log, log.enabled, util.debuglog('rmnutiltest').enabled];
});
add(() => {
  let calledWith;
  const log = util.debuglog('rmnutiltest2', (fn) => { calledWith = typeof fn; });
  log('x');
  return [calledWith === undefined || calledWith === 'function', log.enabled];
});

// 48-50: system errors, errno exceptions, signals. The errno numbers and
// the signals are the platform's.
add(() => {
  const enoent = systemErrno('ENOENT');
  const eacces = systemErrno('EACCES');
  return [util.getSystemErrorName(enoent), util.getSystemErrorMessage(enoent), util.getSystemErrorMap().get(eacces),
    attempt(() => util.getSystemErrorName(2)), attempt(() => util.getSystemErrorName('x'))];
});
add(() => {
  const enoent = systemErrno('ENOENT');
  const econnrefused = systemErrno('ECONNREFUSED');
  const e1 = util._errnoException(enoent, 'open', 'extra');
  const e2 = util._exceptionWithHostPort(econnrefused, 'connect', '127.0.0.1', 80, 'more');
  return [errorInfo(e1), e1.errno === enoent, e1.syscall, errorInfo(e2), e2.address, e2.port];
});
add(() => [util.convertProcessSignalToExitCode('SIGINT'), util.convertProcessSignalToExitCode('SIGTERM'),
  attempt(() => util.convertProcessSignalToExitCode('SIGNOPE'), errorName), attempt(() => util.convertProcessSignalToExitCode(2), errorName)]);

// 51-53: aborted, transferableAbortSignal, transferableAbortController.
add(async () => {
  const ac = new AbortController();
  const resource = {};
  const p = util.aborted(ac.signal, resource);
  let settled = false;
  p.then(() => { settled = true; });
  await delay(5);
  const before = settled;
  ac.abort();
  await p;
  const already = await util.aborted(AbortSignal.abort(), {});
  return [before, settled, already];
});
add(async () => [await settle(util.aborted({}, {})), await settle(util.aborted(new AbortController().signal, 1)),
  await settle(util.aborted(undefined, {}))]);
add(() => {
  const ac = new AbortController();
  const s = util.transferableAbortSignal(ac.signal);
  const c = util.transferableAbortController();
  return [s === ac.signal, c instanceof AbortController, c.signal instanceof AbortSignal, c.signal.aborted,
    attempt(() => util.transferableAbortSignal({}))];
});

// 54: markPromiseAsHandled keeps a rejection from being reported.
add(async () => {
  const reported = [];
  const listener = (reason) => reported.push(String(reason));
  process.on('unhandledRejection', listener);
  try {
    const p = Promise.reject(new Error('marked'));
    util.markPromiseAsHandled(p);
    Promise.reject(new Error('unmarked')).catch(() => {});
    await delay(20);
    return reported;
  } finally {
    process.removeListener('unhandledRejection', listener);
  }
});

// 55-57: debounce and throttle.
add(async () => {
  const calls = [];
  const debounced = util.debounce((x) => { calls.push(x); return x * 10; }, 10);
  const p1 = debounced(1);
  const p2 = debounced(2);
  const results = await Promise.all([p1, p2]);
  return [calls, results, typeof debounced.flush, typeof debounced.cancel];
});
add(async () => {
  const calls = [];
  const debounced = util.debounce((x) => { calls.push(x); }, 50, { leading: true });
  await debounced('a');
  debounced('b');
  debounced.flush();
  await delay(5);
  return [calls, attempt(() => util.debounce(1, 1)), attempt(() => util.debounce(() => {}, -1))];
});
add(async () => {
  const calls = [];
  const throttled = util.throttle(async (x) => { calls.push(x); return x; }, 2, 20);
  const results = await Promise.all([throttled(1), throttled(2), throttled(3)]);
  return [calls, results, attempt(() => util.throttle(() => {}, 0, 1)), attempt(() => util.throttle(() => {}, 1, 1, { overflow: 'x' }))];
});

// 58: getCallSites (columns are an engine's positions). The calls are not
// tail calls, which JavaScriptCore and Ekuma run in place of the caller's
// frame in strict code.
add(() => {
  function inner() { const sites = util.getCallSites(2); return sites; }
  function outer() { const sites = inner(); return sites; }
  const sites = outer();
  return [sites.length, sites.map((s) => [s.functionName, typeof s.scriptId, s.scriptName === __filename, s.lineNumber > 0,
    Object.getPrototypeOf(s), Object.keys(s)]), attempt(() => util.getCallSites(0)), attempt(() => util.getCallSites(201)),
  attempt(() => util.getCallSites({ sourceMap: 1 }))];
});
add(() => {
  const sites = util.getCallSites();
  return [sites.length > 0, sites[0].lineNumber, sites[0].scriptName === __filename];
});

// 60: setTraceSigInt.
add(() => [attempt(() => util.setTraceSigInt(false)), attempt(() => util.setTraceSigInt(1)),
  attempt(() => { util.setTraceSigInt(true); util.setTraceSigInt(false); return 'started'; })]);

// 61: format and inspect still come from the inspect port.
add(() => [util.format('%s=%d %j %o', 'a', 1.5, { x: 1 }, [1]), util.inspect({ a: [1, { b: 2 }] }, { depth: 0 }),
  util.formatWithOptions({ colors: false }, '%O', { a: 1 })]);

// 62-63: util's lazily loaded exports, in a worker, whose util has not been
// read. Read or written, such a property becomes a data property of util;
// written through an object that inherits it, it becomes the object's own.
function inWorker(source) {
  const { Worker } = require('worker_threads');
  return new Promise((resolve, reject) => {
    const worker = new Worker(source, { eval: true });
    worker.once('message', resolve);
    worker.once('error', reject);
  });
}
add(() => inWorker(`
  const util = require('util');
  const { parentPort } = require('worker_threads');
  const heir = Object.create(util);
  heir.diff = 1;
  const own = Object.getOwnPropertyDescriptor(heir, 'diff');
  const read = typeof util.diff;
  const after = Object.getOwnPropertyDescriptor(util, 'diff');
  util.MIMEType = 2;
  const written = Object.getOwnPropertyDescriptor(util, 'MIMEType');
  parentPort.postMessage([own, read, 'value' in after, after.writable, after.enumerable, after.configurable, written]);
`));
add(() => inWorker(`
  const util = require('util');
  const { parentPort } = require('worker_threads');
  const before = Object.getOwnPropertyDescriptor(util, 'parseArgs');
  parentPort.postMessage(['value' in before, typeof before.value, before.writable, before.enumerable, before.configurable]);
`));

// 64: getCallSites through native frames (Array.prototype.map) and deeper
// than the frames asked for.
add(() => {
  function leaf() { const sites = util.getCallSites(14); return sites; }
  function recurse(n) {
    if (n === 0) { const r = leaf(); return r; }
    const r = [n].map(function step() { const s = recurse(n - 1); return s; })[0];
    return r;
  }
  const sites = recurse(30);
  return sites.map((s) => [s.functionName, s.scriptName === __filename]);
});

// 65: util.aborted waits for AbortSignal.timeout(), which does not keep the
// event loop alive; the reasons of abort() and AbortSignal.abort() given
// none, and the timeout's.
add(async () => {
  const describe = (r) => [r instanceof DOMException, r.name, r.code, r.message];
  const ac = new AbortController();
  ac.abort();
  const timeout = AbortSignal.timeout(1);
  const resource = {};
  const keep = setTimeout(() => {}, 1000);
  await util.aborted(timeout, resource);
  clearTimeout(keep);
  return [describe(ac.signal.reason), describe(AbortSignal.abort().reason), describe(timeout.reason), typeof resource];
});

module.exports = cases;

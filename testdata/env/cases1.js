// Differential cases for process.env (Node's src/node_env_var.cc), the
// environments of workers and child processes, and the os functions that
// read the environment, run by testdata/buffer/run.js. Every case uses
// variables named RMN_ENV_* and removes them, and reports the environment
// only through them, so the ambient environment does not change the results.
'use strict';

const cp = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { Worker, SHARE_ENV } = require('worker_threads');

const env = process.env;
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

function ours() {
  return Object.keys(env).filter((k) => k.startsWith('RMN_ENV_'));
}

function clear() {
  for (const k of ours()) delete env[k];
}

// Each case starts and ends without RMN_ENV_ variables.
function run(fn) {
  return () => {
    clear();
    try {
      const result = fn();
      if (result && typeof result.then === 'function') {
        return result.finally(clear);
      }
      clear();
      return result;
    } catch (error) {
      clear();
      throw error;
    }
  };
}

// process.env's own shape: an object of its own class, whose prototype has
// only its constructor.
add(run(() => {
  const proto = Object.getPrototypeOf(env);
  const ctorDesc = Object.getOwnPropertyDescriptor(proto, 'constructor');
  const envDesc = Object.getOwnPropertyDescriptor(process, 'env');
  return [
    proto === Object.prototype,
    Object.getPrototypeOf(proto) === Object.prototype,
    Object.getOwnPropertyNames(proto),
    Object.getOwnPropertySymbols(proto).length,
    typeof ctorDesc.value, ctorDesc.value.name, ctorDesc.value.length,
    ctorDesc.writable, ctorDesc.enumerable, ctorDesc.configurable,
    ctorDesc.value.prototype === proto,
    env instanceof ctorDesc.value,
    Object.prototype.toString.call(env),
    typeof env.hasOwnProperty, typeof env.valueOf,
    envDesc.writable, envDesc.enumerable, envDesc.configurable, envDesc.value === env,
    Object.isExtensible(env),
  ];
}));

// Values are strings.
add(run(() => {
  const values = [1, 1.5, -0, true, null, undefined, 'text', '', { toString() { return 'custom'; } },
    [1, 2], { valueOf() { return 'valueOf'; }, toString() { return 'toString'; } }];
  return values.map((value) => {
    env.RMN_ENV_V = value;
    return [env.RMN_ENV_V, typeof env.RMN_ENV_V];
  });
}));

// An empty value is a variable.
add(run(() => {
  env.RMN_ENV_EMPTY = '';
  return [
    env.RMN_ENV_EMPTY, 'RMN_ENV_EMPTY' in env, ours(),
    Object.getOwnPropertyDescriptor(env, 'RMN_ENV_EMPTY'),
    env.hasOwnProperty('RMN_ENV_EMPTY'),
    Object.prototype.propertyIsEnumerable.call(env, 'RMN_ENV_EMPTY'),
  ];
}));

// A missing variable reads undefined, and has neither a descriptor nor a key.
add(run(() => [
  env.RMN_ENV_MISSING, 'RMN_ENV_MISSING' in env,
  Object.getOwnPropertyDescriptor(env, 'RMN_ENV_MISSING'),
  env.hasOwnProperty('RMN_ENV_MISSING'),
]));

// Symbols: none is read, none can be set.
add(run(() => {
  const sym = Symbol('rmn');
  return [
    env[Symbol.iterator], env[Symbol.toStringTag], env[sym],
    Symbol.iterator in env, sym in env,
    Object.getOwnPropertySymbols(env).length,
    Reflect.ownKeys(env).every((k) => typeof k === 'string'),
    Object.getOwnPropertyDescriptor(env, Symbol.iterator),
    attempt(() => { env[sym] = 'x'; }, errorName),
    attempt(() => Reflect.set(env, sym, 'x'), errorName),
    attempt(() => { env.RMN_ENV_SYM = Symbol('value'); }, errorName),
    'RMN_ENV_SYM' in env,
    delete env[sym],
  ];
}));

// delete always succeeds.
add(run(() => {
  env.RMN_ENV_DEL = 'd';
  return [
    delete env.RMN_ENV_DEL, env.RMN_ENV_DEL, 'RMN_ENV_DEL' in env,
    delete env.RMN_ENV_DEL, delete env.RMN_ENV_NEVER, Reflect.deleteProperty(env, 'RMN_ENV_NEVER'),
    delete env.toString, typeof env.toString,
  ];
}));

// The process's environment takes no name with '=' and no empty name.
// (macOS's getenv(3) ends a name at '=', so the name before it is unset.)
add(run(() => {
  env['RMN_ENV_UNSET=B'] = 'v';
  env[''] = 'v';
  return [env['RMN_ENV_UNSET=B'], 'RMN_ENV_UNSET=B' in env, env[''], '' in env, ours()];
}));

// Keys that are array indices are names like any other.
add(run(() => {
  env[73] = 'seventy-three';
  const result = [env[73], env['73'], '73' in env, 73 in env, Object.keys(env).includes('73')];
  delete env[73];
  result.push(env[73], '73' in env);
  return result;
}));

// A name or a value ends at a NUL, as a C string does.
add(run(() => {
  env['RMN_ENV_NUL\u0000tail'] = 'before\u0000after';
  return [
    env.RMN_ENV_NUL, env['RMN_ENV_NUL\u0000other'], 'RMN_ENV_NUL\u0000x' in env, ours(),
  ];
}));

// A lone surrogate becomes U+FFFD, in a name or a value.
add(run(() => {
  env.RMN_ENV_LONE = 'a\ud800b\udc00c';
  env['RMN_ENV_\ud800'] = 'name';
  return [env.RMN_ENV_LONE, env['RMN_ENV_�'], ours()];
}));

// defineProperty takes a writable, enumerable and configurable data
// descriptor, and nothing else.
add(run(() => {
  const descriptors = [
    { value: 'full', writable: true, enumerable: true, configurable: true },
    { value: 5, writable: true, enumerable: true, configurable: true },
    { value: 'partial' },
    { value: 'no-writable', enumerable: true, configurable: true },
    { value: 'false', writable: false, enumerable: true, configurable: true },
    { value: 'false', writable: true, enumerable: false, configurable: true },
    { value: 'false', writable: true, enumerable: true, configurable: false },
    { get() { return 'g'; } },
    { set(v) {} },
    { get() { return 'g'; }, enumerable: true, configurable: true },
    {},
    { writable: true, enumerable: true, configurable: true },
  ];
  return descriptors.map((descriptor, i) => {
    const name = 'RMN_ENV_DEF' + i;
    const result = attempt(() => Object.defineProperty(env, name, descriptor) === env);
    return [result, env[name]];
  });
}));

// Reflect.defineProperty throws as Object.defineProperty does, and a
// Symbol key with a data descriptor fails as its name's conversion does.
add(run(() => [
  attempt(() => Reflect.defineProperty(env, 'RMN_ENV_R', { value: 'r' })),
  attempt(() => [Reflect.defineProperty(env, 'RMN_ENV_R', { value: 'r', writable: true, enumerable: true, configurable: true }), env.RMN_ENV_R]),
  attempt(() => Object.defineProperty(env, Symbol('s'), { value: 1 })),
  attempt(() => Object.defineProperty(env, Symbol('s'), { value: 1, writable: true, enumerable: true, configurable: true }), errorName),
  attempt(() => Object.defineProperty(env, Symbol('s'), { get() {} })),
]));

// Variables keep their place when set again, and go to the end when set
// after a delete.
add(run(() => {
  env.RMN_ENV_O1 = '1';
  env.RMN_ENV_O2 = '2';
  env.RMN_ENV_O3 = '3';
  const first = ours();
  env.RMN_ENV_O1 = 'again';
  const second = ours();
  delete env.RMN_ENV_O2;
  env.RMN_ENV_O2 = 'back';
  return [first, second, ours(), env.RMN_ENV_O1];
}));

// The ways of copying and listing process.env see the same variables.
add(run(() => {
  env.RMN_ENV_C1 = 'one';
  env.RMN_ENV_C2 = 'two';
  const pick = (o) => Object.keys(o).filter((k) => k.startsWith('RMN_ENV_')).map((k) => [k, o[k]]);
  const forIn = [];
  for (const k in env) if (k.startsWith('RMN_ENV_')) forIn.push(k);
  return [
    pick({ ...env }),
    pick(JSON.parse(JSON.stringify(env))),
    pick(Object.assign({}, env)),
    Object.entries(env).filter(([k]) => k.startsWith('RMN_ENV_')),
    Object.getOwnPropertyNames(env).filter((k) => k.startsWith('RMN_ENV_')),
    Reflect.ownKeys(env).filter((k) => k.startsWith('RMN_ENV_')),
    forIn,
  ];
}));

// Object.assign and Reflect.set write variables.
add(run(() => {
  Object.assign(env, { RMN_ENV_ASSIGN: 5 });
  return [env.RMN_ENV_ASSIGN, Reflect.set(env, 'RMN_ENV_RS', 7), env.RMN_ENV_RS, Reflect.get(env, 'RMN_ENV_RS', {})];
}));

// process.env cannot be made non-extensible, sealed or frozen.
add(run(() => [
  Reflect.preventExtensions(env),
  attempt(() => Object.preventExtensions(env), errorName),
  attempt(() => Object.freeze(env), errorName),
  attempt(() => Object.seal(env), errorName),
  Object.isExtensible(env), Object.isFrozen(env), Object.isSealed(env),
]));

// A missing variable falls through to the prototype; a variable comes first.
add(run(() => {
  const before = ['toString' in env, typeof env.toString, env.hasOwnProperty('toString'), 'hasOwnProperty' in env];
  env.toString = 'shadowed';
  const during = [typeof env.toString, env.toString, env.hasOwnProperty('toString'), Object.keys(env).includes('toString')];
  delete env.toString;
  return [before, during, typeof env.toString];
}));

// The prototype can be replaced.
add(run(() => {
  const proto = Object.getPrototypeOf(env);
  Object.setPrototypeOf(env, null);
  const during = [Object.getPrototypeOf(env), typeof env.hasOwnProperty, 'toString' in env];
  Object.setPrototypeOf(env, proto);
  return [during, typeof env.hasOwnProperty];
}));

// A set on an object that inherits from process.env makes a property of
// that object.
add(run(() => {
  env.RMN_ENV_BASE = 'base';
  const derived = Object.create(env);
  derived.RMN_ENV_DERIVED = 'own';
  return [
    derived.RMN_ENV_BASE, Object.keys(derived), derived.hasOwnProperty('RMN_ENV_DERIVED'),
    env.RMN_ENV_DERIVED, ours(),
  ];
}));

// os.tmpdir() reads the environment's temporary variables in the platform's
// order and removes a trailing separator, except at a root.
add(run(() => {
  const saved = {};
  for (const k of ['TMPDIR', 'TMP', 'TEMP']) saved[k] = env[k];
  const win = process.platform === 'win32';
  const trimWindows = (p) => p.length > 1 && p.endsWith('\\') && p[p.length - 2] !== ':' ? p.slice(0, -1) : p;
  const fallback = win ? trimWindows((env.SystemRoot || env.windir) + '\\temp') : '/tmp';
  const checks = win ? [
    [{ TEMP: 'X:\\rmn\\env\\tmpdir\\' }, 'X:\\rmn\\env\\tmpdir'],
    [{ TEMP: 'X:\\rmn\\env\\tmpdir\\\\' }, 'X:\\rmn\\env\\tmpdir\\'],
    [{ TEMP: '', TMP: 'X:\\rmn\\env\\tmp' }, 'X:\\rmn\\env\\tmp'],
    [{ TEMP: 'X:\\rmn\\env\\temp\\', TMP: 'X:\\rmn\\env\\tmp' }, 'X:\\rmn\\env\\temp'],
    [{ TEMP: 'X:\\' }, 'X:\\'],
    [{ TMPDIR: 'X:\\ignored' }, fallback],
  ] : [
    [{ TMPDIR: '/rmn/env/tmpdir/' }, '/rmn/env/tmpdir'],
    [{ TMPDIR: '/rmn/env/tmpdir//' }, '/rmn/env/tmpdir/'],
    [{ TMPDIR: '', TMP: '/rmn/env/tmp' }, '/rmn/env/tmp'],
    [{ TMP: '', TEMP: '/rmn/env/temp/' }, '/rmn/env/temp'],
    [{ TMPDIR: '/' }, '/'],
    [{}, fallback],
  ];
  try {
    return checks.map(([vars, want]) => {
      for (const k of ['TMPDIR', 'TMP', 'TEMP']) {
        if (vars[k] === undefined) delete env[k];
        else env[k] = vars[k];
      }
      return os.tmpdir() === want;
    });
  } finally {
    for (const k of ['TMPDIR', 'TMP', 'TEMP']) {
      if (saved[k] === undefined) delete env[k];
      else env[k] = saved[k];
    }
  }
}));

// The variable os.homedir() reads: uv_os_homedir reads USERPROFILE on win32.
const homeVar = process.platform === 'win32' ? 'USERPROFILE' : 'HOME';

// os.homedir() reads HOME, or else the user database. On win32 it reads
// USERPROFILE, or else the profile directory of the process's token, and
// uv_os_homedir refuses a USERPROFILE shorter than three characters with
// ENOENT, where an empty HOME is the answer: that refusal compares as the
// empty answer.
function emptyHome() {
  if (process.platform !== 'win32') return os.homedir();
  try {
    return ['returned', os.homedir()];
  } catch (error) {
    return error.code === 'ERR_SYSTEM_ERROR' && error.info && error.info.code === 'ENOENT' ? '' : errorInfo(error);
  }
}
add(run(() => {
  const saved = env[homeVar];
  try {
    env[homeVar] = '/rmn/env/home';
    const set = os.homedir();
    env[homeVar] = '';
    const empty = emptyHome();
    delete env[homeVar];
    const database = os.homedir();
    return [set, empty, typeof database, database.length > 0, database !== set];
  } finally {
    if (saved === undefined) delete env[homeVar];
    else env[homeVar] = saved;
  }
}));

// A worker gets a copy of its parent's environment, the variables of its
// env option, or its parent's own with SHARE_ENV.
const workerSource = `
const { parentPort } = require('worker_threads');
const os = require('os');
const names = Object.keys(process.env).filter((k) => k.startsWith('RMN_ENV_') || /^[0-9]/.test(k)).sort();
const result = { names, a: process.env.RMN_ENV_A === undefined ? null : process.env.RMN_ENV_A };
process.env.RMN_ENV_FROM_WORKER = 'w';
process.env[process.platform === 'win32' ? 'USERPROFILE' : 'HOME'] = '/rmn/env/worker-home';
result.homedir = os.homedir();
process.env.RMN_ENV_EQ = 'eq';
result.eq = 'RMN_ENV_EQ' in process.env;
// (macOS's getenv(3) ends a name at '=', so the name before it is unset.)
process.env['RMN_ENV_UNSET=B'] = 'v';
result.equalsSign = process.env['RMN_ENV_UNSET=B'] === undefined ? null : process.env['RMN_ENV_UNSET=B'];
parentPort.postMessage(result);
`;

// A variable set right after the Worker is made is not in its copy.
function workerResult(options) {
  return new Promise((resolve) => {
    let worker;
    try {
      worker = new Worker(workerSource, { eval: true, ...options });
    } catch (error) {
      resolve({ thrown: errorInfo(error) });
      return;
    }
    if (options.env !== SHARE_ENV) env.RMN_ENV_AFTER = 'set after the Worker';
    worker.on('message', resolve);
    worker.on('error', (error) => resolve({ error: errorInfo(error) }));
  });
}

function withHome(fn) {
  return async () => {
    const saved = env[homeVar];
    env[homeVar] = '/rmn/env/main-home';
    try {
      return await fn();
    } finally {
      if (saved === undefined) delete env[homeVar];
      else env[homeVar] = saved;
    }
  };
}

add(run(withHome(async () => {
  env.RMN_ENV_A = 'a';
  const result = await workerResult({});
  return [result, ours(), os.homedir()];
})));

add(run(withHome(async () => {
  env.RMN_ENV_A = 'a';
  const result = await workerResult({ env: null });
  return [result, ours()];
})));

add(run(withHome(async () => {
  const option = Object.create({ RMN_ENV_INHERITED: 'i' });
  Object.assign(option, {
    RMN_ENV_A: 1, RMN_ENV_U: undefined, 7: 'index', '07': 'not an index',
    4294967295: 'not an index either', 4294967294: 'index', [Symbol('s')]: 'symbol',
  });
  const result = await workerResult({ env: option });
  return [result, ours()];
})));

add(run(withHome(async () => {
  env.RMN_ENV_A = 'a';
  const result = await workerResult({ env: SHARE_ENV });
  const after = [ours(), env[homeVar], os.homedir()];
  return [result, after];
})));

add(run(async () => [
  await workerResult({ env: 5 }),
  await workerResult({ env: 'string' }),
  await workerResult({ env: { RMN_ENV_S: Symbol('v') } }).then((r) => ({ thrown: errorName(r.thrown) })),
]));

// A child process gets process.env's variables, or exactly those of its env
// option: inherited ones too, but none whose value is undefined.
function childEnv(output) {
  return String(output).split('\n').filter((line) => line.startsWith('RMN_ENV_')).sort();
}

add(run(() => {
  env.RMN_ENV_X = 'x';
  env.RMN_ENV_Y = 'y';
  delete env.RMN_ENV_Y;
  return [
    childEnv(cp.execFileSync('/usr/bin/env')),
    childEnv(cp.spawnSync('/usr/bin/env').stdout),
    childEnv(cp.execSync('env')),
  ];
}));

add(run(() => {
  env.RMN_ENV_NOT_PASSED = 'no';
  const option = Object.create({ RMN_ENV_INHERITED: 'i' });
  Object.assign(option, {
    RMN_ENV_OWN: 'o', RMN_ENV_UNDEF: undefined, RMN_ENV_NULL: null, RMN_ENV_NUM: 3,
    RMN_ENV_OBJ: { toString() { return 'p\u0000q'; } }, PATH: '/usr/bin:/bin',
  });
  return [
    childEnv(cp.execFileSync('/usr/bin/env', [], { env: option })),
    childEnv(cp.spawnSync('/usr/bin/env', [], { env: option }).stdout),
  ];
}));

add(run(() => [
  attempt(() => cp.execFileSync(process.execPath, [], { env: { 'RMN_ENV_A\u0000B': 'v' } })),
  attempt(() => cp.execFileSync(process.execPath, [], { env: { RMN_ENV_A: 'v\u0000w' } })),
  attempt(() => cp.spawnSync(process.execPath, [], { env: { RMN_ENV_A: 'v\u0000w' } })),
  attempt(() => cp.execFileSync(process.execPath, [], { env: { RMN_ENV_A: Symbol('s') } }), errorName),
]));

// Once process.env is another object, a child gets that object's own
// variables.
add(run(() => {
  const saved = process.env;
  process.env = { RMN_ENV_REPLACED: 'r', PATH: '/usr/bin:/bin' };
  try {
    return childEnv(cp.execFileSync('/usr/bin/env'));
  } finally {
    process.env = saved;
  }
}));

// A command without a slash is looked up in the PATH of the child's
// environment, or in /usr/bin:/bin without one.
add(run(async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'rmn-env-'));
  const savedPath = env.PATH;
  try {
    fs.writeFileSync(path.join(dir, 'rmn-env-tool'), '#!/bin/sh\necho "tool:$RMN_ENV_X"\n', { mode: 0o755 });
    fs.writeFileSync(path.join(dir, 'rmn-env-noexec'), 'not executable\n', { mode: 0o644 });
    env.RMN_ENV_X = 'x';
    env.PATH = dir + ':' + savedPath;
    const results = [
      String(cp.execFileSync('rmn-env-tool')).trim(),
      String(cp.spawnSync('rmn-env-tool').stdout).trim(),
      String(cp.execSync('rmn-env-tool')).trim(),
      String(cp.execFileSync('ls', ['-d', '/'], { env: {} })).trim(),
      String(cp.execFileSync('rmn-env-tool', [], { env: { PATH: dir, RMN_ENV_X: 'option' } })).trim(),
    ];
    results.push(await new Promise((resolve) => {
      const child = cp.spawn('rmn-env-tool');
      let out = '';
      child.stdout.on('data', (d) => { out += d; });
      child.on('close', () => resolve(out.trim()));
    }));
    results.push(attempt(() => cp.execFileSync('rmn-env-noexec'), (e) => e.code));
    results.push(attempt(() => cp.execFileSync('rmn-env-missing'), (e) => e.code));
    return results;
  } finally {
    env.PATH = savedPath;
    fs.rmSync(dir, { recursive: true, force: true });
  }
}));


// Windows has no TMPDIR, no /usr/bin/env and no POSIX executable-path or
// shell-tool semantics. os.tmpdir() reads TEMP and TMP there instead.
if (process.platform === 'win32') {
  const reasons = {
    26: 'Windows has no /usr/bin/env for this child-process comparison',
    27: 'Windows has no /usr/bin/env for this child-process comparison',
    29: 'Windows has no /usr/bin/env for this child-process comparison',
    30: 'Windows has no POSIX shell tools or executable bits for this PATH comparison',
  };
  for (const [index, reason] of Object.entries(reasons)) cases[index] = () => ({ corpusSkip: reason });
}

module.exports = cases;

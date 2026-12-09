'use strict';
// process.chdir, process.cwd and process.umask differential cases. One case
// per entry; a case returns a value or a promise of one, which
// ../buffer/run.js serializes. The working directory, the temporary
// directory and the directories the cases make are masked, and each case
// restores the directory and the mask it changes.
const fs = require('fs');
const os = require('os');
const path = require('path');
const { Worker } = require('worker_threads');

const start = process.cwd();
const tmp = fs.realpathSync(os.tmpdir());

function makeMasker(dir) {
  const pairs = [[start, '<start>'], [tmp, '<tmp>']];
  if (dir !== undefined) pairs.push([fs.realpathSync(dir), '<dir>'], [dir, '<dir>']);
  pairs.sort((a, b) => b[0].length - a[0].length);
  return function mask(s) {
    if (typeof s !== 'string') return s;
    for (const [from, to] of pairs) s = s.split(from).join(to);
    // Separators after a masked directory are path separators Node prints
    // with '\\' on win32; the masked form uses '/' on every platform.
    if (process.platform === 'win32') s = s.replace(/(<(?:start|tmp|dir)>)([^\s'"]*)/g, (m, base, rest) => base + rest.replace(/\\/g, '/'));
    return s;
  };
}
const mask = makeMasker();

// libuv's error numbers are the negated errno values on Unix and numbers of
// its own on win32 (UV_ENOENT is -4058 there): on win32 an error number is
// compared as the Unix number of the same error.
const unixErrnos = { ENOENT: -2 };
function portableErrno(errno) {
  if (process.platform !== 'win32' || typeof errno !== 'number') return errno;
  const name = require('util').getSystemErrorName(errno);
  return Object.hasOwn(unixErrnos, name) ? unixErrnos[name] : errno;
}
function errInfo(e, maskPath) {
  if (e === null || typeof e !== 'object') return ['thrown', typeof e];
  const m = maskPath || mask;
  const props = {};
  for (const k of Object.keys(e)) props[k] = k === 'errno' ? portableErrno(e[k]) : m(e[k]);
  return [e.name, m(e.message), props];
}
function attempt(fn, maskPath) {
  try {
    return ['returned', (maskPath || mask)(fn())];
  } catch (e) {
    return errInfo(e, maskPath);
  }
}
// fn(dir, mask) runs in a new directory under the temporary one, which is
// removed afterwards; the working directory is the start one again.
function inTempDir(fn) {
  const dir = fs.mkdtempSync(path.join(tmp, 'ramune-cwd-'));
  try {
    return fn(dir, makeMasker(dir));
  } finally {
    process.chdir(start);
    fs.rmSync(dir, { recursive: true, force: true });
  }
}
function withMask(fn) {
  const old = process.umask(0o22);
  try {
    return fn();
  } finally {
    process.umask(old);
  }
}
function runWorker(src, onMessage) {
  return new Promise((resolve) => {
    const w = new Worker(src, { eval: true });
    const log = [];
    w.on('message', (m) => {
      const r = onMessage ? onMessage(m, w) : m;
      if (r !== undefined) log.push(r);
    });
    w.on('error', (e) => log.push(['error', errInfo(e)]));
    w.on('exit', (code) => resolve([log, code]));
  });
}

module.exports = [
  // 0: the functions.
  () => ['chdir', 'cwd', 'umask'].map((name) => {
    const d = Object.getOwnPropertyDescriptor(process, name);
    return [name, typeof d.value, d.value.name, d.value.length, d.writable, d.enumerable, d.configurable,
      d.value.disabled === undefined ? null : d.value.disabled];
  }),

  // 1: chdir takes a string only.
  () => [1, undefined, null, true, Buffer.from('/'), new URL('file:///'), {}, Symbol('s')].map(
    (v) => attempt(() => process.chdir(v))),

  // 2: a directory that is not there.
  () => [attempt(() => process.chdir('/nonexistent-ramune-directory')), mask(process.cwd())],

  // 3: a file, an empty path, and a path through a file.
  () => inTempDir((dir, m) => {
    const file = path.join(dir, 'file');
    fs.writeFileSync(file, 'x');
    return [
      attempt(() => process.chdir(file), m),
      attempt(() => process.chdir(''), m),
      attempt(() => process.chdir(path.join(file, 'sub')), m),
      m(process.cwd()),
    ];
  }),

  // 4: absolute and relative changes, and what follows the directory.
  () => inTempDir((dir, m) => {
    const pwd = process.env.PWD;
    const out = [];
    process.chdir(dir);
    out.push(m(process.cwd()));
    fs.mkdirSync('sub');
    process.chdir('sub');
    out.push(m(process.cwd()));
    fs.writeFileSync('relative.txt', 'written in sub');
    out.push(fs.readFileSync(path.join(dir, 'sub', 'relative.txt'), 'utf8'));
    out.push(m(path.resolve('x')));
    process.chdir('..');
    out.push(m(process.cwd()));
    process.chdir('./sub/../sub/.');
    out.push(m(process.cwd()));
    process.chdir('/');
    out.push(process.cwd() === path.parse(process.cwd()).root);
    out.push(process.env.PWD === pwd);
    return out;
  }),

  // 5: the path ends at a NUL, as uv_chdir's C string does.
  () => inTempDir((dir, m) => {
    const out = [attempt(() => process.chdir(dir + '\0/nonexistent'), m)];
    out.push(m(process.cwd()));
    return out;
  }),

  // 6: process.cwd() keeps the directory once it is removed, until a chdir.
  () => inTempDir((dir, m) => {
    const sub = path.join(dir, 'gone');
    fs.mkdirSync(sub);
    process.chdir(sub);
    const before = process.cwd();
    fs.rmdirSync(sub);
    const after = attempt(() => process.cwd(), m);
    return [m(before), after];
  }),

  // 7: a chdir that fails keeps the directory.
  () => inTempDir((dir, m) => {
    process.chdir(dir);
    const failed = attempt(() => process.chdir('missing'), m);
    return [failed, m(process.cwd())];
  }),

  // 8: umask reads and sets.
  () => withMask(() => [
    typeof process.umask(),
    process.umask(),
    process.umask(0o27),
    process.umask(),
    process.umask('644'),
    process.umask(undefined),
    process.umask(0),
    process.umask(0o777),
    process.umask(18),
    process.umask('0'),
  ]),

  // 9: what umask refuses.
  () => withMask(() => {
    const before = process.umask();
    return ['8', '0o22', '', ' 22', '-1', '1e3', -1, 1.5, 2 ** 32, NaN, Infinity, null, true, {}, [], 22n]
      .map((v) => attempt(() => process.umask(v)).concat([process.umask() === before]));
  }),

  // 10: a worker may not change the process's directory or mask.
  () => runWorker(`
    const { parentPort } = require('worker_threads');
    function info(fn) {
      try { return ['returned', fn()]; } catch (e) { return [e.name, e.code, e.message]; }
    }
    parentPort.postMessage([
      [process.chdir.name, process.chdir.length, process.chdir.disabled],
      [process.cwd.name, process.cwd.length],
      [process.umask.name, process.umask.length],
      info(() => process.chdir('/')),
      info(() => process.chdir(1)),
      typeof process.umask(),
      info(() => process.umask(0o22)),
      info(() => process.umask('zz')),
      info(() => process.umask(undefined) === process.umask()),
    ]);
  `),

  // 11: a worker's directory and mask are the process's, read again after
  // the main thread's chdir.
  () => {
    const dir = fs.mkdtempSync(path.join(tmp, 'ramune-cwd-'));
    const m = makeMasker(dir);
    const old = process.umask(0o27);
    process.chdir(dir);
    return runWorker(`
      const { parentPort } = require('worker_threads');
      parentPort.on('message', (m) => {
        if (m === 'again') { parentPort.postMessage(['cwd', process.cwd()]); parentPort.close(); }
      });
      parentPort.postMessage(['cwd', process.cwd()]);
      parentPort.postMessage(['umask', process.umask()]);
    `, (msg, w) => {
      if (msg[0] === 'umask') {
        process.chdir(path.join(dir, '..'));
        w.postMessage('again');
      }
      if (msg[0] === 'umask') return [msg[0], msg[1] === process.umask()];
      return [msg[0], m(String(msg[1]))];
    }).finally(() => {
      process.chdir(start);
      process.umask(old);
      fs.rmSync(dir, { recursive: true, force: true });
    });
  },
];
// Windows cannot remove a process's working directory, its C library's
// _umask, which process.umask calls there, keeps the 0o600 bits of a mask
// only, and libuv reports a chdir to a file (ERROR_DIRECTORY) as ENOENT.
if (process.platform === 'win32') {
  const reasons = {
    3: 'libuv on win32 reports a chdir to a file or through one as ENOENT, not ENOTDIR',
    6: 'Windows cannot remove the working directory of its process',
    8: 'Node on win32 keeps the 0o600 bits of a mask only, as the C library\'s _umask does',
  };
  for (const [index, reason] of Object.entries(reasons)) module.exports[index] = () => ({ corpusSkip: reason });
}

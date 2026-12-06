// Differential cases for Node.js's fs module, run by testdata/buffer/run.js.
// Every fixture is built under one temporary root, and paths in results are masked as
// <root> so that the results hold on any machine.
'use strict';
const fs = require('fs');
const fsp = fs.promises;
const path = require('path');
const os = require('os');
const url = require('url');
const { pathToFileURL, URL } = url;
const { Readable } = require('stream');
const { once } = require('events');
const { Buffer } = require('buffer');

const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-fs-')));
const rootURL = pathToFileURL(root).href;

function mask(value) {
  if (typeof value === 'string') {
    return value
      .split(rootURL).join('file://<root>')
      .split(rootURL.slice('file://'.length)).join('<root>')
      .split(root).join('<root>');
  }
  if (Array.isArray(value)) return value.map(mask);
  if (value !== null && typeof value === 'object') {
    const proto = Object.getPrototypeOf(value);
    if (proto === Object.prototype || proto === null) {
      const out = {};
      for (const key of Object.keys(value)) out[key] = mask(value[key]);
      return out;
    }
  }
  return value;
}

function ownErrorString(e, key) {
  if (!Object.prototype.hasOwnProperty.call(e, key) || e[key] === undefined) return null;
  return mask(String(e[key]));
}

function err(e) {
  let errno = null;
  if (e.errno !== undefined) {
    errno = e.code !== undefined && os.constants.errno[e.code] !== undefined &&
      e.errno === -os.constants.errno[e.code] ? 'matches code' : e.errno;
  }
  return {
    name: e.name,
    code: e.code === undefined ? null : e.code,
    message: mask(String(e.message)),
    keys: Object.keys(e).sort(),
    errno,
    syscall: ownErrorString(e, 'syscall'),
    path: ownErrorString(e, 'path'),
    dest: ownErrorString(e, 'dest'),
  };
}

function st(stats, include) {
  if (stats === null || stats === undefined) return stats;
  const out = {
    isFile: stats.isFile(),
    isDirectory: stats.isDirectory(),
    isSymbolicLink: stats.isSymbolicLink(),
    isFIFO: stats.isFIFO(),
    isSocket: stats.isSocket(),
    isBlockDevice: stats.isBlockDevice(),
    isCharacterDevice: stats.isCharacterDevice(),
    size: stats.size,
    nlink: stats.nlink,
    devType: typeof stats.dev,
    inoType: typeof stats.ino,
    atimeMsType: typeof stats.atimeMs,
    mtimeType: typeof stats.mtime,
    birthtimeType: typeof stats.birthtime,
  };
  if (include !== undefined && include.mode) {
    out.mode = typeof stats.mode === 'bigint' ? stats.mode & 0o777n : stats.mode & 0o777;
  }
  if (include !== undefined && include.mtime) out.mtimeMs = stats.mtimeMs;
  return out;
}

function statfsTypes(stats) {
  return {
    type: typeof stats.type,
    bsize: typeof stats.bsize,
    frsize: typeof stats.frsize,
    blocks: typeof stats.blocks,
    bfree: typeof stats.bfree,
    bavail: typeof stats.bavail,
    files: typeof stats.files,
    ffree: typeof stats.ffree,
  };
}

function direntInfo(dirent) {
  return {
    name: dirent.name,
    nameIsBuffer: Buffer.isBuffer(dirent.name),
    parentPath: mask(String(dirent.parentPath)),
    parentPathIsBuffer: Buffer.isBuffer(dirent.parentPath),
    isFile: dirent.isFile(),
    isDirectory: dirent.isDirectory(),
    isSymbolicLink: dirent.isSymbolicLink(),
    isFIFO: dirent.isFIFO(),
    isSocket: dirent.isSocket(),
    isBlockDevice: dirent.isBlockDevice(),
    isCharacterDevice: dirent.isCharacterDevice(),
  };
}

function direntNameKey(dirent) {
  return Buffer.isBuffer(dirent.name) ? dirent.name.toString('utf8') : dirent.name;
}

function direntsInfo(dirents) {
  return dirents.slice().sort((a, b) => {
    const an = direntNameKey(a);
    const bn = direntNameKey(b);
    return an < bn ? -1 : an > bn ? 1 : 0;
  }).map(direntInfo);
}

function errorify(value) {
  return value instanceof Error ? err(value) : value;
}

function capture(fn) {
  try {
    return { value: errorify(fn()) };
  } catch (e) {
    return { error: err(e) };
  }
}

function captureOk(fn) {
  const out = capture(fn);
  return out.error === undefined ? { value: 'ok' } : out;
}

function invoke(fn, ...args) {
  return new Promise((resolve) => {
    try {
      fn(...args, (...values) => resolve(values.map(errorify)));
    } catch (e) {
      resolve([err(e)]);
    }
  });
}

async function invokeCaptured(fn, ...args) {
  try {
    return { args: await invoke(fn, ...args) };
  } catch (e) {
    return { thrown: err(e) };
  }
}

async function callbackOk(fn, ...args) {
  const values = await invoke(fn, ...args);
  return values[0] === null || values[0] === undefined ? { value: 'ok' } : { error: values[0] };
}

async function settle(promise) {
  try {
    return { value: errorify(await promise) };
  } catch (e) {
    return { error: err(e) };
  }
}

async function settleOk(promise) {
  const out = await settle(promise);
  return out.error === undefined ? { value: 'ok' } : out;
}

let warnings = [];
process.on('warning', (warning) => {
  warnings.push({
    name: warning.name,
    code: warning.code === undefined ? null : warning.code,
    message: mask(String(warning.message)),
  });
});

function test(name, body) {
  return async function runCase() {
    warnings = [];
    const dir = path.join(root, name);
    let result;
    try {
      result = mask(await body(dir));
    } catch (e) {
      result = { uncaught: err(e) };
    }
    await new Promise((resolve) => setImmediate(resolve));
    const seen = warnings;
    warnings = [];
    return { result, warnings: seen };
  };
}

const cases = [];
const caseNames = [];
function add(name, body) {
  caseNames.push(name);
  cases.push(test(name, body));
}

function add3(base, body) {
  add(base + '-sync', async (dir) => body(dir, 'sync'));
  add(base + '-callback', async (dir) => body(dir, 'callback'));
  add(base + '-promise', async (dir) => body(dir, 'promise'));
}

async function forStyles(body) {
  const out = {};
  for (const style of ['sync', 'callback', 'promise']) out[style] = await body(style);
  return out;
}

function setup(dir) {
  fs.mkdirSync(dir, { recursive: true });
  return dir;
}

function fp(dir, name) {
  return path.join(dir, name);
}

function writeFixture(dir, name, data) {
  const file = fp(dir, name);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, data === undefined ? 'abcdef' : data);
  return file;
}

function makeCaseFile(dir, name, data) {
  setup(dir);
  return writeFixture(dir, name === undefined ? 'file' : name, data);
}

function fileState(file) {
  if (!fs.existsSync(file)) return { exists: false };
  return { exists: true, content: fs.readFileSync(file) };
}

function sorted(values) {
  return values.slice().sort();
}

function typeOutcomes(type) {
  return { fdType: type };
}

async function readFileOp(style, file, options) {
  if (style === 'sync') return capture(() => fs.readFileSync(file, options));
  if (style === 'callback') {
    const values = await invoke(fs.readFile, file, options);
    return values[0] === null || values[0] === undefined ? { value: values[1] } : { error: values[0] };
  }
  return settle(fsp.readFile(file, options));
}

async function writeFileOp(style, file, data, options) {
  if (style === 'sync') return captureOk(() => fs.writeFileSync(file, data, options));
  if (style === 'callback') return callbackOk(fs.writeFile, file, data, options);
  return settleOk(fsp.writeFile(file, data, options));
}

async function appendFileOp(style, file, data, options) {
  if (style === 'sync') return captureOk(() => fs.appendFileSync(file, data, options));
  if (style === 'callback') return callbackOk(fs.appendFile, file, data, options);
  return settleOk(fsp.appendFile(file, data, options));
}

function openSyncOutcome(file, flags, mode) {
  const out = capture(() => fs.openSync(file, flags, mode));
  if (typeof out.value === 'number') {
    fs.closeSync(out.value);
    return { value: typeOutcomes('number') };
  }
  return out;
}

async function openCallbackOutcome(file, flags, mode) {
  try {
    const values = await invoke(fs.open, file, flags, mode);
    const error = values[0];
    const fd = values[1];
    if (typeof fd === 'number') {
      await invoke(fs.close, fd);
      return { value: typeOutcomes('number') };
    }
    return error === null || error === undefined ? { value: null } : { error };
  } catch (e) {
    return { error: err(e) };
  }
}

async function openPromiseOutcome(file, flags, mode) {
  try {
    const handle = await fsp.open(file, flags, mode);
    const type = typeof handle.fd;
    await handle.close();
    return { value: typeOutcomes(type) };
  } catch (e) {
    return { error: err(e) };
  }
}

async function openOp(style, file, flags, mode) {
  if (style === 'sync') return openSyncOutcome(file, flags, mode);
  if (style === 'callback') return openCallbackOutcome(file, flags, mode);
  return openPromiseOutcome(file, flags, mode);
}

// An error that shows a file descriptor shows a number that depends on the
// descriptors the process holds; maskFd writes it as <fd>.
function maskFd(outcome, fd) {
  if (outcome.error !== undefined && typeof outcome.error.message === 'string') {
    outcome.error.message = outcome.error.message.split(`(${fd})`).join('(<fd>)');
  }
  return outcome;
}

async function withFd(file, flags, body) {
  const fd = fs.openSync(file, flags);
  try {
    return await body(fd);
  } finally {
    fs.closeSync(fd);
  }
}

async function withHandle(file, flags, body) {
  const handle = await fsp.open(file, flags);
  try {
    return await body(handle);
  } finally {
    await handle.close();
  }
}

function readCallbackResult(values, inspectLength) {
  const error = values[0];
  const bytesRead = values[1];
  const buffer = values[2];
  const length = inspectLength === undefined ? bytesRead || 0 : inspectLength;
  return {
    error: error === null || error === undefined ? null : error,
    bytesRead: bytesRead === undefined ? null : bytesRead,
    bufferHex: buffer === undefined ? null : hexOfView(buffer.subarray(0, length)),
    bufferType: buffer === undefined ? null : viewType(buffer),
  };
}

function promiseReadResult(value) {
  return {
    bytesRead: value.bytesRead,
    bufferHex: hexOfView(value.buffer),
    bufferType: viewType(value.buffer),
  };
}

function writeCallbackResult(values) {
  const error = values[0];
  return {
    error: error === null || error === undefined ? null : error,
    bytesWritten: values[1] === undefined ? null : values[1],
    bufferType: values[2] === undefined ? null : Object.prototype.toString.call(values[2]),
  };
}


function hexOfView(view) {
  const bytes = Buffer.isBuffer(view) ? view : Buffer.from(view.buffer, view.byteOffset, view.byteLength);
  return bytes.toString('hex');
}

function viewType(view) {
  return Object.prototype.toString.call(view);
}

function plainOutcome(outcome) {
  return outcome.error === undefined ? outcome.value : { error: outcome.error };
}

function bareOutcome(outcome) {
  return outcome.error === undefined ? outcome.value : outcome.error;
}

function fixedTimes(stats) {
  return st(stats, { mtime: true });
}

// Reading whole files: encodings, flags, file descriptors, URLs, Buffer paths and errors.
// Unless an API path is itself the subject, each case performs the same operation through
// fsSync, the callback API and fs.promises, in that order.
async function readFileEverywhere(dir, data, options) {
  const file = makeCaseFile(dir, 'input', data);
  return forStyles(async (style) => readFileOp(style, file, options));
}

function addReadFileCase(name, data, options) {
  add(name, async (dir) => readFileEverywhere(dir, data, options));
}

addReadFileCase('readfile-utf8', 'héllo €\n', 'utf8');
addReadFileCase('readfile-latin1', Buffer.from([0x61, 0xe9, 0xff, 0x0a]), 'latin1');
addReadFileCase('readfile-base64', 'hello', 'base64');
addReadFileCase('readfile-hex', 'hello', 'hex');
addReadFileCase('readfile-buffer-default', 'héllo', undefined);
addReadFileCase('readfile-encoding-null', 'héllo', { encoding: null });
addReadFileCase('readfile-encoding-buffer-invalid', 'abc', 'buffer');
addReadFileCase('readfile-empty', '', 'utf8');
addReadFileCase('readfile-flag-rplus', 'abc', { flag: 'r+' });

add('readfile-flag-aplus-missing', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'created-by-a-plus-' + style);
  const outcome = await readFileOp(style, file, { flag: 'a+' });
  return Object.assign(outcome, { state: fileState(file) });
}));

add('readfile-flag-wx-existing', async (dir) => {
  const file = makeCaseFile(dir, 'existing', 'abc');
  return forStyles(async (style) => readFileOp(style, file, { flag: 'wx' }));
});

add('readfile-flag-wx-missing', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'created-by-wx-' + style);
  const outcome = await readFileOp(style, file, { flag: 'wx' });
  return Object.assign(outcome, { state: fileState(file) });
}));

add('readfile-fd-sync', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withFd(file, 'r', async (fd) => readFileOp('sync', fd, 'utf8'));
});

add('readfile-fd-callback', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withFd(file, 'r', async (fd) => readFileOp('callback', fd, 'utf8'));
});

add('readfile-fd-filehandle', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => readFileOp('promise', handle, 'utf8'));
});

add('readfile-fd-promise-number-invalid', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withFd(file, 'r', async (fd) => maskFd(await readFileOp('promise', fd, 'utf8'), fd));
});

add('readfile-fd-current-position-sync', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withFd(file, 'r', async (fd) => {
    const first = Buffer.alloc(2);
    const bytesRead = fs.readSync(fd, first, 0, 2, null);
    const rest = await readFileOp('sync', fd, 'utf8');
    return { bytesRead, first, rest };
  });
});

add('readfile-fd-current-position-callback', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withFd(file, 'r', async (fd) => {
    const first = Buffer.alloc(2);
    const bytesRead = fs.readSync(fd, first, 0, 2, null);
    const rest = await readFileOp('callback', fd, 'utf8');
    return { bytesRead, first, rest };
  });
});

add('readfile-fd-current-position-filehandle', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withHandle(file, 'r', async (handle) => {
    const first = await handle.read(Buffer.alloc(2), 0, 2, null);
    const rest = await readFileOp('promise', handle, 'utf8');
    return { first: promiseReadResult(first), rest };
  });
});

add('readfile-url', async (dir) => {
  const file = makeCaseFile(dir, 'url input', 'abc');
  return forStyles(async (style) => readFileOp(style, pathToFileURL(file), 'utf8'));
});

add('readfile-buffer-path', async (dir) => {
  const file = makeCaseFile(dir, 'buffer-input', 'abc');
  return forStyles(async (style) => readFileOp(style, Buffer.from(file), 'utf8'));
});

add('readfile-directory-eisdir', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readFileOp(style, dir, 'utf8'));
});

add('readfile-missing-enoent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readFileOp(style, fp(dir, 'missing'), 'utf8'));
});

add('readfile-invalid-encoding', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => readFileOp(style, file, 'not-an-encoding'));
});

add('readfile-abort-already-aborted', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => {
    const controller = new AbortController();
    controller.abort();
    return readFileOp(style, file, { signal: controller.signal });
  });
});

add('readfile-supplied-buffer', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => readFileOp(style, file, { buffer: Buffer.alloc(8) }));
});

add('readfile-supplied-buffer-too-small', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return forStyles(async (style) => readFileOp(style, file, { buffer: Buffer.alloc(3) }));
});

add('readfile-supplied-buffer-function', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => readFileOp(style, file, { buffer: (size) => Buffer.alloc(size) }));
});

// Writing and appending whole files: data types, encodings, flags, flush and errors.
async function writeThenState(style, file, data, options) {
  const outcome = await writeFileOp(style, file, data, options);
  return Object.assign(outcome, { state: fileState(file) });
}

function addWriteFileCase(name, data, options, initial) {
  add(name, async (dir) => forStyles(async (style) => {
    setup(dir);
    const file = fp(dir, 'output-' + style);
    if (initial !== undefined) fs.writeFileSync(file, initial);
    return writeThenState(style, file, data, options);
  }));
}

addWriteFileCase('writefile-string', 'héllo €', undefined);
addWriteFileCase('writefile-buffer', Buffer.from([0, 1, 0x61, 0xff]), undefined);
addWriteFileCase('writefile-typedarray', new Uint8Array([0x61, 0x62, 0x63]), undefined);
addWriteFileCase('writefile-dataview', new DataView(new Uint8Array([1, 2, 3]).buffer), undefined);
addWriteFileCase('writefile-encoding-latin1', 'aéÿ', 'latin1');
addWriteFileCase('writefile-encoding-base64', 'aGVsbG8=', 'base64');
addWriteFileCase('writefile-encoding-hex', '616263', 'hex');
addWriteFileCase('writefile-mode-option', 'abc', { mode: 0o700 });
addWriteFileCase('writefile-flag-append', 'cd', { flag: 'a' }, 'ab');
addWriteFileCase('writefile-flag-wx-missing', 'abc', { flag: 'wx' });
addWriteFileCase('writefile-flag-wx-existing', 'abc', { flag: 'wx' }, 'old');
addWriteFileCase('writefile-flush', 'abc', { flush: true });
addWriteFileCase('writefile-truncates-existing', 'xy', undefined, 'abcdef');
addWriteFileCase('writefile-invalid-data-object', {}, undefined);
addWriteFileCase('writefile-invalid-data-number', 42, undefined);

add('writefile-abort-already-aborted', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  const controller = new AbortController();
  controller.abort();
  return writeThenState(style, file, 'abc', { signal: controller.signal });
}));

add('writefile-fd-sync', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await withFd(file, 'w', async (fd) => writeFileOp('sync', fd, 'abc'));
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-fd-callback', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await withFd(file, 'w', async (fd) => writeFileOp('callback', fd, 'abc'));
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-fd-filehandle', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await withHandle(file, 'w', async (handle) => writeFileOp('promise', handle, 'abc'));
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-fd-promise-number-invalid', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return withFd(file, 'w', async (fd) => maskFd(await writeFileOp('promise', fd, 'abc'), fd));
});

add('writefile-fd-current-position-sync', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  const outcome = await withFd(file, 'r+', async (fd) => {
    fs.readSync(fd, Buffer.alloc(2), 0, 2, null);
    return writeFileOp('sync', fd, 'XY');
  });
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-fd-current-position-callback', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  const outcome = await withFd(file, 'r+', async (fd) => {
    fs.readSync(fd, Buffer.alloc(2), 0, 2, null);
    return writeFileOp('callback', fd, 'XY');
  });
  return Object.assign(outcome, { state: fileState(file) });
});

function addAppendFileCase(name, data, options, initial) {
  add(name, async (dir) => forStyles(async (style) => {
    setup(dir);
    const file = fp(dir, 'output-' + style);
    if (initial !== undefined) fs.writeFileSync(file, initial);
    const outcome = await appendFileOp(style, file, data, options);
    return Object.assign(outcome, { state: fileState(file) });
  }));
}

addAppendFileCase('appendfile-creates-missing', 'abc', undefined);
addAppendFileCase('appendfile-appends-string', 'cd', undefined, 'ab');
addAppendFileCase('appendfile-appends-buffer', Buffer.from('cd'), undefined, 'ab');
addAppendFileCase('appendfile-encoding-hex', '6364', 'hex', 'ab');
addAppendFileCase('appendfile-flag-wx-existing', 'cd', { flag: 'wx' }, 'ab');
addAppendFileCase('appendfile-flush', 'cd', { flush: true }, 'ab');

add('writefile-promise-async-iterable', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  async function* chunks() {
    yield Buffer.from('ab');
    yield new Uint8Array(Buffer.from('cd'));
    yield 'ef';
  }
  const outcome = await writeFileOp('promise', file, chunks());
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-promise-sync-iterable', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await writeFileOp('promise', file, ['ab', Buffer.from('cd')]);
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-promise-readable-stream', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await writeFileOp('promise', file, Readable.from(['ab', 'cd']));
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-sync-iterable-invalid', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await writeFileOp('sync', file, ['ab']);
  return Object.assign(outcome, { state: fileState(file) });
});

add('writefile-callback-iterable-invalid', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await writeFileOp('callback', file, ['ab']);
  return Object.assign(outcome, { state: fileState(file) });
});

// Opening files: every documented flag string, numeric flags, mode and invalid flags.
async function openFlagCase(dir, flags, initial) {
  return forStyles(async (style) => {
    setup(dir);
    const file = fp(dir, 'target-' + style);
    if (initial !== undefined) fs.writeFileSync(file, initial);
    const outcome = await openOp(style, file, flags);
    return Object.assign(outcome, { state: fileState(file) });
  });
}

function addOpenFlagCase(name, flags, initial) {
  add(name, async (dir) => openFlagCase(dir, flags, initial));
}

addOpenFlagCase('open-flag-r-existing', 'r', 'abc');
addOpenFlagCase('open-flag-r-missing', 'r');
addOpenFlagCase('open-flag-rplus-existing', 'r+', 'abc');
addOpenFlagCase('open-flag-rplus-missing', 'r+');
addOpenFlagCase('open-flag-rsplus-existing', 'rs+', 'abc');
addOpenFlagCase('open-flag-w-existing', 'w', 'abcdef');
addOpenFlagCase('open-flag-w-missing', 'w');
addOpenFlagCase('open-flag-wx-existing', 'wx', 'abc');
addOpenFlagCase('open-flag-wx-missing', 'wx');
addOpenFlagCase('open-flag-wplus-existing', 'w+', 'abcdef');
addOpenFlagCase('open-flag-wplus-missing', 'w+');
addOpenFlagCase('open-flag-wxplus-existing', 'wx+', 'abc');
addOpenFlagCase('open-flag-wxplus-missing', 'wx+');
addOpenFlagCase('open-flag-a-existing', 'a', 'abc');
addOpenFlagCase('open-flag-a-missing', 'a');
addOpenFlagCase('open-flag-ax-existing', 'ax', 'abc');
addOpenFlagCase('open-flag-ax-missing', 'ax');
addOpenFlagCase('open-flag-aplus-existing', 'a+', 'abc');
addOpenFlagCase('open-flag-aplus-missing', 'a+');
addOpenFlagCase('open-flag-axplus-existing', 'ax+', 'abc');
addOpenFlagCase('open-flag-axplus-missing', 'ax+');
addOpenFlagCase('open-flag-as-existing', 'as', 'abc');
addOpenFlagCase('open-flag-asplus-existing', 'as+', 'abc');

add('open-flag-aliases', async (dir) => {
  setup(dir);
  const out = {};
  for (const [alias, initial] of [
    ['rs', 'abc'], ['sr', 'abc'], ['xw', undefined], ['xa', undefined], ['sa', undefined],
    ['sr+', 'abc'], ['xw+', undefined], ['xa+', undefined], ['sa+', undefined],
  ]) {
    const file = fp(dir, 'alias-' + alias);
    if (initial !== undefined) fs.writeFileSync(file, initial);
    out[alias] = await openOp('sync', file, alias);
  }
  return out;
});

add('open-numeric-flag-readonly', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => openOp(style, file, fs.constants.O_RDONLY));
});

add('open-numeric-flag-write-create-trunc', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abcdef');
  const outcome = await openOp(style, file, fs.constants.O_WRONLY | fs.constants.O_CREAT | fs.constants.O_TRUNC);
  return Object.assign(outcome, { state: fileState(file) });
}));

add('open-numeric-flag-create-excl', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abc');
  return openOp(style, file, fs.constants.O_RDWR | fs.constants.O_CREAT | fs.constants.O_EXCL);
}));

add('open-mode-option', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  const outcome = await openOp(style, file, 'w', 0o700);
  return Object.assign(outcome, { state: fileState(file) });
}));

add('open-flag-invalid-string', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => openOp(style, file, 'xyz'));
});

add('open-flag-invalid-object', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => openOp(style, file, {}));
});

add('open-flag-numeric-out-of-range', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => openOp(style, file, 2 ** 31));
});

// Reading and writing through descriptors, including positions and the options-object forms.
async function withResource(style, file, flags, body) {
  if (style === 'promise') return withHandle(file, flags, body);
  return withFd(file, flags, body);
}

async function fdReadOp(style, resource, buffer, offset, length, position) {
  if (style === 'sync') {
    const out = capture(() => fs.readSync(resource, buffer, offset, length, position));
    return out.error === undefined ? { value: { bytesRead: out.value, bufferHex: hexOfView(buffer), bufferType: viewType(buffer) } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.read, resource, buffer, offset, length, position);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: readCallbackResult(values) };
  }
  const out = await settle(resource.read(buffer, offset, length, position));
  return out.error === undefined ? { value: promiseReadResult(out.value) } : out;
}

async function fdReadOptionsOp(style, resource, buffer, options) {
  if (style === 'sync') {
    const out = capture(() => fs.readSync(resource, buffer, options));
    return out.error === undefined ? { value: { bytesRead: out.value, bufferHex: hexOfView(buffer), bufferType: viewType(buffer) } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.read, resource, buffer, options);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: readCallbackResult(values) };
  }
  const out = await settle(resource.read(Object.assign({ buffer }, options)));
  return out.error === undefined ? { value: promiseReadResult(out.value) } : out;
}

function addFdReadCase(name, body) {
  add(name, async (dir) => {
    const file = makeCaseFile(dir, 'input', 'abcdef');
    return forStyles(async (style) => withResource(style, file, 'r', (resource) => body(resource, style)));
  });
}

addFdReadCase('read-position-null-sequential', async (resource, style) => {
  const first = await fdReadOp(style, resource, Buffer.alloc(3), 0, 3, null);
  const second = await fdReadOp(style, resource, Buffer.alloc(3), 0, 3, null);
  return { first, second };
});

addFdReadCase('read-explicit-position-does-not-advance', async (resource, style) => {
  const positioned = await fdReadOp(style, resource, Buffer.alloc(2), 0, 2, 2);
  const current = await fdReadOp(style, resource, Buffer.alloc(2), 0, 2, null);
  return { positioned, current };
});

addFdReadCase('read-position-negative-one', async (resource, style) => {
  const first = await fdReadOp(style, resource, Buffer.alloc(2), 0, 2, -1);
  const second = await fdReadOp(style, resource, Buffer.alloc(2), 0, 2, null);
  return { first, second };
});

addFdReadCase('read-position-bigint', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(2), 0, 2, 2n));

addFdReadCase('read-position-past-end', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(4), 0, 4, 100));

addFdReadCase('read-offset-slice', async (resource, style) => {
  const buffer = Buffer.from('........');
  return fdReadOp(style, resource, buffer, 2, 3, 0);
});

addFdReadCase('read-zero-length-empty-buffer', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(0), 0, 0, 0));

addFdReadCase('read-empty-buffer-nonzero-length', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(0), 0, 1, 0));

addFdReadCase('read-too-small-buffer', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(4), 2, 3, 0));

addFdReadCase('read-negative-offset', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(4), -1, 2, 0));

addFdReadCase('read-negative-length', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(4), 0, -1, 0));

addFdReadCase('read-position-negative-two', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(2), 0, 2, -2));

addFdReadCase('read-position-float', async (resource, style) => fdReadOp(style, resource, Buffer.alloc(2), 0, 2, 1.5));

addFdReadCase('read-options-object', async (resource, style) => fdReadOptionsOp(style, resource, Buffer.alloc(6), {
  offset: 1, length: 3, position: 2,
}));

addFdReadCase('read-options-empty-object', async (resource, style) => fdReadOptionsOp(style, resource, Buffer.alloc(4), {}));

add('read-minimal-arguments', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return forStyles(async (style) => withResource(style, file, 'r', async (resource) => {
    const buffer = Buffer.alloc(3);
    if (style === 'sync') {
      const out = capture(() => fs.readSync(resource, buffer));
      return out.error === undefined ? { value: { bytesRead: out.value, bufferHex: hexOfView(buffer), bufferType: viewType(buffer) } } : out;
    }
    if (style === 'callback') {
      const values = await invoke(fs.read, resource, buffer);
      if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
      return { value: readCallbackResult(values) };
    }
    const out = await settle(resource.read(buffer));
    return out.error === undefined ? { value: promiseReadResult(out.value) } : out;
  }));
});

add('read-callback-default-buffer-forms', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withFd(file, 'r', async (fd) => {
    const plain = await invoke(fs.read, fd);
    const params = await invoke(fs.read, fd, {
      buffer: Buffer.alloc(4), offset: 0, length: 2, position: 3,
    });
    return {
      plain: readCallbackResult(plain, 6),
      params: readCallbackResult(params),
    };
  });
});

async function fdWriteBufferOp(style, resource, buffer, offset, length, position) {
  if (style === 'sync') {
    const out = capture(() => fs.writeSync(resource, buffer, offset, length, position));
    return out.error === undefined ? { value: { bytesWritten: out.value, bufferHex: hexOfView(buffer), bufferType: viewType(buffer) } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.write, resource, buffer, offset, length, position);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: writeCallbackResult(values) };
  }
  const out = await settle(resource.write(buffer, offset, length, position));
  return out.error === undefined ? {
    value: { bytesWritten: out.value.bytesWritten, bufferHex: hexOfView(out.value.buffer), bufferType: viewType(out.value.buffer) },
  } : out;
}

async function fdWriteBufferOptionsOp(style, resource, buffer, options) {
  if (style === 'sync') {
    const out = capture(() => fs.writeSync(resource, buffer, options));
    return out.error === undefined ? { value: { bytesWritten: out.value, bufferHex: hexOfView(buffer), bufferType: viewType(buffer) } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.write, resource, buffer, options);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: writeCallbackResult(values) };
  }
  const out = await settle(resource.write(buffer, options));
  return out.error === undefined ? {
    value: { bytesWritten: out.value.bytesWritten, bufferHex: hexOfView(out.value.buffer), bufferType: viewType(out.value.buffer) },
  } : out;
}

async function fdWriteStringOp(style, resource, string, position, encoding) {
  if (style === 'sync') {
    const out = capture(() => fs.writeSync(resource, string, position, encoding));
    return out.error === undefined ? { value: { bytesWritten: out.value, string } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.write, resource, string, position, encoding);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: writeCallbackResult(values) };
  }
  const out = await settle(resource.write(string, position, encoding));
  return out.error === undefined ? {
    value: {
      bytesWritten: out.value.bytesWritten,
      writtenType: typeof out.value.buffer,
      written: typeof out.value.buffer === 'string' ? out.value.buffer : null,
    },
  } : out;
}

async function fdWriteCase(dir, initial, flags, body) {
  return forStyles(async (style) => {
    setup(dir);
    const file = fp(dir, 'output-' + style);
    if (initial !== undefined) fs.writeFileSync(file, initial);
    const outcome = await withResource(style, file, flags, (resource) => body(resource, style));
    if (outcome !== null && typeof outcome === 'object' && !('value' in outcome) && !('error' in outcome)) {
      return { writes: outcome, state: fileState(file) };
    }
    return Object.assign(outcome, { state: fileState(file) });
  });
}

add('write-buffer-position-null-sequential', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => {
  const first = await fdWriteBufferOp(style, resource, Buffer.from('ab'), 0, 2, null);
  const second = await fdWriteBufferOp(style, resource, Buffer.from('cd'), 0, 2, null);
  return { first: plainOutcome(first), second: plainOutcome(second) };
}));

add('write-buffer-explicit-position-does-not-advance', async (dir) => fdWriteCase(dir, 'abcdef', 'r+', async (resource, style) => {
  const positioned = await fdWriteBufferOp(style, resource, Buffer.from('XY'), 0, 2, 2);
  const current = await fdWriteBufferOp(style, resource, Buffer.from('Z'), 0, 1, null);
  return { positioned: plainOutcome(positioned), current: plainOutcome(current) };
}));

add('write-buffer-options-object', async (dir) => fdWriteCase(dir, 'abcdef', 'r+', async (resource, style) => fdWriteBufferOptionsOp(
  style, resource, Buffer.from('xyz'), { offset: 1, length: 2, position: 2 },
)));

add('write-string-position-null-sequential', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => {
  const first = await fdWriteStringOp(style, resource, 'hé', null, 'utf8');
  const second = await fdWriteStringOp(style, resource, 'ab', null, 'utf8');
  return { first: plainOutcome(first), second: plainOutcome(second) };
}));

add('write-string-explicit-position-latin1', async (dir) => fdWriteCase(dir, 'abcdef', 'r+', async (resource, style) => fdWriteStringOp(
  style, resource, 'é', 2, 'latin1',
)));

add('write-typedarray-and-dataview', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => {
  const typed = await fdWriteBufferOp(style, resource, new Uint8Array([0x61, 0x62]), 0, 2, null);
  const view = new DataView(new Uint8Array([0x63, 0x64]).buffer);
  const dataView = await fdWriteBufferOp(style, resource, view, 0, 2, null);
  return { typed: plainOutcome(typed), dataView: plainOutcome(dataView) };
}));

add('write-zero-length-buffer', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => fdWriteBufferOp(
  style, resource, Buffer.alloc(0), 0, 0, null,
)));

add('write-offset-out-of-range', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => fdWriteBufferOp(
  style, resource, Buffer.from('abc'), 4, 1, null,
)));

add('write-length-out-of-range', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => fdWriteBufferOp(
  style, resource, Buffer.from('abc'), 1, 3, null,
)));

add('write-negative-length', async (dir) => fdWriteCase(dir, undefined, 'w', async (resource, style) => fdWriteBufferOp(
  style, resource, Buffer.from('abc'), 0, -1, null,
)));

// A positioned write to a file opened for appending: on Linux the data goes
// to the end of the file whatever the position (pwrite(2)), elsewhere to the
// position, as Node's documentation of fs.write says. The state shows
// whether the file holds what the platform's rule gives, so that the case
// reads the same everywhere.
add('write-append-explicit-position', async (dir) => {
  const out = await fdWriteCase(dir, 'abc', 'a', async (resource, style) => fdWriteBufferOp(
    style, resource, Buffer.from('X'), 0, 1, 0,
  ));
  const expected = process.platform === 'linux' ? 'abcX' : 'Xbc';
  for (const style of Object.keys(out)) {
    const { state } = out[style];
    if (state.exists) out[style].state = { asDocumented: state.content.toString() === expected };
  }
  return out;
});

// Vector reads and writes.
function buffersHex(buffers) {
  return Buffer.concat(buffers.map((buffer) => Buffer.from(buffer.buffer, buffer.byteOffset, buffer.byteLength))).toString('hex');
}

async function fdReadvOp(style, resource, buffers, position) {
  if (style === 'sync') {
    const out = capture(() => fs.readvSync(resource, buffers, position));
    return out.error === undefined ? { value: { bytesRead: out.value, hex: buffersHex(buffers) } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.readv, resource, buffers, position);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: { bytesRead: values[1], hex: buffersHex(buffers) } };
  }
  const out = await settle(resource.readv(buffers, position));
  return out.error === undefined ? { value: { bytesRead: out.value.bytesRead, hex: buffersHex(buffers) } } : out;
}

async function fdWritevOp(style, resource, buffers, position) {
  if (style === 'sync') {
    const out = capture(() => fs.writevSync(resource, buffers, position));
    return out.error === undefined ? { value: { bytesWritten: out.value } } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.writev, resource, buffers, position);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    return { value: { bytesWritten: values[1] } };
  }
  const out = await settle(resource.writev(buffers, position));
  return out.error === undefined ? { value: { bytesWritten: out.value.bytesWritten } } : out;
}

add('readv-position-null', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return forStyles(async (style) => withResource(style, file, 'r', async (resource) => {
    const buffers = [Buffer.alloc(2), Buffer.alloc(3)];
    return fdReadvOp(style, resource, buffers, null);
  }));
});

add('readv-explicit-position', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return forStyles(async (style) => withResource(style, file, 'r', async (resource) => {
    const positionedBuffers = [Buffer.alloc(2), Buffer.alloc(2)];
    const positioned = await fdReadvOp(style, resource, positionedBuffers, 2);
    const currentBuffers = [Buffer.alloc(2)];
    const current = await fdReadvOp(style, resource, currentBuffers, null);
    return { positioned, current };
  }));
});

add('readv-empty-array', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return forStyles(async (style) => withResource(style, file, 'r', async (resource) => fdReadvOp(style, resource, [], null)));
});

add('writev-position-null-sequential', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  const outcome = await withResource(style, file, 'w', async (resource) => {
    const first = await fdWritevOp(style, resource, [Buffer.from('ab'), Buffer.from('cd')], null);
    const second = await fdWritevOp(style, resource, [new Uint8Array(Buffer.from('ef'))], null);
    return { first: plainOutcome(first), second: plainOutcome(second) };
  });
  return { writes: outcome, state: fileState(file) };
}));

add('writev-explicit-position', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abcdef');
  const outcome = await withResource(style, file, 'r+', async (resource) => fdWritevOp(
    style, resource, [Buffer.from('X'), Buffer.from('Y')], 2,
  ));
  return Object.assign(outcome, { state: fileState(file) });
}));

add('writev-empty-array', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  const outcome = await withResource(style, file, 'w', async (resource) => fdWritevOp(style, resource, [], null));
  return Object.assign(outcome, { state: fileState(file) });
}));

// Truncation, flushing to storage and closing descriptors.
async function ftruncateOp(style, resource, length) {
  if (style === 'sync') return captureOk(() => fs.ftruncateSync(resource, length));
  if (style === 'callback') return callbackOk(fs.ftruncate, resource, length);
  return settleOk(resource.truncate(length));
}

async function fsyncOp(style, resource) {
  if (style === 'sync') return captureOk(() => fs.fsyncSync(resource));
  if (style === 'callback') return callbackOk(fs.fsync, resource);
  return settleOk(resource.sync());
}

async function fdatasyncOp(style, resource) {
  if (style === 'sync') return captureOk(() => fs.fdatasyncSync(resource));
  if (style === 'callback') return callbackOk(fs.fdatasync, resource);
  return settleOk(resource.datasync());
}

add('ftruncate-shrink', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abcdef');
  const outcome = await withResource(style, file, 'r+', async (resource) => ftruncateOp(style, resource, 3));
  return Object.assign(outcome, { state: fileState(file) });
}));

add('ftruncate-extend', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await withResource(style, file, 'r+', async (resource) => ftruncateOp(style, resource, 5));
  return Object.assign(outcome, { state: fileState(file) });
}));

add('ftruncate-negative-length', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'output-' + style);
  fs.writeFileSync(file, 'abc');
  return withResource(style, file, 'r+', async (resource) => ftruncateOp(style, resource, -1));
}));

add('fsync-success', async (dir) => forStyles(async (style) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withResource(style, file, 'r', async (resource) => fsyncOp(style, resource));
}));

add('fdatasync-success', async (dir) => forStyles(async (style) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withResource(style, file, 'r', async (resource) => fdatasyncOp(style, resource));
}));

add('close-twice-sync', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const fd = fs.openSync(file, 'r');
  const first = captureOk(() => fs.closeSync(fd));
  const second = captureOk(() => fs.closeSync(fd));
  return { first, second };
});

add('close-twice-callback', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const fd = fs.openSync(file, 'r');
  const first = await callbackOk(fs.close, fd);
  const second = await callbackOk(fs.close, fd);
  return { first, second };
});

add('read-closed-fd-sync', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const fd = fs.openSync(file, 'r');
  fs.closeSync(fd);
  const out = capture(() => fs.readSync(fd, Buffer.alloc(1), 0, 1, 0));
  return out;
});

add('read-closed-fd-callback', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const fd = fs.openSync(file, 'r');
  fs.closeSync(fd);
  const values = await invoke(fs.read, fd, Buffer.alloc(1), 0, 1, 0);
  return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: readCallbackResult(values) };
});

// FileHandle methods: read and write forms, metadata, streams, disposal and close errors.
add('filehandle-open-fd-type', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const handle = await fsp.open(file, 'r');
  const before = typeof handle.fd;
  const close = await settle(handle.close());
  return { before, close, fdIsMinusOneAfterClose: handle.fd === -1 };
});

add('filehandle-read-positional', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withHandle(file, 'r', async (handle) => {
    const out = await settle(handle.read(Buffer.alloc(3), 0, 3, 1));
    return out.error === undefined ? { value: promiseReadResult(out.value) } : out;
  });
});

add('filehandle-read-options-object', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withHandle(file, 'r', async (handle) => {
    const out = await settle(handle.read({ buffer: Buffer.alloc(4), offset: 1, length: 2, position: 2 }));
    return out.error === undefined ? { value: promiseReadResult(out.value) } : out;
  });
});

add('filehandle-read-default-parameters', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withHandle(file, 'r', async (handle) => {
    const out = await settle(handle.read());
    if (out.error !== undefined) return out;
    return {
      value: {
        bytesRead: out.value.bytesRead,
        prefixHex: hexOfView(out.value.buffer.subarray(0, out.value.bytesRead)),
        bufferByteLength: out.value.buffer.byteLength,
      },
    };
  });
});

add('filehandle-readfile-utf8', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'héllo');
  return withHandle(file, 'r', async (handle) => settle(handle.readFile('utf8')));
});

add('filehandle-readfile-current-position', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return withHandle(file, 'r', async (handle) => {
    await handle.read(Buffer.alloc(2), 0, 2, null);
    return settle(handle.readFile('utf8'));
  });
});

add('filehandle-write-buffer-positional', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await withHandle(file, 'w', async (handle) => {
    const out = await settle(handle.write(Buffer.from('abc'), 0, 3, null));
    return out.error === undefined ? { value: { bytesWritten: out.value.bytesWritten } } : out;
  });
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-write-string-position-encoding', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  const outcome = await withHandle(file, 'r+', async (handle) => {
    const out = await settle(handle.write('é', 2, 'latin1'));
    return out.error === undefined ? { value: { bytesWritten: out.value.bytesWritten } } : out;
  });
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-write-options-object', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  const outcome = await withHandle(file, 'r+', async (handle) => {
    const out = await settle(handle.write(Buffer.from('xyz'), { offset: 1, length: 2, position: 2 }));
    return out.error === undefined ? { value: { bytesWritten: out.value.bytesWritten } } : out;
  });
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-writev-readv', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return withHandle(file, 'w+', async (handle) => {
    const written = await settle(handle.writev([Buffer.from('ab'), Buffer.from('cd')], null));
    const buffers = [Buffer.alloc(2), Buffer.alloc(2)];
    const read = await settle(handle.readv(buffers, 0));
    return {
      written: written.error === undefined ? { bytesWritten: written.value.bytesWritten } : written,
      read: read.error === undefined ? { bytesRead: read.value.bytesRead, hex: buffersHex(buffers) } : read,
    };
  });
});

add('filehandle-writefile', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const outcome = await withHandle(file, 'w', async (handle) => settleOk(handle.writeFile('héllo', 'utf8')));
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-appendfile', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'ab');
  const outcome = await withHandle(file, 'a', async (handle) => settleOk(handle.appendFile('cd', 'utf8')));
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-writefile-does-not-close', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return withHandle(file, 'w', async (handle) => {
    const write = await settleOk(handle.writeFile('abc'));
    const read = await settle(handle.readFile('utf8'));
    return { write, read, fdType: typeof handle.fd };
  });
});

add('filehandle-stat', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => {
    const out = await settle(handle.stat());
    return out.error === undefined ? { value: st(out.value) } : out;
  });
});

add('filehandle-stat-bigint', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => {
    const out = await settle(handle.stat({ bigint: true }));
    return out.error === undefined ? { value: st(out.value) } : out;
  });
});

add('filehandle-truncate', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  const outcome = await withHandle(file, 'r+', async (handle) => settleOk(handle.truncate(3)));
  return Object.assign(outcome, { state: fileState(file) });
});

add('filehandle-sync-datasync', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => ({
    sync: await settleOk(handle.sync()),
    datasync: await settleOk(handle.datasync()),
  }));
});

add('filehandle-chmod', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => {
    const chmod = await settleOk(handle.chmod(0o640));
    const stats = await handle.stat();
    return { chmod, stats: st(stats, { mode: true }) };
  });
});

add('filehandle-chown-own-uid-gid', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => {
    const stats = await handle.stat();
    return settleOk(handle.chown(stats.uid, stats.gid));
  });
});

add('filehandle-utimes', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withHandle(file, 'r', async (handle) => {
    const utimes = await settleOk(handle.utimes(1234567890.125, 1234567891.25));
    const stats = await handle.stat();
    return { utimes, stats: st(stats, { mtime: true }) };
  });
});

add('filehandle-readlines', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'one\ntwo\nthree\n');
  return withHandle(file, 'r', async (handle) => {
    const lines = [];
    for await (const line of handle.readLines()) lines.push(line);
    return lines;
  });
});

add('filehandle-create-readstream', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  const handle = await fsp.open(file, 'r');
  const stream = handle.createReadStream({ start: 1, end: 3 });
  const chunks = [];
  stream.on('data', (chunk) => chunks.push(chunk));
  const ended = once(stream, 'end');
  const closed = once(stream, 'close');
  await ended;
  await closed;
  return {
    hex: Buffer.concat(chunks).toString('hex'),
    bytesRead: stream.bytesRead,
    handleClosed: handle.fd === -1,
  };
});

add('filehandle-create-writestream', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const handle = await fsp.open(file, 'w');
  const stream = handle.createWriteStream();
  const closed = once(stream, 'close');
  stream.end('abc');
  await closed;
  return {
    bytesWritten: stream.bytesWritten,
    handleClosed: handle.fd === -1,
    state: fileState(file),
  };
});

add('filehandle-close-twice', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const handle = await fsp.open(file, 'r');
  const first = await settle(handle.close());
  const second = await settle(handle.close());
  return { first, second, fdIsMinusOne: handle.fd === -1 };
});

add('filehandle-operations-after-close', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const handle = await fsp.open(file, 'r');
  await handle.close();
  return {
    read: await settle(handle.read(Buffer.alloc(1), 0, 1, 0)),
    readFile: await settle(handle.readFile()),
    write: await settle(handle.write(Buffer.from('x'), 0, 1, 0)),
    stat: await settle(handle.stat()),
    truncate: await settle(handle.truncate(1)),
    sync: await settle(handle.sync()),
  };
});

add('filehandle-async-dispose', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const handle = await fsp.open(file, 'r');
  const disposeType = typeof handle[Symbol.asyncDispose];
  const disposed = await settle(handle[Symbol.asyncDispose]());
  const after = await settle(handle.readFile());
  return { disposeType, disposed, fdIsMinusOne: handle.fd === -1, after };
});

// Metadata: stat variants, Stats methods, statfs types, access, chmod, chown and timestamps.
function typeMethods(stats) {
  return {
    isFile: stats.isFile(),
    isDirectory: stats.isDirectory(),
    isSymbolicLink: stats.isSymbolicLink(),
    isFIFO: stats.isFIFO(),
    isSocket: stats.isSocket(),
    isBlockDevice: stats.isBlockDevice(),
    isCharacterDevice: stats.isCharacterDevice(),
  };
}

function statsOutcome(out, include) {
  return out.error === undefined ? { value: st(out.value, include) } : out;
}

async function statOp(style, file, options, kind) {
  const fn = kind === 'lstat' ? 'lstat' : 'stat';
  if (style === 'sync') return statsOutcome(capture(() => fs[fn + 'Sync'](file, options)));
  if (style === 'callback') {
    const values = await invoke(fs[fn], file, options);
    return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: st(values[1]) };
  }
  return statsOutcome(await settle(fsp[fn](file, options)));
}

async function fstatOp(style, file, options) {
  return withResource(style, file, 'r', async (resource) => {
    if (style === 'sync') return statsOutcome(capture(() => fs.fstatSync(resource, options)));
    if (style === 'callback') {
      const values = await invoke(fs.fstat, resource, options);
      return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: st(values[1]) };
    }
    return statsOutcome(await settle(resource.stat(options)));
  });
}

add('stat-file', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => statOp(style, file, undefined, 'stat'));
});

add('stat-directory-methods', async (dir) => {
  setup(dir);
  const sub = fp(dir, 'subdir');
  fs.mkdirSync(sub);
  return forStyles(async (style) => {
    let out;
    if (style === 'sync') out = capture(() => fs.statSync(sub));
    else if (style === 'callback') {
      const values = await invoke(fs.stat, sub, undefined);
      out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
    } else out = await settle(fsp.stat(sub));
    return out.error === undefined ? { value: typeMethods(out.value) } : out;
  });
});

add('lstat-symlink', async (dir) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  const link = fp(dir, 'link');
  fs.symlinkSync('target', link);
  return forStyles(async (style) => statOp(style, link, undefined, 'lstat'));
});

add('stat-follows-symlink', async (dir) => {
  setup(dir);
  const target = fp(dir, 'target');
  fs.writeFileSync(target, 'abc');
  const link = fp(dir, 'link');
  fs.symlinkSync('target', link);
  return forStyles(async (style) => statOp(style, link, undefined, 'stat'));
});

add('fstat-file', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => fstatOp(style, file));
});

add('stat-file-bigint', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => statOp(style, file, { bigint: true }, 'stat'));
});

add('lstat-symlink-bigint', async (dir) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  const link = fp(dir, 'link');
  fs.symlinkSync('target', link);
  return forStyles(async (style) => statOp(style, link, { bigint: true }, 'lstat'));
});

add('fstat-file-bigint', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => {
 only: return withResource(style, file, 'r', async (resource) => {
      if (style === 'sync') return statsOutcome(capture(() => fs.fstatSync(resource, { bigint: true })));
      if (style === 'callback') {
        const values = await invoke(fs.fstat, resource, { bigint: true });
        return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: st(values[1]) };
      }
      return statsOutcome(await settle(resource.stat({ bigint: true })));
    });
  });
});

add('stat-missing-throw-if-no-entry-false', async (dir) => {
  setup(dir);
  return forStyles(async (style) => statOp(style, fp(dir, 'missing'), { throwIfNoEntry: false }, 'stat'));
});

add('stat-missing-throw-if-no-entry-true', async (dir) => {
  setup(dir);
  return forStyles(async (style) => statOp(style, fp(dir, 'missing'), { throwIfNoEntry: true }, 'stat'));
});

add('lstat-missing-throw-if-no-entry-false', async (dir) => {
  setup(dir);
  return forStyles(async (style) => statOp(style, fp(dir, 'missing'), { throwIfNoEntry: false }, 'lstat'));
});

async function statfsOp(style, file, options) {
  if (style === 'sync') {
    const out = capture(() => fs.statfsSync(file, options));
    return out.error === undefined ? { value: statfsTypes(out.value) } : out;
  }
  if (style === 'callback') {
    const values = await invoke(fs.statfs, file, options);
    return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: statfsTypes(values[1]) };
  }
  const out = await settle(fsp.statfs(file, options));
  return out.error === undefined ? { value: statfsTypes(out.value) } : out;
}

add('statfs-types', async (dir) => {
  setup(dir);
  return forStyles(async (style) => statfsOp(style, dir));
});

add('statfs-types-bigint', async (dir) => {
  setup(dir);
  return forStyles(async (style) => statfsOp(style, dir, { bigint: true }));
});

async function accessOp(style, file, mode) {
  if (style === 'sync') return captureOk(() => fs.accessSync(file, mode));
  if (style === 'callback') return callbackOk(fs.access, file, mode);
  return settleOk(fsp.access(file, mode));
}

add('access-modes-on-accessible-file', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  fs.chmodSync(file, 0o777);
  return forStyles(async (style) => {
    const out = {};
    for (const [name, mode] of [
      ['F_OK', fs.constants.F_OK], ['R_OK', fs.constants.R_OK],
      ['W_OK', fs.constants.W_OK], ['X_OK', fs.constants.X_OK],
      ['all', fs.constants.R_OK | fs.constants.W_OK | fs.constants.X_OK],
    ]) out[name] = await accessOp(style, file, mode);
    return out;
  });
});

add('access-missing-file', async (dir) => {
  setup(dir);
  return forStyles(async (style) => accessOp(style, fp(dir, 'missing'), fs.constants.F_OK));
});

add('exists-callback', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const existing = await invoke(fs.exists, file);
  const missing = await invoke(fs.exists, fp(dir, 'missing'));
  return { existing: existing[0], missing: missing[0] };
});

add('existssync-file-and-missing', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return { existing: fs.existsSync(file), missing: fs.existsSync(fp(dir, 'missing')) };
});

add('existssync-invalid-arguments-return-false', async (dir) => {
  setup(dir);
  return {
    number: fs.existsSync(1),
    nullValue: fs.existsSync(null),
    undefinedValue: fs.existsSync(undefined),
    object: fs.existsSync({}),
    nullByte: fs.existsSync('a\0b'),
  };
});

async function chmodOp(style, file, mode) {
  if (style === 'sync') return captureOk(() => fs.chmodSync(file, mode));
  if (style === 'callback') return callbackOk(fs.chmod, file, mode);
  return settleOk(fsp.chmod(file, mode));
}

add('chmod-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await chmodOp(style, file, 0o640);
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mode: true }) });
}));

add('fchmod-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await withResource(style, file, 'r', async (resource) => {
    if (style === 'sync') return captureOk(() => fs.fchmodSync(resource, 0o640));
    if (style === 'callback') return callbackOk(fs.fchmod, resource, 0o640);
    return settleOk(resource.chmod(0o640));
  });
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mode: true }) });
}));

async function chownOp(style, file, uid, gid) {
  if (style === 'sync') return captureOk(() => fs.chownSync(file, uid, gid));
  if (style === 'callback') return callbackOk(fs.chown, file, uid, gid);
  return settleOk(fsp.chown(file, uid, gid));
}

add('chown-own-uid-gid', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const stats = fs.statSync(file);
  return forStyles(async (style) => chownOp(style, file, stats.uid, stats.gid));
});

add('fchown-own-uid-gid', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  const stats = fs.statSync(file);
  return forStyles(async (style) => withResource(style, file, 'r', async (resource) => {
    if (style === 'sync') return captureOk(() => fs.fchownSync(resource, stats.uid, stats.gid));
    if (style === 'callback') return callbackOk(fs.fchown, resource, stats.uid, stats.gid);
    return settleOk(resource.chown(stats.uid, stats.gid));
  }));
});

add('lchown-own-uid-gid', async (dir) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  const link = fp(dir, 'link');
  fs.symlinkSync('target', link);
  const stats = fs.lstatSync(link);
  return forStyles(async (style) => {
    if (style === 'sync') return captureOk(() => fs.lchownSync(link, stats.uid, stats.gid));
    if (style === 'callback') return callbackOk(fs.lchown, link, stats.uid, stats.gid);
    return settleOk(fsp.lchown(link, stats.uid, stats.gid));
  });
});

add('chown-negative-one-leaves-owner', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => chownOp(style, file, -1, -1));
});

async function utimesOp(style, file, atime, mtime, kind) {
  if (style === 'sync') {
    const name = kind === 'lutimes' ? 'lutimesSync' : 'utimesSync';
    return captureOk(() => fs[name](file, atime, mtime));
  }
  if (style === 'callback') return callbackOk(fs[kind === 'lutimes' ? 'lutimes' : 'utimes'], file, atime, mtime);
  return settleOk(fsp[kind === 'lutimes' ? 'lutimes' : 'utimes'](file, atime, mtime));
}

add('utimes-numbers', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await utimesOp(style, file, 1234567890.125, 1234567891.25, 'utimes');
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mtime: true }) });
}));

add('utimes-numeric-strings', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await utimesOp(style, file, '1234567890.125', '1234567891.25', 'utimes');
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mtime: true }) });
}));

add('utimes-dates', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await utimesOp(
    style, file, new Date(1234567890125), new Date(1234567891250), 'utimes',
  );
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mtime: true }) });
}));

add('futimes-numbers', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'input-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await withResource(style, file, 'r', async (resource) => {
    if (style === 'sync') return captureOk(() => fs.futimesSync(resource, 1234567890.125, 1234567891.25));
    if (style === 'callback') return callbackOk(fs.futimes, resource, 1234567890.125, 1234567891.25);
    return settleOk(resource.utimes(1234567890.125, 1234567891.25));
  });
  return Object.assign(outcome, { stats: st(fs.statSync(file), { mtime: true }) });
}));

add('lutimes-symlink', async (dir) => forStyles(async (style) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target-' + style), 'abc');
  const link = fp(dir, 'link-' + style);
  fs.symlinkSync('target-' + style, link);
  const outcome = await utimesOp(style, link, 1234567890.125, 1234567891.25, 'lutimes');
  return Object.assign(outcome, { stats: st(fs.lstatSync(link), { mtime: true }) });
}));

add('utimes-invalid-time', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return forStyles(async (style) => utimesOp(style, file, 'not-a-time', 1234567891.25, 'utimes'));
});

// Directories: mkdir and mkdtemp, including recursive creation and portable temp-name checks.
async function mkdirOp(style, dir, options) {
  if (style === 'sync') return capture(() => fs.mkdirSync(dir, options));
  if (style === 'callback') {
    const values = await invoke(fs.mkdir, dir, options);
    return values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  }
  return settle(fsp.mkdir(dir, options));
}

add('mkdir-basic', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'made-' + style);
  const outcome = await mkdirOp(style, target);
  return Object.assign(outcome, { type: typeMethods(fs.statSync(target)) });
}));

add('mkdir-existing-eexist', async (dir) => {
  setup(dir);
  const target = fp(dir, 'existing');
  fs.mkdirSync(target);
  return forStyles(async (style) => mkdirOp(style, target));
});

add('mkdir-missing-parent-enoent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => mkdirOp(style, fp(dir, 'missing/child')));
});

add('mkdir-recursive-nested-return', async (dir) => forStyles(async (style) => {
  setup(dir);
  const base = fp(dir, 'tree-' + style);
  const outcome = await mkdirOp(style, path.join(base, 'a', 'b'), { recursive: true });
  return Object.assign(outcome, { exists: fs.existsSync(path.join(base, 'a', 'b')) });
}));

add('mkdir-recursive-existing-directory', async (dir) => {
  setup(dir);
  const target = fp(dir, 'existing');
  fs.mkdirSync(target);
  return forStyles(async (style) => mkdirOp(style, target, { recursive: true }));
});

add('mkdir-recursive-existing-file', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => mkdirOp(style, file, { recursive: true }));
});

add('mkdir-recursive-file-as-parent', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => mkdirOp(style, path.join(file, 'child'), { recursive: true }));
});

add('mkdir-mode-option', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'mode-' + style);
  const outcome = await mkdirOp(style, target, { mode: 0o700 });
  return Object.assign(outcome, { type: typeMethods(fs.statSync(target)) });
}));

function maskedMkdtemp(value) {
  const asString = Buffer.isBuffer(value) ? value.toString('utf8') : String(value);
  return {
    isBuffer: Buffer.isBuffer(value),
    basename: path.basename(asString).replace(/^tmp-[A-Za-z0-9]{6}$/, 'tmp-<random>'),
  };
}

async function mkdtempOp(style, prefix, options) {
  let out;
  if (style === 'sync') out = capture(() => fs.mkdtempSync(prefix, options));
  else if (style === 'callback') {
    const values = await invoke(fs.mkdtemp, prefix, options);
    out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  } else out = await settle(fsp.mkdtemp(prefix, options));
  if (out.error !== undefined) {
    for (const key of ['message', 'path']) {
      if (typeof out.error[key] === 'string') {
        out.error[key] = out.error[key].replace(/tmp-[A-Za-z0-9]{6}/g, 'tmp-<random>');
      }
    }
    return out;
  }
  return { value: maskedMkdtemp(out.value) };
}

add('mkdtemp-basic', async (dir) => {
  setup(dir);
  return forStyles(async (style) => mkdtempOp(style, fp(dir, 'tmp-')));
});

add('mkdtemp-encoding-buffer', async (dir) => {
  setup(dir);
  return forStyles(async (style) => mkdtempOp(style, fp(dir, 'tmp-'), 'buffer'));
});

add('mkdtemp-missing-parent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => mkdtempOp(style, fp(dir, 'missing/tmp-')));
});

// readdir: names, Dirent objects, recursive listings, buffer encoding and errors.
function makeReadTree(dir) {
  setup(dir);
  fs.writeFileSync(fp(dir, 'a.txt'), 'a');
  fs.writeFileSync(fp(dir, 'b.txt'), 'b');
  fs.mkdirSync(fp(dir, 'sub'));
  fs.writeFileSync(fp(dir, 'sub/c.txt'), 'c');
  fs.mkdirSync(fp(dir, 'sub/nested'));
  fs.writeFileSync(fp(dir, 'sub/nested/d.txt'), 'd');
  fs.symlinkSync('a.txt', fp(dir, 'link-file'));
  fs.symlinkSync('sub', fp(dir, 'link-dir'));
}

function nameValues(entries) {
  return sorted(entries.map((entry) => entry.toString()));
}

function bufferNameValues(entries) {
  return sorted(entries.map((entry) => entry.toString())).map((name) => ({
    name,
    anyBuffer: entries.some((entry) => Buffer.isBuffer(entry)),
  }));
}

async function readdirOp(style, dir, options) {
  let out;
  if (style === 'sync') out = capture(() => fs.readdirSync(dir, options));
  else if (style === 'callback') {
    const values = await invoke(fs.readdir, dir, options);
    out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  } else out = await settle(fsp.readdir(dir, options));
  if (out.error !== undefined) return out;
  if (options !== undefined && options !== null && typeof options === 'object' && options.withFileTypes) {
    return { value: direntsInfo(out.value) };
  }
  if (options === 'buffer' || (options !== undefined && options !== null && typeof options === 'object' && options.encoding === 'buffer')) {
    return { value: bufferNameValues(out.value) };
  }
  return { value: nameValues(out.value) };
}

add('readdir-names', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir));
});

add('readdir-with-filetypes', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir, { withFileTypes: true }));
});

add('readdir-recursive-names', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir, { recursive: true }));
});

add('readdir-recursive-with-filetypes', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir, { recursive: true, withFileTypes: true }));
});

add('readdir-encoding-buffer', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir, { encoding: 'buffer' }));
});

add('readdir-recursive-encoding-buffer', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => readdirOp(style, dir, { encoding: 'buffer', recursive: true }));
});

add('readdir-file-enotdir', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => readdirOp(style, file));
});

add('readdir-missing-enoent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readdirOp(style, fp(dir, 'missing')));
});

// opendir and Dir: synchronous reads, callbacks, promises, async iteration, bufferSize and close errors.
async function openDirOutcome(style, dir, options) {
  if (style === 'sync') return capture(() => {
    const handle = fs.opendirSync(dir, options);
    const type = typeof handle;
    handle.closeSync();
    return type;
  });
  if (style === 'callback') {
    const values = await invoke(fs.opendir, dir, options);
    if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
    const handle = values[1];
    const type = typeof handle;
    await invoke(handle.close.bind(handle));
    return { value: type };
  }
  const out = await settle(fsp.opendir(dir, options));
  if (out.error !== undefined) return out;
  const type = typeof out.value;
  await out.value.close();
  return { value: type };
}

async function readDirEntries(style, handle) {
  const entries = [];
  if (style === 'sync') {
    for (;;) {
      const entry = handle.readSync();
      if (entry === null) break;
      entries.push(entry);
    }
    return entries;
  }
  if (style === 'callback') {
    for (;;) {
      const values = await invoke(handle.read.bind(handle));
      if (values[0] !== null && values[0] !== undefined) return { error: values[0] };
      if (values[1] === null) return entries;
      entries.push(values[1]);
    }
  }
  for (;;) {
    let entry;
    try {
      entry = await handle.read();
    } catch (e) {
      return { error: err(e) };
    }
    if (entry === null) return entries;
    entries.push(entry);
  }
}

async function closeDir(style, handle) {
  if (style === 'sync') return captureOk(() => handle.closeSync());
  if (style === 'callback') return callbackOk(handle.close.bind(handle));
  return settleOk(handle.close());
}

add('opendir-read-methods', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => {
    let handle;
    if (style === 'sync') handle = fs.opendirSync(dir);
    else if (style === 'callback') handle = (await invoke(fs.opendir, dir))[1];
    else handle = await fsp.opendir(dir);
    const entries = await readDirEntries(style, handle);
    const close = await closeDir(style, handle);
    return {
      path: mask(String(handle.path)),
      entries: Array.isArray(entries) ? direntsInfo(entries) : entries,
      close,
    };
  });
});

add('opendir-async-iteration', async (dir) => {
  makeReadTree(dir);
  const handle = await fsp.opendir(dir);
  const entries = [];
  for await (const entry of handle) entries.push(entry);
  const afterClose = await settle(handle.close());
  return { entries: direntsInfo(entries), afterClose };
});

add('opendir-close-twice', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => {
    let handle;
    if (style === 'sync') handle = fs.opendirSync(dir);
    else if (style === 'callback') handle = (await invoke(fs.opendir, dir))[1];
    else handle = await fsp.opendir(dir);
    const first = await closeDir(style, handle);
    const second = await closeDir(style, handle);
    return { first: bareOutcome(first), second: bareOutcome(second) };
  });
});

add('opendir-buffersize-one', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => {
    let handle;
    if (style === 'sync') handle = fs.opendirSync(dir, { bufferSize: 1 });
    else if (style === 'callback') handle = (await invoke(fs.opendir, dir, { bufferSize: 1 }))[1];
    else handle = await fsp.opendir(dir, { bufferSize: 1 });
    const entries = await readDirEntries(style, handle);
    const close = await closeDir(style, handle);
    return { entries: Array.isArray(entries) ? direntsInfo(entries) : entries, close };
  });
});

add('opendir-recursive', async (dir) => {
  makeReadTree(dir);
  return forStyles(async (style) => {
    let handle;
    if (style === 'sync') handle = fs.opendirSync(dir, { recursive: true });
    else if (style === 'callback') handle = (await invoke(fs.opendir, dir, { recursive: true }))[1];
    else handle = await fsp.opendir(dir, { recursive: true });
    const entries = await readDirEntries(style, handle);
    const close = await closeDir(style, handle);
    return { entries: Array.isArray(entries) ? direntsInfo(entries) : entries, close };
  });
});

add('opendir-file-enotdir', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => openDirOutcome(style, file));
});

add('opendir-missing-enoent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => openDirOutcome(style, fp(dir, 'missing')));
});

// rmdir and rm: empty and non-empty directories, force, recursion and removed recursive rmdir.
async function rmdirOp(style, dir, options) {
  if (style === 'sync') return captureOk(() => fs.rmdirSync(dir, options));
  if (style === 'callback') return callbackOk(fs.rmdir, dir, options);
  return settleOk(fsp.rmdir(dir, options));
}

async function rmOp(style, target, options) {
  if (style === 'sync') return captureOk(() => fs.rmSync(target, options));
  if (style === 'callback') return callbackOk(fs.rm, target, options);
  return settleOk(fsp.rm(target, options));
}

add('rmdir-empty', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'empty-' + style);
  fs.mkdirSync(target);
  const outcome = await rmdirOp(style, target);
  return Object.assign(outcome, { exists: fs.existsSync(target) });
}));

add('rmdir-nonempty-enotempty', async (dir) => {
  setup(dir);
  const target = fp(dir, 'nonempty');
  fs.mkdirSync(target);
  fs.writeFileSync(path.join(target, 'file'), 'abc');
  return forStyles(async (style) => rmdirOp(style, target));
});

add('rmdir-file-enotdir', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => rmdirOp(style, file));
});

add('rmdir-missing-enoent', async (dir) => {
  setup(dir);
  return forStyles(async (style) => rmdirOp(style, fp(dir, 'missing')));
});

add('rmdir-recursive-true-unsupported', async (dir) => {
  setup(dir);
  const target = fp(dir, 'empty');
  fs.mkdirSync(target);
  return forStyles(async (style) => rmdirOp(style, target, { recursive: true }));
});

add('rmdir-recursive-false-unsupported', async (dir) => {
  setup(dir);
  const target = fp(dir, 'empty');
  fs.mkdirSync(target);
  return forStyles(async (style) => rmdirOp(style, target, { recursive: false }));
});

add('rm-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'file-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await rmOp(style, file);
  return Object.assign(outcome, { exists: fs.existsSync(file) });
}));

add('rm-missing-no-force', async (dir) => {
  setup(dir);
  return forStyles(async (style) => rmOp(style, fp(dir, 'missing')));
});

add('rm-missing-force', async (dir) => {
  setup(dir);
  return forStyles(async (style) => rmOp(style, fp(dir, 'missing'), { force: true }));
});

add('rm-directory-without-recursive', async (dir) => {
  setup(dir);
  const target = fp(dir, 'empty');
  fs.mkdirSync(target);
  return forStyles(async (style) => rmOp(style, target));
});

add('rm-directory-recursive', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'tree-' + style);
  fs.mkdirSync(path.join(target, 'sub'), { recursive: true });
  fs.writeFileSync(path.join(target, 'sub', 'file'), 'abc');
  const outcome = await rmOp(style, target, { recursive: true });
  return Object.assign(outcome, { exists: fs.existsSync(target) });
}));

add('rm-directory-recursive-force', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'tree-' + style);
  fs.mkdirSync(path.join(target, 'sub'), { recursive: true });
  const outcome = await rmOp(style, target, { recursive: true, force: true });
  return Object.assign(outcome, { exists: fs.existsSync(target) });
}));

add('rm-symlink-keeps-target', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'target-' + style);
  fs.writeFileSync(target, 'abc');
  const link = fp(dir, 'link-' + style);
  fs.symlinkSync('target-' + style, link);
  const outcome = await rmOp(style, link);
  return Object.assign(outcome, {
    linkExists: fs.existsSync(link),
    linkLexicallyExists: fs.existsSync(path.dirname(link)) && fs.readdirSync(path.dirname(link)).includes(path.basename(link)),
    targetExists: fs.existsSync(target),
  });
}));

// Names and links: rename, unlink, hard links, symbolic links, readlink and realpath.
function lexicalExists(target) {
  return fs.lstatSync(target, { throwIfNoEntry: false }) !== undefined;
}

async function renameOp(style, from, to) {
  if (style === 'sync') return captureOk(() => fs.renameSync(from, to));
  if (style === 'callback') return callbackOk(fs.rename, from, to);
  return settleOk(fsp.rename(from, to));
}

async function unlinkOp(style, target) {
  if (style === 'sync') return captureOk(() => fs.unlinkSync(target));
  if (style === 'callback') return callbackOk(fs.unlink, target);
  return settleOk(fsp.unlink(target));
}

async function linkOp(style, target, link) {
  if (style === 'sync') return captureOk(() => fs.linkSync(target, link));
  if (style === 'callback') return callbackOk(fs.link, target, link);
  return settleOk(fsp.link(target, link));
}

async function symlinkOp(style, target, link, type) {
  if (style === 'sync') return captureOk(() => fs.symlinkSync(target, link, type));
  if (style === 'callback') return callbackOk(fs.symlink, target, link, type);
  return settleOk(fsp.symlink(target, link, type));
}

function linkText(value) {
  if (Buffer.isBuffer(value)) return { isBuffer: true, text: mask(value.toString('utf8')) };
  return { isBuffer: false, text: mask(String(value)) };
}

async function readlinkOp(style, link, options) {
  let out;
  if (style === 'sync') out = capture(() => fs.readlinkSync(link, options));
  else if (style === 'callback') {
    const values = await invoke(fs.readlink, link, options);
    out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  } else out = await settle(fsp.readlink(link, options));
  return out.error === undefined ? { value: linkText(out.value) } : out;
}

add('rename-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const from = fp(dir, 'from-' + style);
  const to = fp(dir, 'to-' + style);
  fs.writeFileSync(from, 'abc');
  const outcome = await renameOp(style, from, to);
  return Object.assign(outcome, {
    fromExists: fs.existsSync(from),
    toExists: fs.existsSync(to),
    state: fileState(to),
  });
}));

add('rename-file-over-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const from = fp(dir, 'from-' + style);
  const to = fp(dir, 'to-' + style);
  fs.writeFileSync(from, 'new');
  fs.writeFileSync(to, 'old');
  const outcome = await renameOp(style, from, to);
  return Object.assign(outcome, { state: fileState(to) });
}));

add('rename-into-missing-directory', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => renameOp(style, file, fp(dir, 'missing/child')));
});

add('rename-missing-source', async (dir) => {
  setup(dir);
  return forStyles(async (style) => renameOp(style, fp(dir, 'missing'), fp(dir, 'dest')));
});

add('unlink-file', async (dir) => forStyles(async (style) => {
  setup(dir);
  const file = fp(dir, 'file-' + style);
  fs.writeFileSync(file, 'abc');
  const outcome = await unlinkOp(style, file);
  return Object.assign(outcome, { exists: fs.existsSync(file) });
}));

add('unlink-missing', async (dir) => {
  setup(dir);
  return forStyles(async (style) => unlinkOp(style, fp(dir, 'missing')));
});

add('link-file-nlink-two', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'target-' + style);
  const link = fp(dir, 'hard-' + style);
  fs.writeFileSync(target, 'abc');
  const outcome = await linkOp(style, target, link);
  return Object.assign(outcome, {
    targetStats: st(fs.statSync(target)),
    linkState: fileState(link),
    sameContent: fs.readFileSync(link, 'utf8') === 'abc',
  });
}));

add('link-existing-target-eexist', async (dir) => {
  const target = makeCaseFile(dir, 'target', 'abc');
  const link = fp(dir, 'hard');
  fs.writeFileSync(link, 'old');
  return forStyles(async (style) => linkOp(style, target, link));
});

add('link-missing-source', async (dir) => {
  setup(dir);
  return forStyles(async (style) => linkOp(style, fp(dir, 'missing'), fp(dir, 'hard')));
});

add('symlink-relative-readlink', async (dir) => forStyles(async (style) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target-' + style), 'abc');
  const link = fp(dir, 'link-' + style);
  const outcome = await symlinkOp(style, 'target-' + style, link);
  const read = await readlinkOp(style, link);
  return { create: outcome, read };
}));

add('symlink-absolute-readlink', async (dir) => forStyles(async (style) => {
  setup(dir);
  const target = fp(dir, 'target-' + style);
  fs.writeFileSync(target, 'abc');
  const link = fp(dir, 'link-' + style);
  const outcome = await symlinkOp(style, target, link);
  const read = await readlinkOp(style, link);
  return { create: outcome, read };
}));

add('symlink-dangling', async (dir) => forStyles(async (style) => {
  setup(dir);
  const link = fp(dir, 'dangling-' + style);
  const outcome = await symlinkOp(style, 'missing-target', link);
  const read = await readlinkOp(style, link);
  return {
    create: outcome,
    read,
    existsFollowed: fs.existsSync(link),
    lexicalExists: lexicalExists(link),
    lstat: st(fs.lstatSync(link)),
  };
}));

add('symlink-type-dir', async (dir) => forStyles(async (style) => {
  setup(dir);
  fs.mkdirSync(fp(dir, 'target-' + style));
  const link = fp(dir, 'link-' + style);
  const outcome = await symlinkOp(style, 'target-' + style, link, 'dir');
  const read = await readlinkOp(style, link);
  return { create: outcome, read };
}));

add('readlink-file-einval', async (dir) => {
  const file = makeCaseFile(dir, 'file', 'abc');
  return forStyles(async (style) => readlinkOp(style, file));
});

add('readlink-missing', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readlinkOp(style, fp(dir, 'missing')));
});

add('readlink-encoding-buffer', async (dir) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  const link = fp(dir, 'link');
  fs.symlinkSync('target', link);
  return forStyles(async (style) => readlinkOp(style, link, 'buffer'));
});

async function realpathOp(style, target, options, native) {
  let out;
  if (style === 'sync') {
    const fn = native ? fs.realpathSync.native : fs.realpathSync;
    out = capture(() => fn(target, options));
  } else if (style === 'callback') {
    const fn = native ? fs.realpath.native : fs.realpath;
    const values = await invoke(fn, target, options);
    out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  } else {
    out = await settle(native ? fsp.realpath(target, options) : fsp.realpath(target, options));
  }
  return out.error === undefined ? { value: linkText(out.value) } : out;
}

function makeRealpathChain(dir) {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  fs.symlinkSync('target', fp(dir, 'link2'));
  fs.symlinkSync('link2', fp(dir, 'link1'));
}

add('realpath-chain', async (dir) => {
  makeRealpathChain(dir);
  return forStyles(async (style) => realpathOp(style, fp(dir, 'link1')));
});

add('realpath-native-chain', async (dir) => {
  makeRealpathChain(dir);
  return forStyles(async (style) => realpathOp(style, fp(dir, 'link1'), undefined, true));
});

add('realpath-loop-eloop', async (dir) => {
  setup(dir);
  fs.symlinkSync('loop2', fp(dir, 'loop1'));
  fs.symlinkSync('loop1', fp(dir, 'loop2'));
  return forStyles(async (style) => realpathOp(style, fp(dir, 'loop1')));
});

add('realpath-missing-component', async (dir) => {
  setup(dir);
  return forStyles(async (style) => realpathOp(style, fp(dir, 'missing/child')));
});

add('realpath-encoding-buffer', async (dir) => {
  makeRealpathChain(dir);
  return forStyles(async (style) => realpathOp(style, fp(dir, 'link1'), 'buffer'));
});

// copyFile: copying, overwriting, COPYFILE_EXCL, errors and preserved modes.
async function copyFileOp(style, source, dest, mode) {
  if (style === 'sync') return captureOk(() => fs.copyFileSync(source, dest, mode));
  if (style === 'callback') return callbackOk(fs.copyFile, source, dest, mode);
  return settleOk(fsp.copyFile(source, dest, mode));
}

add('copyfile-basic', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'abc');
  const outcome = await copyFileOp(style, source, dest);
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('copyfile-overwrite-existing', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  const outcome = await copyFileOp(style, source, dest);
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('copyfile-excl-existing', async (dir) => {
  setup(dir);
  const source = fp(dir, 'source');
  const dest = fp(dir, 'dest');
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  return forStyles(async (style) => copyFileOp(style, source, dest, fs.constants.COPYFILE_EXCL));
});

add('copyfile-excl-onto-itself', async (dir) => {
  const source = makeCaseFile(dir, 'source', 'abc');
  return forStyles(async (style) => copyFileOp(style, source, source, fs.constants.COPYFILE_EXCL));
});

add('copyfile-missing-source', async (dir) => {
  setup(dir);
  return forStyles(async (style) => copyFileOp(style, fp(dir, 'missing'), fp(dir, 'dest')));
});

add('copyfile-preserves-explicit-mode', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'abc');
  fs.chmodSync(source, 0o640);
  const outcome = await copyFileOp(style, source, dest);
  return Object.assign(outcome, { stats: st(fs.statSync(dest), { mode: true }) });
}));

// cp: recursive directory copies, filtering, overwrite policy, timestamps and symlinks.
async function cpOp(style, source, dest, options) {
  if (style === 'sync') return captureOk(() => fs.cpSync(source, dest, options));
  if (style === 'callback') return callbackOk(fs.cp, source, dest, options);
  return settleOk(fsp.cp(source, dest, options));
}

function relativeListing(target) {
  if (!fs.existsSync(target)) return null;
  if (!fs.statSync(target).isDirectory()) return [];
  return sorted(fs.readdirSync(target, { recursive: true }).map((entry) => entry.toString()));
}

function makeCpSource(source) {
  fs.mkdirSync(path.join(source, 'sub'), { recursive: true });
  fs.writeFileSync(path.join(source, 'top.txt'), 'top');
  fs.writeFileSync(path.join(source, 'sub', 'child.txt'), 'child');
}

add('cp-file-basic', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'abc');
  const outcome = await cpOp(style, source, dest);
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('cp-directory-without-recursive', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  makeCpSource(source);
  return cpOp(style, source, fp(dir, 'dest-' + style));
}));

add('cp-directory-recursive', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  makeCpSource(source);
  const outcome = await cpOp(style, source, dest, { recursive: true });
  return Object.assign(outcome, {
    listing: relativeListing(dest),
    child: fileState(path.join(dest, 'sub', 'child.txt')),
  });
}));

add('cp-filter', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  makeCpSource(source);
  fs.writeFileSync(path.join(source, 'skip.txt'), 'skip');
  const outcome = await cpOp(style, source, dest, {
    recursive: true,
    filter: (src) => !src.endsWith('skip.txt'),
  });
  return Object.assign(outcome, { listing: relativeListing(dest) });
}));

add('cp-filter-async', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  makeCpSource(source);
  fs.writeFileSync(path.join(source, 'skip.txt'), 'skip');
  const outcome = await cpOp(style, source, dest, {
    recursive: true,
    filter: async (src) => !src.endsWith('skip.txt'),
  });
  return Object.assign(outcome, { listing: relativeListing(dest) });
}));

add('cp-erroronexist-force-false', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  const outcome = await cpOp(style, source, dest, { force: false, errorOnExist: true });
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('cp-force-false-existing-keeps-old', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  const outcome = await cpOp(style, source, dest, { force: false });
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('cp-force-true-overwrites', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  const outcome = await cpOp(style, source, dest, { force: true });
  return Object.assign(outcome, { state: fileState(dest) });
}));

add('cp-preserve-timestamps', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'abc');
  fs.utimesSync(source, 1234567890.125, 1234567891.25);
  const outcome = await cpOp(style, source, dest, { preserveTimestamps: true });
  return Object.assign(outcome, { stats: st(fs.statSync(dest), { mtime: true }) });
}));

add('cp-no-preserve-timestamps', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'abc');
  fs.utimesSync(source, 1234567890.125, 1234567891.25);
  const outcome = await cpOp(style, source, dest);
  return Object.assign(outcome, {
    sameMtimeMs: fs.statSync(dest).mtimeMs === fs.statSync(source).mtimeMs,
  });
}));

add('cp-symlink-default', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.mkdirSync(source);
  fs.writeFileSync(path.join(source, 'file.txt'), 'abc');
  fs.symlinkSync('file.txt', path.join(source, 'link'));
  const outcome = await cpOp(style, source, dest, { recursive: true });
  const copied = path.join(dest, 'link');
  return Object.assign(outcome, {
    readlink: fs.readlinkSync(copied),
    isSymbolicLink: fs.lstatSync(copied).isSymbolicLink(),
  });
}));

add('cp-dereference-symlink', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.mkdirSync(source);
  fs.writeFileSync(path.join(source, 'file.txt'), 'abc');
  fs.symlinkSync('file.txt', path.join(source, 'link'));
  const outcome = await cpOp(style, source, dest, { recursive: true, dereference: true });
  const copied = path.join(dest, 'link');
  return Object.assign(outcome, {
    isFile: fs.lstatSync(copied).isFile(),
    isSymbolicLink: fs.lstatSync(copied).isSymbolicLink(),
    state: fileState(copied),
  });
}));

add('cp-into-own-subdirectory', async (dir) => {
  setup(dir);
  const source = fp(dir, 'source');
  makeCpSource(source);
  return forStyles(async (style) => cpOp(style, source, path.join(source, 'sub', 'copy'), { recursive: true }));
});

add('cp-missing-source', async (dir) => {
  setup(dir);
  return forStyles(async (style) => cpOp(style, fp(dir, 'missing'), fp(dir, 'dest'), { recursive: true }));
});

add('cp-mode-copyfile-excl-existing', async (dir) => forStyles(async (style) => {
  setup(dir);
  const source = fp(dir, 'source-' + style);
  const dest = fp(dir, 'dest-' + style);
  fs.writeFileSync(source, 'new');
  fs.writeFileSync(dest, 'old');
  const outcome = await cpOp(style, source, dest, { mode: fs.constants.COPYFILE_EXCL });
  return Object.assign(outcome, { state: fileState(dest) });
}));

// glob, globSync and promises.glob: patterns, cwd, exclusion, depth, symlinks and Dirents.
function makeGlobTree(dir) {
  setup(dir);
  fs.writeFileSync(fp(dir, 'a.txt'), 'a');
  fs.writeFileSync(fp(dir, 'b.log'), 'b');
  fs.mkdirSync(fp(dir, 'sub'));
  fs.writeFileSync(fp(dir, 'sub/c.txt'), 'c');
  fs.writeFileSync(fp(dir, 'sub/d.log'), 'd');
  fs.symlinkSync('sub', fp(dir, 'link'));
}

async function globOp(style, pattern, options) {
  let out;
  if (style === 'sync') out = capture(() => fs.globSync(pattern, options));
  else if (style === 'callback') {
    const values = await invoke(fs.glob, pattern, options);
    out = values[0] !== null && values[0] !== undefined ? { error: values[0] } : { value: values[1] };
  } else {
    try {
      const values = [];
      for await (const value of fsp.glob(pattern, options)) values.push(value);
      out = { value: values };
    } catch (e) {
      out = { error: err(e) };
    }
  }
  if (out.error !== undefined) return out;
  if (options !== undefined && options !== null && options.withFileTypes) return { value: direntsInfo(out.value) };
  return { value: sorted(out.value.map((entry) => entry.toString())) };
}

add('glob-star', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '*.txt', { cwd: dir }));
});

add('glob-starstar', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*.txt', { cwd: dir }));
});

add('glob-cwd-url', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '*.txt', { cwd: pathToFileURL(dir) }));
});

add('glob-exclude-function', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*', {
    cwd: dir,
    exclude: (entry) => entry.endsWith('.log'),
  }));
});

add('glob-exclude-patterns', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*', {
    cwd: dir,
    exclude: ['**/*.log'],
  }));
});

add('glob-with-filetypes', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*.txt', { cwd: dir, withFileTypes: true }));
});

add('glob-maxdepth-one', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**', { cwd: dir, maxDepth: 1 }));
});

add('glob-follow-symlinks-false', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*.txt', { cwd: dir, followSymlinks: false }));
});

add('glob-follow-symlinks-true', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, '**/*.txt', { cwd: dir, followSymlinks: true }));
});

add('glob-multiple-patterns', async (dir) => {
  makeGlobTree(dir);
  return forStyles(async (style) => globOp(style, ['*.txt', 'sub/*.log'], { cwd: dir }));
});

// File streams: read events, ranges, encodings, descriptors, write events and destruction.
function collectReadStream(stream) {
  return new Promise((resolve) => {
    const events = [];
    const chunks = [];
    const chunkTypes = [];
    let error = null;
    stream.on('open', () => events.push('open'));
    stream.on('ready', () => events.push('ready'));
    stream.on('data', (chunk) => {
      events.push('data');
      chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
      chunkTypes.push(typeof chunk);
    });
    stream.on('end', () => events.push('end'));
    stream.on('error', (e) => {
      error = err(e);
      events.push('error');
    });
    stream.on('close', () => {
      events.push('close');
      resolve({
        events,
        error,
        hex: Buffer.concat(chunks).toString('hex'),
        chunkTypes,
        bytesRead: stream.bytesRead,
        path: mask(String(stream.path)),
        pendingAtClose: stream.pending,
      });
    });
  });
}

function readStreamCase(file, options, closeOnEnd) {
  const stream = fs.createReadStream(file, options);
  const pendingAtStart = stream.pending;
  if (closeOnEnd) stream.once('end', () => stream.close());
  return collectReadStream(stream).then((out) => Object.assign({ pendingAtStart }, out));
}

add('readstream-events-and-content', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  const out = await readStreamCase(file);
  return out;
});

add('readstream-start-end', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return readStreamCase(file, { start: 1, end: 3 });
});

add('readstream-start-end-single-byte', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return readStreamCase(file, { start: 2, end: 2 });
});

add('readstream-end-past-eof', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return readStreamCase(file, { start: 1, end: 100 });
});

add('readstream-highwatermark-chunks', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  return readStreamCase(file, { highWaterMark: 2 });
});

add('readstream-encoding-utf8', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'héllo');
  const out = await readStreamCase(file, { encoding: 'utf8', highWaterMark: 3 });
  return Object.assign(out, { text: Buffer.from(out.hex, 'hex').toString('utf8') });
});

add('readstream-missing-file-error', async (dir) => {
  setup(dir);
  return readStreamCase(fp(dir, 'missing'));
});

add('readstream-fd-autoclose-false', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  const fd = fs.openSync(file, 'r');
  const stream = fs.createReadStream(file, { fd, autoClose: false, start: 1 });
  const events = [];
  const chunks = [];
  stream.on('data', (chunk) => { events.push('data'); chunks.push(chunk); });
  stream.on('close', () => events.push('close'));
  stream.on('error', () => events.push('error'));
  const ended = once(stream, 'end');
  await ended;
  events.push('end');
  const close = captureOk(() => fs.closeSync(fd));
  return {
    events,
    hex: Buffer.concat(chunks).toString('hex'),
    bytesRead: stream.bytesRead,
    pendingAfterEnd: stream.pending,
    manualClose: close,
  };
});

add('readstream-fd-autoclose-true', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abcdef');
  const fd = fs.openSync(file, 'r');
  const out = await readStreamCase(file, { fd, autoClose: true, start: 1 });
  const closeAgain = captureOk(() => fs.closeSync(fd));
  return { stream: out, closeAgain };
});

function collectWriteStream(stream, writeBody) {
  return new Promise((resolve) => {
    const events = [];
    let error = null;
    stream.on('open', () => events.push('open'));
    stream.on('ready', () => events.push('ready'));
    stream.on('finish', () => events.push('finish'));
    stream.on('error', (e) => {
      error = err(e);
      events.push('error');
    });
    stream.on('close', () => {
      events.push('close');
      resolve({
        events,
        error,
        bytesWritten: stream.bytesWritten,
        path: mask(String(stream.path)),
        pendingAtClose: stream.pending,
      });
    });
    writeBody(stream);
  });
}

async function writeStreamCase(file, options, writeBody, closeOnFinish) {
  const stream = fs.createWriteStream(file, options);
  const pendingAtStart = stream.pending;
  if (closeOnFinish) stream.once('finish', () => stream.close());
  const out = await collectWriteStream(stream, writeBody);
  return Object.assign({ pendingAtStart }, out, { state: fileState(file) });
}

add('writestream-events-and-content', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return writeStreamCase(file, undefined, (stream) => {
    stream.write('ab');
    stream.end('cd');
  });
});

add('writestream-flag-append', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'ab');
  return writeStreamCase(file, { flags: 'a' }, (stream) => stream.end('cd'));
});

add('writestream-start-overwrites', async (dir) => {
  const file = makeCaseFile(dir, 'output', 'abcdef');
  return writeStreamCase(file, { flags: 'r+', start: 2 }, (stream) => stream.end('XY'));
});

add('writestream-encoding-latin1', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return writeStreamCase(file, { encoding: 'latin1' }, (stream) => stream.end('aé'));
});

add('writestream-write-after-end', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return writeStreamCase(file, undefined, (stream) => {
    stream.end('ab');
    stream.write('cd');
  });
});

add('writestream-destroy-after-write-callback', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return writeStreamCase(file, undefined, (stream) => {
    stream.write('abc', () => stream.destroy());
  });
});

add('writestream-fd-autoclose-false', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  const fd = fs.openSync(file, 'w');
  const stream = fs.createWriteStream(file, { fd, autoClose: false });
  const events = [];
  stream.on('open', () => events.push('open'));
  stream.on('ready', () => events.push('ready'));
  stream.on('close', () => events.push('close'));
  stream.on('error', () => events.push('error'));
  const finished = once(stream, 'finish');
  stream.end('abc');
  await finished;
  events.push('finish');
  const close = captureOk(() => fs.closeSync(fd));
  return {
    events,
    bytesWritten: stream.bytesWritten,
    pendingAfterFinish: stream.pending,
    manualClose: close,
    state: fileState(file),
  };
});

function captureType(fn) {
  const out = capture(fn);
  return out.error === undefined ? { value: typeof out.value } : out;
}

// Argument validation: path types, null bytes, URLs, callbacks, ranges and option types.
add('validate-readfile-path-number', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readFileOp(style, 42));
});

add('validate-readfile-path-null-byte', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readFileOp(style, fp(dir, 'a\0b')));
});

add('validate-open-path-null-byte', async (dir) => {
  setup(dir);
  return forStyles(async (style) => openOp(style, fp(dir, 'a\0b'), 'r'));
});

add('validate-url-not-file-scheme', async (dir) => {
  setup(dir);
  const remote = new URL('https://example.invalid/file');
  return forStyles(async (style) => readFileOp(style, remote));
});

add('validate-file-url-encoded-separator', async (dir) => {
  setup(dir);
  const encoded = new URL(pathToFileURL(fp(dir, 'file')).href.replace(/file$/, 'a%2Fb'));
  return forStyles(async (style) => readFileOp(style, encoded));
});

add('validate-readdir-invalid-encoding', async (dir) => {
  setup(dir);
  return forStyles(async (style) => readdirOp(style, dir, { encoding: 'not-an-encoding' }));
});

add('validate-missing-callbacks', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    readFile: capture(() => fs.readFile(file)),
    writeFile: capture(() => fs.writeFile(fp(dir, 'out'), 'x')),
    open: capture(() => fs.open(file, 'r')),
    stat: capture(() => fs.stat(file)),
    readdir: capture(() => fs.readdir(dir)),
  };
});

add('validate-callback-wrong-type', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    readFile: capture(() => fs.readFile(file, {}, 1)),
    open: capture(() => fs.open(file, 'r', 'not-a-callback')),
    stat: capture(() => fs.stat(file, {}, null)),
  };
});

add('validate-fd-values', async (dir) => {
  setup(dir);
  const buffer = Buffer.alloc(1);
  return {
    negative: capture(() => fs.readSync(-1, buffer, 0, 1, 0)),
    nonInteger: capture(() => fs.readSync(1.5, buffer, 0, 1, 0)),
    tooLarge: capture(() => fs.readSync(2 ** 31, buffer, 0, 1, 0)),
    string: capture(() => fs.writeSync('1', buffer, 0, 1, 0)),
  };
});

add('validate-read-buffer-types', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withFd(file, 'r', async (fd) => ({
    number: capture(() => fs.readSync(fd, 1, 0, 1, 0)),
    object: capture(() => fs.readSync(fd, {}, 0, 1, 0)),
    nullValue: capture(() => fs.readSync(fd, null, 0, 1, 0)),
  }));
});

add('validate-write-buffer-types', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return withFd(file, 'w', async (fd) => ({
    number: capture(() => fs.writeSync(fd, 1, 0, 1, 0)),
    object: capture(() => fs.writeSync(fd, {}, 0, 1, 0)),
    nullValue: capture(() => fs.writeSync(fd, null, 0, 1, 0)),
  }));
});

add('validate-readv-buffers', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return withFd(file, 'r', async (fd) => ({
    notArray: capture(() => fs.readvSync(fd, Buffer.alloc(1), null)),
    member: capture(() => fs.readvSync(fd, [Buffer.alloc(1), 1], null)),
    nullValue: capture(() => fs.readvSync(fd, null, null)),
  }));
});

add('validate-writev-buffers', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return withFd(file, 'w', async (fd) => ({
    notArray: capture(() => fs.writevSync(fd, Buffer.alloc(1), null)),
    member: capture(() => fs.writevSync(fd, [Buffer.alloc(1), 1], null)),
    nullValue: capture(() => fs.writevSync(fd, null, null)),
  }));
});

add('validate-open-mode-values', async (dir) => {
  setup(dir);
  const file = fp(dir, 'output');
  return {
    stringMode: capture(() => {
      const fd = fs.openSync(file, 'w', '0o700');
      fs.closeSync(fd);
    }),
    negative: capture(() => fs.openSync(fp(dir, 'negative'), 'w', -1)),
    tooLarge: capture(() => fs.openSync(fp(dir, 'large'), 'w', 2 ** 32)),
    float: capture(() => fs.openSync(fp(dir, 'float'), 'w', 1.5)),
  };
});

add('validate-chmod-mode-values', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    stringNumeric: capture(() => fs.chmodSync(file, '0o640')),
    negative: capture(() => fs.chmodSync(file, -1)),
    tooLarge: capture(() => fs.chmodSync(file, 2 ** 32)),
    float: capture(() => fs.chmodSync(file, 1.5)),
    object: capture(() => fs.chmodSync(file, {})),
  };
});

add('validate-access-mode-range', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    negative: capture(() => fs.accessSync(file, -1)),
    tooLarge: capture(() => fs.accessSync(file, 8)),
    float: capture(() => fs.accessSync(file, 1.5)),
  };
});

add('validate-copyfile-mode-range', async (dir) => {
  const source = makeCaseFile(dir, 'source', 'abc');
  const dest = fp(dir, 'dest');
  return {
    negative: capture(() => fs.copyFileSync(source, dest, -1)),
    tooLarge: capture(() => fs.copyFileSync(source, dest, 8)),
    float: capture(() => fs.copyFileSync(source, dest, 1.5)),
  };
});

add('validate-cp-options', async (dir) => {
  setup(dir);
  const source = fp(dir, 'source');
  fs.writeFileSync(source, 'abc');
  return {
    recursiveType: capture(() => fs.cpSync(source, fp(dir, 'a'), { recursive: 1 })),
    filterType: capture(() => fs.cpSync(source, fp(dir, 'b'), { filter: true })),
    incompatible: capture(() => fs.cpSync(source, fp(dir, 'c'), { dereference: true, verbatimSymlinks: true })),
    modeRange: capture(() => fs.cpSync(source, fp(dir, 'd'), { mode: -1 })),
  };
});

add('validate-rm-options', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    recursiveType: capture(() => fs.rmSync(file, { recursive: 1 })),
    forceType: capture(() => fs.rmSync(file, { force: 1 })),
    retryDelayNegative: capture(() => fs.rmSync(file, { retryDelay: -1 })),
    maxRetriesNegative: capture(() => fs.rmSync(file, { maxRetries: -1 })),
    maxRetriesFloat: capture(() => fs.rmSync(file, { maxRetries: 1.5 })),
  };
});

add('validate-mkdir-mode-values', async (dir) => {
  setup(dir);
  return {
    negative: capture(() => fs.mkdirSync(fp(dir, 'negative'), { mode: -1 })),
    tooLarge: capture(() => fs.mkdirSync(fp(dir, 'large'), { mode: 2 ** 32 })),
    float: capture(() => fs.mkdirSync(fp(dir, 'float'), { mode: 1.5 })),
    stringNumeric: capture(() => fs.mkdirSync(fp(dir, 'string'), { mode: '0o700' })),
  };
});

add('validate-mkdtemp-encoding', async (dir) => {
  setup(dir);
  return capture(() => fs.mkdtempSync(fp(dir, 'tmp-'), 'not-an-encoding'));
});

add('validate-mkdtemp-prefix-types', async (dir) => {
  setup(dir);
  return {
    undefinedValue: capture(() => fs.mkdtempSync(undefined, {})),
    nullValue: capture(() => fs.mkdtempSync(null, {})),
    zero: capture(() => fs.mkdtempSync(0, {})),
    boolean: capture(() => fs.mkdtempSync(true, {})),
  };
});

add('validate-opendir-buffersize', async (dir) => {
  setup(dir);
  return {
    zero: capture(() => fs.opendirSync(dir, { bufferSize: 0 })),
    negative: capture(() => fs.opendirSync(dir, { bufferSize: -1 })),
    float: capture(() => fs.opendirSync(dir, { bufferSize: 1.5 })),
    string: capture(() => fs.opendirSync(dir, { bufferSize: '1' })),
  };
});

add('validate-writefile-flush-type', async (dir) => {
  setup(dir);
  return capture(() => fs.writeFileSync(fp(dir, 'output'), 'abc', { flush: 1 }));
});

add('validate-stream-ranges', async (dir) => {
  const file = makeCaseFile(dir, 'input', 'abc');
  return {
    readNegativeStart: captureType(() => fs.createReadStream(file, { start: -1 })),
    readStartAfterEnd: captureType(() => fs.createReadStream(file, { start: 2, end: 1 })),
    readHighWaterMarkZero: captureType(() => fs.createReadStream(file, { highWaterMark: 0 })),
    writeNegativeStart: captureType(() => fs.createWriteStream(file, { start: -1 })),
    writeHighWaterMarkZero: captureType(() => fs.createWriteStream(file, { highWaterMark: 0 })),
  };
});

add('validate-glob-arguments', async (dir) => {
  setup(dir);
  return {
    patternNumber: capture(() => fs.globSync(1, { cwd: dir })),
    cwdNumber: capture(() => fs.globSync('*', { cwd: 1 })),
    excludeType: capture(() => fs.globSync('*', { cwd: dir, exclude: true })),
    withFileTypesType: capture(() => fs.globSync('*', { cwd: dir, withFileTypes: 1 })),
    maxDepthNegative: capture(() => fs.globSync('*', { cwd: dir, maxDepth: -1 })),
  };
});

add('validate-symlink-type-invalid', async (dir) => {
  setup(dir);
  fs.writeFileSync(fp(dir, 'target'), 'abc');
  return forStyles(async (style) => symlinkOp(style, 'target', fp(dir, 'link-' + style), 'invalid-type'));
});

// Constants and public constructors: values are platform-dependent, presence and names are not.
add('constants-presence', async (dir) => {
  setup(dir);
  const names = [
    'F_OK', 'R_OK', 'W_OK', 'X_OK', 'O_RDONLY', 'O_WRONLY', 'O_RDWR', 'O_CREAT',
    'O_EXCL', 'O_TRUNC', 'O_APPEND', 'S_IFMT', 'S_IFREG', 'S_IFDIR', 'S_IFLNK',
    'COPYFILE_EXCL', 'COPYFILE_FICLONE', 'UV_FS_O_FILEMAP',
  ];
  const out = {};
  for (const name of names) out[name] = typeof fs.constants[name] === 'number';
  return out;
});

add('public-constructors', async (dir) => {
  setup(dir);
  const out = {};
  for (const name of ['Stats', 'Dirent', 'ReadStream', 'WriteStream', 'FileReadStream', 'FileWriteStream']) {
    out[name] = { type: typeof fs[name], name: fs[name] && fs[name].name };
  }
  return out;
});

// Remove the temporary root. Its absence after the run is part of the corpus contract.
add('zz-cleanup', async () => {
  fs.rmSync(root, { recursive: true, force: true });
  return 'removed';
});

module.exports = cases;

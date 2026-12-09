// Ramune's internalBinding('process_methods'): the parts of Node.js
// v26.14.0's src/node_process_methods.cc the process object exposes here.
'use strict';

const ramune = internalBinding('ramune');
const native = ramune.processMethods;
const errors = require('internal/errors');
const { UV_ENOENT } = internalBinding('uv');

function posixError(failure) {
  const { 0: errno, 1: syscallName, 2: text, 3: path } = {
    0: failure[1], 1: failure[3], 2: failure[2], 3: failure[4],
  };
  const entry = errors.uvErrmapGet(-errno);
  const code = entry !== undefined ? entry[0] : `Unknown system error ${errno}`;
  let message = `${code}, ${text}`;
  if (path !== '') message += ` '${path}'`;
  const error = new Error(message);
  error.errno = errno;
  error.code = code;
  error.syscall = syscallName;
  if (path !== '') error.path = path;
  return error;
}
function throwUV(failure, fallback) {
  if (Array.isArray(failure) && failure[0] === 'posixerror') throw posixError(failure);
  if (Array.isArray(failure) && failure[0] === 'error') {
    throw new errors.ErrnoException(failure[1], failure[2] || fallback);
  }
}
function uvError(errno, syscall, path, dest) {
  const entry = errors.uvErrmapGet(errno);
  const code = entry === undefined ? `Unknown system error ${errno}` : entry[0];
  let message = `${code}: ${entry !== undefined ? entry[1] : `Unknown system error ${errno}`}, ${syscall}`;
  if (path !== undefined) message += ` '${path}'`;
  if (dest !== undefined) message += ` -> '${dest}'`;
  const error = new Error(message);
  error.errno = errno;
  error.code = code;
  error.syscall = syscall;
  if (path !== undefined) error.path = path;
  if (dest !== undefined) error.dest = dest;
  return error;
}
function accessDenied(message, permission, resource) {
  const error = new Error(message);
  error.code = 'ERR_ACCESS_DENIED';
  error.permission = permission;
  error.resource = resource;
  return error;
}
function throwChdirFailure(failure) {
  if (failure == null) return;
  if (failure[0] === 'denied') throw accessDenied(failure[1], 'FileSystemRead', failure[2]);
  throw uvError(failure[1], 'chdir', failure[2], failure[3]);
}
function fill(name, array, values) {
  throwUV(values, name);
  for (let i = 0; i < array.length; i++) array[i] = values[i];
}
function direct(name, ...args) {
  const value = native(name, ...args);
  throwUV(value, name);
  return value;
}

const hrtimeBuffer = new Uint32Array(3);
function hrtime() {
  const value = native('hrtime');
  const sec = value[0];
  hrtimeBuffer[0] = Math.floor(sec / 0x100000000);
  hrtimeBuffer[1] = sec >>> 0;
  hrtimeBuffer[2] = value[1];
}
function hrtimeBigInt() {
  const value = native('hrtime');
  // BigUint64Array reads the buffer exactly as the C++ binding writes it:
  // in the host's byte order.
  const littleEndian = new Uint8Array(new Uint16Array([1]).buffer)[0] === 1;
  const view = new DataView(hrtimeBuffer.buffer);
  view.setBigUint64(0, BigInt(value[0]) * 1000000000n + BigInt(value[1]), littleEndian);
}

module.exports = {
  __proto__: null,
  hrtimeBuffer,
  hrtime,
  hrtimeBigInt,
  uptime: () => native('uptime'),
  rss: () => direct('rss'),
  memoryUsage(array) { fill('uv_resident_set_memory', array, native('memoryUsage')); },
  cpuUsage(array) { fill('uv_getrusage', array, native('cpuUsage')); },
  threadCpuUsage(array) { fill('uv_getrusage_thread', array, native('threadCpuUsage')); },
  resourceUsage(array) { fill('uv_getrusage', array, native('resourceUsage')); },
  availableMemory: () => native('availableMemory'),
  constrainedMemory: () => native('constrainedMemory'),
  _rawDebug(message) { native('rawDebug', `${message}`); },
  _debugProcess(pid) {
    if (arguments.length < 1) {
      const error = new TypeError('Invalid number of arguments.');
      error.code = 'ERR_MISSING_ARGS';
      throw error;
    }
    direct('debugProcess', pid);
  },
  getppid() { return native('ppid'); },
  argv0() { return native('argv0'); },
  getTitle() { return native('title'); },
  setTitle(title) { native('setTitle', `${title}`); },
  _debugEnd() {},
  abort() { native('abort'); },
  execve(execPath, argv, envp) { direct('execve', execPath, argv, envp); },
  loadEnvFile(path) {
    const dotenv = internalBinding('dotenv');
    const name = path === undefined ? '.env' : `${path}`;
    // LoadEnvFile's permission check, then Dotenv::ParsePath's read, any
    // error of which is UV_ENOENT. The bytes are UTF-8.
    const bytes = native('readEnvFile', name);
    if (bytes == null) {
      throw new errors.UVException({ errno: UV_ENOENT, syscall: 'open', path: name });
    }
    if (Array.isArray(bytes)) throw accessDenied(bytes[1], 'FileSystemRead', bytes[2]);
    const { Buffer } = require('buffer');
    const content = Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength).toString();
    const parsed = dotenv.parseEnv(content);
    if (parsed === undefined) {
      throw new errors.codes.ERR_INVALID_ARG_TYPE(`Contents of '${name}' should be a valid string.`);
    }
    for (const { 0: key, 1: value } of Object.entries(parsed)) {
      // Dotenv::SetEnvironment does not replace a variable that is set.
      if (process.env[key] === undefined) process.env[key] = value;
    }
  },
  dlopen() {
    const e = new Error('Cannot load native addon because loading addons is disabled.');
    e.code = 'ERR_DLOPEN_DISABLED';
    throw e;
  },
  reallyExit(code) { ramune.reallyExit(code); },
  _kill(pid, sig) { return ramune.kill(pid, sig); },
  cwd() {
    const dir = ramune.cwd();
    if (typeof dir !== 'string') throw uvError(dir, 'uv_cwd');
    return dir;
  },
  chdir(directory) { throwChdirFailure(ramune.chdir(directory)); },
  umask(mask) { return ramune.umask(mask); },
};
// The C++ binding's cwd function has no JavaScript name.
Object.defineProperty(module.exports.cwd, 'name', { __proto__: null, value: '', configurable: true });

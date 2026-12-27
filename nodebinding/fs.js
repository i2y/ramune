// Node.js is licensed for use as follows:
//
// """
// Copyright Node.js contributors. All rights reserved.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
// """
//
// Ramune's internalBinding('fs'): a port of Node.js v26.14.0's
// src/node_file.cc, with src/node_stat_watcher.cc and the parts of
// deps/uv/src/fs-poll.c StatWatcher runs on the event loop. The request
// machinery the binding shares with internalBinding('fs_dir') (FSReqBase,
// FSReqCallback, FSReqPromise, the After* callbacks, the stats arrays, the
// errors and the permission checks) is in nodebinding/fs_req.js.
//
// The work of each libuv request runs in Go (fs_node.go over
// internal/nodefs, which performs it as libuv 1.52.1 does), reached through
// internalBinding('ramune').fs as fs(op, id, ...args). An id of 0 runs the
// request on the engine thread and returns its result; a positive id names
// an asynchronous request, which runs on the file system thread pool
// (UV_THREADPOOL_SIZE threads, as libuv's) and whose result reaches
// onComplete (fs_req.js) from the event loop, where it completes as a task.
// A result is the request's value, or libuv's error code (a negative
// number), or kErrorRecord for an error node_file.cc builds from more than a
// code: the error is then a record (fs('error') after a synchronous request,
// the third argument of the completion after an asynchronous one). The
// runtime's permission checks run here, where node_file.cc checks the
// permission model's.
'use strict';

const {
  ArrayBuffer,
  ArrayIsArray,
  ArrayPrototypePush,
  BigInt64Array,
  BigIntAsIntN,
  BigUint64Array,
  Error,
  FinalizationRegistry,
  FinalizationRegistryPrototypeRegister,
  FinalizationRegistryPrototypeUnregister,
  Float64Array,
  MathFloor,
  Number,
  ReflectApply,
  SafeWeakMap,
  StringPrototypeToWellFormed,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeSet,
  TypedArrayPrototypeSubarray,
  Uint8Array,
  Uint32Array,
} = primordials;

const assert = require('internal/assert');
const { FastBuffer } = require('internal/buffer');
const { isArrayBufferView } = require('internal/util/types');
const sb = require('binding:string_bytes');
const { UTF8, parseEncoding, viewBytes } = sb;
const { fs: fsConstants, internal: internalConstants } = internalBinding('constants');
const { UV_ENOENT, UV_ENOTDIR } = internalBinding('uv');
const ramune = internalBinding('ramune');
const fs = ramune.fs;
const queueTask = ramune.queueTask;
const queueClose = ramune.queueClose;
const loopTimers = ramune.loopTimers;
const {
  kErrorRecord,
  kFsStatsFieldsNumber,
  kNativeStatsFields,
  cxxError,
  pathString,
  uvException,
  recordError,
  lastError,
  getValidatedFd,
  getValidFileMode,
  isInt32,
  isUint32,
  isSafeJsInt,
  getOffset,
  bufferValue,
  encodeName,
  encodeNames,
  statValues,
  bigintStatValues,
  statFsValues,
  bigintStatFsValues,
  fillGlobalStatsArray,
  fillGlobalStatFsArray,
  FSReqCallback,
  kUsePromises,
  getReqWrap,
  resolveReq,
  rejectReq,
  resolveOrReject,
  Request,
  inFlight,
  nextRequestId,
  beginRequest,
  kRead,
  kWrite,
  deniedError,
  throwIfDenied,
  asyncThrowIfDenied,
  openPermissionError,
  checkOpenPermissions,
  asyncCheckOpenPermissions,
  proceed,
  afterNoArgs,
  afterStat,
  afterStatNoThrowIfNoEntry,
  afterStatFs,
  afterInteger,
  afterRead,
  afterReadBuffers,
  afterMkdirp,
  afterStringPath,
  afterScanDir,
  syncError,
  isError,
  closeQuietly,
  scatter,
} = require('binding:fs_req');

// UV_FS_O_* (deps/uv/include/uv/unix.h and win.h) are the fs constants.
const { F_OK, S_IFMT, S_IFDIR, O_RDONLY, O_RDWR, O_CREAT = 0, O_EXCL = 0 } = fsConstants;
const { EXTENSIONLESS_FORMAT_JAVASCRIPT, EXTENSIONLESS_FORMAT_WASM } = internalConstants;

function afterOpenFileHandle(request, result, record) {
  if (proceed(request, result, record)) {
    resolveReq(request.wrap, newFileHandle(result, request.path));
  }
}

// AfterMkstempImpl: the request's extra says whether the file is a
// FileHandle.
function afterMkstemp(request, result, record) {
  if (!proceed(request, result, record)) return;
  const asFileHandle = request.extra;
  const fd = result[1];
  let path;
  try {
    path = encodeName(result[0], request.encoding);
  } catch (error) {
    closeQuietly(fd);
    rejectReq(request.wrap, error);
    return;
  }
  resolveReq(request.wrap, [path, asFileHandle ? newFileHandle(fd, result[0]) : fd]);
}

// ---------------------------------------------------------------------------
// The binding's functions, in node_file.cc's order. A function whose req is
// given (an FSReqCallback, or kUsePromises for an FSReqPromise) starts an
// asynchronous request and returns GetReqWrap's return value: undefined, or
// the FSReqPromise's promise; otherwise the request runs now.

function access(path, mode, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  mode = getValidFileMode(mode, false);
  path = bufferValue(path);
  if (argc > 2) {  // access(path, mode, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'access', path, null, UTF8, afterNoArgs);
    fs('access', id, path, mode);
    return wrap.returnValue;
  }
  // access(path, mode)
  throwIfDenied(kRead, path);
  const result = fs('access', 0, path, mode);
  if (isError(result)) throw syncError(result, 'access', path);
}

function close(fd, req) {
  const argc = arguments.length;
  assert(argc >= 1);
  fd = getValidatedFd(fd);
  if (argc > 1) {  // close(fd, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'close', null, null, UTF8, afterNoArgs);
    fs('close', id, fd);
    return wrap.returnValue;
  }
  // close(fd)
  const result = fs('close', 0, fd);
  if (isError(result)) throw syncError(result, 'close');
}

// ExistsSync: uv_fs_access(F_OK) succeeds.
function existsSync(path) {
  assert(arguments.length >= 1);
  path = bufferValue(path);
  throwIfDenied(kRead, path);
  return fs('access', 0, path, F_OK) === 0;
}

// InternalModuleStat: 1 for a directory, 0 for anything else, or the
// error of the stat.
function internalModuleStat(path) {
  assert(arguments.length === 1);
  assert(typeof path === 'string');
  path = bufferValue(path);
  const result = fs('stat', 0, path, false);
  if (typeof result === 'number') return result;
  return (statMode(result) & S_IFMT) === S_IFDIR ? 1 : 0;
}

// The st_mode of a stat the natives gave as doubles.
function statMode(result) {
  return new Float64Array(TypedArrayPrototypeGetBuffer(result), TypedArrayPrototypeGetByteOffset(result), 2)[1];
}

function stat(path, useBigint, req, throwIfNoEntry) {
  assert(arguments.length >= 3);
  path = bufferValue(path);
  useBigint = useBigint === true;
  if (req !== undefined) {  // stat(path, use_bigint, req, do_not_throw_if_no_entry)
    const doNotThrowIfNoEntry = throwIfNoEntry === false;
    const wrap = getReqWrap(req, useBigint);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'stat', path, null, UTF8,
                            doNotThrowIfNoEntry ? afterStatNoThrowIfNoEntry : afterStat);
    fs('stat', id, path, useBigint);
    return wrap.returnValue;
  }
  // stat(path, use_bigint, undefined, do_not_throw_if_no_entry)
  throwIfDenied(kRead, path);
  const result = fs('stat', 0, path, useBigint);
  if (typeof result === 'number') {
    if (throwIfNoEntry === false && (result === UV_ENOENT || result === UV_ENOTDIR)) return undefined;
    throw syncError(result, 'stat', path);
  }
  return fillGlobalStatsArray(result, useBigint, false);
}

// Ramune: node_file.cc's LStat has no permission check, as lib checks
// fs.read itself when the permission model is on.
function lstat(path, useBigint, req, throwIfNoEntry) {
  assert(arguments.length >= 3);
  path = bufferValue(path);
  useBigint = useBigint === true;
  if (req !== undefined) {  // lstat(path, use_bigint, req)
    const wrap = getReqWrap(req, useBigint);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'lstat', path, null, UTF8, afterStat);
    fs('lstat', id, path, useBigint);
    return wrap.returnValue;
  }
  // lstat(path, use_bigint, undefined, throw_if_no_entry)
  throwIfDenied(kRead, path);
  const result = fs('lstat', 0, path, useBigint);
  if (typeof result === 'number') {
    if (throwIfNoEntry === false && result === UV_ENOENT) return undefined;
    throw syncError(result, 'lstat', path);
  }
  return fillGlobalStatsArray(result, useBigint, false);
}

function fstat(fd, useBigint, req) {
  assert(arguments.length >= 2);
  fd = getValidatedFd(fd);
  useBigint = useBigint === true;
  if (req !== undefined) {  // fstat(fd, use_bigint, req)
    const wrap = getReqWrap(req, useBigint);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'fstat', null, null, UTF8, afterStat);
    fs('fstat', id, fd, useBigint);
    return wrap.returnValue;
  }
  // fstat(fd, use_bigint, undefined, do_not_throw_error): node_file.cc reads
  // do_not_throw_error from the third argument, which is undefined here, so
  // an error always throws.
  const result = fs('fstat', 0, fd, useBigint);
  if (typeof result === 'number') throw syncError(result, 'fstat');
  return fillGlobalStatsArray(result, useBigint, false);
}

function statfs(path, useBigint, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  path = bufferValue(path);
  useBigint = useBigint === true;
  if (argc > 2) {  // statfs(path, use_bigint, req)
    const wrap = getReqWrap(req, useBigint);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'statfs', path, null, UTF8, afterStatFs);
    fs('statfs', id, path, useBigint);
    return wrap.returnValue;
  }
  // statfs(path, use_bigint)
  throwIfDenied(kRead, path);
  const result = fs('statfs', 0, path, useBigint);
  if (typeof result === 'number') throw syncError(result, 'statfs', path);
  return fillGlobalStatFsArray(result, useBigint);
}

function symlink(target, path, flags, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  target = bufferValue(target);
  path = bufferValue(path);
  // To avoid bypass the symlink target should be allowed to read and write.
  // Ramune: a relative target is checked below the link's directory, where
  // the file system resolves it, not below the working directory.
  throwIfDenied(kRead, target, path);
  throwIfDenied(kWrite, target, path);
  throwIfDenied(kWrite, path);
  assert(isInt32(flags));
  if (argc > 3) {  // symlink(target, path, flags, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'symlink', target, path, UTF8, afterNoArgs);
    fs('symlink', id, target, path, flags);
    return wrap.returnValue;
  }
  // symlink(target, path, flags)
  const result = fs('symlink', 0, target, path, flags);
  if (isError(result)) throw syncError(result, 'symlink', target, path);
}

function link(src, dest, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  src = bufferValue(src);
  dest = bufferValue(dest);
  if (argc > 2) {  // link(src, dest, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    // To avoid bypass the link target should be allowed to read and write.
    if (asyncThrowIfDenied(wrap, kRead, src) || asyncThrowIfDenied(wrap, kWrite, src) ||
        asyncThrowIfDenied(wrap, kWrite, dest)) {
      return wrap.returnValue;
    }
    const id = beginRequest(wrap, 'link', src, dest, UTF8, afterNoArgs);
    fs('link', id, src, dest);
    return wrap.returnValue;
  }
  // link(src, dest)
  throwIfDenied(kRead, src);
  throwIfDenied(kWrite, src);
  throwIfDenied(kWrite, dest);
  const result = fs('link', 0, src, dest);
  if (isError(result)) throw syncError(result, 'link', src, dest);
}

function readlink(path, encoding, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  path = bufferValue(path);
  throwIfDenied(kRead, path);
  encoding = parseEncoding(encoding, UTF8);
  if (argc > 2) {  // readlink(path, encoding, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'readlink', path, null, encoding, afterStringPath);
    fs('readlink', id, path);
    return wrap.returnValue;
  }
  // readlink(path, encoding)
  const result = fs('readlink', 0, path);
  if (typeof result === 'number') throw syncError(result, 'readlink', path);
  return encodeName(result, encoding);
}

function rename(oldPath, newPath, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  oldPath = bufferValue(oldPath);
  newPath = bufferValue(newPath);
  if (argc > 2) {  // rename(old_path, new_path, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, oldPath) || asyncThrowIfDenied(wrap, kWrite, oldPath) ||
        asyncThrowIfDenied(wrap, kWrite, newPath)) {
      return wrap.returnValue;
    }
    const id = beginRequest(wrap, 'rename', oldPath, newPath, UTF8, afterNoArgs);
    fs('rename', id, oldPath, newPath);
    return wrap.returnValue;
  }
  // rename(old_path, new_path)
  throwIfDenied(kRead, oldPath);
  throwIfDenied(kWrite, oldPath);
  throwIfDenied(kWrite, newPath);
  const result = fs('rename', 0, oldPath, newPath);
  if (isError(result)) throw syncError(result, 'rename', oldPath, newPath);
}

// The requests on a file descriptor with no result but an error:
// ftruncate, fdatasync, fsync, fchmod, fchown and futime. async says
// whether the request has a req.
function fdRequest(syscall, async, fd, req, a, b) {
  if (async) {
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, syscall, null, null, UTF8, afterNoArgs);
    fs(syscall, id, fd, a, b);
    return wrap.returnValue;
  }
  const result = fs(syscall, 0, fd, a, b);
  if (isError(result)) throw syncError(result, syscall);
}

function ftruncate(fd, len, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  fd = getValidatedFd(fd);
  assert(isSafeJsInt(len));
  return fdRequest('ftruncate', argc > 2, fd, req, len);
}

function fdatasync(fd, req) {
  const argc = arguments.length;
  assert(argc >= 1);
  fd = getValidatedFd(fd);
  return fdRequest('fdatasync', argc > 1, fd, req);
}

function fsync(fd, req) {
  const argc = arguments.length;
  assert(argc >= 1);
  fd = getValidatedFd(fd);
  return fdRequest('fsync', argc > 1, fd, req);
}

function unlink(path, req) {
  const argc = arguments.length;
  assert(argc >= 1);
  path = bufferValue(path);
  if (argc > 1) {  // unlink(path, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kWrite, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'unlink', path, null, UTF8, afterNoArgs);
    fs('unlink', id, path);
    return wrap.returnValue;
  }
  // unlink(path)
  throwIfDenied(kWrite, path);
  const result = fs('unlink', 0, path);
  if (isError(result)) throw syncError(result, 'unlink', path);
}

function rmdir(path, req) {
  const argc = arguments.length;
  assert(argc >= 1);
  path = bufferValue(path);
  throwIfDenied(kWrite, path);
  if (argc > 1) {  // rmdir(path, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'rmdir', path, null, UTF8, afterNoArgs);
    fs('rmdir', id, path);
    return wrap.returnValue;
  }
  // rmdir(path)
  const result = fs('rmdir', 0, path);
  if (isError(result)) throw syncError(result, 'rmdir', path);
}

// RmSync: std::filesystem::remove_all, with retries.
function rmSync(path, maxRetries, recursive, retryDelay) {
  assert(arguments.length === 4);
  path = bufferValue(path);
  throwIfDenied(kWrite, path);
  assert(isInt32(maxRetries));
  assert(typeof recursive === 'boolean');
  assert(isInt32(retryDelay));
  const result = fs('rmSync', path, maxRetries, recursive, retryDelay);
  if (result === kErrorRecord) throw lastError();
}

function mkdir(path, mode, recursive, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  throwIfDenied(kWrite, path);
  assert(isInt32(mode));
  assert(typeof recursive === 'boolean');
  if (argc > 3) {  // mkdir(path, mode, recursive, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'mkdir', path, null, UTF8, recursive ? afterMkdirp : afterNoArgs);
    fs(recursive ? 'mkdirpAsync' : 'mkdir', id, path, mode);
    return wrap.returnValue;
  }
  // mkdir(path, mode, recursive)
  if (recursive) {
    const result = fs('mkdirp', 0, path, mode);
    if (isError(result)) throw syncError(result, 'mkdir', path);
    // The first directory MKDirpSync made.
    if (result !== '') return encodeName(result, UTF8);
    return;
  }
  const result = fs('mkdir', 0, path, mode);
  if (isError(result)) throw syncError(result, 'mkdir', path);
}

function realpath(path, encoding, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  path = bufferValue(path);
  encoding = parseEncoding(encoding, UTF8);
  if (argc > 2) {  // realpath(path, encoding, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'realpath', path, null, encoding, afterStringPath);
    fs('realpath', id, path);
    return wrap.returnValue;
  }
  // realpath(path, encoding)
  throwIfDenied(kRead, path);
  const result = fs('realpath', 0, path);
  if (typeof result === 'number') throw syncError(result, 'realpath', path);
  return encodeName(result, encoding);
}

function readdir(path, encoding, withTypes, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  encoding = parseEncoding(encoding, UTF8);
  withTypes = withTypes === true;
  if (argc > 3) {  // readdir(path, encoding, withTypes, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    wrap.withFileTypes = withTypes;
    const id = beginRequest(wrap, 'scandir', path, null, encoding, afterScanDir);
    fs('scandir', id, path, withTypes);
    return wrap.returnValue;
  }
  // readdir(path, encoding, withTypes)
  throwIfDenied(kRead, path);
  const result = fs('scandir', 0, path, withTypes);
  if (typeof result === 'number') throw syncError(result, 'scandir', path);
  if (withTypes) return [encodeNames(result[0], encoding), result[1]];
  return encodeNames(result, encoding);
}

// ReadDirRecursive and MarshalRecursiveReadDir: the paths under path,
// relative to it; an error names the directory that failed. Ramune:
// node_file.cc CHECKs that the permission model is off, as lib walks the
// tree in JavaScript when it is on; the runtime checks the root here, and the
// walk checks each link that it would follow.
function readdirRecursive(path, encoding, withTypes, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  encoding = parseEncoding(encoding, UTF8);
  withTypes = withTypes === true;
  if (argc > 3) {  // readdirRecursive(path, encoding, withTypes, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    wrap.withFileTypes = withTypes;
    const id = beginRequest(wrap, 'scandir', null, null, encoding, afterReaddirRecursive);
    fs('readdirRecursive', id, path, withTypes);
    return wrap.returnValue;
  }
  // readdirRecursive(path, encoding, withTypes)
  throwIfDenied(kRead, path);
  const result = fs('readdirRecursive', 0, path, withTypes);
  if (result === kErrorRecord) throw lastError();
  return marshalRecursiveReadDir(result, encoding, withTypes);
}

// MarshalRecursiveReadDir: the names, or [names, types, counts, dirs], whose
// types (a Uint8Array) and counts (a Uint32Array) share one ArrayBuffer.
function marshalRecursiveReadDir(result, encoding, withTypes) {
  if (!withTypes) return encodeNames(result, encoding);
  const { 0: names, 1: types, 2: counts, 3: dirs } = result;
  const typesLength = TypedArrayPrototypeGetByteLength(types);
  const countsOffset = (typesLength + 3) & ~3;
  const buffer = new ArrayBuffer(countsOffset + counts.length * 4);
  const typesArray = new Uint8Array(buffer, 0, typesLength);
  TypedArrayPrototypeSet(typesArray, types, 0);
  const countsArray = new Uint32Array(buffer, countsOffset, counts.length);
  for (let i = 0; i < counts.length; i++) countsArray[i] = counts[i];
  return [encodeNames(names, encoding), typesArray, countsArray, encodeNames(dirs, encoding)];
}

function afterReaddirRecursive(request, result, record) {
  if (!proceed(request, result, record)) return;
  resolveOrReject(request.wrap, marshalRecursiveReadDir, result, request.encoding, request.wrap.withFileTypes);
}

function open(path, flags, mode, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  assert(isInt32(flags));
  assert(isInt32(mode));
  if (argc > 3) {  // open(path, flags, mode, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncCheckOpenPermissions(wrap, path, flags)) return wrap.returnValue;
    wrap.isPlainOpen = true;
    const id = beginRequest(wrap, 'open', path, null, UTF8, afterInteger);
    fs('open', id, path, flags, mode);
    return wrap.returnValue;
  }
  // open(path, flags, mode)
  checkOpenPermissions(path, flags);
  const result = fs('open', 0, path, flags, mode);
  if (isError(result)) throw syncError(result, 'open', path);
  return result;
}

function openFileHandle(path, flags, mode, req, ctx) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  assert(isInt32(flags));
  assert(isInt32(mode));
  checkOpenPermissions(path, flags);
  const wrap = getReqWrap(req);
  if (wrap !== null) {  // openFileHandle(path, flags, mode, req)
    const id = beginRequest(wrap, 'open', path, null, UTF8, afterOpenFileHandle);
    fs('open', id, path, flags, mode);
    return wrap.returnValue;
  }
  // openFileHandle(path, flags, mode, undefined, ctx)
  assert(argc === 5);
  const result = fs('open', 0, path, flags, mode);
  if (isError(result)) {
    ctx.errno = result;
    ctx.syscall = 'open';
    return;
  }
  return newFileHandle(result, path);
}

function copyFile(src, dest, flags, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  src = bufferValue(src);
  dest = bufferValue(dest);
  flags = getValidFileMode(flags, true);
  if (argc > 3) {  // copyFile(src, dest, flags, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, src) || asyncThrowIfDenied(wrap, kWrite, dest)) return wrap.returnValue;
    const id = beginRequest(wrap, 'copyfile', src, dest, UTF8, afterNoArgs);
    fs('copyfile', id, src, dest, flags);
    return wrap.returnValue;
  }
  // copyFile(src, dest, flags)
  throwIfDenied(kRead, src);
  throwIfDenied(kWrite, dest);
  const result = fs('copyfile', 0, src, dest, flags);
  if (isError(result)) throw syncError(result, 'copyfile', src, dest);
}

// The window of a buffer a read fills or a write writes, with
// node_file.cc's checks of offset and length.
function bufferWindow(buffer, offset, length, read) {
  assert(isArrayBufferView(buffer));
  const bytes = viewBytes(buffer);
  const bufferLength = TypedArrayPrototypeGetByteLength(bytes);
  assert(isSafeJsInt(offset));
  assert(offset >= 0);
  if (read) assert(offset < bufferLength);
  else assert(offset <= bufferLength);
  assert(isInt32(length));
  assert(length >= 0 && offset + length <= bufferLength);
  return TypedArrayPrototypeSubarray(bytes, offset, offset + length);
}

// SyncCall with a ctx: an error goes into ctx, and is the result.
function syncCallWithContext(ctx, syscall, result) {
  if (isError(result)) {
    ctx.errno = result;
    ctx.syscall = syscall;
  }
  return result;
}

// WriteBuffer: write(fd, buffer, offset, length, position).
function writeBuffer(fd, buffer, offset, length, position, req, ctx) {
  const argc = arguments.length;
  assert(argc >= 4);
  fd = getValidatedFd(fd);
  const data = bufferWindow(buffer, offset, length, false);
  const pos = getOffset(position);
  const wrap = getReqWrap(req);
  if (wrap !== null) {  // write(fd, buffer, off, len, pos, req)
    const id = beginRequest(wrap, 'write', null, null, UTF8, afterInteger);
    fs('write', id, fd, data, pos);
    return wrap.returnValue;
  }
  // write(fd, buffer, off, len, pos, undefined, ctx)
  assert(argc === 7);
  return syncCallWithContext(ctx, 'write', fs('write', 0, fd, data, pos));
}

// WriteBuffers: writev(fd, chunks, position).
function writeBuffers(fd, chunks, position, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  fd = getValidatedFd(fd);
  assert(ArrayIsArray(chunks));
  // Ramune: the native takes the chunks' bytes one after the other, and
  // their lengths.
  const views = [];
  const lengths = [];
  let total = 0;
  for (let i = 0; i < chunks.length; i++) {
    assert(isArrayBufferView(chunks[i]));
    const bytes = viewBytes(chunks[i]);
    const length = TypedArrayPrototypeGetByteLength(bytes);
    ArrayPrototypePush(views, bytes);
    ArrayPrototypePush(lengths, length);
    total += length;
  }
  const data = new Uint8Array(total);
  for (let i = 0, offset = 0; i < views.length; offset += lengths[i], i++) {
    TypedArrayPrototypeSet(data, views[i], offset);
  }
  const pos = getOffset(position);
  if (argc > 3) {  // writeBuffers(fd, chunks, pos, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'write', null, null, UTF8, afterInteger);
    fs('writev', id, fd, data, lengths, pos);
    return wrap.returnValue;
  }
  // writeBuffers(fd, chunks, pos)
  const result = fs('writev', 0, fd, data, lengths, pos);
  if (isError(result)) throw syncError(result, 'write');
  return result;
}

// The bytes StringBytes::Write writes for a string in an encoding.
function stringBytes(value, encoding) {
  const size = sb.size(value, encoding);
  const bytes = new Uint8Array(size);
  const n = sb.write(bytes, 0, size, value, encoding);
  return n === size ? bytes : TypedArrayPrototypeSubarray(bytes, 0, n);
}

// WriteString: write(fd, string, position, encoding).
function writeString(fd, value, position, encoding, req, ctx) {
  const argc = arguments.length;
  assert(argc >= 4);
  fd = getValidatedFd(fd);
  const pos = getOffset(position);
  encoding = parseEncoding(encoding, UTF8);
  const data = stringBytes(`${value}`, encoding);
  const wrap = getReqWrap(req);
  if (wrap !== null) {  // write(fd, string, pos, enc, req)
    const id = beginRequest(wrap, 'write', null, null, UTF8, afterInteger);
    fs('write', id, fd, data, pos);
    return wrap.returnValue;
  }
  // write(fd, string, pos, enc, undefined, ctx)
  assert(argc === 6);
  return syncCallWithContext(ctx, 'write', fs('write', 0, fd, data, pos));
}

// WriteFileUtf8: data (a string's UTF-8, or a view's bytes) written to a
// path, opened with flags and mode, or to a file descriptor.
function writeFileUtf8(path, data, flags, mode) {
  assert(arguments.length === 4);
  // Ramune: V8 writes a lone surrogate's UTF-8 as U+FFFD's.
  const value = typeof data === 'string' ? StringPrototypeToWellFormed(data) : viewBytes(data);
  assert(isInt32(flags));
  assert(isInt32(mode));
  let target = path;
  if (!isInt32(path)) {
    target = bufferValue(path);
    checkOpenPermissions(target, flags);
  }
  const result = fs('writeFileUtf8', target, value, flags, mode);
  if (result === kErrorRecord) throw lastError();
}

function read(fd, buffer, offset, length, position, req) {
  const argc = arguments.length;
  assert(argc >= 5);
  fd = getValidatedFd(fd);
  const window = bufferWindow(buffer, offset, length, true);
  assert(isSafeJsInt(position) || typeof position === 'bigint');
  const pos = typeof position === 'bigint' ? Number(BigIntAsIntN(64, position)) : position;
  if (argc > 5) {  // read(fd, buffer, offset, len, pos, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'read', null, null, UTF8, afterRead);
    inFlight.get(id).extra = window;
    fs('read', id, fd, length, pos);
    return wrap.returnValue;
  }
  // read(fd, buffer, offset, len, pos)
  const result = fs('read', 0, fd, length, pos);
  if (typeof result === 'number') throw syncError(result, 'read');
  const n = TypedArrayPrototypeGetByteLength(result);
  if (n !== 0) TypedArrayPrototypeSet(window, result, 0);
  return n;
}

// ReadFileUtf8: the file at a path, opened with flags, or read from a file
// descriptor, as a string of its UTF-8. Its errors are open's, which name
// the path, and read's.
function readFileUtf8(path, flags) {
  assert(arguments.length >= 2);
  assert(isInt32(flags));
  let target = path;
  if (!isInt32(path)) {
    target = bufferValue(path);
    checkOpenPermissions(target, flags);
  }
  const result = fs('readFileUtf8', target, flags, ramune.stringMaxLength());
  if (result === kErrorRecord) throw lastError();
  if (typeof result === 'string') return result;
  return sb.encode(result, 0, TypedArrayPrototypeGetByteLength(result), UTF8);
}

// ReadBuffers: readv(fd, buffers, position).
function readBuffers(fd, buffers, position, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  fd = getValidatedFd(fd);
  assert(ArrayIsArray(buffers));
  const targets = [];
  const lengths = [];
  for (let i = 0; i < buffers.length; i++) {
    assert(isArrayBufferView(buffers[i]));
    const bytes = viewBytes(buffers[i]);
    ArrayPrototypePush(targets, bytes);
    ArrayPrototypePush(lengths, TypedArrayPrototypeGetByteLength(bytes));
  }
  const pos = getOffset(position);
  if (argc > 3) {  // readBuffers(fd, buffers, pos, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'read', null, null, UTF8, afterReadBuffers);
    inFlight.get(id).extra = targets;
    fs('readv', id, fd, lengths, pos);
    return wrap.returnValue;
  }
  // readBuffers(fd, buffers, pos)
  const result = fs('readv', 0, fd, lengths, pos);
  if (typeof result === 'number') throw syncError(result, 'read');
  return scatter(targets, result);
}

function chmod(path, mode, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  path = bufferValue(path);
  throwIfDenied(kWrite, path);
  assert(isInt32(mode));
  if (argc > 2) {  // chmod(path, mode, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, 'chmod', path, null, UTF8, afterNoArgs);
    fs('chmod', id, path, mode);
    return wrap.returnValue;
  }
  // chmod(path, mode)
  const result = fs('chmod', 0, path, mode);
  if (isError(result)) throw syncError(result, 'chmod', path);
}

function fchmod(fd, mode, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  fd = getValidatedFd(fd);
  assert(isInt32(mode));
  return fdRequest('fchmod', argc > 2, fd, req, mode);
}

// The uid and gid of chown, fchown and lchown: uv_uid_t and uv_gid_t, from
// the low 32 bits of a safe integer.
function ownerId(value) {
  assert(isSafeJsInt(value));
  return value >>> 0;
}

function chown(path, uid, gid, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  uid = ownerId(uid);
  gid = ownerId(gid);
  if (argc > 3) {  // chown(path, uid, gid, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kWrite, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'chown', path, null, UTF8, afterNoArgs);
    fs('chown', id, path, uid, gid);
    return wrap.returnValue;
  }
  // chown(path, uid, gid)
  throwIfDenied(kWrite, path);
  const result = fs('chown', 0, path, uid, gid);
  if (isError(result)) throw syncError(result, 'chown', path);
}

function fchown(fd, uid, gid, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  fd = getValidatedFd(fd);
  return fdRequest('fchown', argc > 3, fd, req, ownerId(uid), ownerId(gid));
}

function lchown(path, uid, gid, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  path = bufferValue(path);
  uid = ownerId(uid);
  gid = ownerId(gid);
  if (argc > 3) {  // lchown(path, uid, gid, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kWrite, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'lchown', path, null, UTF8, afterNoArgs);
    fs('lchown', id, path, uid, gid);
    return wrap.returnValue;
  }
  // lchown(path, uid, gid)
  throwIfDenied(kWrite, path);
  const result = fs('lchown', 0, path, uid, gid);
  if (isError(result)) throw syncError(result, 'lchown', path);
}

// UTimes and LUTimes: atime and mtime in seconds.
function pathTimes(syscall, argc, path, atime, mtime, req) {
  assert(argc >= 3);
  path = bufferValue(path);
  throwIfDenied(kWrite, path);
  assert(typeof atime === 'number');
  assert(typeof mtime === 'number');
  if (argc > 3) {
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    const id = beginRequest(wrap, syscall, path, null, UTF8, afterNoArgs);
    fs(syscall, id, path, atime, mtime);
    return wrap.returnValue;
  }
  const result = fs(syscall, 0, path, atime, mtime);
  if (isError(result)) throw syncError(result, syscall, path);
}

function utimes(path, atime, mtime, req) {
  return pathTimes('utime', arguments.length, path, atime, mtime, req);
}

function futimes(fd, atime, mtime, req) {
  const argc = arguments.length;
  assert(argc >= 3);
  fd = getValidatedFd(fd);
  assert(typeof atime === 'number');
  assert(typeof mtime === 'number');
  return fdRequest('futime', argc > 3, fd, req, atime, mtime);
}

function lutimes(path, atime, mtime, req) {
  return pathTimes('lutime', arguments.length, path, atime, mtime, req);
}

// The template of mkdtemp and mkstemp: the prefix and XXXXXX.
function templatePath(prefix) {
  if (typeof prefix === 'string') return `${prefix}XXXXXX`;
  const length = TypedArrayPrototypeGetByteLength(prefix);
  const bytes = new Uint8Array(length + 6);
  TypedArrayPrototypeSet(bytes, prefix, 0);
  for (let i = 0; i < 6; i++) bytes[length + i] = 0x58;
  return bytes;
}

// Mkdtemp. An asynchronous request's error names the template as
// mkdtemp(3) left it, which the natives give in their error record.
function mkdtemp(prefix, encoding, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  const template = templatePath(bufferValue(prefix));
  encoding = parseEncoding(encoding, UTF8);
  if (argc > 2) {  // mkdtemp(tmpl, encoding, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kWrite, template)) return wrap.returnValue;
    const id = beginRequest(wrap, 'mkdtemp', template, null, encoding, afterStringPath);
    fs('mkdtemp', id, template);
    return wrap.returnValue;
  }
  // mkdtemp(tmpl, encoding)
  throwIfDenied(kWrite, template);
  const result = fs('mkdtemp', 0, template);
  if (typeof result === 'number') throw syncError(result, 'mkdtemp', template);
  return encodeName(result, encoding);
}

const kMkstempFlags = O_RDWR | O_CREAT | O_EXCL;

// Mkstemp: [path, fd] for an FSReqCallback or a synchronous call, [path,
// FileHandle] for a promise.
function mkstemp(prefix, encoding, req) {
  const argc = arguments.length;
  assert(argc >= 2);
  const template = templatePath(bufferValue(prefix));
  encoding = parseEncoding(encoding, UTF8);
  if (argc > 2) {  // mkstemp(tmpl, encoding, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncCheckOpenPermissions(wrap, template, kMkstempFlags)) return wrap.returnValue;
    const id = beginRequest(wrap, 'mkstemp', template, null, encoding, afterMkstemp);
    inFlight.get(id).extra = req === kUsePromises;
    fs('mkstemp', id, template);
    return wrap.returnValue;
  }
  // mkstemp(tmpl, encoding)
  checkOpenPermissions(template, kMkstempFlags);
  const result = fs('mkstemp', 0, template);
  if (typeof result === 'number') throw syncError(result, 'mkstemp', template);
  let path;
  try {
    path = encodeName(result[0], encoding);
  } catch (error) {
    closeQuietly(result[1]);
    throw error;
  }
  return [path, result[1]];
}

// GetFormatOfExtensionlessFile: whether the file starts with the magic
// number of a WebAssembly module.
function getFormatOfExtensionlessFile(path) {
  assert(arguments.length === 1);
  assert(typeof path === 'string');
  path = bufferValue(path);
  throwIfDenied(kRead, path);
  const fd = fs('open', 0, path, O_RDONLY, 0);
  if (fd < 0) return EXTENSIONLESS_FORMAT_JAVASCRIPT;
  try {
    const bytes = fs('read', 0, fd, 4, 0);
    if (typeof bytes === 'number' || TypedArrayPrototypeGetByteLength(bytes) < 4) {
      return EXTENSIONLESS_FORMAT_JAVASCRIPT;
    }
    if (bytes[0] === 0x00 && bytes[1] === 0x61 && bytes[2] === 0x73 && bytes[3] === 0x6d) {
      return EXTENSIONLESS_FORMAT_WASM;
    }
    return EXTENSIONLESS_FORMAT_JAVASCRIPT;
  } finally {
    closeQuietly(fd);
  }
}

function cpSyncCheckPaths(src, dest, dereference, recursive) {
  assert(arguments.length === 4);
  src = bufferValue(src);
  throwIfDenied(kRead, src);
  dest = bufferValue(dest);
  throwIfDenied(kWrite, dest);
  const result = fs('cpSyncCheckPaths', src, dest, dereference === true, recursive === true);
  if (result === kErrorRecord) throw lastError();
}

function cpSyncOverrideFile(src, dest, mode, preserveTimestamps) {
  assert(arguments.length === 4);
  src = bufferValue(src);
  dest = bufferValue(dest);
  mode = getValidFileMode(mode, true);
  throwIfDenied(kRead, src);
  throwIfDenied(kWrite, dest);
  const result = fs('cpSyncOverrideFile', src, dest, mode, preserveTimestamps === true);
  if (result === kErrorRecord) throw lastError();
}

// CpSyncCopyDir: lib checks src and dest with cpSyncCheckPaths first, and the
// copy checks each entry that it reads or writes through a link.
function cpSyncCopyDir(src, dest, force, dereference, errorOnExist, verbatimSymlinks, preserveTimestamps) {
  assert(arguments.length === 7);
  const result = fs('cpSyncCopyDir', bufferValue(src), bufferValue(dest), force === true, dereference === true,
                    errorOnExist === true, verbatimSymlinks === true, preserveTimestamps === true);
  if (result === kErrorRecord) throw lastError();
}

// ---------------------------------------------------------------------------
// The jobs: ReadFileJob, WriteFileJob and CpDirJob, whose work runs on the
// thread pool as one request and whose ondone gets the result.

const jobStates = new SafeWeakMap();

function jobState(job) {
  const state = jobStates.get(job);
  assert(state !== undefined, 'job method called on an incompatible receiver');
  return state;
}

// MakeCallback(ondone).
function callOndone(job, args) {
  ReflectApply(job.ondone, job, args);
}

// ScheduleWork: the job's work as a request, which completes with after.
function scheduleJob(job, op, args, after) {
  const id = nextRequestId();
  const request = new Request(null, op, null, null, UTF8, after);
  request.extra = job;
  inFlight.set(id, request);
  ReflectApply(fs, undefined, [op, id, ...args]);
}

class ReadFileJob {
  constructor(path, flags, limit, trackFd) {
    assert(arguments.length >= 3);
    path = bufferValue(path);
    assert(isInt32(flags));
    assert(typeof limit === 'number');
    jobStates.set(this, {
      path,
      flags,
      limit: limit < 0 ? 0 : limit,
      trackFd: arguments.length > 3 && trackFd === true,
      scheduled: false,
    });
  }

  // Run: the error the asynchronous open() would have delivered for an
  // access the permissions refuse (OpenPermissionError) is returned, and the
  // job never runs; otherwise undefined.
  run(path) {
    const state = jobState(this);
    assert(!state.scheduled);
    path = bufferValue(path);
    const error = openPermissionError(path, state.flags);
    if (error !== undefined) return error;
    state.scheduled = true;
    scheduleJob(this, 'readFileJob', [state.path, state.flags, state.limit], afterReadFileJob);
  }
}

// AfterThreadPoolWork: ondone(err, buffer, fd, size, closeErr). The result
// is the file's bytes, with close's error code as the record, or [fd, size]
// for a file to read from JavaScript (larger than the limit, or not a
// regular file); every error names the job's path.
function afterReadFileJob(request, result, record) {
  const job = request.extra;
  const argv = [null, undefined, -1, undefined, undefined];
  if (typeof result === 'number') {
    argv[0] = uvException(result, record, null, jobState(job).path);
  } else if (ArrayIsArray(result)) {
    argv[2] = result[0];
    argv[3] = result[1];
  } else {
    argv[1] = new FastBuffer(TypedArrayPrototypeGetBuffer(result), TypedArrayPrototypeGetByteOffset(result),
                             TypedArrayPrototypeGetByteLength(result));
    if (record !== 0) argv[4] = uvException(record, 'close');
  }
  callOndone(job, argv);
}

class WriteFileJob {
  constructor(path, flags, mode, data) {
    assert(arguments.length >= 4);
    path = bufferValue(path);
    assert(isInt32(flags));
    assert(isInt32(mode));
    assert(isArrayBufferView(data));
    jobStates.set(this, { path, flags, mode, data, scheduled: false });
  }

  run(path) {
    const state = jobState(this);
    assert(!state.scheduled);
    path = bufferValue(path);
    const error = openPermissionError(path, state.flags);
    if (error !== undefined) return error;
    state.scheduled = true;
    const data = viewBytes(state.data);
    state.data = null;
    scheduleJob(this, 'writeFileJob', [state.path, state.flags, state.mode, data], afterWriteFileJob);
  }
}

// ondone(err): an error of the open names the job's path, one of a write or
// of the close names none. The result is the error code, the record its
// syscall.
function afterWriteFileJob(request, result, record) {
  const job = request.extra;
  let error = null;
  if (result < 0) {
    error = uvException(result, record, null, record === 'open' ? jobState(job).path : null);
  }
  callOndone(job, [error]);
}

class CpDirJob {
  constructor(src, dest, force, dereference, errorOnExist, verbatimSymlinks, preserveTimestamps, mode) {
    assert(arguments.length === 8);
    assert(isInt32(mode));
    jobStates.set(this, {
      args: [bufferValue(src), bufferValue(dest), force === true, dereference === true, errorOnExist === true,
             verbatimSymlinks === true, preserveTimestamps === true, mode],
      scheduled: false,
    });
  }

  // Ramune: node_file.cc's CpDirJob has no permission check, as fs.cp takes
  // this path only without the permission model. The runtime refuses a copy
  // whose source it may not read or whose destination it may not write,
  // through ondone as the copy's own errors; the copy checks its entries.
  run() {
    const state = jobState(this);
    assert(!state.scheduled);
    state.scheduled = true;
    const error = deniedError(kRead, state.args[0]) ?? deniedError(kWrite, state.args[1]);
    if (error !== undefined) {
      queueTask(() => callOndone(this, [error, undefined, undefined]));
      return;
    }
    scheduleJob(this, 'cpDirJob', state.args, afterCpDirJob);
  }
}

// ondone(err, specialFile, specialFilePath): sockets, FIFOs and unknown
// entries come back as their kind and the destination's path.
function afterCpDirJob(request, result, record) {
  const argv = [null, undefined, undefined];
  if (result === kErrorRecord) {
    const kind = record[0];
    if (kind === 'socket' || kind === 'fifo' || kind === 'unknown') {
      argv[1] = kind;
      argv[2] = pathString(record[4]);
    } else {
      argv[0] = recordError(record);
    }
  }
  callOndone(request.extra, argv);
}

// ---------------------------------------------------------------------------
// FileHandle: a file descriptor that closes when collected, which is an
// error (FileHandle::Close).

const fileHandleStates = new SafeWeakMap();

function fileHandleState(handle) {
  const state = fileHandleStates.get(handle);
  assert(state !== undefined, 'FileHandle method called on an incompatible receiver');
  return state;
}

const fileHandleRegistry = new FinalizationRegistry(closeOnCollection);

// FileHandle::Close from the destructor: the file closes, and an error
// follows in an immediate.
function closeOnCollection(state) {
  if (state.closed || state.closing) return;
  const fd = state.fd;
  const ret = fs('close', 0, fd);
  afterFileHandleClose(state);
  const filename = state.name === '' ? '<unknown path>' : state.name;
  queueTask(() => {
    if (isError(ret)) {
      throw uvException(ret, 'close', `Closing file descriptor ${fd} on garbage collection failed (${filename})`);
    }
    throw cxxError(Error, 'ERR_INVALID_STATE',
                   'A FileHandle object was closed during garbage collection. ' +
                   'This used to be allowed with a deprecation warning but is now ' +
                   'considered an error. Please close FileHandle objects explicitly. ' +
                   `File descriptor: ${fd} (${filename})`);
  });
}

// FileHandle::AfterClose.
function afterFileHandleClose(state) {
  state.closing = false;
  state.closed = true;
  state.fd = -1;
}

class FileHandle {
  // new FileHandle(fd[, offset[, length]]): offset and length bound what
  // FileHandle's StreamBase reads, which only http2's respondWithFD uses;
  // this binding's FileHandle has no StreamBase.
  constructor(fd, offset, length) {
    assert(isInt32(fd));
    const state = {
      fd,
      name: '',
      closing: false,
      closed: false,
      closePromise: undefined,
    };
    fileHandleStates.set(this, state);
    FinalizationRegistryPrototypeRegister(fileHandleRegistry, this, state, state);
  }

  // StreamBase's fd accessor: GetFD.
  get fd() {
    return fileHandleState(this).fd;
  }

  // FileHandle::ClosePromise.
  close() {
    const state = fileHandleState(this);
    if (state.closePromise !== undefined) return state.closePromise;
    assert(!state.closed);
    assert(!state.closing);
    const wrap = getReqWrap(kUsePromises);
    state.closing = true;
    state.closePromise = wrap.promise;
    const id = beginRequest(wrap, 'close', null, null, UTF8, (request, result) => {
      afterFileHandleClose(state);
      FinalizationRegistryPrototypeUnregister(fileHandleRegistry, state);
      if (isError(result)) rejectReq(wrap, uvException(result, 'close'));
      else resolveReq(wrap, undefined);
    });
    fs('close', id, state.fd);
    return state.closePromise;
  }

  closeSync() {
    const state = fileHandleState(this);
    if (state.closed || state.closing) return;
    const ret = fs('close', 0, state.fd);
    afterFileHandleClose(state);
    FinalizationRegistryPrototypeUnregister(fileHandleRegistry, state);
    if (isError(ret)) throw uvException(ret, 'close');
  }

  // AsyncWrap::GetAsyncId: the async id of the handle's resource, which
  // fs/promises gives the FileHandle's own requests' async hooks. The
  // runtime has no async hooks; every handle has the id 0.
  getAsyncId() {
    fileHandleState(this);
    return 0;
  }

  // FileHandle::ReleaseFD: the handle no longer owns its file descriptor.
  releaseFD() {
    const state = fileHandleState(this);
    afterFileHandleClose(state);
    FinalizationRegistryPrototypeUnregister(fileHandleRegistry, state);
  }
}

// FileHandle::New for a file the binding opened: original_name is the path
// it opened, for the error of a collection.
function newFileHandle(fd, path) {
  const handle = new FileHandle(fd);
  if (path !== undefined && path !== null) fileHandleState(handle).name = pathString(path);
  return handle;
}

// ---------------------------------------------------------------------------
// StatWatcher: a HandleWrap over uv_fs_poll (deps/uv/src/fs-poll.c), whose
// work runs here as libuv runs it on the event loop: a stat request, then a
// timer to the interval's next multiple, then the next stat.
// onchange(status, statValues) gets the current stat at the start of the
// global array and the previous one after it. The handle keeps the event
// loop alive while it is active and referenced, as an active uv_fs_poll_t
// does: its timer does then (libuv's own timer is unreferenced), and a stat
// in flight is a request, which keeps the loop alive as libuv's requests do.

const statWatcherStates = new SafeWeakMap();
const kZeroStat = new Uint8Array(kNativeStatsFields * 8);

// HandleWrap's states.
const kInitialized = 0;
const kClosing = 1;
const kClosed = 2;

function statWatcherState(watcher) {
  const state = statWatcherStates.get(watcher);
  assert(state !== undefined, 'StatWatcher method called on an incompatible receiver');
  return state;
}

// uv_now: the event loop's clock, in whole milliseconds.
function loopNow() {
  return MathFloor(loopTimers.now());
}

class StatWatcher {
  constructor(useBigint) {
    statWatcherStates.set(this, {
      useBigint: useBigint === true,
      handleState: kInitialized,
      // uv_fs_poll_t: active, referenced, and its poll_ctx.
      active: false,
      refed: true,
      path: null,
      interval: 1,
      startTime: 0,
      busyPolling: 0,
      statbuf: kZeroStat,
      timer: 0,
      onclose: undefined,
    });
  }

  // StatWatcher::Start and uv_fs_poll_start: the first stat starts at once.
  start(path, interval) {
    assert(arguments.length === 2);
    const state = statWatcherState(this);
    assert(!state.active);
    // Utf8Value: the string of the path, its lone surrogates replaced.
    path = StringPrototypeToWellFormed(`${path}`);
    throwIfDenied(kRead, path);
    assert(isUint32(interval));
    state.path = path;
    state.interval = interval === 0 ? 1 : interval;
    state.startTime = loopNow();
    state.busyPolling = 0;
    state.statbuf = kZeroStat;
    state.active = true;
    pollStat(this, state);
  }

  // HandleWrap::Close: uv_close stops the poll, and the close callback, if
  // any, runs after it as uv_close's does.
  close(callback) {
    const state = statWatcherState(this);
    if (state.handleState !== kInitialized) return;
    state.handleState = kClosing;
    stopPolling(state);
    if (typeof callback === 'function') state.onclose = callback;
    queueClose(() => {
      state.handleState = kClosed;
      const onclose = state.onclose;
      state.onclose = undefined;
      if (onclose !== undefined) ReflectApply(onclose, this, []);
    });
  }

  ref() {
    const state = statWatcherState(this);
    if (state.handleState === kClosed) return;
    state.refed = true;
    if (state.timer !== 0) loopTimers.setKeepAlive(state.timer, true);
  }

  unref() {
    const state = statWatcherState(this);
    if (state.handleState === kClosed) return;
    state.refed = false;
    if (state.timer !== 0) loopTimers.setKeepAlive(state.timer, false);
  }

  hasRef() {
    const state = statWatcherState(this);
    return state.handleState !== kClosed && state.refed;
  }

  // AsyncWrap::GetAsyncId. Ramune has no async hooks.
  getAsyncId() {
    statWatcherState(this);
    return 0;
  }
}

// uv_fs_poll_stop: the timer stops; a stat in flight finds the handle
// inactive when it completes.
function stopPolling(state) {
  state.active = false;
  if (state.timer !== 0) {
    loopTimers.cancel(state.timer);
    state.timer = 0;
  }
}

function pollStat(watcher, state) {
  const id = nextRequestId();
  const request = new Request(null, 'stat', null, null, UTF8, afterPoll);
  request.extra = watcher;
  inFlight.set(id, request);
  fs('stat', id, state.path, true);
}

// poll_cb: a change or a new error reaches onchange, then the next stat
// starts on the interval's next multiple (timer_cb).
function afterPoll(request, result) {
  const watcher = request.extra;
  const state = statWatcherStates.get(watcher);
  if (!state.active || state.handleState !== kInitialized) return;
  if (typeof result === 'number') {
    if (state.busyPolling !== result) {
      callStatWatcher(watcher, state, result, state.statbuf, kZeroStat);
      state.busyPolling = result;
    }
  } else {
    if (state.busyPolling !== 0 && (state.busyPolling < 0 || !statbufEq(state.statbuf, result))) {
      callStatWatcher(watcher, state, 0, state.statbuf, result);
    }
    state.statbuf = result;
    state.busyPolling = 1;
  }
  if (!state.active || state.handleState !== kInitialized) return;
  const interval = state.interval - (loopNow() - state.startTime) % state.interval;
  state.timer = loopTimers.schedule(() => {
    state.timer = 0;
    state.startTime = loopNow();
    pollStat(watcher, state);
  }, interval, state.refed);
}

// statbuf_eq: the 64-bit values of both stats, st_flags and st_gen included.
function statbufEq(a, b) {
  const x = new BigInt64Array(TypedArrayPrototypeGetBuffer(a), TypedArrayPrototypeGetByteOffset(a), kNativeStatsFields);
  const y = new BigInt64Array(TypedArrayPrototypeGetBuffer(b), TypedArrayPrototypeGetByteOffset(b), kNativeStatsFields);
  // uv_stat_t's fields statbuf_eq compares: mode, uid, gid, ino, size, dev,
  // the c, m and birth times, flags and gen (not nlink, rdev, blksize,
  // blocks, atime).
  const compared = [1, 3, 4, 7, 8, 0, 14, 15, 12, 13, 16, 17, 18, 19];
  for (let i = 0; i < compared.length; i++) {
    if (x[compared[i]] !== y[compared[i]]) return false;
  }
  return true;
}

// StatWatcher::Callback: curr then prev into the global stats array.
function callStatWatcher(watcher, state, status, prev, curr) {
  const fields = state.useBigint ? bigintStatValues : statValues;
  statBitsInto(fields, curr, state.useBigint, 0);
  statBitsInto(fields, prev, state.useBigint, kFsStatsFieldsNumber);
  ReflectApply(watcher.onchange, watcher, [status, fields]);
}

// A stat's 64-bit fields into a stats array: as they are into a
// BigInt64Array, as FillStatsArray converts them into a Float64Array (the
// unsigned fields, then the signed times).
function statBitsInto(fields, bits, useBigint, offset) {
  const signed = new BigInt64Array(TypedArrayPrototypeGetBuffer(bits), TypedArrayPrototypeGetByteOffset(bits),
                                   kFsStatsFieldsNumber);
  if (useBigint) {
    TypedArrayPrototypeSet(fields, signed, offset);
    return;
  }
  const unsigned = new BigUint64Array(TypedArrayPrototypeGetBuffer(bits), TypedArrayPrototypeGetByteOffset(bits),
                                      kFsStatsFieldsNumber);
  for (let i = 0; i < kFsStatsFieldsNumber; i++) {
    fields[offset + i] = i < 10 ? Number(unsigned[i]) : Number(signed[i]);
  }
}

module.exports = {
  access,
  close,
  existsSync,
  open,
  openFileHandle,
  read,
  readFileUtf8,
  readBuffers,
  fdatasync,
  fsync,
  rename,
  ftruncate,
  rmdir,
  rmSync,
  mkdir,
  readdir,
  readdirRecursive,
  internalModuleStat,
  stat,
  lstat,
  fstat,
  statfs,
  link,
  symlink,
  readlink,
  unlink,
  writeBuffer,
  writeBuffers,
  writeString,
  writeFileUtf8,
  realpath,
  copyFile,
  chmod,
  fchmod,
  chown,
  fchown,
  lchown,
  utimes,
  futimes,
  lutimes,
  mkdtemp,
  mkstemp,
  cpSyncCheckPaths,
  cpSyncOverrideFile,
  cpSyncCopyDir,
  CpDirJob,
  StatWatcher,
  getFormatOfExtensionlessFile,
  kFsStatsFieldsNumber,
  ReadFileJob,
  WriteFileJob,
  FSReqCallback,
  FileHandle,
  kUsePromises,
  statValues,
  bigintStatValues,
  statFsValues,
  bigintStatFsValues,
};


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
// The request machinery of Ramune's ports of Node.js v26.14.0's
// src/node_file.cc and src/node_dir.cc (nodebinding/fs.js and fs_dir.js):
// what src/node_file-inl.h and node_file.h give them (FSReqBase,
// FSReqCallback, FSReqPromise, GetReqWrap, FSReqAfterScope and the After*
// callbacks, the stats arrays of BindingData), with src/util.cc's
// GetValidatedFd and GetValidFileMode and src/api/exceptions.cc's
// UVException and ErrnoException, and the runtime's permission checks,
// which stand where node_file.cc checks the permission model's. See
// nodebinding/fs.js for how requests reach the natives.
'use strict';

const {
  BigInt64Array,
  Error,
  Float64Array,
  MathMin,
  NumberIsNaN,
  NumberIsSafeInteger,
  Promise,
  StringPrototypeIsWellFormed,
  StringPrototypeToWellFormed,
  RangeError,
  ReflectApply,
  SafeMap,
  SafeWeakMap,
  Symbol,
  TypeError,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeSet,
  TypedArrayPrototypeSubarray,
  Uint8Array,
} = primordials;

const assert = require('internal/assert');
const { FastBuffer } = require('internal/buffer');
const { isArrayBufferView } = require('internal/util/types');
const { determineSpecificType } = require('internal/errors');
const sb = require('binding:string_bytes');
const { UTF8, BUFFER, viewBytes } = sb;
const uv = internalBinding('uv');
const { os: { errno: errnoConstants }, fs: fsConstants } = internalBinding('constants');
const ramune = internalBinding('ramune');
const fs = ramune.fs;
const queueTask = ramune.queueTask;

// fs_node.go's errorRecord: the error of the request is a record.
const kErrorRecord = -2147483648;

const UV_ENOENT = uv.UV_ENOENT;
const UV_ENOTDIR = uv.UV_ENOTDIR;

// FsStatsOffset and FsStatFsOffset (node_file.h). The natives give 20 values
// for a stat: the 18 of FsStatsOffset, then st_flags and st_gen, which only
// fs-poll's statbuf_eq reads.
const kFsStatsFieldsNumber = 18;
const kFsStatsBufferLength = kFsStatsFieldsNumber * 2;
const kNativeStatsFields = 20;
const kFsStatFsFieldsNumber = 8;

const {
  F_OK = 0,
  X_OK = 1,
  W_OK = 2,
  R_OK = 4,
  COPYFILE_EXCL = 1,
  COPYFILE_FICLONE = 2,
  COPYFILE_FICLONE_FORCE = 4,
} = fsConstants;

// kMaximumAccessMode ... kMaximumCopyMode (src/util.cc).
const kMaximumAccessMode = F_OK | W_OK | R_OK | X_OK;
const kMinimumAccessMode = MathMin(F_OK, W_OK, R_OK, X_OK);
const kDefaultCopyMode = 0;
const kMinimumCopyMode = MathMin(kDefaultCopyMode, COPYFILE_EXCL, COPYFILE_FICLONE, COPYFILE_FICLONE_FORCE);
const kMaximumCopyMode = COPYFILE_EXCL | COPYFILE_FICLONE | COPYFILE_FICLONE_FORCE;

// ---------------------------------------------------------------------------
// Errors.

// The errors node_errors.h throws from C++: a native error with a code, whose
// message has no [code] in it.
function cxxError(Ctor, code, message) {
  const err = new Ctor(message);
  err.code = code;
  return err;
}

// A path in an error: the string of node_file.cc's StringFromPath, which is
// the path's UTF-8, invalid sequences replaced.
function pathString(path) {
  if (path === null || path === undefined) return null;
  if (typeof path === 'string') return path;
  return sb.encode(path, 0, TypedArrayPrototypeGetByteLength(path), UTF8);
}

// UVException (src/api/exceptions.cc).
function uvException(errorno, syscall, msg, path, dest) {
  if (!msg) msg = uv.getErrorMessage(errorno);
  const code = uv.errname(errorno);
  let message = `${code}: ${msg}, ${syscall}`;
  path = pathString(path);
  dest = pathString(dest);
  if (path !== null) message += ` '${path}'`;
  if (dest !== null) message += ` -> '${dest}'`;
  const e = new Error(message);
  e.errno = errorno;
  e.code = code;
  e.syscall = syscall;
  if (path !== null) e.path = path;
  if (dest !== null) e.dest = dest;
  return e;
}

// errors::errno_string (src/node_errors.cc): the name of a positive errno.
let errnoNames;
function errnoString(errorno) {
  if (errnoNames === undefined) {
    errnoNames = new SafeMap();
    for (const name in errnoConstants) {
      if (!errnoNames.has(errnoConstants[name])) errnoNames.set(errnoConstants[name], name);
    }
  }
  const name = errnoNames.get(errorno);
  return name === undefined ? '' : name;
}

// ErrnoException (src/api/exceptions.cc). The natives give the message,
// which is strerror(errorno) where node_file.cc passes none.
function errnoException(errorno, syscall, msg, path) {
  const code = errnoString(errorno);
  let message = `${code}, ${msg}`;
  path = pathString(path);
  if (path !== null) message += ` '${path}'`;
  const e = new Error(message);
  e.errno = errorno;
  e.code = code;
  if (path !== null) e.path = path;
  if (syscall) e.syscall = syscall;
  return e;
}

// The error of the runtime's permission checks: ERR_ACCESS_DENIED, as
// permission::CreateAccessDeniedError builds it, with the runtime's message,
// which names the access refused and how to grant it.
function accessDenied(message, permission, resource) {
  const e = new Error(message);
  e.code = 'ERR_ACCESS_DENIED';
  e.permission = permission;
  e.resource = pathString(resource);
  return e;
}

const errorConstructors = { __proto__: null, Error, TypeError, RangeError };

// The error an error record describes. A record is an array: kind ('uv'
// for a UVException, 'errno' for an ErrnoException, 'node' for an error of
// node_errors.h, 'denied' for a refusal of the runtime's permissions, whose
// permission stands for Node's error code), code, syscall, message, path, dest, Node's error code and
// the error's constructor. path and dest are null when the error names none,
// else a string or, when it is not UTF-8, the bytes.
function recordError(record) {
  const { 0: kind, 1: code, 2: syscall, 3: message, 4: path, 5: dest, 6: nodeCode, 7: type } = record;
  switch (kind) {
    case 'uv':
      return uvException(code, syscall, message, path, dest);
    case 'errno':
      return errnoException(code, syscall, message, path);
    case 'node':
      return cxxError(errorConstructors[type] || Error, nodeCode, message);
    case 'denied':
      return accessDenied(message, nodeCode, path);
  }
  assert(false, `unknown error record ${kind}`);
}

// The error record of the synchronous request that just returned
// kErrorRecord.
function lastError() {
  return recordError(fs('error'));
}

// GetValidatedFd (src/util.cc).
function getValidatedFd(input) {
  if (typeof input !== 'number') {
    throw cxxError(TypeError, 'ERR_INVALID_ARG_TYPE',
                   `The "fd" argument must be of type number. Received ${determineSpecificType(input)}`);
  }
  const outOfRange = input < 0 || input > 2147483647;
  if (outOfRange || !NumberIsSafeInteger(input)) {
    if (outOfRange && input !== Infinity && input !== -Infinity) {
      throw cxxError(RangeError, 'ERR_OUT_OF_RANGE',
                     `The value of "fd" is out of range. It must be >= 0 && <= 2147483647. Received ${input}`);
    }
    throw cxxError(RangeError, 'ERR_OUT_OF_RANGE',
                   `The value of "fd" is out of range. It must be an integer. Received ${input}`);
  }
  return input;
}

// GetValidFileMode (src/util.cc); copy is UV_FS_COPYFILE, else UV_FS_ACCESS.
function getValidFileMode(input, copy) {
  if (typeof input === 'number') {
    if (NumberIsNaN(input) || input === Infinity || input === -Infinity) {
      throw cxxError(RangeError, 'ERR_OUT_OF_RANGE', 'mode is out of range');
    }
  } else if (input !== null && input !== undefined) {
    throw cxxError(TypeError, 'ERR_INVALID_ARG_TYPE', 'mode must be int32 or null/undefined');
  }
  let min = kMinimumAccessMode;
  let max = kMaximumAccessMode;
  let def = F_OK;
  if (copy) {
    min = kMinimumCopyMode;
    max = kMaximumCopyMode;
    def = input === null || input === undefined ? kDefaultCopyMode : input | 0;
  }
  if (input === null || input === undefined) return def;
  const mode = input | 0;
  if (mode < min || mode > max) {
    throw cxxError(RangeError, 'ERR_OUT_OF_RANGE', `mode is out of range: >= ${min} && <= ${max}`);
  }
  return mode;
}

function isInt32(value) {
  return typeof value === 'number' && (value | 0) === value && !(value === 0 && 1 / value < 0);
}

function isUint32(value) {
  return typeof value === 'number' && value >>> 0 === value && !(value === 0 && 1 / value < 0);
}

function isSafeJsInt(value) {
  return typeof value === 'number' && NumberIsSafeInteger(value) && !(value === 0 && 1 / value < 0);
}

// GetOffset: a position, or -1 (the current position) for anything else.
function getOffset(value) {
  return isSafeJsInt(value) ? value : -1;
}

// BufferValue: a path is a string, which the natives take as its UTF-8
// (V8's, which writes a lone surrogate as U+FFFD), or the bytes of an
// ArrayBufferView. Anything else fails CHECK_NOT_NULL.
function bufferValue(value) {
  if (typeof value === 'string') {
    return StringPrototypeIsWellFormed(value) ? value : StringPrototypeToWellFormed(value);
  }
  assert(isArrayBufferView(value), 'path must be a string or a buffer');
  return viewBytes(value);
}

// The bytes a request reads into or writes from: Buffer::Data and
// Buffer::Length of an ArrayBufferView.
function bufferBytes(value) {
  assert(isArrayBufferView(value), 'buffer must be an ArrayBufferView');
  return viewBytes(value);
}

// StringBytes::Encode of a name the natives give: a string when its bytes are
// valid UTF-8, else the bytes.
function encodeName(name, encoding) {
  if (encoding === UTF8) {
    if (typeof name === 'string') return name;
    return sb.encode(name, 0, TypedArrayPrototypeGetByteLength(name), UTF8);
  }
  let bytes = name;
  if (typeof name === 'string') {
    const size = sb.size(name, UTF8);
    bytes = new Uint8Array(size);
    sb.write(bytes, 0, size, name, UTF8);
  }
  const length = TypedArrayPrototypeGetByteLength(bytes);
  if (encoding === BUFFER) {
    return new FastBuffer(TypedArrayPrototypeGetBuffer(bytes), TypedArrayPrototypeGetByteOffset(bytes), length);
  }
  return sb.encode(bytes, 0, length, encoding);
}

// ---------------------------------------------------------------------------
// The runtime's permission checks, where node_file.cc checks the permission
// model's (THROW_IF_INSUFFICIENT_PERMISSIONS,
// ASYNC_THROW_IF_INSUFFICIENT_PERMISSIONS and CheckOpenPermissions). The
// runtime's permissions restrict which paths a script may read and write;
// fs('checkPermission', scope, path) returns '' when the access is granted,
// else the runtime's message. A scope the runtime does not restrict is not
// checked. Ramune: Node's lib checks some accesses in JavaScript, and only
// with the permission model on (lstat, a recursive readdir, cp's job, the
// open of readFile's and writeFile's jobs); the runtime checks those here,
// with the binding's other checks, and internal/process/permission's
// isEnabled() stays false, so that lib keeps the requests on file
// descriptors, which the runtime's permissions do not restrict.

const kRead = 'read';
const kWrite = 'write';
const { 0: restrictsRead, 1: restrictsWrite } = fs('permissions');

// permission::CreateAccessDeniedError, with the runtime's message. Ramune:
// when link is given, path is the target of that symbolic link, which is
// checked as the file system resolves it, below the link's directory.
function deniedError(scope, path, link) {
  if (scope === kRead ? !restrictsRead : !restrictsWrite) return undefined;
  const message = link === undefined ?
    fs('checkPermission', scope, path) : fs('checkPermission', scope, path, link);
  if (message === '') return undefined;
  return accessDenied(message, scope === kRead ? 'FileSystemRead' : 'FileSystemWrite', path);
}

// THROW_IF_INSUFFICIENT_PERMISSIONS.
function throwIfDenied(scope, path, link) {
  const error = deniedError(scope, path, link);
  if (error !== undefined) throw error;
}

// ASYNC_THROW_IF_INSUFFICIENT_PERMISSIONS: whether the request was refused,
// which rejects it now (Permission::AsyncThrowAccessDenied).
function asyncThrowIfDenied(wrap, scope, path) {
  const error = deniedError(scope, path);
  if (error === undefined) return false;
  rejectReq(wrap, error);
  return true;
}

const {
  O_RDONLY = 0,
  O_WRONLY = 1,
  O_RDWR = 2,
  O_APPEND = 0,
  O_CREAT = 0,
  O_TRUNC = 0,
} = fsConstants;
// UV_FS_O_TEMPORARY, which only Windows has.
const UV_FS_O_TEMPORARY = 0;

// The checks of CheckOpenPermissions, AsyncCheckOpenPermissions and
// ReadFileJob::OpenPermissionError: the error of the first that refuses.
function openPermissionError(path, flags) {
  // These flags capture the intention of the open() call.
  const rwflags = flags & (O_RDONLY | O_WRONLY | O_RDWR);
  // These flags have write-like side effects even with O_RDONLY.
  const writeAsSideEffect = flags & (O_APPEND | O_CREAT | O_TRUNC | UV_FS_O_TEMPORARY);
  if (rwflags !== O_WRONLY) {
    const error = deniedError(kRead, path);
    if (error !== undefined) return error;
  }
  if (rwflags !== O_RDONLY || writeAsSideEffect !== 0) {
    const error = deniedError(kWrite, path);
    if (error !== undefined) return error;
  }
}

// CheckOpenPermissions.
function checkOpenPermissions(path, flags) {
  const error = openPermissionError(path, flags);
  if (error !== undefined) throw error;
}

// AsyncCheckOpenPermissions: whether the request was refused.
function asyncCheckOpenPermissions(wrap, path, flags) {
  const error = openPermissionError(path, flags);
  if (error === undefined) return false;
  rejectReq(wrap, error);
  return true;
}

// ---------------------------------------------------------------------------
// The stats arrays of BindingData, which hold the last stat a synchronous
// request or an FSReqCallback returned, twice the fields for StatWatcher.

const statValues = new Float64Array(kFsStatsBufferLength);
const bigintStatValues = new BigInt64Array(kFsStatsBufferLength);
const statFsValues = new Float64Array(kFsStatFsFieldsNumber);
const bigintStatFsValues = new BigInt64Array(kFsStatFsFieldsNumber);

// The values of a stat result: the natives give float64 values (FillStatsArray
// into a Float64Array: the unsigned fields as doubles, the times as signed)
// or, for a BigInt64Array, the fields' 64 bits.
function statView(result, useBigint, fields) {
  const buffer = TypedArrayPrototypeGetBuffer(result);
  const offset = TypedArrayPrototypeGetByteOffset(result);
  return useBigint ? new BigInt64Array(buffer, offset, fields) : new Float64Array(buffer, offset, fields);
}

// FillStatsArray: the 18 fields of a stat into fields at offset.
function fillStatsArray(fields, result, useBigint, offset) {
  const view = statView(result, useBigint, kNativeStatsFields);
  TypedArrayPrototypeSet(fields, TypedArrayPrototypeSubarray(view, 0, kFsStatsFieldsNumber), offset);
}

// FillGlobalStatsArray.
function fillGlobalStatsArray(result, useBigint, second) {
  const fields = useBigint ? bigintStatValues : statValues;
  fillStatsArray(fields, result, useBigint, second ? kFsStatsFieldsNumber : 0);
  return fields;
}

// FillGlobalStatFsArray.
function fillGlobalStatFsArray(result, useBigint) {
  const fields = useBigint ? bigintStatFsValues : statFsValues;
  TypedArrayPrototypeSet(fields, statView(result, useBigint, kFsStatFsFieldsNumber), 0);
  return fields;
}

// ---------------------------------------------------------------------------
// Requests: FSReqCallback, FSReqPromise and GetReqWrap.

// The state of an FSReqCallback: whether its stats are BigInts, and the id
// of the request it carries, which cancel() cancels.
const reqCallbackStates = new SafeWeakMap();

class FSReqCallback {
  constructor(useBigint) {
    reqCallbackStates.set(this, { useBigint: useBigint === true, id: 0 });
  }

  // CancelFSReq: uv_cancel, which cancels a request still waiting for a
  // thread; it then completes with UV_ECANCELED.
  cancel() {
    const state = reqCallbackStates.get(this);
    assert(state !== undefined, 'cancel on an incompatible receiver');
    if (state.id !== 0) fs('cancel', state.id);
  }
}

const kUsePromises = Symbol('fs_use_promises_symbol');

// A request's FSReqBase: how it completes. object is the FSReqCallback whose
// oncomplete gets the result, or null for an FSReqPromise, whose promise
// settles.
class ReqWrap {
  constructor(object, useBigint) {
    this.object = object;
    this.useBigint = useBigint;
    this.promise = undefined;
    this.resolveFn = undefined;
    this.rejectFn = undefined;
    // FSReqBase's own state: with_file_types and is_plain_open.
    this.withFileTypes = false;
    this.isPlainOpen = false;
  }

  // SetReturnValue: an FSReqPromise's promise, nothing for an FSReqCallback.
  get returnValue() {
    return this.promise;
  }
}

// MakeCallback(oncomplete).
function callOncomplete(object, args) {
  ReflectApply(object.oncomplete, object, args);
}

// FSReqBase::Resolve.
function resolveReq(wrap, value) {
  if (wrap.object !== null) {
    callOncomplete(wrap.object, value === undefined ? [null] : [null, value]);
    return;
  }
  wrap.resolveFn(value);
}

// FSReqBase::Reject.
function rejectReq(wrap, error) {
  if (wrap.object !== null) {
    callOncomplete(wrap.object, [error]);
    return;
  }
  wrap.rejectFn(error);
}

// FSReqBase::ResolveStat: an FSReqCallback gets the global stats array, an
// FSReqPromise an array of its own.
function resolveStat(wrap, result) {
  if (wrap.object !== null) {
    resolveReq(wrap, fillGlobalStatsArray(result, wrap.useBigint, false));
    return;
  }
  const fields = wrap.useBigint ? new BigInt64Array(kFsStatsFieldsNumber) : new Float64Array(kFsStatsFieldsNumber);
  fillStatsArray(fields, result, wrap.useBigint, 0);
  resolveReq(wrap, fields);
}

// FSReqBase::ResolveStatFs.
function resolveStatFs(wrap, result) {
  if (wrap.object !== null) {
    resolveReq(wrap, fillGlobalStatFsArray(result, wrap.useBigint));
    return;
  }
  const fields = wrap.useBigint ? new BigInt64Array(kFsStatFsFieldsNumber) : new Float64Array(kFsStatFsFieldsNumber);
  TypedArrayPrototypeSet(fields, statView(result, wrap.useBigint, kFsStatFsFieldsNumber), 0);
  resolveReq(wrap, fields);
}

// ResolveOrReject: the request resolves with what produce returns, or
// rejects with what it throws.
function resolveOrReject(wrap, produce, a, b, c) {
  let value;
  try {
    value = produce(a, b, c);
  } catch (error) {
    rejectReq(wrap, error);
    return;
  }
  resolveReq(wrap, value);
}

// GetReqWrap: an FSReqCallback, or for kUsePromises a new FSReqPromise; null
// for anything else.
function getReqWrap(value, useBigint = false) {
  if (value !== null && typeof value === 'object') {
    const state = reqCallbackStates.get(value);
    assert(state !== undefined, 'request must be an FSReqCallback');
    return new ReqWrap(value, state.useBigint);
  }
  if (value === kUsePromises) {
    const wrap = new ReqWrap(null, useBigint === true);
    wrap.promise = new Promise((resolve, reject) => {
      wrap.resolveFn = resolve;
      wrap.rejectFn = reject;
    });
    return wrap;
  }
  return null;
}

// The asynchronous requests in flight, by id: their FSReqBase, what libuv's
// uv_fs_t keeps (syscall, path and dest, which errors name), the encoding of
// their result, and the after callback that completes them.
const inFlight = new SafeMap();
let lastRequestId = 0;

// A new request id.
function nextRequestId() {
  return ++lastRequestId;
}

class Request {
  constructor(wrap, syscall, path, dest, encoding, after) {
    this.wrap = wrap;
    this.syscall = syscall;
    this.path = path;
    this.dest = dest;
    this.encoding = encoding;
    this.after = after;
    this.extra = undefined;
  }
}

// AsyncDestCall's Init: a request id for a request about to start.
function beginRequest(wrap, syscall, path, dest, encoding, after) {
  const id = nextRequestId();
  inFlight.set(id, new Request(wrap, syscall, path, dest, encoding, after));
  if (wrap.object !== null) reqCallbackStates.get(wrap.object).id = id;
  return id;
}

function takeRequest(id) {
  const request = inFlight.get(id);
  if (request === undefined) return undefined;
  inFlight.delete(id);
  if (request.wrap !== null && request.wrap.object !== null) {
    const state = reqCallbackStates.get(request.wrap.object);
    if (state.id === id) state.id = 0;
  }
  return request;
}

// The completion of every asynchronous request, which runs as a task.
fs('onComplete', function onComplete(id, result, record) {
  const request = takeRequest(id);
  if (request === undefined) return;
  queueTask(() => request.after(request, result, record));
});

// FSReqAfterScope::Reject: the request's error names its uv_fs_t's path and
// the FSReqBase's data (dest).
function rejectAfter(request, result, record) {
  const error = result === kErrorRecord ? recordError(record) :
    uvException(result, request.syscall, null, request.path, request.dest);
  rejectReq(request.wrap, error);
}

// FSReqAfterScope::Proceed.
function proceed(request, result, record) {
  if (typeof result === 'number' && result < 0) {
    rejectAfter(request, result, record);
    return false;
  }
  return true;
}

function afterNoArgs(request, result, record) {
  if (proceed(request, result, record)) resolveReq(request.wrap, undefined);
}

function afterStat(request, result, record) {
  if (proceed(request, result, record)) resolveStat(request.wrap, result);
}

function afterStatNoThrowIfNoEntry(request, result, record) {
  if (result === UV_ENOENT || result === UV_ENOTDIR) {
    resolveReq(request.wrap, undefined);
    return;
  }
  if (proceed(request, result, record)) resolveStat(request.wrap, result);
}

function afterStatFs(request, result, record) {
  if (proceed(request, result, record)) resolveStatFs(request.wrap, result);
}

function afterInteger(request, result, record) {
  if (proceed(request, result, record)) resolveReq(request.wrap, result);
}

// A read's result is the bytes read, which libuv read into the buffer: the
// request's extra is the window of the buffer they go into.
function afterRead(request, result, record) {
  if (!proceed(request, result, record)) return;
  const n = TypedArrayPrototypeGetByteLength(result);
  if (n !== 0) TypedArrayPrototypeSet(request.extra, result, 0);
  resolveReq(request.wrap, n);
}

// readBuffers: the bytes read fill the buffers in order.
function afterReadBuffers(request, result, record) {
  if (!proceed(request, result, record)) return;
  resolveReq(request.wrap, scatter(request.extra, result));
}

function afterMkdirp(request, result, record) {
  if (!proceed(request, result, record)) return;
  if (result === '') {
    resolveReq(request.wrap, undefined);
    return;
  }
  resolveOrReject(request.wrap, encodeName, result, UTF8);
}

// AfterStringPath and AfterStringPtr: a path, in the request's encoding.
function afterStringPath(request, result, record) {
  if (proceed(request, result, record)) resolveOrReject(request.wrap, encodeName, result, request.encoding);
}

function afterScanDir(request, result, record) {
  if (!proceed(request, result, record)) return;
  const withTypes = request.wrap.withFileTypes;
  let names;
  try {
    names = encodeNames(withTypes ? result[0] : result, request.encoding);
  } catch (error) {
    rejectReq(request.wrap, error);
    return;
  }
  resolveReq(request.wrap, withTypes ? [names, result[1]] : names);
}

function encodeNames(names, encoding) {
  for (let i = 0; i < names.length; i++) {
    const name = names[i];
    if (encoding !== UTF8 || typeof name !== 'string') names[i] = encodeName(name, encoding);
  }
  return names;
}

// A synchronous request's error: SyncCallAndThrowOnError's UVException, or
// the record's error.
function syncError(result, syscall, path, dest) {
  if (result === kErrorRecord) return lastError();
  return uvException(result, syscall, null, path, dest);
}

function isError(result) {
  return typeof result === 'number' && result < 0;
}

function closeQuietly(fd) {
  fs('close', 0, fd);
}

// The bytes read fill the buffers in order: their count.
function scatter(buffers, bytes) {
  const total = TypedArrayPrototypeGetByteLength(bytes);
  let offset = 0;
  for (let i = 0; i < buffers.length && offset < total; i++) {
    const target = buffers[i];
    const n = TypedArrayPrototypeGetByteLength(target);
    const take = total - offset < n ? total - offset : n;
    TypedArrayPrototypeSet(target, TypedArrayPrototypeSubarray(bytes, offset, offset + take), 0);
    offset += take;
  }
  return total;
}

module.exports = {
  kErrorRecord,
  kFsStatsFieldsNumber,
  kNativeStatsFields,
  kFsStatFsFieldsNumber,
  cxxError,
  pathString,
  uvException,
  errnoException,
  recordError,
  lastError,
  getValidatedFd,
  getValidFileMode,
  isInt32,
  isUint32,
  isSafeJsInt,
  getOffset,
  bufferValue,
  bufferBytes,
  encodeName,
  encodeNames,
  statValues,
  bigintStatValues,
  statFsValues,
  bigintStatFsValues,
  statView,
  fillStatsArray,
  fillGlobalStatsArray,
  fillGlobalStatFsArray,
  FSReqCallback,
  kUsePromises,
  getReqWrap,
  resolveReq,
  rejectReq,
  resolveStat,
  resolveStatFs,
  resolveOrReject,
  Request,
  inFlight,
  nextRequestId,
  beginRequest,
  takeRequest,
  kRead,
  kWrite,
  deniedError,
  throwIfDenied,
  asyncThrowIfDenied,
  openPermissionError,
  checkOpenPermissions,
  asyncCheckOpenPermissions,
  rejectAfter,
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
};

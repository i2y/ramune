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
// Ramune's internalBinding('fs_dir'): a port of Node.js v26.14.0's
// src/node_dir.cc. A DirHandle holds a directory stream of libuv's
// uv_fs_opendir, which the Go native keeps (fs_node.go) and names by a
// number; its requests go through the machinery of nodebinding/fs_req.js.
'use strict';

const {
  FinalizationRegistry,
  FinalizationRegistryPrototypeRegister,
  FinalizationRegistryPrototypeUnregister,
  Number,
  SafeWeakMap,
} = primordials;

const assert = require('internal/assert');
const { UTF8, parseEncoding } = require('binding:string_bytes');
const ramune = internalBinding('ramune');
const fs = ramune.fs;
const queueTask = ramune.queueTask;
const {
  bufferValue,
  encodeName,
  uvException,
  getReqWrap,
  resolveReq,
  resolveOrReject,
  beginRequest,
  kRead,
  throwIfDenied,
  asyncThrowIfDenied,
  proceed,
  syncError,
  isError,
} = require('binding:fs_req');

// The state of a DirHandle: the number of its directory stream, and whether
// it is closing or closed (closing_ and closed_).
const dirHandleStates = new SafeWeakMap();

function dirHandleState(handle) {
  const state = dirHandleStates.get(handle);
  assert(state !== undefined, 'DirHandle method called on an incompatible receiver');
  return state;
}

const dirHandleRegistry = new FinalizationRegistry(closeOnCollection);

// DirHandle::GCClose: a directory stream still open when its handle is
// collected closes, with a warning in an immediate, or with the error of
// the close, which ends the process.
function closeOnCollection(state) {
  if (state.closed) return;
  const ret = fs('dirClose', 0, state.dir);
  state.closing = false;
  state.closed = true;
  if (isError(ret)) {
    queueTask(() => {
      throw uvException(ret, 'close', 'Closing directory handle on garbage collection failed');
    });
    return;
  }
  queueTask(() => process.emitWarning('Closing directory handle on garbage collection'));
}

// DirHandle::New: the handle of a directory stream libuv opened.
function newDirHandle(dir) {
  const handle = new DirHandle(kConstruct);
  const state = { dir, closing: false, closed: false };
  dirHandleStates.set(handle, state);
  FinalizationRegistryPrototypeRegister(dirHandleRegistry, handle, state, handle);
  return handle;
}

const kConstruct = { __proto__: null };

class DirHandle {
  // DirHandle::New for a construct call from JavaScript makes an object
  // without a directory stream; the binding makes its handles itself.
  constructor(token) {
    if (token !== kConstruct) {
      dirHandleStates.set(this, { dir: 0, closing: false, closed: true });
    }
  }

  // DirHandle::Read: read(encoding, bufferSize[, req]), up to bufferSize
  // entries as [name, type, name, type, ...], or null at the end.
  read(encoding, bufferSize, req) {
    assert(arguments.length >= 2);
    encoding = parseEncoding(encoding, UTF8);
    const state = dirHandleState(this);
    assert(typeof bufferSize === 'number');
    const size = Number(bufferSize);
    if (req !== undefined) {  // dir.read(encoding, bufferSize, req)
      const wrap = getReqWrap(req);
      assert(wrap !== null);
      const id = beginRequest(wrap, 'readdir', null, null, encoding, afterDirRead);
      fs('dirRead', id, state.dir, size);
      return wrap.returnValue;
    }
    // dir.read(encoding, bufferSize)
    const result = fs('dirRead', 0, state.dir, size);
    if (isError(result)) throw syncError(result, 'readdir');
    if (result === 0) return null;
    return direntListToArray(result, encoding);
  }

  // DirHandle::Close: close([req]).
  close(req) {
    const state = dirHandleState(this);
    state.closing = false;
    state.closed = true;
    FinalizationRegistryPrototypeUnregister(dirHandleRegistry, this);
    if (req !== undefined) {  // close(req)
      const wrap = getReqWrap(req);
      assert(wrap !== null);
      const id = beginRequest(wrap, 'closedir', null, null, UTF8, afterClose);
      fs('dirClose', id, state.dir);
      return wrap.returnValue;
    }
    // close()
    const result = fs('dirClose', 0, state.dir);
    if (isError(result)) throw syncError(result, 'closedir');
  }
}

// DirentListToArray: each entry's name in the encoding, and its type.
function direntListToArray(list, encoding) {
  const entries = [];
  for (let i = 0; i < list.length; i += 2) {
    entries[i] = encodeName(list[i], encoding);
    entries[i + 1] = list[i + 1];
  }
  return entries;
}

function afterClose(request, result, record) {
  if (proceed(request, result, record)) resolveReq(request.wrap, undefined);
}

// AfterDirRead: null at the end of the directory.
function afterDirRead(request, result, record) {
  if (!proceed(request, result, record)) return;
  if (result === 0) {
    resolveReq(request.wrap, null);
    return;
  }
  resolveOrReject(request.wrap, direntListToArray, result, request.encoding);
}

function afterOpenDir(request, result, record) {
  if (proceed(request, result, record)) resolveReq(request.wrap, newDirHandle(result));
}

// OpenDir: opendir(path, encoding[, req]). The error of a synchronous call
// names the path.
function opendir(path, encoding, req) {
  assert(arguments.length >= 2);
  path = bufferValue(path);
  encoding = parseEncoding(encoding, UTF8);
  if (req !== undefined) {  // openDir(path, encoding, req)
    const wrap = getReqWrap(req);
    assert(wrap !== null);
    if (asyncThrowIfDenied(wrap, kRead, path)) return wrap.returnValue;
    const id = beginRequest(wrap, 'opendir', path, null, encoding, afterOpenDir);
    fs('opendir', id, path);
    return wrap.returnValue;
  }
  // openDir(path, encoding)
  throwIfDenied(kRead, path);
  const result = fs('opendir', 0, path);
  if (isError(result)) throw syncError(result, 'opendir', path);
  return newDirHandle(result);
}

// OpenDirSync: opendirSync(path), whose error names no path.
function opendirSync(path) {
  assert(arguments.length >= 1);
  path = bufferValue(path);
  throwIfDenied(kRead, path);
  const result = fs('opendir', 0, path);
  if (isError(result)) throw uvException(result, 'opendir');
  return newDirHandle(result);
}

module.exports = {
  opendir,
  opendirSync,
};

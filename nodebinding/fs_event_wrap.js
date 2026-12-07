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
// Ramune's internalBinding('fs_event_wrap'): a port of Node.js v26.14.0's
// src/fs_event_wrap.cc, with the HandleWrap methods an FSEvent inherits
// (src/handle_wrap.cc). The watch of a handle, libuv's uv_fs_event_t, is
// the Go native's (fs_event_node.go), which reports its events from the
// event loop.
'use strict';

const {
  ObjectDefineProperty,
  ReflectApply,
  SafeMap,
  SafeWeakMap,
} = primordials;

const assert = require('internal/assert');
const { UTF8, BUFFER, parseEncoding } = require('binding:string_bytes');
const { UV_EINVAL } = internalBinding('uv');
const ramune = internalBinding('ramune');
const fs = ramune.fs;
const queueTask = ramune.queueTask;
const queueClose = ramune.queueClose;
const {
  bufferValue,
  encodeName,
  kRead,
  throwIfDenied,
} = require('binding:fs_req');

// HandleWrap's states. A new FSEvent is uninitialized, which is closed
// (MarkAsUninitialized).
const kInitialized = 1;
const kClosing = 2;
const kClosed = 3;

const handleStates = new SafeWeakMap();
// The started handles, by the number of their watch.
const watching = new SafeMap();

function handleState(handle) {
  const state = handleStates.get(handle);
  assert(state !== undefined, 'FSEvent method called on an incompatible receiver');
  return state;
}

// FSEventWrap::OnEvent: onchange(status, eventType, filename) in a task of
// its own. libuv reports a rename and a change of the same entry as one
// event, a rename.
fs('onWatch', function onWatch(id, status, rename, filename) {
  const handle = watching.get(id);
  if (handle === undefined) return;
  queueTask(() => onEvent(handle, status, rename, filename));
});

function onEvent(handle, status, rename, filename) {
  const state = handleStates.get(handle);
  if (state.state !== kInitialized) return;
  let eventString;
  if (status) {
    eventString = '';
  } else if (rename) {
    eventString = 'rename';
  } else {
    eventString = 'change';
  }
  let name = null;
  if (filename !== null && filename !== undefined) {
    try {
      name = encodeName(filename, state.encoding);
    } catch {
      status = UV_EINVAL;
      name = encodeName(filename, BUFFER);
    }
  }
  ReflectApply(handle.onchange, handle, [status, eventString, name]);
}

// HandleWrap::IsAlive.
function isAlive(state) {
  return state.state !== kClosed;
}

// HandleWrap::Close: the watch stops now and the handle closes in the event
// loop's close phase, which calls the close callback.
function closeHandle(handle, state, callback) {
  if (state.state !== kInitialized) return;
  if (state.id !== 0) {
    fs('watchClose', state.id);
    watching.delete(state.id);
  }
  state.state = kClosing;
  if (typeof callback === 'function') state.onclose = callback;
  queueClose(() => {
    state.state = kClosed;
    const onclose = state.onclose;
    state.onclose = undefined;
    if (onclose !== undefined) ReflectApply(onclose, handle, []);
  });
}

class FSEvent {
  constructor() {
    handleStates.set(this, { state: kClosed, id: 0, encoding: UTF8, refed: true, onclose: undefined });
  }

  // FSEventWrap::Start: start(filename, persistent, recursive, encoding),
  // 0 or libuv's error.
  start(filename, persistent, recursive, encoding) {
    const state = handleState(this);
    assert(state.state !== kInitialized, 'start() has been called');
    assert(arguments.length >= 4);
    const path = bufferValue(filename);
    throwIfDenied(kRead, path);
    state.encoding = parseEncoding(encoding, UTF8);
    const result = fs('watchStart', path, recursive === true);
    state.state = kInitialized;
    if (result < 0) {
      closeHandle(this, state, undefined);
      return result;
    }
    state.id = result;
    watching.set(result, this);
    if (persistent !== true) {
      state.refed = false;
      fs('watchRef', result, false);
    }
    return 0;
  }

  // HandleWrap's methods.
  close(callback) {
    closeHandle(this, handleState(this), callback);
  }

  ref() {
    const state = handleState(this);
    if (!isAlive(state)) return;
    state.refed = true;
    if (state.id !== 0) fs('watchRef', state.id, true);
  }

  unref() {
    const state = handleState(this);
    if (!isAlive(state)) return;
    state.refed = false;
    if (state.id !== 0) fs('watchRef', state.id, false);
  }

  hasRef() {
    const state = handleState(this);
    return isAlive(state) && state.refed;
  }

  // AsyncWrap::GetAsyncId. Ramune has no async hooks.
  getAsyncId() {
    handleState(this);
    return 0;
  }
}

// FSEventWrap::GetInitialized: a read-only accessor that is neither
// enumerable nor deletable.
ObjectDefineProperty(FSEvent.prototype, 'initialized', {
  __proto__: null,
  get: function initialized() {
    return handleState(this).state === kInitialized;
  },
  enumerable: false,
  configurable: false,
});

module.exports = {
  FSEvent,
};

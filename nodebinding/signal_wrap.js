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
// Ramune's internalBinding('signal_wrap'): a port of Node.js v26.14.0's
// src/signal_wrap.cc, with the HandleWrap methods a Signal inherits
// (src/handle_wrap.cc). The watch of a handle, libuv's uv_signal_t, is the
// Go native's (signal_node.go), which reports its signals from the event
// loop and counts the process's watches of each signal (handled_signals).
'use strict';

const {
  ReflectApply,
  SafeMap,
  SafeWeakMap,
} = primordials;

const assert = require('internal/assert');
const ramune = internalBinding('ramune');
const signal = ramune.signal;
const queueTask = ramune.queueTask;
const queueClose = ramune.queueClose;

// HandleWrap's states. uv_signal_init initializes a new Signal.
const kInitialized = 1;
const kClosing = 2;
const kClosed = 3;

const handleStates = new SafeWeakMap();
// The handles that are not closed, by the number of their watch.
const handles = new SafeMap();

function handleState(handle) {
  const state = handleStates.get(handle);
  assert(state !== undefined, 'Signal method called on an incompatible receiver');
  return state;
}

// The callback of uv_signal_start: onsignal(signum) in a task of its own
// (MakeCallback), which does nothing when onsignal is not a function.
signal('onSignal', function onSignal(id, signum) {
  const handle = handles.get(id);
  if (handle === undefined) return;
  queueTask(() => {
    if (handleStates.get(handle).state !== kInitialized) return;
    const onsignal = handle.onsignal;
    if (typeof onsignal === 'function') ReflectApply(onsignal, handle, [signum]);
  });
});

// HandleWrap::IsAlive.
function isAlive(state) {
  return state.state !== kClosed;
}

class Signal {
  constructor() {
    const id = signal('open');
    handleStates.set(this, { state: kInitialized, id, active: false, refed: true, onclose: undefined });
    handles.set(id, this);
  }

  // SignalWrap::Start: start(signum), 0 or libuv's error.
  start(signum) {
    const state = handleState(this);
    signum |= 0;
    const err = signal('start', state.id, signum);
    if (err === 0) {
      assert(!state.active);
      state.active = true;
    }
    return err;
  }

  // SignalWrap::Stop.
  stop() {
    const state = handleState(this);
    state.active = false;
    return signal('stop', state.id);
  }

  // HandleWrap's methods. Closing stops the watch now (SignalWrap::Close,
  // uv_close) and closes the handle in the event loop's close phase, which
  // calls the close callback.
  close(callback) {
    const state = handleState(this);
    if (state.state !== kInitialized) return;
    state.active = false;
    signal('close', state.id);
    handles.delete(state.id);
    state.state = kClosing;
    if (typeof callback === 'function') state.onclose = callback;
    queueClose(() => {
      state.state = kClosed;
      const onclose = state.onclose;
      state.onclose = undefined;
      if (onclose !== undefined) ReflectApply(onclose, this, []);
    });
  }

  ref() {
    const state = handleState(this);
    if (!isAlive(state)) return;
    state.refed = true;
    signal('ref', state.id, true);
  }

  unref() {
    const state = handleState(this);
    if (!isAlive(state)) return;
    state.refed = false;
    signal('ref', state.id, false);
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

module.exports = {
  Signal,
};

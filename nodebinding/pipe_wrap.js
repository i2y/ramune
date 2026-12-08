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
// Ramune's internalBinding('pipe_wrap'): a port of Node.js v26.14.0's
// src/pipe_wrap.cc over binding:stream_base and the Go translation of
// libuv's pipes (net_node_unix.go). An IPC pipe sends and receives no
// handles.
'use strict';

const assert = require('internal/assert');
const base = require('binding:stream_base');
const {
  native,
  kPipe,
  PROVIDER_PIPECONNECTWRAP,
  PROVIDER_PIPESERVERWRAP,
  PROVIDER_PIPEWRAP,
  isObject,
  isInt32,
  handleState,
} = base;

// PipeWrap::SocketType, and uv_poll_event's flags for fchmod.
const SOCKET = 0;
const SERVER = 1;
const IPC = 2;
const UV_READABLE = 1;
const UV_WRITABLE = 2;

// PipeWrap::New (uv_pipe_init).
function Pipe(type) {
  assert(new.target !== undefined, 'Pipe must be called with new');
  assert(isInt32(type));
  let provider;
  let ipc = false;
  switch (type) {
    case SOCKET:
      provider = PROVIDER_PIPEWRAP;
      break;
    case SERVER:
      provider = PROVIDER_PIPESERVERWRAP;
      break;
    case IPC:
      provider = PROVIDER_PIPEWRAP;
      ipc = true;
      break;
    default:
      assert.fail('unreachable');
  }
  base.newHandleState(this, kPipe, provider, ipc);
}

base.defineTemplate(Pipe, base.LibuvStreamWrap.prototype, (proto) => base.defineMethods(proto, {
  // PipeWrap::Bind: uv_pipe_bind2 with UV_PIPE_NO_TRUNCATE.
  bind(name) {
    const state = handleState(this);
    if (state === undefined) return;
    name = `${name}`;
    const denied = base.netDenied(name, name);
    if (denied !== undefined) throw denied;
    return native('pipeBind', state.id, name);
  },
  listen(backlog) {
    const state = handleState(this);
    if (state === undefined) return;
    backlog |= 0;
    const denied = base.handleDenied(state, 'listen', 0, '');
    if (denied !== undefined) throw denied;
    return native('listen', state.id, backlog);
  },
  // PipeWrap::Connect: uv_pipe_connect2 with UV_PIPE_NO_TRUNCATE.
  connect(request, name) {
    const state = handleState(this);
    if (state === undefined) return;
    assert(isObject(request));
    assert(typeof name === 'string');
    const denied = base.netDenied(name, name);
    if (denied !== undefined) return denied;
    const connectRequest = base.attachRequest(state, request, PROVIDER_PIPECONNECTWRAP);
    const err = native('pipeConnect', state.id, connectRequest.id, name);
    if (err !== 0) base.disposeRequest(state, connectRequest);
    return err;
  },
  open(fd) {
    const state = handleState(this);
    if (state === undefined) return;
    fd |= 0;
    if (!base.isProcessStdio(fd)) {
      const denied = base.handleDenied(state, 'open', fd, '');
      if (denied !== undefined) throw denied;
    }
    return native('open', state.id, fd);
  },
  fchmod(mode) {
    const state = handleState(this);
    if (state === undefined) return;
    assert(isInt32(mode));
    const denied = base.handleDenied(state, 'fchmod', 0, '');
    if (denied !== undefined) throw denied;
    return native('fchmod', state.id, mode);
  },
}));

function PipeConnectWrap() {
  assert(new.target !== undefined, 'PipeConnectWrap must be called with new');
}
base.defineTemplate(PipeConnectWrap, base.AsyncWrap.prototype);

base.registerConnectionType(kPipe, Pipe);

module.exports = {
  Pipe,
  PipeConnectWrap,
  constants: {
    SOCKET,
    SERVER,
    IPC,
    UV_READABLE,
    UV_WRITABLE,
  },
};

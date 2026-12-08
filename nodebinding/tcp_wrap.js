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
// Ramune's internalBinding('tcp_wrap'): a port of Node.js v26.14.0's
// src/tcp_wrap.cc over binding:stream_base and the Go translation of
// libuv's TCP streams (net_node_unix.go).
'use strict';

const assert = require('internal/assert');
const base = require('binding:stream_base');
const {
  native,
  kTCP,
  kOwnerSymbol,
  PROVIDER_TCPCONNECTWRAP,
  PROVIDER_TCPSERVERWRAP,
  PROVIDER_TCPWRAP,
  UV_EBADF,
  isObject,
  isInt32,
  isUint32,
  handleState,
} = base;

// TCPWrap::SocketType and uv_tcp_flags.
const SOCKET = 0;
const SERVER = 1;
const UV_TCP_IPV6ONLY = 1;
const UV_TCP_REUSEPORT = 2;

// TCPWrap::New: the instance template's properties, then the handle
// (uv_tcp_init).
function TCP(type) {
  assert(new.target !== undefined, 'TCP must be called with new');
  assert(isInt32(type));
  let provider;
  switch (type) {
    case SOCKET:
      provider = PROVIDER_TCPWRAP;
      break;
    case SERVER:
      provider = PROVIDER_TCPSERVERWRAP;
      break;
    default:
      assert.fail('unreachable');
  }
  this.reading = false;
  this[kOwnerSymbol] = null;
  this.onconnection = null;
  base.newHandleState(this, kTCP, provider, false);
}

// TCPWrap::Bind: the address as uv_ip4_addr or uv_ip6_addr reads it, flags
// only when they are a uint32, IPv6-only never for IPv4.
function bind(object, address, port, flags, nargs, family) {
  const state = handleState(object);
  if (state === undefined) return UV_EBADF;
  const ip = base.cString(address);
  port |= 0;
  const denied = base.netDenied('', ip, port);
  if (denied !== undefined) throw denied;
  let bindFlags = 0;
  if (nargs >= 3 && isUint32(flags)) {
    bindFlags = flags;
    if (family === 4) bindFlags = (bindFlags & ~UV_TCP_IPV6ONLY) >>> 0;
  }
  return native(family === 4 ? 'bind' : 'bind6', state.id, ip, port, bindFlags);
}

// TCPWrap::Connect: a denial of the address is the call's result, not an
// exception (ERR_ACCESS_DENIED_IF_INSUFFICIENT_PERMISSIONS).
function connect(object, request, address, port, family) {
  const state = handleState(object);
  if (state === undefined) return UV_EBADF;
  assert(isObject(request));
  assert(typeof address === 'string');
  port |= 0;
  const ip = base.cString(address);
  const denied = base.netDenied(address, ip, port);
  if (denied !== undefined) return denied;
  const connectRequest = base.attachRequest(state, request, PROVIDER_TCPCONNECTWRAP);
  const err = native(family === 4 ? 'connect' : 'connect6', state.id, connectRequest.id, ip, port);
  if (err !== 0) base.disposeRequest(state, connectRequest);
  return err;
}

base.defineTemplate(TCP, base.LibuvStreamWrap.prototype, (proto) => base.defineMethods(proto, {
  open(fd) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    fd = base.integerToInt(fd);
    if (!base.isProcessStdio(fd)) {
      const denied = base.handleDenied(state, 'open', fd, '');
      if (denied !== undefined) throw denied;
    }
    return native('open', state.id, fd);
  },
  bind(address, port, flags) {
    return bind(this, address, port, flags, arguments.length, 4);
  },
  listen(backlog) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    backlog |= 0;
    const denied = base.handleDenied(state, 'listen', 0, '');
    if (denied !== undefined) throw denied;
    return native('listen', state.id, backlog);
  },
  connect(request, address, port) {
    return connect(this, request, address, port, 4);
  },
  bind6(address, port, flags) {
    return bind(this, address, port, flags, arguments.length, 6);
  },
  connect6(request, address, port) {
    return connect(this, request, address, port, 6);
  },
  getsockname(out) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    assert(isObject(out));
    return base.addressToJS(native('getsockname', state.id), out);
  },
  getpeername(out) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    assert(isObject(out));
    return base.addressToJS(native('getpeername', state.id), out);
  },
  setNoDelay(enable) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    return native('setNoDelay', state.id, enable === true);
  },
  // TCPWrap::SetKeepAlive: uv_tcp_keepalive_ex with an interval of one
  // second and ten probes unless they are given.
  setKeepAlive(enable, delay, interval, count) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    enable |= 0;
    delay >>>= 0;
    const probeInterval = isUint32(interval) ? interval : 1;
    const probes = isUint32(count) ? count : 10;
    return native('setKeepAlive', state.id, enable !== 0, delay, probeInterval, probes);
  },
  setTypeOfService(tos) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    tos |= 0;
    return native('setTypeOfService', state.id, tos);
  },
  getTypeOfService() {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    return native('getTypeOfService', state.id);
  },
  reset(callback) {
    const state = handleState(this);
    if (state === undefined) return UV_EBADF;
    return base.closeHandle(this, state, callback, true);
  },
}));

function TCPConnectWrap() {
  assert(new.target !== undefined, 'TCPConnectWrap must be called with new');
}
base.defineTemplate(TCPConnectWrap, base.AsyncWrap.prototype);

base.registerConnectionType(kTCP, TCP);

module.exports = {
  TCP,
  TCPConnectWrap,
  constants: {
    SOCKET,
    SERVER,
    UV_TCP_IPV6ONLY,
    UV_TCP_REUSEPORT,
  },
};

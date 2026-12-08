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
// Ramune's port of the machinery that Node.js v26.14.0's stream bindings
// share: src/async_wrap.cc, handle_wrap.cc, stream_base.cc, stream_wrap.cc
// (LibuvStreamWrap) and connection_wrap.cc. The handles are the Go
// translation of libuv's Unix streams (net_node_unix.go), which the native
// `internalBinding('ramune').net` drives by number; this module holds their
// JavaScript objects, their requests and the callbacks libuv would run.
//
// The Go side hands over markers of a handle's completions (connects,
// writes, shutdowns, accepted connections) and reads in the event loop's
// poll phase. Each becomes a task of that phase which takes the next
// completion or read of the handle, and runs the callback Node's binding
// runs for it, followed by a microtask checkpoint, as MakeCallback is.
// Closing a handle queues steps for the close phase: the callbacks
// uv__stream_destroy runs (the connect and writes cancelled, the shutdown
// cancelled), then the close callback.
'use strict';

const {
  ArrayBufferIsView,
  ArrayIsArray,
  ArrayPrototypePop,
  ArrayPrototypePush,
  Int32Array,
  MathTrunc,
  NumberIsFinite,
  ObjectCreate,
  ObjectDefineProperty,
  ObjectGetOwnPropertyNames,
  ReflectApply,
  ReflectHas,
  SafeMap,
  SafeWeakMap,
  StringPrototypeIndexOf,
  StringPrototypeSlice,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeSet,
  TypedArrayPrototypeSubarray,
  Uint8Array,
} = primordials;

const assert = require('internal/assert');
const sb = require('binding:string_bytes');
const { uvException } = require('binding:fs_req');
const ramune = internalBinding('ramune');
const native = ramune.net;
const queueTask = ramune.queueTask;
const queueSteps = ramune.queueSteps;
const queueCloseSteps = ramune.queueCloseSteps;
const reportException = ramune.reportException;
const {
  UV_EBADF,
  UV_ECANCELED,
  UV_EINVAL,
  UV_ENOBUFS,
  UV_EOF,
} = internalBinding('uv');
const {
  owner_symbol: kOwnerSymbol,
  handle_onclose: kHandleOnClose,
} = internalBinding('symbols');

// The kinds of the native's handles.
const kTCP = 1;
const kPipe = 2;

// AsyncWrap's providers (async_wrap.h), as Node v26.14.0 numbers them.
const PROVIDER_NONE = 0;
const PROVIDER_PIPECONNECTWRAP = 24;
const PROVIDER_PIPESERVERWRAP = 25;
const PROVIDER_PIPEWRAP = 26;
const PROVIDER_SHUTDOWNWRAP = 35;
const PROVIDER_TCPCONNECTWRAP = 39;
const PROVIDER_TCPSERVERWRAP = 40;
const PROVIDER_TCPWRAP = 41;
const PROVIDER_WRITEWRAP = 52;

// HandleWrap's states.
const kInitialized = 1;
const kClosing = 2;
const kClosed = 3;

// The fields of the stream base state (stream_base.h), which a write and a
// read leave their results in.
const kReadBytesOrError = 0;
const kArrayBufferOffset = 1;
const kBytesWritten = 2;
const kLastWriteWasAsync = 3;
const kLastWriteErr = 4;
const kNumStreamBaseStateFields = 5;
const streamBaseState = new Int32Array(kNumStreamBaseStateFields);

// A stack-allocated buffer's size in StreamBase::WriteString: a shorter
// string is tried right away.
const kStackStorageSize = 16384;
const kIntMax = 2147483647;
// How many buffers a call into the native carries apart.
const kMaxNativeBuffers = 1024;

// The states of the handles, which ASSIGN_OR_RETURN_UNWRAP finds until a
// handle is destroyed, once its close callback has run.
const handleStates = new SafeWeakMap();
// The states of the requests while a callback of theirs is pending.
const requestStates = new SafeWeakMap();
// StreamBase::kOnReadFunctionField, which outlives the native handle.
const onreadFields = new SafeWeakMap();
// The handles that are not destroyed, by the native's number.
const handles = new SafeMap();
let nextRequestID = 1;

function isObject(value) {
  return (typeof value === 'object' && value !== null) || typeof value === 'function';
}

// Value::IsInt32 and Value::IsUint32.
function isInt32(value) {
  return typeof value === 'number' && (value | 0) === value && !(value === 0 && 1 / value < 0);
}
function isUint32(value) {
  return typeof value === 'number' && value >>> 0 === value && !(value === 0 && 1 / value < 0);
}

// Value::IntegerValue, then static_cast<int>.
function integerToInt(value) {
  const n = +value;
  if (n !== n) return 0;
  if (!NumberIsFinite(n)) return n > 0 ? -1 : 0;
  return MathTrunc(n) | 0;
}

// The C string of a Utf8Value: the string up to its first NUL.
function cString(value) {
  const s = `${value}`;
  const nul = StringPrototypeIndexOf(s, '\0');
  return nul === -1 ? s : StringPrototypeSlice(s, 0, nul);
}

// A native function of the binding: not a constructor, and of length 0.
function nativeFunction(fn, name) {
  ObjectDefineProperty(fn, 'length', { __proto__: null, value: 0 });
  if (name !== undefined) ObjectDefineProperty(fn, 'name', { __proto__: null, value: name });
  return fn;
}

// SetProtoMethod: the methods of a template's prototype, in their order.
function defineMethods(proto, methods) {
  const names = ObjectGetOwnPropertyNames(methods);
  for (let i = 0; i < names.length; i++) {
    const fn = nativeFunction(methods[names[i]]);
    ObjectDefineProperty(proto, names[i], {
      __proto__: null, value: fn, writable: true, enumerable: true, configurable: true,
    });
  }
}

// An accessor of a template's prototype, whose functions have no name.
function defineAccessor(proto, name, get, set, enumerable) {
  ObjectDefineProperty(proto, name, {
    __proto__: null,
    get: nativeFunction(get, ''),
    set: set === undefined ? undefined : nativeFunction(set, ''),
    enumerable,
    configurable: false,
  });
}

// A function template's function: a constructor of length 0 whose
// prototype inherits parent's and ends with its constructor.
function defineTemplate(ctor, parentProto, define) {
  nativeFunction(ctor);
  const proto = ObjectCreate(parentProto);
  if (define !== undefined) define(proto);
  ObjectDefineProperty(proto, 'constructor', {
    __proto__: null, value: ctor, writable: true, enumerable: false, configurable: true,
  });
  ctor.prototype = proto;
  return ctor;
}

// ---------------------------------------------------------------------------
// AsyncWrap. Ramune runs no async hooks: a wrap's async id is 0.

// The AsyncWraps of other bindings (the HTTP parser's), which set their
// provider and async id (0, or -1 before AsyncReset and after EmitDestroy)
// through setAsyncWrap.
const asyncWraps = new SafeWeakMap();

function setAsyncWrap(object, provider, asyncId) {
  asyncWraps.set(object, { __proto__: null, provider, asyncId });
}

function AsyncWrap() {}
defineTemplate(AsyncWrap, Object.prototype, (proto) => defineMethods(proto, {
  getAsyncId() {
    const state = handleStates.get(this) || requestStates.get(this);
    if (state !== undefined) return 0;
    const wrap = asyncWraps.get(this);
    return wrap === undefined ? -1 : wrap.asyncId;
  },
  asyncReset(resource) {
    assert(isObject(resource));
  },
  getAsyncContextFrameForDebuggingOnly() {
    return undefined;
  },
  getProviderType() {
    const state = handleStates.get(this) || requestStates.get(this) || asyncWraps.get(this);
    return state === undefined ? PROVIDER_NONE : state.provider;
  },
}));

// ---------------------------------------------------------------------------
// Requests: WriteWrap, ShutdownWrap and the connect requests.

function initWriteWrap(object) {
  object.oncomplete = null;
  object.callback = null;
  object.handle = null;
  object.async = false;
  object.bytes = 0;
  object.buffer = null;
  object.writeStatus = null;
}

// IsConstructCallCallback, with the instance template's properties.
function WriteWrap() {
  assert(new.target !== undefined, 'WriteWrap must be called with new');
  initWriteWrap(this);
}
defineTemplate(WriteWrap, AsyncWrap.prototype);

function ShutdownWrap() {
  assert(new.target !== undefined, 'ShutdownWrap must be called with new');
  this.oncomplete = null;
  this.callback = null;
  this.handle = null;
}
defineTemplate(ShutdownWrap, AsyncWrap.prototype);

// A request of a handle, which its callback ends.
function attachRequest(state, object, provider) {
  const id = nextRequestID++;
  const request = { __proto__: null, id, object, provider };
  requestStates.set(object, request);
  state.requests.set(id, request);
  return request;
}

function takeRequest(state, id) {
  const request = state.requests.get(id);
  if (request === undefined) return undefined;
  state.requests.delete(id);
  return request;
}

function disposeRequest(state, request) {
  state.requests.delete(request.id);
  if (requestStates.get(request.object) === request) requestStates.delete(request.object);
}

// ---------------------------------------------------------------------------
// HandleWrap.

function HandleWrap() {}
defineTemplate(HandleWrap, AsyncWrap.prototype, (proto) => defineMethods(proto, {
  close(callback) {
    const state = handleStates.get(this);
    if (state === undefined) return;
    closeHandle(this, state, callback, false);
  },
  hasRef() {
    const state = handleStates.get(this);
    if (state === undefined) return;
    return isAlive(state) && state.refed;
  },
  ref() {
    const state = handleStates.get(this);
    if (state === undefined || !isAlive(state)) return;
    state.refed = true;
    native('ref', state.id);
  },
  unref() {
    const state = handleStates.get(this);
    if (state === undefined || !isAlive(state)) return;
    state.refed = false;
    native('unref', state.id);
  },
}));

// HandleWrap::IsAlive.
function isAlive(state) {
  return state.state !== kClosed;
}

// HandleWrap::Close (and, with reset, TCPWrap::Reset): uv_close now, the
// callbacks in the close phase. It returns uv_tcp_close_reset's error.
function closeHandle(object, state, callback, reset) {
  if (state.state !== kInitialized) return 0;
  const result = native(reset ? 'reset' : 'close', state.id);
  state.state = kClosing;
  // A reset that failed leaves the handle open and closing, as Node does.
  if (typeof result === 'number') return result;
  if (typeof callback === 'function') object[kHandleOnClose] = callback;
  queueCloseSteps(() => closeSteps(object, state));
  return 0;
}

// The close phase's callbacks of a handle: uv__stream_destroy's, then
// HandleWrap::OnClose's. The handle is destroyed once they have run.
function* closeSteps(object, state) {
  for (;;) {
    const item = native('takeClose', state.id);
    if (item === null) break;
    const request = takeRequest(state, item[1]);
    if (request !== undefined) {
      if (item[0] === 'connect') {
        afterConnect(object, request, item[2], false, false);
      } else {
        afterRequest(object, request, item[2]);
      }
      yield;
    }
  }
  state.state = kClosed;
  let hasCallback = false;
  try {
    hasCallback = ReflectHas(object, kHandleOnClose);
  } catch (e) {
    reportException(e);
  }
  if (hasCallback) {
    makeCallback(object, kHandleOnClose, []);
    yield;
  }
  handleStates.delete(object);
  handles.delete(state.id);
  native('delete', state.id);
}

// AsyncWrap::MakeCallback(name): the object's function of that name, called
// on it; an exception it throws is reported as uncaught.
function makeCallback(object, name, args) {
  try {
    const fn = object[name];
    if (typeof fn !== 'function') return undefined;
    return ReflectApply(fn, object, args);
  } catch (e) {
    reportException(e);
  }
}

// ---------------------------------------------------------------------------
// LibuvStreamWrap and StreamBase.

// The handles the stream bindings make, by the native's kind, for
// ConnectionWrap::OnConnection's WrapType::Instantiate.
const connectionTypes = [];
let adoptedID = 0;

function registerConnectionType(kind, ctor) {
  connectionTypes[kind] = ctor;
}

// A new handle's state: the native's new handle, or the accepted one
// instantiateAccepted hands over.
function newHandleState(object, kind, provider, ipc) {
  let id = adoptedID;
  adoptedID = 0;
  if (id === 0) id = native('new', kind, ipc);
  const state = {
    __proto__: null,
    id,
    kind,
    provider,
    ipc,
    state: kInitialized,
    refed: true,
    bytesRead: 0,
    bytesWritten: 0,
    // The stream listeners pushed above the one that calls onread
    // (EmitToJSStreamListener), innermost last.
    listeners: [],
    requests: new SafeMap(),
  };
  handleStates.set(object, state);
  handles.set(id, object);
  return state;
}

// WrapType::Instantiate(env, parent, SOCKET) for a connection the native
// accepted.
function instantiateAccepted(kind, id) {
  const ctor = connectionTypes[kind];
  adoptedID = id;
  try {
    return new ctor(0);
  } finally {
    adoptedID = 0;
  }
}

function handleState(object) {
  return handleStates.get(object);
}

function LibuvStreamWrap() {}

// StreamBase::JSMethod: the state of a live stream, undefined when the
// receiver is none (the method returns nothing), or null when it is closed
// (the method returns UV_EINVAL).
function streamState(object) {
  const state = handleStates.get(object);
  if (state === undefined) return undefined;
  return isAlive(state) ? state : null;
}

// StreamBase::SetWriteResult.
function setWriteResult(async, err, bytes) {
  streamBaseState[kBytesWritten] = bytes;
  streamBaseState[kLastWriteWasAsync] = async ? 1 : 0;
  streamBaseState[kLastWriteErr] = err;
}

// The bytes of an ArrayBufferView, as a Uint8Array.
function viewBytes(view) {
  if (view instanceof Uint8Array) return view;
  return new Uint8Array(view.buffer, view.byteOffset, view.byteLength);
}

// The native's write: [async, err, whether uv_write2 ran]. More than
// kMaxNativeBuffers buffers travel joined, which changes nothing but the
// buffers of the system calls.
function nativeWrite(state, requestID, skipTry, buffers) {
  const count = buffers.length;
  let args = buffers;
  if (count > kMaxNativeBuffers) {
    args = [];
    const per = MathTrunc((count + kMaxNativeBuffers - 1) / kMaxNativeBuffers);
    for (let i = 0; i < count; i += per) {
      const end = i + per < count ? i + per : count;
      let size = 0;
      for (let j = i; j < end; j++) size += TypedArrayPrototypeGetByteLength(buffers[j]);
      const joined = new Uint8Array(size);
      let offset = 0;
      for (let j = i; j < end; j++) {
        TypedArrayPrototypeSet(joined, buffers[j], offset);
        offset += TypedArrayPrototypeGetByteLength(buffers[j]);
      }
      ArrayPrototypePush(args, joined);
    }
  }
  return ReflectApply(native, undefined, ['write', state.id, requestID, skipTry, count, ...args]);
}

// StreamBase::Write: the result's async, err, request object (made for a
// lazy request once uv_write2 runs) and bytes.
function streamWrite(state, requestObject, buffers, skipTry) {
  let total = 0;
  for (let i = 0; i < buffers.length; i++) total += TypedArrayPrototypeGetByteLength(buffers[i]);
  state.bytesWritten += total;
  const requestID = nextRequestID++;
  const result = nativeWrite(state, requestID, skipTry, buffers);
  if (!result[2]) return { __proto__: null, async: false, err: result[1], object: undefined, bytes: total };
  if (requestObject === undefined) {
    requestObject = ObjectCreate(WriteWrap.prototype);
    initWriteWrap(requestObject);
  }
  if (result[0]) {
    const request = { __proto__: null, id: requestID, object: requestObject, provider: PROVIDER_WRITEWRAP };
    requestStates.set(requestObject, request);
    state.requests.set(requestID, request);
  }
  return { __proto__: null, async: result[0], err: result[1], object: requestObject, bytes: total };
}

// StreamBase::FinishWrite.
function finishWrite(result, lazy) {
  setWriteResult(result.async, result.err, result.bytes);
  if (lazy && result.object !== undefined) return result.object;
  return result.err;
}

// StringBytes::StorageSize for the encodings WriteString writes.
function storageSize(string, encoding) {
  switch (encoding) {
    case sb.ASCII:
    case sb.LATIN1:
      return string.length;
    case sb.UCS2:
      return string.length * 2;
    default:
      return string.length * 3;
  }
}

// StringBytes::Write of a whole string, into bytes of its own size.
function encodeString(string, encoding) {
  let size;
  switch (encoding) {
    case sb.ASCII:
    case sb.LATIN1:
    case sb.UCS2:
    case sb.UTF8:
    case sb.BUFFER:
      size = sb.size(string, encoding === sb.BUFFER ? sb.UTF8 : encoding);
      break;
    case sb.HEX:
      size = string.length >>> 1;
      break;
    default:
      // BASE64 and BASE64URL: at most three bytes for four characters.
      size = MathTrunc((string.length + 3) / 4) * 3;
  }
  const bytes = new Uint8Array(size);
  const n = sb.write(bytes, 0, size, string, encoding);
  return n === size ? bytes : TypedArrayPrototypeSubarray(bytes, 0, n);
}

// StreamBase::WriteString.
function writeString(object, request, string, encoding) {
  const state = streamState(object);
  if (state === undefined) return;
  if (state === null) return UV_EINVAL;
  assert(typeof string === 'string');
  const lazy = !isObject(request);
  if (storageSize(string, encoding) > kIntMax) return UV_ENOBUFS;
  const tryWrite = storageSize(string, encoding) <= kStackStorageSize;
  let data = encodeString(string, encoding);
  let synchronouslyWritten = 0;
  if (tryWrite) {
    // LibuvStreamWrap::DoTryWrite: [err, written whole, bytes written].
    const result = native('tryWrite', state.id, data);
    const err = result[0];
    synchronouslyWritten = result[2];
    state.bytesWritten += synchronouslyWritten;
    if (err !== 0 || result[1]) {
      setWriteResult(false, err, TypedArrayPrototypeGetByteLength(data));
      return err;
    }
    data = TypedArrayPrototypeSubarray(data, synchronouslyWritten);
  }
  const result = streamWrite(state, lazy ? undefined : request, [data], tryWrite);
  result.bytes += synchronouslyWritten;
  return finishWrite(result, lazy);
}

defineTemplate(LibuvStreamWrap, HandleWrap.prototype, (proto) => {
  defineAccessor(proto, 'writeQueueSize', function() {
    const state = handleStates.get(this);
    if (state === undefined) return;
    return native('writeQueueSize', state.id);
  }, undefined, true);
  defineMethods(proto, {
    setBlocking(enable) {
      const state = handleStates.get(this);
      if (state === undefined) return;
      assert(arguments.length > 0);
      if (!isAlive(state)) return UV_EINVAL;
      return native('setBlocking', state.id, enable === true);
    },
    hasPendingRead() {
      const state = handleStates.get(this);
      if (state === undefined) return;
      if (state.state !== kInitialized) return false;
      return native('hasPendingRead', state.id);
    },
  });
  defineAccessor(proto, 'fd', function() {
    const state = handleStates.get(this);
    if (state === undefined || !isAlive(state)) return UV_EINVAL;
    return native('fd', state.id);
  }, undefined, false);
  // StreamBase::GetExternal: a new External of the stream on each read.
  defineAccessor(proto, '_externalStream', function() {
    const state = handleStates.get(this);
    if (state === undefined) return;
    return { __proto__: null };
  }, undefined, false);
  defineAccessor(proto, 'bytesRead', function() {
    const state = handleStates.get(this);
    return state === undefined ? 0 : state.bytesRead;
  }, undefined, false);
  defineAccessor(proto, 'bytesWritten', function() {
    const state = handleStates.get(this);
    return state === undefined ? 0 : state.bytesWritten;
  }, undefined, false);
  defineMethods(proto, {
    readStart() {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      return native('readStart', state.id);
    },
    readStop() {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      return native('readStop', state.id);
    },
    shutdown(request) {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      assert(isObject(request));
      const shutdown = attachRequest(state, request, PROVIDER_SHUTDOWNWRAP);
      const err = native('shutdown', state.id, shutdown.id);
      if (err !== 0) disposeRequest(state, shutdown);
      return err;
    },
    // CustomBufferJSListener: reads go into buffer, and onread gets only
    // their length.
    useUserBuffer(buffer) {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      assert(ArrayBufferIsView(buffer));
      ArrayPrototypePush(state.listeners, { __proto__: null, buffer: viewBytes(buffer) });
      return 0;
    },
    writev(request, chunks, allBuffers) {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      assert(ArrayIsArray(chunks));
      const lazy = !isObject(request);
      const all = allBuffers === true;
      const count = all ? chunks.length : chunks.length >>> 1;
      const buffers = [];
      for (let i = 0; i < count; i++) {
        if (all) {
          ArrayPrototypePush(buffers, viewBytes(chunks[i]));
          continue;
        }
        const chunk = chunks[i * 2];
        if (ArrayBufferIsView(chunk)) {
          ArrayPrototypePush(buffers, viewBytes(chunk));
          continue;
        }
        const encoding = sb.parseEncoding(chunks[i * 2 + 1], sb.LATIN1);
        ArrayPrototypePush(buffers, encodeString(`${chunk}`, encoding));
      }
      return finishWrite(streamWrite(state, lazy ? undefined : request, buffers, false), lazy);
    },
    writeBuffer(request, buffer) {
      const state = streamState(this);
      if (state === undefined) return;
      if (state === null) return UV_EINVAL;
      assert(buffer instanceof Uint8Array);
      const lazy = !isObject(request);
      return finishWrite(streamWrite(state, lazy ? undefined : request, [buffer], false), lazy);
    },
    writeAsciiString(request, string) {
      return writeString(this, request, string, sb.ASCII);
    },
    writeUtf8String(request, string) {
      return writeString(this, request, string, sb.UTF8);
    },
    writeUcs2String(request, string) {
      return writeString(this, request, string, sb.UCS2);
    },
    writeLatin1String(request, string) {
      return writeString(this, request, string, sb.LATIN1);
    },
  });
  ObjectDefineProperty(proto, 'isStreamBase', {
    __proto__: null, value: true, writable: true, enumerable: true, configurable: true,
  });
  defineAccessor(proto, 'onread', function() {
    return onreadFields.get(this);
  }, function(value) {
    assert(typeof value === 'function');
    onreadFields.set(this, value);
  }, false);
});

// ---------------------------------------------------------------------------
// The callbacks.

// ConnectionWrap::AfterConnect.
function afterConnect(object, request, status, readable, writable) {
  makeCallback(request.object, 'oncomplete', [status, object, request.object, readable, writable]);
  if (requestStates.get(request.object) === request) requestStates.delete(request.object);
}

// ReportWritesToJSStreamListener::OnStreamAfterReqFinished, for a write or
// a shutdown.
function afterRequest(object, request, status) {
  const requestObject = request.object;
  try {
    const oncomplete = requestObject.oncomplete;
    if (typeof oncomplete !== 'function') {
      requestObject.writeStatus = status;
    } else {
      ReflectApply(oncomplete, requestObject, [status, object, undefined]);
    }
  } catch (e) {
    reportException(e);
  }
  if (requestStates.get(requestObject) === request) requestStates.delete(requestObject);
}

// StreamBase::CallJSOnreadMethod.
function callOnread(object, nread, arrayBuffer, offset) {
  streamBaseState[kReadBytesOrError] = nread;
  streamBaseState[kArrayBufferOffset] = offset;
  const onread = onreadFields.get(object);
  if (typeof onread !== 'function') return undefined;
  try {
    return ReflectApply(onread, object, [arrayBuffer]);
  } catch (e) {
    reportException(e);
  }
}

// LibuvStreamWrap::OnUvRead with the stream's listener: EmitRead to the
// innermost, EmitToJSStreamListener or CustomBufferJSListener, or one
// another binding pushed.
function readTask(object, state) {
  if (handleStates.get(object) !== state) return;
  const listeners = state.listeners;
  const listener = listeners.length === 0 ? undefined : listeners[listeners.length - 1];
  let limit = -1;
  if (listener !== undefined) {
    limit = listener.onRead !== undefined ? listener.allocSize : TypedArrayPrototypeGetByteLength(listener.buffer);
  }
  const read = native('takeRead', state.id, limit);
  if (read === null) return;
  const nread = read[0];
  if (nread > 0) state.bytesRead += nread;
  emitRead(object, listener, nread, nread > 0 ? read[1] : undefined);
  // uv__read: an error stops the reading once the callback has run.
  if (nread < 0 && nread !== UV_EOF && nread !== UV_ENOBUFS) native('afterReadError', state.id);
}

// StreamListener::OnStreamRead of listener, or of EmitToJSStreamListener
// when it is undefined, for a read of nread bytes (an error when negative).
function emitRead(object, listener, nread, bytes) {
  if (listener === undefined) {
    if (nread > 0) {
      callOnread(object, nread, TypedArrayPrototypeGetBuffer(bytes), TypedArrayPrototypeGetByteOffset(bytes));
    } else if (nread < 0) {
      callOnread(object, nread, undefined, 0);
    }
  } else if (listener.onRead !== undefined) {
    try {
      listener.onRead(nread, bytes);
    } catch (e) {
      reportException(e);
    }
  } else {
    if (nread > 0) TypedArrayPrototypeSet(listener.buffer, bytes, 0);
    const next = callOnread(object, nread, undefined, 0);
    if (next !== undefined && ArrayBufferIsView(next)) listener.buffer = viewBytes(next);
  }
}

// The completions of a handle other than its reads, in libuv's order: a
// connect (and the writes a failed one cancels), a write, a shutdown, an
// accepted connection.
function* itemSteps(object, state) {
  if (handleStates.get(object) !== state) return;
  const item = native('take', state.id);
  if (item === null) return;
  switch (item[0]) {
    case 'connect': {
      const request = takeRequest(state, item[1]);
      const status = item[2];
      if (request !== undefined) afterConnect(object, request, status, item[3], item[4]);
      if (status >= 0) return;
      // uv__stream_connect: once the callback of a connect that failed has
      // run, the writes queued behind it are cancelled.
      const cancelled = native('afterConnect', state.id, status);
      for (let i = 0; i < cancelled; i++) {
        yield;
        const write = native('take', state.id);
        if (write === null) return;
        deliverItem(object, state, write);
      }
      return;
    }
    default:
      deliverItem(object, state, item);
  }
}

function deliverItem(object, state, item) {
  switch (item[0]) {
    case 'write':
    case 'shutdown': {
      const request = takeRequest(state, item[1]);
      if (request !== undefined) afterRequest(object, request, item[2]);
      return;
    }
    case 'connection': {
      // ConnectionWrap::OnConnection: the accepted connection, or the
      // accept's error.
      const status = item[2];
      if (status !== 0) {
        makeCallback(object, 'onconnection', [status, undefined]);
        return;
      }
      const client = instantiateAccepted(state.kind, item[1]);
      makeCallback(object, 'onconnection', [0, client]);
      return;
    }
  }
}

// The native's markers: id * 2 for a completion of the handle, id * 2 + 1
// for a read.
native('onEvent', function onEvent(markers) {
  for (let i = 0; i < markers.length; i++) {
    const marker = markers[i];
    const read = marker % 2 === 1;
    const id = (marker - (read ? 1 : 0)) / 2;
    const object = handles.get(id);
    if (object === undefined) continue;
    const state = handleStates.get(object);
    if (read) {
      queueTask(() => readTask(object, state));
    } else {
      queueSteps(() => itemSteps(object, state));
    }
  }
});

// ---------------------------------------------------------------------------
// The network permission.

const restrictsNet = native('restrictsNet') === true;

// node::permission::CreateAccessDeniedError, with the runtime's message.
function accessDenied(message, resource) {
  const e = new Error(message);
  e.code = 'ERR_ACCESS_DENIED';
  e.permission = 'Net';
  e.resource = resource;
  return e;
}

// The error of the runtime's check of host (and port), whose resource is
// what Node checks, or undefined when the access is granted.
function netDenied(resource, host, port) {
  if (!restrictsNet) return undefined;
  const message = port === undefined ? native('checkNet', host) : native('checkNet', host, port);
  return message === '' ? undefined : accessDenied(message, resource);
}

// The error of the runtime's check of what a handle's operation reaches:
// the address it listens on or the name it is bound to, or a descriptor's
// address for open.
function handleDenied(state, op, fd, resource) {
  if (!restrictsNet) return undefined;
  const message = native('permission', state.id, op, fd);
  return message === '' ? undefined : accessDenied(message, resource);
}

// LibuvStreamWrap::IsProcessStdioOrIPCChannel: Ramune has no IPC channel.
function isProcessStdio(fd) {
  return fd >= 0 && fd <= 2;
}

// AddressToJS into out, for the native's address: [address, family, port],
// [address] for another family, [error] when the interface of a link-local
// address has no name, or an error number of the call.
function addressToJS(result, out) {
  if (typeof result === 'number') return result;
  if (typeof result[0] === 'number') throw uvException(result[0], 'uv_if_indextoiid');
  out.address = result[0];
  if (result.length > 1) {
    out.family = result[1];
    out.port = result[2];
  }
  return 0;
}

// StreamBase::PushStreamListener for another binding (the HTTP parser's
// consume): listener.onRead(nread, bytes) gets the reads, with allocSize
// as the size of their buffer.
function pushStreamListener(object, listener) {
  const state = handleStates.get(object);
  assert(state !== undefined);
  ArrayPrototypePush(state.listeners, listener);
}

// StreamListener::PassReadErrorToPreviousListener: the read error nread
// goes to the listener below listener, one of object's.
function passReadErrorToPreviousListener(object, listener, nread) {
  const state = handleStates.get(object);
  if (state === undefined) return;
  const listeners = state.listeners;
  let i = listeners.length - 1;
  while (i >= 0 && listeners[i] !== listener) i--;
  if (i < 0) return;
  emitRead(object, i === 0 ? undefined : listeners[i - 1], nread, undefined);
}

function removeStreamListener(object, listener) {
  const state = handleStates.get(object);
  if (state === undefined) return;
  const listeners = state.listeners;
  for (let i = listeners.length - 1; i >= 0; i--) {
    if (listeners[i] === listener) {
      for (let j = i; j < listeners.length - 1; j++) listeners[j] = listeners[j + 1];
      ArrayPrototypePop(listeners);
      return;
    }
  }
}

module.exports = {
  kTCP,
  kPipe,
  PROVIDER_PIPECONNECTWRAP,
  PROVIDER_PIPESERVERWRAP,
  PROVIDER_PIPEWRAP,
  PROVIDER_TCPCONNECTWRAP,
  PROVIDER_TCPSERVERWRAP,
  PROVIDER_TCPWRAP,
  kOwnerSymbol,
  kReadBytesOrError,
  kArrayBufferOffset,
  kBytesWritten,
  kLastWriteWasAsync,
  kLastWriteErr,
  streamBaseState,
  AsyncWrap,
  HandleWrap,
  LibuvStreamWrap,
  WriteWrap,
  ShutdownWrap,
  native,
  isObject,
  isInt32,
  isUint32,
  integerToInt,
  cString,
  nativeFunction,
  defineMethods,
  defineTemplate,
  newHandleState,
  handleState,
  registerConnectionType,
  attachRequest,
  disposeRequest,
  closeHandle,
  netDenied,
  handleDenied,
  isProcessStdio,
  addressToJS,
  pushStreamListener,
  removeStreamListener,
  passReadErrorToPreviousListener,
  makeCallback,
  reportException,
  setAsyncWrap,
  viewBytes,
  UV_EBADF,
  UV_ECANCELED,
};

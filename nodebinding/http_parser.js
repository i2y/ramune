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
// Ramune's internalBinding('http_parser'): a port of Node.js v26.14.0's
// src/node_http_parser.cc. The Parser and ConnectionsList classes are Go
// (http_parser_node.go), over the Go translation of llhttp 9.4.4
// (internal/llhttp); the native `internalBinding('ramune').httpParser`
// drives them by number. This module holds their JavaScript objects, the
// callbacks a parser makes into them, and the stream listener of consume().
//
// While a parser executes, its llhttp callbacks call the dispatcher below,
// which reads the parser object's callbacks (kOnHeaders, ...) where Node's
// Parser reads them, and calls them. Node's Parser makes those calls with
// MakeCallback or with an InternalCallbackScope; an exception they throw
// reaches the caller of execute(), or, for the data of a consumed read,
// which no JavaScript called for, is an uncaught exception at once. Node
// also runs the tick queue and the microtasks after a MakeCallback of a
// consumed read (the body, the headers past 32 fields, and kOnExecute);
// Ramune runs them once the read's callbacks have all run, as after any
// task of the event loop.
'use strict';

const {
  ArrayBufferIsView,
  MathTrunc,
  ObjectDefineProperty,
  ReflectApply,
  SafeFinalizationRegistry,
  SafeMap,
  SafeWeakMap,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeSet,
  Uint8Array,
} = primordials;

const assert = require('internal/assert');
const base = require('binding:stream_base');
const { FastBuffer } = require('internal/buffer');
const { getOptionValue } = require('internal/options');
const {
  isObject,
  isInt32,
  defineMethods,
  defineTemplate,
  reportException,
} = base;
const native = internalBinding('ramune').httpParser;
const { isArrayBuffer, isSharedArrayBuffer } = require('internal/util/types');

// llhttp_type_t.
const HTTP_REQUEST = 1;
const HTTP_RESPONSE = 2;

// The parser object's callbacks.
const kOnMessageBegin = 0;
const kOnHeaders = 1;
const kOnHeadersComplete = 2;
const kOnBody = 3;
const kOnMessageComplete = 4;
const kOnExecute = 5;
const kOnTimeout = 6;

// The lenient flags of initialize().
const kLenientNone = 0;
const kLenientHeaders = 1 << 0;
const kLenientChunkedLength = 1 << 1;
const kLenientKeepAlive = 1 << 2;
const kLenientTransferEncoding = 1 << 3;
const kLenientVersion = 1 << 4;
const kLenientDataAfterClose = 1 << 5;
const kLenientOptionalLFAfterCR = 1 << 6;
const kLenientOptionalCRLFAfterChunk = 1 << 7;
const kLenientOptionalCRBeforeLF = 1 << 8;
const kLenientSpacesAfterChunkSize = 1 << 9;
const kLenientHeaderValueRelaxed = 1 << 10;
const kLenientAll =
    kLenientHeaders | kLenientChunkedLength | kLenientKeepAlive |
    kLenientTransferEncoding | kLenientVersion | kLenientDataAfterClose |
    kLenientOptionalLFAfterCR | kLenientOptionalCRLFAfterChunk |
    kLenientOptionalCRBeforeLF | kLenientSpacesAfterChunkSize;

// AsyncWrap's providers (async_wrap.h), as Node v26.14.0 numbers them.
const PROVIDER_HTTPINCOMINGMESSAGE = 17;
const PROVIDER_HTTPCLIENTREQUEST = 18;

// The size of the buffer a consumed stream reads into (kAllocBufferSize).
const kAllocBufferSize = 64 * 1024;

// The dispatcher's requests (http_parser_node.go): the callbacks, and
// TrackHeaderPair's read of maxHeaderPairs and CachedCallback's of
// kOnHeadersComplete.
const kCallMessageBegin = 0;
const kCallHeaders = 1;
const kCallHeadersComplete = 2;
const kCallBody = 3;
const kCallMessageComplete = 4;
const kReadMaxHeaderPairs = 5;
const kCacheHeadersComplete = 6;

// The states of the parsers, which ASSIGN_OR_RETURN_UNWRAP finds until
// close() deletes the Parser, and the parsers by the native's number. A
// Parser holds its object until it is deleted, as Node's does.
const parserStates = new SafeWeakMap();
const parsers = new SafeMap();

// The states of the connection lists, which the native deletes once their
// objects are collected (ConnectionsList is weak).
const listStates = new SafeWeakMap();
const listRegistry = new SafeFinalizationRegistry((id) => native('listDelete', id));

// ArrayBufferViewContents<char>: the bytes of a view, an ArrayBuffer or a
// SharedArrayBuffer; undefined for an empty ArrayBuffer or
// SharedArrayBuffer, whose data is a null pointer (which makes Execute
// finish).
function bytesOf(value) {
  if (ArrayBufferIsView(value)) return base.viewBytes(value);
  assert(isArrayBuffer(value) || isSharedArrayBuffer(value));
  const bytes = new Uint8Array(value);
  return TypedArrayPrototypeGetByteLength(bytes) === 0 ? undefined : bytes;
}

// Buffer::Copy of bytes, a Uint8Array of the native's or of a read.
function copyBuffer(bytes) {
  if (bytes === undefined) return new FastBuffer(0);
  const buffer = new FastBuffer(TypedArrayPrototypeGetByteLength(bytes));
  TypedArrayPrototypeSet(buffer, bytes, 0);
  return buffer;
}

// What a callback threw: an uncaught exception now when the parser runs
// for a consumed read, which no JavaScript called for, else the exception
// execute() throws once it returns (the first, as V8 keeps the exception
// that is pending).
function callbackThrew(state, exception) {
  const frame = state.frame;
  if (frame === null || frame.consumed) {
    reportException(exception);
    return;
  }
  if (!frame.threw) {
    frame.threw = true;
    frame.exception = exception;
  }
}

// CachedCallback: the function the object's internal field holds, or the
// object's property, kept in the field when it is a function.
function cachedCallback(state, index) {
  let cb = state.cached[index];
  if (typeof cb === 'function') return cb;
  cb = state.object[index];
  if (typeof cb === 'function') state.cached[index] = cb;
  return cb;
}

// Value::IntegerValue, then static_cast<int>: the result of the
// kOnHeadersComplete callback, which llhttp takes as its own.
function integerValue(value) {
  const number = +value;
  if (number !== number) return 0;
  if (number >= 9223372036854775807) return -1;
  if (number <= -9223372036854775808) return 0;
  return number | 0;
}

// The dispatcher: the native calls it for the parser numbered id, which is
// executing. Its answer is a number when the callback ran (the result of
// kOnHeadersComplete, the value of maxHeaderPairs), false when the callback
// is not a function, and true when it threw.
function dispatch(kind, id, a0, a1, a2, a3, a4, a5, a6, a7, a8) {
  const state = parsers.get(id);
  if (state === undefined) return false;
  const object = state.object;
  switch (kind) {
    case kCallMessageBegin: {
      const cb = object[kOnMessageBegin];
      if (typeof cb !== 'function') return false;
      try {
        ReflectApply(cb, object, []);
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
      return 0;
    }
    case kCallHeaders: {
      // Flush: the headers so far, and the URL.
      const cb = object[kOnHeaders];
      if (typeof cb !== 'function') return false;
      try {
        ReflectApply(cb, object, [a0, a1]);
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
      return 0;
    }
    case kCacheHeadersComplete:
      return typeof cachedCallback(state, kOnHeadersComplete) === 'function' ? 1 : 0;
    case kCallHeadersComplete: {
      const cb = cachedCallback(state, kOnHeadersComplete);
      if (typeof cb !== 'function') return false;
      // versionMajor, versionMinor, headers, method, url, statusCode,
      // statusMessage, upgrade, shouldKeepAlive; the native sends null for
      // those that are undefined.
      let result;
      try {
        result = ReflectApply(cb, object, [
          a0, a1,
          a2 === null ? undefined : a2,
          a3 === null ? undefined : a3,
          a4 === null ? undefined : a4,
          a5 === null ? undefined : a5,
          a6 === null ? undefined : a6,
          a7, a8,
        ]);
        return integerValue(result);
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
    }
    case kCallBody: {
      const cb = cachedCallback(state, kOnBody);
      if (typeof cb !== 'function') return false;
      const buffer = new FastBuffer(TypedArrayPrototypeGetBuffer(a0), TypedArrayPrototypeGetByteOffset(a0),
                                    TypedArrayPrototypeGetByteLength(a0));
      try {
        ReflectApply(cb, object, [buffer]);
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
      return 0;
    }
    case kCallMessageComplete: {
      const cb = cachedCallback(state, kOnMessageComplete);
      if (typeof cb !== 'function') return false;
      try {
        ReflectApply(cb, object, []);
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
      return 0;
    }
    case kReadMaxHeaderPairs: {
      let value;
      try {
        value = object.maxHeaderPairs;
      } catch (e) {
        callbackThrew(state, e);
        return true;
      }
      if (typeof value !== 'number' || !(value > 0)) return 0;
      return value;
    }
  }
  return false;
}
native('dispatch', dispatch);

// Parser::Execute for data (undefined for Finish, as for a null pointer)
// and its JavaScript result: the bytes parsed, a parse error, or
// undefined.
function execute(state, bytes, consumed) {
  const frame = { __proto__: null, consumed, threw: false, exception: undefined };
  const outerFrame = state.frame;
  const outerCurrent = state.current;
  state.frame = frame;
  // A callback can run JS that executes the parser again, for example by
  // pushing data into the socket synchronously. Restore the caller's
  // buffer afterwards so that its own callbacks are checked against it.
  state.current = bytes;
  let result;
  try {
    result = bytes === undefined ? native('finish', state.id) : native('execute', state.id, bytes);
  } finally {
    state.frame = outerFrame;
    state.current = outerCurrent;
  }
  if (frame.threw) throw frame.exception;
  if (result === null || result === undefined) return undefined;
  if (typeof result === 'number') return result;
  // The parse error: [bytesParsed, code, reason].
  const e = new Error('Parse Error');
  e.bytesParsed = result[0];
  e.code = result[1];
  e.reason = result[2];
  return e;
}

// The parser's StreamListener (OnStreamRead), which consume() pushes.
function streamListener(state) {
  return {
    __proto__: null,
    allocSize: kAllocBufferSize,
    onRead(nread, bytes) {
      if (nread < 0) {
        base.passReadErrorToPreviousListener(state.stream, this, nread);
        return;
      }
      // Ignore, empty reads have special meaning in http parser
      if (nread === 0) return;
      const ret = execute(state, bytes, true);
      // Exception
      if (ret === undefined) return;
      const object = state.object;
      const cb = object[kOnExecute];
      if (typeof cb !== 'function') return;
      // Hooks for GetCurrentBuffer
      const outerCurrent = state.current;
      state.current = bytes;
      try {
        ReflectApply(cb, object, [ret]);
      } catch (e) {
        reportException(e);
      }
      state.current = outerCurrent;
    },
  };
}

// The class HTTPParser (Parser::New).
function HTTPParser() {
  assert(new.target !== undefined, 'HTTPParser must be called with new');
  const id = native('new');
  const state = {
    __proto__: null,
    id,
    object: this,
    // CachedCallback's internal fields, by the callbacks' indices.
    cached: [undefined, undefined, undefined, undefined, undefined],
    // current_buffer_: the data of the execute that runs, or of the
    // consumed read whose kOnExecute callback runs.
    current: undefined,
    // The execute that runs: whether it parses a consumed read, and the
    // exception a callback threw.
    frame: null,
    // stream_: the stream whose reads it consumes.
    stream: null,
    listener: undefined,
    // The provider of its AsyncWrap, which initialize() sets.
    provider: 0,
  };
  state.listener = streamListener(state);
  parserStates.set(this, state);
  parsers.set(id, state);
}

function clearCachedCallbacks(state) {
  state.cached[kOnHeadersComplete] = undefined;
  state.cached[kOnBody] = undefined;
  state.cached[kOnMessageComplete] = undefined;
}

defineTemplate(HTTPParser, base.AsyncWrap.prototype, (proto) => defineMethods(proto, {
  close() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    // delete parser
    parserStates.delete(this);
    parsers.delete(state.id);
    if (state.stream !== null) {
      base.removeStreamListener(state.stream, state.listener);
      state.stream = null;
    }
    native('close', state.id);
  },
  free() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    // Since the Parser destructor isn't going to run the destroy() callbacks
    // it needs to be triggered manually.
    base.setAsyncWrap(this, state.provider, -1);
    clearCachedCallbacks(state);
    native('free', state.id);
  },
  remove() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    native('remove', state.id);
  },
  // var bytesParsed = parser->execute(buffer);
  execute(buffer) {
    const state = parserStates.get(this);
    if (state === undefined) return undefined;
    return execute(state, bytesOf(buffer), false);
  },
  finish() {
    const state = parserStates.get(this);
    if (state === undefined) return undefined;
    return execute(state, undefined, false);
  },
  initialize(type, resource, maxHeaderSize, lenientFlags, connectionsList) {
    assert(isInt32(type));
    assert(isObject(resource));
    let maxHTTPHeaderSize = 0;
    if (arguments.length > 2) {
      assert(typeof maxHeaderSize === 'number');
      // static_cast<uint64_t>; the native takes larger numbers as the
      // largest.
      maxHTTPHeaderSize = maxHeaderSize >= 1 ? MathTrunc(maxHeaderSize) : 0;
    }
    if (maxHTTPHeaderSize === 0) {
      maxHTTPHeaderSize = getOptionValue('--max-http-header-size');
    }
    let flags = kLenientNone;
    if (arguments.length > 3) {
      assert(isInt32(lenientFlags));
      flags = lenientFlags;
    }
    let listID = 0;
    if (arguments.length > 4 && connectionsList !== null && connectionsList !== undefined) {
      assert(isObject(connectionsList));
      const listState = listStates.get(connectionsList);
      if (listState === undefined) return;
      listID = listState.id;
    }
    assert(type === HTTP_REQUEST || type === HTTP_RESPONSE);
    const state = parserStates.get(this);
    if (state === undefined) return;
    state.provider = type === HTTP_REQUEST ? PROVIDER_HTTPINCOMINGMESSAGE : PROVIDER_HTTPCLIENTREQUEST;
    base.setAsyncWrap(this, state.provider, 0);
    clearCachedCallbacks(state);
    native('initialize', state.id, type, maxHTTPHeaderSize, flags >>> 0, listID);
  },
  pause() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    native('pause', state.id);
  },
  resume() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    native('resume', state.id);
  },
  consume(stream) {
    const state = parserStates.get(this);
    if (state === undefined) return;
    assert(isObject(stream));
    // StreamBase::FromObject
    assert(base.handleState(stream) !== undefined);
    // PushStreamListener: a listener belongs to one stream at a time; a
    // stream that is gone has let go of it.
    if (state.stream !== null) {
      assert(base.handleState(state.stream) === undefined);
    }
    state.stream = stream;
    base.pushStreamListener(stream, state.listener);
  },
  unconsume() {
    const state = parserStates.get(this);
    if (state === undefined) return;
    // Already unconsumed
    if (state.stream === null) return;
    base.removeStreamListener(state.stream, state.listener);
    state.stream = null;
  },
  getCurrentBuffer() {
    const state = parserStates.get(this);
    if (state === undefined) return undefined;
    return copyBuffer(state.current);
  },
}));

// The constants of the class, in Node's order.
const parserConstants = {
  __proto__: null,
  REQUEST: HTTP_REQUEST,
  RESPONSE: HTTP_RESPONSE,
  kOnMessageBegin,
  kOnHeaders,
  kOnHeadersComplete,
  kOnBody,
  kOnMessageComplete,
  kOnExecute,
  kOnTimeout,
  kLenientNone,
  kLenientHeaders,
  kLenientChunkedLength,
  kLenientKeepAlive,
  kLenientTransferEncoding,
  kLenientVersion,
  kLenientDataAfterClose,
  kLenientOptionalLFAfterCR,
  kLenientOptionalCRLFAfterChunk,
  kLenientOptionalCRBeforeLF,
  kLenientSpacesAfterChunkSize,
  kLenientHeaderValueRelaxed,
  kLenientAll,
};
for (const name in parserConstants) {
  ObjectDefineProperty(HTTPParser, name, {
    __proto__: null, value: parserConstants[name], writable: true, enumerable: true, configurable: true,
  });
}

// ConnectionsList::New.
function ConnectionsList() {
  assert(new.target !== undefined, 'ConnectionsList must be called with new');
  const id = native('listNew');
  listStates.set(this, { __proto__: null, id });
  listRegistry.register(this, id);
}

// The parsers of a list, from the native's numbers.
function parserObjects(ids) {
  const result = [];
  for (let i = 0; i < ids.length; i++) {
    const state = parsers.get(ids[i]);
    if (state !== undefined) result[result.length] = state.object;
  }
  return result;
}

// Uint32::Value of a number: a small integer's bits, a larger number cast.
function uint32Value(value) {
  if (value === (value | 0) && value >= -1073741824 && value <= 1073741823) return value >>> 0;
  if (!(value > 0)) return 0;
  if (value >= 4294967295) return 4294967295;
  return value - (value % 1);
}

defineTemplate(ConnectionsList, Object.prototype, (proto) => defineMethods(proto, {
  all() {
    const state = listStates.get(this);
    if (state === undefined) return undefined;
    return parserObjects(native('listAll', state.id));
  },
  idle() {
    const state = listStates.get(this);
    if (state === undefined) return undefined;
    return parserObjects(native('listIdle', state.id));
  },
  active() {
    const state = listStates.get(this);
    if (state === undefined) return undefined;
    return parserObjects(native('listActive', state.id));
  },
  expired(headersTimeout, requestTimeout) {
    const state = listStates.get(this);
    if (state === undefined) return undefined;
    assert(typeof headersTimeout === 'number');
    assert(typeof requestTimeout === 'number');
    return parserObjects(native('listExpired', state.id, uint32Value(headersTimeout), uint32Value(requestTimeout)));
  },
}));

module.exports = {
  HTTPParser,
  ConnectionsList,
  methods: native('methods'),
  allMethods: native('allMethods'),
};


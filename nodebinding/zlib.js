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
// Ramune's internalBinding('zlib'): a port of Node.js v26.14.0's
// src/node_zlib.cc. The handle classes Zlib, BrotliEncoder, BrotliDecoder,
// ZstdCompress and ZstdDecompress have the methods of the C++
// CompressionStream template; the compression contexts they drive are Go's
// (zlib_node.go), reached through internalBinding('ramune').zlib by the id of
// the handle's context. An asynchronous write runs on a goroutine, as Node's
// runs on the thread pool, and its completion runs as a task of the event
// loop. The binding also holds zlib's constants (DefineZlibConstants), which
// internalBinding('constants').zlib returns.
'use strict';

const {
  DataViewPrototypeGetBuffer,
  DataViewPrototypeGetByteLength,
  DataViewPrototypeGetByteOffset,
  Error,
  FinalizationRegistry,
  FinalizationRegistryPrototypeRegister,
  FinalizationRegistryPrototypeUnregister,
  FunctionPrototypeCall,
  NumberIsSafeInteger,
  ObjectDefineProperty,
  RangeError,
  SafeMap,
  SafeWeakMap,
  TypeError,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeGetLength,
  TypedArrayPrototypeSet,
  Uint8Array,
} = primordials;

const {
  isArrayBufferView,
  isDataView,
  isUint32Array,
  isUint8Array,
} = require('internal/util/types');
const assert = require('internal/assert');

const ramune = internalBinding('ramune');
const natives = ramune.zlib;
const queueTask = ramune.queueTask;

// DefineZlibConstants, in its order.
const constants = { __proto__: null };
const constantEntries = [
  // Flush values.
  ['Z_NO_FLUSH', 0], ['Z_PARTIAL_FLUSH', 1], ['Z_SYNC_FLUSH', 2],
  ['Z_FULL_FLUSH', 3], ['Z_FINISH', 4], ['Z_BLOCK', 5],
  // Return codes for the compression/decompression functions.
  ['Z_OK', 0], ['Z_STREAM_END', 1], ['Z_NEED_DICT', 2], ['Z_ERRNO', -1],
  ['Z_STREAM_ERROR', -2], ['Z_DATA_ERROR', -3], ['Z_MEM_ERROR', -4],
  ['Z_BUF_ERROR', -5], ['Z_VERSION_ERROR', -6],
  // Compression levels.
  ['Z_NO_COMPRESSION', 0], ['Z_BEST_SPEED', 1], ['Z_BEST_COMPRESSION', 9],
  ['Z_DEFAULT_COMPRESSION', -1],
  // Compression strategies.
  ['Z_FILTERED', 1], ['Z_HUFFMAN_ONLY', 2], ['Z_RLE', 3], ['Z_FIXED', 4],
  ['Z_DEFAULT_STRATEGY', 0],
  ['ZLIB_VERNUM', natives.versionNum()],
  // node_zlib_mode.
  ['DEFLATE', 1], ['INFLATE', 2], ['GZIP', 3], ['GUNZIP', 4],
  ['DEFLATERAW', 5], ['INFLATERAW', 6], ['UNZIP', 7],
  ['BROTLI_DECODE', 8], ['BROTLI_ENCODE', 9],
  ['ZSTD_DECOMPRESS', 11], ['ZSTD_COMPRESS', 10],
  // Option ranges and defaults.
  ['Z_MIN_WINDOWBITS', 8], ['Z_MAX_WINDOWBITS', 15], ['Z_DEFAULT_WINDOWBITS', 15],
  ['Z_MIN_CHUNK', 64], ['Z_MAX_CHUNK', Infinity], ['Z_DEFAULT_CHUNK', 16 * 1024],
  ['Z_MIN_MEMLEVEL', 1], ['Z_MAX_MEMLEVEL', 9], ['Z_DEFAULT_MEMLEVEL', 8],
  ['Z_MIN_LEVEL', -1], ['Z_MAX_LEVEL', 9], ['Z_DEFAULT_LEVEL', -1],
  // Brotli.
  ['BROTLI_OPERATION_PROCESS', 0], ['BROTLI_OPERATION_FLUSH', 1],
  ['BROTLI_OPERATION_FINISH', 2], ['BROTLI_OPERATION_EMIT_METADATA', 3],
  ['BROTLI_PARAM_MODE', 0], ['BROTLI_MODE_GENERIC', 0], ['BROTLI_MODE_TEXT', 1],
  ['BROTLI_MODE_FONT', 2], ['BROTLI_DEFAULT_MODE', 0],
  ['BROTLI_PARAM_QUALITY', 1], ['BROTLI_MIN_QUALITY', 0], ['BROTLI_MAX_QUALITY', 11],
  ['BROTLI_DEFAULT_QUALITY', 11],
  ['BROTLI_PARAM_LGWIN', 2], ['BROTLI_MIN_WINDOW_BITS', 10], ['BROTLI_MAX_WINDOW_BITS', 24],
  ['BROTLI_LARGE_MAX_WINDOW_BITS', 30], ['BROTLI_DEFAULT_WINDOW', 22],
  ['BROTLI_PARAM_LGBLOCK', 3], ['BROTLI_MIN_INPUT_BLOCK_BITS', 16],
  ['BROTLI_MAX_INPUT_BLOCK_BITS', 24],
  ['BROTLI_PARAM_DISABLE_LITERAL_CONTEXT_MODELING', 4], ['BROTLI_PARAM_SIZE_HINT', 5],
  ['BROTLI_PARAM_LARGE_WINDOW', 6], ['BROTLI_PARAM_NPOSTFIX', 7], ['BROTLI_PARAM_NDIRECT', 8],
  ['BROTLI_DECODER_RESULT_ERROR', 0], ['BROTLI_DECODER_RESULT_SUCCESS', 1],
  ['BROTLI_DECODER_RESULT_NEEDS_MORE_INPUT', 2], ['BROTLI_DECODER_RESULT_NEEDS_MORE_OUTPUT', 3],
  ['BROTLI_DECODER_PARAM_DISABLE_RING_BUFFER_REALLOCATION', 0],
  ['BROTLI_DECODER_PARAM_LARGE_WINDOW', 1],
  ['BROTLI_DECODER_NO_ERROR', 0], ['BROTLI_DECODER_SUCCESS', 1],
  ['BROTLI_DECODER_NEEDS_MORE_INPUT', 2], ['BROTLI_DECODER_NEEDS_MORE_OUTPUT', 3],
  ['BROTLI_DECODER_ERROR_FORMAT_EXUBERANT_NIBBLE', -1],
  ['BROTLI_DECODER_ERROR_FORMAT_RESERVED', -2],
  ['BROTLI_DECODER_ERROR_FORMAT_EXUBERANT_META_NIBBLE', -3],
  ['BROTLI_DECODER_ERROR_FORMAT_SIMPLE_HUFFMAN_ALPHABET', -4],
  ['BROTLI_DECODER_ERROR_FORMAT_SIMPLE_HUFFMAN_SAME', -5],
  ['BROTLI_DECODER_ERROR_FORMAT_CL_SPACE', -6],
  ['BROTLI_DECODER_ERROR_FORMAT_HUFFMAN_SPACE', -7],
  ['BROTLI_DECODER_ERROR_FORMAT_CONTEXT_MAP_REPEAT', -8],
  ['BROTLI_DECODER_ERROR_FORMAT_BLOCK_LENGTH_1', -9],
  ['BROTLI_DECODER_ERROR_FORMAT_BLOCK_LENGTH_2', -10],
  ['BROTLI_DECODER_ERROR_FORMAT_TRANSFORM', -11],
  ['BROTLI_DECODER_ERROR_FORMAT_DICTIONARY', -12],
  ['BROTLI_DECODER_ERROR_FORMAT_WINDOW_BITS', -13],
  ['BROTLI_DECODER_ERROR_FORMAT_PADDING_1', -14],
  ['BROTLI_DECODER_ERROR_FORMAT_PADDING_2', -15],
  ['BROTLI_DECODER_ERROR_FORMAT_DISTANCE', -16],
  ['BROTLI_DECODER_ERROR_FORMAT_BLOCK_SWITCH', -17],
  ['BROTLI_DECODER_ERROR_COMPOUND_DICTIONARY', -18],
  ['BROTLI_DECODER_ERROR_DICTIONARY_NOT_SET', -19],
  ['BROTLI_DECODER_ERROR_INVALID_ARGUMENTS', -20],
  ['BROTLI_DECODER_ERROR_ALLOC_CONTEXT_MODES', -21],
  ['BROTLI_DECODER_ERROR_ALLOC_TREE_GROUPS', -22],
  ['BROTLI_DECODER_ERROR_ALLOC_CONTEXT_MAP', -25],
  ['BROTLI_DECODER_ERROR_ALLOC_RING_BUFFER_1', -26],
  ['BROTLI_DECODER_ERROR_ALLOC_RING_BUFFER_2', -27],
  ['BROTLI_DECODER_ERROR_ALLOC_BLOCK_TYPE_TREES', -30],
  ['BROTLI_DECODER_ERROR_UNREACHABLE', -31],
  // Zstd.
  ['ZSTD_e_continue', 0], ['ZSTD_e_flush', 1], ['ZSTD_e_end', 2],
  ['ZSTD_fast', 1], ['ZSTD_dfast', 2], ['ZSTD_greedy', 3], ['ZSTD_lazy', 4],
  ['ZSTD_lazy2', 5], ['ZSTD_btlazy2', 6], ['ZSTD_btopt', 7], ['ZSTD_btultra', 8],
  ['ZSTD_btultra2', 9],
  ['ZSTD_c_compressionLevel', 100], ['ZSTD_c_windowLog', 101], ['ZSTD_c_hashLog', 102],
  ['ZSTD_c_chainLog', 103], ['ZSTD_c_searchLog', 104], ['ZSTD_c_minMatch', 105],
  ['ZSTD_c_targetLength', 106], ['ZSTD_c_strategy', 107],
  ['ZSTD_c_enableLongDistanceMatching', 160], ['ZSTD_c_ldmHashLog', 161],
  ['ZSTD_c_ldmMinMatch', 162], ['ZSTD_c_ldmBucketSizeLog', 163],
  ['ZSTD_c_ldmHashRateLog', 164],
  ['ZSTD_c_contentSizeFlag', 200], ['ZSTD_c_checksumFlag', 201], ['ZSTD_c_dictIDFlag', 202],
  ['ZSTD_c_nbWorkers', 400], ['ZSTD_c_jobSize', 401], ['ZSTD_c_overlapLog', 402],
  ['ZSTD_d_windowLogMax', 100],
  ['ZSTD_CLEVEL_DEFAULT', 3],
  ['ZSTD_error_no_error', 0], ['ZSTD_error_GENERIC', 1], ['ZSTD_error_prefix_unknown', 10],
  ['ZSTD_error_version_unsupported', 12], ['ZSTD_error_frameParameter_unsupported', 14],
  ['ZSTD_error_frameParameter_windowTooLarge', 16], ['ZSTD_error_corruption_detected', 20],
  ['ZSTD_error_checksum_wrong', 22], ['ZSTD_error_literals_headerWrong', 24],
  ['ZSTD_error_dictionary_corrupted', 30], ['ZSTD_error_dictionary_wrong', 32],
  ['ZSTD_error_dictionaryCreation_failed', 34], ['ZSTD_error_parameter_unsupported', 40],
  ['ZSTD_error_parameter_combination_unsupported', 41],
  ['ZSTD_error_parameter_outOfBound', 42], ['ZSTD_error_tableLog_tooLarge', 44],
  ['ZSTD_error_maxSymbolValue_tooLarge', 46], ['ZSTD_error_maxSymbolValue_tooSmall', 48],
  ['ZSTD_error_stabilityCondition_notRespected', 50], ['ZSTD_error_stage_wrong', 60],
  ['ZSTD_error_init_missing', 62], ['ZSTD_error_memory_allocation', 64],
  ['ZSTD_error_workSpace_tooSmall', 66], ['ZSTD_error_dstSize_tooSmall', 70],
  ['ZSTD_error_srcSize_wrong', 72], ['ZSTD_error_dstBuffer_null', 74],
  ['ZSTD_error_noForwardProgress_destFull', 80],
  ['ZSTD_error_noForwardProgress_inputEmpty', 82],
];
for (let i = 0; i < constantEntries.length; i++) {
  // NODE_DEFINE_CONSTANT: read-only and not deletable.
  ObjectDefineProperty(constants, constantEntries[i][0], {
    __proto__: null,
    value: constantEntries[i][1],
    writable: false,
    enumerable: true,
    configurable: false,
  });
}

const {
  Z_NO_FLUSH, Z_PARTIAL_FLUSH, Z_SYNC_FLUSH, Z_FULL_FLUSH, Z_FINISH, Z_BLOCK,
  Z_MIN_WINDOWBITS, Z_MAX_WINDOWBITS, Z_MIN_LEVEL, Z_MAX_LEVEL,
  Z_MIN_MEMLEVEL, Z_MAX_MEMLEVEL, Z_FILTERED, Z_HUFFMAN_ONLY, Z_RLE, Z_FIXED,
  Z_DEFAULT_STRATEGY, INFLATE, GUNZIP, UNZIP,
} = constants;

// An error as node_errors.h's THROW_ERR_* makes it: the plain message, and
// the code as a property.
function cppError(Constructor, code, message) {
  const error = new Constructor(message);
  error.code = code;
  return error;
}

// The bytes of an ArrayBufferView, as a Uint8Array over the same memory.
function viewBytes(view) {
  if (isUint8Array(view)) return view;
  if (isDataView(view)) {
    return new Uint8Array(DataViewPrototypeGetBuffer(view),
                          DataViewPrototypeGetByteOffset(view),
                          DataViewPrototypeGetByteLength(view));
  }
  return new Uint8Array(TypedArrayPrototypeGetBuffer(view),
                        TypedArrayPrototypeGetByteOffset(view),
                        TypedArrayPrototypeGetByteLength(view));
}

function isWithinBounds(off, len, max) {
  // Buffer::IsWithinBounds, for uint32 offsets and lengths.
  return off <= max && len <= max - off;
}

// The state of each handle: what the C++ CompressionStream object holds.
const handleStates = new SafeWeakMap();
// The handles whose asynchronous write is running, by context id.
const writesInProgress = new SafeMap();
// A handle that is collected without close() releases its context, as a
// collected C++ handle does in its destructor.
const contextRegistry = new FinalizationRegistry((id) => natives.close(id));

class HandleState {
  constructor(id, mode) {
    this.id = id;
    // The context's mode, which ZlibContext::Init's checks read.
    this.mode = mode;
    this.initDone = false;
    this.writeInProgress = false;
    this.pendingClose = false;
    this.closed = false;
    this.writeResult = null;
    this.writeCallback = null;
    // The output space of the write running.
    this.out = null;
    this.outOff = 0;
    // The input the last write left unconsumed: its buffer, the offset in
    // that buffer where it starts, and its length.
    this.restBuffer = null;
    this.restStart = 0;
    this.restLength = 0;
  }
}

function newHandle(handle, mode) {
  const id = natives.new(mode);
  const state = new HandleState(id, mode);
  handleStates.set(handle, state);
  FinalizationRegistryPrototypeRegister(contextRegistry, handle, id, handle);
}

// ASSIGN_OR_RETURN_UNWRAP.
function stateOf(handle) {
  return handleStates.get(handle);
}

// InitStream.
function initStream(state, writeResult, writeCallback) {
  state.writeResult = writeResult;
  state.writeCallback = writeCallback;
  state.initDone = true;
}

// write(flush, in, in_off, in_len, out, out_off, out_len): the arguments'
// checks of CompressionStream::Write.
function write(handle, async, flush, input, inOff, inLen, out, outOff, outLen) {
  const state = stateOf(handle);
  if (state === undefined) return;
  assert(flush !== undefined, 'must provide flush value');
  flush >>>= 0;
  if (flush !== Z_NO_FLUSH &&
      flush !== Z_PARTIAL_FLUSH &&
      flush !== Z_SYNC_FLUSH &&
      flush !== Z_FULL_FLUSH &&
      flush !== Z_FINISH &&
      flush !== Z_BLOCK) {
    assert(false, 'Invalid flush value');
  }

  let inArg = null;
  let inBuffer = null;
  let inStart = 0;
  if (input === null) {
    // just a flush
    inLen = 0;
  } else {
    assert(isArrayBufferView(input));
    inOff >>>= 0;
    inLen >>>= 0;
    const bytes = viewBytes(input);
    if (!isWithinBounds(inOff, inLen, TypedArrayPrototypeGetByteLength(bytes))) {
      throw cppError(RangeError, 'ERR_OUT_OF_RANGE', 'input buffer is out of bounds');
    }
    inBuffer = TypedArrayPrototypeGetBuffer(bytes);
    inStart = TypedArrayPrototypeGetByteOffset(bytes) + inOff;
    if (inLen !== 0 && inBuffer === state.restBuffer &&
        inStart === state.restStart && inLen === state.restLength) {
      // The rest of the input of the last write: the context still has it.
      inArg = true;
    } else {
      inArg = new Uint8Array(inBuffer, inStart, inLen);
    }
  }

  assert(isArrayBufferView(out));
  outOff >>>= 0;
  outLen >>>= 0;
  const outBytes = viewBytes(out);
  if (!isWithinBounds(outOff, outLen, TypedArrayPrototypeGetByteLength(outBytes))) {
    throw cppError(RangeError, 'ERR_OUT_OF_RANGE', 'output buffer is out of bounds');
  }

  assert(state.initDone, 'write before init');
  assert(!state.closed, 'already finalized');
  assert(state.writeInProgress === false);
  assert(state.pendingClose === false);
  state.writeInProgress = true;
  state.out = outBytes;
  state.outOff = outOff;
  state.restBuffer = inBuffer;
  state.restStart = inStart;
  state.restLength = inLen;

  if (!async) {
    // sync version
    natives.writeSync(state.id, flush, inArg, outLen);
    const result = syncResult;
    takeResult(state, result);
    if (checkError(handle, state, result)) {
      updateWriteResult(state, result);
      state.writeInProgress = false;
    }
    return;
  }

  // async version
  writesInProgress.set(state.id, handle);
  natives.write(state.id, flush, inArg, outLen);
}

// What a write left: the input it did not consume, the output space it did
// not use, the output it wrote (null for none) and its error (message null
// for none).
class WriteResult {
  constructor() {
    this.availIn = 0;
    this.availOut = 0;
    this.output = null;
    this.message = null;
    this.code = null;
    this.errno = 0;
  }

  set(availIn, availOut, output, message, code, errno) {
    this.availIn = availIn;
    this.availOut = availOut;
    this.output = output;
    this.message = message;
    this.code = code;
    this.errno = errno;
  }
}

// The result of the synchronous write running, which the natives report
// before writeSync returns.
const syncResult = new WriteResult();

// The result of every write. An asynchronous write's completes as a task:
// AfterThreadPoolWork.
natives.onWrite(function writeDone(id, availIn, availOut, output, message, code, errno) {
  const handle = writesInProgress.get(id);
  if (handle === undefined) {
    syncResult.set(availIn, availOut, output, message, code, errno);
    return;
  }
  writesInProgress.delete(id);
  const result = new WriteResult();
  result.set(availIn, availOut, output, message, code, errno);
  queueTask(() => afterThreadPoolWork(handle, result));
});

// What the context's write wrote, and the input it left: zlib writes into the
// output buffer during the write itself.
function takeResult(state, result) {
  if (result.output !== null) {
    TypedArrayPrototypeSet(state.out, result.output, state.outOff);
    result.output = null;
  }
  state.out = null;
  const availIn = result.availIn;
  if (availIn === 0) {
    state.restBuffer = null;
  } else {
    state.restStart += state.restLength - availIn;
    state.restLength = availIn;
  }
}

// UpdateWriteResult.
function updateWriteResult(state, result) {
  state.writeResult[0] = result.availOut;
  state.writeResult[1] = result.availIn;
}

// CheckError.
function checkError(handle, state, result) {
  if (result.message === null) return true;
  emitError(handle, state, result.message, result.errno, result.code);
  return false;
}

// EmitError: the handle's onerror(message, errno, code).
function emitError(handle, state, message, errno, code) {
  const onerror = handle.onerror;
  if (typeof onerror === 'function') {
    FunctionPrototypeCall(onerror, handle, message, errno, code);
  }
  // no hope of rescue.
  state.writeInProgress = false;
  if (state.pendingClose) close(handle, state);
}

// The error of an initialization or parameter call: [message, code, errno].
function emitCallError(handle, state, error) {
  emitError(handle, state, error[0], error[2], error[1]);
}

function afterThreadPoolWork(handle, result) {
  const state = stateOf(handle);
  assert(state.initDone, 'close before init');
  state.writeInProgress = false;
  takeResult(state, result);
  if (!checkError(handle, state, result)) return;
  updateWriteResult(state, result);
  // call the write() cb
  FunctionPrototypeCall(state.writeCallback, handle);
  if (state.pendingClose) close(handle, state);
}

// Close.
function close(handle, state) {
  if (state.writeInProgress) {
    state.pendingClose = true;
    return;
  }
  state.pendingClose = false;
  state.closed = true;
  assert(state.initDone, 'close before init');
  state.restBuffer = null;
  natives.close(state.id);
  FinalizationRegistryPrototypeUnregister(contextRegistry, handle);
}


class CompressionStream {
  write(flush, input, inOff, inLen, out, outOff, outLen) {
    write(this, true, flush, input, inOff, inLen, out, outOff, outLen);
  }

  writeSync(flush, input, inOff, inLen, out, outOff, outLen) {
    write(this, false, flush, input, inOff, inLen, out, outOff, outLen);
  }

  close() {
    const state = stateOf(this);
    if (state === undefined) return;
    close(this, state);
  }

  reset() {
    const state = stateOf(this);
    if (state === undefined) return;
    if (state.writeInProgress) {
      throw new Error('Cannot reset zlib stream while a write is in progress');
    }
    state.restBuffer = null;
    const error = natives.reset(state.id);
    if (error !== null && error !== undefined) emitCallError(this, state, error);
  }
}

class Zlib extends CompressionStream {
  constructor(mode) {
    super();
    assert(typeof mode === 'number' && (mode | 0) === mode);
    newHandle(this, mode);
  }

  // init(windowBits, level, memLevel, strategy, writeResult, writeCallback,
  // dictionary[, rejectGarbageAfterEnd])
  init(windowBits, level, memLevel, strategy, writeResult, writeCallback, dictionary, rejectGarbageAfterEnd) {
    assert((arguments.length === 7 || arguments.length === 8),
           'init(windowBits, level, memLevel, strategy, writeResult, writeCallback, dictionary[, rejectGarbageAfterEnd])');
    const state = stateOf(this);
    if (state === undefined) return;
    const mode = state.mode;

    // windowBits is special. On the compression side, 0 is an invalid value.
    // But on the decompression side, a value of 0 for windowBits tells zlib
    // to use the window size in the zlib header of the compressed stream.
    windowBits >>>= 0;
    level |= 0;
    memLevel >>>= 0;
    strategy >>>= 0;

    assert(isUint32Array(writeResult));
    assert(TypedArrayPrototypeGetLength(writeResult) >= 2);
    assert(typeof writeCallback === 'function');

    let dictionaryBytes = null;
    if (isArrayBufferView(dictionary)) dictionaryBytes = viewBytes(dictionary);

    let reject = false;
    if (arguments.length === 8) {
      assert(typeof rejectGarbageAfterEnd === 'boolean');
      reject = rejectGarbageAfterEnd;
    }

    initStream(state, writeResult, writeCallback);

    // ZlibContext::Init's checks.
    if (!((windowBits === 0) && (mode === INFLATE || mode === GUNZIP || mode === UNZIP))) {
      assert(windowBits >= Z_MIN_WINDOWBITS && windowBits <= Z_MAX_WINDOWBITS, 'invalid windowBits');
    }
    assert(level >= Z_MIN_LEVEL && level <= Z_MAX_LEVEL, 'invalid compression level');
    assert(memLevel >= Z_MIN_MEMLEVEL && memLevel <= Z_MAX_MEMLEVEL, 'invalid memlevel');
    assert(strategy === Z_FILTERED || strategy === Z_HUFFMAN_ONLY ||
           strategy === Z_RLE || strategy === Z_FIXED ||
           strategy === Z_DEFAULT_STRATEGY, 'invalid strategy');
    natives.initZlib(state.id, windowBits, level, memLevel, strategy, reject, dictionaryBytes);
  }

  params(level, strategy) {
    assert(arguments.length === 2, 'params(level, strategy)');
    const state = stateOf(this);
    if (state === undefined) return;
    const error = natives.params(state.id, level | 0, strategy | 0);
    if (error !== null && error !== undefined) emitCallError(this, state, error);
  }
}

function initParams(handle, state, params, setParam, message) {
  assert(isUint32Array(params));
  const length = TypedArrayPrototypeGetLength(params);
  for (let i = 0; i < length; i++) {
    if (params[i] === 0xFFFFFFFF) continue;
    const error = setParam(state.id, i, params[i]);
    if (error !== null && error !== undefined) {
      emitCallError(handle, state, error);
      throw cppError(Error, 'ERR_ZLIB_INITIALIZATION_FAILED', message ?? error[0]);
    }
  }
}

function brotliInit(handle, args) {
  const state = stateOf(handle);
  if (state === undefined) return;
  assert((args.length === 3 || args.length === 4),
         'init(params, writeResult, writeCallback[, dictionary])');
  assert(isUint32Array(args[1]));
  assert(TypedArrayPrototypeGetLength(args[1]) >= 2);
  assert(typeof args[2] === 'function');
  initStream(state, args[1], args[2]);

  let dictionary = null;
  if (args.length === 4 && args[3] !== undefined) {
    if (!isArrayBufferView(args[3])) {
      throw cppError(TypeError, 'ERR_INVALID_ARG_TYPE',
                     'dictionary must be an ArrayBufferView if provided');
    }
    dictionary = viewBytes(args[3]);
  }

  const error = natives.initBrotli(state.id, dictionary);
  if (error !== null && error !== undefined) {
    emitCallError(handle, state, error);
    throw cppError(Error, 'ERR_ZLIB_INITIALIZATION_FAILED', 'Initialization failed');
  }
  initParams(handle, state, args[0], natives.setParam, 'Initialization failed');
}

class BrotliEncoder extends CompressionStream {
  constructor(mode) {
    super();
    assert(typeof mode === 'number' && (mode | 0) === mode);
    newHandle(this, mode);
  }

  // init(params, writeResult, writeCallback[, dictionary])
  init(...args) {
    brotliInit(this, args);
  }

  // Currently a no-op, and not accessed from JS land.
  params() {}
}

class BrotliDecoder extends CompressionStream {
  constructor(mode) {
    super();
    assert(typeof mode === 'number' && (mode | 0) === mode);
    newHandle(this, mode);
  }

  // init(params, writeResult, writeCallback[, dictionary])
  init(...args) {
    brotliInit(this, args);
  }

  // Currently a no-op, and not accessed from JS land.
  params() {}
}

function zstdInit(handle, args) {
  assert((args.length >= 4 && args.length <= 6),
         'init(params, pledgedSrcSize, writeResult, writeCallback[, dictionary[, rejectGarbageAfterEnd]])');
  const state = stateOf(handle);
  if (state === undefined) return;
  assert(isUint32Array(args[2]));
  assert(TypedArrayPrototypeGetLength(args[2]) >= 2);
  assert(typeof args[3] === 'function');
  initStream(state, args[2], args[3]);

  // ZSTD_CONTENTSIZE_UNKNOWN.
  let pledgedSrcSize = -1;
  if (args[1] !== undefined) {
    if (typeof args[1] !== 'number') {
      throw cppError(TypeError, 'ERR_INVALID_ARG_TYPE', 'pledgedSrcSize must be a number');
    }
    if (!NumberIsSafeInteger(args[1])) {
      throw cppError(RangeError, 'ERR_OUT_OF_RANGE', 'pledgedSrcSize must be a safe integer');
    }
    if (args[1] < 0) {
      throw cppError(RangeError, 'ERR_OUT_OF_RANGE', 'pledgedSrcSize must be non-negative');
    }
    pledgedSrcSize = args[1];
  }

  let dictionary = null;
  if (args.length >= 5 && args[4] !== undefined) {
    if (!isArrayBufferView(args[4])) {
      throw cppError(TypeError, 'ERR_INVALID_ARG_TYPE',
                     'dictionary must be an ArrayBufferView if provided');
    }
    dictionary = viewBytes(args[4]);
  }

  let reject = false;
  if (args.length === 6) {
    assert(typeof args[5] === 'boolean');
    reject = args[5];
  }

  const error = natives.initZstd(state.id, pledgedSrcSize, dictionary, reject);
  if (error !== null && error !== undefined) {
    emitCallError(handle, state, error);
    throw cppError(Error, 'ERR_ZLIB_INITIALIZATION_FAILED', error[0]);
  }
  initParams(handle, state, args[0], natives.setParam, undefined);
}

class ZstdCompress extends CompressionStream {
  constructor() {
    super();
    newHandle(this, constants.ZSTD_COMPRESS);
  }

  // init(params, pledgedSrcSize, writeResult, writeCallback[, dictionary[,
  // rejectGarbageAfterEnd]])
  init(...args) {
    zstdInit(this, args);
  }

  // Currently a no-op, and not accessed from JS land.
  params() {}
}

class ZstdDecompress extends CompressionStream {
  constructor() {
    super();
    newHandle(this, constants.ZSTD_DECOMPRESS);
  }

  // init(params, pledgedSrcSize, writeResult, writeCallback[, dictionary[,
  // rejectGarbageAfterEnd]])
  init(...args) {
    zstdInit(this, args);
  }

  // Currently a no-op, and not accessed from JS land.
  params() {}
}

// crc32(data, value) and crc32c(data, value): data is a string, whose UTF-8
// bytes are summed, or an ArrayBufferView.
function crc32(data, value) {
  assert(isArrayBufferView(data) || typeof data === 'string');
  assert(typeof value === 'number' && value >>> 0 === value);
  return natives.crc32(typeof data === 'string' ? data : viewBytes(data), value);
}

function crc32c(data, value) {
  assert(isArrayBufferView(data) || typeof data === 'string');
  assert(typeof value === 'number' && value >>> 0 === value);
  return natives.crc32c(typeof data === 'string' ? data : viewBytes(data), value);
}

module.exports = {
  Zlib,
  BrotliEncoder,
  BrotliDecoder,
  ZstdCompress,
  ZstdDecompress,
  crc32,
  crc32c,
  constants,
};

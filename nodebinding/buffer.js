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
// Ramune's internalBinding('buffer'): a port of Node.js v26.14.0's
// src/node_buffer.cc. Argument checks, results and errors follow the C++
// functions, including the errors Node throws from C++ (plain errors with a
// `code` property). Each function reads only primordials and its arguments.
//
// src/node_buffer.cc carries this notice:
//
// Copyright Joyent, Inc. and other Node contributors.
//
// Permission is hereby granted, free of charge, to any person obtaining a
// copy of this software and associated documentation files (the
// "Software"), to deal in the Software without restriction, including
// without limitation the rights to use, copy, modify, merge, publish,
// distribute, sublicense, and/or sell copies of the Software, and to permit
// persons to whom the Software is furnished to do so, subject to the
// following conditions:
//
// The above copyright notice and this permission notice shall be included
// in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS
// OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
// MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
// NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
// DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
// USE OR OTHER DEALINGS IN THE SOFTWARE.
'use strict';

const {
  ArrayBuffer,
  ArrayBufferIsView,
  ArrayBufferPrototypeGetByteLength,
  MathFloor,
  MathMax,
  MathMin,
  MathTrunc,
  RangeError,
  TypeError,
  TypedArrayPrototypeCopyWithin,
  TypedArrayPrototypeFill,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeIndexOf,
  TypedArrayPrototypeLastIndexOf,
  TypedArrayPrototypeSet,
  TypedArrayPrototypeSlice,
  Uint8Array,
} = primordials;

const assert = require('internal/assert');

const sb = require('binding:string_bytes');
const {
  ASCII,
  UTF8,
  BASE64,
  UCS2,
  LATIN1,
  HEX,
  BASE64URL,
  natives,
  kNativeMin,
  kStringMaxLength,
  viewBytes,
  bytesWindow,
  isImmutable,
} = sb;
const { isArrayBuffer, isSharedArrayBuffer } = internalBinding('types');

// Errors thrown from C++ (node_errors.h): a native error with a `code`.
function cxxError(Ctor, code, message) {
  const err = new Ctor(message);
  err.code = code;
  return err;
}
function notBuffer() {
  return cxxError(TypeError, 'ERR_INVALID_ARG_TYPE', 'argument must be a buffer');
}
function notString() {
  return cxxError(TypeError, 'ERR_INVALID_ARG_TYPE', 'argument must be a string');
}
function indexOutOfRange() {
  return cxxError(RangeError, 'ERR_OUT_OF_RANGE', 'Index out of range');
}

// ParseArrayIndex: undefined gives the default; otherwise the integer value
// (ToNumber, which may run user code, truncated, NaN as 0). Returns -1 for a
// negative index, which the callers report as out of range.
function parseArrayIndex(arg, def) {
  if (arg === undefined) return def;
  const n = +arg;
  if (n !== n) return 0;
  const i = MathTrunc(n);
  return i < 0 ? -1 : i;
}

// Integer::Value of a number argument.
function integerValue(n) {
  return n !== n ? 0 : MathTrunc(n);
}

function byteLength(bytes) {
  return TypedArrayPrototypeGetByteLength(bytes);
}

// ---------------------------------------------------------------------------
// Slices: StringSlice<encoding>(buffer, start, end).

function makeSlice(encoding) {
  return function slice(buffer, start, end) {
    if (!ArrayBufferIsView(buffer)) throw notBuffer();
    const bytes = viewBytes(buffer);
    const length = byteLength(bytes);
    if (length === 0) return '';
    const s = parseArrayIndex(start, 0);
    if (s < 0) throw indexOutOfRange();
    const e = parseArrayIndex(end, length);
    if (e < 0) throw indexOutOfRange();
    if (e <= s) return '';
    if (e > length) throw indexOutOfRange();
    return sb.encode(bytes, s, e, encoding);
  };
}

// ---------------------------------------------------------------------------
// Writes: StringWrite<encoding> and SlowWriteString<encoding>, which behave
// the same for every argument JavaScript can pass.

function makeWrite(encoding) {
  return function write(buffer, string, offset, maxLength) {
    if (!ArrayBufferIsView(buffer)) throw notBuffer();
    if (typeof string !== 'string') throw notString();
    const bytes = viewBytes(buffer);
    const length = byteLength(bytes);
    const o = parseArrayIndex(offset, 0);
    if (o < 0) throw indexOutOfRange();
    if (o > length) {
      throw cxxError(RangeError, 'ERR_BUFFER_OUT_OF_BOUNDS', '"offset" is outside of buffer bounds');
    }
    let max = parseArrayIndex(maxLength, length - o);
    if (max < 0) throw indexOutOfRange();
    max = MathMin(length - o, max);
    if (max === 0) return 0;
    return sb.write(bytes, o, max, string, encoding);
  };
}

// ---------------------------------------------------------------------------
// Lengths.

function byteLengthUtf8(string) {
  return sb.utf8Length(string);
}

// Node's fast API version returns -1 when the string is not a flat one-byte
// string, and buffer.js then calls byteLengthUtf8; this one always answers.
function byteLengthUtf8Fast(string) {
  return sb.utf8Length(string);
}

// The bytes of a TypedArray, ArrayBuffer or SharedArrayBuffer.
function anyBytes(input) {
  if (isArrayBuffer(input)) {
    const n = ArrayBufferPrototypeGetByteLength(input);
    return n === 0 ? new Uint8Array(0) : new Uint8Array(input, 0, n);
  }
  if (isSharedArrayBuffer(input)) return sharedBytes(input);
  return viewBytes(input);
}

// The global SharedArrayBuffer may be the one NodeCompat installs on
// JavaScriptCore (sharedbuf_jsc.go), which the primordials predate: its own
// accessor gives the length. Typed arrays view its bytes as an
// ArrayBuffer's.
function sharedBytes(sab) {
  const n = internalBinding('ramune').sharedArrayBufferByteLength(sab);
  return n === 0 ? new Uint8Array(0) : new Uint8Array(sab, 0, n);
}

function stringLengthUtf8(input) {
  const bytes = anyBytes(input);
  return sb.utf16LengthOfUtf8(bytes, 0, byteLength(bytes));
}

function isUtf8(input) {
  const bytes = anyBytes(input);
  return sb.isUtf8Bytes(bytes, 0, byteLength(bytes));
}

function isAscii(input) {
  const bytes = anyBytes(input);
  return sb.isAsciiBytes(bytes, 0, byteLength(bytes));
}

function isLatin1(input) {
  return sb.isLatin1String(input);
}

// ---------------------------------------------------------------------------
// Compare.

function compareBytes(a, aStart, b, bStart, n) {
  if (natives !== undefined && n >= kNativeMin) {
    return natives.compare(bytesWindow(a, aStart, n), bytesWindow(b, bStart, n), n);
  }
  for (let i = 0; i < n; i++) {
    const x = a[aStart + i];
    const y = b[bStart + i];
    if (x !== y) return x < y ? -1 : 1;
  }
  return 0;
}

// normalizeCompareVal
function normalizeCompareVal(val, aLength, bLength) {
  if (val === 0) {
    if (aLength > bLength) return 1;
    if (aLength < bLength) return -1;
    return 0;
  }
  return val > 0 ? 1 : -1;
}

function compare(a, b) {
  if (!ArrayBufferIsView(a)) throw notBuffer();
  if (!ArrayBufferIsView(b)) throw notBuffer();
  const x = viewBytes(a);
  const y = viewBytes(b);
  const xLength = byteLength(x);
  const yLength = byteLength(y);
  const n = MathMin(xLength, yLength);
  return normalizeCompareVal(n > 0 ? compareBytes(x, 0, y, 0, n) : 0, xLength, yLength);
}

function compareOffset(source, target, targetStart, sourceStart, targetEnd, sourceEnd) {
  if (!ArrayBufferIsView(source)) throw notBuffer();
  if (!ArrayBufferIsView(target)) throw notBuffer();
  const src = viewBytes(source);
  const dst = viewBytes(target);
  const srcLength = byteLength(src);
  const dstLength = byteLength(dst);
  const ts = parseArrayIndex(targetStart, 0);
  if (ts < 0) throw indexOutOfRange();
  const ss = parseArrayIndex(sourceStart, 0);
  if (ss < 0) throw indexOutOfRange();
  const te = parseArrayIndex(targetEnd, dstLength);
  if (te < 0) throw indexOutOfRange();
  const se = parseArrayIndex(sourceEnd, srcLength);
  if (se < 0) throw indexOutOfRange();
  if (ss > srcLength) {
    throw cxxError(RangeError, 'ERR_OUT_OF_RANGE', 'The value of "sourceStart" is out of range.');
  }
  if (ts > dstLength) {
    throw cxxError(RangeError, 'ERR_OUT_OF_RANGE', 'The value of "targetStart" is out of range.');
  }
  const n = MathMin(MathMin(se - ss, te - ts), srcLength - ss);
  return normalizeCompareVal(n > 0 ? compareBytes(src, ss, dst, ts, n) : 0, se - ss, te - ts);
}

// ---------------------------------------------------------------------------
// Copy and fill.

// Callers have validated the arguments. Like V8's CopyArrayBufferBytes, it
// copies nothing into a detached or immutable buffer and returns 0.
function copy(source, target, targetStart, sourceStart, nb) {
  const src = viewBytes(source);
  const dst = viewBytes(target);
  if (byteLength(dst) === 0 || isImmutable(dst)) return 0;
  TypedArrayPrototypeSet(dst, bytesWindow(src, sourceStart, nb), targetStart);
  return nb;
}

function fill(buffer, value, start, end, encoding) {
  if (!ArrayBufferIsView(buffer)) throw notBuffer();
  const bytes = viewBytes(buffer);
  const length = byteLength(bytes);
  const s = parseArrayIndex(start, 0);
  if (s < 0) throw indexOutOfRange();
  const e = parseArrayIndex(end, 0);
  if (e < 0) throw indexOutOfRange();
  const fillLength = e - s;
  if (s > e || fillLength + s > length) return -2;

  let strLength;
  if (ArrayBufferIsView(value)) {
    const pattern = viewBytes(value);
    strLength = byteLength(pattern);
    const n = MathMin(strLength, fillLength);
    if (n > 0) TypedArrayPrototypeSet(bytes, bytesWindow(pattern, 0, n), s);
  } else if (typeof value !== 'string') {
    TypedArrayPrototypeFill(bytes, (value >>> 0) & 255, s, e);
    return;
  } else {
    const enc = sb.parseEncoding(encoding, UTF8);
    if (enc === UTF8 || enc === UCS2) {
      // The whole string is encoded and as much of it copied as fits, which
      // can end in the middle of a character.
      strLength = enc === UTF8 ? sb.utf8Length(value) : value.length * 2;
      if (strLength <= fillLength) {
        sb.write(bytes, s, strLength, value, enc);
      } else if (fillLength > 0) {
        const whole = new Uint8Array(strLength);
        sb.write(whole, 0, strLength, value, enc);
        TypedArrayPrototypeSet(bytes, bytesWindow(whole, 0, fillLength), s);
      }
    } else {
      strLength = sb.write(bytes, s, fillLength, value, enc);
    }
  }

  if (strLength >= fillLength) return;
  if (strLength === 0) return -1;
  let inThere = strLength;
  let at = s + strLength;
  while (inThere < fillLength - inThere) {
    TypedArrayPrototypeCopyWithin(bytes, at, s, s + inThere);
    at += inThere;
    inThere *= 2;
  }
  if (inThere < fillLength) TypedArrayPrototypeCopyWithin(bytes, at, s, s + fillLength - inThere);
}

// ---------------------------------------------------------------------------
// Search.

// IndexOfOffset: where an indexOf or lastIndexOf search starts, or -1.
function indexOfOffset(length, offset, needleLength, isForward) {
  if (offset < 0) {
    if (offset + length >= 0) return length + offset;
    if (isForward || needleLength === 0) return 0;
    return -1;
  }
  if (offset + needleLength <= length) return offset;
  if (needleLength === 0) return length;
  if (isForward) return -1;
  return length - 1;
}

function matchesAt(hay, at, needle, needleLength) {
  for (let j = 1; j < needleLength; j++) {
    if (hay[at + j] !== needle[j]) return false;
  }
  return true;
}

// nbytes::SearchString over bytes: the first match at or after start, or the
// last match at or before start, within hay[0, hayLength). Returns hayLength
// when there is none. Candidates are found with the intrinsic indexOf.
function search8(hay, hayLength, needle, needleLength, start, isForward) {
  if (hayLength < needleLength) return hayLength;
  const diff = hayLength - needleLength;
  const first = needle[0];
  if (natives !== undefined && hayLength >= kNativeMin && needleLength > 1) {
    const r = natives.indexOf(bytesWindow(hay, 0, hayLength), hayLength,
                              bytesWindow(needle, 0, needleLength), needleLength, start, isForward);
    return r < 0 ? hayLength : r;
  }
  if (isForward) {
    let at = start;
    while (at <= diff) {
      at = TypedArrayPrototypeIndexOf(hay, first, at);
      if (at === -1 || at > diff) return hayLength;
      if (matchesAt(hay, at, needle, needleLength)) return at;
      at++;
    }
    return hayLength;
  }
  let at = MathMin(start, diff);
  while (at >= 0) {
    at = TypedArrayPrototypeLastIndexOf(hay, first, at);
    if (at === -1) return hayLength;
    if (matchesAt(hay, at, needle, needleLength)) return at;
    at--;
  }
  return hayLength;
}

// nbytes::SearchString over 16-bit units: hay and needle are byte arrays read
// as little-endian units, and positions count units.
function search16(hay, hayUnits, needle, needleUnits, start, isForward) {
  if (hayUnits < needleUnits) return hayUnits;
  const diff = hayUnits - needleUnits;
  const n = needleUnits * 2;
  if (isForward) {
    for (let u = start; u <= diff; u++) {
      const at = TypedArrayPrototypeIndexOf(hay, needle[0], u * 2);
      if (at === -1) return hayUnits;
      if ((at & 1) !== 0) {
        u = (at - 1) / 2;
        continue;
      }
      u = at / 2;
      if (u > diff) return hayUnits;
      if (matchesAt(hay, at, needle, n)) return u;
    }
    return hayUnits;
  }
  for (let u = MathMin(start, diff); u >= 0; u--) {
    const at = TypedArrayPrototypeLastIndexOf(hay, needle[0], u * 2);
    if (at === -1) return hayUnits;
    if ((at & 1) !== 0) {
      u = (at + 1) / 2;
      continue;
    }
    u = at / 2;
    if (matchesAt(hay, at, needle, n)) return u;
  }
  return hayUnits;
}

// The direction is forward only for true (IsTrue in node_buffer.cc).
function indexOfString(buffer, needle, offset, encoding, isForward, end) {
  isForward = isForward === true;
  if (!ArrayBufferIsView(buffer)) throw notBuffer();
  const hay = viewBytes(buffer);
  const total = byteLength(hay);
  const haystackLength = encoding === UCS2 ? total - total % 2 : total;
  const needleLength = sb.size(needle, encoding);
  let searchEnd = MathMin(MathMax(integerValue(end), 0), haystackLength);
  if (encoding === UCS2) searchEnd -= searchEnd % 2;
  const optOffset = indexOfOffset(haystackLength, integerValue(offset), needleLength, isForward);
  if (needleLength === 0) return MathMin(optOffset, searchEnd);
  if (haystackLength === 0 || optOffset <= -1) return -1;
  let at = optOffset;
  if (!isForward && at >= searchEnd) {
    if (searchEnd === 0) return -1;
    at = searchEnd - 1;
  } else if (isForward && at >= searchEnd) {
    return -1;
  }
  if (encoding === UCS2 && isForward) {
    at += at % 2;
    if (at >= searchEnd) return -1;
  }
  if ((isForward && needleLength + at > searchEnd) || needleLength > searchEnd) return -1;

  let result;
  if (encoding === UCS2) {
    if (searchEnd < 2 || needle.length < 1) return -1;
    const units = new Uint8Array(needleLength);
    sb.write(units, 0, needleLength, needle, UCS2);
    result = search16(hay, searchEnd / 2, units, needle.length, MathFloor(at / 2), isForward) * 2;
  } else if (encoding === UTF8 || encoding === ASCII || encoding === LATIN1) {
    const bytes = new Uint8Array(needleLength);
    sb.write(bytes, 0, needleLength, needle, encoding === UTF8 ? UTF8 : LATIN1);
    result = search8(hay, searchEnd, bytes, needleLength, at, isForward);
  } else {
    result = searchEnd;
  }
  return result >= searchEnd ? -1 : result;
}

function indexOfBuffer(haystack, needle, offset, encoding, isForward, end) {
  isForward = isForward === true;
  if (!ArrayBufferIsView(haystack)) throw notBuffer();
  if (!ArrayBufferIsView(needle)) throw notBuffer();
  const hay = viewBytes(haystack);
  const pattern = viewBytes(needle);
  const haystackLength = byteLength(hay);
  const needleLength = byteLength(pattern);
  let searchEnd = MathMin(MathMax(integerValue(end), 0), haystackLength);
  if (encoding === UCS2) searchEnd -= searchEnd % 2;
  const optOffset = indexOfOffset(haystackLength, integerValue(offset), needleLength, isForward);
  if (needleLength === 0) return MathMin(optOffset, searchEnd);
  if (haystackLength === 0 || optOffset <= -1) return -1;
  let at = optOffset;
  if (!isForward && at >= searchEnd) {
    if (searchEnd === 0) return -1;
    at = searchEnd - 1;
  } else if (isForward && at >= searchEnd) {
    return -1;
  }
  if ((isForward && needleLength + at > searchEnd) || needleLength > searchEnd) return -1;

  let result;
  if (encoding === UCS2) {
    if (searchEnd < 2 || needleLength < 2) return -1;
    result = search16(hay, searchEnd / 2, pattern, MathFloor(needleLength / 2), MathFloor(at / 2), isForward) * 2;
  } else {
    result = search8(hay, searchEnd, pattern, needleLength, at, isForward);
  }
  return result >= searchEnd ? -1 : result;
}

function indexOfNumber(buffer, needle, offset, isForward, end) {
  isForward = isForward === true;
  if (!ArrayBufferIsView(buffer)) throw notBuffer();
  const bytes = viewBytes(buffer);
  const length = byteLength(bytes);
  const optOffset = indexOfOffset(length, integerValue(offset), 1, isForward);
  if (optOffset <= -1 || length === 0) return -1;
  const searchEnd = MathMin(MathMax(integerValue(end), 0), length);
  const byte = needle & 255;
  if (isForward) {
    if (optOffset >= searchEnd) return -1;
    const at = TypedArrayPrototypeIndexOf(bytes, byte, optOffset);
    return at === -1 || at >= searchEnd ? -1 : at;
  }
  const backwardEnd = MathMin(optOffset + 1, searchEnd);
  if (backwardEnd === 0) return -1;
  return TypedArrayPrototypeLastIndexOf(bytes, byte, backwardEnd - 1);
}

// ---------------------------------------------------------------------------
// Byte order.

function swap16(buffer) {
  const bytes = viewBytes(buffer);
  const n = byteLength(bytes);
  for (let i = 0; i + 1 < n; i += 2) {
    const a = bytes[i];
    bytes[i] = bytes[i + 1];
    bytes[i + 1] = a;
  }
}

function swap32(buffer) {
  const bytes = viewBytes(buffer);
  const n = byteLength(bytes);
  for (let i = 0; i + 3 < n; i += 4) {
    const a = bytes[i];
    const b = bytes[i + 1];
    bytes[i] = bytes[i + 3];
    bytes[i + 1] = bytes[i + 2];
    bytes[i + 2] = b;
    bytes[i + 3] = a;
  }
}

function swap64(buffer) {
  const bytes = viewBytes(buffer);
  const n = byteLength(bytes);
  for (let i = 0; i + 7 < n; i += 8) {
    for (let j = 0; j < 4; j++) {
      const a = bytes[i + j];
      bytes[i + j] = bytes[i + 7 - j];
      bytes[i + 7 - j] = a;
    }
  }
}

// ---------------------------------------------------------------------------
// WebSocket masking.

// MaskImpl: length bytes of source XORed with the bytes of mask, which are
// little-endian (byte k is (mask >> 8k) & 0xff), written to destination
// from offset. Source and destination may be the same memory or overlap: a
// destination that starts after the source reads a copy of it.
function maskImpl(source, destination, offset, length, mask) {
  const m0 = mask & 0xff;
  const m1 = (mask >>> 8) & 0xff;
  const m2 = (mask >>> 16) & 0xff;
  const m3 = mask >>> 24;
  if (TypedArrayPrototypeGetBuffer(source) === TypedArrayPrototypeGetBuffer(destination)) {
    const sourceStart = TypedArrayPrototypeGetByteOffset(source);
    const destinationStart = TypedArrayPrototypeGetByteOffset(destination) + offset;
    if (destinationStart > sourceStart && destinationStart < sourceStart + length) {
      source = TypedArrayPrototypeSlice(source, 0, length);
    }
  }
  let i = 0;
  for (; i + 4 <= length; i += 4) {
    destination[offset + i] = source[i] ^ m0;
    destination[offset + i + 1] = source[i + 1] ^ m1;
    destination[offset + i + 2] = source[i + 2] ^ m2;
    destination[offset + i + 3] = source[i + 3] ^ m3;
  }
  if (i < length) destination[offset + i] = source[i] ^ m0;
  if (i + 1 < length) destination[offset + i + 1] = source[i + 1] ^ m1;
  if (i + 2 < length) destination[offset + i + 2] = source[i + 2] ^ m2;
}

// mask(source, destination, offset, length, mask): MaskArgs, which returns
// false, writing nothing, when destination's ArrayBuffer is immutable. The
// arguments are validated in JS (lib/http.js); the CHECKs abort.
function mask(source, destination, offset, length, maskValue) {
  assert(arguments.length === 5);
  assert(typeof offset === 'number');
  assert(typeof length === 'number');
  assert(maskValue === maskValue >>> 0);
  assert(ArrayBufferIsView(destination));
  const dest = viewBytes(destination);
  if (isImmutable(dest)) return false;
  // static_cast<size_t>
  offset = MathTrunc(offset);
  length = MathTrunc(length);
  if (length === 0) return true;
  const destinationLength = byteLength(dest);
  assert(offset <= destinationLength);
  assert(length <= destinationLength - offset);
  let src = dest;
  if (source !== destination) {
    assert(ArrayBufferIsView(source));
    src = viewBytes(source);
    assert(length <= byteLength(src));
  }
  maskImpl(src, dest, offset, length, maskValue);
  return true;
}

// ---------------------------------------------------------------------------
// Allocation.

function createUnsafeArrayBuffer(size) {
  if (arguments.length !== 1) throw new RangeError('Invalid array buffer length');
  // The contents of an unsafe buffer are unspecified; the engines zero them.
  return new ArrayBuffer(size);
}

// Node skips to an address that is a multiple of `alignment`. Addresses are
// not observable from JavaScript, and the engines' backing stores are at least
// 8-byte aligned, which is what the callers' padding assumes.
function arrayBufferAlignedOffset(arrayBuffer, alignment) {
  return 0;
}

// V8's detach keys make Node's pooled ArrayBuffers untransferable. The engines
// have no equivalent; markAsUntransferable records the mark itself.
function setDetachKey(arrayBuffer, key) {}

module.exports = {
  byteLengthUtf8,
  byteLengthUtf8Fast,
  compare,
  compareOffset,
  copy,
  fill,
  isAscii,
  isLatin1,
  isUtf8,
  stringLengthUtf8,
  indexOfBuffer,
  indexOfNumber,
  indexOfString,
  swap16,
  swap32,
  swap64,
  mask,
  kMaxLength: 9007199254740991,
  kStringMaxLength,
  asciiSlice: makeSlice(ASCII),
  base64Slice: makeSlice(BASE64),
  base64urlSlice: makeSlice(BASE64URL),
  latin1Slice: makeSlice(LATIN1),
  hexSlice: makeSlice(HEX),
  ucs2Slice: makeSlice(UCS2),
  utf8Slice: makeSlice(UTF8),
  asciiWriteStatic: makeWrite(ASCII),
  base64Write: makeWrite(BASE64),
  base64urlWrite: makeWrite(BASE64URL),
  latin1WriteStatic: makeWrite(LATIN1),
  hexWrite: makeWrite(HEX),
  ucs2Write: makeWrite(UCS2),
  utf8WriteStatic: makeWrite(UTF8),
  arrayBufferAlignedOffset,
  createUnsafeArrayBuffer,
  setDetachKey,
};

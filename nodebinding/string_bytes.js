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
// Ramune's port of Node.js v26.14.0's StringBytes (src/string_bytes.cc) and of
// the nbytes routines it uses: the conversions between bytes and strings that
// the buffer, string_decoder and icu bindings share. The bindings load lazily,
// after user code has run, so this file reads only primordials, the objects it
// creates itself and the values the C++ functions it replaces would read.
//
// src/string_bytes.cc carries this notice:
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
  ArrayBufferPrototypeGetImmutable,
  DataViewPrototypeGetBuffer,
  DataViewPrototypeGetByteLength,
  DataViewPrototypeGetByteOffset,
  Error,
  Int8Array,
  MathFloor,
  MathMin,
  NumberPrototypeToString,
  ObjectDefineProperty,
  ObjectPrototypeHasOwnProperty,
  ObjectPrototypeIsPrototypeOf,
  RangeErrorPrototype,
  ReflectGetOwnPropertyDescriptor,
  StringFromCharCode,
  StringFromCharCodeApply,
  StringPrototypeCharCodeAt,
  StringPrototypeIndexOf,
  StringPrototypeIsWellFormed,
  StringPrototypeSlice,
  TypedArray,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeGetSymbolToStringTag,
  Uint16Array,
  Uint8Array,
  Uint8ArrayPrototypeSetFromBase64,
  Uint8ArrayPrototypeSetFromHex,
  Uint8ArrayPrototypeToBase64,
  Uint8ArrayPrototypeToHex,
} = primordials;

const { isArrayBuffer } = internalBinding('types');
const ramune = internalBinding('ramune');
// Go implementations of the linear-time loops, on the backends that have them
// (Ekuma: its interpreter runs these loops 10 to 50 times slower than JSC's JIT).
const natives = ramune.nodeNatives();
const kStringMaxLength = ramune.stringMaxLength();
// Below this many bytes or code units a call into Go costs more than the loop.
const kNativeMin = 32;

// Node's enum encoding (src/node.h).
const ASCII = 0;
const UTF8 = 1;
const BASE64 = 2;
const UCS2 = 3;
const LATIN1 = 4;
const HEX = 5;
const BUFFER = 6;
const BASE64URL = 7;

const endianProbe = new Uint16Array(1);
endianProbe[0] = 1;
const littleEndian = new Uint8Array(TypedArrayPrototypeGetBuffer(endianProbe))[0] === 1;

// ParseEncoding (src/api/encoding.cc): the name is read as a C string and
// compared without regard to ASCII case.
function parseEncoding(value, defaultEncoding) {
  if (typeof value !== 'string') return defaultEncoding;
  const nul = StringPrototypeIndexOf(value, '\0');
  if (nul !== -1) value = StringPrototypeSlice(value, 0, nul);
  if (value.length > 9) return defaultEncoding;
  let name = '';
  for (let i = 0; i < value.length; i++) {
    let c = StringPrototypeCharCodeAt(value, i);
    if (c >= 0x41 && c <= 0x5a) c += 0x20;
    name += StringFromCharCode(c);
  }
  switch (name) {
    case 'utf8': case 'utf-8': return UTF8;
    case 'ucs2': case 'ucs-2': case 'utf16le': case 'utf-16le': return UCS2;
    case 'latin1': case 'binary': return LATIN1;
    case 'buffer': return BUFFER;
    case 'base64': return BASE64;
    case 'base64url': return BASE64URL;
    case 'ascii': return ASCII;
    case 'hex': return HEX;
  }
  return defaultEncoding;
}

// Reading code units. An uncurried primordial call costs about twenty times
// as much on JSC as `s.charCodeAt(i)`, which calls the intrinsic as long as
// String.prototype.charCodeAt has not been replaced. useCharCodeAt() checks
// that once per binding call; the loops after it run no user code.
const StringPrototype = primordials.String.prototype;
const intrinsicCharCodeAt = ramune.intrinsics.charCodeAt;
function directCharCodeAt(s, i) { return s.charCodeAt(i); }
let charCodeAt = directCharCodeAt;
function useCharCodeAt() {
  const d = ReflectGetOwnPropertyDescriptor(StringPrototype, 'charCodeAt');
  charCodeAt = d !== undefined && ObjectPrototypeHasOwnProperty(d, 'value') &&
    d.value === intrinsicCharCodeAt ? directCharCodeAt : StringPrototypeCharCodeAt;
}

// Building strings. String.fromCharCode.apply reads `length` from its array
// argument, and a typed array inherits `length` from %TypedArray%.prototype,
// where user code can redefine it. When it has been redefined, each window
// gets its own `length`.
const TypedArrayPrototype = TypedArray.prototype;
const intrinsicLengthGetter = ramune.intrinsics.typedArrayLength;
function typedArrayLengthIntact() {
  const d = ReflectGetOwnPropertyDescriptor(TypedArrayPrototype, 'length');
  return d !== undefined && ObjectPrototypeHasOwnProperty(d, 'get') && d.get === intrinsicLengthGetter;
}
const kChunk = 8192;
function unitsToString(units, start, end, wide) {
  const n = end - start;
  if (n <= 16) {
    let s = '';
    for (let i = start; i < end; i++) s += StringFromCharCode(units[i]);
    return s;
  }
  const intact = typedArrayLengthIntact();
  const buffer = TypedArrayPrototypeGetBuffer(units);
  const base = TypedArrayPrototypeGetByteOffset(units);
  let out = '';
  for (let i = start; i < end; i += kChunk) {
    const count = MathMin(kChunk, end - i);
    const w = wide ? new Uint16Array(buffer, base + i * 2, count) : new Uint8Array(buffer, base + i, count);
    if (!intact) ObjectDefineProperty(w, 'length', { __proto__: null, value: count });
    out += StringFromCharCodeApply(w);
  }
  return out;
}

function stringTooLong() {
  const err = new Error('Cannot create a string longer than 0x' +
    NumberPrototypeToString(kStringMaxLength, 16) + ' characters');
  err.code = 'ERR_STRING_TOO_LONG';
  return err;
}

// Views. A Uint8Array is indexed directly: its elements cannot be intercepted.
// Any other ArrayBufferView gets a window made with the intrinsic constructor,
// never through species or inherited getters. A detached or out-of-bounds view
// has no bytes, as with ArrayBufferViewContents.
function viewBytes(view) {
  const tag = TypedArrayPrototypeGetSymbolToStringTag(view);
  if (tag === 'Uint8Array') return view;
  let buffer, byteOffset, byteLength;
  if (tag !== undefined) {
    byteLength = TypedArrayPrototypeGetByteLength(view);
    if (byteLength === 0) return new Uint8Array(0);
    buffer = TypedArrayPrototypeGetBuffer(view);
    byteOffset = TypedArrayPrototypeGetByteOffset(view);
  } else {
    try {
      byteLength = DataViewPrototypeGetByteLength(view);
      byteOffset = DataViewPrototypeGetByteOffset(view);
    } catch {
      return new Uint8Array(0);
    }
    if (byteLength === 0) return new Uint8Array(0);
    buffer = DataViewPrototypeGetBuffer(view);
  }
  return new Uint8Array(buffer, byteOffset, byteLength);
}
function bytesWindow(bytes, start, length) {
  return new Uint8Array(TypedArrayPrototypeGetBuffer(bytes),
                        TypedArrayPrototypeGetByteOffset(bytes) + start, length);
}

// ---------------------------------------------------------------------------
// Encode: bytes to a string (StringBytes::Encode).

function latin1String(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.latin1Slice(bytesWindow(bytes, start, n), n);
  return unitsToString(bytes, start, end, false);
}

// The natives decode whole inputs; the JavaScript paths first skip the ASCII
// prefix, a loop that costs more than the native call on Ekuma.
function asciiString(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.asciiSlice(bytesWindow(bytes, start, n), n);
  let i = start;
  while (i < end && bytes[i] < 0x80) i++;
  if (i === end) return latin1String(bytes, start, end);
  const masked = new Uint8Array(n);
  for (let j = 0; j < n; j++) masked[j] = bytes[start + j] & 0x7f;
  return unitsToString(masked, 0, n, false);
}

// The WHATWG UTF-8 decoder: each maximal subpart of an ill-formed sequence
// becomes one U+FFFD, which is what V8 and simdutf produce for Node.
function utf8String(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.utf8Slice(bytesWindow(bytes, start, n), n);
  let i = start;
  while (i < end && bytes[i] < 0x80) i++;
  if (i === end) return latin1String(bytes, start, end);
  const units = new Uint16Array(n);
  let k = 0;
  for (let j = start; j < i; j++) units[k++] = bytes[j];
  let needed = 0;
  let cp = 0;
  let lower = 0x80;
  let upper = 0xbf;
  while (i < end) {
    const b = bytes[i];
    if (needed === 0) {
      i++;
      if (b < 0x80) {
        units[k++] = b;
      } else if (b >= 0xc2 && b <= 0xdf) {
        needed = 1;
        cp = b & 0x1f;
      } else if (b >= 0xe0 && b <= 0xef) {
        if (b === 0xe0) lower = 0xa0;
        else if (b === 0xed) upper = 0x9f;
        needed = 2;
        cp = b & 0x0f;
      } else if (b >= 0xf0 && b <= 0xf4) {
        if (b === 0xf0) lower = 0x90;
        else if (b === 0xf4) upper = 0x8f;
        needed = 3;
        cp = b & 0x07;
      } else {
        units[k++] = 0xfffd;
      }
      continue;
    }
    if (b < lower || b > upper) {
      // The byte is decoded again as the start of the next sequence.
      needed = 0;
      lower = 0x80;
      upper = 0xbf;
      units[k++] = 0xfffd;
      continue;
    }
    i++;
    lower = 0x80;
    upper = 0xbf;
    cp = (cp << 6) | (b & 0x3f);
    if (--needed === 0) {
      if (cp > 0xffff) {
        cp -= 0x10000;
        units[k++] = 0xd800 + (cp >> 10);
        units[k++] = 0xdc00 + (cp & 0x3ff);
      } else {
        units[k++] = cp;
      }
    }
  }
  if (needed !== 0) units[k++] = 0xfffd;
  return unitsToString(units, 0, k, true);
}

function ucs2String(bytes, start, end) {
  const count = MathFloor((end - start) / 2);
  if (count === 0) return '';
  if (natives !== undefined && count >= kNativeMin) {
    const s = natives.ucs2Slice(bytesWindow(bytes, start, count * 2), count * 2);
    if (s !== undefined) return s;
  }
  if (count <= 16) {
    let s = '';
    for (let i = 0; i < count; i++) s += StringFromCharCode(bytes[start + 2 * i] | (bytes[start + 2 * i + 1] << 8));
    return s;
  }
  const at = TypedArrayPrototypeGetByteOffset(bytes) + start;
  let units;
  if (littleEndian && (at & 1) === 0) {
    units = new Uint16Array(TypedArrayPrototypeGetBuffer(bytes), at, count);
  } else {
    units = new Uint16Array(count);
    for (let i = 0; i < count; i++) units[i] = bytes[start + 2 * i] | (bytes[start + 2 * i + 1] << 8);
  }
  return unitsToString(units, 0, count, true);
}

const kHexDigits = '0123456789abcdef';
function hexString(bytes, start, end) {
  if (Uint8ArrayPrototypeToHex !== undefined) return Uint8ArrayPrototypeToHex(bytesWindow(bytes, start, end - start));
  let s = '';
  for (let i = start; i < end; i++) s += kHexDigits[bytes[i] >> 4] + kHexDigits[bytes[i] & 15];
  return s;
}

const kBase64Digits = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
const kBase64UrlDigits = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_';
const base64UrlOptions = { __proto__: null, alphabet: 'base64url', omitPadding: true };
// simdutf's binary_to_base64: padded for base64, unpadded for base64url.
function base64String(bytes, start, end, url) {
  if (Uint8ArrayPrototypeToBase64 !== undefined) {
    return Uint8ArrayPrototypeToBase64(bytesWindow(bytes, start, end - start), url ? base64UrlOptions : undefined);
  }
  const digits = url ? kBase64UrlDigits : kBase64Digits;
  let s = '';
  for (let i = start; i < end; i += 3) {
    const n = MathMin(3, end - i);
    const x = (bytes[i] << 16) | (n > 1 ? bytes[i + 1] << 8 : 0) | (n > 2 ? bytes[i + 2] : 0);
    s += digits[(x >> 18) & 63] + digits[(x >> 12) & 63];
    if (n > 1) s += digits[(x >> 6) & 63];
    else if (!url) s += '=';
    if (n > 2) s += digits[x & 63];
    else if (!url) s += '=';
  }
  return s;
}

// Node checks the length against kStringMaxLength and throws
// ERR_STRING_TOO_LONG. The engines throw a RangeError for a string over their
// own limit, which can be lower for some contents (Ekuma limits the bytes of
// its WTF-8 strings), and a Go conversion returns false; both become
// ERR_STRING_TOO_LONG as well.
function encode(bytes, start, end, encoding) {
  const n = end - start;
  if (n === 0) return '';
  let units;
  switch (encoding) {
    case UCS2: units = MathFloor(n / 2); break;
    case HEX: units = n * 2; break;
    case BASE64: units = MathFloor((n + 2) / 3) * 4; break;
    case BASE64URL: units = MathFloor((n * 4 + 2) / 3); break;
    default: units = n;  // At most: UTF-8 decodes to no more units than bytes.
  }
  if (units > kStringMaxLength && encoding !== UTF8) throw stringTooLong();
  let s;
  try {
    switch (encoding) {
      case LATIN1: s = latin1String(bytes, start, end); break;
      case ASCII: s = asciiString(bytes, start, end); break;
      case UCS2: s = ucs2String(bytes, start, end); break;
      case HEX: s = hexString(bytes, start, end); break;
      case BASE64: s = base64String(bytes, start, end, false); break;
      case BASE64URL: s = base64String(bytes, start, end, true); break;
      default: s = utf8String(bytes, start, end);
    }
  } catch (err) {
    if (ObjectPrototypeIsPrototypeOf(RangeErrorPrototype, err)) throw stringTooLong();
    throw err;
  }
  if (typeof s !== 'string' || s.length > kStringMaxLength) throw stringTooLong();
  return s;
}

// ---------------------------------------------------------------------------
// Write: a string into bytes (StringBytes::Write). Each returns the number of
// bytes written to bytes[offset, offset + maxLength).

// Whether bytes views an immutable ArrayBuffer. The natives do not write
// into one; the JavaScript loops throw a TypeError at the first byte.
function isImmutable(bytes) {
  if (ArrayBufferPrototypeGetImmutable === undefined) return false;
  const buffer = TypedArrayPrototypeGetBuffer(bytes);
  return isArrayBuffer(buffer) && ArrayBufferPrototypeGetImmutable(buffer);
}

// ASCII and latin1 keep the low byte of each UTF-16 code unit.
function latin1Write(bytes, offset, maxLength, s) {
  const n = MathMin(maxLength, s.length);
  if (n === 0) return 0;
  if (natives !== undefined && n >= kNativeMin && StringPrototypeIsWellFormed(s) && !isImmutable(bytes)) {
    return natives.latin1Write(bytesWindow(bytes, offset, n), n, s);
  }
  useCharCodeAt();
  for (let i = 0; i < n; i++) bytes[offset + i] = charCodeAt(s, i);
  return n;
}

// UTF-8 with each unpaired surrogate written as U+FFFD; a character that does
// not fit is not written at all (V8's WriteUtf8V2 with kReplaceInvalidUtf8).
function utf8Write(bytes, offset, maxLength, s) {
  const len = s.length;
  if (maxLength === 0 || len === 0) return 0;
  if (natives !== undefined && len >= kNativeMin && !isImmutable(bytes)) {
    return natives.utf8Write(bytesWindow(bytes, offset, maxLength), maxLength, s);
  }
  useCharCodeAt();
  let out = offset;
  const limit = offset + maxLength;
  for (let i = 0; i < len; i++) {
    let c = charCodeAt(s, i);
    if (c < 0x80) {
      if (out >= limit) break;
      bytes[out++] = c;
      continue;
    }
    if (c < 0x800) {
      if (out + 2 > limit) break;
      bytes[out++] = 0xc0 | (c >> 6);
      bytes[out++] = 0x80 | (c & 0x3f);
      continue;
    }
    if (c >= 0xd800 && c <= 0xdfff) {
      if (c <= 0xdbff && i + 1 < len) {
        const d = charCodeAt(s, i + 1);
        if (d >= 0xdc00 && d <= 0xdfff) {
          if (out + 4 > limit) break;
          const cp = 0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00);
          bytes[out++] = 0xf0 | (cp >> 18);
          bytes[out++] = 0x80 | ((cp >> 12) & 0x3f);
          bytes[out++] = 0x80 | ((cp >> 6) & 0x3f);
          bytes[out++] = 0x80 | (cp & 0x3f);
          i++;
          continue;
        }
      }
      c = 0xfffd;
    }
    if (out + 3 > limit) break;
    bytes[out++] = 0xe0 | (c >> 12);
    bytes[out++] = 0x80 | ((c >> 6) & 0x3f);
    bytes[out++] = 0x80 | (c & 0x3f);
  }
  return out - offset;
}

// UTF-16LE code units as they are, unpaired surrogates included.
function ucs2Write(bytes, offset, maxLength, s) {
  const n = MathMin(MathFloor(maxLength / 2), s.length);
  if (n === 0) return 0;
  if (natives !== undefined && n >= kNativeMin && StringPrototypeIsWellFormed(s) && !isImmutable(bytes)) {
    return natives.ucs2Write(bytesWindow(bytes, offset, n * 2), n * 2, s);
  }
  useCharCodeAt();
  for (let i = 0; i < n; i++) {
    const c = charCodeAt(s, i);
    bytes[offset + 2 * i] = c;
    bytes[offset + 2 * i + 1] = c >>> 8;
  }
  return n * 2;
}

// nbytes::HexDecode: pairs of hex digits until the first invalid pair. As in
// nbytes 0.1.5, a code unit above 0xFF is never a digit (0.1.4 truncated it).
function unhex(c) {
  if (c >= 0x30 && c <= 0x39) return c - 0x30;
  if (c >= 0x41 && c <= 0x46) return c - 0x37;
  if (c >= 0x61 && c <= 0x66) return c - 0x57;
  return -1;
}
function hexWrite(bytes, offset, maxLength, s) {
  const pairs = MathMin(maxLength, MathFloor(s.length / 2));
  if (pairs === 0) return 0;
  if (Uint8ArrayPrototypeSetFromHex !== undefined) {
    // setFromHex decodes the same prefix and stops at maxLength, but rejects
    // an odd length and throws at an invalid digit instead of stopping.
    const digits = (s.length & 1) === 0 ? s : StringPrototypeSlice(s, 0, s.length - 1);
    try {
      return Uint8ArrayPrototypeSetFromHex(bytesWindow(bytes, offset, pairs), digits).written;
    } catch {
      // An invalid digit: count the valid prefix below.
    }
  }
  useCharCodeAt();
  for (let i = 0; i < pairs; i++) {
    const a = unhex(charCodeAt(s, 2 * i));
    const b = unhex(charCodeAt(s, 2 * i + 1));
    if (a < 0 || b < 0) return i;
    bytes[offset + i] = (a << 4) | b;
  }
  return pairs;
}

// Base64. Node decodes with simdutf's forgiving-base64 decoder and, when that
// fails or the output does not fit, with nbytes::Base64Decode, which skips
// characters that are not base64 digits and stops at '='. setFromBase64 is the
// same forgiving decoder; it is used only where the whole output fits, since
// it stops at a 4-character chunk where nbytes stops at a byte.
const kUnbase64 = new Int8Array(256);
for (let i = 0; i < 256; i++) kUnbase64[i] = -1;
for (let i = 0; i < 64; i++) kUnbase64[StringPrototypeCharCodeAt(kBase64Digits, i)] = i;
kUnbase64[0x2d] = 62;  // '-'
kUnbase64[0x5f] = 63;  // '_'
function unbase64(c) {
  return c > 0xff ? -1 : kUnbase64[c];
}
function base64DecodedSizeFast(size) {
  return size > 1 ? MathFloor(size / 4) * 3 + MathFloor((size % 4 + 1) / 2) : 0;
}
function base64DecodedSize(s, size) {
  if (size < 2) return 0;
  if (charCodeAt(s, size - 1) === 0x3d) {
    size--;
    if (charCodeAt(s, size - 1) === 0x3d) size--;
  }
  return base64DecodedSizeFast(size);
}
let decodeI = 0;
let decodeK = 0;
// Base64DecodeGroupSlow: one group of up to four digits, skipping other
// characters. Returns false when decoding stops.
function base64DecodeGroupSlow(dst, offset, dstLength, s, srcLength) {
  let c;
  let lo;
  for (;;) {
    c = charCodeAt(s, decodeI++);
    lo = unbase64(c);
    if (lo >= 0) break;
    if (c === 0x3d || decodeI >= srcLength) return false;
  }
  if (decodeI >= srcLength || decodeK >= dstLength) return false;
  let hi = lo;
  for (;;) {
    c = charCodeAt(s, decodeI++);
    lo = unbase64(c);
    if (lo >= 0) break;
    if (c === 0x3d || decodeI >= srcLength) return false;
  }
  dst[offset + decodeK++] = ((hi & 0x3f) << 2) | ((lo & 0x30) >> 4);
  if (decodeI >= srcLength || decodeK >= dstLength) return false;
  hi = lo;
  for (;;) {
    c = charCodeAt(s, decodeI++);
    lo = unbase64(c);
    if (lo >= 0) break;
    if (c === 0x3d || decodeI >= srcLength) return false;
  }
  dst[offset + decodeK++] = ((hi & 0x0f) << 4) | ((lo & 0x3c) >> 2);
  if (decodeI >= srcLength || decodeK >= dstLength) return false;
  hi = lo;
  for (;;) {
    c = charCodeAt(s, decodeI++);
    lo = unbase64(c);
    if (lo >= 0) break;
    if (c === 0x3d || decodeI >= srcLength) return false;
  }
  dst[offset + decodeK++] = ((hi & 0x03) << 6) | lo;
  if (decodeI >= srcLength || decodeK >= dstLength) return false;
  return true;
}
// nbytes::Base64Decode (Base64DecodeFast). charCodeAt must be current.
function nbytesBase64Decode(dst, offset, dstLength, s, srcLength) {
  const decodedSize = base64DecodedSize(s, srcLength);
  const available = dstLength < decodedSize ? dstLength : decodedSize;
  const maxK = MathFloor(available / 3) * 3;
  let maxI = srcLength - srcLength % 4;
  decodeI = 0;
  decodeK = 0;
  while (decodeI < maxI && decodeK < maxK) {
    const a = unbase64(charCodeAt(s, decodeI));
    const b = unbase64(charCodeAt(s, decodeI + 1));
    const c = unbase64(charCodeAt(s, decodeI + 2));
    const d = unbase64(charCodeAt(s, decodeI + 3));
    if ((a | b | c | d) < 0) {
      if (!base64DecodeGroupSlow(dst, offset, dstLength, s, srcLength)) return decodeK;
      maxI = decodeI + (srcLength - decodeI) - (srcLength - decodeI) % 4;
    } else {
      dst[offset + decodeK] = (a << 2) | (b >> 4);
      dst[offset + decodeK + 1] = ((b & 0x0f) << 4) | (c >> 2);
      dst[offset + decodeK + 2] = ((c & 0x03) << 6) | d;
      decodeI += 4;
      decodeK += 3;
    }
  }
  if (decodeI < srcLength && decodeK < dstLength) base64DecodeGroupSlow(dst, offset, dstLength, s, srcLength);
  return decodeK;
}
const base64UrlDecodeOptions = { __proto__: null, alphabet: 'base64url' };
function base64Write(bytes, offset, maxLength, s, url) {
  const len = s.length;
  if (maxLength === 0 || len === 0) return 0;
  useCharCodeAt();
  if (Uint8ArrayPrototypeSetFromBase64 !== undefined && maxLength >= base64DecodedSize(s, len)) {
    try {
      return Uint8ArrayPrototypeSetFromBase64(bytesWindow(bytes, offset, maxLength), s,
                                              url ? base64UrlDecodeOptions : undefined).written;
    } catch {
      // Not forgiving-base64: decode it as nbytes does.
    }
  }
  return nbytesBase64Decode(bytes, offset, maxLength, s, len);
}

function write(bytes, offset, maxLength, s, encoding) {
  switch (encoding) {
    case ASCII:
    case LATIN1:
      return latin1Write(bytes, offset, maxLength, s);
    case UCS2:
      return ucs2Write(bytes, offset, maxLength, s);
    case BASE64:
      return base64Write(bytes, offset, maxLength, s, false);
    case BASE64URL:
      return base64Write(bytes, offset, maxLength, s, true);
    case HEX:
      return hexWrite(bytes, offset, maxLength, s);
    default:
      return utf8Write(bytes, offset, maxLength, s);
  }
}

// ---------------------------------------------------------------------------
// Lengths and validation.

// The UTF-8 length of a string, counting 3 bytes for an unpaired surrogate.
function utf8Length(s) {
  const len = s.length;
  if (natives !== undefined && len >= kNativeMin) return natives.utf8Length(s);
  useCharCodeAt();
  let n = len;
  for (let i = 0; i < len; i++) {
    const c = charCodeAt(s, i);
    if (c < 0x80) continue;
    if (c < 0x800) {
      n += 1;
      continue;
    }
    if (c >= 0xd800 && c <= 0xdbff && i + 1 < len) {
      const d = charCodeAt(s, i + 1);
      if (d >= 0xdc00 && d <= 0xdfff) {
        n += 2;
        i++;
        continue;
      }
    }
    n += 2;
  }
  return n;
}

// StringBytes::Size, for the encodings indexOfString searches with.
function size(s, encoding) {
  switch (encoding) {
    case UCS2: return s.length * 2;
    case ASCII:
    case LATIN1: return s.length;
    default: return utf8Length(s);
  }
}

// The number of UTF-16 code units that decoding the bytes as UTF-8 produces.
function utf16LengthOfUtf8(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.utf16LengthOfUtf8(bytesWindow(bytes, start, n), n);
  let units = 0;
  let needed = 0;
  let total = 0;
  let lower = 0x80;
  let upper = 0xbf;
  for (let i = start; i < end;) {
    const b = bytes[i];
    if (needed === 0) {
      i++;
      if (b < 0x80) {
        units++;
      } else if (b >= 0xc2 && b <= 0xdf) {
        needed = 1;
        total = 2;
      } else if (b >= 0xe0 && b <= 0xef) {
        if (b === 0xe0) lower = 0xa0;
        else if (b === 0xed) upper = 0x9f;
        needed = 2;
        total = 3;
      } else if (b >= 0xf0 && b <= 0xf4) {
        if (b === 0xf0) lower = 0x90;
        else if (b === 0xf4) upper = 0x8f;
        needed = 3;
        total = 4;
      } else {
        units++;
      }
      continue;
    }
    if (b < lower || b > upper) {
      needed = 0;
      lower = 0x80;
      upper = 0xbf;
      units++;
      continue;
    }
    i++;
    lower = 0x80;
    upper = 0xbf;
    if (--needed === 0) units += total === 4 ? 2 : 1;
  }
  if (needed !== 0) units++;
  return units;
}

function isUtf8Bytes(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.isUtf8(bytesWindow(bytes, start, n), n);
  for (let i = start; i < end;) {
    const b = bytes[i++];
    if (b < 0x80) continue;
    let needed;
    let lower = 0x80;
    let upper = 0xbf;
    if (b >= 0xc2 && b <= 0xdf) {
      needed = 1;
    } else if (b >= 0xe0 && b <= 0xef) {
      if (b === 0xe0) lower = 0xa0;
      else if (b === 0xed) upper = 0x9f;
      needed = 2;
    } else if (b >= 0xf0 && b <= 0xf4) {
      if (b === 0xf0) lower = 0x90;
      else if (b === 0xf4) upper = 0x8f;
      needed = 3;
    } else {
      return false;
    }
    for (; needed > 0; needed--) {
      if (i >= end) return false;
      const c = bytes[i++];
      if (c < lower || c > upper) return false;
      lower = 0x80;
      upper = 0xbf;
    }
  }
  return true;
}

function isAsciiBytes(bytes, start, end) {
  const n = end - start;
  if (natives !== undefined && n >= kNativeMin) return natives.isAscii(bytesWindow(bytes, start, n), n);
  for (let i = start; i < end; i++) {
    if (bytes[i] >= 0x80) return false;
  }
  return true;
}

// True when every code unit fits in one byte (latin1).
function isLatin1String(s) {
  const len = s.length;
  if (natives !== undefined && len >= kNativeMin) return natives.isLatin1(s);
  useCharCodeAt();
  for (let i = 0; i < len; i++) {
    if (charCodeAt(s, i) > 0xff) return false;
  }
  return true;
}

module.exports = {
  ASCII,
  UTF8,
  BASE64,
  UCS2,
  LATIN1,
  HEX,
  BUFFER,
  BASE64URL,
  natives,
  kNativeMin,
  kStringMaxLength,
  parseEncoding,
  viewBytes,
  bytesWindow,
  isImmutable,
  encode,
  write,
  utf8Length,
  size,
  utf16LengthOfUtf8,
  isUtf8Bytes,
  isAsciiBytes,
  isLatin1String,
};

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
// Ramune's internalBinding('icu'), limited to what buffer.transcode uses: a
// port of Transcode and ICUErrorName from Node.js v26.14.0's src/node_i18n.cc.
// The four encodings transcode accepts need no ICU data. Each conversion
// reproduces the converter Node picks for it: simdutf's strict UTF-8/UTF-16
// converters, simdutf's latin1 widening, or ICU's converters with '?' as the
// substitute for characters the target encoding lacks.
//
// src/node_i18n.cc carries this notice:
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
  MathFloor,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeSet,
  Uint8Array,
} = primordials;

const sb = require('binding:string_bytes');
const { ASCII, UTF8, UCS2, LATIN1, BUFFER, viewBytes, bytesWindow } = sb;

const U_ILLEGAL_ARGUMENT_ERROR = 1;
const U_INVALID_CHAR_FOUND = 10;

// u_errorName for the standard UErrorCode values (unicode/utypes.h).
const errorNames = [
  'U_ZERO_ERROR', 'U_ILLEGAL_ARGUMENT_ERROR', 'U_MISSING_RESOURCE_ERROR',
  'U_INVALID_FORMAT_ERROR', 'U_FILE_ACCESS_ERROR', 'U_INTERNAL_PROGRAM_ERROR',
  'U_MESSAGE_PARSE_ERROR', 'U_MEMORY_ALLOCATION_ERROR', 'U_INDEX_OUTOFBOUNDS_ERROR',
  'U_PARSE_ERROR', 'U_INVALID_CHAR_FOUND', 'U_TRUNCATED_CHAR_FOUND',
  'U_ILLEGAL_CHAR_FOUND', 'U_INVALID_TABLE_FORMAT', 'U_INVALID_TABLE_FILE',
  'U_BUFFER_OVERFLOW_ERROR', 'U_UNSUPPORTED_ERROR', 'U_RESOURCE_TYPE_MISMATCH',
  'U_ILLEGAL_ESCAPE_SEQUENCE', 'U_UNSUPPORTED_ESCAPE_SEQUENCE', 'U_NO_SPACE_AVAILABLE',
  'U_CE_NOT_FOUND_ERROR', 'U_PRIMARY_TOO_LONG_ERROR', 'U_STATE_TOO_OLD_ERROR',
  'U_TOO_MANY_ALIASES_ERROR', 'U_ENUM_OUT_OF_SYNC_ERROR', 'U_INVARIANT_CONVERSION_ERROR',
  'U_INVALID_STATE_ERROR', 'U_COLLATOR_VERSION_MISMATCH', 'U_USELESS_COLLATOR_ERROR',
  'U_NO_WRITE_PERMISSION', 'U_INPUT_TOO_LONG_ERROR',
];

function icuErrName(status) {
  return status >= 0 && status < errorNames.length ? errorNames[status] : '[BOGUS UErrorCode]';
}

// Output bytes grow in a typed array; the result is a Buffer of exact length.
let out;
let outLength;
function put(byte) {
  if (outLength === TypedArrayPrototypeGetByteLength(out)) {
    const bigger = new Uint8Array(outLength * 2 + 16);
    TypedArrayPrototypeSet(bigger, out, 0);
    out = bigger;
  }
  out[outLength++] = byte;
}
function putUnit(unit) {
  put(unit & 0xff);
  put(unit >>> 8);
}
function putCodePoint(cp, to) {
  if (to === UTF8) {
    if (cp < 0x80) {
      put(cp);
    } else if (cp < 0x800) {
      put(0xc0 | (cp >> 6));
      put(0x80 | (cp & 0x3f));
    } else if (cp < 0x10000) {
      put(0xe0 | (cp >> 12));
      put(0x80 | ((cp >> 6) & 0x3f));
      put(0x80 | (cp & 0x3f));
    } else {
      put(0xf0 | (cp >> 18));
      put(0x80 | ((cp >> 12) & 0x3f));
      put(0x80 | ((cp >> 6) & 0x3f));
      put(0x80 | (cp & 0x3f));
    }
  } else if (to === UCS2) {
    if (cp < 0x10000) {
      putUnit(cp);
    } else {
      cp -= 0x10000;
      putUnit(0xd800 + (cp >> 10));
      putUnit(0xdc00 + (cp & 0x3ff));
    }
  } else {
    // us-ascii and iso8859-1 substitute '?' for what they cannot encode.
    put(cp < (to === ASCII ? 0x80 : 0x100) ? cp : 0x3f);
  }
}

// Decodes with ICU's substitution (U+FFFD for each ill-formed sequence, the
// maximal subpart for UTF-8) and encodes each code point for `to`.
function icuConvert(bytes, length, from, to, oddByteSubstituted) {
  out = new Uint8Array(length + 16);
  outLength = 0;
  if (from === LATIN1) {
    for (let i = 0; i < length; i++) putCodePoint(bytes[i], to);
  } else if (from === ASCII) {
    for (let i = 0; i < length; i++) putCodePoint(bytes[i] < 0x80 ? bytes[i] : 0xfffd, to);
  } else if (from === UTF8) {
    let needed = 0;
    let cp = 0;
    let lower = 0x80;
    let upper = 0xbf;
    for (let i = 0; i < length;) {
      const b = bytes[i];
      if (needed === 0) {
        i++;
        if (b < 0x80) {
          putCodePoint(b, to);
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
          putCodePoint(0xfffd, to);
        }
        continue;
      }
      if (b < lower || b > upper) {
        needed = 0;
        lower = 0x80;
        upper = 0xbf;
        putCodePoint(0xfffd, to);
        continue;
      }
      i++;
      lower = 0x80;
      upper = 0xbf;
      cp = (cp << 6) | (b & 0x3f);
      if (--needed === 0) putCodePoint(cp, to);
    }
    if (needed !== 0) putCodePoint(0xfffd, to);
  } else {
    // UTF-16LE: an unpaired surrogate is ill-formed.
    const units = MathFloor(length / 2);
    for (let i = 0; i < units; i++) {
      const c = bytes[2 * i] | (bytes[2 * i + 1] << 8);
      if (c >= 0xd800 && c <= 0xdbff && i + 1 < units) {
        const d = bytes[2 * i + 2] | (bytes[2 * i + 3] << 8);
        if (d >= 0xdc00 && d <= 0xdfff) {
          putCodePoint(0x10000 + ((c - 0xd800) << 10) + (d - 0xdc00), to);
          i++;
          continue;
        }
      }
      putCodePoint(c >= 0xd800 && c <= 0xdfff ? 0xfffd : c, to);
    }
    // ucnv_convertEx flushes a truncated final unit as a substitute;
    // ucnv_fromUChars never sees the odd byte.
    if (oddByteSubstituted && (length & 1) === 1) putCodePoint(0xfffd, to);
  }
  return result(out, outLength);
}

// simdutf's convert_latin1_to_utf16le.
function latin1ToUcs2(bytes, length) {
  const r = new Uint8Array(length * 2);
  for (let i = 0; i < length; i++) r[2 * i] = bytes[i];
  return result(r, length * 2);
}

// simdutf's convert_utf8_to_utf16le: any ill-formed input is an error.
function utf8ToUcs2(bytes, length) {
  if (!sb.isUtf8Bytes(bytes, 0, length)) return U_INVALID_CHAR_FOUND;
  return icuConvert(bytes, length, UTF8, UCS2, false);
}

// simdutf's convert_utf16le_to_utf8 over the whole units: an unpaired
// surrogate, or no unit at all, is an error.
function ucs2ToUtf8(bytes, length) {
  const units = MathFloor(length / 2);
  if (units === 0) return U_INVALID_CHAR_FOUND;
  for (let i = 0; i < units; i++) {
    const c = bytes[2 * i] | (bytes[2 * i + 1] << 8);
    if (c >= 0xd800 && c <= 0xdbff) {
      const d = i + 1 < units ? bytes[2 * i + 2] | (bytes[2 * i + 3] << 8) : 0;
      if (d < 0xdc00 || d > 0xdfff) return U_INVALID_CHAR_FOUND;
      i++;
    } else if (c >= 0xdc00 && c <= 0xdfff) {
      return U_INVALID_CHAR_FOUND;
    }
  }
  return icuConvert(bytes, units * 2, UCS2, UTF8, false);
}

let FastBuffer;
function result(bytes, length) {
  FastBuffer ??= require('internal/buffer').FastBuffer;
  const r = new FastBuffer(length);
  if (length > 0) TypedArrayPrototypeSet(r, bytesWindow(bytes, 0, length), 0);
  return r;
}

function supported(encoding) {
  return encoding === ASCII || encoding === LATIN1 || encoding === UCS2 || encoding === UTF8;
}

// Returns a Buffer, or a UErrorCode for buffer.js to report.
function transcode(source, fromEncoding, toEncoding) {
  const from = sb.parseEncoding(fromEncoding, BUFFER);
  const to = sb.parseEncoding(toEncoding, BUFFER);
  if (!supported(from) || !supported(to)) return U_ILLEGAL_ARGUMENT_ERROR;
  const bytes = viewBytes(source);
  const length = TypedArrayPrototypeGetByteLength(bytes);
  switch (from) {
    case ASCII:
    case LATIN1:
      if (to === UCS2) return length === 0 ? U_INVALID_CHAR_FOUND : latin1ToUcs2(bytes, length);
      return icuConvert(bytes, length, from, to, false);
    case UTF8:
      if (to === UCS2) return length === 0 ? U_INVALID_CHAR_FOUND : utf8ToUcs2(bytes, length);
      return icuConvert(bytes, length, from, to, false);
    default:
      if (to === UTF8) return ucs2ToUtf8(bytes, length);
      return icuConvert(bytes, length, from, to, to === UCS2);
  }
}

module.exports = {
  icuErrName,
  transcode,
};

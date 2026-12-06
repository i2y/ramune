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
// Ramune's internalBinding('string_decoder'): a port of Node.js v26.14.0's
// src/string_decoder.cc. The decoder state lives in the Buffer that
// lib/string_decoder.js allocates, with the C++ StringDecoder's layout.
'use strict';

const {
  TypedArrayPrototypeGetByteLength,
} = primordials;

const sb = require('binding:string_bytes');
const { UTF8, BASE64, UCS2, BASE64URL, viewBytes } = sb;

const kIncompleteCharactersStart = 0;
const kIncompleteCharactersEnd = 4;
const kMissingBytes = 4;
const kBufferedBytes = 5;
const kEncodingField = 6;
const kNumFields = 7;

// MakeString: StringBytes::Encode of the bytes.
function makeString(bytes, start, end, encoding) {
  return sb.encode(bytes, start, end, encoding);
}

// lib/string_decoder.js has checked that input is an ArrayBufferView.
function decode(state, input) {
  const data = viewBytes(input);
  let p = 0;
  let nread = TypedArrayPrototypeGetByteLength(data);
  const encoding = state[kEncodingField];
  if (encoding !== UTF8 && encoding !== UCS2 && encoding !== BASE64 && encoding !== BASE64URL) {
    return makeString(data, 0, nread, encoding);
  }

  let prepend;
  let body;
  // Finish a character that the previous chunk started.
  if (state[kMissingBytes] > 0) {
    if (encoding === UTF8) {
      // A byte that is not a continuation byte ends the incomplete character
      // early and starts a new one.
      for (let i = 0; i < nread && i < state[kMissingBytes]; ++i) {
        if ((data[p + i] & 0xc0) !== 0x80) {
          state[kMissingBytes] = 0;
          for (let j = 0; j < i; j++) state[state[kBufferedBytes] + j] = data[p + j];
          state[kBufferedBytes] += i;
          p += i;
          nread -= i;
          break;
        }
      }
    }
    const found = nread < state[kMissingBytes] ? nread : state[kMissingBytes];
    for (let j = 0; j < found; j++) state[state[kBufferedBytes] + j] = data[p + j];
    p += found;
    nread -= found;
    state[kMissingBytes] -= found;
    state[kBufferedBytes] += found;
    if (state[kMissingBytes] === 0) {
      prepend = makeString(state, kIncompleteCharactersStart, state[kBufferedBytes], encoding);
      state[kBufferedBytes] = 0;
    }
  }

  if (nread === 0) {
    body = prepend !== undefined ? prepend : '';
    prepend = undefined;
  } else {
    // Keep a character that the end of this chunk cuts off.
    if (encoding === UTF8 && (data[p + nread - 1] & 0x80) !== 0) {
      for (let i = nread - 1; ; --i) {
        state[kBufferedBytes]++;
        if ((data[p + i] & 0xc0) === 0x80) {
          // A continuation byte. Four of them, or no lead byte in this chunk,
          // is invalid UTF-8 that the decoder replaces as it is.
          if (state[kBufferedBytes] >= 4 || i === 0) {
            state[kBufferedBytes] = 0;
            break;
          }
        } else {
          if ((data[p + i] & 0xe0) === 0xc0) {
            state[kMissingBytes] = 2;
          } else if ((data[p + i] & 0xf0) === 0xe0) {
            state[kMissingBytes] = 3;
          } else if ((data[p + i] & 0xf8) === 0xf0) {
            state[kMissingBytes] = 4;
          } else {
            state[kBufferedBytes] = 0;
            break;
          }
          if (state[kBufferedBytes] >= state[kMissingBytes]) {
            state[kMissingBytes] = 0;
            state[kBufferedBytes] = 0;
          }
          state[kMissingBytes] -= state[kBufferedBytes];
          break;
        }
      }
    } else if (encoding === UCS2) {
      if (nread % 2 === 1) {
        state[kBufferedBytes] = 1;
        state[kMissingBytes] = 1;
      } else if ((data[p + nread - 1] & 0xfc) === 0xd8) {
        state[kBufferedBytes] = 2;
        state[kMissingBytes] = 2;
      }
    } else if (encoding === BASE64 || encoding === BASE64URL) {
      state[kBufferedBytes] = nread % 3;
      if (state[kBufferedBytes] > 0) state[kMissingBytes] = 3 - state[kBufferedBytes];
    }
    if (state[kBufferedBytes] > 0) {
      nread -= state[kBufferedBytes];
      for (let j = 0; j < state[kBufferedBytes]; j++) state[kIncompleteCharactersStart + j] = data[p + nread + j];
    }
    body = nread > 0 ? makeString(data, p, p + nread, encoding) : '';
  }
  return prepend === undefined ? body : prepend + body;
}

function flush(state) {
  const encoding = state[kEncodingField];
  if (encoding === UCS2 && state[kBufferedBytes] % 2 === 1) {
    // A single trailing byte is dropped, as the JavaScript decoder did.
    state[kMissingBytes]--;
    state[kBufferedBytes]--;
  }
  if (state[kBufferedBytes] === 0) return '';
  const ret = makeString(state, kIncompleteCharactersStart, state[kBufferedBytes], encoding);
  state[kMissingBytes] = 0;
  state[kBufferedBytes] = 0;
  return ret;
}

// Indexed by the enum values; a literal so that no inherited setter runs.
const encodings = ['ascii', 'utf8', 'base64', 'utf16le', 'latin1', 'hex', 'buffer', 'base64url'];

module.exports = {
  kIncompleteCharactersStart,
  kIncompleteCharactersEnd,
  kMissingBytes,
  kBufferedBytes,
  kEncodingField,
  kNumFields,
  encodings,
  kSize: kNumFields,
  decode,
  flush,
};

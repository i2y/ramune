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
// Ramune's internalBinding('stream_wrap'): the exports of Node.js v26.14.0's
// src/stream_wrap.cc. The stream machinery is binding:stream_base's.
'use strict';

const {
  ObjectDefineProperty,
} = primordials;

const base = require('binding:stream_base');

const binding = {
  ShutdownWrap: base.ShutdownWrap,
  WriteWrap: base.WriteWrap,
};
// NODE_DEFINE_CONSTANT: read-only and not configurable.
const constants = [
  ['kReadBytesOrError', base.kReadBytesOrError],
  ['kArrayBufferOffset', base.kArrayBufferOffset],
  ['kBytesWritten', base.kBytesWritten],
  ['kLastWriteWasAsync', base.kLastWriteWasAsync],
  ['kLastWriteErr', base.kLastWriteErr],
];
for (let i = 0; i < constants.length; i++) {
  ObjectDefineProperty(binding, constants[i][0], {
    __proto__: null, value: constants[i][1], writable: false, enumerable: true, configurable: false,
  });
}
binding.streamBaseState = base.streamBaseState;

module.exports = binding;

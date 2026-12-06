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
// Ramune's internalBinding('uv'): a port of Node.js v26.14.0's src/uv.cc,
// over libuv's errors of the platform the runtime is built for
// (internal/nodeconst), which internalBinding('ramune').nodeConstants()
// holds as [code, name, message] in the order of libuv's UV_ERRNO_MAP.
'use strict';

const {
  Map,
  MapPrototypeSet,
  MathTrunc,
  NumberIsNaN,
  ObjectDefineProperty,
  SafeMap,
} = primordials;

const assert = require('internal/assert');

const errors = internalBinding('ramune').nodeConstants().uv;

// The errors by code, for uv_err_name_r and uv_strerror_r, which switch
// over the codes of UV_ERRNO_MAP.
const byCode = new SafeMap();
for (let i = 0; i < errors.length; i++) byCode.set(errors[i][0], errors[i]);

// The int32_t that args[0].As<v8::Int32>()->Value() reads. The cast is not
// checked, so only a number has one: V8 casts a double that is not an int32
// to int32_t, which drops the fraction. Out of range the cast is undefined in
// C++; on arm64 it saturates, and NaN is 0, as here.
function int32(value) {
  assert(typeof value === 'number');
  if (NumberIsNaN(value)) return 0;
  value = MathTrunc(value);
  if (value > 2147483647) return 2147483647;
  if (value < -2147483648) return -2147483648;
  return value;
}

function errname(err) {
  // Node warns of DEP0119 here under --pending-deprecation, which the
  // runtime does not have.
  err = int32(err);
  assert(err < 0);
  const entry = byCode.get(err);
  return entry !== undefined ? entry[1] : `Unknown system error ${err}`;
}

function getErrorMap() {
  // This can't return a SafeMap, because the uv binding can be referenced
  // by user code by using `process.binding('uv').getErrorMap()`.
  const map = new Map();
  for (let i = 0; i < errors.length; i++) {
    MapPrototypeSet(map, errors[i][0], [errors[i][1], errors[i][2]]);
  }
  return map;
}

function getErrorMessage(err) {
  err = int32(err);
  assert(err < 0);
  const entry = byCode.get(err);
  return entry !== undefined ? entry[2] : `Unknown system error ${err}`;
}

// Initialize: errname, a read-only UV_<name> for each error, then
// getErrorMap and getErrorMessage.
const binding = { errname };
for (let i = 0; i < errors.length; i++) {
  ObjectDefineProperty(binding, `UV_${errors[i][1]}`, {
    __proto__: null,
    value: errors[i][0],
    writable: false,
    enumerable: true,
    configurable: false,
  });
}
binding.getErrorMap = getErrorMap;
binding.getErrorMessage = getErrorMessage;

module.exports = binding;

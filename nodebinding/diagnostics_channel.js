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
// Ramune's internalBinding('diagnostics_channel'): a port of Node.js
// v26.14.0's src/node_diagnostics_channel.cc. Ramune has no native channels,
// so this binding holds the subscriber counts for the JavaScript
// implementation and the link callback no native channel ever calls.
'use strict';

const {
  Uint32Array,
} = primordials;

// Node's AliasedUint32Array starts with kInitialChannelCapacity entries.
// JavaScript channels read and write the counts through this array, as they
// do Node's. It never grows here: growth is needed only when a native channel
// is created, and Ramune has no native channels.
const subscribers = new Uint32Array(1024);

let linkCallback;

module.exports = {
  __proto__: null,
  subscribers,
  // Keep the callback for the same reason Node keeps it: the JavaScript side
  // installs it once for native channels created before or after that. No
  // native channel exists in Ramune, so nothing calls it.
  linkNativeChannel(callback) {
    linkCallback = callback;
  },
  // Native channels with status callbacks receive these notifications in
  // Node. There are no native channels here, so there is nothing to notify.
  notifyChannelActive(index) {},
  notifyChannelInactive(index) {},
};

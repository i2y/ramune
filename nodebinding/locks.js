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
// Ramune's internalBinding('locks'): a port of Node.js v26.14.0's
// src/node_locks.cc. The queue and the held locks are the Go native's
// (locks.go), shared with the worker threads of this Runtime's tree. The
// promises and callbacks are JavaScript's here, as a value of one Runtime
// can never cross into another. A grant or steal of another Runtime arrives
// as an event of this Runtime's event loop, where node_locks.cc schedules
// ProcessQueue with SetImmediateThreadsafe.
'use strict';

const {
  Error,
  Promise,
  PromisePrototypeThen,
  PromiseResolve,
  ReflectApply,
  SafeMap,
  StringFromCharCode,
  Uint8Array,
} = primordials;

const {
  isPromise,
} = require('internal/util/types');

const ramune = internalBinding('ramune');
const native = ramune.locks;
const queueTask = ramune.queueTask;
const markPromiseAsHandled = internalBinding('util').markPromiseAsHandled;

const LOCK_MODE_SHARED = 'shared';
const LOCK_MODE_EXCLUSIVE = 'exclusive';
const LOCK_STOLEN_ERROR = 'LOCK_STOLEN';

// Lock names are UTF-16 strings, not UTF-8 text: a lone surrogate is a
// different resource name, as the Web Locks standard's DOMString has it.
// They cross the Go native as little-endian code units.
function utf16Bytes(value) {
  const bytes = new Uint8Array(value.length * 2);
  for (let i = 0; i < value.length; i++) {
    const unit = value.charCodeAt(i);
    bytes[i * 2] = unit & 0xff;
    bytes[i * 2 + 1] = unit >> 8;
  }
  return bytes;
}

function stringFromUTF16Bytes(bytes) {
  let result = '';
  for (let i = 0; i + 1 < bytes.length; i += 2) {
    result += StringFromCharCode(bytes[i] | (bytes[i + 1] << 8));
  }
  return result;
}

// The requests this Runtime's binding made, by the number it gave the Go
// manager. Numbers are per Runtime; requests of different Runtimes are
// different Go records, so they never collide.
const requests = new SafeMap();
let nextRequestID = 0;

function promiseCapability() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function lockStolenError() {
  return new Error(LOCK_STOLEN_ERROR);
}

function settleStolen(id) {
  const record = requests.get(id);
  if (record === undefined || record.stolen) return;
  record.stolen = true;
  record.reject(lockStolenError());
}

// processQueue is ProcessQueue(env): ask the manager for one request of this
// Runtime that can make progress, run its callback, and repeat. The manager
// wakes the other Runtimes whose requests it passes over.
function processQueue() {
  for (;;) {
    const action = native('process');
    if (action === null || action === undefined) return;
    if (action[0] === 'miss') {
      handleMiss(action[1]);
      // node_locks.cc returns from ProcessQueue after an ifAvailable miss.
      return;
    }
    handleGrant(action);
  }
}

function releaseAndFinish(record, result, rejected) {
  requests.delete(record.id);
  const wasStolen = native('release', record.id);
  // node_locks.cc settles the released promise before it processes the
  // queue, so its reactions are ahead of the next lock callback's.
  if (!record.stolen && !wasStolen) {
    if (rejected) {
      record.reject(result);
    } else {
      record.resolve(result);
    }
  }
  processQueue();
}

function finishHeld(record, result, rejected) {
  releaseAndFinish(record, result, rejected);
}

function attachHeldResult(record, result) {
  if (isPromise(result)) {
    PromisePrototypeThen(result,
      (value) => finishHeld(record, value, false),
      (error) => finishHeld(record, error, true));
    return;
  }
  finishHeld(record, result, false);
}

function handleGrant(action) {
  const id = action[1];
  const record = requests.get(id);
  if (record === undefined) return;

  // A steal first rejects the released promises of the locks it took. The
  // victims of another Runtime arrive as stolen events; this Runtime's are
  // in the action, as node_locks.cc rejects them before the steal callback.
  const stolen = action[5];
  for (let i = 0; i < stolen.length; i++) settleStolen(stolen[i]);

  const internalLock = {
    __proto__: null,
    name: stringFromUTF16Bytes(action[2]),
    mode: action[3],
    clientId: action[4],
  };
  let result;
  try {
    result = ReflectApply(record.callback, undefined, [internalLock]);
  } catch (error) {
    // The Web Locks algorithm releases a lock whose callback throws. Node's
    // callback error path rejects the request's promise; releasing first is
    // the standard's recovery of the resource.
    native('release', record.id);
    requests.delete(record.id);
    record.reject(error);
    processQueue();
    return;
  }
  attachHeldResult(record, result);
}

function finishMiss(record, result, rejected) {
  if (rejected) {
    record.reject(result);
  } else {
    record.resolve(result);
  }
}

function handleMiss(id) {
  const record = requests.get(id);
  if (record === undefined) return;
  requests.delete(id);
  let result;
  try {
    result = ReflectApply(record.callback, undefined, [null]);
  } catch (error) {
    finishMiss(record, error, true);
    return;
  }
  if (isPromise(result)) {
    PromisePrototypeThen(result,
      (value) => finishMiss(record, value, false),
      (error) => finishMiss(record, error, true));
    return;
  }
  finishMiss(record, result, false);
}

native('onEvent', function onLockEvent(kind, id) {
  if (kind === 'stolen') {
    settleStolen(id);
    return;
  }
  if (kind === 'process') {
    queueTask(processQueue);
  }
});

// LockManager::Request. The callback runs before this returns when the lock
// is grantable, as in Node.
function request(name, clientId, mode, steal, ifAvailable, callback) {
  const capability = promiseCapability();
  // node_locks.cc marks both internal promises handled, so a rejection the
  // caller never observes is not an unhandled rejection.
  markPromiseAsHandled(capability.promise);
  const id = ++nextRequestID;
  requests.set(id, {
    __proto__: null,
    id,
    callback,
    resolve: capability.resolve,
    reject: capability.reject,
    stolen: false,
  });
  native('request', id, utf16Bytes(name), clientId, mode, steal, ifAvailable);
  processQueue();
  return capability.promise;
}

// LockManager::Query. The native returns the entries as flat arrays so the
// objects' property order is node_locks.cc's: name, mode, clientId.
function query() {
  const result = native('query');
  function entries(list) {
    const out = [];
    for (let i = 0; i < list.length; i++) {
      out.push({
        name: stringFromUTF16Bytes(list[i][0]),
        mode: list[i][1],
        clientId: list[i][2],
      });
    }
    return out;
  }
  return PromiseResolve({
    held: entries(result[0]),
    pending: entries(result[1]),
  });
}

module.exports = {
  __proto__: null,
  request,
  query,
  LOCK_MODE_SHARED,
  LOCK_MODE_EXCLUSIVE,
  LOCK_STOLEN_ERROR,
};

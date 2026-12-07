'use strict';
// structuredClone, MessagePort and Worker serialization error differential
// cases. One case per entry; a case returns a value or a promise of one,
// which ../buffer/run.js serializes.
const {
  Worker, MessageChannel, BroadcastChannel, markAsUncloneable,
} = require('worker_threads');

function errInfo(e) {
  if (e === null || typeof e !== 'object') return ['thrown', typeof e, String(e)];
  return ['error', e.name, e.code === undefined ? null : e.code, e.message,
    e instanceof DOMException, e.code === 25, e instanceof TypeError];
}
function capture(fn) {
  try {
    return ['returned', typeof fn()];
  } catch (e) {
    return errInfo(e);
  }
}
// Node's MessagePort postMessage returns a boolean while the web version does
// not; only whether it throws is part of these cases.
function postCapture(fn) {
  try {
    fn();
    return 'posted';
  } catch (e) {
    return errInfo(e);
  }
}
function closeAll(ports) {
  for (const port of ports) {
    try { port.close(); } catch (_) {}
  }
}
function portPost(arg) {
  const { port1, port2 } = new MessageChannel();
  try {
    return postCapture(() => port1.postMessage('v', arg));
  } finally {
    port1.close();
    port2.close();
  }
}
function detachedBuffer(length) {
  const buffer = new ArrayBuffer(length);
  buffer.transfer();
  return buffer;
}
function waitFor(emitter, event) {
  return new Promise((resolve) => emitter.once(event, resolve));
}
function constructorCapture(options, after) {
  return new Promise((resolve) => {
    let worker;
    try {
      worker = new Worker('', Object.assign({ eval: true }, options));
    } catch (e) {
      resolve(errInfo(e));
      return;
    }
    let finished = false;
    const finish = (value) => {
      if (finished) return;
      finished = true;
      resolve(value);
    };
    worker.on('error', (e) => finish(errInfo(e)));
    worker.on('exit', () => finish(['created', after ? after() : null]));
    worker.terminate();
  });
}
function parentPortProbeSource() {
  return [
    "'use strict';",
    "const { parentPort } = require('worker_threads');",
    "function errInfo(e) {",
    "  if (e === null || typeof e !== 'object') return ['thrown', typeof e, String(e)];",
    "  return ['error', e.name, e.code === undefined ? null : e.code, e.message,",
    "    e instanceof DOMException, e.code === 25, e instanceof TypeError];",
    "}",
    "function capture(fn) {",
    "  try { fn(); return 'posted'; } catch (e) { return errInfo(e); }",
    "}",
    "const results = {",
    "  invalidObject: capture(() => parentPort.postMessage('v', [{}])),",
    "  invalidPrimitive: capture(() => parentPort.postMessage('v', [1])),",
    "  transferArgNumber: capture(() => parentPort.postMessage('v', 1)),",
    "  optionsTransferNumber: capture(() => parentPort.postMessage('v', { transfer: 1 })),",
    "  optionsTransferArrayNumber: capture(() => parentPort.postMessage('v', { transfer: [1] })),",
    "  sourcePort: capture(() => parentPort.postMessage('v', [parentPort])),",
    "  cloneFunction: capture(() => parentPort.postMessage(function() {})),",
    "  clonePromise: capture(() => parentPort.postMessage(Promise.resolve(1))),",
    "};",
    "parentPort.postMessage(results);",
  ].join('\n');
}

module.exports = [
  // 0-4: structuredClone's transfer option conversion.
  () => capture(() => structuredClone({}, { transfer: [1] })),
  () => capture(() => structuredClone({}, { transfer: [new ArrayBuffer(1), 1] })),
  () => capture(() => structuredClone({}, { transfer: 1 })),
  () => capture(() => structuredClone({}, { transfer: {} })),
  () => capture(() => structuredClone({}, 1)),

  // 5-11: structuredClone's transfer list validation.
  () => capture(() => structuredClone({}, { transfer: [{}] })),
  () => capture(() => structuredClone({}, { transfer: [function() {}] })),
  () => capture(() => structuredClone({}, { transfer: [new SharedArrayBuffer(1)] })),
  () => capture(() => {
    const buffer = new ArrayBuffer(1);
    return structuredClone({}, { transfer: [buffer, buffer] });
  }),
  () => {
    const channel = new MessageChannel();
    try {
      return capture(() => structuredClone({}, { transfer: [channel.port1, channel.port1] }));
    } finally {
      closeAll([channel.port1, channel.port2]);
    }
  },
  () => capture(() => structuredClone({}, { transfer: [detachedBuffer(1)] })),
  () => {
    const carrier = new MessageChannel();
    const moved = new MessageChannel();
    try {
      carrier.port1.postMessage('move', [moved.port1]);
      return capture(() => structuredClone({}, { transfer: [moved.port1] }));
    } finally {
      closeAll([carrier.port1, carrier.port2, moved.port1, moved.port2]);
    }
  },

  // 12-13: detached memory in the cloned value.
  () => capture(() => structuredClone(detachedBuffer(2))),
  () => capture(() => {
    const buffer = new ArrayBuffer(8);
    const view = new Uint8Array(buffer);
    buffer.transfer();
    return structuredClone(view);
  }),

  // 14-26: values structuredClone cannot clone.
  () => capture(() => structuredClone(function() {})),
  () => capture(() => structuredClone(function namedClone() {})),
  () => capture(() => structuredClone(() => {})),
  () => capture(() => structuredClone(Symbol('x'))),
  () => capture(() => structuredClone(new WeakMap())),
  () => capture(() => structuredClone(new WeakSet())),
  () => capture(() => structuredClone(Promise.resolve(1))),
  () => capture(() => structuredClone({ f: function() {} })),
  () => capture(() => structuredClone({ s: Symbol('x') })),
  () => capture(() => structuredClone([Promise.resolve(1)])),
  () => {
    const channel = new MessageChannel();
    try {
      return capture(() => structuredClone(channel.port1));
    } finally {
      closeAll([channel.port1, channel.port2]);
    }
  },
  () => capture(() => structuredClone(new MessageChannel())),
  () => {
    const value = {};
    markAsUncloneable(value);
    return capture(() => structuredClone(value));
  },

  // 27-36: MessagePort postMessage's transfer list validation.
  () => portPost([{}]),
  () => portPost([function() {}]),
  () => portPost([1]),
  () => portPost([Symbol('x')]),
  () => portPost([new SharedArrayBuffer(1)]),
  () => {
    const buffer = new ArrayBuffer(1);
    return portPost([buffer, buffer]);
  },
  () => {
    const carrier = new MessageChannel();
    const duplicate = new MessageChannel();
    try {
      return postCapture(() => carrier.port1.postMessage('v', [duplicate.port1, duplicate.port1]));
    } finally {
      closeAll([carrier.port1, carrier.port2, duplicate.port1, duplicate.port2]);
    }
  },
  () => portPost([detachedBuffer(1)]),
  () => {
    const channel = new MessageChannel();
    try {
      return postCapture(() => channel.port1.postMessage('v', [channel.port1]));
    } finally {
      closeAll([channel.port1, channel.port2]);
    }
  },
  () => {
    const carrier = new MessageChannel();
    const moved = new MessageChannel();
    try {
      carrier.port1.postMessage('move', [moved.port1]);
      return postCapture(() => carrier.port1.postMessage('v', [moved.port1]));
    } finally {
      closeAll([carrier.port1, carrier.port2, moved.port1, moved.port2]);
    }
  },

  // 37-43: MessagePort postMessage's transfer argument conversion.
  () => portPost(1),
  () => portPost('x'),
  () => portPost({ transfer: 1 }),
  () => portPost({ transfer: [1] }),
  () => portPost({ [Symbol.iterator]: function*() { yield 1; } }),
  () => portPost({}),
  () => {
    const buffer = new ArrayBuffer(4);
    const result = portPost([buffer]);
    return [result, buffer.byteLength];
  },

  // 44-45: BroadcastChannel serializes its message.
  () => {
    const channel = new BroadcastChannel('errors');
    try {
      return postCapture(() => channel.postMessage(function() {}));
    } finally {
      channel.close();
    }
  },
  () => {
    const channel = new BroadcastChannel('errors');
    try {
      return postCapture(() => channel.postMessage({ p: Promise.resolve(1) }));
    } finally {
      channel.close();
    }
  },

  // 46-57: the Worker constructor's workerData and transferList.
  () => constructorCapture({ transferList: [1] }),
  () => constructorCapture({ transferList: [{}] }),
  () => constructorCapture({ transferList: [new SharedArrayBuffer(1)] }),
  () => constructorCapture({ transferList: (() => { const b = new ArrayBuffer(1); return [b, b]; })() }),
  () => constructorCapture({ transferList: [detachedBuffer(1)] }),
  async () => {
    const channel = new MessageChannel();
    try {
      return await constructorCapture({ transferList: [channel.port1, channel.port1] });
    } finally {
      closeAll([channel.port1, channel.port2]);
    }
  },
  () => constructorCapture({ transferList: 1 }),
  () => {
    const buffer = new ArrayBuffer(2);
    return constructorCapture({ transferList: { 0: buffer, length: 1 } }, () => buffer.byteLength);
  },
  () => constructorCapture({ transferList: { 0: {}, length: 1 } }),
  () => constructorCapture({ workerData: function() {} }),
  () => constructorCapture({ workerData: Promise.resolve(1) }),
  () => constructorCapture({ workerData: { f: function() {} } }),

  // 58: Worker.prototype.postMessage, over the hub serializer.
  async () => {
    const worker = new Worker('setTimeout(function() {}, 10000)', { eval: true });
    await waitFor(worker, 'online');
    const duplicate = new ArrayBuffer(1);
    const detached = detachedBuffer(1);
    const results = {
      invalidObject: postCapture(() => worker.postMessage('v', [{}])),
      invalidPrimitive: postCapture(() => worker.postMessage('v', [1])),
      duplicateArrayBuffer: postCapture(() => worker.postMessage('v', [duplicate, duplicate])),
      detachedArrayBuffer: postCapture(() => worker.postMessage('v', [detached])),
      sharedArrayBuffer: postCapture(() => worker.postMessage('v', [new SharedArrayBuffer(1)])),
      transferArgNumber: postCapture(() => worker.postMessage('v', 1)),
      optionsTransferNumber: postCapture(() => worker.postMessage('v', { transfer: 1 })),
      optionsTransferArrayNumber: postCapture(() => worker.postMessage('v', { transfer: [1] })),
      cloneFunction: postCapture(() => worker.postMessage(function() {})),
      clonePromise: postCapture(() => worker.postMessage(Promise.resolve(1))),
      cloneObjectFunction: postCapture(() => worker.postMessage({ f: function() {} })),
    };
    await worker.terminate();
    return results;
  },

  // 59: parentPort.postMessage inside a worker, over the same hub serializer.
  async () => {
    const worker = new Worker(parentPortProbeSource(), { eval: true });
    const messagePromise = waitFor(worker, 'message');
    const exitPromise = waitFor(worker, 'exit');
    const message = await messagePromise;
    await exitPromise;
    return message;
  },

  // 60-61: a transferred port still serializes what is posted through it,
  // then drops the message.
  () => {
    const carrier = new MessageChannel();
    const moved = new MessageChannel();
    try {
      carrier.port1.postMessage('move', [moved.port1]);
      return {
        invalidObject: postCapture(() => moved.port1.postMessage('v', [{}])),
        transferArgNumber: postCapture(() => moved.port1.postMessage('v', 1)),
        cloneFunction: postCapture(() => moved.port1.postMessage(function() {})),
      };
    } finally {
      closeAll([carrier.port1, carrier.port2, moved.port1, moved.port2]);
    }
  },
  () => {
    const carrier = new MessageChannel();
    const moved = new MessageChannel();
    const buffer = new ArrayBuffer(4);
    try {
      carrier.port1.postMessage('move', [moved.port1]);
      const result = postCapture(() => moved.port1.postMessage('v', [buffer]));
      return [result, buffer.byteLength];
    } finally {
      closeAll([carrier.port1, carrier.port2, moved.port1, moved.port2]);
    }
  },

  // 62: malformed iterables fall back to the options dictionary in
  // postMessage's union conversion, while user exceptions propagate.
  () => {
    const channel = new MessageChannel();
    const typeError = new TypeError('user type error');
    try {
      return {
        nextNotFunction: postCapture(() => channel.port1.postMessage('v', { [Symbol.iterator]() { return { next: 1 }; } })),
        stepPrimitive: postCapture(() => channel.port1.postMessage('v', { [Symbol.iterator]() { return { next() { return 1; } }; } })),
        userTypeError: postCapture(() => channel.port1.postMessage('v', { [Symbol.iterator]() { throw typeError; } })),
        userNull: postCapture(() => channel.port1.postMessage('v', { [Symbol.iterator]() { throw null; } })),
        structuredCloneMalformed: capture(() => structuredClone('v', { transfer: { [Symbol.iterator]() { return { next: 1 }; } } })),
      };
    } finally {
      closeAll([channel.port1, channel.port2]);
    }
  },

  // 63-64: the Worker constructor reads transferList as an array-like
  // object, so a string's characters are list items and a primitive with no
  // positive length is ignored.
  () => constructorCapture({ transferList: 'x' }),
  () => constructorCapture({ transferList: false }),

  // 65: platform objects and objects that are transferable only through a
  // transfer list.
  () => ({
    globalThis: capture(() => structuredClone(globalThis)),
    url: capture(() => structuredClone(new URL('https://example.com/'))),
    readableStream: capture(() => structuredClone(new ReadableStream())),
    writableStream: capture(() => structuredClone(new WritableStream())),
    transformStream: capture(() => structuredClone(new TransformStream())),
  }),

  // 66: native and bound functions have no script source; their detail is
  // the native-function source text V8 prints.
  () => ({
    bound: capture(() => structuredClone(function() {}.bind())),
    native: capture(() => structuredClone(Math.max)),
  }),

  // 67: markAsUncloneable has no effect on buffers and views, shared ones
  // included; on an object it does.
  () => {
    const sab = new SharedArrayBuffer(4);
    const ab = new ArrayBuffer(4);
    const view = new Uint8Array(4);
    const object = {};
    [sab, ab, view, object].forEach((v) => markAsUncloneable(v));
    return [sab, ab, view, object].map((v) => capture(() => Object.prototype.toString.call(structuredClone(v))));
  },

  // 68: missing arguments and methods called on other objects.
  () => {
    const { port1, port2 } = new MessageChannel();
    const closed = new BroadcastChannel('webmessaging-closed');
    closed.close();
    const bc = new BroadcastChannel('webmessaging-zero');
    const nameGetter = Object.getOwnPropertyDescriptor(BroadcastChannel.prototype, 'name').get;
    try {
      return [
        capture(() => new MessageEvent()),
        capture(() => new MessageEvent('message').initMessageEvent()),
        capture(() => new MessagePort()),
        capture(() => port1.postMessage()),
        capture(() => MessagePort.prototype.postMessage.call({}, 1)),
        capture(() => MessagePort.prototype.start.call({})),
        capture(() => MessagePort.prototype.close.call({})),
        capture(() => new BroadcastChannel()),
        capture(() => bc.postMessage()),
        capture(() => closed.postMessage(1)),
        capture(() => BroadcastChannel.prototype.postMessage.call({}, 1)),
        capture(() => BroadcastChannel.prototype.close.call({})),
        capture(() => nameGetter.call({})),
        capture(() => structuredClone()),
      ];
    } finally {
      bc.close();
      closeAll([port1, port2]);
    }
  },

  // 69: postMessage reads an Array transfer list by its length and indices,
  // in the argument and in options.transfer, while structuredClone's
  // sequence conversion uses the iterator.
  () => {
    function ownIterator(items) {
      items[Symbol.iterator] = function* () {};
      return items;
    }
    const a = new ArrayBuffer(4);
    const b = new ArrayBuffer(4);
    const c = new ArrayBuffer(4);
    return [
      portPost(ownIterator([a])), a.byteLength,
      portPost({ transfer: ownIterator([b]) }), b.byteLength,
      capture(() => structuredClone('v', { transfer: ownIterator([c]) })), c.byteLength,
    ];
  },

  // 70: the Worker constructor's transferList is an array iterator over the
  // option: a Set gives nothing, an array-like object its elements, and its
  // length goes through ToLength.
  async () => {
    const inSet = new ArrayBuffer(4);
    const arrayLike = new ArrayBuffer(4);
    const set = await constructorCapture({ transferList: new Set([inSet]) }, () => inSet.byteLength);
    const like = await constructorCapture({ transferList: { length: 1, 0: arrayLike } }, () => arrayLike.byteLength);
    let bigint;
    try {
      new Worker('', { eval: true, transferList: { length: 1n } }).terminate();
      bigint = 'created';
    } catch (e) {
      bigint = [e.name, e instanceof TypeError];
    }
    return [set, like, bigint];
  },

  // 71: Worker.prototype.postMessage with no argument.
  () => new Promise((resolve) => {
    const worker = new Worker('setInterval(() => {}, 1000)', { eval: true });
    const result = capture(() => worker.postMessage());
    worker.on('exit', () => resolve(result));
    worker.terminate();
  }),

  // 72: a message posted through a closed port, a transferred one, or one
  // whose entangled port closed is dropped, and the ports it carries are
  // closed: their entangled ports get close.
  () => new Promise((resolve) => {
    const log = [];
    function watch(label) {
      const channel = new MessageChannel();
      channel.port2.on('close', () => log.push(label));
      channel.port2.on('message', (m) => log.push(['message', label, m]));
      return channel.port1;
    }
    const closed = new MessageChannel();
    closed.port1.close();
    closed.port1.postMessage('x', [watch('through a closed port')]);
    const moved = new MessageChannel();
    const clone = structuredClone(moved.port1, { transfer: [moved.port1] });
    moved.port1.postMessage('y', [watch('through a transferred port')]);
    const alone = new MessageChannel();
    alone.port2.close();
    setTimeout(() => {
      alone.port1.postMessage('z', [watch('to a closed partner')]);
      setTimeout(() => {
        clone.close();
        moved.port2.close();
        resolve(log.sort());
      }, 100);
    }, 50);
  }),

  // 73: the same through a closed port whose entangled port went to a
  // worker, a message that would leave the Runtime.
  () => new Promise((resolve) => {
    const log = [];
    const channel = new MessageChannel();
    const worker = new Worker('', { eval: true });
    worker.postMessage(null, [channel.port2]);
    channel.port1.close();
    const carried = new MessageChannel();
    carried.port2.on('close', () => log.push('closed'));
    channel.port1.postMessage('x', [carried.port1]);
    worker.on('exit', () => setTimeout(() => resolve(log), 50));
  }),
];

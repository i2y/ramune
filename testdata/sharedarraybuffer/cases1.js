'use strict';
// SharedArrayBuffer and Atomics differential cases. One case per entry; a
// case returns a value or a promise of one, which ../buffer/run.js
// serializes. Cases that check an error the engine throws return its name
// only: the messages are the engine's own.
const util = require('util');
const { Worker, MessageChannel } = require('worker_threads');

function errName(e) {
  return e === null || typeof e !== 'object' ? ['thrown', typeof e] : [e.name, e.code === undefined ? null : e.code];
}
function errInfo(e) {
  return e === null || typeof e !== 'object' ? ['thrown', typeof e] : [e.name, e.code === undefined ? null : e.code, e.message];
}
function throws(fn, describe) {
  try {
    return ['returned', fn()];
  } catch (e) {
    return (describe || errName)(e);
  }
}
function bytes(buffer, offset, length) {
  return Array.from(new Uint8Array(buffer, offset, length));
}

const integerTypes = [Int8Array, Uint8Array, Int16Array, Uint16Array, Int32Array, Uint32Array, BigInt64Array, BigUint64Array];
const allTypes = [Int8Array, Uint8Array, Uint8ClampedArray, Int16Array, Uint16Array, Int32Array, Uint32Array,
  Float32Array, Float64Array, BigInt64Array, BigUint64Array];

// A worker that runs src with workerData, and resolves with its messages
// and its exit code.
function runWorker(src, workerData, onMessage) {
  return new Promise((resolve) => {
    const w = new Worker(src, { eval: true, workerData });
    const log = [];
    w.on('message', (m) => {
      log.push(onMessage ? onMessage(m, w) : m);
    });
    w.on('error', (e) => log.push(['error', errInfo(e)]));
    w.on('exit', (code) => resolve([log, code]));
  });
}

module.exports = [
  // 0: the shape of an instance.
  () => {
    const sab = new SharedArrayBuffer(16);
    return [typeof sab, Object.prototype.toString.call(sab), sab instanceof SharedArrayBuffer,
      sab instanceof ArrayBuffer, sab.byteLength, Object.getPrototypeOf(sab) === SharedArrayBuffer.prototype];
  },
  // 1: util.types.
  () => {
    const sab = new SharedArrayBuffer(4);
    const ab = new ArrayBuffer(4);
    const t = util.types;
    return [t.isSharedArrayBuffer(sab), t.isArrayBuffer(sab), t.isAnyArrayBuffer(sab),
      t.isSharedArrayBuffer(ab), t.isArrayBuffer(ab), t.isAnyArrayBuffer(ab),
      t.isArrayBufferView(new Int32Array(sab)), t.isTypedArray(new Int32Array(sab)),
      t.isDataView(new DataView(sab)), t.isUint8Array(new Uint8Array(sab))];
  },
  // 2: util.inspect.
  () => {
    const sab = new SharedArrayBuffer(4);
    new Uint8Array(sab).set([1, 2, 254, 255]);
    return [util.inspect(sab), util.inspect(new Int16Array(sab)), util.inspect(new DataView(sab, 1, 2)),
      util.inspect(new SharedArrayBuffer(0)), util.inspect({ sab: new SharedArrayBuffer(1) })];
  },
  // 3: every element type reads and writes the shared bytes.
  () => allTypes.map((Type) => {
    const sab = new SharedArrayBuffer(32);
    const view = new Type(sab, 8, 2);
    const big = Type.name.startsWith('Big');
    const float = Type.name.startsWith('Float');
    view[0] = big ? -3n : float ? 1.5 : 300;
    view[1] = big ? 2n ** 63n + 5n : float ? -0.25 : -2;
    const whole = new Type(sab);
    return [Type.name, String(view[0]), String(view[1]), view.buffer === sab, whole.length,
      String(whole[8 / Type.BYTES_PER_ELEMENT]), bytes(sab, 8, 2 * Type.BYTES_PER_ELEMENT)];
  }),
  // 4: typed array methods on a shared buffer.
  () => {
    const sab = new SharedArrayBuffer(16);
    const a = new Int32Array(sab);
    a.set([4, 3, 2, 1]);
    a.sort();
    const mapped = Array.from(a.map((x) => x * 10));
    const sub = a.subarray(1, 3);
    sub.fill(7);
    return [Array.from(a), mapped, sub.buffer === sab, sub.byteOffset, a.indexOf(7), a.includes(4),
      Array.from(a.slice(2)), a.slice(2).buffer instanceof ArrayBuffer, Array.from(new Uint8Array(sab, 0, 4)),
      Array.from(Int32Array.from(a)), a.join('-'), JSON.stringify(a)];
  },
  // 5: DataView.
  () => {
    const sab = new SharedArrayBuffer(16);
    const d = new DataView(sab, 2);
    d.setUint16(0, 0xabcd);
    d.setFloat64(4, Math.PI, true);
    d.setBigInt64(4, -1n);
    d.setInt8(13, -5);
    return [d.getUint16(0), d.getUint16(0, true), String(d.getBigUint64(4)), d.getInt8(13), d.buffer === sab,
      d.byteOffset, d.byteLength, bytes(sab, 0, 16)];
  },
  // 6: the Atomics operations on every integer type.
  () => integerTypes.map((Type) => {
    const a = new Type(new SharedArrayBuffer(16));
    const n = Type.name.startsWith('Big') ? BigInt : Number;
    return [Type.name].concat([Atomics.store(a, 1, n(5)), Atomics.add(a, 1, n(3)), Atomics.sub(a, 1, n(1)),
      Atomics.and(a, 1, n(6)), Atomics.or(a, 1, n(1)), Atomics.xor(a, 1, n(2)), Atomics.exchange(a, 1, n(9)),
      Atomics.compareExchange(a, 1, n(9), n(-1)), Atomics.compareExchange(a, 1, n(9), n(4)), Atomics.load(a, 1),
      a[1], Atomics.sub(a, 0, n(1)), a[0]].map(String));
  }),
  // 7: Atomics.store's conversions and results.
  () => {
    const a = new Int8Array(new SharedArrayBuffer(8));
    const b = new BigInt64Array(new SharedArrayBuffer(16));
    return [Atomics.store(a, 0, 300), a[0], Object.is(Atomics.store(a, 1, -0), 0), Atomics.store(a, 2, 3.7), a[2],
      Atomics.store(a, 3, '12'), Atomics.store(a, 4, true), String(Atomics.store(b, 0, 2n ** 70n + 5n)), String(b[0])];
  },
  // 8: Atomics.isLockFree.
  () => [1, 2, 3, 4, 5, 8, 16].map((n) => Atomics.isLockFree(n)),
  // 9: Atomics.wait that does not block.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(16));
    ia[1] = 5;
    const big = new BigInt64Array(new SharedArrayBuffer(16));
    return [Atomics.wait(ia, 0, 0, 0), Atomics.wait(ia, 0, 1), Atomics.wait(ia, 1, 5, 0), Atomics.wait(ia, 1, 4),
      Atomics.wait(ia, 0, 0, -5), Atomics.wait(ia, 0, 0, -Infinity), Atomics.wait(big, 0, 0n, 0),
      Atomics.wait(big, 0, 1n), Atomics.wait(ia, 0, '0', 0), Atomics.wait(ia, 0, 2 ** 32, 0)];
  },
  // 10: Atomics.wait with a timeout.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(4));
    const t0 = Date.now();
    const result = Atomics.wait(ia, 0, 0, 50);
    return [result, Date.now() - t0 >= 45];
  },
  // 11: Atomics.waitAsync that settles at once.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(8));
    const r1 = Atomics.waitAsync(ia, 0, 0, 0);
    const r2 = Atomics.waitAsync(ia, 0, 1);
    return [r1.async, r1.value, r2.async, r2.value, Object.keys(r1)];
  },
  // 12: Atomics.waitAsync resolved by notify, and by its timeout.
  async () => {
    const ia = new Int32Array(new SharedArrayBuffer(8));
    const a = Atomics.waitAsync(ia, 0, 0);
    const b = Atomics.waitAsync(ia, 0, 0);
    const c = Atomics.waitAsync(ia, 1, 0, 30);
    const promise = a.value instanceof Promise;
    const woken = Atomics.notify(ia, 0, 1);
    const first = await a.value;
    const keepAlive = setTimeout(() => {}, 1000);
    const timedOut = await c.value;
    const rest = Atomics.notify(ia, 0);
    const second = await b.value;
    clearTimeout(keepAlive);
    return [a.async, promise, woken, first, timedOut, rest, second];
  },
  // 13: Atomics.notify.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(8));
    return [Atomics.notify(ia, 0), Atomics.notify(ia, 1, 0), Atomics.notify(ia, 0, -1), Atomics.notify(ia, 0, Infinity),
      Atomics.notify(new Int32Array(4), 0, 1), Atomics.notify(new BigInt64Array(new SharedArrayBuffer(8)), 0)];
  },
  // 14: the errors of Atomics.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(16));
    return [
      throws(() => Atomics.wait(new Int8Array(new SharedArrayBuffer(4)), 0, 0, 0)),
      throws(() => Atomics.wait(new Uint32Array(new SharedArrayBuffer(4)), 0, 0, 0)),
      throws(() => Atomics.wait(new Int32Array(4), 0, 0, 0)),
      throws(() => Atomics.wait(ia, 4, 0, 0)),
      throws(() => Atomics.wait(ia, -1, 0, 0)),
      throws(() => Atomics.wait(new BigInt64Array(new SharedArrayBuffer(16)), 0, 0, 0)),
      throws(() => Atomics.wait(ia, 0, 0, 1n)),
      throws(() => Atomics.wait({}, 0, 0, 0)),
      throws(() => Atomics.waitAsync(new Int16Array(new SharedArrayBuffer(4)), 0, 0)),
      throws(() => Atomics.waitAsync(ia, 9, 0)),
      throws(() => Atomics.notify(new Float64Array(new SharedArrayBuffer(8)), 0)),
      throws(() => Atomics.notify(ia, 4)),
      throws(() => Atomics.add(new Float64Array(new SharedArrayBuffer(16)), 0, 1)),
      throws(() => Atomics.add(new Uint8ClampedArray(new SharedArrayBuffer(16)), 0, 1)),
      throws(() => Atomics.load(ia, 4)),
      throws(() => Atomics.add(new BigInt64Array(new SharedArrayBuffer(16)), 0, 1)),
    ];
  },
  // 15: the order in which Atomics.wait converts its arguments.
  () => {
    const ia = new Int32Array(new SharedArrayBuffer(16));
    const log = [];
    const index = { valueOf() { log.push('index'); return 0; } };
    const value = { valueOf() { log.push('value'); return 1; } };
    const timeout = { valueOf() { log.push('timeout'); return 0; } };
    const result = Atomics.wait(ia, index, value, timeout);
    const asyncResult = Atomics.waitAsync(ia, index, value, timeout).value;
    const count = { valueOf() { log.push('count'); return 1; } };
    const notified = Atomics.notify(ia, index, count);
    return [result, asyncResult, notified, log];
  },
  // 16: the constructor.
  () => [
    new SharedArrayBuffer(3.7).byteLength, new SharedArrayBuffer('5').byteLength, new SharedArrayBuffer().byteLength,
    new SharedArrayBuffer(null).byteLength, new SharedArrayBuffer(4, 5).byteLength,
    new SharedArrayBuffer(4, { maxByteLength: undefined }).growable,
    throws(() => SharedArrayBuffer(4)), throws(() => new SharedArrayBuffer(-1)),
    throws(() => new SharedArrayBuffer(2 ** 53)), throws(() => new SharedArrayBuffer(Symbol())),
    throws(() => new SharedArrayBuffer(8, { maxByteLength: 4 })), throws(() => new SharedArrayBuffer(4, { maxByteLength: -1 })),
  ],
  // 17: subclasses and the prototype of new.target.
  () => {
    class Sub extends SharedArrayBuffer {}
    const s = new Sub(8);
    const sliced = s.slice(2);
    function F() {}
    F.prototype = null;
    const r = Reflect.construct(SharedArrayBuffer, [2], F);
    return [s instanceof Sub, s.byteLength, util.types.isSharedArrayBuffer(s), sliced instanceof Sub, sliced.byteLength,
      Object.getPrototypeOf(r) === SharedArrayBuffer.prototype];
  },
  // 18: slice.
  () => {
    const sab = new SharedArrayBuffer(8);
    new Uint8Array(sab).set([0, 1, 2, 3, 4, 5, 6, 7]);
    const s = sab.slice(1, 4);
    new Uint8Array(s)[0] = 99;
    return [bytes(s), s instanceof SharedArrayBuffer, new Uint8Array(sab)[1], sab.slice(-3).byteLength,
      sab.slice(2, -2).byteLength, sab.slice(5, 2).byteLength, sab.slice().byteLength, sab.slice(-100, 100).byteLength,
      sab.slice(Infinity).byteLength, sab.slice(1.9, 3.1).byteLength];
  },
  // 19: slice's species constructor.
  () => {
    const make = (species) => {
      const s = new SharedArrayBuffer(4);
      s.constructor = { [Symbol.species]: species(s) };
      return s;
    };
    return [
      throws(() => make((s) => function() { return s; }).slice()),
      throws(() => make(() => function() { return new SharedArrayBuffer(1); }).slice()),
      throws(() => make(() => function() { return new ArrayBuffer(4); }).slice()),
      throws(() => make(() => 5).slice()),
      throws(() => make(() => () => {}).slice()),
      throws(() => { const s = new SharedArrayBuffer(4); s.constructor = 5; return s.slice(); }),
      make(() => undefined).slice().byteLength,
      make(() => null).slice().byteLength,
    ];
  },
  // 20: the members of the constructor and the prototype.
  () => {
    const proto = SharedArrayBuffer.prototype;
    const getter = (name) => Object.getOwnPropertyDescriptor(proto, name).get;
    return [
      Object.getOwnPropertyNames(proto).sort(), Object.getOwnPropertyNames(SharedArrayBuffer).sort(),
      SharedArrayBuffer.length, SharedArrayBuffer.name, Object.getOwnPropertyDescriptor(SharedArrayBuffer, 'prototype'),
      Object.getOwnPropertyDescriptor(SharedArrayBuffer, Symbol.species).get.name, SharedArrayBuffer[Symbol.species] === SharedArrayBuffer,
      ['byteLength', 'growable', 'maxByteLength'].map((n) => [getter(n).name, getter(n).length]),
      proto.slice.length, proto.slice.name, proto.grow.length, proto[Symbol.toStringTag],
      Object.getOwnPropertyDescriptor(proto, Symbol.toStringTag), Object.getOwnPropertyDescriptor(globalThis, 'SharedArrayBuffer'),
    ];
  },
  // 21: the accessors and methods called on what is not a SharedArrayBuffer.
  () => {
    const proto = SharedArrayBuffer.prototype;
    const getter = (name) => Object.getOwnPropertyDescriptor(proto, name).get;
    const sab = new SharedArrayBuffer(4);
    return [
      throws(() => getter('byteLength').call(new ArrayBuffer(1))), throws(() => getter('growable').call({})),
      throws(() => getter('maxByteLength').call(undefined)), throws(() => proto.slice.call(new ArrayBuffer(1))),
      throws(() => proto.grow.call(new ArrayBuffer(1), 2)), throws(() => sab.grow(8)), [sab.growable, sab.maxByteLength],
    ];
  },
  // 22: ArrayBuffer's accessors and methods on a SharedArrayBuffer.
  () => {
    const sab = new SharedArrayBuffer(4);
    const getter = (name) => Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, name).get;
    return [throws(() => getter('byteLength').call(sab)), throws(() => ArrayBuffer.prototype.slice.call(sab)),
      throws(() => getter('detached').call(sab)), ArrayBuffer.isView(sab)];
  },
  // 23: a growable SharedArrayBuffer.
  () => {
    const g = new SharedArrayBuffer(4, { maxByteLength: 8 });
    const tracking = new Uint8Array(g);
    g.grow(6);
    return [g.growable, g.maxByteLength, g.byteLength, tracking.length, throws(() => g.grow(5)), throws(() => g.grow(9))];
  },
  // 24: structuredClone shares the memory.
  () => {
    const sab = new SharedArrayBuffer(4);
    const clone = structuredClone(sab);
    new Uint8Array(sab)[0] = 5;
    new Uint8Array(clone)[1] = 6;
    const pair = structuredClone({ a: sab, b: sab, view: new Int16Array(sab, 2, 1) });
    pair.view[0] = -1;
    return [clone === sab, clone instanceof SharedArrayBuffer, bytes(clone), bytes(sab), pair.a === pair.b,
      pair.a === sab, pair.view.buffer === pair.a, bytes(sab)];
  },
  // 25: a SharedArrayBuffer cannot be transferred.
  () => {
    const sab = new SharedArrayBuffer(4);
    const { port1, port2 } = new MessageChannel();
    const result = [throws(() => structuredClone(sab, { transfer: [sab] })), throws(() => port1.postMessage(sab, [sab]))];
    port1.close();
    port2.close();
    return result;
  },
  // 26: Buffer over a SharedArrayBuffer.
  () => {
    const sab = new SharedArrayBuffer(8);
    const b = Buffer.from(sab, 2, 4);
    new Uint8Array(sab)[2] = 77;
    b[1] = 88;
    return [b.length, b[0], b.buffer === sab, b.byteOffset, new Uint8Array(sab)[3], Buffer.byteLength(sab),
      Buffer.from(sab).length, Buffer.isBuffer(b), b.toString('hex')];
  },
  // 27: a MessagePort delivers the same memory.
  () => new Promise((resolve) => {
    const sab = new SharedArrayBuffer(4);
    const { port1, port2 } = new MessageChannel();
    port2.on('message', (m) => {
      new Uint8Array(m.sab)[0] = 42;
      resolve([m.sab === sab, m.sab === m.again, m.sab instanceof SharedArrayBuffer, new Uint8Array(sab)[0]]);
      port1.close();
    });
    port1.postMessage({ sab, again: sab });
  }),
  // 28: a worker sees the memory of workerData and of messages.
  () => runWorker(`
    const { workerData, parentPort } = require('worker_threads');
    const ia = new Int32Array(workerData);
    ia[0] += 10;
    parentPort.once('message', (m) => {
      const view = new Uint8Array(m.buf);
      view[0] = m.value;
      parentPort.postMessage({ same: m.buf === m.again, back: m.buf, typed: m.typed.buffer === m.buf });
    });
    parentPort.postMessage(ia[0]);
  `, (() => { const sab = new SharedArrayBuffer(8); new Int32Array(sab)[0] = 5; return sab; })(), (m, w) => {
    if (typeof m === 'number') {
      const buf = new SharedArrayBuffer(2);
      w.postMessage({ buf, again: buf, typed: new Uint16Array(buf), value: 9 });
      w.buf = buf;
      return m;
    }
    return [m.same, m.typed, m.back === w.buf, new Uint8Array(w.buf)[0], new Uint8Array(m.back)[0]];
  }),
  // 29: atomic adds from two workers and the main thread.
  () => {
    const sab = new SharedArrayBuffer(32);
    const ia = new Int32Array(sab, 0, 4);
    const big = new BigInt64Array(sab, 16, 2);
    const src = `
      const { workerData } = require('worker_threads');
      const ia = new Int32Array(workerData, 0, 4);
      const big = new BigInt64Array(workerData, 16, 2);
      for (let i = 0; i < 20000; i++) { Atomics.add(ia, 0, 1); Atomics.sub(big, 0, 2n); }
    `;
    const runs = [runWorker(src, sab), runWorker(src, sab)];
    for (let i = 0; i < 20000; i++) { Atomics.add(ia, 0, 1); Atomics.sub(big, 0, 2n); }
    return Promise.all(runs).then((codes) => [Atomics.load(ia, 0), String(Atomics.load(big, 0)), codes]);
  },
  // 30: Atomics.wait in a worker, woken by the main thread, and the other
  // way round. Each side notifies until it wakes the other, which waits on
  // a value that does not change.
  () => {
    const sab = new SharedArrayBuffer(16);
    const ia = new Int32Array(sab);
    const done = runWorker(`
      const { workerData, parentPort } = require('worker_threads');
      const ia = new Int32Array(workerData);
      const woke = Atomics.wait(ia, 0, 0, 10000);
      let woken = 0;
      const deadline = Date.now() + 10000;
      while (woken === 0 && Date.now() < deadline) woken = Atomics.notify(ia, 1);
      parentPort.postMessage([woke, woken]);
    `, sab);
    let woken = 0;
    const deadline = Date.now() + 10000;
    while (woken === 0 && Date.now() < deadline) woken = Atomics.notify(ia, 0);
    const main = Atomics.wait(ia, 1, 0, 10000);
    return done.then((r) => [woken, main, r]);
  },
  // 31: Atomics.waitAsync in the main thread, settled by a worker's notify.
  () => {
    const sab = new SharedArrayBuffer(8);
    const ia = new Int32Array(sab);
    const pending = Atomics.waitAsync(ia, 0, 0);
    const done = runWorker(`
      const { workerData } = require('worker_threads');
      const ia = new Int32Array(workerData);
      setTimeout(() => { Atomics.store(ia, 0, 1); Atomics.notify(ia, 0); }, 20);
    `, sab);
    return Promise.all([pending.value, done]).then(([value, r]) => [pending.async, value, r]);
  },
  // 32: terminate() ends a worker that waits forever.
  () => {
    const sab = new SharedArrayBuffer(8);
    return new Promise((resolve) => {
      const w = new Worker(`
        const { workerData, parentPort } = require('worker_threads');
        const ia = new Int32Array(workerData);
        parentPort.postMessage('waiting');
        Atomics.wait(ia, 0, 0);
        parentPort.postMessage('woke');
      `, { eval: true, workerData: sab });
      const log = [];
      w.on('message', (m) => {
        log.push(m);
        if (m === 'waiting') setTimeout(() => w.terminate().then((code) => log.push(['terminated', code])), 50);
      });
      w.on('exit', (code) => setTimeout(() => resolve([log, code]), 10));
    });
  },
  // 33: a pending Atomics.waitAsync does not keep a worker alive.
  () => runWorker(`
    const { workerData, parentPort } = require('worker_threads');
    const ia = new Int32Array(workerData);
    const r = Atomics.waitAsync(ia, 0, 0, 100000);
    r.value.then((v) => parentPort.postMessage(['settled', v]));
    parentPort.postMessage(['async', r.async]);
  `, new SharedArrayBuffer(4)),
];

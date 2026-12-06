'use strict';
// worker_threads and MessagePort differential cases. One case per entry; a
// case returns a value or a promise of one, which ../buffer/run.js
// serializes. The workers' own files are beside this one.
const path = require('path');
const wt = require('worker_threads');
const {
  Worker, MessageChannel, MessagePort, BroadcastChannel, receiveMessageOnPort,
  markAsUntransferable, isMarkedAsUntransferable, markAsUncloneable,
  setEnvironmentData, getEnvironmentData, SHARE_ENV,
} = wt;

function errInfo(e) {
  if (e === null || typeof e !== 'object') return ['thrown', typeof e, String(e)];
  return [e.name, e.code === undefined ? null : e.code, e.message];
}
function errName(e) {
  return e === null || typeof e !== 'object' ? typeof e : [e.name, e.code === undefined ? null : e.code];
}
function file(name) { return path.join(__dirname, name); }

// run starts a worker and resolves with the events it emitted, in order;
// each message is passed through describe.
function run(filename, options, setup, describe) {
  return new Promise((resolve) => {
    const w = new Worker(filename, options);
    const log = [];
    w.on('online', () => log.push('online'));
    w.on('message', (m) => log.push(['message', describe ? describe(m) : m]));
    w.on('messageerror', (e) => log.push(['messageerror', errName(e)]));
    w.on('error', (e) => log.push(['error', errName(e)]));
    w.on('exit', (code) => { log.push(['exit', code]); resolve(log); });
    if (setup) setup(w, log);
  });
}
function evalWorker(code, options, setup, describe) {
  return run(code, Object.assign({ eval: true }, options), setup, describe);
}
function ticks(n) {
  return new Promise((resolve) => { let i = 0; (function step() { if (++i >= n) resolve(); else setImmediate(step); })(); });
}
function waitFor(emitter, event) {
  return new Promise((resolve) => emitter.once(event, resolve));
}

module.exports = [
// --- The module ---
() => Object.keys(wt),
() => [wt.isMainThread, wt.isInternalThread, wt.threadId, wt.threadName, wt.parentPort, wt.workerData, wt.resourceLimits],
() => [MessagePort === globalThis.MessagePort, MessageChannel === globalThis.MessageChannel, BroadcastChannel === globalThis.BroadcastChannel],
() => [typeof SHARE_ENV, SHARE_ENV === Symbol.for('nodejs.worker_threads.SHARE_ENV'), SHARE_ENV.description],
() => require('node:worker_threads') === wt,

// --- MessagePort as Node.js's NodeEventTarget ---
() => { const { port1, port2 } = new MessageChannel(); const r = [typeof port1.on, typeof port1.once, typeof port1.emit, typeof port1.off, typeof port1.ref, typeof port1.unref, typeof port1.hasRef]; port1.close(); port2.close(); return r; },
() => {
  const { port1, port2 } = new MessageChannel();
  const log = [];
  port1.addEventListener('message', (e) => log.push(['dom', Object.prototype.toString.call(e), e.data]));
  port1.on('message', (v) => log.push(['node', v]));
  const had = port1.emit('message', 7);
  const none = port1.emit('nothing', 1);
  port1.close(); port2.close();
  return [had, none, log];
},
() => {
  const { port1, port2 } = new MessageChannel();
  const f = () => {};
  port1.on('message', f); port1.on('message', f);
  const counts = [port1.listenerCount('message'), port1.eventNames()];
  port1.off('message', f);
  counts.push(port1.listenerCount('message'), port1.eventNames());
  port1.close(); port2.close();
  return counts;
},
() => {
  const { port1, port2 } = new MessageChannel();
  const log = [];
  port1.once('custom', (v) => log.push(['once', v && v.constructor && v.constructor.name, v && v.detail]));
  port1.emit('custom', 'a');
  port1.emit('custom', 'b');
  port1.close(); port2.close();
  return log;
},
() => {
  const { port1, port2 } = new MessageChannel();
  const log = [];
  log.push(port1.hasRef());
  port1.addEventListener('message', () => {});
  log.push(port1.hasRef());
  port1.unref();
  log.push(port1.hasRef());
  port1.on('message', () => {});
  log.push(port1.hasRef());
  port1.ref();
  log.push(port1.hasRef());
  port1.removeAllListeners('message');
  log.push(port1.listenerCount('message'));
  port1.close();
  log.push(port1.hasRef());
  port2.close();
  return log;
},
async () => {
  const { port1, port2 } = new MessageChannel();
  port1.on('message', () => {});
  port2.on('message', () => {});
  const log = [];
  port1.on('close', () => log.push(['1 close', port1.hasRef()]));
  port2.on('close', () => log.push(['2 close', port2.hasRef()]));
  port1.close();
  log.push(['after close', port1.hasRef(), port2.hasRef()]);
  await ticks(5);
  log.push(['later', port1.hasRef(), port2.hasRef()]);
  return log;
},
() => {
  const { port1, port2 } = new MessageChannel();
  port1.setMaxListeners(3);
  const r = port1.getMaxListeners();
  port1.close(); port2.close();
  return r;
},
() => { try { MessagePort.prototype.on.call({}, 'message', () => {}); return 'no error'; } catch (e) { return errName(e); } },
() => { const { port1, port2 } = new MessageChannel(); try { return port1.emit(1); } catch (e) { return errInfo(e); } finally { port1.close(); port2.close(); } },
async () => {
  // Each port's events in order; how the two ports' events interleave
  // depends on libuv's loop phase in Node.js.
  const { port1, port2 } = new MessageChannel();
  const log1 = [];
  const log2 = [];
  port1.on('close', (e) => log1.push('close ' + typeof e));
  port2.on('close', () => log2.push('close'));
  port2.on('message', (m) => log2.push('message ' + m));
  port1.postMessage('foobar');
  port1.close();
  const sync = [log1.length, log2.length];
  await ticks(5);
  return [sync, log1, log2];
},
async () => {
  const { port1, port2 } = new MessageChannel();
  const log = [];
  port2.on('message', (m) => log.push(m));
  port1.postMessage({ a: [1, 2] });
  port1.postMessage(new Map([[1, 2]]));
  await ticks(3);
  port1.close(); port2.close();
  return log.map((m) => Object.prototype.toString.call(m));
},

// --- receiveMessageOnPort ---
() => {
  const { port1, port2 } = new MessageChannel();
  port1.postMessage({ hello: 'world' });
  port1.postMessage(2);
  const r = [receiveMessageOnPort(port2), receiveMessageOnPort(port2), receiveMessageOnPort(port2)];
  port1.close(); port2.close();
  return r;
},
() => { try { receiveMessageOnPort({}); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { receiveMessageOnPort(); return 'no error'; } catch (e) { return errInfo(e); } },

// --- Marks ---
() => { const b = Buffer.from('pool'); return [isMarkedAsUntransferable(b.buffer), isMarkedAsUntransferable(new ArrayBuffer(1)), isMarkedAsUntransferable(1), isMarkedAsUntransferable(null)]; },
() => { const b = Buffer.from('pool'); const { port1, port2 } = new MessageChannel(); try { port1.postMessage(b, [b.buffer]); return 'no error'; } catch (e) { return [e.name, e.message]; } finally { port1.close(); port2.close(); } },
() => { const ab = new ArrayBuffer(4); markAsUntransferable(ab); try { structuredClone(ab, { transfer: [ab] }); return 'no error'; } catch (e) { return [e.name, e.message, ab.byteLength]; } },
() => { const ab = new ArrayBuffer(4); markAsUntransferable(ab); return [isMarkedAsUntransferable(ab), structuredClone(ab).byteLength]; },
() => { const o = { a: 1 }; markAsUncloneable(o); try { structuredClone(o); return 'no error'; } catch (e) { return [e.name, e.message]; } },
() => { const o = { a: 1 }; markAsUncloneable(o); try { structuredClone({ inner: o }); return 'no error'; } catch (e) { return [e.name, e.message]; } },
() => { const ab = new ArrayBuffer(2); markAsUncloneable(ab); return structuredClone(ab).byteLength; },
() => { markAsUncloneable(1); markAsUntransferable(1); return 'primitives ignored'; },

// --- Environment data ---
() => { setEnvironmentData('k', { v: 1 }); const r = getEnvironmentData('k'); setEnvironmentData('k', undefined); return [r, getEnvironmentData('k')]; },

// --- Worker: lifecycle ---
() => run(file('echo.js'), { workerData: { n: 1 }, argv: ['a', 2] }, (w) => {
  let seen = 0;
  w.on('message', () => { if (++seen === 1) { w.postMessage('hi'); w.postMessage([1, 2]); w.postMessage('stop'); } });
}),
() => evalWorker('require("worker_threads").parentPort.postMessage([1, 2, 3])'),
() => evalWorker('const wt = require("worker_threads"); wt.parentPort.postMessage([wt.isMainThread, wt.threadId > 0, wt.threadName, typeof wt.parentPort.on, wt.workerData])', { name: 'named' }),
() => evalWorker('const wt = require("worker_threads"); wt.parentPort.postMessage([wt.threadName])'),
() => evalWorker('const wt = require("worker_threads"); wt.parentPort.postMessage([__filename, process.argv.slice(1), typeof require])', { argv: ['x', 3] }),
() => run(file('esm.mjs'), { workerData: 21 }),
() => run(file('typed.ts')),
() => {
  const w = new Worker('1', { eval: true });
  const r = [typeof w.threadId, w.threadId > 0, w.threadName, w.stdin, typeof w.stdout.pipe, typeof w.stderr.pipe, typeof w.terminate, typeof w.ref, typeof w.unref, typeof w.postMessage];
  return waitFor(w, 'exit').then((code) => r.concat([code, w.threadId, w.threadName, w.resourceLimits]));
},
() => new Promise((resolve) => {
  let created;
  process.once('worker', (w) => resolve([w === created, w instanceof Worker]));
  created = new Worker('1', { eval: true });
}),
() => { const w = new Worker('1', { eval: true }); return [w instanceof require('events'), Object.getPrototypeOf(Worker) === require('events'), typeof Worker.prototype[Symbol.asyncDispose]]; },

// --- Worker: how workers end ---
() => run(file('missing.js')),
() => run(file('syntax_error.js')),
() => evalWorker('throw new RangeError("boom")'),
() => evalWorker('throw { a: 1 }'),
() => evalWorker('throw 42'),
() => evalWorker('Promise.reject(new TypeError("rejected"))'),
() => evalWorker('setTimeout(() => { throw new Error("late"); }, 1)'),
() => evalWorker('require("worker_threads").parentPort.postMessage(1); process.exit(3); require("worker_threads").parentPort.postMessage("after exit")'),
() => evalWorker('process.exitCode = 5; require("worker_threads").parentPort.postMessage(2)'),
() => evalWorker('process.on("exit", (c) => require("worker_threads").parentPort.postMessage("exit event " + c))'),
() => evalWorker('process.on("exit", (c) => require("worker_threads").parentPort.postMessage("exit event " + c)); throw new Error("x")'),
() => evalWorker('setInterval(() => {}, 1000)', {}, (w, log) => {
  w.on('online', () => { w.terminate().then((code) => log.push(['terminated', code])); });
}),
() => evalWorker('require("worker_threads").parentPort.postMessage("spinning"); for (;;) {}', {}, (w, log) => {
  w.on('message', () => { w.terminate().then((code) => log.push(['terminated', code])); });
}),
() => evalWorker('const { parentPort } = require("worker_threads"); parentPort.on("message", () => { let x = 0; for (;;) x = (x * 31 + 7) | 0; }); parentPort.postMessage("ready")', {}, (w, log) => {
  w.on('message', () => { w.postMessage('spin'); setTimeout(() => w.terminate().then((code) => log.push(['terminated', code])), 50); });
}),
() => evalWorker('require("worker_threads").parentPort.postMessage("spinning"); (function f() { return Promise.resolve().then(f); })()', {}, (w, log) => {
  w.on('message', () => { w.terminate().then((code) => log.push(['terminated', code])); });
}),
async () => {
  const w = new Worker('1', { eval: true });
  const code = await waitFor(w, 'exit');
  return [code, await w.terminate()];
},
() => evalWorker('const { parentPort } = require("worker_threads"); parentPort.on("message", (m) => { parentPort.postMessage(m * 2); if (m === 3) parentPort.close(); });', {}, (w) => {
  w.postMessage(1); w.postMessage(2); w.postMessage(3);
}),
() => evalWorker('const { parentPort } = require("worker_threads"); parentPort.once("message", (m) => parentPort.postMessage(m));', {}, (w) => {
  w.postMessage({ via: 'options' }, { transfer: [] });
}),

// --- Worker: errors that cross threads ---
() => evalWorker('const e = new TypeError("outer", { cause: new RangeError("inner") }); e.extra = 42; e.code = "E_X"; throw e;', {}, (w, log) => {
  w.on('error', (e) => log.push(['detail', e instanceof TypeError, Object.prototype.toString.call(e), e.message, e.extra, e.code, e.cause instanceof RangeError, e.cause.message, Object.keys(e)]));
}),
() => evalWorker('class MyError extends Error {} throw new MyError("mine")', {}, (w, log) => {
  w.on('error', (e) => log.push(['detail', e.constructor.name, e instanceof Error, e.message, e.name]));
}),
() => evalWorker('throw Symbol("sym")', {}, (w, log) => {
  w.on('error', (e) => log.push(['detail', typeof e, e]));
}),
() => evalWorker('const e = new Error("with fn"); e.fn = () => 1; throw e;', {}, (w, log) => {
  w.on('error', (e) => log.push(['detail', e.message, 'fn' in e]));
}),

// --- Worker: what messages carry ---
() => evalWorker('const { parentPort, workerData } = require("worker_threads"); parentPort.postMessage(workerData)', {
  workerData: { map: new Map([[1, 'a']]), set: new Set([1]), date: new Date(0), re: /x/gi, big: 10n, u: undefined, negZero: -0, nan: NaN, inf: -Infinity, arr: [1, , 3], boxed: [Object(1), Object('s'), Object(false), Object(2n)], typed: new Int16Array([1, -1]), buf: Buffer.from('xy'), err: new RangeError('r', { cause: 1 }) },
}, null, (m) => {
  const d = [];
  for (const k of Object.keys(m)) d.push([k, Object.prototype.toString.call(m[k])]);
  return [d, [...m.map], [...m.set], m.date.getTime(), m.re.source, m.re.flags, m.big, 'u' in m, Object.is(m.negZero, -0), Number.isNaN(m.nan), m.inf, 1 in m.arr, m.arr.length, m.boxed.map((b) => b.valueOf()), [...m.typed], [...m.buf], m.buf.constructor.name, m.err.name, m.err.message, m.err.cause];
}),
() => evalWorker('const { parentPort, workerData } = require("worker_threads"); parentPort.postMessage([workerData.self === workerData, workerData.list[0] === workerData.list[1]])', {
  workerData: (() => { const o = { list: [] }; o.self = o; const shared = {}; o.list.push(shared, shared); return o; })(),
}),
() => { try { new Worker('1', { eval: true, workerData: { f() {} } }); return 'no error'; } catch (e) { return e.name; } },
() => evalWorker('require("worker_threads").parentPort.once("message", () => {})', {}, (w, log) => {
  try { w.postMessage(() => {}); } catch (e) { log.push(['postMessage', e.name]); }
  w.terminate();
}),
() => evalWorker('const { parentPort } = require("worker_threads"); parentPort.once("message", (m) => { parentPort.postMessage([m.byteLength, new Uint8Array(m)[2]]); });', {}, (w, log) => {
  const ab = new Uint8Array([7, 8, 9]).buffer;
  w.postMessage(ab, [ab]);
  log.push(['sender byteLength', ab.byteLength]);
}),
() => evalWorker('const { parentPort } = require("worker_threads"); parentPort.once("message", (m) => { parentPort.postMessage(m.byteLength); });', {}, (w, log) => {
  const ab = new ArrayBuffer(16);
  w.postMessage(new Uint8Array(ab, 4, 4), [ab]);
  log.push(['sender', ab.byteLength]);
}),
() => evalWorker('const { parentPort, workerData } = require("worker_threads"); const a = new Int32Array(workerData); Atomics.add(a, 1, 5); parentPort.postMessage(Atomics.load(a, 1));', { workerData: new SharedArrayBuffer(8) }),
() => {
  const sab = new SharedArrayBuffer(4);
  const view = new Int32Array(sab);
  return evalWorker('const { parentPort, workerData } = require("worker_threads"); new Int32Array(workerData)[0] = 99; parentPort.postMessage("written");', { workerData: sab }).then((log) => log.concat([['parent sees', view[0]]]));
},

// --- Worker: ports that cross threads ---
async () => {
  const { port1, port2 } = new MessageChannel();
  const log = await evalWorker('const { workerData } = require("worker_threads"); workerData.port.postMessage("one"); workerData.port.postMessage("two"); workerData.port.close();', { workerData: { port: port2 }, transferList: [port2] });
  const received = [receiveMessageOnPort(port1), receiveMessageOnPort(port1), receiveMessageOnPort(port1)];
  port1.close();
  return [log, received];
},
async () => {
  const { port1, port2 } = new MessageChannel();
  port1.postMessage('queued-1');
  port1.postMessage('queued-2');
  const log = await evalWorker('const { workerData, parentPort } = require("worker_threads"); const got = []; workerData.port.on("message", (m) => { got.push(m); if (got.length === 2) { parentPort.postMessage(got); workerData.port.close(); } });', { workerData: { port: port2 }, transferList: [port2] });
  port1.close();
  return log;
},
async () => {
  const { port1, port2 } = new MessageChannel();
  const closed = new Promise((resolve) => port1.on('close', () => resolve('port1 closed')));
  port1.on('message', () => {});
  const log = await evalWorker('require("worker_threads").workerData.port.close();', { workerData: { port: port2 }, transferList: [port2] });
  return [log, await closed];
},
() => {
  const { port1, port2 } = new MessageChannel();
  return evalWorker('const { workerData, parentPort } = require("worker_threads"); workerData.port.on("close", () => parentPort.postMessage("worker port closed")); workerData.port.on("message", () => {}); parentPort.postMessage("ready");', { workerData: { port: port2 }, transferList: [port2] }, (w) => {
    w.on('message', (m) => { if (m === 'ready') port1.close(); });
  });
},
async () => {
  const { port1, port2 } = new MessageChannel();
  const log = [];
  port1.on('message', (m) => { log.push(m); if (m === 'pong') port1.close(); });
  const done = evalWorker('const { parentPort } = require("worker_threads"); parentPort.once("message", (port) => { port.on("message", (m) => { port.postMessage(m === "ping" ? "pong" : "?"); port.close(); }); });', {}, (w) => {
    w.postMessage(port2, [port2]);
    port1.postMessage('ping');
  });
  return [await done, log];
},
() => { const { port1, port2 } = new MessageChannel(); try { new Worker('1', { eval: true, transferList: [port1, port1] }); return 'no error'; } catch (e) { return e.name; } finally { port2.close(); } },

// --- Worker: stdout and stderr ---
() => new Promise((resolve) => {
  const w = new Worker('console.log("out", 1); console.error("err"); process.stdout.write("raw\\n");', { eval: true, stdout: true, stderr: true });
  let out = ''; let err = '';
  w.stdout.setEncoding('utf8'); w.stderr.setEncoding('utf8');
  w.stdout.on('data', (d) => { out += d; });
  w.stderr.on('data', (d) => { err += d; });
  let ended = 0;
  const finish = () => { if (++ended === 2) resolve([out, err]); };
  w.stdout.on('end', finish);
  w.stderr.on('end', finish);
}),

// --- Worker: argument validation ---
() => { try { new Worker('foo.js'); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker(42); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker(new URL('file:///x.js'), { eval: true }); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker('1', { eval: true, argv: 'x' }); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker('1', { eval: true, execArgv: 'x' }); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker('1', { eval: true, name: 7 }); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { new Worker('1', { eval: true, env: 7 }); return 'no error'; } catch (e) { return errInfo(e); } },
() => { try { Worker('1'); return 'no error'; } catch (e) { return e.name; } },
() => evalWorker('require("worker_threads").parentPort.postMessage(require("worker_threads").getEnvironmentData("shared"))', {}, () => {}).then((log) => log),
async () => {
  setEnvironmentData('shared', new Map([['x', 1]]));
  const log = await evalWorker('require("worker_threads").parentPort.postMessage(require("worker_threads").getEnvironmentData("shared"))');
  setEnvironmentData('shared', undefined);
  return log.map((entry) => Array.isArray(entry) && entry[0] === 'message' ? ['message', [...entry[1]]] : entry);
},

// --- The worker's program: the main module, beforeExit and exit, exceptions ---
() => run(file('main_module.js')),
() => evalWorker('const wt = require("worker_threads"); wt.parentPort.postMessage([typeof require.main, process.mainModule === undefined, module.id, require("path").basename(module.filename), this === globalThis, __filename])'),
() => evalWorker('process.on("uncaughtException", (e, o) => require("worker_threads").parentPort.postMessage([e.message, o])); setTimeout(() => { throw new Error("late"); }, 1);'),
() => run('process.on("uncaughtException", () => { throw new Error("in handler"); }); setTimeout(() => { throw new Error("first"); }, 1);', { eval: true }, (w, log) => w.on('error', (e) => log.push(['error message', e.message]))),
() => evalWorker('process.on("uncaughtException", (e, o) => require("worker_threads").parentPort.postMessage([e.name, e.code, o])); Promise.reject(42);'),
() => evalWorker('process.on("unhandledRejection", (r, p) => require("worker_threads").parentPort.postMessage([r, p instanceof Promise])); Promise.reject(42);'),
() => evalWorker('process.on("exit", () => { process.exitCode = 9; }); throw new Error("x");'),
() => evalWorker('process.on("exit", (c) => require("worker_threads").parentPort.postMessage(["exit", c, process._exiting])); process.exitCode = "4";'),

// --- Nested workers ---
() => evalWorker('const { Worker, parentPort, threadId } = require("worker_threads"); const inner = new Worker("require(\\"worker_threads\\").parentPort.postMessage(require(\\"worker_threads\\").threadId)", { eval: true }); inner.on("message", (id) => parentPort.postMessage(id > threadId)); inner.on("exit", (c) => parentPort.postMessage("inner exit " + c));'),
];

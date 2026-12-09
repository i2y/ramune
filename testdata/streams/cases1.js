'use strict';
// events and stream differential cases. One case per entry; a case returns a
// value or a promise of one, which run.js serializes.
const events = require('events');
const stream = require('stream');
const { EventEmitter } = events;
const { Readable, Writable, Duplex, Transform, PassThrough } = stream;
const util = require('util');

function errInfo(e) { return [e.name, e.code === undefined ? null : e.code, e.message]; }
function tag(c) { return (Buffer.isBuffer(c) ? 'buf:' : typeof c + ':') + String(c); }
function collect(readable) {
  return new Promise((resolve) => {
    const out = [];
    readable.on('data', (c) => out.push(tag(c)));
    readable.on('end', () => { out.push('end'); });
    readable.on('error', (e) => { out.push('error:' + errInfo(e).join('|')); });
    readable.on('close', () => { out.push('close'); resolve(out); });
  });
}
function sink(log, opts) {
  return new Writable(Object.assign({ write(c, enc, cb) { log.push('write:' + tag(c) + ':' + enc); cb(); } }, opts));
}
function ticks(n) {
  return new Promise((resolve) => { let i = 0; (function step() { if (++i >= n) resolve(); else setImmediate(step); })(); });
}

module.exports = [
// --- EventEmitter basics ---
() => { const e = new EventEmitter(); const log = []; e.on('a', function (x, y) { log.push([x, y, this === e]); }); return [e.emit('a', 1, 2), e.emit('b'), log]; },
() => { const e = new EventEmitter(); const log = []; e.on('a', (...args) => log.push(args.length)); e.emit('a', 1, 2, 3, 4, 5, 6); e.emit('a'); return log; },
() => { const e = new EventEmitter(); const log = []; e.once('a', (x) => log.push('once ' + x)); e.on('a', (x) => log.push('on ' + x)); e.emit('a', 1); e.emit('a', 2); return [log, e.listenerCount('a')]; },
() => { const e = new EventEmitter(); const log = []; e.on('a', () => log.push(1)); e.prependListener('a', () => log.push(0)); e.prependOnceListener('a', () => log.push(-1)); e.emit('a'); e.emit('a'); return log; },
() => { const e = new EventEmitter(); const log = []; const f = () => { log.push('f'); e.removeListener('a', g); }; const g = () => log.push('g'); e.on('a', f); e.on('a', g); e.emit('a'); e.emit('a'); return log; },
() => { const e = new EventEmitter(); const log = []; e.on('a', () => { log.push('first'); e.on('a', () => log.push('added')); }); e.emit('a'); e.emit('a'); return log; },
() => { const e = new EventEmitter(); const log = []; e.on('newListener', (n, l) => log.push('new ' + String(n) + ' ' + e.listenerCount(n))); e.on('removeListener', (n) => log.push('removed ' + String(n))); const f = () => {}; e.on('x', f); e.once('y', f); e.off('x', f); e.emit('y'); return log; },
() => { const e = new EventEmitter(); const f = () => {}; e.once('a', f); e.on('a', f); const raw = e.rawListeners('a'); return [e.listeners('a').map((l) => l === f), raw.map((l) => l === f), typeof raw[0].listener, raw[0].listener === f]; },
() => { const e = new EventEmitter(); const s = Symbol('s'); e.on('b', () => {}); e.on(s, () => {}); e.on('a', () => {}); return e.eventNames().map(String); },
() => { const e = new EventEmitter(); const f = () => {}; e.on('a', f); e.on('a', f); e.removeListener('a', f); return [e.listenerCount('a'), e.listenerCount('a', f), e.listenerCount('nope')]; },
() => { const e = new EventEmitter(); const log = []; e.on('removeListener', (n) => log.push(String(n))); e.on('a', () => {}); e.on('b', () => {}); e.on('b', () => {}); e.removeAllListeners('b'); e.removeAllListeners(); return [log, e.eventNames()]; },
() => { const e = new EventEmitter(); return [e.getMaxListeners(), EventEmitter.defaultMaxListeners, e.setMaxListeners(3) === e, e.getMaxListeners()]; },
() => { try { new EventEmitter().setMaxListeners(-1); } catch (e) { return errInfo(e); } },
() => { try { new EventEmitter().on('a', 'nope'); } catch (e) { return errInfo(e); } },
() => { try { EventEmitter.defaultMaxListeners = 'x'; } catch (e) { return errInfo(e); } },
() => { const e = new EventEmitter(); const err = new Error('boom'); try { e.emit('error', err); } catch (x) { return [x === err, x.message]; } },
() => { const e = new EventEmitter(); try { e.emit('error', 'text'); } catch (x) { return errInfo(x).concat([x.context]); } },
() => { const e = new EventEmitter(); try { e.emit('error'); } catch (x) { return errInfo(x); } },
() => { const e = new EventEmitter(); const log = []; e.on(events.errorMonitor, (er) => log.push('monitor ' + er.message)); e.on('error', (er) => log.push('handler ' + er.message)); e.emit('error', new Error('x')); return log; },
() => { const e = new EventEmitter(); const log = []; e.on(events.errorMonitor, (er) => log.push('monitor ' + er.message)); try { e.emit('error', new Error('y')); } catch (x) { log.push('threw ' + x.message); } return log; },
() => [typeof events, events === EventEmitter, EventEmitter.EventEmitter === EventEmitter, typeof events.once, typeof events.on, typeof events.getEventListeners, typeof events.getMaxListeners, typeof events.addAbortListener, typeof events.EventEmitterAsyncResource, String(events.errorMonitor), String(events.captureRejectionSymbol), EventEmitter.usingDomains],
() => Object.keys(events).sort(),
() => { function My() { EventEmitter.call(this); } util.inherits(My, EventEmitter); const m = new My(); let got; m.on('a', (x) => { got = x; }); m.emit('a', 5); return [got, m instanceof EventEmitter, m._eventsCount, m._maxListeners]; },
() => { class My extends EventEmitter { constructor() { super({ captureRejections: false }); } } const m = new My(); return [Object.getPrototypeOf(m._events), m._eventsCount, m._maxListeners, Object.keys(m)]; },
() => new Promise((resolve) => { const e = new EventEmitter(); const before = process.listenerCount('warning'); let w; const onw = (x) => { w = x; }; process.on('warning', onw); e.setMaxListeners(1); e.on('a', () => {}); e.on('a', () => {}); setTimeout(() => { process.off('warning', onw); resolve(w && [w.name, w.message, w.count, w.type, w.emitter === e, before]); }, 10); }),
() => { const e = new EventEmitter(); EventEmitter.prototype.listenerCount.call(e, 'a'); return [EventEmitter.listenerCount(e, 'a'), events.getEventListeners(e, 'a').length]; },
// --- events.once / events.on ---
() => { const e = new EventEmitter(); const p = events.once(e, 'a'); e.emit('a', 1, 2); return p; },
() => { const e = new EventEmitter(); const p = events.once(e, 'a').catch((er) => ['rejected', er.message, e.listenerCount('a'), e.listenerCount('error')]); e.emit('error', new Error('bad')); return p; },
() => { const e = new EventEmitter(); const ac = new AbortController(); const p = events.once(e, 'a', { signal: ac.signal }).catch((er) => errInfo(er).concat([e.listenerCount('a')])); ac.abort(); return p; },
() => { const ac = new AbortController(); ac.abort(); return events.once(new EventEmitter(), 'a', { signal: ac.signal }).catch((er) => errInfo(er)); },
() => events.once(new EventEmitter(), 'a', { signal: 'x' }).then(() => 'resolved', (er) => errInfo(er)),
async () => { const e = new EventEmitter(); const it = events.on(e, 'a'); setTimeout(() => { e.emit('a', 1); e.emit('a', 2, 3); e.emit('a', 4); }, 1); const got = []; for await (const v of it) { got.push(v); if (got.length === 3) break; } return [got, e.listenerCount('a'), e.listenerCount('error')]; },
async () => { const e = new EventEmitter(); const it = events.on(e, 'a'); setTimeout(() => { e.emit('a', 1); e.emit('error', new Error('it')); }, 1); const got = []; try { for await (const v of it) got.push(v); } catch (er) { got.push('error ' + er.message); } return got; },
async () => { const e = new EventEmitter(); const ac = new AbortController(); const it = events.on(e, 'a', { signal: ac.signal }); setTimeout(() => ac.abort(), 1); try { for await (const v of it) { void v; } } catch (er) { return errInfo(er); } return 'ended'; },
async () => { const et = new EventTarget(); const p = events.once(et, 'ping'); et.dispatchEvent(new Event('ping')); const [ev] = await p; return [ev.type, ev instanceof Event]; },
// --- captureRejections ---
() => new Promise((resolve) => { const e = new EventEmitter({ captureRejections: true }); e.on('a', async () => { throw new Error('async fail'); }); e.on('error', (er) => resolve(['error', er.message])); e.emit('a'); }),
() => new Promise((resolve) => { const e = new EventEmitter({ captureRejections: true }); e[Symbol.for('nodejs.rejection')] = (er, name, ...args) => resolve(['rejection', er.message, name, args]); e.on('a', async () => { throw new Error('r'); }); e.emit('a', 1, 2); }),
() => { try { new EventEmitter({ captureRejections: 'yes' }); } catch (er) { return errInfo(er); } },
// --- EventTarget helpers ---
() => { const et = new EventTarget(); const f = () => {}; et.addEventListener('x', f); et.addEventListener('x', () => {}, { once: true }); return [events.getEventListeners(et, 'x').length, events.getEventListeners(et, 'x')[0] === f, events.getEventListeners(et, 'y').length]; },
() => { const et = new EventTarget(); const before = events.getMaxListeners(et); events.setMaxListeners(4, et); return [before, events.getMaxListeners(et)]; },
() => { const e = new EventEmitter(); events.setMaxListeners(2, e); return e.getMaxListeners(); },
() => { const ac = new AbortController(); const log = []; const d = events.addAbortListener(ac.signal, (ev) => log.push(ev.type)); ac.abort(); return [log, typeof d[Symbol.dispose]]; },
() => { const ac = new AbortController(); ac.abort(); const log = []; events.addAbortListener(ac.signal, (ev) => log.push(ev.type)); return new Promise((resolve) => setTimeout(() => resolve(log), 1)); },
() => { const ac = new AbortController(); const log = []; const d = events.addAbortListener(ac.signal, () => log.push('called')); d[Symbol.dispose](); ac.abort(); return log; },
() => [events.getMaxListeners(new AbortController().signal), events.getMaxListeners(AbortSignal.abort()), events.getMaxListeners(AbortSignal.any([]))],
() => { events.defaultMaxListeners = 3; const et = new EventTarget(); events.defaultMaxListeners = 10; return [events.getMaxListeners(et), events.getMaxListeners(new EventTarget())]; },
() => new Promise((resolve) => { let w; const onw = (x) => { w = x; }; process.on('warning', onw); const et = new EventTarget(); events.setMaxListeners(2, et); for (let i = 0; i < 4; i++) et.addEventListener('t', () => {}); setTimeout(() => { process.off('warning', onw); resolve(w && [w.name, w.message, w.count, w.type, w.target === et]); }, 10); }),
() => new Promise((resolve) => { const ws = []; const onw = (x) => { ws.push(x.name); }; process.on('warning', onw); const ac = new AbortController(); for (let i = 0; i < 20; i++) ac.signal.addEventListener('abort', () => {}); setTimeout(() => { process.off('warning', onw); resolve(ws); }, 10); }),
() => { const ac = new AbortController(); const f = () => {}; ac.signal.onabort = f; ac.signal.addEventListener('abort', () => {}); const l = events.getEventListeners(ac.signal, 'abort'); return [l.length, l[0].name, l[0].handler === f, l[1] === f]; },
// --- process as an EventEmitter ---
() => [process instanceof EventEmitter, typeof process.on, process.on === EventEmitter.prototype.on, Object.getPrototypeOf(Object.getPrototypeOf(process)) === EventEmitter.prototype, Object.prototype.toString.call(process), process.constructor.name],
() => { const log = []; const f = (a) => log.push('custom ' + a); process.on('ramune-custom', f); process.emit('ramune-custom', 1); process.off('ramune-custom', f); return [log, process.emit('ramune-custom', 2), process.listenerCount('ramune-custom')]; },
// --- Readable ---
() => collect(Readable.from(['a', 'b'])),
() => collect(Readable.from([1, 2, 3])),
() => collect(Readable.from(Buffer.from('xyz'))),
() => collect(Readable.from('str')),
() => collect(Readable.from(['a', 'b'], { objectMode: false })),
() => collect(Readable.from((async function* () { yield 'x'; yield 'y'; })())),
() => { const r = new Readable({ read() {} }); r.push('ab'); r.push('cd'); r.push(null); return collect(r); },
() => { const r = new Readable({ read() {} }); r.setEncoding('utf8'); r.push(Buffer.from([0xe2, 0x82])); r.push(Buffer.from([0xac])); r.push(null); return collect(r); },
() => { const r = new Readable({ read() {}, encoding: 'hex' }); r.push('hi'); r.push(null); return collect(r); },
() => { const r = new Readable({ read() {}, objectMode: true }); r.push({ a: 1 }); r.push(0); r.push(''); r.push(null); return new Promise((resolve) => { const out = []; r.on('data', (c) => out.push(c)); r.on('end', () => resolve(out)); }); },
() => { let n = 0; const r = new Readable({ read() { n++; this.push(n <= 3 ? String(n) : null); } }); return collect(r).then((out) => [out, n]); },
() => { const r = new Readable({ read() {} }); r.push('first'); r.push('second'); const a = r.read(); r.unshift('re-' + a); return [String(a), String(r.read()), String(r.read()), r.read()]; },
() => { const r = new Readable({ read() {} }); r.push('abcdef'); return [String(r.read(2)), String(r.read(3)), r.readableLength, r.read(5)]; },
() => { const r = new Readable({ read() {}, highWaterMark: 4 }); return [r.push('ab'), r.push('cd'), r.push('ef'), r.readableHighWaterMark, r.readableLength]; },
() => { const r = new Readable({ read() {} }); return [r.readable, r.readableFlowing, r.readableEnded, r.destroyed, r.readableObjectMode, r.readableEncoding, r.readableAborted, r.readableDidRead, r.closed, r.errored]; },
() => { const r = new Readable({ read() {} }); const log = []; r.on('pause', () => log.push('pause')); r.on('resume', () => log.push('resume')); r.on('data', () => {}); log.push('flowing ' + r.readableFlowing); r.pause(); log.push('flowing ' + r.readableFlowing + ' paused ' + r.isPaused()); r.resume(); return ticks(2).then(() => log); },
() => { const r = new Readable({ read() {} }); const log = []; r.on('readable', () => { let c; while ((c = r.read()) !== null) log.push('read ' + c); }); r.push('a'); r.push('b'); setTimeout(() => { r.push('c'); r.push(null); }, 1); return new Promise((resolve) => r.on('end', () => resolve(log))); },
() => { const r = new Readable({ read() {} }); r.destroy(new Error('gone')); return collect(r); },
() => { const r = new Readable({ read() {} }); const log = []; r.on('close', () => log.push('close')); r.destroy(); return ticks(2).then(() => [log, r.destroyed, r.readable, r.closed]); },
() => { const r = new Readable({ read() {}, destroy(err, cb) { cb(new Error('from destroy')); } }); r.destroy(); return collect(r); },
() => { const r = new Readable({ read() {}, emitClose: false }); const log = []; r.on('close', () => log.push('close')); r.destroy(); return ticks(2).then(() => log); },
() => { const r = new Readable({ read() {}, autoDestroy: false }); r.push(null); const log = []; r.on('close', () => log.push('close')); r.on('end', () => log.push('end')); r.resume(); return ticks(3).then(() => [log, r.destroyed]); },
() => { const r = new Readable({ read() { this.destroy(new Error('read failed')); } }); return collect(r); },
() => { const r = new Readable(); r.on('error', () => {}); const out = []; r.on('error', (e) => out.push(errInfo(e))); r.resume(); return ticks(3).then(() => out); },
() => { const r = new Readable({ read() {} }); r.push(null); try { r.push('late'); } catch (e) { return errInfo(e); } return new Promise((resolve) => r.on('error', (e) => resolve(errInfo(e)))); },
() => { const r = new Readable({ read() {} }); const out = []; r.on('error', (e) => out.push(errInfo(e))); r.push(42); return ticks(2).then(() => out); },
async () => { const r = Readable.from(['a', 'b', 'c']); const out = []; for await (const c of r) out.push(c); return [out, r.destroyed]; },
async () => { const r = Readable.from(['a', 'b', 'c']); for await (const c of r) { if (c === 'b') break; } return [r.destroyed, r.readableAborted]; },
async () => { const r = new Readable({ read() {} }); setTimeout(() => r.destroy(new Error('mid')), 1); try { for await (const c of r) void c; } catch (e) { return errInfo(e); } return 'ended'; },
async () => Readable.from([1, 2, 3, 4]).map((x) => x * 2).filter((x) => x > 2).toArray(),
async () => Readable.from([1, 2, 3]).reduce((a, b) => a + b, 0),
async () => [await Readable.from([1, 2, 3]).some((x) => x > 2), await Readable.from([1, 2, 3]).every((x) => x > 2), await Readable.from([1, 2, 3]).find((x) => x > 1)],
async () => Readable.from([1, 2, 3, 4, 5]).drop(1).take(2).toArray(),
async () => Readable.from([[1, 2], [3]]).flatMap((x) => x).toArray(),
async () => { const out = []; await Readable.from([1, 2]).forEach((x) => { out.push(x); }); return out; },
async () => { try { await Readable.from([1]).map('x').toArray(); } catch (e) { return errInfo(e); } },
async () => Readable.from(['a', 'b']).compose ? 'compose' : 'none',
() => Readable.from([1]).readableObjectMode,
() => [typeof Readable.fromWeb, typeof Readable.toWeb, typeof Readable.isDisturbed, typeof Readable.wrap, typeof stream.isReadable, typeof stream.isErrored, typeof stream.isDisturbed, typeof stream.getDefaultHighWaterMark],
() => [stream.getDefaultHighWaterMark(false) === (process.platform === 'win32' ? 16384 : 65536), stream.getDefaultHighWaterMark(true) === 16],
() => { const r = Readable.from(['x']); const before = Readable.isDisturbed(r); r.read(); return [before, Readable.isDisturbed(r), stream.isReadable(r)]; },
() => { const old = new EventEmitter(); old.pause = () => {}; old.resume = () => {}; const r = new Readable({ objectMode: true }).wrap(old); setTimeout(() => { old.emit('data', 'w1'); old.emit('data', 'w2'); old.emit('end'); }, 1); return new Promise((resolve) => { const out = []; r.on('data', (c) => out.push(c)); r.on('end', () => resolve(out)); }); },
// --- Writable ---
() => { const log = []; const w = sink(log); w.write('a'); w.write(Buffer.from('b')); w.end('c'); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const log = []; const w = sink(log, { decodeStrings: false }); w.write('a', 'utf8'); w.write('6869', 'hex'); w.end(); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const log = []; const w = sink(log, { defaultEncoding: 'base64', decodeStrings: false }); w.write('aGk='); w.end(); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const log = []; const w = sink(log, { objectMode: true }); w.write({ a: 1 }); w.write(5); w.end(); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const log = []; const w = new Writable({ writev(chunks, cb) { log.push('writev ' + chunks.length + ' ' + chunks.map((c) => String(c.chunk)).join('')); cb(); } }); w.cork(); w.write('a'); w.write('b'); w.write('c'); process.nextTick(() => w.uncork()); w.end(); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const w = new Writable({ highWaterMark: 3, write(c, e, cb) { setTimeout(cb, 1); } }); const r = [w.write('ab'), w.write('cd'), w.writableLength, w.writableNeedDrain]; return new Promise((resolve) => w.on('drain', () => resolve(r.concat(['drain', w.writableLength])))); },
() => { const log = []; const w = sink(log); w.on('finish', () => log.push('finish')); w.on('close', () => log.push('close')); w.end('x', () => log.push('end cb')); log.push('sync'); return new Promise((resolve) => w.on('close', () => resolve(log))); },
() => { const log = []; const w = new Writable({ write(c, e, cb) { cb(); }, final(cb) { log.push('final'); setTimeout(cb, 1); } }); w.on('prefinish', () => log.push('prefinish')); w.on('finish', () => log.push('finish')); w.end(); log.push('after end'); return new Promise((resolve) => w.on('close', () => resolve(log))); },
() => { const w = new Writable({ write(c, e, cb) { cb(new Error('write failed')); } }); const log = []; w.on('error', (e) => log.push(errInfo(e))); w.on('close', () => log.push('close')); w.write('x', (err) => log.push('cb ' + (err && err.message))); return new Promise((resolve) => w.on('close', () => setTimeout(() => resolve(log), 1))); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); w.end(); const log = []; w.on('error', (e) => log.push(errInfo(e))); w.write('late', (err) => log.push('cb ' + (err && err.code))); return ticks(3).then(() => log); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); try { w.write(null); } catch (e) { return errInfo(e); } return 'no throw'; },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); try { w.write(1); } catch (e) { return errInfo(e); } return 'no throw'; },
() => { const w = new Writable(); const log = []; w.on('error', (e) => log.push(errInfo(e))); w.write('x'); return ticks(3).then(() => log); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); return [w.writable, w.writableEnded, w.writableFinished, w.writableObjectMode, w.writableHighWaterMark === stream.getDefaultHighWaterMark(false), w.writableCorked, w.destroyed, w.writableAborted, w.closed, w.errored]; },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); w.end(); return new Promise((resolve) => w.on('finish', () => resolve([w.writable, w.writableEnded, w.writableFinished]))); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); w.end(); try { w.end(); } catch (e) { return errInfo(e); } const out = []; w.on('error', (e) => out.push(errInfo(e))); return ticks(2).then(() => ['no throw', out]); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); w.destroy(); const log = []; w.write('x', (err) => log.push(err && err.code)); w.on('error', (e) => log.push('error ' + e.code)); return ticks(3).then(() => log); },
() => { const w = new Writable({ write(c, e, cb) { cb(); } }); w.setDefaultEncoding('latin1'); try { w.setDefaultEncoding('nope'); } catch (e) { return [w._writableState.defaultEncoding, errInfo(e)]; } },
// --- Duplex / Transform / PassThrough ---
() => { const d = new Duplex({ read() {}, write(c, e, cb) { this.push(String(c).toUpperCase()); cb(); }, final(cb) { this.push(null); cb(); } }); d.end('abc'); return collect(d); },
() => { const d = new Duplex({ allowHalfOpen: false, read() {}, write(c, e, cb) { cb(); } }); const log = []; d.on('finish', () => log.push('finish')); d.on('end', () => log.push('end')); d.push(null); d.resume(); return ticks(4).then(() => [log, d.writableEnded]); },
() => { const d = new Duplex({ readableObjectMode: true, read() {}, write(c, e, cb) { cb(); } }); return [d.readableObjectMode, d.writableObjectMode, d.allowHalfOpen]; },
() => { const t = new Transform({ transform(c, e, cb) { cb(null, String(c).split('').reverse().join('')); } }); t.end('abc'); return collect(t); },
() => { const t = new Transform({ transform(c, e, cb) { this.push('1'); this.push('2'); cb(); }, flush(cb) { this.push('f'); cb(); } }); t.end('x'); return collect(t); },
() => { const t = new Transform({ transform(c, e, cb) { cb(new Error('tf')); } }); t.write('x'); return collect(t); },
() => { const t = new Transform({ objectMode: true, transform(c, e, cb) { cb(null, { v: c.v * 2 }); } }); t.write({ v: 2 }); t.end({ v: 5 }); return new Promise((resolve) => { const out = []; t.on('data', (c) => out.push(c.v)); t.on('end', () => resolve(out)); }); },
() => { const t = new Transform(); const out = []; t.on('error', (e) => out.push(errInfo(e))); t.write('x'); return ticks(3).then(() => out); },
() => { const p = new PassThrough(); p.end('pass'); return collect(p); },
() => { const p = new PassThrough({ objectMode: true }); p.write(1); p.write('two'); p.end(); return new Promise((resolve) => { const out = []; p.on('data', (c) => out.push(c)); p.on('end', () => resolve(out)); }); },
() => [new PassThrough() instanceof Transform, new Transform() instanceof Duplex, new Duplex() instanceof Readable, new Duplex() instanceof Writable, new PassThrough() instanceof Writable, new Readable() instanceof stream.Stream, Writable.prototype instanceof EventEmitter],
() => { const [a, b] = stream.duplexPair(); b.on('data', (c) => { b.write('pong:' + c); }); a.write('ping'); return new Promise((resolve) => a.once('data', (c) => resolve(String(c)))); },
async () => { const d = Duplex.from({ readable: Readable.from(['r1']), writable: new Writable({ write(c, e, cb) { cb(); } }) }); const out = []; for await (const c of d) out.push(c); return out; },
async () => { const d = Duplex.from(async function* (source) { for await (const c of source) yield String(c).toUpperCase(); }); d.end('gen'); const out = []; for await (const c of d) out.push(String(c)); return out; },
async () => { const out = []; for await (const c of Duplex.from(Promise.resolve('promised'))) out.push(String(c)); return out; },
// --- pipe, pipeline, finished, compose ---
() => { const log = []; const w = sink(log); Readable.from(['p1', 'p2']).pipe(w); return new Promise((resolve) => w.on('finish', () => resolve(log))); },
() => { const r = new Readable({ read() {} }); const log = []; const w = sink(log); r.pipe(w, { end: false }); r.push('x'); r.push(null); return new Promise((resolve) => r.on('end', () => setTimeout(() => resolve([log, w.writableEnded]), 1))); },
() => { const r = new Readable({ read() {} }); const w = sink([]); const log = []; w.on('pipe', (src) => log.push('pipe ' + (src === r))); w.on('unpipe', (src) => log.push('unpipe ' + (src === r))); r.pipe(w); r.unpipe(w); return ticks(2).then(() => log); },
() => new Promise((resolve) => { const log = []; stream.pipeline(Readable.from(['a', 'b']), new Transform({ transform(c, e, cb) { cb(null, String(c) + '!'); } }), sink(log), (err) => resolve([err === undefined ? 'undefined' : err, log])); }),
() => new Promise((resolve) => { stream.pipeline(Readable.from(['a']), new Transform({ transform(c, e, cb) { cb(new Error('mid')); } }), sink([]), (err) => resolve(errInfo(err))); }),
() => new Promise((resolve) => { const r = new Readable({ read() {} }); const w = sink([]); stream.pipeline(r, w, (err) => resolve([errInfo(err), r.destroyed, w.destroyed])); r.destroy(new Error('src')); }),
() => new Promise((resolve) => { const log = []; stream.pipeline(Readable.from(['g1', 'g2']), async function* (src) { for await (const c of src) yield String(c).toUpperCase(); }, sink(log), (err) => resolve([err === undefined ? 'undefined' : String(err), log])); }),
async () => { const log = []; await stream.promises.pipeline(Readable.from(['q']), sink(log)); return log; },
async () => { const ac = new AbortController(); const p = stream.promises.pipeline(new Readable({ read() {} }), sink([]), { signal: ac.signal }); ac.abort(); try { await p; } catch (e) { return errInfo(e); } },
async () => { try { await stream.promises.pipeline(Readable.from(['x'])); } catch (e) { return errInfo(e); } },
() => new Promise((resolve) => { const w = sink([]); stream.finished(w, (err) => resolve(['finished', err === undefined ? 'undefined' : err])); w.end('x'); }),
() => new Promise((resolve) => { const r = new Readable({ read() {} }); stream.finished(r, (err) => resolve(errInfo(err))); r.destroy(); }),
() => new Promise((resolve) => { const r = new Readable({ read() {} }); stream.finished(r, (err) => resolve(errInfo(err))); r.destroy(new Error('x')); }),
async () => { const r = Readable.from(['f']); r.resume(); await stream.promises.finished(r); return [r.readableEnded, r.destroyed]; },
() => { const r = Readable.from(['x']); const cleanup = stream.finished(r, () => {}); return typeof cleanup; },
async () => { const c = stream.compose(new Transform({ transform(ch, e, cb) { cb(null, String(ch) + '1'); } }), new Transform({ transform(ch, e, cb) { cb(null, String(ch) + '2'); } })); c.end('c'); const out = []; for await (const x of c) out.push(String(x)); return out; },
() => { const ac = new AbortController(); const r = stream.addAbortSignal(ac.signal, new Readable({ read() {} })); const p = collect(r); ac.abort(); return p; },
() => { try { stream.addAbortSignal('x', new Readable()); } catch (e) { return errInfo(e); } },
// --- consumers, promises, web ---
async () => { const c = require('stream/consumers'); return [await c.text(Readable.from(['a', 'b'])), await c.json(Readable.from(['{"k":', '1}'])), (await c.buffer(Readable.from([Buffer.from('bu')]))).toString(), (await c.arrayBuffer(Readable.from([Buffer.from('ab')]))).byteLength]; },
async () => { const c = require('stream/consumers'); const b = await c.blob(Readable.from(['bl', 'ob'])); return [b instanceof Blob, b.size, await b.text()]; },
async () => { const c = require('stream/consumers'); return c.text(new ReadableStream({ start(ctl) { ctl.enqueue(new TextEncoder().encode('web')); ctl.close(); } })); },
() => [require('stream/promises') === stream.promises, require('node:stream/promises') === require('stream/promises'), typeof stream.promises.pipeline, typeof stream.promises.finished],
() => { const web = require('stream/web'); return [web.ReadableStream === ReadableStream, web.WritableStream === WritableStream, web.TransformStream === TransformStream, web.TextEncoderStream === TextEncoderStream, web.CompressionStream === CompressionStream, typeof web.ByteLengthQueuingStrategy]; },
() => [require('stream') === require('node:stream'), stream.Stream === stream, typeof stream.Stream, typeof stream.Readable, stream.Readable === require('stream').Readable, require('events') === require('node:events')],
() => Object.keys(stream).sort(),
() => { const s = new stream.Stream(); return [s instanceof EventEmitter, typeof s.pipe]; },
// --- ordering of nextTick and promises inside streams ---
() => new Promise((resolve) => { const log = []; const r = new Readable({ read() {} }); r.on('data', (c) => log.push('data ' + c)); r.on('end', () => { log.push('end'); resolve(log); }); Promise.resolve().then(() => log.push('promise')); process.nextTick(() => log.push('tick')); r.push('x'); r.push(null); log.push('sync'); }),
() => new Promise((resolve) => { const log = []; Promise.resolve().then(() => log.push('promise')); process.nextTick(() => log.push('tick')); setTimeout(() => resolve(log), 1); }),
// --- stdio ---
() => { const out = process.stdout; return [out instanceof Writable, out.fd, out.writable, typeof out.write, typeof out.isTTY === 'boolean' || out.isTTY === undefined, process.stderr.fd, process.stdin.fd, process.stdin instanceof Readable, out === process.stdout]; },
() => { const d = Object.getOwnPropertyDescriptor(process, 'stdout'); return [typeof d.get, d.set, d.enumerable, d.configurable]; },
() => new Promise((resolve) => { process.stdout.write('', () => resolve('write callback')); }),
];

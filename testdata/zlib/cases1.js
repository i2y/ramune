'use strict';
// zlib differential cases, run by testdata/buffer/run.js. One case per entry;
// a case returns a value or a promise of one. The zlib outputs are compared
// byte for byte: Ramune's zlib is a translation of canonical zlib, as the
// Node the fixture comes from links.
const zlib = require('zlib');

function errInfo(e) { return [e.name, e.code === undefined ? null : e.code, e.errno === undefined ? null : e.errno, e.message]; }
function attempt(fn) { try { return ['ok', fn()]; } catch (e) { return ['throw'].concat(errInfo(e)); } }
// Deterministic pseudo-random bytes (xorshift32).
function noise(n, seed) {
  const out = Buffer.alloc(n);
  let x = seed >>> 0 || 1;
  for (let i = 0; i < n; i++) { x ^= x << 13; x >>>= 0; x ^= x >>> 17; x ^= x << 5; x >>>= 0; out[i] = x & 0xff; }
  return out;
}
// Text with structure: words drawn from a small vocabulary.
function text(n, seed) {
  const words = ['zlib', 'deflate', 'inflate', 'stream', 'window', 'huffman', 'block', 'the', 'a', 'of', 'and', 'match', 'length', 'distance', 'literal', '\n'];
  const r = noise(n, seed);
  let s = '';
  for (let i = 0; s.length < n; i++) s += words[r[i % n] & 15] + ' ';
  return Buffer.from(s.slice(0, n));
}
const small = Buffer.from('hello hello hello hello world');
const medium = text(20000, 7);
const random = noise(5000, 99);
const large = Buffer.concat([text(150000, 3), noise(30000, 5), Buffer.alloc(40000, 0x61)]);
// A gzip header names the operating system (zlib's OS_CODE: 3 on Linux, 19 on
// macOS, 10 on Windows). gz() puts 255, unknown, there, so that one fixture
// serves every platform.
function gz(b) {
  const copy = Buffer.from(b);
  if (copy.length >= 10 && copy[0] === 0x1f && copy[1] === 0x8b) copy[9] = 255;
  return copy;
}
function collect(stream, input, opts) {
  return new Promise((resolve) => {
    const out = [];
    const events = [];
    stream.on('data', (c) => out.push(c));
    stream.on('error', (e) => { events.push('error:' + errInfo(e).join('|')); });
    stream.on('end', () => events.push('end'));
    stream.on('close', () => { events.push('close'); resolve([Buffer.concat(out), events]); });
    if (opts && opts.chunks) {
      for (let i = 0; i < input.length; i += opts.chunks) stream.write(input.subarray(i, i + opts.chunks));
      stream.end();
    } else {
      stream.end(input);
    }
  });
}
function cb(fn) {
  return new Promise((resolve) => fn((err, res) => resolve(err ? ['error'].concat(errInfo(err)) : ['ok', res])));
}

module.exports = [
// --- module surface ---
() => Object.keys(zlib),
() => Object.keys(zlib.constants),
() => [Object.isFrozen(zlib.constants), Object.getPrototypeOf(zlib.constants) === null, Object.getOwnPropertyDescriptor(zlib.constants, 'Z_OK')],
() => [Object.isFrozen(zlib.codes), zlib.codes],
() => [zlib.constants.ZLIB_VERNUM > 0, zlib.constants.Z_MAX_CHUNK, zlib.constants.Z_DEFAULT_CHUNK, zlib.constants.Z_MIN_CHUNK],
() => [typeof zlib.Deflate, typeof zlib.createGzip, zlib.Gzip.name, new zlib.Gzip() instanceof require('stream').Transform],
() => { const g = zlib.createGzip(); return [g.bytesWritten, typeof g._handle, g._finishFlushFlag, g._defaultFlushFlag, g._chunkSize]; },

// --- crc32 ---
() => [zlib.crc32(''), zlib.crc32('hello'), zlib.crc32(Buffer.from('hello')), zlib.crc32('hello', 12345), zlib.crc32(new Uint16Array([1, 2, 3]))],
() => [zlib.crc32('héllo ☃ 𝄞'), zlib.crc32(medium), zlib.crc32(random, 0xffffffff)],
() => attempt(() => zlib.crc32(123)),
() => attempt(() => zlib.crc32('a', -1)),
() => attempt(() => zlib.crc32('a', 2 ** 32)),
() => [zlib.crc32c ? [zlib.crc32c('hello'), zlib.crc32c(Buffer.from('123456789'))] : 'none'],

// --- sync, every format, byte for byte ---
() => zlib.deflateSync(small),
() => zlib.deflateRawSync(small),
() => gz(zlib.gzipSync(small)),
() => zlib.deflateSync(Buffer.alloc(0)),
() => gz(zlib.gzipSync('')),
() => zlib.deflateRawSync(''),
() => zlib.deflateSync('a string input'),
() => zlib.deflateSync(new Uint16Array([1, 2, 3, 4])),
() => zlib.deflateSync(new DataView(new ArrayBuffer(10))),
() => zlib.deflateSync(new ArrayBuffer(8)),
() => attempt(() => zlib.deflateSync(42)),
() => attempt(() => zlib.deflateSync(null)),
() => zlib.crc32(zlib.deflateSync(medium)),
() => zlib.crc32(gz(zlib.gzipSync(large))),
() => zlib.crc32(zlib.deflateRawSync(random)),
() => zlib.deflateSync(random).length,
() => [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, -1].map((level) => zlib.crc32(zlib.deflateSync(medium, { level }))),
() => [0, 1, 2, 3, 4, 5, 6, 7, 8, 9].map((level) => zlib.deflateSync(large, { level }).length),
() => [9, 10, 11, 12, 13, 14, 15].map((windowBits) => zlib.crc32(zlib.deflateSync(medium, { windowBits }))),
() => [zlib.deflateSync(small, { windowBits: 8 }), zlib.deflateRawSync(small, { windowBits: 8 }), gz(zlib.gzipSync(small, { windowBits: 8 }))],
() => [1, 2, 3, 4, 5, 6, 7, 8, 9].map((memLevel) => zlib.crc32(zlib.deflateSync(medium, { memLevel }))),
() => [0, 1, 2, 3, 4].map((strategy) => zlib.crc32(zlib.deflateSync(medium, { strategy }))),
() => [0, 1, 2, 3, 4].map((strategy) => zlib.crc32(zlib.deflateSync(random, { strategy, level: 9 }))),
() => [64, 100, 1024, 65536].map((chunkSize) => zlib.crc32(zlib.deflateSync(large, { chunkSize }))),
() => zlib.deflateSync(small, { info: true }).buffer,
() => { const r = zlib.deflateSync(small, { info: true }); return [Object.keys(r), r.engine instanceof zlib.Deflate]; },

// --- sync round trips and decoding ---
() => zlib.inflateSync(zlib.deflateSync(medium)).equals(medium),
() => zlib.gunzipSync(zlib.gzipSync(large)).equals(large),
() => zlib.inflateRawSync(zlib.deflateRawSync(random)).equals(random),
() => [zlib.unzipSync(zlib.gzipSync(small)).toString(), zlib.unzipSync(zlib.deflateSync(small)).toString()],
() => zlib.inflateSync(zlib.deflateSync(medium), { chunkSize: 64 }).equals(medium),
() => zlib.inflateSync(zlib.deflateSync(medium, { windowBits: 9 }), { windowBits: 9 }).equals(medium),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(large, { windowBits: 15 }), { windowBits: 9 })),
() => zlib.inflateSync(zlib.deflateSync(medium, { windowBits: 10 }), { windowBits: 0 }).equals(medium),
() => zlib.gunzipSync(zlib.gzipSync(medium), { windowBits: 0 }).equals(medium),
() => attempt(() => zlib.deflateSync(small, { windowBits: 0 })),
() => attempt(() => zlib.inflateRawSync(zlib.deflateRawSync(small), { windowBits: 0 })),
() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), zlib.gzipSync('def')])).toString(),
() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), Buffer.alloc(10)])).toString(),
() => attempt(() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), Buffer.from('garbage')])).toString()),
() => attempt(() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), Buffer.from([0x1f, 0x8b, 1, 2])])).toString()),
() => attempt(() => zlib.inflateSync(Buffer.concat([zlib.deflateSync('abc'), Buffer.from('xyz')])).toString()),
() => attempt(() => zlib.inflateSync(Buffer.from('not compressed at all'))),
() => attempt(() => zlib.gunzipSync(Buffer.from('not compressed at all'))),
() => attempt(() => zlib.inflateRawSync(Buffer.from([0xff, 0xff, 0xff]))),
() => attempt(() => zlib.unzipSync(Buffer.from([0x1f]))),
() => attempt(() => zlib.unzipSync(Buffer.from([0x1f, 0x8c, 0, 0]))),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(medium).subarray(0, 100))),
() => attempt(() => zlib.gunzipSync(zlib.gzipSync(medium).subarray(0, 50))),
() => attempt(() => zlib.inflateSync(Buffer.alloc(0))),
() => attempt(() => zlib.gunzipSync(Buffer.alloc(0))),
() => attempt(() => zlib.inflateRawSync(Buffer.alloc(0))),
() => attempt(() => zlib.unzipSync(Buffer.alloc(0))),
() => { const b = zlib.gzipSync(small); b[b.length - 5] ^= 1; return attempt(() => zlib.gunzipSync(b)); },
() => { const b = zlib.deflateSync(small); b[b.length - 1] ^= 1; return attempt(() => zlib.inflateSync(b)); },
() => { const b = zlib.deflateSync(small); b[0] = 0x79; return attempt(() => zlib.inflateSync(b)); },
() => { const b = zlib.deflateSync(small); b[1] ^= 0x20; return attempt(() => zlib.inflateSync(b)); },
() => attempt(() => zlib.inflateRawSync(Buffer.from([0x07]))),
() => attempt(() => zlib.inflateRawSync(Buffer.from([0x01, 0x05, 0x00, 0x00, 0x00]))),
() => attempt(() => zlib.inflateRawSync(Buffer.from([0x0d, 0xc0, 0xff, 0xff]))),

// --- dictionaries ---
() => zlib.deflateSync(small, { dictionary: Buffer.from('hello world') }),
() => zlib.deflateRawSync(small, { dictionary: Buffer.from('hello world') }),
() => zlib.inflateSync(zlib.deflateSync(small, { dictionary: Buffer.from('hello world') }), { dictionary: Buffer.from('hello world') }).toString(),
() => zlib.inflateRawSync(zlib.deflateRawSync(small, { dictionary: Buffer.from('hello') }), { dictionary: Buffer.from('hello') }).toString(),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(small, { dictionary: Buffer.from('hello world') }))),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(small, { dictionary: Buffer.from('hello world') }), { dictionary: Buffer.from('other') })),
() => attempt(() => zlib.inflateRawSync(zlib.deflateRawSync(small, { dictionary: Buffer.from('hello') }), { dictionary: Buffer.from('xxxxx') }).toString()),
() => attempt(() => gz(zlib.gzipSync(small, { dictionary: Buffer.from('hello') }))),
() => attempt(() => zlib.deflateSync(small, { dictionary: 'string' })),
() => zlib.deflateSync(small, { dictionary: new Uint8Array(0) }),

// --- option validation ---
() => attempt(() => zlib.deflateSync(small, { level: 10 })),
() => attempt(() => zlib.deflateSync(small, { level: -2 })),
() => attempt(() => zlib.deflateSync(small, { level: 'x' })),
() => attempt(() => zlib.deflateSync(small, { level: NaN })),
() => zlib.crc32(zlib.deflateSync(small, { level: undefined })),
() => attempt(() => zlib.deflateSync(small, { windowBits: 16 })),
() => attempt(() => zlib.deflateSync(small, { windowBits: 7 })),
() => attempt(() => zlib.deflateSync(small, { memLevel: 0 })),
() => attempt(() => zlib.deflateSync(small, { memLevel: 10 })),
() => attempt(() => zlib.deflateSync(small, { strategy: 5 })),
() => attempt(() => zlib.deflateSync(small, { chunkSize: 63 })),
() => attempt(() => zlib.deflateSync(small, { flush: 6 })),
() => attempt(() => zlib.deflateSync(small, { finishFlush: -1 })),
() => attempt(() => zlib.deflateSync(small, { flush: zlib.constants.Z_SYNC_FLUSH })),
() => zlib.deflateSync(small, { finishFlush: zlib.constants.Z_SYNC_FLUSH }),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(medium).subarray(0, 200), { finishFlush: zlib.constants.Z_SYNC_FLUSH }).length),
() => attempt(() => zlib.deflateSync(small, { maxOutputLength: 0 })),
() => attempt(() => zlib.inflateSync(zlib.deflateSync(medium), { maxOutputLength: 100 })),
() => zlib.inflateSync(zlib.deflateSync(medium), { maxOutputLength: medium.length }).length,
() => attempt(() => zlib.inflateSync(zlib.deflateSync(medium), { maxOutputLength: medium.length - 1 })),
() => attempt(() => zlib.deflateSync(small, { rejectGarbageAfterEnd: 'yes' })),
() => attempt(() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), zlib.gzipSync('def')]), { rejectGarbageAfterEnd: true }).toString()),
() => attempt(() => zlib.gunzipSync(Buffer.concat([zlib.gzipSync('abc'), Buffer.from('garbage')]), { rejectGarbageAfterEnd: true }).toString()),
// _outBuffer is Buffer.allocUnsafe() memory, which Node.js does not clear.
() => attempt(() => {
  const d = new zlib.Deflate(42);
  const defaultHWM = process.platform === 'win32' ? 16384 : 65536;
  if (d._readableState.highWaterMark !== defaultHWM || d._writableState.highWaterMark !== defaultHWM) throw new Error('wrong default highWaterMark');
  // The default is the platform's, which the case has now checked. State the
  // platform-independent fixture value in the serialized object.
  d._readableState.highWaterMark = 65536;
  d._writableState.highWaterMark = 65536;
  d._outBuffer.fill(0);
  return d;
}),
() => attempt(() => new zlib.Deflate({ level: 3 }).params),

// --- callback API ---
() => cb((done) => zlib.deflate(small, done)),
() => cb((done) => zlib.gzip(medium, { level: 1 }, done)).then((r) => [r[0], zlib.crc32(gz(r[1]))]),
() => cb((done) => zlib.inflate(zlib.deflateSync(large), done)).then((r) => [r[0], r[1].equals(large)]),
() => cb((done) => zlib.inflate(Buffer.from('nope'), done)),
() => cb((done) => zlib.gunzip(zlib.gzipSync(medium).subarray(0, 77), done)),
() => cb((done) => zlib.unzip(zlib.gzipSync(small), done)).then((r) => [r[0], String(r[1])]),
() => cb((done) => zlib.inflate(zlib.deflateSync(medium), { maxOutputLength: 64 }, done)),
() => cb((done) => zlib.deflateRaw('', done)),
() => attempt(() => zlib.deflate(small)),
() => attempt(() => zlib.deflate(small, {})),
() => cb((done) => zlib.deflate(small, { info: true }, done)).then((r) => [r[0], Object.keys(r[1])]),
() => { const order = []; zlib.deflate(small, () => order.push('cb')); order.push('sync'); return new Promise((resolve) => setTimeout(() => resolve(order), 50)); },
() => require('util').promisify(zlib.gzip)(small).then((b) => zlib.crc32(gz(b))),

// --- streams ---
() => collect(zlib.createDeflate(), medium).then(([b, ev]) => [zlib.crc32(b), ev]),
() => collect(zlib.createGzip({ level: 9 }), large, { chunks: 7000 }).then(([b, ev]) => [zlib.crc32(gz(b)), ev]),
() => collect(zlib.createDeflateRaw({ chunkSize: 64 }), medium, { chunks: 333 }).then(([b, ev]) => [zlib.crc32(b), ev]),
() => collect(zlib.createInflate(), zlib.deflateSync(large), { chunks: 1000 }).then(([b, ev]) => [b.equals(large), ev]),
() => collect(zlib.createGunzip(), Buffer.concat([zlib.gzipSync('abc'), zlib.gzipSync('def')]), { chunks: 5 }).then(([b, ev]) => [b.toString(), ev]),
() => collect(zlib.createGunzip(), Buffer.concat([zlib.gzipSync('abc'), Buffer.from('trailing garbage')])).then(([b, ev]) => [b.toString(), ev]),
() => collect(zlib.createInflate(), Buffer.from('this is not zlib data')).then(([b, ev]) => [b.toString(), ev]),
() => collect(zlib.createInflate(), zlib.deflateSync(medium).subarray(0, 300)).then(([b, ev]) => [b.length, ev]),
() => collect(zlib.createUnzip(), zlib.gzipSync(medium), { chunks: 1 }).then(([b, ev]) => [b.equals(medium), ev]),
() => collect(zlib.createUnzip(), zlib.deflateSync(medium), { chunks: 1 }).then(([b, ev]) => [b.equals(medium), ev]),
() => collect(zlib.createInflate({ dictionary: Buffer.from('hello world') }), zlib.deflateSync(small, { dictionary: Buffer.from('hello world') }), { chunks: 3 }).then(([b, ev]) => [b.toString(), ev]),
() => collect(zlib.createInflate(), zlib.deflateSync(small, { dictionary: Buffer.from('hello world') })).then(([b, ev]) => [b.toString(), ev]),
// flush kinds produce their marks
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  const parts = [];
  d.on('data', (c) => parts.push(c.toString('hex')));
  d.write('first part ');
  d.flush(zlib.constants.Z_SYNC_FLUSH, () => {
    d.write('second part ');
    d.flush(zlib.constants.Z_FULL_FLUSH, () => {
      d.write('third part');
      d.flush(zlib.constants.Z_PARTIAL_FLUSH, () => {
        d.flush(() => { d.end(); d.on('end', () => resolve(parts)); });
      });
    });
  });
}),
() => new Promise((resolve) => {
  const d = zlib.createDeflateRaw();
  const parts = [];
  d.on('data', (c) => parts.push(c.toString('hex')));
  d.write('abc');
  d.flush(zlib.constants.Z_BLOCK, () => { d.end('def'); d.on('end', () => resolve(parts)); });
}),
// params changes the level mid-stream
() => new Promise((resolve) => {
  const d = zlib.createDeflate({ level: 1 });
  const parts = [];
  d.on('data', (c) => parts.push(c));
  d.write(medium.subarray(0, 8000));
  d.params(9, zlib.constants.Z_DEFAULT_STRATEGY, (err) => {
    d.end(medium.subarray(8000));
    d.on('end', () => resolve([err, zlib.crc32(Buffer.concat(parts)), zlib.inflateSync(Buffer.concat(parts)).equals(medium)]));
  });
}),
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  try { d.params(10, 0, () => {}); } catch (e) { resolve(errInfo(e)); }
}),
() => new Promise((resolve) => {
  const g = zlib.createGunzip();
  g.params(1, 0, (err) => resolve(['cb', err === undefined || err === null ? null : errInfo(err)]));
}),
// reset starts a new stream
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  const parts = [];
  d.on('data', (c) => parts.push(c.toString('hex')));
  d.write('one');
  d.flush(() => {
    d.reset();
    d.end('two');
    d.on('end', () => resolve(parts));
  });
}),
() => new Promise((resolve) => {
  const g = zlib.createGzip();
  const ev = [];
  g.on('error', (e) => { ev.push(errInfo(e)); });
  g.on('close', () => resolve(ev));
  g.write('one');
  g.flush(() => { ev.push(attempt(() => { g.reset(); return 'reset'; })); });
}),
// close and destroy
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  const ev = [];
  d.on('close', () => { ev.push('close'); resolve([ev, d._handle === null, d.destroyed]); });
  d.close(() => ev.push('close-cb'));
}),
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  d.on('error', (e) => resolve(['error', errInfo(e)]));
  d.close();
  d.write('after close', (err) => resolve(['write-cb', err ? errInfo(err) : null]));
}),
() => new Promise((resolve) => {
  const d = zlib.createInflate();
  const ev = [];
  d.on('error', (e) => ev.push('error:' + e.code));
  d.on('close', () => { ev.push('close'); resolve(ev); });
  d.destroy();
}),
() => new Promise((resolve) => {
  const d = zlib.createDeflate();
  d.on('data', () => {});
  d.on('end', () => resolve([d.bytesWritten, d.bytesRead]));
  d.write(medium.subarray(0, 1000));
  d.end(medium.subarray(1000, 1500));
}),
// write callbacks, backpressure, highWaterMark
() => new Promise((resolve) => {
  const d = zlib.createGzip({ highWaterMark: 64 });
  const res = [];
  res.push(d.write(large.subarray(0, 100000)));
  d.on('drain', () => { res.push('drain'); d.end(); });
  d.resume();
  d.on('end', () => resolve(res));
}),
() => new Promise((resolve) => {
  const d = zlib.createDeflate({ readableHighWaterMark: 1, writableHighWaterMark: 2 });
  resolve([d.readableHighWaterMark, d.writableHighWaterMark, d.writableObjectMode, d.readableObjectMode]);
}),
() => new Promise((resolve) => {
  const chunks = [];
  const g = zlib.createGzip();
  const gu = zlib.createGunzip();
  require('stream').pipeline(require('stream').Readable.from([medium.subarray(0, 5000), medium.subarray(5000)]), g, gu, new (require('stream').Writable)({
    write(c, e, cb) { chunks.push(c); cb(); },
  }), (err) => resolve([err, Buffer.concat(chunks).equals(medium)]));
}),
() => require('stream/promises').pipeline(require('stream').Readable.from([small]), zlib.createDeflate(), async function* (src) { let n = 0; for await (const c of src) n += c.length; yield String(n); }, new (require('stream').PassThrough)()).then(() => 'done'),
// async iteration of a decompressor
() => (async () => { const out = []; const d = zlib.createInflate(); d.end(zlib.deflateSync(medium)); for await (const c of d) out.push(c); return Buffer.concat(out).equals(medium); })(),

// --- brotli ---
() => zlib.brotliCompressSync(small),
() => zlib.brotliCompressSync(''),
() => zlib.crc32(zlib.brotliCompressSync(medium)),
() => zlib.brotliDecompressSync(zlib.brotliCompressSync(large)).equals(large),
() => [0, 1, 4, 9, 11].map((q) => zlib.brotliDecompressSync(zlib.brotliCompressSync(medium, { params: { [zlib.constants.BROTLI_PARAM_QUALITY]: q } })).equals(medium)),
() => zlib.brotliDecompressSync(zlib.brotliCompressSync(medium, { params: { [zlib.constants.BROTLI_PARAM_LGWIN]: 10, [zlib.constants.BROTLI_PARAM_MODE]: zlib.constants.BROTLI_MODE_TEXT } })).equals(medium),
() => zlib.brotliDecompressSync(Buffer.from('1bc732f81da9539fbb702d5686262741d8e8922ded2d0e8c06ae5301c88c5f00', 'hex')).length,
() => zlib.brotliDecompressSync(Buffer.from('0b0280616263646566676803', 'hex')).toString(),
() => attempt(() => zlib.brotliDecompressSync(Buffer.from([1, 2, 3, 4, 5]))),
() => attempt(() => zlib.brotliDecompressSync(Buffer.from([0xff, 0xff, 0xff, 0xff]))),
() => attempt(() => zlib.brotliDecompressSync(zlib.brotliCompressSync(medium).subarray(0, 40))),
() => attempt(() => zlib.brotliDecompressSync(Buffer.alloc(0))),
() => attempt(() => zlib.brotliCompressSync(small, { params: { 100: 1 } })),
() => attempt(() => zlib.brotliCompressSync(small, { params: { [zlib.constants.BROTLI_PARAM_QUALITY]: 'x' } })),
() => attempt(() => zlib.brotliCompressSync(small, { params: 'x' })),
() => attempt(() => zlib.brotliDecompressSync(zlib.brotliCompressSync(medium), { maxOutputLength: 10 })),
() => cb((done) => zlib.brotliCompress(medium, done)).then((r) => [r[0], zlib.brotliDecompressSync(r[1]).equals(medium)]),
() => cb((done) => zlib.brotliDecompress(Buffer.from([1, 2, 3]), done)),
() => collect(zlib.createBrotliCompress(), large, { chunks: 9000 }).then(([b, ev]) => [zlib.brotliDecompressSync(b).equals(large), ev]),
() => collect(zlib.createBrotliDecompress(), zlib.brotliCompressSync(large), { chunks: 100 }).then(([b, ev]) => [b.equals(large), ev]),
() => collect(zlib.createBrotliDecompress(), Buffer.from('not brotli')).then(([b, ev]) => [b.length, ev]),
() => new Promise((resolve) => {
  const d = zlib.createBrotliCompress();
  const parts = [];
  d.on('data', (c) => parts.push(c));
  d.write('first ');
  d.flush(() => {
    const mid = Buffer.concat(parts);
    d.end('second');
    d.on('end', () => resolve([zlib.brotliDecompressSync(Buffer.concat(parts)).toString(), mid.length > 0]));
  });
}),
() => attempt(() => zlib.brotliCompressSync(small, { dictionary: Buffer.from('dict') })),

// --- zstd ---
() => attempt(() => zlib.zstdDecompressSync(zlib.zstdCompressSync(small)).toString()),
() => attempt(() => zlib.zstdDecompressSync(Buffer.from('28b52ffd2003190000616263', 'hex')).toString()),
];

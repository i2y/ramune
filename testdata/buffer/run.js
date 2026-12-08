// Differential harness for Node's modules (testdata/<module>/cases*.js):
// `node run.js <cases.js>` and `ramune run run.js <cases.js>` print the same JSON when the
// implementations agree. A cases file exports an array of functions; each result is
// serialized without relying on the Buffer under test.
'use strict';
const path = require('path');
const cases = require(path.resolve(process.argv[2]));
// Cases the engine under test cannot run, by index, with the reason: the Go
// tests pass them as process.argv[3] (runNodeCorpus); node runs every case.
const skips = process.argv[3] === undefined ? {} : JSON.parse(process.argv[3]);
const HEX = '0123456789abcdef';
const TIMEOUT = Symbol('timeout');
function hex(u8) { let s = ''; for (let i = 0; i < u8.length; i++) s += HEX[u8[i] >> 4] + HEX[u8[i] & 15]; return s; }
function ser(v, depth) {
  if (v === undefined) return { undefined: true };
  if (v === null) return null;
  switch (typeof v) {
    case 'bigint': return { bigint: v.toString() };
    case 'number': return Object.is(v, -0) ? { number: '-0' } : Number.isFinite(v) ? v : { number: String(v) };
    case 'string': return v;
    case 'boolean': return v;
    case 'symbol': return { symbol: String(v) };
    case 'function': return { function: v.name };
  }
  if (depth > 4) return { deep: true };
  if (ArrayBuffer.isView(v)) {
    return { view: Object.prototype.toString.call(v), isBuffer: typeof Buffer === 'function' && Buffer.isBuffer(v),
             length: v.length, hex: hex(new Uint8Array(v.buffer, v.byteOffset, v.byteLength)) };
  }
  if (v instanceof ArrayBuffer) return { arrayBuffer: hex(new Uint8Array(v)) };
  if (Array.isArray(v)) return v.map((x) => ser(x, depth + 1));
  const o = {};
  for (const k of Object.keys(v)) o[k] = ser(v[k], depth + 1);
  return { object: Object.prototype.toString.call(v), props: o };
}
function serError(e) {
  if (e === null || typeof e !== 'object') return { thrown: ser(e, 0) };
  return { error: e.name, code: e.code === undefined ? null : e.code, message: String(e.message) };
}
(async () => {
  const out = [];
  for (const c of cases) {
    if (process.env.BUFDIFF_PROGRESS) process.stderr.write('case ' + out.length + '\n');
    if (Object.prototype.hasOwnProperty.call(skips, out.length)) {
      out.push(ser({ corpusSkip: skips[out.length] }, 0));
      continue;
    }
    let r;
    try {
      let v = c();
      if (v !== null && typeof v === 'object' && typeof v.then === 'function') {
        let timer;
        const timeout = new Promise((resolve) => { timer = setTimeout(() => resolve(TIMEOUT), 5000); });
        v = await Promise.race([v, timeout]);
        clearTimeout(timer);
      }
      r = v === TIMEOUT ? { timeout: true } : ser(v, 0);
    } catch (e) { r = serError(e); }
    out.push(r);
  }
  // A case that timed out may leave a handle open: exit once the output is written.
  process.stdout.write(JSON.stringify(out), () => process.exit(0));
})();

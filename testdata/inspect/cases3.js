// Third differential corpus: the web platform's objects, which Node's
// util.inspect shows through each class's inspect.custom (Node's own lib/
// classes and undici's). Kinds as in cases2.js; a case that needs a value
// made in steps, or a timestamp masked, returns the inspected string itself.
var C = [];
function add(expr, opts) { C.push({ expr: expr, opts: opts === undefined ? null : opts }); }

// Helpers the expressions reach from the global scope, where the harness
// evaluates them.
globalThis.__inspectWeb = {
  util: require('util'),
  crypto: require('crypto'),
  // Timestamps differ from run to run (a File's lastModified is the time it
  // was made when no lastModified is given).
  mask: function(s) {
    return s.replace(/(timeStamp|startTime): [0-9.e+-]+/g, '$1: T').replace(/lastModified: [0-9]{10,}/g, 'lastModified: T');
  },
};
var I = '__inspectWeb.util.inspect';

// CryptoKey (lib/internal/crypto/keys.js).
var aes = '__inspectWeb.crypto.createSecretKey(Buffer.alloc(16)).toCryptoKey("AES-GCM", true, ["encrypt", "decrypt"])';
var hmac = '__inspectWeb.crypto.createSecretKey(Buffer.alloc(32)).toCryptoKey({ name: "HMAC", hash: "SHA-256" }, false, ["sign"])';
var ec = '__inspectWeb.crypto.generateKeyPairSync("ec", { namedCurve: "P-256" }).publicKey.toCryptoKey({ name: "ECDSA", namedCurve: "P-256" }, true, ["verify"])';
var rsa = '__inspectWeb.crypto.generateKeyPairSync("rsa", { modulusLength: 1024 }).publicKey.toCryptoKey({ name: "RSA-PSS", hash: "SHA-256" }, true, ["verify"])';
[aes, hmac, ec, rsa, '[' + aes + ']', '{ a: { b: ' + aes + ' } }'].forEach(function(e) { add(e); });
add(aes, { depth: 0 });
add(aes, { depth: null, compact: false });
add('{ a: { b: ' + hmac + ' } }', { depth: 1 });
add(rsa, { depth: 1 });
add('CryptoKey.prototype');
add('Object.getOwnPropertySymbols(CryptoKey.prototype).map(String)');

// Blob and File (lib/internal/blob.js, file.js).
['new Blob(["ab"], { type: "text/plain" })', 'new Blob([])', 'new File(["ab"], "a.txt", { lastModified: 1 })',
 'new File([], "", { type: "X/Y", lastModified: 0 })', '[new Blob(["x"]), new File(["y"], "f", { lastModified: 2 })]',
 'Blob.prototype', 'File.prototype'].forEach(function(e) { add(e); });
add('new Blob(["ab"])', { depth: 0 });
add('{ a: { b: new Blob(["ab"]) } }', { depth: 1 });
add('new File(["ab"], "a.txt", { lastModified: 1 })', { compact: false });

// Headers, Request, Response and FormData (undici).
['new Headers()', 'new Headers({ a: "1", B: "2" })', 'new Headers([["set-cookie", "a=1"], ["set-cookie", "b=2"], ["x", "1"]])',
 'new Request("https://a.b/")', 'new Request("https://a.b/x", { method: "POST", body: "x", headers: { a: "1" } })',
 'new Response("x", { status: 201, statusText: "C" })', 'Response.error()', 'Response.redirect("https://a.b/", 301)',
 'new Response(null)', 'new FormData()',
 '__inspectWeb.mask(' + I + '((() => { const f = new FormData(); f.append("a", "1"); f.append("a", "2"); f.append("b", new File(["x"], "n.txt", { lastModified: 3 })); f.append("c", new Blob(["y"]), "m.txt"); return f; })()))',
 '{ h: new Headers({ a: "1" }) }'].forEach(function(e) { add(e); });
add('new Headers({ a: "1" })', { depth: 0 });
add('new Request("https://a.b/")', { depth: 0 });
add('new Response("x")', { depth: 0 });
add('{ a: { b: new Headers({ a: "1" }) } }', { depth: 1 });

// URL and URLSearchParams (lib/internal/url.js).
['new URL("https://u:p@a.b:8/c?d=1#e")', 'new URL("file:///x/y")', 'new URL("blob:https://a.b/u")',
 'new URLSearchParams("a=1&b=2")', 'new URLSearchParams()', 'new URLSearchParams("a=1").entries()',
 'new URLSearchParams("a=1&b=2").keys()', 'new URLSearchParams("a=1&b=2").values()',
 '(() => { const i = new URLSearchParams("a=1&b=2").entries(); i.next(); return i; })()',
 '{ u: new URL("https://a.b/") }', 'new URL("https://a.b/?q=1").searchParams'].forEach(function(e) { add(e); });
add('new URL("https://a.b/")', { depth: 0 });
add('new URLSearchParams("a=1")', { depth: 0 });
add('new URLSearchParams("a=1&b=2")', { breakLength: 1 });
add('{ a: { b: new URL("https://a.b/") } }', { depth: 1 });

// AbortController and AbortSignal (lib/internal/abort_controller.js).
['new AbortController()', 'AbortSignal.abort("x")', '(() => { const c = new AbortController(); c.abort(); return c; })()',
 'AbortSignal.any([])'].forEach(function(e) { add(e); });
add('new AbortController()', { depth: 0 });
add('{ a: new AbortController() }', { depth: 1 });

// TextEncoder and TextDecoder (lib/internal/encoding.js).
['new TextEncoder()', 'new TextDecoder()', 'new TextDecoder("utf-16le", { fatal: true, ignoreBOM: true })',
 '{ e: new TextEncoder(), d: new TextDecoder("latin1") }'].forEach(function(e) { add(e); });
add('new TextDecoder()', { depth: 0 });
add('new TextEncoder()', { depth: 0 });

// Web Streams (lib/internal/webstreams).
['new ReadableStream()', 'new ReadableStream({ type: "bytes" })', 'new ReadableStream().getReader()',
 'new ReadableStream({ type: "bytes" }).getReader({ mode: "byob" })',
 '(() => { let c; new ReadableStream({ start(x) { c = x; } }); return c; })()',
 '(() => { let c; new ReadableStream({ type: "bytes", start(x) { c = x; } }); return c; })()',
 '(() => { const s = new ReadableStream(); s.getReader(); return s; })()',
 '(() => { const s = new ReadableStream({ start(c) { c.close(); } }); return s; })()',
 '(() => { const s = new ReadableStream({ start(c) { c.error(new Error("e")); } }); return s; })()',
 'new WritableStream()', 'new WritableStream().getWriter()',
 '(() => { let c; new WritableStream({ start(x) { c = x; } }); return c; })()',
 'new TransformStream()', '(() => { let c; new TransformStream({ start(x) { c = x; } }); return c; })()',
 'new ByteLengthQueuingStrategy({ highWaterMark: 1 })', 'new CountQueuingStrategy({ highWaterMark: 2 })',
 'new TextEncoderStream()', 'new TextDecoderStream("utf-16le", { fatal: true })', 'new CompressionStream("gzip")',
 'new DecompressionStream("deflate")', '{ a: { b: new ReadableStream() } }'].forEach(function(e) { add(e); });
add('new ReadableStream()', { depth: 0 });
add('{ a: { b: new ReadableStream() } }', { depth: 1 });
add('new TransformStream()', { depth: 1 });
add('new TextDecoderStream()', { depth: 0 });

// Event, CustomEvent and EventTarget (lib/internal/event_target.js).
add('__inspectWeb.mask(' + I + '(new Event("x"), { breakLength: Infinity }))');
add('__inspectWeb.mask(' + I + '(new Event("x", { cancelable: true }), { breakLength: Infinity }))');
add('__inspectWeb.mask(' + I + '((() => { const e = new Event("x", { cancelable: true }); e.preventDefault(); return e; })(), { breakLength: Infinity }))');
add('__inspectWeb.mask(' + I + '(new CustomEvent("c", { detail: 1 }), { breakLength: Infinity }))');
add('__inspectWeb.mask(' + I + '({ a: { b: new Event("x") } }, { depth: 1 }))');
add('__inspectWeb.mask(' + I + '(new Event("x"), { depth: 0 }))');
add('new EventTarget()');
add('{ a: { b: new EventTarget() } }', { depth: 1 });

// BroadcastChannel (lib/internal/worker/io.js), closed before the harness
// ends, which an open channel would keep alive.
add('(() => { const b = new BroadcastChannel("x"); const s = ' + I + '(b); b.close(); return s + " | " + ' + I + '(b); })()');

// Performance entries (lib/internal/perf).
['performance.mark("m1", { startTime: 5, detail: { a: 1 } })', 'performance.measure("m2", { start: 1, end: 3 })',
 'new PerformanceObserver(() => {})'].forEach(function(e) { add(e); });
add('__inspectWeb.mask(' + I + '(performance.mark("m3"), { breakLength: Infinity }))');
add('performance.mark("m4", { startTime: 1 })', { depth: 0 });

// DOMException, with a fixed stack.
add('(() => { const e = new DOMException("m", "AbortError"); e.stack = "AbortError: m\\n    at x (y:1:1)"; return e; })()');

module.exports = C;

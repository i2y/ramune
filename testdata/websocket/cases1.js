'use strict';

function desc(obj, name) {
  const d = Object.getOwnPropertyDescriptor(obj, name);
  if (!d) return null;
  const out = { enumerable: d.enumerable, configurable: d.configurable };
  if ('value' in d) out.value = typeof d.value === 'function' ? 'function:' + d.value.name + ':' + d.value.length : d.value;
  if ('writable' in d) out.writable = d.writable;
  if ('get' in d) out.get = typeof d.get === 'function' ? 'function:' + (d.get.name || 'anonymous') : null;
  if ('set' in d) out.set = typeof d.set === 'function' ? 'function:' + (d.set.name || 'anonymous') : null;
  return out;
}
function fail(fn) {
  try { fn(); return 'no throw'; } catch (e) {
    return [e.name, e.message, e.code === undefined ? null : String(e.code)];
  }
}
function fresh() { return new WebSocket('ws://127.0.0.1:1/'); }

module.exports = [
  () => [typeof WebSocket, typeof CloseEvent, WebSocket.name, WebSocket.length],
  () => [WebSocket.CONNECTING, WebSocket.OPEN, WebSocket.CLOSING, WebSocket.CLOSED,
         WebSocket.prototype.CONNECTING, WebSocket.prototype.OPEN, WebSocket.prototype.CLOSING, WebSocket.prototype.CLOSED],
  () => desc(WebSocket, 'prototype'),
  () => desc(WebSocket.prototype, 'constructor'),
  () => desc(WebSocket.prototype, 'CONNECTING'),
  () => ['url', 'readyState', 'bufferedAmount', 'onopen', 'onerror', 'onclose', 'onmessage', 'binaryType', 'extensions', 'protocol']
        .map((n) => [n, desc(WebSocket.prototype, n)]),
  () => [desc(WebSocket.prototype, 'send'), desc(WebSocket.prototype, 'close')],
  () => fail(() => new WebSocket()),
  () => fail(() => new WebSocket('ftp://x')),
  () => fail(() => new WebSocket('ws://x/#f')),
  () => fail(() => new WebSocket('ws://x/#')),
  () => fail(() => new WebSocket('/relative')),
  () => fail(() => new WebSocket('ws://x/', ['a', 'a'])),
  () => fail(() => new WebSocket('ws://x/', ['A', 'a'])),
  () => fail(() => new WebSocket('ws://x/', [''])),
  () => fail(() => new WebSocket('ws://x/', ['a b'])),
  () => {
    const ws = new WebSocket('http://127.0.0.1:1', { protocols: ['p1'] });
    return [ws.url, ws.readyState, ws.binaryType, ws.bufferedAmount, ws.extensions, ws.protocol,
            ws instanceof WebSocket, ws instanceof EventTarget];
  },
  () => {
    const ws = fresh();
    return [ws.onopen, ws.onerror, ws.onclose, ws.onmessage];
  },
  () => fail(() => fresh().send()),
  () => fail(() => fresh().send('x')),
  () => fail(() => fresh().close(1001)),
  () => fail(() => fresh().close(2999)),
  () => fail(() => fresh().close(5000)),
  () => { const ws = fresh(); ws.close(3000); return ws.readyState; },
  () => { const ws = fresh(); ws.close(4999); return ws.readyState; },
  () => fail(() => fresh().close(1000, 'x'.repeat(124))),
  () => { const ws = fresh(); ws.close(1000, 'x'.repeat(123)); return ws.readyState; },
  () => fail(() => WebSocket.prototype.send.call({})),
  () => fail(() => WebSocket.prototype.close.call({})),
  () => fail(() => Object.getOwnPropertyDescriptor(WebSocket.prototype, 'url').get.call({})),
  () => {
    const ws = new WebSocket('https://127.0.0.1:1');
    return [ws.url, ws.readyState];
  },
  () => {
    const ws = new WebSocket('WS://127.0.0.1:1/A%20B?x=1');
    return [ws.url, ws.readyState];
  },
  () => {
    const ws = new WebSocket('ws://u:p%40@127.0.0.1:1/');
    return [ws.url, ws.readyState];
  },
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', 'proto'); return ws.readyState; },
  () => {
    const ws = new WebSocket('ws://127.0.0.1:1/', { toString() { return 'proto' } });
    return ws.readyState;
  },
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', { protocols: 'proto' }); return ws.readyState; },
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', { protocols: ['p'], headers: null }); return ws.readyState; },
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', { protocols: [], headers: {} }); return ws.readyState; },
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: { 'bad name': 'x' } })),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: { x: 'a\nb' } })),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: [['x']] })),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: 5 })),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: [[null, 'x']] })),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', { headers: { x: '\u0100' } })),
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', { headers: [['X-Test', '1'], ['accept', 'x/y']] }); return ws.readyState; },
  () => { const ws = new WebSocket('ws://127.0.0.1:1/', []); return ws.readyState; },
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', ['a,b'])),
  () => fail(() => new WebSocket('ws://127.0.0.1:1/', ['x', 'x'])),
  () => fail(() => fresh().send(Symbol('x'))),
  () => fail(() => fresh().send({ toString() { return 'text' } })),
  () => fail(() => fresh().send(new ArrayBuffer(2))),
  () => fail(() => fresh().send(new Uint8Array(new ArrayBuffer(2)))),
  () => fail(() => fresh().send(new DataView(new ArrayBuffer(2)))),
  () => fail(() => fresh().send(new SharedArrayBuffer(2))),
  () => fail(() => fresh().send(new Uint8Array(new SharedArrayBuffer(2)))),
  () => fail(() => fresh().send(new Blob(['x']))),
  () => fail(() => fresh().close(1000, Symbol('x'))),
  () => { const ws = fresh(); ws.close(); return ws.readyState; },
  () => { const ws = fresh(); ws.binaryType = 'arraybuffer'; ws.binaryType = { toString() { return 'arraybuffer' } }; return ws.binaryType; },
  () => fail(() => { const ws = fresh(); ws.binaryType = Symbol('x'); }),
  () => { const ws = fresh(); ws.binaryType = 'bogus'; return ws.binaryType; },
  () => { const ws = fresh(); ws.binaryType = undefined; return ws.binaryType; },
  () => { const ws = fresh(); ws.binaryType = 'arraybuffer'; ws.binaryType = 'bogus'; return ws.binaryType; },
  () => { const ws = fresh(); ws.binaryType = 'arraybuffer'; return ws.binaryType; },
  () => fail(() => new CloseEvent()),
  () => {
    const e = new CloseEvent('close');
    return [e.type, e.wasClean, e.code, e.reason, e.bubbles, e.cancelable, e instanceof CloseEvent, e instanceof Event];
  },
  () => {
    const e = new CloseEvent('x', { wasClean: true, code: 1000, reason: 'bye', bubbles: true, cancelable: true });
    return [e.type, e.wasClean, e.code, e.reason, e.bubbles, e.cancelable];
  },
  () => new CloseEvent('x', { code: 1.5 }).code,
  () => new CloseEvent('x', { code: 65537 }).code,
  () => new CloseEvent('x', { code: 1e10 }).code,
  () => [new CloseEvent('x', { code: NaN }).code, new CloseEvent('x', { code: Infinity }).code, new CloseEvent('x', { code: -Infinity }).code],
  () => {
    const order = [];
    const init = new Proxy({}, { get(target, key) { if (typeof key === 'string') order.push(key); return undefined; } });
    new CloseEvent('x', init);
    return order;
  },
  () => {
    const order = [];
    const init = new Proxy({}, { get(target, key) {
      if (typeof key === 'string') order.push(key);
      return { bubbles: true, cancelable: true, composed: true, code: 1000, reason: 'r', wasClean: true }[key];
    } });
    const e = new CloseEvent('x', init);
    return [order, e.bubbles, e.cancelable, e.composed, e.code, e.reason, e.wasClean];
  },
  () => new CloseEvent('x', { reason: 'a\ud800' }).reason,
  () => new CloseEvent('x', { code: '1000' }).code,
  () => {
    const e = new CloseEvent('x', { code: 65536 });
    const f = new CloseEvent('x', { code: -1 });
    const g = new CloseEvent('x', { code: 65537 });
    return [e.code, f.code, g.code];
  },
  () => [desc(CloseEvent.prototype, 'wasClean'), desc(CloseEvent.prototype, 'code'), desc(CloseEvent.prototype, 'reason'),
         Object.prototype.toString.call(new CloseEvent('x'))],
  () => new Promise((resolve) => {
    const ws = new WebSocket('ws://127.0.0.1:1/'), out = [];
    ws.addEventListener('error', (e) => {
      out.push(['error', e.constructor.name, e.type, e.message, String(e.error), ws.readyState, e.bubbles, e.cancelable]);
    });
    ws.addEventListener('close', (e) => {
      out.push(['close', e.constructor.name, e.type, e.wasClean, e.code, e.reason, ws.readyState, e.bubbles, e.cancelable]);
      resolve(out);
    });
  }),
];

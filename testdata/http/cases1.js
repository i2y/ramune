'use strict';
// Differential cases for require('http') and the http_parser binding under
// it (testdata/buffer/run.js runs them). Ports and Date headers are masked.
const http = require('http');
const net = require('net');
const { HTTPParser, methods } = require('_http_common');

// An object's own properties: key, attributes (enumerable, configurable,
// writable or accessor) and what the value is.
function layout(o) {
  return Reflect.ownKeys(o).map((k) => {
    const d = Object.getOwnPropertyDescriptor(o, k);
    let s = String(k) + ' ' + (d.enumerable ? 'e' : '-') + (d.configurable ? 'c' : '-');
    if ('value' in d) {
      const v = d.value;
      s += (d.writable ? 'w ' : '- ');
      if (typeof v === 'function') s += 'function ' + JSON.stringify(v.name) + '/' + v.length + (Object.prototype.hasOwnProperty.call(v, 'prototype') ? ' prototype' : '');
      else s += v === null ? 'null' : typeof v === 'number' ? 'number ' + v : typeof v;
    } else {
      s += 'a' + (d.get ? ' get' + JSON.stringify(d.get.name) : '') + (d.set ? ' set' + JSON.stringify(d.set.name) : '');
    }
    return s;
  });
}
function mask(s) {
  return String(s).replace(/Date: [^\r\n]*/gi, 'Date: <date>').replace(/127\.0\.0\.1:\d+/g, '127.0.0.1:<port>');
}
function maskHeaders(h) {
  const o = {};
  for (const k of Object.keys(h)) o[k] = k === 'date' ? '<date>' : mask(h[k]);
  return o;
}
function maskRaw(list) {
  return list.map((v, i) => (i % 2 === 1 && /^date$/i.test(list[i - 1]) ? '<date>' : mask(v)));
}
function errorOf(e) {
  if (!(e instanceof Error)) return { notError: String(e) };
  const o = { name: e.name, code: e.code, message: mask(e.message) };
  if ('bytesParsed' in e) o.bytesParsed = e.bytesParsed;
  if ('reason' in e) o.reason = e.reason;
  if ('rawPacket' in e) o.rawPacket = e.rawPacket === undefined ? 'undefined' : Buffer.from(e.rawPacket).toString('latin1');
  return o;
}
function delay(ms) { return new Promise((resolve) => setTimeout(resolve, ms)); }

// The callbacks of a parser record what they are called with.
function recordingParser(type, events, options = {}) {
  const p = new HTTPParser();
  const args = [type, {}];
  if (options.maxHeaderSize !== undefined || options.lenient !== undefined) args.push(options.maxHeaderSize || 0);
  if (options.lenient !== undefined) args.push(options.lenient);
  p.initialize(...args);
  p[HTTPParser.kOnMessageBegin] = function() { events.push(['begin']); if (options.onBegin) return options.onBegin(this); };
  p[HTTPParser.kOnHeaders] = function(headers, url) { events.push(['headers', headers, url]); };
  p[HTTPParser.kOnHeadersComplete] = function(major, minor, headers, method, url, statusCode, statusMessage, upgrade, keepAlive) {
    events.push(['headersComplete', major, minor, headers, method, url, statusCode, statusMessage, upgrade, keepAlive]);
    if (options.onHeadersComplete) return options.onHeadersComplete(this);
    return 0;
  };
  p[HTTPParser.kOnBody] = function(b) {
    events.push(['body', Buffer.isBuffer(b), b.toString('latin1')]);
    if (options.onBody) return options.onBody(this);
  };
  p[HTTPParser.kOnMessageComplete] = function() { events.push(['complete']); if (options.onComplete) return options.onComplete(this); };
  return p;
}
// An error that a parser already in an error state returns again has the
// bytesParsed of llhttp's error position, a pointer into an earlier buffer
// (or NULL) that Node subtracts from the current one: lingering masks it.
function resultOf(r, lingering) {
  if (r instanceof Error) {
    const o = errorOf(r);
    if (lingering) o.bytesParsed = typeof o.bytesParsed;
    return o;
  }
  return r === undefined ? 'undefined' : r;
}
// Runs chunks through a parser: a string is executed, null finishes. The
// errors of the chunks from options.lingeringFrom on are lingering ones.
function parse(type, chunks, options = {}) {
  const events = [];
  const p = recordingParser(type, events, options);
  for (let i = 0; i < chunks.length; i++) {
    const c = chunks[i];
    let r;
    try {
      r = c === null ? p.finish() : p.execute(Buffer.from(c, 'latin1'));
      events.push(['ret', resultOf(r, options.lingeringFrom !== undefined && i >= options.lingeringFrom)]);
    } catch (e) {
      events.push(['threw', errorOf(e)]);
    }
  }
  p.close();
  return events;
}
const REQ = HTTPParser.REQUEST;
const RES = HTTPParser.RESPONSE;

function listen(server) {
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve(server.address().port));
  });
}
function closeServer(server) {
  return new Promise((resolve) => {
    server.closeAllConnections();
    server.close(() => resolve());
  });
}
// Writes chunks to a TCP connection (a number waits that many
// milliseconds) and collects what comes back until the connection ends, or
// until done(text) is true.
function raw(port, chunks, done) {
  return new Promise((resolve) => {
    const c = net.connect(port, '127.0.0.1');
    let text = '';
    let finished = false;
    const timer = setTimeout(() => finish('timeout'), 3000);
    function finish(how) {
      if (finished) return;
      finished = true;
      clearTimeout(timer);
      c.destroy();
      resolve({ how, text: mask(text) });
    }
    c.setEncoding('latin1');
    c.on('data', (d) => { text += d; if (done && done(text)) finish('done'); });
    c.on('end', () => finish('end'));
    c.on('close', () => finish('close'));
    c.on('error', (e) => { text += '<error ' + e.code + '>'; });
    c.on('connect', async () => {
      for (const chunk of [].concat(chunks)) {
        if (typeof chunk === 'number') await delay(chunk);
        else if (!c.destroyed) c.write(chunk, 'latin1');
      }
    });
  });
}
// A request from http.request, with what the client sees.
function request(options, body) {
  return new Promise((resolve) => {
    const out = { events: [] };
    const req = http.request(options, (res) => {
      out.status = [res.statusCode, res.statusMessage, res.httpVersion];
      out.headers = maskHeaders(res.headers);
      out.rawHeaders = maskRaw(res.rawHeaders);
      let data = '';
      res.setEncoding('latin1');
      res.on('data', (d) => { data += d; });
      res.on('end', () => {
        out.body = data;
        out.trailers = res.trailers;
        out.complete = res.complete;
        resolve(out);
      });
      res.on('error', (e) => { out.events.push(['res error', errorOf(e)]); resolve(out); });
    });
    req.on('error', (e) => { out.events.push(['error', errorOf(e)]); resolve(out); });
    req.on('information', (info) => out.events.push(['information', info.statusCode, info.statusMessage, maskHeaders(info.headers)]));
    req.on('continue', () => out.events.push(['continue']));
    if (body !== undefined) req.end(body); else req.end();
  });
}
function untilResponses(n) {
  return (text) => {
    // Counts complete responses whose bodies have a Content-Length.
    let count = 0;
    let at = 0;
    for (;;) {
      const head = text.indexOf('\r\n\r\n', at);
      if (head === -1) break;
      const m = /content-length: (\d+)/i.exec(text.slice(at, head));
      const end = head + 4 + (m ? Number(m[1]) : 0);
      if (end > text.length) break;
      count++;
      at = end;
    }
    return count >= n;
  };
}

module.exports = [
  // The module and the parser binding.
  () => ({
    keys: Object.keys(http),
    methods: http.METHODS,
    status: [http.STATUS_CODES[100], http.STATUS_CODES[200], http.STATUS_CODES[418], http.STATUS_CODES[425], http.STATUS_CODES[511], Object.keys(http.STATUS_CODES).length],
    maxHeaderSize: http.maxHeaderSize,
    serverProto: Object.getPrototypeOf(http.Server.prototype) === net.Server.prototype,
    agent: [http.globalAgent instanceof http.Agent, http.globalAgent.defaultPort, http.globalAgent.protocol, http.globalAgent.keepAlive, http.globalAgent.maxSockets],
  }),
  () => ({
    parser: layout(HTTPParser),
    proto: layout(HTTPParser.prototype),
    methods,
  }),
  () => {
    const p = new HTTPParser();
    return [typeof p, Object.keys(p), Object.getPrototypeOf(p) === HTTPParser.prototype, p.getCurrentBuffer === HTTPParser.prototype.getCurrentBuffer];
  },
  // Requests.
  () => parse(REQ, ['GET /a?b=c HTTP/1.1\r\nHost: example.com\r\nX-Two: 1\r\nx-two: 2\r\n\r\n']),
  () => parse(REQ, ['POST /submit HTTP/1.1\r\nContent-Length: 5\r\n\r\nhello']),
  () => parse(REQ, ['POST /c HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n6;ext=1\r\n world\r\n0\r\nTrailer-One: a\r\nTrailer-Two: b\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.0\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.0\r\nConnection: keep-alive\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\r\nConnection: close\r\n\r\n']),
  () => parse(REQ, ['DELETE /x HTTP/1.1\r\n\r\nPUT /y HTTP/1.1\r\nContent-Length: 2\r\n\r\nokOPTIONS * HTTP/1.1\r\n\r\n']),
  () => parse(REQ, ['GET /up HTTP/1.1\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nrest of the bytes']),
  () => parse(REQ, ['CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\ntunnel']),
  // Byte by byte: the URL, fields and values span executes.
  () => parse(REQ, [...'GET /long/url?query HTTP/1.1\r\nHost: h\r\nContent-Length: 3\r\nX-Name: value one\r\n\r\nabc']),
  () => parse(REQ, ['GET /sp', 'lit HTTP/1.1\r\nHo', 'st: a', 'b\r\nX: 1', '\r\n', '\r\n']),
  // More than 32 fields: the first 32 are flushed through kOnHeaders.
  () => {
    let s = 'GET /many HTTP/1.1\r\n';
    for (let i = 0; i < 40; i++) s += 'H' + i + ': v' + i + '\r\n';
    return parse(REQ, [s + '\r\n']);
  },
  () => {
    let s = 'GET /many HTTP/1.1\r\n';
    for (let i = 0; i < 70; i++) s += 'H' + i + ': v' + i + '\r\n';
    return parse(REQ, [s, '\r\n']);
  },
  () => {
    let s = 'POST /t HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n';
    for (let i = 0; i < 35; i++) s += 'T' + i + ': ' + i + '\r\n';
    return parse(REQ, [s + '\r\n']);
  },
  // Errors.
  () => parse(REQ, ['GE\x01T / HTTP/1.1\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\r\nBad Header\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\r\nX: a\x01b\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\r\nX: a\x01b\r\n\r\n'], { lenient: HTTPParser.kLenientHeaders }),
  () => parse(REQ, ['GET / HTTP/1.1\r\nX: a\x01b\r\n\r\n'], { lenient: HTTPParser.kLenientAll }),
  () => parse(REQ, ['GET / HTTP/1.1\r\nX: a\x7fb\r\n\r\n'], { lenient: HTTPParser.kLenientHeaderValueRelaxed }),
  () => parse(REQ, ['POST / HTTP/1.1\r\nContent-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n']),
  () => parse(REQ, ['POST / HTTP/1.1\r\nContent-Length: 3\r\nContent-Length: 4\r\n\r\nabcd']),
  () => parse(REQ, ['POST / HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\nHost: a\n\n']),
  () => parse(REQ, ['GET / HTTP/1.1\nHost: a\n\n'], { lenient: HTTPParser.kLenientOptionalCRBeforeLF }),
  () => parse(REQ, ['GET / HTTP/9.9\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/9.9\r\n\r\n'], { lenient: HTTPParser.kLenientVersion }),
  () => parse(REQ, ['GET / HTTP/1.1\r\n' + 'X: ' + 'a'.repeat(200) + '\r\n\r\n'], { maxHeaderSize: 100 }),
  () => parse(REQ, ['GET / HTTP/1.1\r\n', 'X: ' + 'a'.repeat(60) + '\r\n', 'Y: ' + 'b'.repeat(60) + '\r\n\r\n'], { maxHeaderSize: 100 }),
  () => parse(REQ, ['GET / HTTP/1.1\r\nX: 1\r\n\r\n', 'GET / HTTP/1.1\r\nX: 2\r\n\r\n'], { maxHeaderSize: 30 }),
  () => parse(REQ, ['GET / HTTP/1.1\r\nConnection: close\r\n\r\nGET / HTTP/1.1\r\n\r\n']),
  () => parse(REQ, ['GET / HTTP/1.1\r\nConnection: close\r\n\r\nGET / HTTP/1.1\r\n\r\n'], { lenient: HTTPParser.kLenientDataAfterClose }),
  () => parse(REQ, ['GET / HTTP/1.1\r\n\r\n', 'garbage\r\n\r\n', 'GET / HTTP/1.1\r\n\r\n'], { lingeringFrom: 2 }),
  () => parse(REQ, ['', 'GET / HTTP/1.1\r\n\r\n', '']),
  () => parse(REQ, [null]),
  () => parse(REQ, ['GET / HTTP/1.1\r\nHost: a', null]),
  () => parse(REQ, ['POST / HTTP/1.1\r\nContent-Length: 10\r\n\r\nabc', null]),
  // Responses.
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 2\r\nSet-Cookie: a=1\r\nSet-Cookie: b=2\r\n\r\nhi']),
  () => parse(RES, ['HTTP/1.1 404 Not Found At All\r\nContent-Length: 0\r\n\r\n']),
  () => parse(RES, ['HTTP/1.1 200 OK\r\n\r\nread until the end', ' of the connection', null]),
  () => parse(RES, ['HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n', null]),
  () => parse(RES, ['HTTP/1.1 204 No Content\r\n\r\nHTTP/1.1 304 Not Modified\r\nContent-Length: 5\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 1\r\n\r\nx']),
  () => parse(RES, ['HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nframes']),
  () => parse(RES, ['HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok']),
  () => parse(RES, ['HTTP/1.0 200 OK\r\n\r\nbody', null]),
  () => parse(RES, ['HTTP/1.1 2000 OK\r\n\r\n']),
  () => parse(RES, ['HTTX/1.1 200 OK\r\n\r\n']),
  () => parse(RES, ['HTTP/1.1 200\r\nContent-Length: 1\r\n\r\nz']),
  // The result of kOnHeadersComplete: 1 skips the body, as for HEAD.
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nHTTP/1.1 201 Created\r\nContent-Length: 0\r\n\r\n'], { onHeadersComplete: () => 1 }),
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello'], { onHeadersComplete: () => 2 }),
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello'], { onHeadersComplete: () => '1' }),
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello'], { onHeadersComplete: () => -1 }),
  () => parse(RES, ['HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello'], { onHeadersComplete: () => 2 ** 32 + 1 }),
  // Callbacks that throw.
  () => parse(REQ, ['GET / HTTP/1.1\r\n\r\nGET /2 HTTP/1.1\r\n\r\n', 'GET /3 HTTP/1.1\r\n\r\n'], { lingeringFrom: 1, onHeadersComplete: () => { throw new Error('in headersComplete'); } }),
  () => parse(REQ, ['POST / HTTP/1.1\r\nContent-Length: 3\r\n\r\nabc'], { onBody: () => { throw new Error('in body'); } }),
  () => parse(REQ, ['GET / HTTP/1.1\r\n\r\n', 'GET / HTTP/1.1\r\n\r\n'], { lingeringFrom: 1, onComplete: () => { throw new Error('in complete'); } }),
  // pause and resume.
  () => parse(REQ, ['GET /1 HTTP/1.1\r\n\r\nGET /2 HTTP/1.1\r\n\r\n'], { onHeadersComplete: (p) => { p.pause(); return 0; } }),
  () => {
    const events = [];
    const p = recordingParser(REQ, events, { onComplete: (q) => q.pause() });
    const data = Buffer.from('GET /1 HTTP/1.1\r\n\r\nGET /2 HTTP/1.1\r\n\r\n');
    const r = p.execute(data);
    events.push(['ret', resultOf(r)]);
    // pause() in a callback takes effect when the execute ends.
    events.push(['ret', resultOf(p.execute(data.subarray(r.bytesParsed)), true)]);
    p.resume();
    events.push(['ret', resultOf(p.execute(data.subarray(r.bytesParsed)))]);
    p.close();
    return events;
  },
  () => {
    const events = [];
    const p = recordingParser(REQ, events);
    p.pause();
    events.push(['ret', resultOf(p.execute(Buffer.from('GET / HTTP/1.1\r\n\r\n')), true)]);
    p.resume();
    events.push(['ret', resultOf(p.execute(Buffer.from('GET / HTTP/1.1\r\n\r\n')))]);
    p.close();
    return events;
  },
  // execute inside a callback.
  () => {
    const events = [];
    const p = recordingParser(REQ, events, {
      onHeadersComplete: (q) => {
        try {
          events.push(['inner', resultOf(q.execute(Buffer.from('GET /inner HTTP/1.1\r\n\r\n')))]);
        } catch (e) {
          events.push(['inner threw', errorOf(e)]);
        }
        return 0;
      },
    });
    events.push(['ret', resultOf(p.execute(Buffer.from('GET /outer HTTP/1.1\r\n\r\n')))]);
    p.close();
    return events.slice(0, 12);
  },
  // getCurrentBuffer, remove and free.
  () => {
    const events = [];
    let current;
    const p = recordingParser(REQ, events, { onHeadersComplete: (q) => { current = q.getCurrentBuffer(); return 0; } });
    p.execute(Buffer.from('GET /cb HTTP/1.1\r\nContent-Length: 2\r\n\r\nab'));
    events.push(['current', Buffer.isBuffer(current), current && current.toString('latin1')]);
    events.push(['outside', resultOf(p.getCurrentBuffer())]);
    events.push(['remove', resultOf(p.remove())]);
    events.push(['free', resultOf(p.free())]);
    p.close();
    return events;
  },
  () => {
    // A freed parser is initialized again, as the parsers FreeList does.
    const events = [];
    const p = recordingParser(REQ, events);
    p.execute(Buffer.from('GET /a HTTP/1.1\r\nHost: x'));
    p.free();
    p.initialize(RES, {});
    events.push(['ret', resultOf(p.execute(Buffer.from('HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n')))]);
    p.close();
    return events;
  },
  () => {
    // A callback that is not a function.
    const events = [];
    const p = recordingParser(REQ, events);
    p[HTTPParser.kOnHeadersComplete] = undefined;
    events.push(['ret', resultOf(p.execute(Buffer.from('POST / HTTP/1.1\r\nContent-Length: 1\r\n\r\nz')))]);
    p[HTTPParser.kOnBody] = 'not a function';
    p[HTTPParser.kOnHeadersComplete] = () => 0;
    events.push(['ret', resultOf(p.execute(Buffer.from('POST / HTTP/1.1\r\nContent-Length: 1\r\n\r\ny')))]);
    p.close();
    return events;
  },
  () => {
    // The callbacks are the parser's when the message starts: kOnHeadersComplete,
    // kOnBody and kOnMessageComplete are looked up once per execute.
    const events = [];
    const p = recordingParser(REQ, events, {
      onHeadersComplete: (q) => {
        q[HTTPParser.kOnBody] = (b) => events.push(['replaced body', b.toString()]);
        q[HTTPParser.kOnMessageComplete] = () => events.push(['replaced complete']);
        return 0;
      },
    });
    events.push(['ret', resultOf(p.execute(Buffer.from('POST / HTTP/1.1\r\nContent-Length: 3\r\n\r\nabc')))]);
    events.push(['ret', resultOf(p.execute(Buffer.from('POST / HTTP/1.1\r\nContent-Length: 3\r\n\r\ndef')))]);
    p.close();
    return events;
  },
  () => {
    const p = new HTTPParser();
    const out = [];
    for (const v of [new Uint8Array([71, 69, 84]), new DataView(new ArrayBuffer(2))]) {
      p.initialize(REQ, {});
      try { out.push(resultOf(p.execute(v))); } catch (e) { out.push(errorOf(e)); }
    }
    p.close();
    return out;
  },
  // A server and a client.
  async () => {
    const seen = [];
    const server = http.createServer((req, res) => {
      seen.push([req.method, req.url, req.httpVersion, maskHeaders(req.headers), maskRaw(req.rawHeaders), req.complete]);
      let body = '';
      req.setEncoding('latin1');
      req.on('data', (d) => { body += d; });
      req.on('end', () => {
        seen.push(['body', body, req.complete]);
        res.setHeader('X-Echo', body.length);
        res.setHeader('Set-Cookie', ['a=1', 'b=2']);
        res.end('got ' + body);
      });
    });
    const port = await listen(server);
    const r = await request({ port, host: '127.0.0.1', method: 'POST', path: '/echo?x=1', headers: { 'Content-Type': 'text/plain' } }, 'payload');
    await closeServer(server);
    return { seen, r };
  },
  async () => {
    const server = http.createServer((req, res) => {
      res.sendDate = false;
      if (req.url === '/chunked') {
        res.write('first');
        res.end('second');
      } else if (req.url === '/head') {
        res.setHeader('Content-Length', 10);
        res.end();
      } else if (req.url === '/204') {
        res.statusCode = 204;
        res.end();
      } else {
        res.end('hello');
      }
    });
    const port = await listen(server);
    const out = [];
    out.push(await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\n\r\n', untilResponses(1)));
    out.push(await raw(port, 'GET /chunked HTTP/1.1\r\nHost: a\r\n\r\n', (t) => t.endsWith('0\r\n\r\n')));
    out.push(await raw(port, 'HEAD /head HTTP/1.1\r\nHost: a\r\n\r\n', (t) => t.includes('\r\n\r\n')));
    out.push(await raw(port, 'GET /204 HTTP/1.1\r\nHost: a\r\n\r\n', (t) => t.includes('\r\n\r\n')));
    out.push(await raw(port, 'GET / HTTP/1.0\r\n\r\n'));
    out.push(await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n'));
    out.push(await raw(port, 'GET /1 HTTP/1.1\r\nHost: a\r\n\r\nGET /2 HTTP/1.1\r\nHost: a\r\n\r\nGET /3 HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n'));
    await closeServer(server);
    return out;
  },
  async () => {
    // Malformed requests: clientError and the default responses.
    const server = http.createServer((req, res) => res.end('unexpected'));
    const errors = [];
    server.on('clientError', (e, socket) => {
      errors.push(errorOf(e));
      if (e.code === 'HPE_INVALID_METHOD') socket.end('HTTP/1.1 400 Custom\r\nConnection: close\r\n\r\n');
      else socket.destroy();
    });
    const port = await listen(server);
    const out = [];
    out.push(await raw(port, 'GET / HTTP/1.1\r\nBad Header\r\n\r\n'));
    out.push(await raw(port, 'G\x01T / HTTP/1.1\r\n\r\n'));
    await closeServer(server);
    return { out, errors };
  },
  async () => {
    // No clientError listener: the server answers 400, 431 and 505 itself.
    const server = http.createServer({ maxHeaderSize: 200 }, (req, res) => res.end('ok'));
    const port = await listen(server);
    const out = [];
    out.push(await raw(port, 'GET / HTTP/1.1\r\nBad Header\r\n\r\n'));
    out.push(await raw(port, 'GET / HTTP/1.1\r\nX: ' + 'a'.repeat(300) + '\r\n\r\n'));
    out.push(await raw(port, 'GET / HTTP/2.0\r\n\r\n'));
    out.push(await raw(port, 'POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n'));
    await closeServer(server);
    return out;
  },
  async () => {
    // insecureHTTPParser on the server.
    const server = http.createServer({ insecureHTTPParser: true }, (req, res) => res.end(JSON.stringify(req.headers)));
    const port = await listen(server);
    const r = await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\nX: a\x01b\r\nConnection: close\r\n\r\n');
    await closeServer(server);
    return r;
  },
  async () => {
    // Expect: 100-continue.
    const events = [];
    const server = http.createServer((req, res) => res.end('final'));
    server.on('checkContinue', (req, res) => {
      events.push(['checkContinue', req.headers.expect]);
      res.writeContinue();
      req.resume();
      req.on('end', () => res.end('after continue'));
    });
    const port = await listen(server);
    const r = await new Promise((resolve) => {
      const out = [];
      const req = http.request({ port, host: '127.0.0.1', method: 'PUT', path: '/c', headers: { Expect: '100-continue' } });
      req.on('continue', () => { out.push('continue'); req.end('body'); });
      req.on('response', (res) => {
        out.push(res.statusCode);
        res.setEncoding('utf8');
        let b = '';
        res.on('data', (d) => { b += d; });
        res.on('end', () => { out.push(b); resolve(out); });
      });
      req.on('error', (e) => { out.push(errorOf(e)); resolve(out); });
    });
    await closeServer(server);
    return { events, r };
  },
  async () => {
    // 1xx informational responses: 102 and 103.
    const server = http.createServer((req, res) => {
      res.writeProcessing();
      res.writeEarlyHints({ link: '</style.css>; rel=preload; as=style' });
      res.end('done');
    });
    const port = await listen(server);
    const r = await request({ port, host: '127.0.0.1', path: '/' });
    const rawResponse = await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n');
    await closeServer(server);
    return { r, raw: rawResponse };
  },
  async () => {
    // Upgrade, on both sides.
    const events = [];
    const server = http.createServer((req, res) => res.end('no upgrade'));
    server.on('upgrade', (req, socket, head) => {
      events.push(['server upgrade', req.url, req.headers.upgrade, head.toString()]);
      socket.write('HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\nfirst frame');
      socket.on('data', (d) => { events.push(['server data', d.toString()]); socket.end(); });
    });
    const port = await listen(server);
    await new Promise((resolve) => {
      const req = http.request({ port, host: '127.0.0.1', path: '/up', headers: { Connection: 'Upgrade', Upgrade: 'echo' } });
      req.on('upgrade', (res, socket, head) => {
        events.push(['client upgrade', res.statusCode, res.headers.upgrade, head.toString()]);
        socket.write('reply');
        socket.on('end', () => { events.push(['client end']); resolve(); });
        socket.resume();
      });
      req.on('error', (e) => { events.push(errorOf(e)); resolve(); });
      req.end();
    });
    await closeServer(server);
    return events;
  },
  async () => {
    // CONNECT.
    const events = [];
    const server = http.createServer((req, res) => res.end('no'));
    server.on('connect', (req, socket, head) => {
      events.push(['server connect', req.method, req.url, head.toString()]);
      socket.end('HTTP/1.1 200 Connection Established\r\n\r\ntunnel data');
    });
    const port = await listen(server);
    await new Promise((resolve) => {
      const req = http.request({ port, host: '127.0.0.1', method: 'CONNECT', path: 'example.com:443' });
      req.on('connect', (res, socket, head) => {
        events.push(['client connect', res.statusCode, res.statusMessage, head.toString()]);
        socket.on('data', (d) => events.push(['client data', d.toString()]));
        socket.on('end', () => { events.push(['client end']); resolve(); });
      });
      req.on('error', (e) => { events.push(errorOf(e)); resolve(); });
      req.end();
    });
    await closeServer(server);
    return events;
  },
  async () => {
    // Trailers in a chunked request and response.
    const seen = [];
    const server = http.createServer((req, res) => {
      req.resume();
      req.on('end', () => {
        seen.push([req.trailers, req.rawTrailers]);
        res.setHeader('Trailer', 'X-Sum');
        res.write('a');
        res.addTrailers({ 'X-Sum': '42' });
        res.end('b');
      });
    });
    const port = await listen(server);
    const r = await raw(port, 'POST / HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n3\r\nabc\r\n0\r\nX-Check: yes\r\nX-Other: 1\r\n\r\n');
    const c = await request({ port, host: '127.0.0.1', path: '/' });
    await closeServer(server);
    return { seen, r, c };
  },
  async () => {
    // The client reads malformed and cut responses.
    const replies = [
      'HTTP/1.1 2000 OK\r\n\r\n',
      'garbage\r\n\r\n',
      'HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nshort',
      'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nab',
      'HTTP/1.1 200 OK\r\n\r\nuntil close',
      '',
      'HTTP/1.1 200 OK\r\nX: a\x01b\r\nContent-Length: 0\r\n\r\n',
    ];
    let next = 0;
    const server = net.createServer((s) => {
      s.on('error', () => {});
      s.once('data', () => {
        const reply = replies[next++];
        if (reply === '') s.destroy(); else s.end(reply);
      });
    });
    const port = await listen(server);
    const out = [];
    for (let i = 0; i < replies.length; i++) {
      out.push(await request({ port, host: '127.0.0.1', path: '/' + i, agent: false }));
    }
    out.push(await request({ port: 1, host: '127.0.0.1', path: '/', agent: false }).then((r) => r.events.map((e) => [e[0], e[1].code, e[1].message.replace(/:\d+$/, '')])));
    await new Promise((resolve) => server.close(resolve));
    return out;
  },
  async () => {
    // A keep-alive agent reuses its socket.
    const server = http.createServer((req, res) => res.end(req.url));
    const port = await listen(server);
    const agent = new http.Agent({ keepAlive: true, maxSockets: 1 });
    const out = [];
    for (const path of ['/a', '/b', '/c']) {
      out.push(await new Promise((resolve) => {
        const req = http.get({ port, host: '127.0.0.1', path, agent }, (res) => {
          res.setEncoding('utf8');
          let b = '';
          res.on('data', (d) => { b += d; });
          res.on('end', () => resolve([b, req.reusedSocket, res.headers.connection, res.headers['keep-alive']]));
        });
      }));
      await delay(10);
    }
    const name = agent.getName({ port, host: '127.0.0.1' }).replace(String(port), '<port>');
    const free = Object.keys(agent.freeSockets).length;
    agent.destroy();
    await closeServer(server);
    return { out, name, free };
  },
  async () => {
    // Requests on other connections are answered while one waits.
    const order = [];
    let release;
    const server = http.createServer((req, res) => {
      order.push('start ' + req.url);
      if (req.url === '/hang') {
        release = () => { order.push('release'); res.end('late'); };
        return;
      }
      res.end('fast');
    });
    const port = await listen(server);
    const hang = request({ port, host: '127.0.0.1', path: '/hang', agent: false });
    await delay(20);
    const fast = await request({ port, host: '127.0.0.1', path: '/fast', agent: false });
    order.push('fast answered ' + fast.body);
    release();
    const late = await hang;
    order.push('hang answered ' + late.body);
    await closeServer(server);
    return order;
  },
  async () => {
    // Timeouts: the connections list's expired() and the 408 response.
    const server = http.createServer({ headersTimeout: 200, requestTimeout: 400, connectionsCheckingInterval: 50 }, (req, res) => {
      req.resume();
      req.on('end', () => res.end('ok'));
    });
    const port = await listen(server);
    const out = [];
    out.push(await raw(port, ['GET / HTTP/1.1\r\nHost: a\r\n']));
    out.push(await raw(port, ['POST / HTTP/1.1\r\nHost: a\r\nContent-Length: 10\r\n\r\nabc']));
    out.push(await raw(port, ['GET / HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n']));
    await closeServer(server);
    return out;
  },
  async () => {
    // closeIdleConnections and closeAllConnections.
    const server = http.createServer((req, res) => {
      if (req.url === '/wait') return;
      res.end('idle after this');
    });
    const port = await listen(server);
    const events = [];
    const idle = net.connect(port, '127.0.0.1');
    const busy = net.connect(port, '127.0.0.1');
    idle.on('close', () => events.push('idle closed'));
    busy.on('close', () => events.push('busy closed'));
    idle.on('error', () => {});
    busy.on('error', () => {});
    idle.write('GET / HTTP/1.1\r\nHost: a\r\n\r\n');
    busy.write('GET /wait HTTP/1.1\r\nHost: a\r\n\r\n');
    await delay(100);
    server.closeIdleConnections();
    await delay(100);
    events.push('after closeIdleConnections');
    server.closeAllConnections();
    await delay(100);
    events.push('after closeAllConnections');
    await new Promise((resolve) => server.close(resolve));
    return events;
  },
  async () => {
    // maxHeadersCount on the server and the client.
    const server = http.createServer((req, res) => {
      res.setHeader('A', '1');
      res.setHeader('B', '2');
      res.setHeader('C', '3');
      res.end(JSON.stringify([req.rawHeaders.length, Object.keys(req.headers)]));
    });
    server.maxHeadersCount = 2;
    const port = await listen(server);
    const r = await new Promise((resolve) => {
      const req = http.request({ port, host: '127.0.0.1', path: '/', headers: { One: 1, Two: 2, Three: 3 }, maxHeadersCount: 2 }, (res) => {
        let b = '';
        res.on('data', (d) => { b += d; });
        res.on('end', () => resolve([b, res.rawHeaders.length, Object.keys(res.headers)]));
      });
      req.end();
    });
    await closeServer(server);
    return r;
  },
  async () => {
    // A large body, in and out.
    const big = Buffer.alloc(300 * 1024);
    for (let i = 0; i < big.length; i++) big[i] = (i * 7) & 255;
    const server = http.createServer((req, res) => {
      let n = 0;
      let sum = 0;
      req.on('data', (d) => { n += d.length; for (const b of d) sum = (sum + b) % 65521; });
      req.on('end', () => {
        res.setHeader('X-Received', n + ' ' + sum);
        res.end(big);
      });
    });
    const port = await listen(server);
    const r = await new Promise((resolve) => {
      const req = http.request({ port, host: '127.0.0.1', method: 'POST', path: '/big' }, (res) => {
        let n = 0;
        let sum = 0;
        res.on('data', (d) => { n += d.length; for (const b of d) sum = (sum + b) % 65521; });
        res.on('end', () => resolve([res.headers['x-received'], res.headers['content-length'], n, sum]));
      });
      req.write(big.subarray(0, 100000));
      setTimeout(() => req.end(big.subarray(100000)), 10);
    });
    await closeServer(server);
    return r;
  },
  async () => {
    // Response headers: writeHead forms, getters and errors.
    const out = [];
    const server = http.createServer((req, res) => {
      res.sendDate = false;
      if (req.url === '/array') {
        res.writeHead(201, 'Made', [['X-A', '1'], ['X-B', ['2', '3']], ['Content-Length', '2']]);
        res.end('ok');
        return;
      }
      if (req.url === '/flat') {
        res.writeHead(202, ['X-Flat', 'a', 'X-Flat', 'b', 'Content-Length', '1']);
        res.end('z');
        return;
      }
      res.setHeader('X-Multi', ['a', 'b']);
      res.appendHeader('X-Multi', 'c');
      out.push([res.getHeader('x-multi'), res.getHeaderNames(), res.hasHeader('X-MULTI'), res.headersSent]);
      res.removeHeader('x-multi');
      out.push([res.getHeaders(), res.headersSent]);
      try { res.setHeader('Bad Name', 1); } catch (e) { out.push(errorOf(e)); }
      try { res.setHeader('X', 'a\nb'); } catch (e) { out.push(errorOf(e)); }
      try { res.setHeader('X', undefined); } catch (e) { out.push(errorOf(e)); }
      res.writeHead(200, { 'Content-Type': 'text/plain' });
      out.push(res.headersSent);
      try { res.setHeader('Late', 1); } catch (e) { out.push(errorOf(e)); }
      res.end('done');
    });
    const port = await listen(server);
    out.push(await raw(port, 'GET /array HTTP/1.1\r\nHost: a\r\n\r\n', untilResponses(1)));
    out.push(await raw(port, 'GET /flat HTTP/1.1\r\nHost: a\r\n\r\n', untilResponses(1)));
    out.push(await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\nConnection: close\r\n\r\n'));
    await closeServer(server);
    return out;
  },
  () => {
    const out = [];
    for (const [name, value] of [['ok', 'v'], ['bad name', 'v'], ['', 'v'], ['x', 'a\rb'], ['x', 'Ā'], ['x', undefined]]) {
      try { http.validateHeaderName(name); out.push('name ok'); } catch (e) { out.push(errorOf(e)); }
      try { http.validateHeaderValue(name, value); out.push('value ok'); } catch (e) { out.push(errorOf(e)); }
    }
    out.push([http.isValidHeaderName('a-b'), http.isValidHeaderName('a b'), http.isValidHeaderValue('x'), http.isValidHeaderValue('\n')]);
    return out;
  },
  () => {
    const out = [];
    for (const options of [{ method: 'BAD METHOD' }, { path: '/a b' }, { headers: { 'x\n': '1' } }, { protocol: 'https:' }, { insecureHTTPParser: 1 }, { maxHeaderSize: -1 }, { joinDuplicateHeaders: 'yes' }]) {
      try {
        const req = http.request({ host: '127.0.0.1', port: 1, ...options });
        req.on('error', () => {});
        req.destroy();
        out.push('created');
      } catch (e) {
        out.push(errorOf(e));
      }
    }
    return out;
  },
  async () => {
    // joinDuplicateHeaders, and headers that are kept once.
    const server = http.createServer({ joinDuplicateHeaders: true }, (req, res) => {
      res.end(JSON.stringify(req.headers));
    });
    const port = await listen(server);
    const r = await raw(port, 'GET / HTTP/1.1\r\nHost: a\r\nHost: b\r\nX-D: 1\r\nX-D: 2\r\nCookie: a=1\r\nCookie: b=2\r\nUser-Agent: u1\r\nUser-Agent: u2\r\nConnection: close\r\n\r\n');
    await closeServer(server);
    return r;
  },
  async () => {
    // The server's properties and a server that is not listening.
    const server = http.createServer();
    const before = [server.listening, server.headersTimeout, server.requestTimeout, server.keepAliveTimeout, server.maxHeadersCount, server.maxRequestsPerSocket, server.timeout];
    const port = await listen(server);
    const during = [server.listening, typeof port];
    await closeServer(server);
    return { before, during, after: server.listening };
  },
  async () => {
    // maxRequestsPerSocket.
    const server = http.createServer((req, res) => res.end(req.url));
    server.maxRequestsPerSocket = 2;
    const port = await listen(server);
    const r = await raw(port, 'GET /1 HTTP/1.1\r\nHost: a\r\n\r\nGET /2 HTTP/1.1\r\nHost: a\r\n\r\nGET /3 HTTP/1.1\r\nHost: a\r\n\r\n');
    await closeServer(server);
    return r;
  },
  async () => {
    // A response that the handler destroys, and a request aborted by the client.
    const events = [];
    const server = http.createServer((req, res) => {
      req.on('aborted', () => events.push('server aborted'));
      req.on('close', () => events.push('server req close'));
      res.on('close', () => events.push('server res close ' + res.writableFinished));
      if (req.url === '/destroy') res.destroy();
    });
    const port = await listen(server);
    const a = await request({ port, host: '127.0.0.1', path: '/destroy', agent: false });
    await new Promise((resolve) => {
      const req = http.get({ port, host: '127.0.0.1', path: '/wait', agent: false });
      req.on('error', (e) => { events.push('client ' + e.code + ' ' + e.message); });
      req.on('close', () => { events.push('client close'); resolve(); });
      setTimeout(() => req.destroy(), 50);
    });
    await delay(50);
    await closeServer(server);
    return { a, events: events.sort() };
  },
  async () => {
    // Requests made from a URL string and from URL objects, with options.
    const server = http.createServer((req, res) => {
      res.end([req.method, req.url, req.headers.authorization, mask(req.headers.host)].join(' '));
    });
    const port = await listen(server);
    const base = 'http://user:pa%20ss@127.0.0.1:' + port;
    const send = (...args) => new Promise((resolve) => {
      const req = http.request(...args, (res) => {
        let b = '';
        res.on('data', (d) => { b += d; });
        res.on('end', () => resolve(b));
      });
      req.on('error', (e) => resolve(errorOf(e)));
      req.end();
    });
    const out = [];
    out.push(await send(base + '/a?b=1', { method: 'POST' }));
    out.push(await send(new URL(base + '/c'), { method: 'PUT', path: '/override' }));
    out.push(await send(new URL(base + '/d')));
    out.push(await send({ __proto__: null, host: '127.0.0.1', port, path: '/null-prototype' }));
    await closeServer(server);
    return out;
  },
  () => {
    // websocketMask and websocketUnmask, over the buffer binding's mask.
    const out = [];
    const src = Buffer.from('hello websocket frame payload!!');
    const key = Buffer.from([1, 2, 3, 4]);
    const dst = Buffer.alloc(src.length + 3);
    http.websocketMask(src, key, dst, 3, src.length);
    out.push(dst.toString('hex'));
    const copy = Buffer.from(dst.subarray(3));
    http.websocketUnmask(copy, key);
    out.push(copy.toString());
    const overlap = Buffer.from('0123456789abcdef');
    http.websocketMask(overlap.subarray(0, 10), new Uint8Array([9, 8, 7, 6]), overlap, 2, 10);
    out.push(overlap.toString('hex'));
    const behind = Buffer.from('0123456789abcdef');
    http.websocketMask(behind.subarray(4, 14), new DataView(new ArrayBuffer(4)), behind, 0, 10);
    out.push(behind.toString('hex'));
    const words = new Uint16Array([0x4142, 0x4344, 0x4546]);
    http.websocketUnmask(words, new Uint16Array([0x0102, 0x0304]));
    out.push(Array.from(words));
    for (const args of [[src, Buffer.alloc(3), dst, 0, 1], [src, key, dst, 0, src.length + 10], [src, key, dst, -1, 1], ['x', key, dst, 0, 1], [src, key, dst, 10, src.length], [src, key, 'y', 0, 1], [src, key, dst, 0.5, 1]]) {
      try { http.websocketMask(...args); out.push('ok'); } catch (e) { out.push(errorOf(e)); }
    }
    for (const args of [[src, 'abcd'], [{}, key]]) {
      try { http.websocketUnmask(...args); out.push('ok'); } catch (e) { out.push(errorOf(e)); }
    }
    return out;
  },
];

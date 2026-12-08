'use strict';
// fetch() differential cases: the request a server receives and the
// response a script gets, for the headers HTTP-network-or-cache fetch adds
// (Accept-Encoding, the cache modes'), the content codings fetch removes
// from bodies, and aborting after the response arrived. Each case starts a
// server with node's http module on 127.0.0.1, fetches from it and closes
// it. One case per entry; a case returns a promise of its result, which
// ../buffer/run.js serializes.
const http = require('http');
const net = require('net');
const zlib = require('zlib');

const plain = Buffer.from('hello, content codings. '.repeat(8));
const gzipped = zlib.gzipSync(plain);
// The same with the gzip header's OS byte, which zlib sets from the
// platform, fixed: cases that return the encoded bytes are the same
// everywhere.
const gzippedAnyOS = Buffer.from(gzipped);
gzippedAnyOS[9] = 255;

// serve starts a server whose requests handler answers, calls client with
// its origin, and closes the server once client's promise settles.
function serve(handler, client) {
  return new Promise((resolve, reject) => {
    const server = http.createServer(handler);
    server.listen(0, '127.0.0.1', () => {
      const origin = 'http://127.0.0.1:' + server.address().port;
      Promise.resolve(origin).then(client).then((result) => {
        server.close();
        resolve(result);
      }, (error) => {
        server.close();
        reject(error);
      });
    });
  });
}

// rawServe answers each request with the bytes response, on a connection
// it then closes, so that the server's field lines are exactly these.
function rawServe(response, client) {
  return new Promise((resolve, reject) => {
    const server = net.createServer((socket) => {
      let head = '';
      socket.on('error', () => {});
      socket.on('data', (chunk) => {
        head += chunk.toString('latin1');
        if (head.includes('\r\n\r\n')) socket.end(response);
      });
    });
    server.listen(0, '127.0.0.1', () => {
      const origin = 'http://127.0.0.1:' + server.address().port;
      Promise.resolve(origin).then(client).then((result) => {
        server.close();
        resolve(result);
      }, (error) => {
        server.close();
        reject(error);
      });
    });
  });
}

// echoRequest answers with the request's header fields that name, as JSON.
function echoRequest(names) {
  return function handler(req, res) {
    const seen = names.map((name) => [name, req.headers[name] === undefined ? null : req.headers[name]]);
    const body = Buffer.from(JSON.stringify(seen));
    res.setHeader('content-length', body.length);
    res.end(body);
  };
}

// socketServe calls handler with each connection once its request's head
// arrived, calls client with the server's origin and port, and closes the
// server once client's promise settles.
function socketServe(handler, client) {
  return new Promise((resolve, reject) => {
    const server = net.createServer((socket) => {
      let head = '';
      socket.on('error', () => {});
      socket.on('data', function onData(chunk) {
        head += chunk.toString('latin1');
        if (!head.includes('\r\n\r\n')) return;
        socket.removeListener('data', onData);
        handler(socket);
      });
    });
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      Promise.resolve().then(() => client('http://127.0.0.1:' + port, port)).then((result) => {
        server.close();
        resolve(result);
      }, (error) => {
        server.close();
        reject(error);
      });
    });
  });
}

// networkError describes a network error: its name and message, and its
// cause's constructor, message and own properties in order. The port the
// case used is masked, a system error's errno is compared with its code
// (the values differ between platforms), and a socket property (undici's
// connection info) is only noted. The engines' own properties are left out:
// V8's stack, and JSC's line, column and sourceURL.
function networkError(e, port) {
  if (e === null || typeof e !== 'object') return ['thrown', String(e)];
  const cause = e.cause;
  if (cause === null || typeof cause !== 'object') return [e.name, e.message, cause === undefined ? null : String(cause)];
  const mask = (value) => typeof value === 'string' && port !== undefined ? value.split(':' + port).join(':PORT') : value;
  const props = [];
  for (const key of Object.getOwnPropertyNames(cause)) {
    if (['stack', 'message', 'line', 'column', 'sourceURL'].includes(key)) continue;
    const value = cause[key];
    if (key === 'errno') props.push([key, require('util').getSystemErrorName(value) === cause.code]);
    else if (key === 'port') props.push([key, value === port ? 'PORT' : value]);
    else if (key === 'socket') props.push([key, typeof value]);
    else props.push([key, mask(value)]);
  }
  return [e.name, e.message, cause.constructor.name, mask(cause.message), props];
}

// failure fetches url and describes the network error it rejects with, or
// the one reading the body errors with.
async function failure(url, init, port) {
  let response;
  try {
    response = await fetch(url, init);
  } catch (e) {
    return ['fetch rejected', networkError(e, port)];
  }
  try {
    return [response.status, latin1(new Uint8Array(await response.arrayBuffer()))];
  } catch (e) {
    return [response.status, 'body errored', networkError(e, port)];
  }
}

// latin1 is the string of a body's bytes, one character per byte.
function latin1(bytes) {
  let text = '';
  for (let i = 0; i < bytes.length; i++) text += String.fromCharCode(bytes[i]);
  return text;
}

function errorInfo(e) {
  if (e === null || typeof e !== 'object') return ['thrown', String(e)];
  const info = [e.name, e.message];
  const cause = e.cause;
  if (cause !== undefined) {
    info.push(cause === null || typeof cause !== 'object' ? ['cause', String(cause)]
      : [cause.name, cause.message, cause.code === undefined ? null : cause.code, cause.errno === undefined ? null : cause.errno]);
  }
  return info;
}

// coded fetches a response whose Content-Encoding field lines are codings
// and whose body is body, and returns its status, its Content-Encoding and
// Content-Length, and its body or the error reading it gave.
function coded(codings, body, init) {
  function handler(req, res) {
    if (codings.length !== 0) res.setHeader('content-encoding', codings);
    if (req.url === '/no-content') {
      res.writeHead(204);
      res.end();
      return;
    }
    res.setHeader('content-length', body.length);
    res.end(body);
  }
  return serve(handler, (origin) => fetchInfo(origin + ((init && init.path) || '/'), init));
}

// fetchInfo fetches url and returns the response's status, its
// Content-Encoding and Content-Length, and its body or the error reading it
// gave.
async function fetchInfo(url, init) {
  let response;
  try {
    response = await fetch(url, init);
  } catch (e) {
    return ['fetch rejected', errorInfo(e)];
  }
  const info = [response.status, response.headers.get('content-encoding'), response.headers.get('content-length')];
  try {
    info.push(latin1(new Uint8Array(await response.arrayBuffer())));
  } catch (e) {
    info.push(['body errored', errorInfo(e)]);
  }
  return info;
}

const cases = [];
const add = (fn) => cases.push(fn);

// 0: the header fields fetch sends of its own (user-agent aside, whose value
// names the runtime).
add(() => serve((req, res) => {
  const names = Object.keys(req.headers).filter((name) => name !== 'host' && name !== 'connection' && name !== 'user-agent').sort();
  res.end(JSON.stringify(names));
}, (origin) => fetch(origin).then((response) => response.json())));

// 1: their values.
add(() => serve(echoRequest(['accept', 'accept-encoding', 'accept-language']),
  (origin) => fetch(origin).then((response) => response.json())));

// 2: Accept-Encoding for a HEAD request, a Range request (identity, after
// the script's own value), and one that names its own.
add(() => serve((req, res) => {
  res.setHeader('x-accept-encoding', String(req.headers['accept-encoding']));
  res.end();
}, async (origin) => {
  const inits = [
    { method: 'HEAD' },
    { headers: { range: 'bytes=0-1' } },
    { headers: { range: 'bytes=0-1', 'accept-encoding': 'br' } },
    { headers: { 'accept-encoding': 'compress' } },
  ];
  const seen = [];
  for (const init of inits) {
    const response = await fetch(origin, init);
    seen.push(response.headers.get('x-accept-encoding'));
  }
  return seen;
}));

// 3: Cache-Control and Pragma for each cache mode, for a conditional
// request in the default mode, and over the script's own.
add(() => serve(echoRequest(['cache-control', 'pragma']), async (origin) => {
  const inits = [
    { cache: 'default' },
    { cache: 'no-store' },
    { cache: 'reload' },
    { cache: 'no-cache' },
    { cache: 'force-cache' },
    { headers: { 'if-none-match': '"v1"' } },
    { headers: { 'if-modified-since': 'Thu, 01 Jan 2026 00:00:00 GMT' } },
    { cache: 'force-cache', headers: { 'if-match': '"v1"' } },
    { cache: 'no-cache', headers: { 'cache-control': 'max-age=5' } },
    { cache: 'no-store', headers: { pragma: 'x' } },
  ];
  const seen = [];
  for (const init of inits) {
    const response = await fetch(origin, init);
    seen.push(await response.json());
  }
  return seen;
}));

// 4: a request that may only use the HTTP cache, which there is none of.
add(() => serve(echoRequest([]), (origin) => fetch(origin, { cache: 'only-if-cached', mode: 'same-origin' })
  .then((response) => ['fulfilled', response.status], errorInfo)));

// 5-13: codings fetch removes from bodies, with the headers as they arrived.
add(() => coded(['gzip'], gzipped));
add(() => coded(['x-gzip'], gzipped));
add(() => coded(['GZIP'], gzipped));
add(() => coded(['deflate'], zlib.deflateSync(plain)));
add(() => coded(['deflate'], zlib.deflateRawSync(plain)));
add(() => coded(['br'], zlib.brotliCompressSync(plain)));
// The server deflated, then gzipped: fetch removes gzip first.
add(() => coded(['deflate, gzip'], zlib.gzipSync(zlib.deflateSync(plain))));
// The same in two field lines, which fetch's Headers combine.
add(() => {
  const body = zlib.gzipSync(zlib.deflateSync(plain));
  const head = 'HTTP/1.1 200 OK\r\ncontent-encoding: deflate\r\ncontent-encoding: gzip\r\n' +
    'content-length: ' + body.length + '\r\nconnection: close\r\n\r\n';
  return rawServe(Buffer.concat([Buffer.from(head, 'latin1'), body]), (origin) => fetchInfo(origin));
});
// Two gzip members, then zeros, which gunzip takes for padding.
add(() => coded(['gzip'], Buffer.concat([zlib.gzipSync(plain.subarray(0, 50)), zlib.gzipSync(plain.subarray(50)), Buffer.alloc(3)])));

// 14-17: codings fetch does not remove leave the body as it arrived.
add(() => coded(['compress'], gzippedAnyOS));
add(() => coded(['identity'], plain));
add(() => coded(['gzip,'], gzippedAnyOS));
add(() => coded(['gzip, compress'], gzippedAnyOS));

// 18: zstd, which node's fetch removes (hello, zstd).
add(() => coded(['zstd'], Buffer.from('28b52ffd200b59000068656c6c6f2c207a737464', 'hex')));

// 19-21: a body that ends early decodes as far as it goes; one that does not
// decode, or has bytes after its gzip member that are not another one,
// errors.
add(() => coded(['gzip'], gzipped.subarray(0, gzipped.length - 6)));
add(() => coded(['gzip'], Buffer.from('not gzip at all')));
add(() => coded(['gzip'], Buffer.concat([gzipped, Buffer.from('xyz')])));

// 22: more than five codings is a network error.
add(() => coded(['gzip, gzip, gzip, gzip, gzip, gzip'], gzipped));

// 23-24: a HEAD request's and a 204's codings stay; there is no body.
add(() => coded(['gzip'], gzipped, { method: 'HEAD' }));
add(() => coded(['gzip'], Buffer.alloc(0), { path: '/no-content' }));

// 25: aborting after the response arrived errors the body with the
// signal's reason; once the body is done, aborting changes nothing.
add(() => {
  let release;
  const held = new Promise((resolve) => { release = resolve; });
  return serve((req, res) => {
    if (req.url === '/done') {
      res.end('whole');
      return;
    }
    res.write('first');
    held.then(() => res.end());
  }, async (origin) => {
    const controller = new AbortController();
    const response = await fetch(origin + '/slow', { signal: controller.signal });
    const reader = response.body.getReader();
    const first = await reader.read();
    controller.abort();
    const out = [latin1(first.value)];
    try {
      await reader.read();
      out.push('read after abort fulfilled');
    } catch (e) {
      out.push(errorInfo(e));
    }
    release();
    const done = new AbortController();
    const whole = await fetch(origin + '/done', { signal: done.signal });
    const text = await whole.text();
    done.abort();
    out.push(text);
    return out;
  });
});

// 26-27: aborting errors the body when all of it arrived but none was read,
// and when part of it was read.
add(() => serve((req, res) => res.end('small body'), async (origin) => {
  const controller = new AbortController();
  const response = await fetch(origin, { signal: controller.signal });
  await new Promise((resolve) => setTimeout(resolve, 100));
  controller.abort();
  try {
    return ['text fulfilled', await response.text()];
  } catch (e) {
    return errorInfo(e);
  }
}));
add(() => serve((req, res) => res.end(Buffer.alloc(200000, 97)), async (origin) => {
  const controller = new AbortController();
  const response = await fetch(origin, { signal: controller.signal });
  const reader = response.body.getReader();
  await reader.read();
  await new Promise((resolve) => setTimeout(resolve, 100));
  controller.abort();
  try {
    for (;;) {
      const result = await reader.read();
      if (result.done) return 'read to the end';
    }
  } catch (e) {
    return errorInfo(e);
  }
}));

// 28: a body cancelled, or aborted, after its response arrived still gets
// its resource timing entry.
add(() => {
  let release;
  const held = new Promise((resolve) => { release = resolve; });
  return serve((req, res) => {
    res.write('first');
    held.then(() => res.end());
  }, async (origin) => {
    const cancelled = await fetch(origin + '/timing-cancel');
    const reader = cancelled.body.getReader();
    await reader.read();
    await reader.cancel();
    const controller = new AbortController();
    const aborted = await fetch(origin + '/timing-abort', { signal: controller.signal });
    await aborted.body.getReader().read();
    controller.abort();
    release();
    await new Promise((resolve) => setTimeout(resolve, 200));
    return performance.getEntriesByType('resource').map((entry) => new URL(entry.name).pathname)
      .filter((path) => path.startsWith('/timing-')).sort();
  });
});

// 29: a bad port blocks a fetch, and a redirect to one; a manual redirect
// only names it. Port 0 is in the standard's list, not in undici's.
add(() => serve((req, res) => {
  res.writeHead(302, { location: 'http://127.0.0.1:25/' });
  res.end();
}, async (origin) => {
  // What stopped a fetch: the bad port, or the code of the error that
  // connecting gave.
  const outcome = (e) => {
    const cause = e.cause !== null && typeof e.cause === 'object' ? e.cause : null;
    if ((cause ? cause.message : e.message) === 'bad port') return [e.name, 'bad port'];
    return [e.name, cause && cause.code !== undefined ? cause.code : 'other'];
  };
  const out = [];
  for (const port of [0, 1, 25, 6000, 10080]) {
    try {
      await fetch('http://127.0.0.1:' + port + '/');
      out.push([port, 'fulfilled']);
    } catch (e) {
      out.push([port, outcome(e)]);
    }
  }
  try {
    await fetch(origin);
    out.push(['redirect', 'fulfilled']);
  } catch (e) {
    out.push(['redirect', outcome(e)]);
  }
  const manual = await fetch(origin, { redirect: 'manual' });
  out.push(['manual', manual.status, manual.headers.get('location')]);
  return out;
}));

// 30: connecting is refused: the cause is net's error for connect.
add(() => new Promise((resolve) => {
  const probe = net.createServer();
  probe.listen(0, '127.0.0.1', () => {
    const port = probe.address().port;
    probe.close(() => resolve(failure('http://127.0.0.1:' + port + '/', undefined, port)));
  });
}));

// 31-32: the server closes the connection before the response, and after
// part of the body: undici's SocketError.
add(() => socketServe((socket) => socket.destroy(), (origin, port) => failure(origin + '/', undefined, port)));
add(() => socketServe((socket) => socket.end('HTTP/1.1 200 OK\r\ncontent-length: 100\r\n\r\nfirst'),
  (origin, port) => failure(origin + '/', undefined, port)));

// 33: a request is redirected 20 times at most; redirect "error" makes a
// redirect a network error, and a redirect must be to an HTTP(S) URL.
add(() => serve((req, res) => {
  const url = new URL(req.url, 'http://localhost');
  const to = url.searchParams.get('to');
  const n = Number(url.searchParams.get('n'));
  if (to !== null || n > 0) {
    res.writeHead(302, { location: to !== null ? to : '/?n=' + (n - 1) });
    res.end();
    return;
  }
  res.end('done');
}, async (origin) => {
  const port = Number(new URL(origin).port);
  const out = [];
  for (const n of [20, 21]) out.push([n, await failure(origin + '/?n=' + n, undefined, port)]);
  out.push(['error', await failure(origin + '/?n=1', { redirect: 'error' }, port)]);
  for (const to of ['ftp://127.0.0.1/', 'data:,x', 'about:blank']) {
    out.push([to, await failure(origin + '/?to=' + encodeURIComponent(to), undefined, port)]);
  }
  return out;
}));

// 34: the schemes fetch does not fetch, and a data: URL that does not parse.
add(async () => {
  const out = [];
  for (const url of ['ftp://127.0.0.1/', 'file:///nonexistent', 'about:blank', 'data:text/plain', 'ws://127.0.0.1/']) {
    out.push([url, await failure(url)]);
  }
  return out;
});

// 35: a blob: URL's network errors: a query, a method other than GET, a
// range that does not parse or starts past the end, a revoked URL. An
// empty query is part of the URL the Blob URL store is keyed by.
add(async () => {
  const url = URL.createObjectURL(new Blob(['abc']));
  const out = [];
  out.push(['query', await failure(url + '?x')]);
  out.push(['empty query', await failure(url + '?')]);
  out.push(['POST', await failure(url, { method: 'POST' })]);
  out.push(['past the end', await failure(url, { headers: { range: 'bytes=5-' } })]);
  out.push(['not a range', await failure(url, { headers: { range: 'bytes=x' } })]);
  URL.revokeObjectURL(url);
  out.push(['revoked', await failure(url)]);
  return out;
});

// 36: aborting after the body's last bytes were read: the body closed when
// they were read, and stays closed.
add(() => serve((req, res) => res.end('small body'), async (origin) => {
  const out = [];
  for (const mode of ['default', 'byob']) {
    const controller = new AbortController();
    const response = await fetch(origin, { signal: controller.signal });
    await new Promise((resolve) => setTimeout(resolve, 100));
    const reader = mode === 'byob' ? response.body.getReader({ mode: 'byob' }) : response.body.getReader();
    const first = await (mode === 'byob' ? reader.read(new Uint8Array(100)) : reader.read());
    controller.abort();
    try {
      const next = await (mode === 'byob' ? reader.read(new Uint8Array(100)) : reader.read());
      out.push([mode, latin1(first.value), 'read', next.done]);
    } catch (e) {
      out.push([mode, latin1(first.value), errorInfo(e)]);
    }
  }
  return out;
}));

module.exports = cases;

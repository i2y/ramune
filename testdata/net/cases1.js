'use strict';
const net = require('net');
const fs = require('fs');
const os = require('os');
const path = require('path');

function once(ee, name) { return new Promise((resolve) => ee.once(name, (...a) => resolve(a))); }
const util = require('util');
// A libuv error number by name, which is the same on every platform.
function errname(n) { return typeof n === 'number' && n < 0 ? util.getSystemErrorName(n) : n; }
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
      else s += v === null ? 'null' : typeof v;
    } else {
      s += 'a' + (d.get ? ' get' + JSON.stringify(d.get.name) : '') + (d.set ? ' set' + JSON.stringify(d.set.name) : '');
    }
    return s;
  });
}
// A temporary directory for pipes, whose names must stay short.
function pipeDir() { return fs.mkdtempSync(path.join(os.tmpdir(), 'rn-')); }
// A TCP server on 127.0.0.1 that keeps its sockets, for cases that must
// destroy them to close it.
function keptServer(options, onSocket) {
  const sockets = [];
  const server = net.createServer(options, (s) => { sockets.push(s); s.on('error', () => {}); onSocket(s); });
  server.closeAll = (cb) => { for (const s of sockets) s.destroy(); server.close(cb); };
  return server;
}
function errorOf(e) {
  return { name: e.name, code: e.code, errno: errname(e.errno), syscall: e.syscall, address: e.address, port: typeof e.port === 'number' ? 'port' : e.port, message: String(e.message).replace(/\d{4,5}$/, 'port') };
}
function tcpEcho(body, serverOptions, socketOptions) {
  return new Promise((resolve) => {
    const out = [];
    const server = net.createServer(serverOptions || {}, (s) => {
      out.push('connection');
      s.on('data', (d) => { out.push('server data'); s.write(d); });
      s.on('end', () => out.push('server end'));
      s.on('error', (e) => out.push('server error ' + e.code));
    });
    server.on('error', (e) => resolve(['server error', errorOf(e)]));
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      const c = net.createConnection({ port, host: '127.0.0.1', ...(socketOptions || {}) }, () => {
        out.push('connect');
        body(c, () => {
          c.on('close', (hadError) => {
            out.push('close ' + hadError);
            server.close(() => resolve(out));
          });
        });
      });
      c.on('data', (d) => out.push('client data ' + d.length));
      c.on('end', () => out.push('client end'));
      c.on('error', (e) => out.push('client error ' + e.code));
    });
  });
}

module.exports = [
  () => ({
    exports: Object.keys(net),
    ip: [net.isIP('127.0.0.1'), net.isIP('::1'), net.isIP('example.com'), net.isIPv4('01.2.3.4'), net.isIPv4('255.255.255.255'), net.isIPv6('2001:db8::1'), net.isIPv6('::ffff:127.0.0.1'), net.isIPv6('1::2::3')],
    defaults: [net.getDefaultAutoSelectFamily(), net.getDefaultAutoSelectFamilyAttemptTimeout()],
  }),
  () => {
    const b = new net.BlockList();
    b.addAddress('10.0.0.1');
    b.addRange('192.168.1.1', '192.168.1.10');
    b.addSubnet('2001:db8::', 32, 'ipv6');
    const before = [b.check('10.0.0.1'), b.check('10.0.0.2'), b.check('192.168.1.5'), b.check('192.168.1.11'), b.check('2001:db8::1', 'ipv6'), b.check('2001:db9::1', 'ipv6')];
    const rules = b.rules;
    const size = b.size;
    b.removeAddress('10.0.0.1');
    const a = new net.SocketAddress({ address: '2001:0db8::1', port: 443, family: 'ipv6', flowlabel: 7 });
    return { before, rules, size, afterRemove: b.check('10.0.0.1'), address: a.toJSON(), parse: net.SocketAddress.parse('[::1]:8080')?.toJSON(), isBlockList: net.BlockList.isBlockList(b), isSocketAddress: net.SocketAddress.isSocketAddress(a) };
  },
  () => new Promise((resolve) => {
    const events = [];
    const server = net.createServer((s) => {
      events.push('connection');
      s.on('data', (d) => { events.push('server data'); s.write(d); s.end(); });
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      const callbacks = [];
      c.on('connect', () => {
        events.push('connect');
        c.write('hello', 'utf8', () => callbacks.push('write'));
        c.end(undefined, () => callbacks.push('end'));
      });
      c.on('data', (d) => events.push('client data ' + d.length));
      c.on('end', () => events.push('client end'));
      c.on('close', (hadError) => {
        events.push('client close ' + hadError);
        server.close(() => resolve({
          clientEvents: events.filter((x) => x.startsWith('client') || x === 'connect'), serverEvents: events.filter((x) => !(x.startsWith('client') || x === 'connect')), callbacks,
          localAddress: c.localAddress, localPortType: typeof c.localPort,
          remoteAddress: c.remoteAddress, remotePortType: typeof c.remotePort, remoteFamily: c.remoteFamily,
          bytesRead: c.bytesRead, bytesWritten: c.bytesWritten,
        }));
      });
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.write('x'); s.end(); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.createConnection(server.address().port, '127.0.0.1');
      const events = [];
      c.setEncoding('utf8');
      c.on('data', (d) => events.push([typeof d, d]));
      c.on('end', () => events.push('end'));
      c.on('close', (h) => { events.push('close ' + h); server.close(() => resolve(events)); });
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      s.pause();
      setTimeout(() => s.resume(), 30);
      s.on('data', (d) => s.write(d));
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      const chunk = Buffer.alloc(256 * 1024, 65);
      let writes = 0, sawFalse = false, drained = false, received = 0;
      c.on('connect', () => {
        // Linux grows a loopback socket's send buffer to 4 MiB, so it could
        // take 16 such writes at once; 64 are more than any default holds.
        while (writes < 64) {
          writes++;
          if (!c.write(chunk)) { sawFalse = true; break; }
        }
        c.once('drain', () => { drained = true; c.end(); });
        if (!sawFalse) c.end();
      });
      c.on('data', (d) => received += d.length);
      c.on('close', () => server.close(() => resolve({ sawFalse, drained, complete: received === writes * chunk.length, bytes: writes * chunk.length === received })));
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      s.pause();
      s.write('abc');
      setTimeout(() => { s.resume(); s.end(); }, 30);
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      let data = '';
      c.setEncoding('utf8');
      c.on('data', (d) => data += d);
      c.on('close', () => server.close(() => resolve({ data })));
    });
  }),
  () => new Promise((resolve) => {
    const c = net.createConnection(1, '127.0.0.1');
    c.on('error', (e) => resolve(errorOf(e)));
    c.on('close', () => {});
  }),
  () => new Promise((resolve) => {
    const a = net.createServer();
    a.listen(0, '127.0.0.1', () => {
      const port = a.address().port;
      const b = net.createServer();
      b.on('error', (e) => { const r = errorOf(e); r.port = 'port'; a.close(() => resolve(r)); });
      b.listen(port, '127.0.0.1');
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      server.getConnections((err, n) => {
        if (err) throw err;
        s.end('n' + n);
      });
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      let data = '';
      c.setEncoding('utf8');
      c.on('data', (d) => data += d);
      c.on('close', () => server.close(() => resolve({ data, listening: server.listening, address: server.address() })));
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.on('error', () => {}); s.destroy(new Error('server end')); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      const events = [];
      c.on('error', (e) => events.push('error ' + e.code));
      c.on('close', (h) => { events.push('close ' + h); server.close(() => resolve(events)); });
      setTimeout(() => { if (!c.destroyed) c.destroy(); }, 20);
    });
  }),
  () => {
    const bad = [];
    for (const f of [
      () => net.createConnection({}),
      () => net.createServer(null),
      () => net.createConnection({ port: -1 }),
      () => net.createConnection({ port: 65536 }),
      () => new net.Socket().setTimeout(-1),
    ]) {
      try { f(); bad.push(null); } catch (e) { bad.push({ code: e.code, message: e.message }); }
    }
    return bad;
  },
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      s.setTimeout(20, () => { s.write('t'); s.end(); });
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      const events = [];
      c.setEncoding('utf8');
      c.on('connect', () => events.push('connect'));
      c.on('data', (d) => events.push('data ' + d));
      c.on('end', () => events.push('end'));
      c.on('close', (h) => { events.push('close ' + h); server.close(() => resolve(events)); });
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      s.on('data', (d) => { s.write(d); s.end(); });
    });
    // Which addresses a name has is the host's (localhost may lack ::1
    // under AI_ADDRCONFIG): the lookup is the case's own. ::1 refuses, or
    // is unreachable where there is no IPv6, and 127.0.0.1 answers.
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      const lookups = [];
      const lookup = (host, options, cb) => {
        lookups.push([host, options.all, options.family]);
        cb(null, [{ address: '::1', family: 6 }, { address: '127.0.0.1', family: 4 }]);
      };
      // The listeners come before connect: an attempt that fails at once
      // (where there is no IPv6) fails inside it.
      const c = new net.Socket();
      const out = { data: '', lookups, events: [] };
      c.setEncoding('utf8');
      c.on('lookup', (err, address, family, host) => out.events.push(['lookup', err, address, family, host]));
      c.on('connectionAttempt', (ip, p, family) => out.events.push(['attempt', ip, p === port, family]));
      c.on('connectionAttemptFailed', (ip, p, family, error) => out.events.push(['failed', ip, p === port, family, typeof error.code]));
      c.on('data', (d) => { out.data += d; });
      c.on('connect', () => { out.remote = [c.remoteAddress, c.remoteFamily]; });
      c.connect({ port, host: 'name.invalid', autoSelectFamily: true, lookup });
      c.write('z');
      c.on('close', () => {
        out.attempts = c.autoSelectFamilyAttemptedAddresses.map((x) => x.replace(/:\d+$/, ':port'));
        server.close(() => resolve(out));
      });
    });
  }),
  () => new Promise((resolve) => {
    const dir = pipeDir();
    const p = path.join(dir, 'sock');
    const server = net.createServer((s) => { s.on('data', (d) => { s.write(d); s.end(); }); });
    server.on('error', (e) => resolve({ unavailable: e.code }));
    server.listen(p, () => {
      const listening = [server.address() === p, fs.statSync(p).isSocket()];
      const c = net.connect(p);
      c.setEncoding('utf8');
      let data = '';
      let local;
      c.on('connect', () => { local = [c.localAddress, c.remoteAddress === p, c.address()]; c.write('u'); });
      c.on('data', (d) => data += d);
      c.on('close', () => server.close(() => {
        const unlinked = !fs.existsSync(p);
        fs.rmSync(dir, { recursive: true, force: true });
        resolve({ data, listening, local, unlinked });
      }));
      c.on('error', (e) => resolve({ unavailable: e.code }));
    });
  }),
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.on('error', () => {}); s.write('one'); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      const chunks = [];
      c.on('error', () => {});
      c.on('data', (d) => chunks.push(d));
      setTimeout(() => {
        c.resetAndDestroy();
        server.close(() => resolve({ chunks: chunks.length, destroyed: c.destroyed }));
      }, 20);
    });
  }),
  // 15: the handles' classes, as Node's bindings make them.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.on('error', () => {}); s.resume(); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1', () => {
        const h = c._handle;
        const chain = [];
        for (let p = Object.getPrototypeOf(h); p !== Object.prototype; p = Object.getPrototypeOf(p)) {
          chain.push({ ctor: layout(p.constructor), ctorProto: Object.getPrototypeOf(p.constructor) === Function.prototype, proto: layout(p) });
        }
        const ext = h._externalStream;
        const result = {
          chain,
          instance: layout(h),
          server: layout(server._handle),
          sameClass: server._handle.constructor === h.constructor,
          providers: [h.getProviderType(), server._handle.getProviderType()],
          fields: [h.fd >= 0, h.isStreamBase, typeof ext, ext === h._externalStream, Object.getPrototypeOf(ext), h.writeQueueSize, h.hasRef(), typeof h.getAsyncId(), h.reading, h.bytesRead, h.bytesWritten, h.hasPendingRead()],
          methodIsConstructor: (() => { try { new h.readStart(); return true; } catch (e) { return e.constructor.name; } })(),
        };
        c.destroy();
        server.close(() => resolve(result));
      });
    });
  }),
  // 16: a TCP handle of the binding, from its creation to its destruction.
  () => new Promise((resolve) => {
    const out = [];
    const server = net.createServer();
    server.listen(0, '127.0.0.1', () => {
      const TCP = server._handle.constructor;
      const t = new TCP(0);
      out.push(['fresh', t.fd, t.bytesRead, t.bytesWritten, t.writeQueueSize, typeof t.onread, errname(t.readStart()), t.readStop(), errname(t.getsockname({})), errname(t.getpeername({})), t.hasRef(), t.hasPendingRead(), errname(t.setBlocking(true)), t.setNoDelay(true), t.setKeepAlive(true, 0), errname(t.getTypeOfService()), errname(t.setTypeOfService(0)), Object.keys(t), t.getProviderType(), t.getAsyncId() !== -1]);
      out.push(['bind', errname(t.bind('nope', 0)), errname(t.bind('127.0.0.1', 0)), errname(t.bind('127.0.0.1', 0))]);
      const o = {};
      out.push(['sockname', t.getsockname(o), o.address, o.family, typeof o.port]);
      out.push(['listen', t.listen(5), t.fd >= 0]);
      t.onconnection = (status, client) => {
        const p = {};
        out.push(['onconnection', status, client.constructor === TCP, Object.keys(client), client.getProviderType(), client.getpeername(p), p.address, p.family, client.reading]);
        client.close();
        t.close(function() {
          out.push(['in close', this === t, t.hasRef(), errname(t.fd), errname(t.readStart()), t.close()]);
          setImmediate(() => {
            out.push(['after', t.readStart(), errname(t.fd), t.bytesRead, t.hasRef(), t.writeQueueSize, t.getProviderType(), t.getAsyncId()]);
            server.close(() => resolve(out));
          });
        });
        out.push(['closing', t.fd, errname(t.readStart()), t.hasRef(), t.close()]);
      };
      const c = net.connect(o.port, '127.0.0.1');
      c.on('error', () => {});
    });
  }),
  // 17: a half-open connection: the server writes after the client's end.
  () => new Promise((resolve) => {
    const serverEvents = [];
    const clientEvents = [];
    let closed = 0;
    const done = () => { if (++closed === 2) server.close(() => resolve({ serverEvents, clientEvents })); };
    const server = net.createServer({ allowHalfOpen: true }, (s) => {
      let data = '';
      s.setEncoding('utf8');
      s.on('data', (d) => data += d);
      s.on('end', () => {
        serverEvents.push(['end', data, s.writable, s.readable]);
        s.write('late');
        s.end('!', () => serverEvents.push('finish'));
      });
      s.on('close', (h) => { serverEvents.push('close ' + h); done(); });
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect({ port: server.address().port, host: '127.0.0.1', allowHalfOpen: true }, () => {
        c.end('bye', () => clientEvents.push(['finish', c.writable, c.readable]));
      });
      let data = '';
      c.setEncoding('utf8');
      c.on('data', (d) => data += d);
      c.on('end', () => clientEvents.push(['end', data]));
      c.on('close', (h) => { clientEvents.push('close ' + h); done(); });
    });
  }),
  // 18: a write after end.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => s.resume());
    server.listen(0, '127.0.0.1', () => {
      const out = [];
      const c = net.connect(server.address().port, '127.0.0.1', () => {
        c.end();
        c.on('error', (e) => out.push('error ' + e.code));
        out.push('write ' + c.write('x', (e) => out.push('callback ' + (e && e.code))));
        c.on('close', (h) => { out.push('close ' + h); server.close(() => resolve(out)); });
      });
    });
  }),
  // 19: destroying a socket with a write in flight and writes buffered.
  () => new Promise((resolve) => {
    const server = keptServer({}, (s) => s.pause());
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1', () => {
        const codes = [];
        const huge = Buffer.alloc(32 << 20, 1);
        c.write(huge, (e) => codes.push(['first', e ? e.code : null]));
        for (let i = 0; i < 3; i++) c.write('more', (e) => codes.push(['more', e ? e.code : null]));
        setTimeout(() => {
          const before = codes.length;
          const pending = c.writableLength > 0;
          c.destroy();
          c.on('close', (h) => {
            codes.push('close ' + h);
            setTimeout(() => server.closeAll(() => resolve({ before, pending, codes })), 10);
          });
        }, 20);
      });
      c.on('error', () => {});
    });
  }),
  // 20: connecting to a pipe that does not exist.
  () => new Promise((resolve) => {
    const dir = pipeDir();
    const p = path.join(dir, 'missing');
    const c = net.connect(p);
    c.on('error', (e) => {
      fs.rmSync(dir, { recursive: true, force: true });
      resolve({ code: e.code, errno: errname(e.errno), syscall: e.syscall, address: e.address === p, message: e.message.replace(p, '<path>') });
    });
  }),
  // 21: a pipe name longer than sockaddr_un holds.
  () => new Promise((resolve) => {
    const dir = pipeDir();
    const p = path.join(dir, 'x'.repeat(120));
    const server = net.createServer();
    server.on('error', (e) => {
      fs.rmSync(dir, { recursive: true, force: true });
      resolve({ code: e.code, syscall: e.syscall, message: e.message.replace(p, '<path>') });
    });
    server.listen(p, () => {
      const listening = server.address() === p;
      server.close(() => { fs.rmSync(dir, { recursive: true, force: true }); resolve({ listening }); });
    });
  }),
  // 22: maxConnections drops what is past it.
  () => new Promise((resolve) => {
    const out = { drops: [] };
    const server = keptServer({}, (s) => s.resume());
    server.maxConnections = 1;
    server.on('drop', (d) => out.drops.push([Object.keys(d), d.localAddress, d.localFamily, d.remoteAddress, d.remoteFamily, typeof d.localPort, typeof d.remotePort]));
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      const a = net.connect(port, '127.0.0.1');
      a.on('error', () => {});
      server.once('connection', () => {
        const b = net.connect(port, '127.0.0.1');
        const events = [];
        b.on('end', () => events.push('end'));
        b.on('error', (e) => events.push('error ' + e.code));
        b.on('close', (h) => {
          events.push('close ' + h);
          out.dropped = events;
          a.destroy();
          server.closeAll(() => resolve(out));
        });
      });
    });
  }),
  // 23: reads into the user's buffer (onread), a buffer and a function.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.end('abcdefghij'); });
    server.listen(0, '127.0.0.1', () => {
      const out = [];
      const buf = Buffer.alloc(4);
      const port = server.address().port;
      const a = net.connect({ port, host: '127.0.0.1', onread: { buffer: buf, callback(n, b) { out.push([n, b === buf, b.toString('latin1', 0, n)]); } } });
      a.on('end', () => out.push('end'));
      a.on('close', () => {
        const sizes = [];
        let made = 0;
        const b = net.connect({ port, host: '127.0.0.1', onread: { buffer: () => Buffer.alloc(3 + made++), callback(n, chunk) { sizes.push([n, chunk.length, chunk.toString('latin1', 0, n)]); } } });
        b.on('close', () => { out.push(sizes); server.close(() => resolve(out)); });
      });
    });
  }),
  // 24: an exception in a data listener is uncaught; the socket goes on.
  () => new Promise((resolve) => {
    const out = [];
    process.once('uncaughtException', (e) => out.push('uncaught ' + e.message));
    const server = net.createServer((s) => { s.write('ab'); setTimeout(() => s.end('cd'), 20); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      c.setEncoding('utf8');
      let thrown = false;
      c.on('data', (d) => { out.push('data ' + d); if (!thrown) { thrown = true; throw new Error('boom'); } });
      c.on('end', () => out.push('end'));
      c.on('close', () => server.close(() => resolve(out)));
    });
  }),
  // 25: strings in every encoding, buffers, and writev through cork.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => {
      const bufs = [];
      s.on('data', (d) => bufs.push(d));
      s.on('end', () => s.end(Buffer.concat(bufs).toString('hex')));
    });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1', () => {
        c.write('héllo €😀', 'utf8');
        c.write('68656c6c6f', 'hex');
        c.write('aGk=', 'base64');
        c.write('aGk', 'base64url');
        c.write('ÿþ', 'latin1');
        c.write('AB', 'ucs2');
        c.write('aé', 'ascii');
        c.write(new Uint8Array([1, 2, 3]));
        c.write('');
        c.cork();
        c.write('x', 'utf8');
        c.write('ff', 'hex');
        c.write(Buffer.from([9]));
        c.write('é', 'latin1');
        c.write('');
        c.uncork();
        c.end();
      });
      let hex = '';
      c.setEncoding('latin1');
      c.on('data', (d) => hex += d);
      c.on('close', () => server.close(() => resolve({ hex, bytesWritten: c.bytesWritten })));
    });
  }),
  // 26: a socket's states, from new to closed.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.resume(); s.on('end', () => s.end()); });
    server.listen(0, '127.0.0.1', () => {
      const states = [];
      const c = new net.Socket();
      const st = (tag) => states.push([tag, c.readyState, c.pending, c.connecting, c.readable, c.writable, c.destroyed, c.bytesWritten]);
      st('new');
      c.connect(server.address().port, '127.0.0.1');
      st('connecting');
      c.write('early');
      st('written');
      c.on('connect', () => { st('connect'); c.end(); st('ended'); });
      c.on('end', () => st('end'));
      c.on('close', () => { st('close'); server.close(() => resolve(states)); });
    });
  }),
  // 27: the server's and the client's blockList.
  () => new Promise((resolve) => {
    const blockList = new net.BlockList();
    blockList.addAddress('127.0.0.1');
    const out = { accepted: false, drops: 0 };
    const server = net.createServer({ blockList }, () => { out.accepted = true; });
    server.on('drop', () => out.drops++);
    server.listen(0, '127.0.0.1', () => {
      const port = server.address().port;
      const c = net.connect(port, '127.0.0.1');
      const events = [];
      c.on('end', () => events.push('end'));
      c.on('error', (e) => events.push('error ' + e.code));
      c.on('close', () => {
        out.blockedServer = events;
        const d = net.connect({ port, host: '127.0.0.1', blockList });
        d.on('error', (e) => { out.blockedClient = [e.code, e.message]; server.close(() => resolve(out)); });
      });
    });
  }),
  // 28: IPv6 loopback, which the hosts that run the corpus have.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.end(s.remoteAddress + ' ' + s.remoteFamily + ' ' + s.localAddress); });
    server.on('error', (e) => resolve({ unavailable: e.code }));
    server.listen(0, '::1', () => {
      const a = server.address();
      const c = net.connect(a.port, '::1');
      let data = '';
      let local;
      c.setEncoding('utf8');
      c.on('connect', () => { local = [c.localAddress, c.localFamily, c.remoteAddress, c.remoteFamily]; });
      c.on('data', (d) => data += d);
      c.on('close', () => server.close(() => resolve({ address: [a.address, a.family], data, local })));
    });
  }),
  // 29: a server's misuse: close before listen, listen twice.
  () => new Promise((resolve) => {
    const out = [];
    const server = net.createServer();
    server.close((e) => out.push('close callback ' + (e && e.code)));
    server.listen(0, '127.0.0.1', () => {
      try { server.listen(0); out.push('listened'); } catch (e) { out.push(e.code); }
      server.close(() => { out.push('closed'); resolve(out); });
    });
  }),
  // 30: ref and unref of servers and sockets.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => s.resume());
    server.listen(0, '127.0.0.1', () => {
      const out = [server._handle.hasRef()];
      server.unref();
      out.push(server._handle.hasRef());
      server.ref();
      out.push(server._handle.hasRef());
      const c = net.connect(server.address().port, '127.0.0.1');
      c.unref();
      out.push(c._handle.hasRef());
      c.on('connect', () => {
        out.push(c._handle.hasRef());
        c.ref();
        out.push(c._handle.hasRef());
        c.destroy();
        server.close(() => resolve(out));
      });
    });
  }),
  // 31: a pipe name that is taken.
  () => new Promise((resolve) => {
    const dir = pipeDir();
    const p = path.join(dir, 's');
    fs.writeFileSync(p, '');
    const server = net.createServer();
    server.on('error', (e) => {
      fs.rmSync(dir, { recursive: true, force: true });
      resolve({ code: e.code, syscall: e.syscall, message: e.message.replace(p, '<path>') });
    });
    server.listen(p, () => server.close(() => resolve('listening')));
  }),
  // 32: destroy with an error, and the close's hadError.
  () => new Promise((resolve) => {
    const server = keptServer({}, (s) => s.resume());
    server.listen(0, '127.0.0.1', () => {
      const out = [];
      const c = net.connect(server.address().port, '127.0.0.1', () => {
        c.destroy(new Error('mine'));
        out.push(['destroyed', c.destroyed, c.readyState]);
      });
      c.on('error', (e) => out.push('error ' + e.message));
      c.on('close', (h) => { out.push('close ' + h); server.closeAll(() => resolve(out)); });
    });
  }),
  // 33: a local address to connect from, and the socket's addresses.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.end(s.remoteAddress); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect({ port: server.address().port, host: '127.0.0.1', localAddress: '127.0.0.1' });
      let data = '';
      let address;
      c.setEncoding('utf8');
      c.on('connect', () => { const a = c.address(); address = [Object.keys(a), a.address, a.family, typeof a.port]; });
      c.on('data', (d) => data += d);
      c.on('close', () => server.close(() => resolve({ data, address })));
    });
  }),
  // 34: setNoDelay, setKeepAlive and setTimeout return the socket, before
  // and after it connects.
  () => new Promise((resolve) => {
    const server = keptServer({}, (s) => s.resume());
    server.listen(0, '127.0.0.1', () => {
      const c = new net.Socket();
      const out = [c.setNoDelay(true) === c, c.setKeepAlive(true, 1000) === c, c.setTimeout(0) === c];
      c.connect(server.address().port, '127.0.0.1', () => {
        out.push(c.setNoDelay() === c, c.setKeepAlive(false) === c, c.setNoDelay(false) === c, c.setKeepAlive(true, 10) === c);
        c.destroy();
        server.closeAll(() => resolve(out));
      });
    });
  }),
  // 35: data the server sent before it closed, read after a pause.
  () => new Promise((resolve) => {
    const server = net.createServer((s) => { s.end('abc'); });
    server.listen(0, '127.0.0.1', () => {
      const c = net.connect(server.address().port, '127.0.0.1');
      c.pause();
      const events = [];
      c.on('data', (d) => events.push('data ' + d));
      c.on('end', () => events.push('end'));
      setTimeout(() => { events.push('resume'); c.resume(); }, 30);
      c.on('close', (h) => { events.push('close ' + h); server.close(() => resolve(events)); });
    });
  }),
];

'use strict';

const dns = require('dns');
const dgram = require('dgram');
const cp = require('child_process');

// localhost's addresses, and 127.0.0.1's name and port 22's service, are the
// host's: /etc/hosts, /etc/services and its C library's rules (glibc sorts
// by RFC 6724 and drops loopback-only families under AI_ADDRCONFIG; macOS's
// Libinfo does neither) decide them. So the lookup cases do not record them:
// each compares what dns.lookup and dns.lookupService give with the answer
// of an independent caller of the same C functions, python3's socket module,
// put through Node's rules (the orders sort by ai_family; a callback's family
// is the requested one or the address's), and the fixture is machine
// independent. node and Ramune both call getaddrinfo with SOCK_STREAM and
// getnameinfo with NI_NAMEREQD, as cares_wrap.cc does.
const systemProgram = [
  'import json, socket, sys',
  'families = {0: socket.AF_UNSPEC, 4: socket.AF_INET, 6: socket.AF_INET6}',
  'out = {}',
  'for family in (0, 4, 6):',
  '    for hints in map(int, sys.argv[1:]):',
  '        try:',
  '            out["%d/%d" % (family, hints)] = [[4 if a[0] == socket.AF_INET else 6, a[4][0].split("%")[0]]',
  '                for a in socket.getaddrinfo("localhost", None, families[family], socket.SOCK_STREAM, 0, hints)]',
  '        except socket.gaierror:',
  '            out["%d/%d" % (family, hints)] = None',
  'try:',
  '    out["name"] = list(socket.getnameinfo(("127.0.0.1", 22), socket.NI_NAMEREQD))',
  'except socket.gaierror:',
  '    out["name"] = None',
  'print(json.dumps(out))',
].join('\n');
let systemAnswers;

function system() {
  if (systemAnswers === undefined) {
    systemAnswers = null;
    // The PATH names the system's directories for a reference run under
    // env -i, and -I keeps python from reading the environment or the
    // working directory.
    const env = { PATH: '/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin' };
    try {
      const out = cp.execFileSync('python3', ['-I', '-c', systemProgram].concat(hintValues.map(String)), { env, stdio: ['ignore', 'pipe', 'ignore'] });
      systemAnswers = JSON.parse(String(out));
    } catch (_) {}
  }
  return systemAnswers;
}

const noSystem = { corpusSkip: "python3 reads the system resolver's answers for these cases" };

function hintName(hints) {
  const names = [];
  if (hints & dns.ADDRCONFIG) names.push('ADDRCONFIG');
  if (hints & dns.ALL) names.push('ALL');
  if (hints & dns.V4MAPPED) names.push('V4MAPPED');
  return names.join('|') || '0';
}

// The system's answer in the order Node's GetAddrInfo gives for order.
function ordered(entries, order) {
  if (order === 'ipv4first') return entries.filter((e) => e[0] === 4).concat(entries.filter((e) => e[0] === 6));
  if (order === 'ipv6first') return entries.filter((e) => e[0] === 6).concat(entries.filter((e) => e[0] === 4));
  return entries;
}

function u16(n) {
  return Buffer.from([(n >> 8) & 255, n & 255]);
}

function u32(n) {
  return Buffer.from([(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255]);
}

function wireName(s) {
  if (s === '.') return Buffer.from([0]);
  const parts = s.split('.').map((part) => {
    const text = Buffer.from(part);
    return Buffer.concat([Buffer.from([text.length]), text]);
  });
  return Buffer.concat(parts.concat([Buffer.from([0])]));
}

function questionEnd(message) {
  let p = 12;
  while (message[p] !== 0) p += message[p] + 1;
  return p + 5;
}

function questionName(message) {
  let p = 12;
  const parts = [];
  while (message[p] !== 0) {
    parts.push(message.slice(p + 1, p + 1 + message[p]).toString());
    p += message[p] + 1;
  }
  return parts.join('.');
}

function resourceRecord(type, rdata, ttl) {
  const ownerIsQuestion = Buffer.from([0xc0, 0x0c]);
  return Buffer.concat([ownerIsQuestion, u16(type), u16(1), u32(ttl || 60), u16(rdata.length), rdata]);
}

function response(message, answers, rcode) {
  const end = questionEnd(message);
  const out = Buffer.concat([message.slice(0, end)].concat(answers));
  out[2] = 0x84;
  out[3] = rcode || 0;
  out[6] = 0;
  out[7] = answers.length;
  out[8] = 0;
  out[9] = 0;
  out[10] = 0;
  out[11] = 0;
  return out;
}

function recordsFor(name) {
  const host = wireName('host.x.test');
  const mail = wireName('mail.x.test');
  const ns = wireName('ns.x.test');
  switch (name) {
    case 'nx.x.test':
      return { rcode: 3 };
    case 'servfail.x.test':
      return { rcode: 2 };
    case 'refused.x.test':
      return { rcode: 5 };
    case 'empty.x.test':
      return { rcode: 0 };
    case 'a.x.test':
      return { answers: [resourceRecord(1, Buffer.from([192, 0, 2, 1]), 123)] };
    case 'aaaa.x.test':
      return { answers: [resourceRecord(28, Buffer.from([0x20, 1, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1]), 124)] };
    case 'cname.x.test':
      return { answers: [resourceRecord(5, host)] };
    case 'ns.x.test':
      return { answers: [resourceRecord(2, ns)] };
    case 'mx.x.test':
      return { answers: [resourceRecord(15, Buffer.concat([u16(10), mail]))] };
    case 'txt.x.test':
      return { answers: [resourceRecord(16, Buffer.concat([Buffer.from([5]), Buffer.from('hello'), Buffer.from([5]), Buffer.from('world')]))] };
    case 'srv.x.test':
      return { answers: [resourceRecord(33, Buffer.concat([u16(1), u16(2), u16(443), host]))] };
    case 'soa.x.test':
      return { answers: [resourceRecord(6, Buffer.concat([ns, host, u32(7), u32(8), u32(9), u32(10), u32(11)]))] };
    case 'caa.x.test':
      return { answers: [resourceRecord(257, Buffer.concat([Buffer.from([128, 5]), Buffer.from('issue'), Buffer.from('ca.test')]))] };
    case 'tlsa.x.test':
      return { answers: [resourceRecord(52, Buffer.concat([Buffer.from([3, 1, 1]), Buffer.from([1, 2, 3, 4])]))] };
    case 'naptr.x.test':
      return { answers: [resourceRecord(35, Buffer.concat([u16(100), u16(50), Buffer.from([1]), Buffer.from('U'), Buffer.from([3]), Buffer.from('E2U'), Buffer.from([4]), Buffer.from('x+y='), host]))] };
    case 'any.x.test':
      return { answers: [
        resourceRecord(1, Buffer.from([192, 0, 2, 9]), 99),
        resourceRecord(15, Buffer.concat([u16(5), mail]), 98),
        resourceRecord(16, Buffer.concat([Buffer.from([3]), Buffer.from('any')]), 97),
      ] };
    case '1.0.0.127.in-addr.arpa':
      return { answers: [resourceRecord(12, host)] };
  }
  return { rcode: 0 };
}

function startServer() {
  return new Promise((resolve, reject) => {
    const server = dgram.createSocket('udp4');
    server.on('error', reject);
    server.on('message', (message, remote) => {
      const name = questionName(message);
      const answer = recordsFor(name);
      if (name !== 'silent.x.test') {
        server.send(response(message, answer.answers || [], answer.rcode), remote.port, remote.address, () => {});
      }
    });
    server.bind(0, '127.0.0.1', () => resolve(server));
  });
}

function closeServer(server) {
  server.close();
  return Promise.resolve();
}

async function withServer(fn, options) {
  const server = await startServer();
  try {
    return await fn(server.address().port, options);
  } finally {
    await closeServer(server);
  }
}

function resolverFor(port, options) {
  const resolver = new dns.promises.Resolver(options || {});
  resolver.setServers(['127.0.0.1:' + port]);
  return resolver;
}

function callbackResolverFor(port, options) {
  const resolver = new dns.Resolver(options || {});
  resolver.setServers(['127.0.0.1:' + port]);
  return resolver;
}

function capture(promise) {
  return promise.then((value) => value, (error) => ({ code: error.code, message: error.message, syscall: error.syscall }));
}

function validation(fn) {
  try {
    fn();
    return 'no-error';
  } catch (error) {
    return { error: error.name, code: error.code, message: String(error.message) };
  }
}

function lookupCombination(family, all, order, hints) {
  return function lookupCombinationCase() {
    const answers = system();
    if (!answers) return noSystem;
    const entries = answers[family + '/' + hints];
    let want = null;
    if (entries && entries.length) {
      const list = ordered(entries, order).map((e) => ({ address: e[1], family: family || e[0] }));
      want = all ? list : { address: list[0].address, family: list[0].family };
    }
    return new Promise((resolve) => {
      dns.lookup('localhost', { family, all, order, hints }, (error, address, addressFamily) => {
        const got = error ? null : (all ? address.map((a) => ({ address: a.address, family: a.family })) : { address, family: addressFamily });
        const result = { family, all, order, hints: hintName(hints), system: JSON.stringify(got) === JSON.stringify(want) };
        if (!result.system) Object.assign(result, { err: error && error.code, got, want });
        resolve(result);
      });
    });
  };
}

function lookupNumeric4() {
  return new Promise((resolve) => dns.lookup('192.0.2.1', (error, address, family) => resolve({ err: error && error.code, address, family })));
}

function lookupNumeric6() {
  return new Promise((resolve) => dns.lookup('2001:db8::1', (error, address, family) => resolve({ err: error && error.code, address, family })));
}

function lookupServiceLocal() {
  const answers = system();
  if (!answers) return noSystem;
  return new Promise((resolve) => dns.lookupService('127.0.0.1', 22, (error, host, service) => {
    const got = error ? null : [host, service];
    const result = { system: JSON.stringify(got) === JSON.stringify(answers.name) };
    if (!result.system) Object.assign(result, { err: error && error.code, got, want: answers.name });
    resolve(result);
  }));
}

function lookupDefaultOrder() {
  const answers = system();
  if (!answers) return noSystem;
  const entries = answers['0/0'];
  const want = entries ? ordered(entries, 'ipv4first').map((e) => ({ address: e[1], family: e[0] })) : null;
  return new Promise((resolve) => {
    dns.setDefaultResultOrder('ipv4first');
    dns.lookup('localhost', { all: true }, (error, addresses) => {
      dns.setDefaultResultOrder('verbatim');
      const got = error ? null : addresses.map((a) => ({ address: a.address, family: a.family }));
      const result = { system: JSON.stringify(got) === JSON.stringify(want) };
      if (!result.system) Object.assign(result, { err: error && error.code, got, want });
      resolve(result);
    });
  });
}

function resolverRoundTrip(servers) {
  return function resolverRoundTripCase() {
    const resolver = new dns.promises.Resolver();
    resolver.setServers(servers);
    return { set: servers, got: resolver.getServers() };
  };
}

function callbackResolveCase(port) {
  const resolver = callbackResolverFor(port);
  return new Promise((resolve) => {
    resolver.resolve4('a.x.test', (error, addresses) => {
      resolve({ err: error && error.code, addresses });
    });
  });
}

const cases = [];
const orders = ['verbatim', 'ipv4first', 'ipv6first'];
const hintValues = [0, dns.ADDRCONFIG, dns.ALL, dns.V4MAPPED, dns.ALL | dns.V4MAPPED, dns.ADDRCONFIG | dns.ALL | dns.V4MAPPED];

// Numeric addresses do not consult the resolver.
cases.push(lookupNumeric4);
cases.push(lookupNumeric6);

// Every combination of family, all, order, and the supported hint bits for localhost.
for (const family of [0, 4, 6]) {
  for (const all of [false, true]) {
    for (const order of orders) {
      for (const hints of hintValues) {
        cases.push(lookupCombination(family, all, order, hints));
      }
    }
  }
}

// Service lookup and the process-wide default order.
cases.push(lookupServiceLocal);
cases.push(lookupDefaultOrder);

// Argument validation errors.
cases.push(() => validation(() => dns.lookup()));
cases.push(() => validation(() => dns.lookup('x', { family: 5 }, () => {})));
// AI_PASSIVE (1 on every platform) is never a lookup hint; 8 is Linux's AI_V4MAPPED.
cases.push(() => validation(() => dns.lookup('x', { hints: 1 }, () => {})));
cases.push(() => validation(() => dns.lookup('x', { order: 'bad' }, () => {})));
cases.push(() => validation(() => dns.lookupService('not-an-ip', 22, () => {})));
cases.push(() => validation(() => dns.lookupService('127.0.0.1', -1, () => {})));
cases.push(() => validation(() => dns.lookupService('127.0.0.1', 65536, () => {})));
cases.push(() => validation(() => new dns.Resolver({ timeout: -2 })));
cases.push(() => validation(() => new dns.Resolver({ tries: 0 })));
cases.push(() => validation(() => new dns.Resolver().setServers(['not an ip'])));
cases.push(() => validation(() => new dns.Resolver().setServers(['127.0.0.1:65536'])));

// setServers/getServers round trips, including IPv6, ports, empty input, and duplicates.
cases.push(resolverRoundTrip(['127.0.0.1']));
cases.push(resolverRoundTrip(['127.0.0.1:5353']));
cases.push(resolverRoundTrip(['2001:db8::1']));
cases.push(resolverRoundTrip(['[2001:db8::1]:5353']));
cases.push(resolverRoundTrip(['127.0.0.1:5353', '[2001:db8::1]:5353']));
cases.push(resolverRoundTrip([]));
cases.push(resolverRoundTrip(['127.0.0.1:5353', '127.0.0.1:5353']));

// The callback and promises Resolver forms over the same in-case UDP server.
cases.push(() => withServer((port) => callbackResolveCase(port)));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('a.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('a.x.test', { ttl: true }))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve6('aaaa.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve6('aaaa.x.test', { ttl: true }))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveCname('cname.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveNs('ns.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveMx('mx.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveTxt('txt.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveSrv('srv.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveSoa('soa.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveCaa('caa.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveTlsa('tlsa.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveNaptr('naptr.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolveAny('any.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).reverse('127.0.0.1'))));

// Negative, empty, timeout, and cancellation outcomes.
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('nx.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('servfail.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('refused.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port).resolve4('empty.x.test'))));
cases.push(() => withServer(async (port) => capture(resolverFor(port, { timeout: 100, tries: 1 }).resolve4('silent.x.test'))));
cases.push(() => withServer(async (port) => {
  const resolver = resolverFor(port, { timeout: 1000, tries: 1 });
  const result = capture(resolver.resolve4('silent.x.test'));
  resolver.cancel();
  return result;
}));

module.exports = cases;

// Differential cases for Node's crypto module (lib/crypto.js and
// internal/crypto), part 1: everything but asymmetric keys.
'use strict';

const crypto = require('crypto');
const cases = [];
function add(fn) { cases.push(fn); }
function hex(x) { return Buffer.from(x).toString('hex'); }
function err(fn) {
  try {
    fn();
    return null;
  } catch (e) {
    return { name: e.name, code: e.code === undefined ? null : e.code, message: String(e.message), library: e.library === undefined ? null : e.library, reason: e.reason === undefined ? null : e.reason, opensslErrorStack: e.opensslErrorStack === undefined ? null : Array.from(e.opensslErrorStack) };
  }
}
function roundtrip(name, key, iv, data, options, aad, pieces) {
  if (pieces === undefined) pieces = true;
  const c = crypto.createCipheriv(name, key, iv, options);
  if (aad) c.setAAD(aad, options && options.plaintextLength !== undefined ? { plaintextLength: options.plaintextLength } : undefined);
  const e = pieces ? Buffer.concat([c.update(data.subarray(0, 3)), c.update(data.subarray(3)), c.final()]) : Buffer.concat([c.update(data), c.final()]);
  const tag = options && options.aead ? c.getAuthTag() : undefined;
  const d = crypto.createDecipheriv(name, key, iv, options);
  if (aad) d.setAAD(aad, options && options.plaintextLength !== undefined ? { plaintextLength: options.plaintextLength } : undefined);
  if (tag) d.setAuthTag(tag);
  const p = pieces ? Buffer.concat([d.update(e.subarray(0, 2)), d.update(e.subarray(2)), d.final()]) : Buffer.concat([d.update(e), d.final()]);
  return { encrypted: hex(e), tag: tag && hex(tag), plain: p.toString('utf8') };
}

const key16 = Buffer.from('000102030405060708090a0b0c0d0e0f', 'hex');
const key24 = Buffer.from('000102030405060708090a0b0c0d0e0f1011121314151617', 'hex');
const key32 = Buffer.from('000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f', 'hex');
const key64 = Buffer.alloc(64); for (let i = 0; i < 64; i++) key64[i] = i;
const iv16 = Buffer.from('101112131415161718191a1b1c1d1e1f', 'hex');
const iv12 = Buffer.from('101112131415161718191a1b', 'hex');
const iv8 = Buffer.from('1011121314151617', 'hex');
const plain = Buffer.from('hello world, this is a cipher test!');
const fullblock = Buffer.from('0123456789abcdef');

// 0: exports and their types.
add(() => Object.keys(crypto).sort().map((k) => [k, typeof crypto[k]]));
// 1: constants, masking OPENSSL_VERSION_NUMBER because official Node builds
// bundle OpenSSL 3.5 while this oracle links another OpenSSL.
add(() => {
  const c = { ...crypto.constants };
  c.OPENSSL_VERSION_NUMBER = 'masked';
  return [Object.keys(c).sort().length, c.RSA_PKCS1_PADDING, c.POINT_CONVERSION_COMPRESSED, c.DH_CHECK_P_NOT_SAFE_PRIME, c.defaultCipherList === c.defaultCoreCipherList];
});
// 2: the constants module copies them.
add(() => {
  const constants = require('constants');
  return [constants.RSA_PKCS1_PADDING, constants.POINT_CONVERSION_UNCOMPRESSED, constants.TLS1_3_VERSION];
});
// 3: lists, filtered to the implemented spellings this corpus fixes.
add(() => {
  const hashes = ['RSA-SHA256', 'blake2b512', 'md5', 'md5-sha1', 'ripemd160', 'sha-256', 'sha1', 'sha256', 'sha3-256', 'sha512-224', 'sha512-256', 'shake128', 'shake256'];
  const ciphers = ['aes-128-cbc', 'aes-128-ccm', 'aes-128-cfb', 'aes-128-cfb1', 'aes-128-cfb8', 'aes-128-ctr', 'aes-128-ecb', 'aes-128-gcm', 'aes-128-ocb', 'aes-128-ofb', 'aes-128-wrap', 'aes-128-xts', 'aes192', 'aes256', 'chacha20', 'chacha20-poly1305', 'des-ede-cbc', 'des-ede3-cbc', 'des3', 'id-aes128-wrap'];
  return [hashes.map((x) => crypto.getHashes().includes(x)), ciphers.map((x) => crypto.getCiphers().includes(x)), crypto.getCurves().filter((x) => false), crypto.getMacs && crypto.getMacs().filter((x) => x === 'hmac')];
});
// 4-12: hashes.
add(() => ['md5', 'sha1', 'sha224', 'sha256', 'sha384', 'sha512', 'sha512-224', 'sha512-256', 'sha3-224', 'sha3-256', 'sha3-384', 'sha3-512', 'ripemd160', 'blake2b512', 'blake2s256', 'md5-sha1'].map((a) => [a, crypto.createHash(a).update('abc').digest('hex')]));
add(() => ['RSA-SHA256', 'sha-256', 'sha2-256', 'sha256WithRSAEncryption', 'SHA256'].map((a) => crypto.createHash(a).update('abc').digest('hex')));
add(() => [crypto.createHash('shake128', { outputLength: 8 }).update('abc').digest('hex'), crypto.createHash('shake256', { outputLength: 8 }).update('abc').digest('hex')]);
add(() => {
  const h = crypto.createHash('sha256');
  h.update('61', 'hex');
  h.update('Yg==', 'base64');
  h.update('Yw', 'base64url');
  h.update('c', 'latin1');
  return h.digest('hex');
});
add(() => {
  const h = crypto.createHash('sha256');
  h.update('a');
  const x = h.copy();
  h.update('b');
  x.update('c');
  return [h.digest('hex'), x.digest('hex')];
});
add(() => {
  const h = crypto.createHash('ripemd160');
  h.update('a');
  const x = h.copy();
  x.update('c');
  return x.digest('hex');
});
add(() => [crypto.createHash('sha256').update('abc').digest('base64'), crypto.createHash('sha256').update('abc').digest('base64url'), crypto.createHash('sha256').update('abc').digest('latin1'), crypto.createHash('sha256').update('abc').digest()]);
add(() => err(() => { const h = crypto.createHash('sha256'); h.digest(); h.digest(); }));
add(() => err(() => crypto.createHash('nosuch')));
add(() => [crypto.hash('sha256', 'abc', 'hex'), crypto.hash('sha256', 'abc', 'base64url'), crypto.hash('shake128', 'abc', { outputLength: 8, outputEncoding: 'hex' })]);
// 13-15: HMAC.
add(() => crypto.createHmac('sha256', 'key').update('abc').digest('hex'));
add(() => crypto.createHmac('sha512', Buffer.from('key')).update('abc').digest('hex'));
add(() => crypto.createHmac('sha256', crypto.createSecretKey(Buffer.from('key'))).update('abc').digest('hex'));
// 16-20: randomness (shape only, never values).
add(() => {
  const b = crypto.randomBytes(32);
  return [Buffer.isBuffer(b), b.length, crypto.randomBytes(0).length];
});
add(() => {
  const b = Buffer.alloc(12, 1);
  crypto.randomFillSync(b, 2, 7);
  return [b.subarray(0, 2).every((x) => x === 1), b.subarray(9).every((x) => x === 1), b.length];
});
add(async () => {
  const b = new Uint16Array(6);
  await new Promise((resolve, reject) => crypto.randomFill(b, 1, 3, (e, x) => e ? reject(e) : (b[0] === 0 && b[5] === 0 ? resolve(x === b) : resolve('bounds'))));
  return b.length;
});
add(() => {
  const seen = [];
  for (let i = 0; i < 100; i++) seen.push(crypto.randomInt(3, 9));
  return [seen.every((x) => x >= 3 && x < 9), err(() => crypto.randomInt(2, 2)), err(() => crypto.randomInt(1.5, 3))];
});
add(() => {
  const a = crypto.randomUUID();
  const b = crypto.randomUUIDv7();
  return [/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(a), /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(b), a.length, b.length];
});
// 21-23: primes.
add(() => {
  const p = crypto.generatePrimeSync(24);
  const n = BigInt('0x' + hex(p));
  return [p.length, n >= 1n << 23n, n < 1n << 24n, crypto.checkPrimeSync(p)];
});
add(() => {
  const p = crypto.generatePrimeSync(24, { bigint: true });
  return [typeof p, crypto.checkPrimeSync(p), crypto.checkPrimeSync(17n), crypto.checkPrimeSync(18n), crypto.checkPrimeSync(561n)];
});
add(() => {
  const p = crypto.generatePrimeSync(20, { safe: true, bigint: true });
  return [crypto.checkPrimeSync(p), crypto.checkPrimeSync((p - 1n) / 2n)];
});
// 24-31: key derivation.
add(() => [crypto.pbkdf2Sync('password', 'salt', 1, 32, 'sha256').toString('hex'), crypto.pbkdf2Sync('password', 'salt', 2, 32, 'sha256').toString('hex')]);
add(async () => new Promise((resolve, reject) => crypto.pbkdf2('password', 'salt', 1, 32, 'sha256', (e, b) => e ? reject(e) : resolve(b.toString('hex')))));
add(() => crypto.scryptSync('password', 'salt', 16).toString('hex'));
add(() => crypto.scryptSync('password', 'salt', 16, { N: 16, r: 1, p: 1 }).toString('hex'));
add(() => Buffer.from(crypto.hkdfSync('sha256', 'key', 'salt', 'info', 42)).toString('hex'));
add(() => Buffer.from(crypto.argon2Sync('argon2id', { message: 'password', nonce: '0123456789abcdef', parallelism: 1, tagLength: 16, memory: 32, passes: 3 })).toString('hex'));
add(() => err(() => crypto.argon2Sync('argon2d', { message: 'password', nonce: '0123456789abcdef', parallelism: 1, tagLength: 16, memory: 32, passes: 3 })));
add(() => [err(() => crypto.pbkdf2Sync('p', 's', 0, 1, 'sha256')), err(() => crypto.scryptSync('p', 's', 16, { maxmem: 1 })), err(() => crypto.hkdfSync('nosuch', 'k', 's', 'i', 4)), err(() => crypto.argon2Sync('argon2id', { message: 'p', nonce: 'x', parallelism: 1, tagLength: 16, memory: 32, passes: 3 }))]);
// 32-43: ciphers.
add(() => ['cbc', 'ecb', 'ctr', 'cfb', 'cfb1', 'cfb8', 'ofb'].map((m) => [m, roundtrip('aes-128-' + m, key16, m === 'ecb' ? null : iv16, plain)]));
add(() => ['cbc', 'ctr', 'gcm'].map((m) => [m, roundtrip('aes-192-' + m, key24, m === 'gcm' ? iv12 : iv16, plain, m === 'gcm' ? { authTagLength: 16, aead: true } : undefined, m === 'gcm' ? Buffer.from('aad') : undefined)]));
add(() => ['cbc', 'ctr', 'gcm'].map((m) => [m, roundtrip('aes-256-' + m, key32, m === 'gcm' ? iv12 : iv16, plain, m === 'gcm' ? { authTagLength: 16, aead: true } : undefined, m === 'gcm' ? Buffer.from('aad') : undefined)]));
add(() => roundtrip('aes-128-ccm', key16, iv12, plain, { authTagLength: 16, plaintextLength: plain.length, aead: true }, Buffer.from('aad'), false));
add(() => roundtrip('aes-128-ocb', key16, iv12, plain, { authTagLength: 16, aead: true }, Buffer.from('aad')));
add(() => roundtrip('aes-128-xts', key32, iv16, fullblock, undefined, undefined, false));
add(() => roundtrip('chacha20', key32, iv16, plain));
add(() => roundtrip('chacha20-poly1305', key32, iv12, plain, { authTagLength: 16, aead: true }, Buffer.from('aad')));
add(() => roundtrip('aes-128-wrap', key16, Buffer.from('a6a6a6a6a6a6a6a6', 'hex'), Buffer.from('00112233445566778899aabbccddeeff', 'hex'), undefined, undefined, false));
add(() => ['des-ede-cbc', 'des-ede-cfb', 'des-ede-ofb', 'des-ede3-cbc', 'des-ede3-cfb', 'des-ede3-ofb'].map((n) => {
  const key = n.indexOf('ede3') >= 0 ? Buffer.alloc(24, 7) : Buffer.alloc(16, 7);
  return [n, roundtrip(n, key, iv8, plain)];
}));
add(() => {
  const c = crypto.createCipheriv('aes-128-cbc', key16, iv16);
  c.setAutoPadding(false);
  const data = Buffer.alloc(32, 65);
  const e = Buffer.concat([c.update(data), c.final()]);
  const d = crypto.createDecipheriv('aes-128-cbc', key16, iv16);
  d.setAutoPadding(false);
  return [hex(e), Buffer.concat([d.update(e), d.final()]).equals(data)];
});
add(() => {
  const key = key16;
  const c = crypto.createCipheriv('aes-128-cbc', key, iv16);
  const e1 = c.update('abc', 'utf8', 'hex');
  const e2 = c.final('hex');
  const d = crypto.createDecipheriv('aes-128-cbc', key, iv16);
  return [e1, e2, d.update(e1, 'hex', 'utf8') + d.update(e2, 'hex', 'utf8') + d.final('utf8')];
});
// 44-50: cipher information and errors.
add(() => [crypto.getCipherInfo('aes-128-cbc'), crypto.getCipherInfo('aes-128-gcm'), crypto.getCipherInfo('aes-128-xts'), crypto.getCipherInfo('chacha20'), crypto.getCipherInfo('des-ede3-cbc'), crypto.getCipherInfo('nosuch')]);
add(() => [err(() => crypto.createCipheriv('nosuch', key16, iv16)), err(() => crypto.createCipheriv('aes-128-cbc', Buffer.alloc(15), iv16)), err(() => crypto.createCipheriv('aes-128-cbc', key16, Buffer.alloc(15)))]);
add(() => err(() => {
  const c = crypto.createCipheriv('aes-128-cbc', key16, iv16);
  c.setAutoPadding(false);
  c.update('abc');
  c.final();
}));
add(() => err(() => {
  const c = crypto.createCipheriv('aes-128-gcm', key16, iv12);
  const e = Buffer.concat([c.update('abc'), c.final()]);
  const tag = c.getAuthTag();
  tag[0] ^= 1;
  const d = crypto.createDecipheriv('aes-128-gcm', key16, iv12);
  d.setAuthTag(tag);
  d.update(e);
  d.final();
}));
add(() => err(() => {
  const d = crypto.createDecipheriv('aes-128-cbc', key16, iv16);
  d.update(Buffer.alloc(16, 1));
  d.final();
}));
// 51-54: secret KeyObjects.
add(() => {
  const k = crypto.createSecretKey(Buffer.from('abc'));
  return [k.type, k.symmetricKeySize, hex(k.export()), k.export({ format: 'jwk' }), require('util/types').isKeyObject(k)];
});
add(() => {
  const a = crypto.createSecretKey(Buffer.from('abc'));
  const b = crypto.createSecretKey(Buffer.from('abc'));
  const c = crypto.createSecretKey(Buffer.from('abd'));
  return [a.equals(b), a.equals(c), require('util').isDeepStrictEqual(a, b), require('util').isDeepStrictEqual(a, c)];
});
add(() => [crypto.timingSafeEqual(Buffer.from('abc'), Buffer.from('abc')), crypto.timingSafeEqual(Buffer.from('abc'), Buffer.from('abd')), err(() => crypto.timingSafeEqual(Buffer.from('a'), Buffer.from('ab')))]);
add(() => err(() => crypto.createSecretKey({})));
// 55-56: WebCrypto identity and asynchronous job ordering.
add(() => [crypto.webcrypto === globalThis.crypto, crypto.subtle === globalThis.crypto.subtle, crypto.getRandomValues(new Uint8Array(4)).length]);
add(async () => {
  const order = ['sync'];
  process.nextTick(() => order.push('nextTick'));
  Promise.resolve().then(() => order.push('promise'));
  await new Promise((resolve, reject) => crypto.scrypt('password', 'salt', 16, (e, b) => {
    if (e) reject(e);
    else {
      order.push('job:' + b.length);
      resolve(order);
    }
  }));
  return order;
});
// 57: FIPS and secure heap are present, with FIPS off in this port.
add(() => [crypto.getFips(), crypto.secureHeapUsed(), err(() => crypto.setEngine('x'))]);


// 58-60: OpenSSL's exact per-call output sizes and bytes. Each input size is
// fed in 1/2/4-byte pieces until the end; errors are part of the result.
function bytesFor(n) { const b = Buffer.alloc(n); for (let i = 0; i < n; i++) b[i] = i & 255; return b; }
function splitInput(data) {
  const parts = []; let at = 0, n = 1;
  while (at < data.length) { const take = Math.min(n, data.length - at); parts.push(data.subarray(at, at + take)); at += take; n = n === 1 ? 2 : n === 2 ? 4 : 1; }
  if (parts.length === 0) parts.push(Buffer.alloc(0));
  return parts;
}
function callError(e) { return { error: e.name, code: e.code === undefined ? null : e.code, message: String(e.message), library: e.library === undefined ? null : e.library, reason: e.reason === undefined ? null : e.reason, opensslErrorStack: e.opensslErrorStack === undefined ? null : Array.from(e.opensslErrorStack) }; }
function updateSeq(obj, parts) {
  const out = [];
  for (const part of parts) {
    try { const x = obj.update(part); out.push({ len: x.length, hex: hex(x) }); }
    catch (e) { out.push(callError(e)); }
  }
  try { const x = obj.final(); out.push({ finalLen: x.length, hex: hex(x) }); }
  catch (e) { out.push({ finalError: callError(e) }); }
  return out;
}
function perCall(name, key, iv, options, aad, oneShot) {
  const rows = [];
  for (const len of [0, 1, 15, 16, 17, 33]) {
    const plain = bytesFor(len), c = crypto.createCipheriv(name, key, iv, options);
    if (aad) c.setAAD(aad, options && options.plaintextLength !== undefined ? { plaintextLength: len } : undefined);
    const enc = updateSeq(c, oneShot ? [plain] : splitInput(plain));
    let tag;
    try { tag = c.getAuthTag(); } catch {}
    const ct = Buffer.concat(enc.filter((x) => x.hex !== undefined).map((x) => Buffer.from(x.hex, 'hex')));
    const d = crypto.createDecipheriv(name, key, iv, options);
    if (aad) d.setAAD(aad, options && options.plaintextLength !== undefined ? { plaintextLength: len } : undefined);
    if (tag) d.setAuthTag(tag);
    const dec = updateSeq(d, oneShot ? [ct] : splitInput(ct));
    rows.push({ len, enc, tag: tag && hex(tag), dec });
  }
  return JSON.stringify(rows);
}
add(() => {
  const modes = [];
  for (const m of ['cbc', 'ecb', 'ctr', 'cfb', 'cfb1', 'cfb8', 'ofb', 'xts']) modes.push([m, perCall('aes-128-' + m, m === 'xts' ? key32 : key16, m === 'ecb' ? null : iv16)]);
  modes.push(['chacha20', perCall('chacha20', key32, iv16)]);
  for (const m of ['cbc', 'cfb', 'ofb']) modes.push(['des-ede3-' + m, perCall('des-ede3-' + m, Buffer.alloc(24, 7), iv8)]);
  return modes;
});
add(() => [
  ['gcm12', perCall('aes-128-gcm', key16, iv12, { authTagLength: 16 }, Buffer.from('aad'))],
  ['gcm20-tag12', perCall('aes-128-gcm', key16, Buffer.alloc(20, 3), { authTagLength: 12 }, Buffer.from('aad'))],
  ['chacha-poly-tag8', perCall('chacha20-poly1305', key32, iv12, { authTagLength: 8 }, Buffer.from('aad'))],
  ['ocb', perCall('aes-128-ocb', key16, iv12, { authTagLength: 12 }, Buffer.from('aad'))],
]);
add(() => [
  ['ccm', perCall('aes-128-ccm', key16, iv12, { authTagLength: 10, plaintextLength: 0 }, Buffer.from('aad'), true)],
  ['wrap', perCall('aes-128-wrap', key16, Buffer.from('a6a6a6a6a6a6a6a6', 'hex'))],
  ['wrap256', perCall('aes-256-wrap', key32, Buffer.from('a6a6a6a6a6a6a6a6', 'hex'))],
]);
// 61: AEAD misuse and state errors.
add(() => [
  err(() => crypto.createCipheriv('aes-128-gcm', key16, iv12).getAuthTag()),
  err(() => { const c = crypto.createCipheriv('aes-128-gcm', key16, iv12); c.update('x'); c.final(); c.final(); }),
  err(() => { const c = crypto.createCipheriv('aes-128-gcm', key16, iv12); c.update('x'); c.setAAD('a'); }),
  err(() => { const c = crypto.createCipheriv('chacha20-poly1305', key32, iv12); c.update('x'); c.setAAD('a'); }),
  err(() => { const c = crypto.createCipheriv('aes-128-ocb', key16, iv12, { authTagLength: 8 }); c.update('x'); c.setAAD('a'); return 'ok'; }),
  err(() => { const c = crypto.createCipheriv('aes-128-ccm', key16, iv12, { authTagLength: 8, plaintextLength: 1 }); c.update('x'); c.setAAD('a', { plaintextLength: 1 }); return 'ok'; }),
  err(() => { const d = crypto.createDecipheriv('aes-128-gcm', key16, iv12, { authTagLength: 8 }); d.setAuthTag(Buffer.alloc(7)); }),
  err(() => { const d = crypto.createDecipheriv('aes-128-gcm', key16, iv12, { authTagLength: 8 }); d.setAuthTag(Buffer.alloc(8)); d.setAuthTag(Buffer.alloc(8)); }),
  err(() => { const d = crypto.createDecipheriv('aes-128-gcm', key16, iv12, { authTagLength: 8 }); d.update(Buffer.alloc(0)); d.final(); d.setAuthTag(Buffer.alloc(8)); }),
  err(() => crypto.createCipheriv('aes-128-ccm', key16, iv12)),
  err(() => crypto.createCipheriv('aes-128-ocb', key16, iv12)),
  err(() => crypto.createCipheriv('aes-128-gcm', key16, iv12, { authTagLength: 5 })),
  err(() => { const c = crypto.createCipheriv('aes-128-ccm', key16, iv12, { authTagLength: 8 }); c.setAAD('a'); }),
]);
// 62: authentication failures: wrong, absent and truncated tags.
add(() => {
  const out = [];
  for (const [name, key, opts] of [['aes-128-gcm', key16, { authTagLength: 8 }], ['aes-128-ocb', key16, { authTagLength: 8 }], ['aes-128-ccm', key16, { authTagLength: 8, plaintextLength: 3 }], ['chacha20-poly1305', key32, { authTagLength: 8 }]]) {
    const c = crypto.createCipheriv(name, key, iv12, opts);
    if (name.includes('ccm')) c.setAAD('a', { plaintextLength: 3 });
    const ct = Buffer.concat([c.update('abc'), c.final()]);
    const tag = c.getAuthTag();
    for (const kind of ['wrong', 'absent', 'truncated']) {
      out.push([name, kind, err(() => {
        const d = crypto.createDecipheriv(name, key, iv12, opts);
        if (name.includes('ccm')) d.setAAD('a', { plaintextLength: 3 });
        if (kind === 'wrong') { const bad = Buffer.from(tag); bad[0] ^= 1; d.setAuthTag(bad); }
        if (kind === 'truncated') d.setAuthTag(tag.subarray(1));
        d.update(ct); d.final();
      })]);
    }
  }
  return out;
});
// 63: remaining OpenSSL/native errors covered by Node's part-1 tests.
add(() => [
  err(() => crypto.createHash('sha256', { outputLength: 32 }).update('x').digest()),
  err(() => crypto.createHash('sha256', { outputLength: 28 })),
  err(() => { const d = crypto.createDecipheriv('aes-128-gcm', key16, iv12); d.update('abc'); d.final(); }),
  err(() => { const c = crypto.createCipheriv('aes-128-cbc', key16, iv16); c.setAutoPadding(false); c.update('abc'); c.final(); }),
  err(() => { const d = crypto.createDecipheriv('aes-128-cbc', key16, iv16); d.update(Buffer.alloc(16, 1)); d.final(); }),
  err(() => crypto.createCipheriv('aes-128-gcm', key16, Buffer.alloc(129))),
  err(() => crypto.createCipheriv('aes-128-ocb', key16, Buffer.alloc(16), { authTagLength: 8 })),
  err(() => crypto.createCipheriv('aes-128-ccm', key16, Buffer.alloc(6), { authTagLength: 8 })),
  err(() => crypto.createCipheriv('chacha20-poly1305', key32, Buffer.alloc(13))),
  err(() => { const c = crypto.createCipheriv('aes-128-xts', key32, iv16); c.final(); }),
  err(() => { const c = crypto.createCipheriv('aes-128-wrap', key16, iv8); c.final(); }),
]);


// 64: getCipherInfo's key/iv length predicates.
add(() => [
  crypto.getCipherInfo('aes-128-cbc', { keyLength: 12 }) === undefined,
  crypto.getCipherInfo('aes-128-cbc', { keyLength: 16 }) !== undefined,
  crypto.getCipherInfo('aes-128-cbc', { ivLength: 12 }) === undefined,
  crypto.getCipherInfo('aes-128-cbc', { ivLength: 16 }) !== undefined,
  crypto.getCipherInfo('aes-128-ccm', { ivLength: 6 }) === undefined,
  crypto.getCipherInfo('aes-128-ccm', { ivLength: 7 }) !== undefined,
  crypto.getCipherInfo('aes-128-ccm', { ivLength: 13 }) !== undefined,
  crypto.getCipherInfo('aes-128-ccm', { ivLength: 14 }) === undefined,
  crypto.getCipherInfo('aes-128-ocb', { ivLength: 1 }) !== undefined,
  crypto.getCipherInfo('aes-128-ocb', { ivLength: 15 }) !== undefined,
  crypto.getCipherInfo('aes-128-ocb', { ivLength: 16 }) === undefined,
  crypto.getCipherInfo('aes-128-gcm', { ivLength: 20 }) !== undefined,
]);


// 64: getCipherInfo returns the caller's checked key and IV lengths. The
// ivLength 129 probe separates the local oracle's OpenSSL 4.1.1 from the
// OpenSSL 3.5 behavior this port implements.
add(() => [
  crypto.getCipherInfo('aes-128-gcm', { ivLength: 16 }),
  crypto.getCipherInfo('aes-128-ccm', { ivLength: 7 }),
  crypto.getCipherInfo('aes-128-ocb', { ivLength: 15 }),
  crypto.getCipherInfo('aes-128-ecb', { ivLength: 0 }),
  crypto.getCipherInfo('aes-128-gcm', { ivLength: 128 }),
  crypto.getCipherInfo('aes-128-gcm', { ivLength: 129 }),
]);


// 65-84: asymmetric key objects, part 2a. The keys themselves are fixed
// fixtures generated once by the oracle; only passphrase-protected exports
// are intentionally random and are checked by round-trip shape.
const keyfix = require('./keyfixtures.js');
function keyinfo(input, options) {
  const k = options === undefined ? crypto.createPrivateKey(input) : crypto.createPrivateKey({ key: input, ...options });
  return [k.type, k.asymmetricKeyType, k.asymmetricKeyDetails];
}
add(() => [
  keyinfo(keyfix.rsaPriv), keyinfo(keyfix.pssPriv), keyinfo(keyfix.ecPriv),
  keyinfo(keyfix.edPriv), keyinfo(keyfix.xPriv), keyinfo(keyfix.dsaPriv), keyinfo(keyfix.dhPriv),
]);
add(() => [keyfix.rsaPub, keyfix.pssPub, keyfix.ecPub, keyfix.edPub, keyfix.xPub, keyfix.dsaPub, keyfix.dhPub].map((pem) => {
  const k = crypto.createPublicKey(pem);
  return [k.type, k.asymmetricKeyType, k.asymmetricKeyDetails, k.export({ format: 'pem', type: 'spki' }) === pem];
}));
add(() => {
  const p = crypto.createPrivateKey(keyfix.rsaPriv);
  const q = crypto.createPrivateKey({ key: p.export({ format: 'der', type: 'pkcs8' }), format: 'der', type: 'pkcs8' });
  const r = crypto.createPrivateKey({ key: keyfix.rsaPkcs1Priv, format: 'pem', type: 'pkcs1' });
  const u = crypto.createPublicKey({ key: keyfix.rsaPkcs1Pub, format: 'pem', type: 'pkcs1' });
  return [p.equals(q), p.equals(r), u.export({ format: 'pem', type: 'spki' }) === keyfix.rsaPub, q.export({ format: 'der', type: 'pkcs8' })];
});
add(() => [
  crypto.createPrivateKey({ key: keyfix.rsaPrivEnc, passphrase: 'secret' }).export({ format: 'pem', type: 'pkcs8' }) === keyfix.rsaPriv,
  crypto.createPrivateKey({ key: keyfix.rsaSec1LegacyEnc, passphrase: 'secret' }).export({ format: 'pem', type: 'pkcs8' }) === keyfix.rsaPriv,
  err(() => crypto.createPrivateKey({ key: keyfix.rsaPrivEnc, passphrase: 'wrong' })),
  err(() => crypto.createPrivateKey(keyfix.rsaPrivEnc)),
]);
add(() => {
  const p = crypto.createPrivateKey(keyfix.rsaPriv);
  for (const format of ['pem', 'der']) {
    const encrypted = p.export({ format, type: 'pkcs8', cipher: 'aes-256-cbc', passphrase: 'secret' });
    const again = crypto.createPrivateKey({ key: encrypted, format, type: 'pkcs8', passphrase: 'secret' });
    if (!p.equals(again)) return false;
  }
  const legacy = p.export({ format: 'pem', type: 'pkcs1', cipher: 'aes-256-cbc', passphrase: 'secret' });
  return crypto.createPrivateKey({ key: legacy, passphrase: 'secret' }).equals(p);
});
add(() => ['rsaPriv', 'ecPriv', 'edPriv', 'xPriv'].map((name) => {
  const a = crypto.createPrivateKey(keyfix[name]);
  const j = a.export({ format: 'jwk' });
  const b = crypto.createPrivateKey({ key: j, format: 'jwk' });
  return [a.equals(b), j];
}));
add(() => [
  err(() => crypto.createPrivateKey(keyfix.pssPriv).export({ format: 'jwk' })),
  err(() => crypto.createPrivateKey(keyfix.dsaPriv).export({ format: 'jwk' })),
  err(() => crypto.createPrivateKey(keyfix.dhPriv).export({ format: 'jwk' })),
  err(() => crypto.createPrivateKey({ key: keyfix.edJwkPub, format: 'jwk' })),
  err(() => crypto.createPrivateKey({ key: { kty: 'OKP', crv: 'bad', x: 'AA', d: 'AA' }, format: 'jwk' })),
]);
add(() => {
  const k = crypto.createPublicKey({ key: keyfix.edJwkPriv, format: 'jwk' });
  return [k.type, k.asymmetricKeyType, k.export({ format: 'jwk' }), crypto.createPublicKey(keyfix.edPub).equals(k)];
});
add(() => [
  crypto.createPrivateKey(keyfix.rsaPriv).asymmetricKeyDetails,
  crypto.createPrivateKey(keyfix.pssPriv).asymmetricKeyDetails,
  crypto.createPrivateKey(keyfix.ecPriv).asymmetricKeyDetails,
  crypto.createPrivateKey(keyfix.dsaPriv).asymmetricKeyDetails,
  crypto.createPrivateKey(keyfix.edPriv).asymmetricKeyDetails,
]);
add(() => {
  const p = crypto.createPrivateKey(keyfix.edPriv);
  const raw = p.export({ format: 'raw-private' });
  const q = crypto.createPrivateKey({ key: raw, format: 'raw-private', asymmetricKeyType: 'ed25519' });
  const x = crypto.createPrivateKey(keyfix.xPriv);
  const xr = crypto.createPrivateKey({ key: x.export({ format: 'raw-private' }), format: 'raw-private', asymmetricKeyType: 'x25519' });
  return [raw, p.equals(q), x.equals(xr), err(() => p.export({ format: 'raw-seed' }))];
});
add(() => {
  const p = crypto.createPrivateKey(keyfix.ecPriv);
  const pub = crypto.createPublicKey(keyfix.ecPub);
  const compressed = pub.export({ format: 'raw-public', type: 'compressed' });
  const uncompressed = pub.export({ format: 'raw-public', type: 'uncompressed' });
  const q = crypto.createPrivateKey({ key: p.export({ format: 'raw-private' }), format: 'raw-private', asymmetricKeyType: 'ec', namedCurve: 'prime256v1' });
  return [compressed, uncompressed, p.equals(q), err(() => pub.export({ format: 'raw-public', type: 'hybrid' }))];
});
add(() => {
  const a = crypto.createPrivateKey(keyfix.rsaPriv);
  const b = crypto.createPublicKey(keyfix.rsaPub);
  const c = crypto.createPublicKey(a);
  const d = crypto.createPrivateKey(keyfix.ecPriv);
  const s = crypto.createSecretKey(Buffer.alloc(8));
  return [a.equals(a), a.equals(b), b.equals(c), b.equals(b), a.equals(d), s.equals(crypto.createSecretKey(Buffer.alloc(8))), s.equals(a)];
});
add(() => [
  err(() => crypto.createPublicKey('garbage')),
  err(() => crypto.createPrivateKey(keyfix.rsaPub)),
  err(() => crypto.createPublicKey(keyfix.rsaPriv).export({ format: 'pem', type: 'pkcs1' })),
  err(() => crypto.createPrivateKey(keyfix.ecPriv).export({ format: 'pem', type: 'pkcs1' })),
  err(() => crypto.createPrivateKey(keyfix.rsaPriv).export()),
]);
add(() => {
  const p = crypto.createPrivateKey(keyfix.rsaPriv);
  return [
    p.export({ format: 'pem', type: 'pkcs8' }) === keyfix.rsaPriv,
    p.export({ format: 'pem', type: 'pkcs1' }) === keyfix.rsaPkcs1Priv,
    crypto.createPublicKey(keyfix.rsaPub).export({ format: 'pem', type: 'pkcs1' }) === keyfix.rsaPkcs1Pub,
    crypto.createPrivateKey(keyfix.ecPriv).export({ format: 'pem', type: 'sec1' }) === keyfix.ecSec1,
  ];
});
add(() => {
  const p = crypto.createPrivateKey(keyfix.edPriv);
  const x = crypto.createPrivateKey(keyfix.xPriv);
  return [p.type, p.asymmetricKeyType, p.asymmetricKeyDetails, p.symmetricKeySize, x.type, x.asymmetricKeyType, crypto.createSecretKey(Buffer.alloc(7)).symmetricKeySize];
});


// 80-94: key generation, signatures, RSA encryption and Diffie-Hellman.
add(() => {
  const rsa = crypto.generateKeyPairSync('rsa', { modulusLength: 1024, publicExponent: 0x10001 });
  const pss = crypto.generateKeyPairSync('rsa-pss', { modulusLength: 1024, hashAlgorithm: 'sha512' });
  const plainPss = crypto.generateKeyPairSync('rsa-pss', { modulusLength: 1024 });
  return [
    rsa.privateKey.asymmetricKeyDetails, rsa.publicKey.type,
    pss.privateKey.asymmetricKeyDetails, plainPss.privateKey.asymmetricKeyDetails,
  ];
});
add(() => {
  const ec = crypto.generateKeyPairSync('ec', { namedCurve: 'P-256' });
  const ed = crypto.generateKeyPairSync('ed25519');
  const x = crypto.generateKeyPairSync('x25519');
  const ml = crypto.generateKeyPairSync('ml-dsa-44');
  const kem = crypto.generateKeyPairSync('ml-kem-768');
  return [
    ec.privateKey.asymmetricKeyDetails, ec.publicKey.export({ format: 'pem', type: 'spki' }).length,
    ed.privateKey.asymmetricKeyType, ed.privateKey.export({ format: 'pem', type: 'pkcs8' }).length,
    x.privateKey.asymmetricKeyType, ml.privateKey.export({ format: 'raw-seed' }).length,
    kem.publicKey.export({ format: 'pem', type: 'spki' }).length, kem.privateKey.export({ format: 'raw-seed' }).length,
  ];
});
add(() => {
  const dsa = crypto.generateKeyPairSync('dsa', { modulusLength: 1024, divisorLength: 160 });
  const dh = crypto.generateKeyPairSync('dh', { group: 'modp5' });
  const aes = crypto.generateKeySync('aes', { length: 256 });
  const hmac = crypto.generateKeySync('hmac', { length: 20 });
  return [dsa.privateKey.asymmetricKeyDetails, dh.privateKey.asymmetricKeyType, aes.type, aes.symmetricKeySize, hmac.type, hmac.symmetricKeySize];
});
add(() => {
  const pair = crypto.generateKeyPairSync('rsa', {
    modulusLength: 1024,
    publicKeyEncoding: { format: 'der', type: 'spki' },
    privateKeyEncoding: { format: 'pem', type: 'pkcs1' },
  });
  const jwk = crypto.generateKeyPairSync('ed25519', {
    publicKeyEncoding: { format: 'jwk' },
    privateKeyEncoding: { format: 'jwk' },
  });
  return [Buffer.isBuffer(pair.publicKey), pair.publicKey.length, pair.privateKey.startsWith('-----BEGIN RSA PRIVATE KEY-----'), jwk.publicKey.kty, jwk.publicKey.crv, jwk.publicKey.x.length, jwk.privateKey.d !== undefined];
});
add(() => new Promise((resolve, reject) => {
  crypto.generateKeyPair('ec', { namedCurve: 'prime256v1' }, (error, publicKey, privateKey) => {
    if (error) return reject(error);
    resolve([publicKey.type, privateKey.type, privateKey.asymmetricKeyDetails]);
  });
}));
add(() => [
  err(() => crypto.generateKeyPairSync('x448')),
  err(() => crypto.generateKeyPairSync('ed448')),
  err(() => crypto.generateKeyPairSync('ml-kem-512')),
  err(() => crypto.generateKeyPairSync('slh-dsa-sha2-128s')),
  err(() => crypto.generateKeyPairSync('ec', { namedCurve: 'secp256k1' })),
  err(() => crypto.generateKeyPairSync('ec', { namedCurve: 'brainpoolP256r1' })),
]);
add(() => {
  const sig = crypto.sign('sha256', Buffer.from('abc'), keyfix.rsaPriv);
  return [sig, crypto.verify('sha256', Buffer.from('abc'), keyfix.rsaPub, sig), crypto.verify('sha256', Buffer.from('abd'), keyfix.rsaPub, sig)];
});
add(() => {
  const sig = crypto.sign('sha256', Buffer.from('abc'), { key: keyfix.pssPriv, padding: crypto.constants.RSA_PKCS1_PSS_PADDING, saltLength: 32 });
  return [sig.length, crypto.verify('sha256', Buffer.from('abc'), { key: keyfix.pssPub, padding: crypto.constants.RSA_PKCS1_PSS_PADDING, saltLength: 32 }, sig)];
});
add(() => {
  const opt = { key: keyfix.ecPriv, dsaEncoding: 'ieee-p1363' };
  const sig = crypto.sign('sha256', Buffer.from('abc'), opt);
  const verifyOpt = { key: keyfix.ecPub, dsaEncoding: 'ieee-p1363' };
  const dsaSig = crypto.sign('sha256', Buffer.from('abc'), { key: keyfix.dsaPriv, dsaEncoding: 'ieee-p1363' });
  return [
    sig.length, crypto.verify('sha256', Buffer.from('abc'), verifyOpt, sig),
    dsaSig.length, crypto.verify('sha256', Buffer.from('abc'), { key: keyfix.dsaPub, dsaEncoding: 'ieee-p1363' }, dsaSig),
  ];
});
add(() => {
  const ed = crypto.createPrivateKey(keyfix.edPriv);
  const pub = crypto.createPublicKey(keyfix.edPub);
  const sig = crypto.sign(null, Buffer.from('abc'), ed);
  const ml = crypto.generateKeyPairSync('ml-dsa-44');
  const msig = crypto.sign(null, Buffer.from('abc'), ml.privateKey);
  return [sig.length, crypto.verify(null, Buffer.from('abc'), pub, sig), msig.length, crypto.verify(null, Buffer.from('abc'), ml.publicKey, msig)];
});
add(() => new Promise((resolve, reject) => {
  const key = crypto.generateKeyPairSync('ed25519');
  crypto.sign(null, Buffer.from('abc'), key.privateKey, (error, sig) => {
    if (error) return reject(error);
    crypto.verify(null, Buffer.from('abc'), key.publicKey, sig, (error2, valid) => {
      if (error2) return reject(error2);
      resolve([sig.length, valid]);
    });
  });
}));
add(() => {
  const encrypted = crypto.publicEncrypt(keyfix.rsaPub, Buffer.from('abc'));
  const hashed = crypto.publicEncrypt({ key: keyfix.rsaPub, oaepHash: 'sha256' }, Buffer.from('abc'));
  const pkcs1 = crypto.publicEncrypt({ key: keyfix.rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.from('abc'));
  return [
    encrypted.length, crypto.privateDecrypt(keyfix.rsaPriv, encrypted).toString(),
    crypto.privateDecrypt({ key: keyfix.rsaPriv, oaepHash: 'sha256' }, hashed).toString(),
    crypto.privateDecrypt({ key: keyfix.rsaPriv, padding: crypto.constants.RSA_PKCS1_PADDING }, pkcs1).toString(),
  ];
});
add(() => {
  const signed = crypto.privateEncrypt(keyfix.rsaPriv, Buffer.from('abc'));
  const rawInput = Buffer.alloc(128); rawInput[127] = 7;
  const raw = crypto.publicEncrypt({ key: keyfix.rsaPub, padding: crypto.constants.RSA_NO_PADDING }, rawInput);
  return [
    signed.length, crypto.publicDecrypt(keyfix.rsaPub, signed).toString(),
    raw.length, crypto.privateDecrypt({ key: keyfix.rsaPriv, padding: crypto.constants.RSA_NO_PADDING }, raw).equals(rawInput),
    err(() => crypto.privateDecrypt(keyfix.rsaPriv, Buffer.alloc(128))),
    err(() => crypto.publicEncrypt(keyfix.ecPub, Buffer.from('abc'))),
    err(() => crypto.publicEncrypt(keyfix.rsaPub, Buffer.alloc(200))),
  ];
});
add(() => {
  const group = crypto.createDiffieHellmanGroup('modp5');
  const prime = group.getPrime();
  const a = crypto.createDiffieHellman(prime);
  const b = crypto.createDiffieHellman(prime);
  a.setPrivateKey(Buffer.from('02', 'hex'));
  b.setPrivateKey(Buffer.from('03', 'hex'));
  const x = a.generateKeys();
  const y = b.generateKeys();
  return [x, y, a.computeSecret(y), b.computeSecret(x), prime.length, group.getGenerator(), group.verifyError];
});
add(() => [
  crypto.createDiffieHellmanGroup('modp1').getPrime().length,
  crypto.createDiffieHellmanGroup('modp2').getPrime().length,
  crypto.createDiffieHellmanGroup('modp14').getPrime().length,
  crypto.createDiffieHellmanGroup('modp15').getPrime().length,
  crypto.createDiffieHellmanGroup('modp16').getPrime().length,
  crypto.createDiffieHellmanGroup('modp17').getPrime().length,
  crypto.createDiffieHellmanGroup('modp18').getPrime().length,
  err(() => crypto.createDiffieHellmanGroup('oakley1')),
  err(() => crypto.createDiffieHellman(256)),
]);
add(() => {
  const a = crypto.createECDH('prime256v1');
  const b = crypto.createECDH('prime256v1');
  a.setPrivateKey(Buffer.alloc(32, 1));
  b.setPrivateKey(Buffer.alloc(32, 2));
  const compressed = a.getPublicKey(null, 'compressed');
  const uncompressed = b.getPublicKey();
  return [compressed, uncompressed, a.computeSecret(uncompressed), crypto.ECDH.convertKey(uncompressed, 'prime256v1', null, null, 'compressed')];
});
add(() => [
  crypto.diffieHellman({ privateKey: crypto.createPrivateKey(keyfix.dhPriv), publicKey: crypto.createPublicKey(keyfix.dhPub) }),
  crypto.diffieHellman({ privateKey: crypto.createPrivateKey(keyfix.ecPriv), publicKey: crypto.createPublicKey(keyfix.ecPub) }),
  crypto.diffieHellman({ privateKey: crypto.createPrivateKey(keyfix.xPriv), publicKey: crypto.createPublicKey(keyfix.xPub) }),
  err(() => crypto.createECDH('secp256k1')),
  crypto.getCurves(),
]);


module.exports = cases;

// Differential cases for Node's crypto module, part 4: crypto.encapsulate
// and crypto.decapsulate, the digests OpenSSL 3.5 provides that getHashes
// lists, KeyObject.from of asymmetric CryptoKeys, and the features Ramune
// does not implement. Random keys, ciphertexts and shared keys are checked by
// lengths and round trips; kemfixtures.js holds key pairs and ciphertexts
// node made, which must decapsulate to the shared keys node got.
'use strict';

const crypto = require('crypto');
const keyfix = require('./keyfixtures.js');
const kemfix = require('./kemfixtures.js');
const cases = [];
function add(fn) { cases.push(fn); }
function hex(x) { return Buffer.from(x).toString('hex'); }
function err(fn) {
  try { fn(); return null; } catch (e) {
    return { name: e.name, code: e.code === undefined ? null : e.code, message: String(e.message), library: e.library === undefined ? null : e.library, reason: e.reason === undefined ? null : e.reason };
  }
}

// 0-7: getHashes and the fixed and extendable-output digests.
add(() => crypto.getHashes());
add(() => ['sm3', 'keccak-224', 'keccak-256', 'keccak-384', 'keccak-512', 'sha256-192', 'ssl3-md5', 'ssl3-sha1'].map((a) => [a, crypto.createHash(a).update('abc').digest('hex')]));
add(() => ['', 'abc', 'abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmno'].map((s) => crypto.createHash('sm3').update(s).digest('hex')));
add(() => ['RSA-SM3', 'sm3WithRSAEncryption', 'sha-256/192', 'sha2-256/192'].map((a) => crypto.createHash(a).update('abc').digest('hex')));
add(() => [16, 20, 32].map((n) => [n, crypto.createHash('cshake128', { outputLength: n }).update('abc').digest('hex'), crypto.createHash('cshake-keccak-128', { outputLength: n }).update('abc').digest('hex'), crypto.createHash('keccak-kmac128', { outputLength: n }).update('abc').digest('hex')]));
add(() => [crypto.createHash('cshake128', { outputLength: 32, customization: 'S' }).update('abc').digest('hex'), crypto.hash('cshake256', 'abc', { outputLength: 32, customization: 'S' })]);
add(() => [err(() => crypto.createHash('cshake128', { outputLength: 32, functionName: 'N' })), err(() => crypto.createHash('sha256', { outputLength: 32, customization: 'S' })), err(() => crypto.createHmac('cshake128', 'k'))]);
add(() => [crypto.createHmac('sha256-192', 'key').update('abc').digest('hex'), crypto.createHmac('sm3', 'key').update('abc').digest('hex'), crypto.createHmac('keccak-256', 'key').update('abc').digest('hex')]);

// 8-10: the RSA spellings of SHA-3 and SM3 sign and verify. RSA-PSS sign
// output is random, so only verification and length are output.
add(() => {
  const { privateKey, publicKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 1024 });
  const out = [];
  for (const alg of ['id-rsassa-pkcs1-v1_5-with-sha3-256', 'RSA-SHA3-384', 'RSA-SM3', 'sm3WithRSAEncryption']) {
    const sig = crypto.sign(alg, 'abc', privateKey);
    out.push([alg, sig.length, crypto.verify(alg, 'abc', publicKey, sig), crypto.verify(alg, 'abcd', publicKey, sig)]);
  }
  return out;
});
add(() => err(() => crypto.createHash('keccak-511')));
add(() => crypto.createHash('cshake256', { outputLength: 64 }).update('abc').copy().digest('hex'));

// 11-18: crypto.encapsulate/decapsulate for ML-KEM, RSA, EC and X25519.
function kemCase(type, options, sharedLength, ciphertextLength) {
  return () => {
    const { publicKey, privateKey } = crypto.generateKeyPairSync(type, options);
    const first = crypto.encapsulate(publicKey);
    const back = crypto.decapsulate(privateKey, first.ciphertext);
    return [first.sharedKey.length, first.ciphertext.length, back.length, Buffer.compare(first.sharedKey, back) === 0,
      first.sharedKey.length === sharedLength, first.ciphertext.length === ciphertextLength, Buffer.isBuffer(first.sharedKey)];
  };
}
add(kemCase('ml-kem-768', {}, 32, 1088));
add(kemCase('ml-kem-1024', {}, 32, 1568));
add(kemCase('rsa', { modulusLength: 1024 }, 128, 128));
add(kemCase('ec', { namedCurve: 'P-256' }, 32, 65));
add(kemCase('ec', { namedCurve: 'P-384' }, 48, 97));
add(kemCase('ec', { namedCurve: 'P-521' }, 64, 133));
add(kemCase('x25519', {}, 32, 32));
add(() => new Promise((resolve) => {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ml-kem-768');
  crypto.encapsulate(publicKey, (e1, first) => {
    if (e1) return resolve({ name: e1.name, code: e1.code, message: e1.message });
    crypto.decapsulate(privateKey, first.ciphertext, (e2, back) => resolve([e1, e2, first.sharedKey.length, first.ciphertext.length, Buffer.compare(first.sharedKey, back) === 0]));
  });
}));

// 19-21: KEM failure behavior. Flipped ML-KEM and RSA/X25519 ciphertexts
// still decapsulate (implicit rejection or the RSA permutation); invalid EC
// points and wrong lengths are operation failures.
add(() => {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ml-kem-768');
  const first = crypto.encapsulate(publicKey);
  const flip = Buffer.from(first.ciphertext); flip[0] ^= 1;
  const bad = crypto.decapsulate(privateKey, flip);
  return [bad.length, Buffer.compare(bad, first.sharedKey) !== 0,
    err(() => crypto.decapsulate(privateKey, Buffer.alloc(0))), err(() => crypto.decapsulate(privateKey, first.ciphertext.subarray(1)))];
});
add(() => {
  const { publicKey, privateKey } = crypto.generateKeyPairSync('ec', { namedCurve: 'P-256' });
  const first = crypto.encapsulate(publicKey);
  const flip = Buffer.from(first.ciphertext); flip[1] ^= 1;
  return [err(() => crypto.decapsulate(privateKey, flip)), err(() => crypto.decapsulate(privateKey, Buffer.alloc(0)))];
});
add(() => {
  const ed = crypto.generateKeyPairSync('ed25519');
  return [err(() => crypto.encapsulate(ed.publicKey)), err(() => crypto.encapsulate())];
});

// 22-27: every digest the cases above name, over inputs of the lengths
// around each block size, fed in two updates with a copy taken between them;
// the XOFs at several output lengths; HMAC and crypto.hash. Digests are cut
// to 16 hex digits to keep the fixture small.
function input(n) {
  const b = Buffer.alloc(n);
  let x = (n * 2654435761) >>> 0;
  for (let i = 0; i < n; i++) { x = (x * 1103515245 + 12345) >>> 0; b[i] = x >>> 24; }
  return b;
}
const inputLengths = [0, 1, 3, 55, 56, 63, 64, 65, 71, 72, 73, 103, 104, 105, 127, 128, 129, 135, 136, 137, 143, 144, 145, 167, 168, 169, 200, 1000, 4096, 10007];
function digests(name) {
  const out = [];
  for (const n of inputLengths) {
    const buf = input(n);
    const h = crypto.createHash(name);
    h.update(buf.subarray(0, n >> 1));
    const c = h.copy();
    h.update(buf.subarray(n >> 1));
    c.update(buf.subarray(n >> 1));
    const d = h.digest('hex');
    out.push(d === c.digest('hex') ? d.slice(0, 16) : 'copy differs');
  }
  for (const outputLength of [0, 1, 16, 33, 200]) {
    try { out.push(crypto.createHash(name, { outputLength }).update(input(77)).digest('hex').slice(0, 16)); }
    catch (e) { out.push(e.code === undefined ? e.message : e.code); }
  }
  try { out.push(crypto.createHmac(name, 'key').update(input(300)).digest('hex').slice(0, 16)); }
  catch (e) { out.push(e.code === undefined ? e.message : e.code); }
  try { out.push(crypto.hash(name, input(99), 'hex').slice(0, 16)); }
  catch (e) { out.push(e.code === undefined ? e.message : e.code); }
  return out;
}
add(() => ['sm3', 'sha256-192', 'ssl3-md5', 'ssl3-sha1'].map((name) => [name, digests(name)]));
add(() => ['keccak-224', 'keccak-256', 'keccak-384', 'keccak-512'].map((name) => [name, digests(name)]));
add(() => ['cshake128', 'cshake256', 'cshake-keccak-128', 'cshake-keccak-256'].map((name) => [name, digests(name)]));
add(() => ['keccak-kmac-128', 'keccak-kmac-256'].map((name) => [name, digests(name)]));
// The aliases getHashes lists give their algorithm's digests.
add(() => [['RSA-SM3', 'sm3'], ['sm3WithRSAEncryption', 'sm3'], ['sha-256/192', 'sha256-192'], ['sha2-256/192', 'sha256-192'],
  ['cshake-128', 'cshake128'], ['cshake-256', 'cshake256'], ['keccak-kmac128', 'keccak-kmac-128'], ['keccak-kmac256', 'keccak-kmac-256'],
  ['id-rsassa-pkcs1-v1_5-with-sha3-256', 'sha3-256'], ['id-rsassa-pkcs1-v1_5-with-sha3-512', 'sha3-512']]
  .map(([alias, name]) => [alias, crypto.createHash(alias).update(input(500)).digest('hex') === crypto.createHash(name).update(input(500)).digest('hex')]));
// cSHAKE's customization string at lengths around the rate (Node refuses
// one with a NUL byte).
function noNul(n) {
  const b = input(n);
  for (let i = 0; i < b.length; i++) if (b[i] === 0) b[i] = 1;
  return b;
}
add(() => [[0, 1, 135, 136, 167, 168, 300, 512, 513].map((n) => {
  try {
    return [n,
      crypto.createHash('cshake128', { outputLength: 32, customization: noNul(n) }).update(input(n + 1)).digest('hex'),
      crypto.createHash('cshake256', { outputLength: 64, customization: noNul(n) }).update(input(n + 1)).digest('hex')];
  } catch (e) {
    return [n, e.code, e.message];
  }
}), err(() => crypto.createHash('cshake128', { outputLength: 32, customization: Buffer.from([65, 0, 66]) }))]);

// 28-31: node's ciphertexts decapsulate to node's shared keys, a key's
// public half is the fixture's public key, and the other direction round
// trips; both with and without a callback.
add(() => Object.keys(kemfix).map((name) => {
  const f = kemfix[name];
  const priv = crypto.createPrivateKey(f.priv);
  const pub = crypto.createPublicKey(f.pub);
  const shared = crypto.decapsulate(priv, Buffer.from(f.ciphertext, 'base64'));
  const again = crypto.encapsulate(pub);
  return [name, hex(shared) === f.shared, shared.length, crypto.createPublicKey(priv).equals(pub),
    Buffer.compare(crypto.decapsulate(priv, again.ciphertext), again.sharedKey) === 0, again.ciphertext.length];
}));
add(() => Promise.all(Object.keys(kemfix).map((name) => new Promise((resolve) => {
  const f = kemfix[name];
  crypto.decapsulate(f.priv, Buffer.from(f.ciphertext, 'base64'), (error, shared) => {
    resolve([name, error, error ? null : hex(shared) === f.shared]);
  });
}))));
// Keys given as PEM strings and as private keys for encapsulation, as Node
// accepts them.
add(() => ['mlkem768', 'rsa', 'p384', 'x25519'].map((name) => {
  const f = kemfix[name];
  const fromPem = crypto.encapsulate(f.pub);
  const fromPrivate = crypto.encapsulate(crypto.createPrivateKey(f.priv));
  return [name, Buffer.compare(crypto.decapsulate(f.priv, fromPem.ciphertext), fromPem.sharedKey) === 0,
    Buffer.compare(crypto.decapsulate(f.priv, fromPrivate.ciphertext), fromPrivate.sharedKey) === 0];
}));
// Ciphertexts of the wrong length or out of range, and keys of the wrong kind.
add(() => {
  const rsa = crypto.createPrivateKey(kemfix.rsa.priv);
  const x = crypto.createPrivateKey(kemfix.x25519.priv);
  const p256 = crypto.createPrivateKey(kemfix.p256.priv);
  const ml = crypto.createPrivateKey(kemfix.mlkem1024.priv);
  return [
    err(() => crypto.decapsulate(rsa, Buffer.alloc(127, 1))),
    err(() => crypto.decapsulate(rsa, Buffer.alloc(129, 1))),
    err(() => crypto.decapsulate(rsa, Buffer.alloc(128, 0xff))),
    err(() => crypto.decapsulate(x, Buffer.alloc(32))),
    err(() => crypto.decapsulate(x, Buffer.alloc(31, 1))),
    err(() => crypto.decapsulate(p256, Buffer.alloc(65, 0))),
    err(() => crypto.decapsulate(ml, Buffer.alloc(1088, 1))),
    err(() => crypto.decapsulate(crypto.createPublicKey(kemfix.p256.pub), Buffer.from(kemfix.p256.ciphertext, 'base64'))),
    err(() => crypto.encapsulate(crypto.createPrivateKey(keyfix.edPriv))),
    err(() => crypto.encapsulate(crypto.createSecretKey(Buffer.alloc(16)))),
    err(() => crypto.decapsulate(rsa)),
  ];
});

// 32-33: KeyObject.from of asymmetric CryptoKeys gives the key as a
// KeyObject, which exports, compares and signs as the key itself.
const fromCases = [
  ['ed', { name: 'Ed25519' }, ['sign'], ['verify'], keyfix.edPriv],
  ['ec', { name: 'ECDSA', namedCurve: 'P-256' }, ['sign'], ['verify'], keyfix.ecPriv],
  ['rsa', { name: 'RSA-PSS', hash: 'SHA-256' }, ['sign'], ['verify'], keyfix.rsaPriv],
  ['x', { name: 'X25519' }, ['deriveBits'], [], keyfix.xPriv],
];
add(async () => {
  const out = [];
  for (const [label, algorithm, privateUsages, publicUsages, pem] of fromCases) {
    const priv = crypto.createPrivateKey(pem);
    const jwk = priv.export({ format: 'jwk' });
    const { d, ...publicJwk } = jwk;
    const cryptoPriv = await crypto.subtle.importKey('jwk', jwk, algorithm, true, privateUsages);
    const cryptoPub = await crypto.subtle.importKey('jwk', publicJwk, algorithm, true, publicUsages);
    const fromPriv = crypto.KeyObject.from(cryptoPriv);
    const fromPub = crypto.KeyObject.from(cryptoPub);
    out.push([label, fromPriv.type, fromPriv.asymmetricKeyType, fromPub.type, fromPub.asymmetricKeyType,
      fromPriv.equals(priv), fromPub.equals(crypto.createPublicKey(priv)),
      JSON.stringify(fromPub.export({ format: 'jwk' })) === JSON.stringify(crypto.createPublicKey(priv).export({ format: 'jwk' })),
      hex(fromPriv.export({ type: 'pkcs8', format: 'der' })) === hex(priv.export({ type: 'pkcs8', format: 'der' }))]);
  }
  return out;
});
add(async () => {
  const pair = await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify']);
  const priv = crypto.KeyObject.from(pair.privateKey);
  const pub = crypto.KeyObject.from(pair.publicKey);
  const signature = crypto.sign(null, Buffer.from('message'), priv);
  return [crypto.verify(null, Buffer.from('message'), pub, signature),
    await crypto.subtle.verify({ name: 'Ed25519' }, pair.publicKey, signature, Buffer.from('message')),
    crypto.createPublicKey(priv).equals(pub), require('util').types.isCryptoKey(pair.publicKey),
    require('util').types.isKeyObject(pub)];
});

// 34-35: features Ramune does not implement throw Node's error for a feature
// that is unavailable on the platform (pinned: Node implements them).
const certificate = "-----BEGIN CERTIFICATE-----\nMIICQDCCASigAwIBAgICEAMwDQYJKoZIhvcNAQELBQAwPTELMAkGA1UEBhMCVVMx\nFTATBgNVBAoTDFJhbXVuZSBUZXN0czEXMBUGA1UEAxMOUmFtdW5lIFRlc3QgQ0Ew\nHhcNMjQwMTAyMDMwNDA1WhcNMzQwMTAyMDMwNDA1WjAfMR0wGwYDVQQDExRlZDI1\nNTE5LmV4YW1wbGUudGVzdDAqMAUGAytlcAMhABmcOB9GExuIcKXSa6aU/yau171E\n6yZdw9FU0XlY84A0o2IwYDAOBgNVHQ8BAf8EBAMCB4AwDAYDVR0TAQH/BAIwADAf\nBgNVHSMEGDAWgBSTG8qBQBbnDNwOp5mC8ebouC3GozAfBgNVHREEGDAWghRlZDI1\nNTE5LmV4YW1wbGUudGVzdDANBgkqhkiG9w0BAQsFAAOCAQEAx7Rd1yFA8mO8hsS0\navFukDIDNL9+v50fnBrTYB1VonJog/iHRdzqpT9Fhpe64bwcs2vBFlvPOSKPs3tv\nlpfN2a8cqFn41KjTbCfIpVnnvwx7Amt/qv+4eRfDP+4EFqhMCj1Wk000AqntMTkk\nNzxL9q0xdF8L0ZxyYcIBHgmGiakGWySEqVT0+dMo0sh3MFvEdcZNYVMfcAS4ZB2X\niD649rnakNLVNz/+EUXQvgVIkd5PWPLiMAMBejMC85Q3QrH+0+Esaat9/hcKe4O0\niP7QbX4MBmR99jGDibsBZF+QRxcSKRDIjUz16WDYPVXwTMxoOUL5SPxYFbsfY2Xx\n3FkEPQ==\n-----END CERTIFICATE-----\n";
add(() => {
  try {
    const x = new crypto.X509Certificate(certificate);
    return [x.subject, x.issuer, x.serialNumber, x.fingerprint256];
  } catch (e) {
    return { name: e.name, code: e.code, message: e.message };
  }
});
add(() => {
  try {
    crypto.parsePKCS12(Buffer.alloc(4));
    return null;
  } catch (e) {
    return { name: e.name, code: e.code, message: e.message };
  }
});

// 36-37: crypto.argon2 with each algorithm, with a secret and associated
// data, and with more than 255 lanes; the last value of case 36 is RFC
// 9106's Argon2d test vector (section 5.1).
add(() => [['argon2d', 'argon2i', 'argon2id'].map((algorithm) => [algorithm,
  hex(crypto.argon2Sync(algorithm, { message: 'password', nonce: '0123456789abcdef', parallelism: 2, tagLength: 32, memory: 64, passes: 2 })),
  hex(crypto.argon2Sync(algorithm, { message: 'password', nonce: '0123456789abcdef', parallelism: 2, tagLength: 32, memory: 64, passes: 2, secret: 'key', associatedData: 'data' })),
  hex(crypto.argon2Sync(algorithm, { message: input(100), nonce: input(17), parallelism: 300, tagLength: 64, memory: 2400, passes: 1 }))]),
  hex(crypto.argon2Sync('argon2d', { message: Buffer.alloc(32, 1), nonce: Buffer.alloc(16, 2), secret: Buffer.alloc(8, 3), associatedData: Buffer.alloc(12, 4), parallelism: 4, tagLength: 32, memory: 32, passes: 3 }))]);
add(() => new Promise((resolve) => {
  crypto.argon2('argon2d', { message: 'password', nonce: '0123456789abcdef', parallelism: 4, tagLength: 16, memory: 32, passes: 3, secret: Buffer.from([1, 2, 3]), associatedData: Buffer.alloc(5, 4) },
    (error, key) => resolve([error, error ? null : hex(key)]));
}));

// 38-39: keyObject.toCryptoKey makes the CryptoKey importKey makes from the
// key, which KeyObject.from turns back into the same key. Errors compare by
// name and DOMException code: Ramune's WebCrypto has messages of its own.
function cryptoKeyShape(k) {
  const a = k.algorithm;
  return [k.type, k.extractable, a.name, a.hash ? a.hash.name : null, a.namedCurve || null,
    a.length === undefined ? null : a.length, a.modulusLength === undefined ? null : a.modulusLength,
    a.publicExponent ? hex(a.publicExponent) : null, k.usages.join(',')];
}
function failure(fn) {
  try { return ['ok', cryptoKeyShape(fn())]; } catch (e) { return [e.name, typeof e.code === 'number' ? e.code : null]; }
}
add(async () => {
  const secret = crypto.createSecretKey(Buffer.alloc(16, 7));
  const secret32 = crypto.createSecretKey(Buffer.alloc(32, 9));
  const rsa = crypto.createPrivateKey(keyfix.rsaPriv);
  const rsaPub = crypto.createPublicKey(keyfix.rsaPub);
  const ec = crypto.createPrivateKey(keyfix.ecPriv);
  const ecPub = crypto.createPublicKey(keyfix.ecPub);
  const ed = crypto.createPrivateKey(keyfix.edPriv);
  const edPub = crypto.createPublicKey(keyfix.edPub);
  const x = crypto.createPrivateKey(keyfix.xPriv);
  const p384 = crypto.createPrivateKey(kemfix.p384.priv);
  const conversions = [
    [secret, { name: 'HMAC', hash: 'SHA-256' }, true, ['sign', 'verify']],
    [secret, { name: 'HMAC', hash: 'SHA-384', length: 128 }, false, ['verify']],
    [secret, 'AES-GCM', true, ['decrypt', 'encrypt']],
    [secret32, { name: 'AES-CBC' }, true, ['encrypt']],
    [secret, 'AES-KW', true, ['wrapKey', 'unwrapKey']],
    [secret, 'HKDF', false, ['deriveBits', 'deriveKey']],
    [secret, 'PBKDF2', false, ['deriveKey']],
    [rsa, { name: 'RSA-PSS', hash: 'SHA-256' }, true, ['sign']],
    [rsa, { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-512' }, false, ['sign']],
    [rsa, { name: 'RSA-OAEP', hash: 'SHA-1' }, true, ['decrypt', 'unwrapKey']],
    [rsaPub, { name: 'RSA-OAEP', hash: 'SHA-256' }, true, ['encrypt']],
    [rsaPub, { name: 'RSA-PSS', hash: 'SHA-256' }, true, []],
    [ec, { name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign']],
    [ecPub, { name: 'ECDSA', namedCurve: 'P-256' }, true, ['verify']],
    [ec, { name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits']],
    [p384, { name: 'ECDH', namedCurve: 'P-384' }, false, ['deriveKey']],
    [ed, 'Ed25519', true, ['sign']],
    [edPub, { name: 'Ed25519' }, true, ['verify']],
    [x, 'X25519', true, ['deriveBits']],
  ];
  const out = conversions.map(([key, algorithm, extractable, usages]) => {
    const k = key.toCryptoKey(algorithm, extractable, usages);
    return [cryptoKeyShape(k), require('util').types.isCryptoKey(k), crypto.KeyObject.from(k).equals(key)];
  });
  const signature = await crypto.subtle.sign('Ed25519', ed.toCryptoKey('Ed25519', false, ['sign']), Buffer.from('message'));
  out.push(crypto.verify(null, Buffer.from('message'), edPub, Buffer.from(signature)));
  const mac = await crypto.subtle.sign('HMAC', secret.toCryptoKey({ name: 'HMAC', hash: 'SHA-256' }, false, ['sign']), Buffer.from('data'));
  out.push(hex(mac) === crypto.createHmac('sha256', secret).update('data').digest('hex'));
  return out;
});
add(() => {
  const secret = crypto.createSecretKey(Buffer.alloc(16, 7));
  const rsa = crypto.createPrivateKey(keyfix.rsaPriv);
  const pss = crypto.createPrivateKey(keyfix.pssPriv);
  const ec = crypto.createPrivateKey(keyfix.ecPriv);
  const ed = crypto.createPrivateKey(keyfix.edPriv);
  const dsa = crypto.createPrivateKey(keyfix.dsaPriv);
  return [
    failure(() => secret.toCryptoKey('RSA-PSS', true, ['sign'])),
    failure(() => secret.toCryptoKey('FOO', true, ['sign'])),
    failure(() => secret.toCryptoKey({ name: 'HMAC', hash: 'SHA-256' }, true, [])),
    failure(() => secret.toCryptoKey({ name: 'HMAC', hash: 'SHA-256' }, true, ['encrypt'])),
    failure(() => secret.toCryptoKey('HKDF', true, ['deriveBits'])),
    failure(() => crypto.createSecretKey(Buffer.alloc(15)).toCryptoKey('AES-GCM', true, ['encrypt'])),
    failure(() => rsa.toCryptoKey({ name: 'RSA-PSS', hash: 'SHA-256' }, true, [])),
    failure(() => rsa.toCryptoKey({ name: 'RSA-PSS', hash: 'SHA-256' }, true, ['verify'])),
    failure(() => rsa.toCryptoKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign'])),
    failure(() => pss.toCryptoKey({ name: 'RSA-PSS', hash: 'SHA-256' }, true, ['sign'])),
    failure(() => ec.toCryptoKey({ name: 'ECDSA', namedCurve: 'P-384' }, true, ['sign'])),
    failure(() => ed.toCryptoKey('X25519', true, ['deriveBits'])),
    failure(() => ed.toCryptoKey('Ed25519', true, ['verify'])),
    failure(() => dsa.toCryptoKey('Ed25519', true, ['sign'])),
    failure(() => ed.toCryptoKey()),
    failure(() => ed.toCryptoKey('Ed25519', true, ['sign', 'bogus'])),
    failure(() => ed.toCryptoKey('Ed25519', true, 'sign')),
    // The arguments are converted before the key is read.
    failure(() => crypto.KeyObject.prototype.toCryptoKey.call({}, 'AES-GCM', true, 'encrypt')),
    failure(() => crypto.KeyObject.prototype.toCryptoKey.call({}, 'AES-GCM', true, ['encrypt'])),
  ];
});
// 40-42: ML-KEM and ML-DSA keys. keyObject.toCryptoKey and KeyObject.from
// go between KeyObjects and CryptoKeys, which export the keys' PKCS #8 and
// SubjectPublicKeyInfo encodings; node's ciphertexts decapsulate to node's
// shared keys through WebCrypto too. A hybrid KEM CryptoKey is two keys
// (ML-KEM and elliptic curve), which KeyObject.from refuses to make one
// KeyObject of, and whose handle is the ML-KEM key's.
add(() => failure(() => crypto.createPrivateKey(kemfix.mlkem768.priv).toCryptoKey('ML-KEM-768', true, ['decapsulateBits'])));
add(async () => {
  const out = [];
  for (const [name, algorithm, privateUsages, publicUsages] of [
    ['mlkem512', 'ML-KEM-512', ['decapsulateKey'], ['encapsulateBits']],
    ['mlkem768', 'ML-KEM-768', ['decapsulateBits'], ['encapsulateBits']],
    ['mlkem1024', 'ML-KEM-1024', ['decapsulateKey'], ['encapsulateKey']],
  ]) {
    const f = kemfix[name];
    const priv = crypto.createPrivateKey(f.priv);
    const pub = crypto.createPublicKey(f.pub);
    const cryptoPriv = priv.toCryptoKey(algorithm, true, privateUsages);
    const cryptoPub = pub.toCryptoKey(algorithm, true, publicUsages);
    const ciphertext = Buffer.from(f.ciphertext, 'base64');
    const shared = privateUsages[0] === 'decapsulateBits' ?
      await crypto.subtle.decapsulateBits(algorithm, cryptoPriv, ciphertext) :
      await crypto.subtle.exportKey('raw-secret', await crypto.subtle.decapsulateKey(algorithm, cryptoPriv, ciphertext,
        { name: 'HMAC', hash: 'SHA-256' }, true, ['sign']));
    out.push([name, cryptoKeyShape(cryptoPriv), cryptoKeyShape(cryptoPub), require('util').types.isCryptoKey(cryptoPriv),
      crypto.KeyObject.from(cryptoPriv).equals(priv), crypto.KeyObject.from(cryptoPub).equals(pub),
      hex(await crypto.subtle.exportKey('pkcs8', cryptoPriv)) === hex(priv.export({ type: 'pkcs8', format: 'der' })),
      hex(await crypto.subtle.exportKey('spki', cryptoPub)) === hex(pub.export({ type: 'spki', format: 'der' })),
      hex(shared) === f.shared]);
  }
  return out;
});
add(async () => {
  const out = [];
  for (const [algorithm, usages] of [['ML-DSA-44', ['sign', 'verify']], ['ML-DSA-87', ['sign', 'verify']],
    ['ML-KEM-512', ['encapsulateBits', 'decapsulateBits']],
    ['ML-KEM-768', ['encapsulateBits', 'decapsulateBits']], ['MLKEM768-X25519', ['encapsulateBits', 'decapsulateBits']],
    ['MLKEM768-P256', ['encapsulateBits', 'decapsulateBits']], ['MLKEM1024-P384', ['encapsulateBits', 'decapsulateBits']]]) {
    const pair = await crypto.subtle.generateKey(algorithm, true, usages);
    const row = [algorithm, require('util').types.isCryptoKey(pair.privateKey), require('util').types.isCryptoKey(pair.publicKey)];
    for (const key of [pair.privateKey, pair.publicKey]) {
      try {
        const k = crypto.KeyObject.from(key);
        const format = k.type === 'private' ? 'pkcs8' : 'spki';
        row.push([k.type, k.asymmetricKeyType, hex(k.export({ type: format, format: 'der' })) === hex(await crypto.subtle.exportKey(format, key))]);
      } catch (e) {
        row.push([e.name, e.code]);
      }
    }
    const fromCryptoKey = crypto.createPublicKey(pair.privateKey);
    row.push(fromCryptoKey.asymmetricKeyType, fromCryptoKey.export({ type: 'spki', format: 'der' }).length);
    out.push(row);
  }
  return out;
});

module.exports = cases;

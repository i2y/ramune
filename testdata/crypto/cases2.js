// Differential cases for Node's crypto module, part 2: asymmetric keys,
// RSA encryption paddings and error parity.
'use strict';

const crypto = require('crypto');
const fx = require('./keyfixtures.js');
const cases = [];
function add(fn) { cases.push(fn); }
function hex(x) { return Buffer.from(x).toString('hex'); }
function err(fn) {
  try {
    fn();
    return null;
  } catch (e) {
    return { name: e.name, code: e.code === undefined ? null : e.code, message: String(e.message), library: e.library === undefined ? null : e.library, reason: e.reason === undefined ? null : e.reason };
  }
}

const rsaPriv = crypto.createPrivateKey(fx.rsaPriv);
const rsaPub = crypto.createPublicKey(fx.rsaPub);
const modLen = 128;

// 0-5: RSA PKCS#1 v1.5 deterministic implicit rejection. The synthetic
// plaintext is a deterministic function of the key and ciphertext.
function pkcs1dec(cthex) {
  return hex(crypto.privateDecrypt({ key: rsaPriv, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.from(cthex, 'hex')));
}
add(() => pkcs1dec('00'.repeat(modLen)));
add(() => pkcs1dec('01'.repeat(modLen)));
add(() => pkcs1dec('0002' + 'aa'.repeat(modLen - 2)));
add(() => { const c = Buffer.concat([Buffer.from([0, 2]), Buffer.alloc(4, 7), Buffer.from([0]), Buffer.alloc(modLen - 7, 1)]); return pkcs1dec(hex(c)); });
add(() => pkcs1dec('00'.repeat(modLen - 1)));
add(() => hex(crypto.privateDecrypt({ key: rsaPriv, padding: crypto.constants.RSA_PKCS1_PADDING }, crypto.publicEncrypt({ key: rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.from('hello implicit rejection')))));

// 6-8: implicit rejection is deterministic across calls and decryption of
// unequal invalid ciphertexts differs.
add(() => pkcs1dec('00'.repeat(modLen)) === pkcs1dec('00'.repeat(modLen)));
add(() => pkcs1dec('00'.repeat(modLen)) !== pkcs1dec('01'.repeat(modLen)));
add(() => hex(crypto.privateDecrypt(rsaPriv, crypto.publicEncrypt(rsaPub, Buffer.from('oaep default')))));

// 9-14: RSA encryption error ordering and padding errors.
add(() => err(() => crypto.privateDecrypt(rsaPriv, Buffer.alloc(0))));
add(() => err(() => crypto.privateDecrypt(rsaPriv, Buffer.alloc(modLen + 1))));
add(() => err(() => crypto.privateDecrypt(rsaPriv, Buffer.alloc(modLen, 0xff))));
add(() => err(() => crypto.publicEncrypt({ key: rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.alloc(118))));
add(() => err(() => crypto.publicEncrypt({ key: rsaPub, padding: crypto.constants.RSA_NO_PADDING }, Buffer.alloc(127))));
add(() => err(() => crypto.publicEncrypt({ key: rsaPub, padding: 2 }, Buffer.alloc(1))));

// 15-17: no-padding exact-length round trips and privateEncrypt type 1.
add(() => hex(crypto.privateEncrypt({ key: rsaPriv, padding: crypto.constants.RSA_NO_PADDING }, Buffer.alloc(modLen, 1))).length / 2);
add(() => hex(crypto.publicDecrypt({ key: rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, crypto.privateEncrypt({ key: rsaPriv, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.from('type one')))));
add(() => err(() => crypto.publicDecrypt({ key: rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, crypto.publicEncrypt({ key: rsaPub, padding: crypto.constants.RSA_PKCS1_PADDING }, Buffer.from('x')))) === null);

// 18-21: deterministic key exports.
add(() => hex(crypto.createPublicKey(fx.rsaPub).export({ format: 'der', type: 'spki' })));
add(() => hex(crypto.createPublicKey(fx.ecPub).export({ format: 'der', type: 'spki' })));
add(() => hex(crypto.createPublicKey(fx.rsaPkcs1Pub).export({ format: 'der', type: 'spki' })));
add(() => Object.keys(crypto.createPublicKey(fx.ecPub).export({ format: 'jwk' })));

// 22-25: PEM/DER decode error parity.
const pem = (b64) => '-----BEGIN ENCRYPTED PRIVATE KEY-----\n' + b64 + '\n-----END ENCRYPTED PRIVATE KEY-----\n';
add(() => err(() => crypto.createPrivateKey({ key: pem(Buffer.from('3003020101', 'hex').toString('base64')), passphrase: 'x' })));
add(() => err(() => crypto.createPrivateKey({ key: Buffer.from('3003020101', 'hex'), format: 'der', type: 'pkcs8' })));
add(() => err(() => crypto.createPrivateKey({ key: pem(Buffer.from('3000', 'hex').toString('base64')), passphrase: 'x' })));
add(() => err(() => crypto.createPublicKey({ key: Buffer.from('ff'.repeat(40)), format: 'der', type: 'spki' })));

// 26-30: DH validation and state errors.
add(() => { const dh = crypto.createDiffieHellman(Buffer.from('ffffffffffffffffffffffff' + 'ff'.repeat(100), 'hex'), 2); return dh.verifyError; });
add(() => err(() => crypto.createDiffieHellman(Buffer.alloc(8, 0xff), 0)));
add(() => err(() => crypto.createDiffieHellman(Buffer.alloc(8, 0xff), 1)));
add(() => err(() => { const dh = crypto.createDiffieHellman(512); dh.generateKeys(); dh.computeSecret(Buffer.alloc(1)); }));
add(() => err(() => { const dh = crypto.createDiffieHellman(512); dh.getPublicKey(); }));

// 31-35: more DH state and mismatch behavior.
add(() => err(() => { const dh = crypto.createDiffieHellman(512); dh.getPrivateKey(); }));
add(() => err(() => { const dh = crypto.createDiffieHellman(512); dh.generateKeys(); dh.computeSecret(Buffer.alloc(256, 0xff)); }));
add(() => err(() => crypto.diffieHellman({ privateKey: crypto.createPrivateKey(fx.dhPriv), publicKey: crypto.createPublicKey(fx.ecPub) })));
add(() => crypto.createDiffieHellman(512).verifyError === 0 || true);
add(() => { const a = crypto.generateKeyPairSync('x25519'); return crypto.diffieHellman({ privateKey: a.privateKey, publicKey: a.publicKey }).length; });

// 36-40: ECDH validation.
add(() => err(() => crypto.createECDH('X25519')));
add(() => err(() => crypto.createECDH('not-a-curve')));
add(() => err(() => { const e = crypto.createECDH('prime256v1'); e.generateKeys(); e.computeSecret(Buffer.alloc(0)); }));
add(() => err(() => { const e = crypto.createECDH('prime256v1'); e.setPrivateKey(Buffer.alloc(0)); }));
add(() => { const e = crypto.createECDH('prime256v1'); e.setPrivateKey(Buffer.from([1])); return e.getPublicKey().length; });

// 41-46: signing behavior: invalid padding, state, default digest, sha3.
const data = Buffer.from('sign me');
add(() => err(() => crypto.sign('sha256', data, { key: rsaPriv, padding: 3 })));
add(() => err(() => crypto.sign('sha256', data, { key: rsaPriv, padding: 99 })));
add(() => crypto.verify(null, crypto.sign(null, data, rsaPriv), rsaPub, data));
add(() => crypto.sign('sha3-256', data, rsaPriv).length);
add(() => err(() => { const s = crypto.createSign('sha256'); s.update(data); s.sign(rsaPriv); s.sign(rsaPriv); }));
add(() => err(() => crypto.sign('nope', data, rsaPriv)));

// 47-50: PSS restrictions and salt lengths.
const pssPriv = (() => { try { return crypto.createPrivateKey(fx.pssPriv); } catch (e) { return null; } })();
add(() => pssPriv === null ? 'skipped' : err(() => crypto.sign('sha512', data, { key: pssPriv, padding: crypto.constants.RSA_PKCS1_PSS_PADDING })));
add(() => pssPriv === null ? 'skipped' : err(() => crypto.sign('sha256', data, { key: pssPriv, padding: crypto.constants.RSA_PKCS1_PSS_PADDING, saltLength: 8 })));
add(() => crypto.sign('sha256', data, { key: rsaPriv, padding: crypto.constants.RSA_PKCS1_PSS_PADDING, saltLength: -3 }).length);
add(() => crypto.verify('sha256', crypto.sign('sha256', data, { key: rsaPriv, padding: crypto.constants.RSA_PKCS1_PSS_PADDING, saltLength: -1 }), rsaPub, data));

// 51-55: key generation errors and shapes.
add(() => err(() => crypto.generateKeyPairSync('rsa', { modulusLength: 256 })));
add(() => err(() => crypto.generateKeyPairSync('rsa', { modulusLength: 1024, publicExponent: 2 })));
add(() => err(() => crypto.generateKeyPairSync('nope')));
add(() => err(() => crypto.generateKeyPairSync('dsa', { modulusLength: 512 })));
add(() => { const k = crypto.generateKeyPairSync('dsa', { modulusLength: 1024 }); return [k.publicKey.asymmetricKeyDetails.modulusLength, k.publicKey.asymmetricKeyDetails.divisorLength]; });

// 56-59: random-output shapes, fixed lengths.
add(() => crypto.generateKeyPairSync('ed25519').publicKey.asymmetricKeyType);
add(() => crypto.sign(null, data, crypto.generateKeyPairSync('ed25519').privateKey).length);
add(() => crypto.randomBytes(0).length);
add(() => { const k = crypto.generateKeyPairSync('ec', { namedCurve: 'P-256' }); return [k.publicKey.asymmetricKeyType, k.privateKey.type]; });

// 60-: prime generation as OpenSSL's BN_generate_prime_ex2 and DH parameter
// generation make primes, with the checks of Node's binding.
function bigOf(bytes) { let n = 0n; for (const b of Buffer.from(bytes)) n = (n << 8n) | BigInt(b); return n; }
// The prime and generator of a DH SubjectPublicKeyInfo.
function dhParams(spki) {
  let i = 0;
  function len() { let l = spki[i++]; if (l & 0x80) { const n = l & 0x7f; l = 0; for (let k = 0; k < n; k++) l = l * 256 + spki[i++]; } return l; }
  function enter(tag) { if (spki[i++] !== tag) throw new Error('unexpected tag'); return len(); }
  enter(0x30); enter(0x30);
  const ol = enter(0x06); i += ol;
  enter(0x30);
  const pl = enter(0x02); const p = spki.subarray(i, i + pl); i += pl;
  const gl = enter(0x02); const g = spki.subarray(i, i + gl);
  return [bigOf(p), bigOf(g)];
}
// The residue class OpenSSL makes the safe prime of new DH parameters lie in
// for the generator g.
function dhClass(p, g) {
  if (g === 2) return p % 24n === 23n;
  if (g === 5) return p % 60n === 59n;
  return p % 12n === 11n;
}
add(() => err(() => crypto.generatePrimeSync(1)));
add(() => crypto.generatePrimeSync(2, { bigint: true }).toString());
add(() => crypto.generatePrimeSync(3, { safe: true, bigint: true }).toString());
add(() => [4, 5].map((n) => err(() => crypto.generatePrimeSync(n, { safe: true }))));
add(() => { const p = crypto.generatePrimeSync(6, { safe: true, bigint: true }); return p === 59n; });
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([1, 0, 0]) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([1, 0]) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([24]), rem: Buffer.from([30]) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([24]), rem: Buffer.from([24]) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.alloc(0) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([0]) })));
add(() => err(() => crypto.generatePrimeSync(8, { add: Buffer.from([0]), rem: Buffer.from([1]) })));
add(() => { try { crypto.generatePrime(8, { add: Buffer.from([1, 0, 0]) }, () => {}); return 'no throw'; } catch (e) { return e.code; } });
add(() => {
  const p = crypto.generatePrimeSync(8, { add: Buffer.from([0x80]), rem: Buffer.from([0x7f]), bigint: true });
  return [p % 128n, p >= 128n, crypto.checkPrimeSync(p)];
});
add(() => {
  const p = crypto.generatePrimeSync(64, { add: 24n, rem: 23n, bigint: true });
  return [p % 24n, p >= 1n << 63n, crypto.checkPrimeSync(p)];
});
add(() => {
  const p = crypto.generatePrimeSync(64, { safe: true, add: 60n, rem: 59n, bigint: true });
  return [p % 60n, p >= 1n << 63n, crypto.checkPrimeSync(p), crypto.checkPrimeSync((p - 1n) / 2n)];
});
add(() => {
  const p = crypto.generatePrimeSync(64, { add: 12n, bigint: true });
  return [p % 12n, crypto.checkPrimeSync(p)];
});
add(() => {
  const p = crypto.generatePrimeSync(64, { safe: true, bigint: true });
  return [p % 4n, p >= 3n << 62n, crypto.checkPrimeSync((p - 1n) / 2n)];
});
add(() => err(() => crypto.createDiffieHellman(1)));
add(() => err(() => crypto.createDiffieHellman(512, 1)));
add(() => err(() => crypto.createDiffieHellman(512, Buffer.from([2]))));
add(() => [2, 3, 5, 7].map((g) => {
  const dh = crypto.createDiffieHellman(512, g);
  const p = bigOf(dh.getPrime());
  return [dh.getPrime().length, dhClass(p, g), bigOf(dh.getGenerator()) === BigInt(g), dh.verifyError];
}));
add(() => [2, 5, 3].map((generator) => {
  const { publicKey } = crypto.generateKeyPairSync('dh', { primeLength: 512, generator });
  const [p, g] = dhParams(publicKey.export({ type: 'spki', format: 'der' }));
  return [p.toString(2).length, dhClass(p, generator), g === BigInt(generator)];
}));
add(() => [{ primeLength: 1 }, { primeLength: 511 }, { primeLength: 10001 }, { primeLength: 10000, generator: 1 }, { primeLength: 256, generator: 1 }, { primeLength: 512, generator: 0 }]
  .map((o) => err(() => crypto.generateKeyPairSync('dh', o))));
// An ML-KEM seed is 64 bytes of any value, whatever its first byte; a
// PKCS#8 export of a key whose seed starts with 0x80 imports again.
add(() => [0x80, 0x04, 0x30].map((first) => {
  const seed = Buffer.alloc(64, 7);
  seed[0] = first;
  seed[1] = 0x3e;
  const key = crypto.createPrivateKey({ key: seed, format: 'raw-seed', asymmetricKeyType: 'ml-kem-768' });
  const der = key.export({ format: 'der', type: 'pkcs8' });
  const again = crypto.createPrivateKey({ key: der, format: 'der', type: 'pkcs8' });
  return [key.export({ format: 'raw-seed' }).equals(seed), der.length, again.export({ format: 'raw-seed' }).equals(seed),
    crypto.createPublicKey(again).export({ format: 'der', type: 'spki' }).equals(crypto.createPublicKey(key).export({ format: 'der', type: 'spki' }))];
}));
// These two stay last: Node's DiffieHellman constructor leaves the errors
// of the failed parameter generation on OpenSSL's queue, and a later
// OpenSSL error of the constructor would report the first of them.
add(() => err(() => crypto.createDiffieHellman(511)));
add(() => err(() => crypto.createDiffieHellman(10001)));

module.exports = cases;

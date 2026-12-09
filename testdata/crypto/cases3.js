// Differential cases for Node's crypto module, part 3: RSA keys shorter
// than 1024 bits, and PSS salts of every key size. Random signatures and
// ciphertexts are only round-tripped; deterministic output is compared byte
// for byte.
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
    return { name: e.name, code: e.code === undefined ? null : e.code, message: String(e.message), library: e.library === undefined ? null : e.library, reason: e.reason === undefined ? null : e.reason };
  }
}
function asyncErr(p) {
  return p.then(() => null, (e) => ({ name: e.name, code: e.code === undefined ? null : e.code, message: String(e.message) }));
}

const pem512 = `-----BEGIN PRIVATE KEY-----
MIIBVwIBADANBgkqhkiG9w0BAQEFAASCAUEwggE9AgEAAkEAthokAR425ZreYaiB
U9IIT/crgLABHwsljj7zw8Duv5G3PGNDmdXc1wT2mrYZCJ3eqcZLbthz78RQz8fO
Da3EyQIDAQABAkEAhTLPvSWdoArMuQApQOdzfxJbdrDG0S81FDwFz9zShbpSmqf9
C/uTqO+p+m24VvS60P2rofOgmAc5d/LrKHFOhQIhAOY7pb3CSc96eGvaZSP5OQyk
bHnvXgSjXM/s/6Pm4BJzAiEAynuBnHFFVlhhvVb9gqPCRFUZ1nSwe0CBypOKMdsT
MNMCIQC5/W+cRys3eBl2D3zrPbcvllinfI64MnyU4EF4V9emLwIhAL+LmLAS42Hs
WAHSgh2MpuEXlEqwtqbR/jZR3kCNmxjrAiEAvODReqNgNYEu71NiW5I/TLX0QFDJ
/O2G5ROBtdujZn8=
-----END PRIVATE KEY-----
`;
const priv512 = crypto.createPrivateKey(pem512);
const pub512 = crypto.createPublicKey(priv512);
const data = Buffer.from('small rsa corpus');
const PSS = crypto.constants.RSA_PKCS1_PSS_PADDING;
const PKCS1 = crypto.constants.RSA_PKCS1_PADDING;
const OAEP = crypto.constants.RSA_PKCS1_OAEP_PADDING;
const NOPAD = crypto.constants.RSA_NO_PADDING;

// 0-3: generation accepts 512 through 1023, odd sizes included, and rejects
// smaller sizes as OpenSSL does.
add(() => [512, 513, 768, 1023].map((bits) => {
  const k = crypto.generateKeyPairSync('rsa', { modulusLength: bits });
  return [bits, k.publicKey.asymmetricKeyDetails.modulusLength, k.privateKey.asymmetricKeyDetails.modulusLength,
    k.publicKey.asymmetricKeyType, k.privateKey.asymmetricKeyType];
}));
add(() => [512, 513, 768, 1023].map((bits) => {
  const k = crypto.generateKeyPairSync('rsa-pss', { modulusLength: bits });
  return [bits, k.publicKey.asymmetricKeyDetails.modulusLength, k.privateKey.asymmetricKeyDetails.modulusLength,
    k.publicKey.asymmetricKeyType, k.privateKey.asymmetricKeyType];
}));
add(() => ['rsa', 'rsa-pss'].flatMap((type) => [256, 384, 511].map((modulusLength) => err(() => crypto.generateKeyPairSync(type, { modulusLength })))));
add(() => new Promise((resolve) => {
  crypto.generateKeyPair('rsa', { modulusLength: 511 }, (e) => resolve(e && { name: e.name, code: e.code, message: String(e.message) }));
}));

// 4-10: a fixed 512-bit key signs and verifies. PKCS#1 v1.5 signatures are
// deterministic, so their bytes themselves are stable corpus output.
add(() => {
  const d = priv512.asymmetricKeyDetails;
  return [priv512.type, pub512.type, priv512.asymmetricKeyType, d.modulusLength, d.publicExponent, hex(priv512.export({ format: 'der', type: 'pkcs8' })).length / 2];
});
add(() => hex(crypto.sign('sha256', data, priv512)));
add(() => [hex(crypto.sign('sha1', data, priv512)), hex(crypto.sign('md5', data, priv512))]);
add(() => err(() => crypto.sign('sha384', data, priv512)));
add(() => {
  const sig = crypto.sign('sha256', data, priv512);
  return [crypto.verify('sha256', data, pub512, sig), crypto.verify('sha256', Buffer.from('other'), pub512, sig)];
});
add(() => [0, 1, 29, 30].map((saltLength) => {
  const s = crypto.sign('sha256', data, { key: priv512, padding: PSS, saltLength });
  return [s.length, crypto.verify('sha256', data, { key: pub512, padding: PSS, saltLength }, s)];
}));
add(() => [-1, 31, 32].map((saltLength) => err(() => crypto.sign('sha256', data, { key: priv512, padding: PSS, saltLength }))));

// 11-14: OAEP round trips and bounds for a 64-byte modulus. SHA-256 cannot
// encode even an empty message in 64 bytes; labels are hashed, so long labels
// are not bounded by the key size.
add(() => [0, 1, 22].map((n) => {
  const msg = Buffer.alloc(n, 65);
  const ct = crypto.publicEncrypt({ key: pub512, padding: OAEP, oaepHash: 'sha1' }, msg);
  return [ct.length, hex(crypto.privateDecrypt({ key: priv512, padding: OAEP, oaepHash: 'sha1' }, ct)) === hex(msg)];
}));
add(() => err(() => crypto.publicEncrypt({ key: pub512, padding: OAEP, oaepHash: 'sha1' }, Buffer.alloc(23))));
add(() => err(() => crypto.publicEncrypt({ key: pub512, padding: OAEP, oaepHash: 'sha256' }, Buffer.alloc(0))));
add(() => {
  const label = Buffer.alloc(1000, 88);
  const msg = Buffer.from('labelled');
  const ct = crypto.publicEncrypt({ key: pub512, padding: OAEP, oaepHash: 'sha1', oaepLabel: label }, msg);
  return hex(crypto.privateDecrypt({ key: priv512, padding: OAEP, oaepHash: 'sha1', oaepLabel: label }, ct)) === hex(msg);
});

// 15-19: PKCS#1 v1.5 encryption, private encrypt/public decrypt, and no
// padding. Only round-trip checks and lengths are output.
add(() => [0, 1, 53].map((n) => {
  const msg = Buffer.alloc(n, 65);
  const ct = crypto.publicEncrypt({ key: pub512, padding: PKCS1 }, msg);
  return [ct.length, hex(crypto.privateDecrypt({ key: priv512, padding: PKCS1 }, ct)) === hex(msg)];
}));
add(() => err(() => crypto.publicEncrypt({ key: pub512, padding: PKCS1 }, Buffer.alloc(54))));
add(() => [0, 1, 53].map((n) => {
  const msg = Buffer.alloc(n, 65);
  const ct = crypto.privateEncrypt({ key: priv512, padding: PKCS1 }, msg);
  return [ct.length, hex(crypto.publicDecrypt({ key: pub512, padding: PKCS1 }, ct)) === hex(msg)];
}));
add(() => err(() => crypto.privateEncrypt({ key: priv512, padding: PKCS1 }, Buffer.alloc(54))));
add(() => {
  const msg = Buffer.alloc(64, 1);
  const ct = crypto.privateEncrypt({ key: priv512, padding: NOPAD }, msg);
  return [ct.length, hex(crypto.publicDecrypt({ key: pub512, padding: NOPAD }, ct)) === hex(msg)];
});

// 20-23: deterministic exports and imports in pkcs8, pkcs1, spki and jwk.
add(() => {
  const out = {};
  for (const [type, key] of [['pkcs8', priv512], ['spki', pub512]]) {
    out[type] = hex(key.export({ format: 'der', type }));
  }
  return out;
});
add(() => {
  const pkcs8 = priv512.export({ format: 'der', type: 'pkcs8' });
  const spki = pub512.export({ format: 'der', type: 'spki' });
  const rp = crypto.createPrivateKey({ key: pkcs8, format: 'der', type: 'pkcs8' });
  const ru = crypto.createPublicKey({ key: spki, format: 'der', type: 'spki' });
  const sig = crypto.sign('sha256', data, rp);
  return [rp.asymmetricKeyDetails.modulusLength, ru.asymmetricKeyDetails.modulusLength, hex(sig) === hex(crypto.sign('sha256', data, priv512))];
});
add(() => {
  const pder = priv512.export({ format: 'der', type: 'pkcs1' });
  const uder = pub512.export({ format: 'der', type: 'pkcs1' });
  const rp = crypto.createPrivateKey({ key: pder, format: 'der', type: 'pkcs1' });
  const ru = crypto.createPublicKey({ key: uder, format: 'der', type: 'pkcs1' });
  return [pder.length, uder.length, rp.asymmetricKeyDetails.modulusLength, ru.asymmetricKeyDetails.modulusLength,
    crypto.verify('sha256', data, ru, crypto.sign('sha256', data, rp))];
});
add(() => {
  const jpriv = priv512.export({ format: 'jwk' });
  const jpub = pub512.export({ format: 'jwk' });
  const rp = crypto.createPrivateKey({ key: jpriv, format: 'jwk' });
  const ru = crypto.createPublicKey({ key: jpub, format: 'jwk' });
  return [Object.keys(jpriv), Object.keys(jpub), jpriv.n.length, jpriv.d.length, rp.asymmetricKeyDetails.modulusLength,
    ru.asymmetricKeyDetails.modulusLength, crypto.verify('sha256', data, ru, crypto.sign('sha256', data, rp))];
});

// 24-28: WebCrypto generation, import/export, signatures, PSS and OAEP.
add(() => asyncErr(crypto.subtle.generateKey({ name: 'RSASSA-PKCS1-v1_5', modulusLength: 511, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' }, true, ['sign', 'verify'])));
add(async () => {
  const usages = { 'RSASSA-PKCS1-v1_5': ['sign', 'verify'], 'RSA-PSS': ['sign', 'verify'], 'RSA-OAEP': ['encrypt', 'decrypt'] };
  const out = [];
  for (const name of Object.keys(usages)) {
    const k = await crypto.subtle.generateKey({ name, modulusLength: 512, publicExponent: new Uint8Array([1, 0, 1]), hash: name === 'RSA-OAEP' ? 'SHA-1' : 'SHA-256' }, true, usages[name]);
    out.push([name, k.privateKey.algorithm.modulusLength, k.publicKey.algorithm.modulusLength, Array.from(k.privateKey.algorithm.publicExponent)]);
  }
  return out;
});
add(async () => {
  const wpriv = await crypto.subtle.importKey('pkcs8', priv512.export({ format: 'der', type: 'pkcs8' }), { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-256' }, true, ['sign']);
  const wpub = await crypto.subtle.importKey('spki', pub512.export({ format: 'der', type: 'spki' }), { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA-256' }, true, ['verify']);
  const sig = await crypto.subtle.sign('RSASSA-PKCS1-v1_5', wpriv, data);
  return [hex(sig), await crypto.subtle.verify('RSASSA-PKCS1-v1_5', wpub, sig, data)];
});
add(async () => {
  const kp = await crypto.subtle.generateKey({ name: 'RSA-PSS', modulusLength: 512, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' }, true, ['sign', 'verify']);
  const out = [];
  for (const saltLength of [0, 1, 30]) {
    const sig = await crypto.subtle.sign({ name: 'RSA-PSS', saltLength }, kp.privateKey, data);
    out.push([saltLength, sig.byteLength, await crypto.subtle.verify({ name: 'RSA-PSS', saltLength }, kp.publicKey, sig, data)]);
  }
  out.push(await asyncErr(crypto.subtle.sign({ name: 'RSA-PSS', saltLength: 31 }, kp.privateKey, data)));
  return out;
});
add(async () => {
  const kp = await crypto.subtle.generateKey({ name: 'RSA-OAEP', modulusLength: 512, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-1' }, true, ['encrypt', 'decrypt']);
  const msg = new Uint8Array(22); msg.fill(65);
  const ct = await crypto.subtle.encrypt({ name: 'RSA-OAEP' }, kp.publicKey, msg);
  const plain = new Uint8Array(await crypto.subtle.decrypt({ name: 'RSA-OAEP' }, kp.privateKey, ct));
  return [ct.byteLength, hex(plain) === hex(msg), await asyncErr(crypto.subtle.encrypt({ name: 'RSA-OAEP' }, kp.publicKey, new Uint8Array(23)))];
});

// 29-31: a PSS salt length is exact for every key size, an empty salt
// included: an empty salt makes deterministic signatures, and verifying with
// saltLength 0 accepts no other salt. A modulus one bit past a whole number
// of bytes leaves one byte less for the salt.
const pem1024 = `-----BEGIN PRIVATE KEY-----
MIICeAIBADANBgkqhkiG9w0BAQEFAASCAmIwggJeAgEAAoGBAOhd1kkCiszaIcUd
KYbxTTRG9ESC6w9kJJbR38eFnbx5FLxsoCWknNmIhVCLzqTlYovrY8OS5+GCEod9
z/i1+p3kC4O52o/RUAL/cD2M9AjWI8Hd4nDg60YifKWHFCEi1neqj9RB51hgtTb6
M/+lRCho6TBpPgRmZ0bQ17YDeGfDAgMBAAECgYEAspreCMRhd8/6wQ4HS2fSVepr
+vU+RFhPH3Y2MaBse9/9pk9AUW7T+QjMn/q2XVzLgIzv4/XZMibOo0J7Rspp1NeH
2Fg8/svZtqItpCnWziqps4Jrxi7PldH2hTcQN3KOMkdK/fsAH6/K1p6hzTWe/TGD
5y/wWJ9rFhOHlsUfbEECQQD/mwIPvZRClZJGV+jQLYB2McaoFSwDwXZnsCCMNJE+
ZNO2aLz+u82S55c1pUoSnAtiNzgxvIVfCXQiooLFOjkxAkEA6Lmlp5snKBw3HTqn
K3ycL+QBRGvYIHMzyUAWh7qAazrsbOohjGFyzArMiFqmc6ptN6OqUih8yKLMWvoL
WI5zMwJATrOYr+YMh2/saRJaUfcgrcPnygsy0Tk5TvXRH7pz2kVLVsfrIXgL9Sav
zUnGg/JeIvCjsdS9MCUGCEAHidjCkQJBAJltOt7ilNAGufcVIfyzbCzOfl9jUdsi
1/NHwxK8S8ll0VSEjpWD8TC/tdP3H2GF6/cQeUss0gdb/KnFyxEY6K0CQQDNOteT
lw3bnH41vah1xZ4PlJxnvCqdncxfpFIYeXv6ZJDiJ2ULParEVOb3uo468oTxRmmn
U9lBFYDt6nIsuNzv
-----END PRIVATE KEY-----
`;
const priv1024 = crypto.createPrivateKey(pem1024);
const pub1024 = crypto.createPublicKey(priv1024);
add(() => {
  const sign = (saltLength) => crypto.sign('sha256', data, { key: priv1024, padding: PSS, saltLength });
  const verify = (saltLength, s) => crypto.verify('sha256', data, { key: pub1024, padding: PSS, saltLength }, s);
  const AUTO = crypto.constants.RSA_PSS_SALTLEN_AUTO;
  const empty = sign(0);
  const salted = sign(32);
  return [hex(empty), sign(0).equals(empty), verify(0, empty), verify(32, empty), verify(AUTO, empty),
    verify(0, salted), verify(32, salted), verify(AUTO, salted)];
});
add(async () => {
  const alg = { name: 'RSA-PSS', hash: 'SHA-256' };
  const wpriv = await crypto.subtle.importKey('pkcs8', priv1024.export({ format: 'der', type: 'pkcs8' }), alg, false, ['sign']);
  const wpub = await crypto.subtle.importKey('spki', pub1024.export({ format: 'der', type: 'spki' }), alg, false, ['verify']);
  const empty = await crypto.subtle.sign({ name: 'RSA-PSS', saltLength: 0 }, wpriv, data);
  const salted = await crypto.subtle.sign({ name: 'RSA-PSS', saltLength: 32 }, wpriv, data);
  return [hex(empty), await crypto.subtle.verify({ name: 'RSA-PSS', saltLength: 0 }, wpub, empty, data),
    await crypto.subtle.verify({ name: 'RSA-PSS', saltLength: 32 }, wpub, empty, data),
    await crypto.subtle.verify({ name: 'RSA-PSS', saltLength: 0 }, wpub, salted, data),
    await crypto.subtle.verify({ name: 'RSA-PSS', saltLength: 32 }, wpub, salted, data)];
});
add(() => {
  const { privateKey, publicKey } = crypto.generateKeyPairSync('rsa', { modulusLength: 1025 });
  const s = crypto.sign('sha256', data, { key: privateKey, padding: PSS, saltLength: crypto.constants.RSA_PSS_SALTLEN_MAX_SIGN });
  return [s.length, [93, 94, 95].map((saltLength) => err(() => crypto.verify('sha256', data, { key: publicKey, padding: PSS, saltLength }, s)) || crypto.verify('sha256', data, { key: publicKey, padding: PSS, saltLength }, s)),
    err(() => crypto.sign('sha256', data, { key: privateKey, padding: PSS, saltLength: 95 }))];
});

module.exports = cases;

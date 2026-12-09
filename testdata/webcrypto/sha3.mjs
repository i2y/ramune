// Writes sha3.json, the answers of node (OpenSSL) for crypto.subtle's keyed
// algorithms with SHA-3 hashes, which webcrypto_supports_test.go checks:
// node testdata/webcrypto/sha3.mjs > testdata/webcrypto/sha3.json
const s = crypto.subtle;
const enc = (t) => new TextEncoder().encode(t);
const hex = (b) => Buffer.from(b).toString('hex');
const b64 = (b) => Buffer.from(b).toString('base64');
const range = (n, from = 0) => Uint8Array.from({ length: n }, (_, i) => from + i);
const data = enc('abc');
const out = { hmac: {}, data: 'abc' };

for (const hash of ['SHA3-256', 'SHA3-384', 'SHA3-512']) {
  const key = await s.importKey('raw', range(32), { name: 'HMAC', hash }, false, ['sign']);
  out.hmac[hash] = hex(await s.sign('HMAC', key, data));
}
const ikm = await s.importKey('raw', new Uint8Array(22).fill(0x0b), 'HKDF', false, ['deriveBits']);
out.hkdf = hex(await s.deriveBits({ name: 'HKDF', hash: 'SHA3-256', salt: range(13), info: range(10, 0xf0) }, ikm, 336));
const password = await s.importKey('raw', enc('password'), 'PBKDF2', false, ['deriveBits']);
out.pbkdf2 = hex(await s.deriveBits({ name: 'PBKDF2', hash: 'SHA3-512', salt: enc('salt'), iterations: 2 }, password, 512));

const rsa = await s.generateKey({ name: 'RSASSA-PKCS1-v1_5', modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' }, true, ['sign', 'verify']);
out.rsaPKCS8 = b64(await s.exportKey('pkcs8', rsa.privateKey));
out.rsaSPKI = b64(await s.exportKey('spki', rsa.publicKey));
const pkcs1 = await s.importKey('pkcs8', await s.exportKey('pkcs8', rsa.privateKey), { name: 'RSASSA-PKCS1-v1_5', hash: 'SHA3-256' }, false, ['sign']);
out.rsassa = hex(await s.sign('RSASSA-PKCS1-v1_5', pkcs1, data));
const pss = await s.importKey('pkcs8', await s.exportKey('pkcs8', rsa.privateKey), { name: 'RSA-PSS', hash: 'SHA3-384' }, false, ['sign']);
out.pss = hex(await s.sign({ name: 'RSA-PSS', saltLength: 32 }, pss, data));
const oaep = await s.importKey('spki', await s.exportKey('spki', rsa.publicKey), { name: 'RSA-OAEP', hash: 'SHA3-512' }, false, ['encrypt']);
out.oaep = hex(await s.encrypt({ name: 'RSA-OAEP', label: enc('label') }, oaep, data));

const ec = await s.generateKey({ name: 'ECDSA', namedCurve: 'P-384' }, true, ['sign', 'verify']);
out.ecSPKI = b64(await s.exportKey('spki', ec.publicKey));
out.ecdsa = hex(await s.sign({ name: 'ECDSA', hash: 'SHA3-384' }, ec.privateKey, data));
console.log(JSON.stringify(out, null, 1));

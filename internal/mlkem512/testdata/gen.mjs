// Records ML-KEM-512 results of Node's WebCrypto (OpenSSL's ML-KEM) for
// mlkem512_test.go: for each seed, the encapsulation key, an encapsulation
// (whose decapsulation also checks K-PKE.Encrypt, which decapsulation runs
// again), and the implicit rejection key of a corrupted ciphertext.
//
//   node internal/mlkem512/testdata/gen.mjs > internal/mlkem512/testdata/node.json
import { createHash } from 'node:crypto';

const { subtle } = globalThis.crypto;
const alg = { name: 'ML-KEM-512' };
const hex = (b) => Buffer.from(b).toString('hex');
const cases = [];
for (let i = 0; i < 8; i++) {
  const seed = createHash('sha512').update('ramune ml-kem-512 ' + i).digest();
  const priv = await subtle.importKey('raw-seed', seed, alg, true, ['decapsulateBits']);
  const pub = await subtle.getPublicKey(priv, ['encapsulateBits']);
  const ek = await subtle.exportKey('raw-public', pub);
  const { sharedKey, ciphertext } = await subtle.encapsulateBits(alg, pub);
  const bad = new Uint8Array(ciphertext.slice(0));
  const at = (i * 97) % bad.length;
  bad[at] ^= 1 << (i % 8);
  const rejected = await subtle.decapsulateBits(alg, priv, bad);
  cases.push({ seed: hex(seed), ek: hex(ek), ciphertext: hex(ciphertext), sharedKey: hex(sharedKey), corruptAt: at, corruptMask: 1 << (i % 8), rejectedKey: hex(rejected) });
}
console.log(JSON.stringify({ node: process.version, openssl: process.versions.openssl, cases }, null, 1));

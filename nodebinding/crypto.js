// Ramune's internalBinding('crypto'): a JavaScript port of the parts of
// Node.js v26.14.0's src/crypto that lib/crypto.js uses, over the Go
// natives of crypto_node.go. Secret-key material never enters Go: a
// KeyObjectHandle keeps it in a weak map keyed by the handle. Streaming
// hash, HMAC and cipher state is Go state by number and is released by a
// FinalizationRegistry when JavaScript drops the object before final().
'use strict';

const {
  ArrayIsArray,
  ArrayPrototypeIndexOf,
  ArrayPrototypePush,
  Error,
  FinalizationRegistry,
  MathClz32,
  MathMin,
  NumberIsSafeInteger,
  ObjectDefineProperty,
  ObjectFreeze,
  ObjectSetPrototypeOf,
  PromiseWithResolvers,
  RangeError,
  ReflectApply,
  SafeMap,
  SafeWeakMap,
  TypeError,
  TypedArrayPrototypeGetBuffer,
  TypedArrayPrototypeGetByteLength,
  TypedArrayPrototypeGetByteOffset,
  TypedArrayPrototypeSet,
  Uint8Array,
} = primordials;

const { FastBuffer } = require('internal/buffer');
const { Buffer } = require('buffer');
const {
  codes: {
    ERR_CRYPTO_INVALID_DIGEST,
    ERR_CRYPTO_INVALID_KEYLEN,
    ERR_CRYPTO_INVALID_STATE,
    ERR_CRYPTO_UNKNOWN_CIPHER,
    ERR_FEATURE_UNAVAILABLE_ON_PLATFORM,
    ERR_INVALID_ARG_TYPE,
  },
} = require('internal/errors');
const {
  isAnyArrayBuffer,
  isArrayBufferView,
  isUint8Array,
} = require('internal/util/types');

const ramune = internalBinding('ramune');
const natives = ramune.cryptoNode;
const queueTask = ramune.queueTask;

const kCryptoJobSync = 0;
const kCryptoJobAsync = 1;
const kCryptoJobWebCrypto = 2;

const kKeyTypeSecret = 0;
const kKeyTypePublic = 1;
const kKeyTypePrivate = 2;

const kKeyFormatPEM = 0;
const kKeyFormatDER = 1;
const kKeyFormatJWK = 2;
const kKeyFormatRawPublic = 3;
const kKeyFormatRawPrivate = 4;
const kKeyFormatRawSeed = 5;
const kKeyFormatStore = 6;

const kKeyEncodingPKCS1 = 0;
const kKeyEncodingPKCS8 = 1;
const kKeyEncodingSPKI = 2;
const kKeyEncodingSEC1 = 3;

// A binding function of a feature Ramune does not implement: calling it
// throws Node's error for a feature that is unavailable on the platform.
function unavailable(feature) {
  return () => {
    throw new ERR_FEATURE_UNAVAILABLE_ON_PLATFORM(feature);
  };
}

function makeNativeError(record) {
  if (record == null) return null;
  let err;
  if (record[1] === 'ERR_CRYPTO_INVALID_KEYLEN' || record[1] === 'ERR_CRYPTO_INVALID_KEYTYPE' || record[1] === 'ERR_CRYPTO_INVALID_SCRYPT_PARAMS' || record[1] === 'ERR_CRYPTO_TIMING_SAFE_EQUAL_LENGTH' || record[1] === 'ERR_CRYPTO_INVALID_MESSAGELEN') err = new RangeError(record[0]);
  else if (record[1] === 'ERR_CRYPTO_INVALID_IV' || record[1] === 'ERR_CRYPTO_INVALID_AUTH_TAG' || record[1] === 'ERR_MISSING_ARGS' || record[1] === 'ERR_CRYPTO_INVALID_JWK' || record[1] === 'ERR_CRYPTO_INVALID_DIGEST' || record[1] === 'ERR_CRYPTO_INVALID_CURVE') err = new TypeError(record[0]);
  else err = new Error(record[0]);
  if (record[1]) err.code = record[1];
  if (record[2]) err.library = record[2];
  if (record[3]) err.reason = record[3];
  if (record[4] && record[4].length) err.opensslErrorStack = record[4];
  return err;
}

function invalidStateError(message) {
  const e = new Error(message);
  e.code = 'ERR_CRYPTO_INVALID_STATE';
  return e;
}

function unwrap(result) {
  if (!result || result[0] !== true) {
    throw makeNativeError(result && result[2]) || new Error('crypto operation failed');
  }
  return result[1];
}

function bytesOf(data, encoding) {
  if (isUint8Array(data)) {
    if (data.byteOffset === 0 && data.byteLength === data.buffer.byteLength)
      return data;
    return new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
  }
  if (isArrayBufferView(data))
    return new Uint8Array(data.buffer, data.byteOffset, data.byteLength);
  if (isAnyArrayBuffer(data))
    return new Uint8Array(data);
  if (typeof data === 'string')
    return Buffer.from(data, encoding);
  return new Uint8Array(0);
}

function copyBytes(data, encoding) {
  // Strings are immutable and Buffer.from already snapshots them.
  if (typeof data === 'string') return bytesOf(data, encoding);
  const b = bytesOf(data, encoding);
  const out = new Uint8Array(b.byteLength);
  out.set(b);
  return out;
}

function bufferOf(bytes) {
  const out = Buffer.allocUnsafe(bytes.byteLength);
  out.set(bytes);
  return out;
}


function arrayBufferOf(bytes) {
  const copy = copyBytes(bytes);
  return copy.buffer;
}

function outputBytes(bytes, encoding) {
  const buf = bufferOf(bytes);
  return encoding ? buf.toString(encoding) : buf;
}

function writeInto(target, offset, bytes) {
  let view;
  if (isAnyArrayBuffer(target)) view = new Uint8Array(target);
  else view = new Uint8Array(target.buffer, target.byteOffset, target.byteLength);
  view.set(bytes.subarray(0, bytes.byteLength), offset);
}

const cleanup = new FinalizationRegistry((id) => {
  try { natives('free', id); } catch {}
});

function registerHandle(object, id) {
  cleanup.register(object, id, object);
  return id;
}

function releaseHandle(object, id) {
  cleanup.unregister(object);
  natives('free', id);
}

// --- KeyObjectHandle and the native KeyObject/CryptoKey classes ---

const keyHandleData = new SafeWeakMap();

function optionalKeyBytes(value) {
  return value == null ? null : copyBytes(value);
}

function canonicalKeyHandle(handle, type, asymmetricKeyType, publicDER, privateDER) {
  keyHandleData.set(handle, {
    __proto__: null,
    type,
    asymmetricKeyType,
    publicDER: publicDER == null ? null : copyBytes(publicDER),
    privateDER: privateDER == null ? null : copyBytes(privateDER),
  });
  return handle;
}

function asymmetricKeyData(handle) {
  const data = keyHandleData.get(handle);
  if (data === undefined || data.type === kKeyTypeSecret)
    throw new Error('The key is not an asymmetric key');
  return data;
}

class KeyObjectHandle {
  init(type, key, format, keyTypeOrEncoding, passphrase, namedCurve) {
    if (type === kKeyTypeSecret) {
      keyHandleData.set(this, {
        __proto__: null,
        type,
        material: copyBytes(key),
      });
      return undefined;
    }

    if (key instanceof KeyObjectHandle) {
      const source = asymmetricKeyData(key);
      if (type === kKeyTypePublic) {
        canonicalKeyHandle(this, kKeyTypePublic, source.asymmetricKeyType,
          source.publicDER, null);
        return kKeyTypePublic;
      }
      if (type === kKeyTypePrivate && source.privateDER !== null) {
        canonicalKeyHandle(this, kKeyTypePrivate, source.asymmetricKeyType,
          source.publicDER, source.privateDER);
        return kKeyTypePrivate;
      }
      throw new Error('The key does not contain the required key material');
    }

    const pass = optionalKeyBytes(passphrase);
    const input = format === kKeyFormatJWK ? JSON.stringify(key) : copyBytes(key);
    const result = unwrap(natives('keyImport', type, input,
      format === undefined ? null : format,
      keyTypeOrEncoding === undefined ? null : keyTypeOrEncoding,
      pass, namedCurve === undefined ? null : namedCurve));
    canonicalKeyHandle(this, result[0], result[1], result[2], result[3]);
    return result[0];
  }

  getKeyType() {
    const data = keyHandleData.get(this);
    return data === undefined ? -1 : data.type;
  }

  getSymmetricKeySize() {
    const data = keyHandleData.get(this);
    return data === undefined || data.type !== kKeyTypeSecret ? 0 : data.material.byteLength;
  }

  export(format, encodingType, cipher, passphrase) {
    const data = keyHandleData.get(this);
    if (data === undefined) return undefined;
    if (data.type === kKeyTypeSecret) return bufferOf(data.material);
    const fmt = format == null ? kKeyFormatPEM : format;
    const out = unwrap(natives('keyExport', data.type === kKeyTypePrivate,
      data.asymmetricKeyType, data.publicDER, data.privateDER,
      format == null ? null : format,
      encodingType == null ? null : encodingType,
      cipher == null ? null : cipher,
      optionalKeyBytes(passphrase)));
    const buf = bufferOf(out);
    return fmt === kKeyFormatDER ? buf : buf.toString('utf8');
  }

  exportJwk(target) {
    const data = keyHandleData.get(this);
    if (data === undefined) return undefined;
    if (data.type === kKeyTypeSecret) {
      target.kty = 'oct';
      target.k = bufferOf(data.material).toString('base64url');
      return target;
    }
    const native = unwrap(natives('keyExportJWK',
      data.asymmetricKeyType, data.publicDER, data.privateDER));
    // Go maps cross through JSON in sorted order. Reinsert the fields in the
    // order OpenSSL/Node constructs them because JWK objects are observable.
    let order;
    if (native.kty === 'RSA') {
      order = ['kty', 'n', 'e', 'd', 'p', 'q', 'dp', 'dq', 'qi'];
    } else if (native.kty === 'EC') {
      order = ['kty', 'x', 'y', 'crv', 'd'];
    } else if (native.kty === 'OKP') {
      order = ['kty', 'crv', 'x', 'd'];
    } else {
      order = ['kty', 'alg', 'pub', 'priv'];
    }
    for (let i = 0; i < order.length; i++) {
      const name = order[i];
      if (native[name] !== undefined) target[name] = native[name];
    }
    return target;
  }

  equals(other) {
    const a = keyHandleData.get(this);
    const b = keyHandleData.get(other);
    if (a === undefined || b === undefined || a.type !== b.type) return false;
    if (a.type === kKeyTypeSecret) {
      if (a.material.byteLength !== b.material.byteLength) return false;
      for (let i = 0; i < a.material.byteLength; i++) {
        if (a.material[i] !== b.material[i]) return false;
      }
      return true;
    }
    return !!unwrap(natives('keyEquals',
      a.asymmetricKeyType, a.publicDER, a.privateDER, 0,
      b.asymmetricKeyType, b.publicDER, b.privateDER));
  }

  rawSeed() {
    const data = asymmetricKeyData(this);
    const out = unwrap(natives('keyRaw', 'seed', data.asymmetricKeyType,
      data.publicDER, data.privateDER, 0));
    return bufferOf(out);
  }

  rawPublicKey() {
    const data = asymmetricKeyData(this);
    const out = unwrap(natives('keyRaw', 'public', data.asymmetricKeyType,
      data.publicDER, data.privateDER, 4));
    return bufferOf(out);
  }

  rawPrivateKey() {
    const data = asymmetricKeyData(this);
    const out = unwrap(natives('keyRaw', 'private', data.asymmetricKeyType,
      data.publicDER, data.privateDER, 0));
    return bufferOf(out);
  }

  exportECPublicRaw(form) {
    const data = asymmetricKeyData(this);
    const out = unwrap(natives('keyRaw', 'public', data.asymmetricKeyType,
      data.publicDER, data.privateDER, form));
    return bufferOf(out);
  }

  exportECPrivateRaw() {
    return this.rawPrivateKey();
  }

  keyDetail() {
    const data = asymmetricKeyData(this);
    const detail = unwrap(natives('keyDetails', data.asymmetricKeyType,
      data.publicDER, data.privateDER));
    const ordered = { __proto__: null };
    const order = ['modulusLength', 'publicExponent', 'hashAlgorithm',
      'mgf1HashAlgorithm', 'saltLength', 'divisorLength', 'namedCurve'];
    for (let i = 0; i < order.length; i++) {
      const name = order[i];
      if (detail[name] !== undefined) ordered[name] = detail[name];
    }
    return ordered;
  }

  getAsymmetricKeyType() {
    const data = keyHandleData.get(this);
    return data === undefined || data.type === kKeyTypeSecret ? undefined : data.asymmetricKeyType;
  }
}

function keyMaterial(handle) {
  const data = keyHandleData.get(handle);
  if (data === undefined || data.type !== kKeyTypeSecret)
    throw new ERR_INVALID_ARG_TYPE('key', 'secret KeyObject', handle);
  return data.material;
}

const nativeKeyObjectSlots = new SafeWeakMap();
let isNativeKeyObjectBrand = (value) => nativeKeyObjectSlots.has(value);
let getNativeKeyObjectSlots = (value) => nativeKeyObjectSlots.get(value);

function createNativeKeyObjectClass(callback) {
  class NativeKeyObject {
    constructor(handle) {
      if (!(handle instanceof KeyObjectHandle))
        throw new ERR_INVALID_ARG_TYPE('handle', 'KeyObjectHandle', handle);
      nativeKeyObjectSlots.set(this, [handle.getKeyType(), handle]);
    }
  }
  return callback(NativeKeyObject);
}

const nativeCryptoKeySlots = new SafeWeakMap();
const webCryptoKeySlots = typeof ramune.cryptoKeySlots === 'function' ? ramune.cryptoKeySlots : undefined;
const canonicalUsages = [
  'encrypt', 'decrypt', 'sign', 'verify', 'deriveKey', 'deriveBits',
  'wrapKey', 'unwrapKey', 'encapsulateKey', 'encapsulateBits',
  'decapsulateKey', 'decapsulateBits',
];

function usageMask(usages) {
  let mask = 0;
  for (let i = 0; i < usages.length; i++) {
    const n = ArrayPrototypeIndexOf(canonicalUsages, usages[i]);
    if (n >= 0) mask |= 1 << n;
  }
  return mask >>> 0;
}

function webCryptoSlots(key) {
  if (webCryptoKeySlots === undefined) return undefined;
  const slots = webCryptoKeySlots(key);
  if (slots === undefined) return undefined;
  const type = slots.type === 'secret' ? kKeyTypeSecret :
    slots.type === 'public' ? kKeyTypePublic : kKeyTypePrivate;
  const handle = new KeyObjectHandle();
  let secondaryHandle;
  const name = slots.algorithm.name;
  if (type === kKeyTypeSecret) {
    keyHandleData.set(handle, {
      __proto__: null,
      type,
      material: copyBytes(Buffer.from(slots.material, 'base64')),
    });
  } else if (name === 'MLKEM768-P256' || name === 'MLKEM768-X25519' || name === 'MLKEM1024-P384') {
    // A hybrid KEM key is two keys, as Node's CryptoKey holds it: the ML-KEM
    // key and the elliptic curve key, which KeyObject.from refuses to make
    // one KeyObject of.
    const keys = unwrap(natives('webcryptoHybridKeys', type === kKeyTypePrivate, name,
      Buffer.from(slots.material, 'base64')));
    const encoding = type === kKeyTypePublic ? kKeyEncodingSPKI : kKeyEncodingPKCS8;
    handle.init(type, keys[0], kKeyFormatDER, encoding);
    secondaryHandle = new KeyObjectHandle();
    secondaryHandle.init(type, keys[1], kKeyFormatDER, encoding);
  } else {
    // The material of an asymmetric CryptoKey is its key's PKCS #8 (private)
    // or SubjectPublicKeyInfo (public) encoding, so its KeyObject is the key
    // imported from that encoding, as KeyObject.from gives it in Node.
    handle.init(type, Buffer.from(slots.material, 'base64'), kKeyFormatDER,
      type === kKeyTypePublic ? kKeyEncodingSPKI : kKeyEncodingPKCS8);
  }
  return [
    type,
    slots.extractable,
    slots.algorithm,
    usageMask(slots.usages),
    handle,
    secondaryHandle,
    undefined,
  ];
}

function isCryptoKeyBrand(value) {
  return cryptoKeySlots(value) !== undefined;
}

// keyObject.toCryptoKey: CryptoKeys are those of Ramune's own WebCrypto, which
// converts the arguments, then imports the raw secret, SubjectPublicKeyInfo or
// PKCS #8 encoding of the key as importKey does. key() gives the KeyObject's
// type and handle once the arguments are converted, as Node reads them.
const webKeyObjectToCryptoKey = typeof ramune.keyObjectToCryptoKey === 'function' ?
  ramune.keyObjectToCryptoKey : undefined;
function keyObjectToCryptoKey(key, algorithm, extractable, usages) {
  if (webKeyObjectToCryptoKey === undefined)
    throw new ERR_FEATURE_UNAVAILABLE_ON_PLATFORM('keyObject.toCryptoKey');
  const keyData = () => {
    const { 0: type, 1: handle } = key();
    if (type === 'secret')
      return { __proto__: null, format: 'raw', bytes: handle.export() };
    if (type === 'public')
      return { __proto__: null, format: 'spki', bytes: handle.export(kKeyFormatDER, kKeyEncodingSPKI) };
    return { __proto__: null, format: 'pkcs8', bytes: handle.export(kKeyFormatDER, kKeyEncodingPKCS8) };
  };
  return webKeyObjectToCryptoKey(keyData, algorithm, extractable, usages);
}

function cryptoKeySlots(value) {
  let slots = nativeCryptoKeySlots.get(value);
  if (slots === undefined) {
    slots = webCryptoSlots(value);
    if (slots !== undefined) nativeCryptoKeySlots.set(value, slots);
  }
  return slots;
}

function createCryptoKeyClass(callback) {
  class NativeCryptoKey {
    constructor(handle, algorithm, usagesMask, extractable, secondaryHandle, seedData) {
      nativeCryptoKeySlots.set(this, [
        handle === undefined ? -1 : handle.getKeyType(),
        extractable,
        algorithm,
        usagesMask,
        handle,
        secondaryHandle,
        seedData,
      ]);
    }
  }
  return callback(NativeCryptoKey);
}

// --- Hash and HMAC ---

function invalidDigest(algorithm) {
  return new ERR_CRYPTO_INVALID_DIGEST(algorithm);
}

const digestValidity = new SafeMap();

function invalidXOFLengthError() {
  const e = new Error('error:030000B2:digital envelope routines::not XOF or invalid length');
  e.code = 'ERR_OSSL_EVP_NOT_XOF_OR_INVALID_LENGTH';
  e.library = 'digital envelope routines';
  e.reason = 'not XOF or invalid length';
  return e;
}


function validStreamingDigest(algorithm) {
  let id = digestValidity.get(algorithm);
  if (id === undefined) {
    id = natives(9, algorithm);
    // Node's digest cache contains only digest implementations that exist;
    // negative answers are not retained.
    if (id >= 0) digestValidity.set(algorithm, id);
  }
  if (id < 0) throw new Error('Digest method not supported');
  return id;
}

const fixedDigestSizes = [0, 16, 20, 28, 32, 48, 64, 28, 32, 28, 32, 48, 64, 20, 64, 32, 36, 0, 0, 0, 0, 0, 0, 0, 0, 28, 32, 48, 64, 24, 32];

function digestEncodingID(encoding) {
  switch (encoding) {
    case 'hex': return 1;
    case 'base64': return 2;
    case 'base64url': return 3;
    case 'latin1':
    case 'binary': return 4;
  }
  return 0;
}


function joinedBytes(chunks, length) {
  if (chunks.length === 1) return chunks[0];
  const out = new Uint8Array(length);
  let offset = 0;
  for (let i = 0; i < chunks.length; i++) {
    out.set(chunks[i], offset);
    offset += chunks[i].byteLength;
  }
  return out;
}

function directNativeResult(result) {
  if (ArrayIsArray(result) && result[0] === false)
    throw makeNativeError(result[2]) || new Error('crypto operation failed');
  return result;
}

function encodedNativeOutput(out, encoding) {
  return typeof out === 'string' ? out : outputBytes(out, encoding);
}

function forgetHandle(object) {
  cleanup.unregister(object);
}

const kLazyHashNativeThreshold = 64 * 1024;

class Hash {
  constructor(algorithm, xofLen, algorithmId, cache, functionName, customization) {
    this._id = 0;
    this._finalized = false;
    if (algorithm instanceof Hash) {
      algorithm._materialize();
      const id = unwrap(natives(3, algorithm._id));
      this._id = registerHandle(this, id);
      return;
    }
    if (functionName !== undefined || customization !== undefined) {
      const normalized = String(algorithm).toLowerCase().replaceAll('-', '');
      if (normalized !== 'cshake128' && normalized !== 'cshake256')
        throw new Error('Digest method not supported');
      if (functionName !== undefined && functionName.byteLength !== 0) {
        const e = new Error('error:1C800102:Provider routines::invalid function name');
        e.code = 'ERR_OSSL_INVALID_FUNCTION_NAME';
        e.library = 'Provider routines';
        e.reason = 'invalid function name';
        throw e;
      }
      // Node v26.14.0 (OpenSSL 3.5) refuses a customization string longer
      // than 512 bytes as an unsupported digest method.
      if (customization !== undefined && customization.byteLength > 512)
        throw new Error('Digest method not supported');
    }
    this._functionName = functionName === undefined ? new Uint8Array(0) : copyBytes(functionName);
    this._customization = customization === undefined ? new Uint8Array(0) : copyBytes(customization);
    this._algorithm = algorithm;
    this._xofLen = xofLen === undefined ? -1 : xofLen;
    this._chunks = [];
    this._length = 0;
    // Validate the digest at construction time without creating streaming
    // state. The common createHash().update().digest() sequence can then
    // use one native one-shot call at digest().
    this._digestID = validStreamingDigest(algorithm);
    if (this._xofLen >= 0 && fixedDigestSizes[this._digestID] !== 0 &&
        this._xofLen !== fixedDigestSizes[this._digestID]) throw invalidXOFLengthError();
  }

  _materialize() {
    if (this._id !== 0) return;
    const result = natives(2, this._algorithm, this._xofLen, this._functionName, this._customization);
    if (!result[0]) throw makeNativeError(result[2]) || invalidDigest(this._algorithm);
    this._id = registerHandle(this, result[1]);
    if (this._length !== 0) {
      unwrap(natives(4, this._id, joinedBytes(this._chunks, this._length)));
    }
    this._chunks = null;
  }

  update(data, encoding) {
    if (this._finalized) return false;
    const bytes = copyBytes(data, encoding);
    if (this._id === 0) {
      this._chunks.push(bytes);
      this._length += bytes.byteLength;
      if (this._length > kLazyHashNativeThreshold) this._materialize();
    } else {
      unwrap(natives(4, this._id, bytes));
    }
    return true;
  }

  digest(encoding) {
    if (this._finalized) return undefined;
    this._finalized = true;
    if (this._id === 0) {
      const input = joinedBytes(this._chunks, this._length);
      this._chunks = null;
      const result = directNativeResult(natives(6, this._digestID, input, this._xofLen,
        encoding === undefined ? 0 : digestEncodingID(encoding),
        this._functionName, this._customization));
      return encodedNativeOutput(result, encoding);
    }
    const out = directNativeResult(natives(5, this._id, encoding === undefined ? 0 : digestEncodingID(encoding)));
    // hashDigest consumes the Go state. Only unregister the finalizer; do
    // not make a second native free call.
    forgetHandle(this);
    return encodedNativeOutput(out, encoding);
  }
}

class Hmac {
  constructor() {
    this._id = 0;
    this._finalized = false;
  }

  init(algorithm, key) {
    const material = key instanceof KeyObjectHandle ? keyMaterial(key) : copyBytes(key);
    this._digestID = validStreamingDigest(algorithm);
    if (fixedDigestSizes[this._digestID] === 0)
      throw new Error('error:00000000:lib(0)::reason(0)');
    this._algorithm = algorithm;
    this._key = material;
    this._chunks = [];
    this._length = 0;
  }

  _materialize() {
    if (this._id !== 0) return;
    const result = natives(7, this._algorithm, this._key);
    if (!result[0]) throw invalidDigest(this._algorithm);
    this._id = registerHandle(this, result[1]);
    if (this._length !== 0)
      unwrap(natives(4, this._id, joinedBytes(this._chunks, this._length)));
    this._chunks = null;
    this._key = null;
  }

  update(data, encoding) {
    if (this._finalized) return false;
    const bytes = copyBytes(data, encoding);
    if (this._id === 0) {
      this._chunks.push(bytes);
      this._length += bytes.byteLength;
      if (this._length > kLazyHashNativeThreshold) this._materialize();
    } else {
      unwrap(natives(4, this._id, bytes));
    }
    return true;
  }

  digest(encoding) {
    if (this._finalized) return undefined;
    this._finalized = true;
    if (this._id === 0) {
      const input = joinedBytes(this._chunks, this._length);
      this._chunks = null;
      const key = this._key;
      this._key = null;
      const result = directNativeResult(natives(8, this._digestID, key, input,
        encoding === undefined ? 0 : digestEncodingID(encoding)));
      return encodedNativeOutput(result, encoding);
    }
    const out = directNativeResult(natives(5, this._id, encoding === undefined ? 0 : digestEncodingID(encoding)));
    forgetHandle(this);
    return encodedNativeOutput(out, encoding);
  }
}

function oneShotDigest(algorithm, algorithmId, cache, input, outputEncoding, encodingValue, outputLength, functionName, customization) {
  const encoding = outputEncoding === 'buffer' ? undefined : outputEncoding;
  const digestID = validStreamingDigest(algorithm);
  const bytes = copyBytes(input);
  const result = directNativeResult(natives(6, digestID, bytes, outputLength === undefined ? -1 : outputLength,
    encoding === undefined ? 0 : digestEncodingID(encoding),
    functionName === undefined ? new Uint8Array(0) : copyBytes(functionName),
    customization === undefined ? new Uint8Array(0) : copyBytes(customization)));
  return encodedNativeOutput(result, encoding);
}

// --- Jobs ---

const jobs = new SafeMap();

natives('onComplete', (id, errRecord, result) => {
  const job = jobs.get(id);
  if (job === undefined) return;
  jobs.delete(id);
  queueTask(() => job.complete(errRecord === null ? undefined : makeNativeError(errRecord), result));
});

class CryptoJobBase {
  constructor(mode) {
    this.mode = mode;
    this.ondone = undefined;
  }

  submit(op, args) {
    if (this.mode === kCryptoJobSync) {
      const pair = unwrap(natives(op, this.mode, ...args));
      if (pair[0] === null) pair[0] = undefined;
      else pair[0] = makeNativeError(pair[0]);
      if (pair[0] === undefined && this.convertResult !== undefined)
        pair[1] = this.convertResult(pair[1]);
      return pair;
    }
    if (this.mode === kCryptoJobWebCrypto) {
      const { promise, resolve, reject } = PromiseWithResolvers();
      this._promise = { resolve, reject };
    }
    const id = natives(op, this.mode, ...args);
    jobs.set(id, this);
    if (this.mode === kCryptoJobWebCrypto) return this._promise.promise;
    return undefined;
  }

  complete(error, result) {
    if (this.mode === kCryptoJobWebCrypto) {
      if (error) this._promise.reject(error);
      else this._promise.resolve(result);
      return;
    }
    if (this.ondone !== undefined) this.ondone(error, result);
  }
}

class RandomBytesJob extends CryptoJobBase {
  constructor(mode, buf, offset, size) {
    super(mode);
    this.buf = buf;
    this.offset = offset;
    this.size = size;
  }
  run() {
    return this.submit('randomBytesJob', [this.size]);
  }
  complete(error, result) {
    if (!error) writeInto(this.buf, this.offset, result);
    super.complete(error, error ? undefined : null);
  }
}

// The number of significant bits of a big-endian unsigned integer.
function bitCount(bytes) {
  let i = 0;
  while (i < bytes.length && bytes[i] === 0) i++;
  if (i === bytes.length) return 0;
  return (bytes.length - i - 1) * 8 + (32 - MathClz32(bytes[i]));
}

// Compares two big-endian unsigned integers: negative, zero or positive.
function compareUnsigned(a, b) {
  const la = (bitCount(a) + 7) >> 3;
  const lb = (bitCount(b) + 7) >> 3;
  if (la !== lb) return la - lb;
  for (let i = 0; i < la; i++) {
    const d = a[a.length - la + i] - b[b.length - lb + i];
    if (d !== 0) return d;
  }
  return 0;
}

// The C++ binding's own errors (THROW_ERR_* in src/node_errors.h): the
// message as given, and the code.
function bindingError(Ctor, code, message) {
  const e = new Ctor(message);
  e.code = code;
  return e;
}

class RandomPrimeJob extends CryptoJobBase {
  // RandomPrimeTraits::AdditionalConfig (src/crypto/crypto_random.cc)
  // checks add and rem when the job is made, so generatePrime throws them.
  constructor(mode, size, safe, add, rem) {
    super(mode);
    this.size = size;
    this.safe = safe;
    this.add = add === undefined ? undefined : copyBytes(add);
    this.rem = rem === undefined ? undefined : copyBytes(rem);
    if (this.add !== undefined) {
      if (bitCount(this.add) > size)
        throw bindingError(RangeError, 'ERR_OUT_OF_RANGE', 'invalid options.add');
      if (this.rem !== undefined && compareUnsigned(this.add, this.rem) <= 0)
        throw bindingError(RangeError, 'ERR_OUT_OF_RANGE', 'invalid options.rem');
      // Ramune: OpenSSL searches a class without primes (without safe
      // primes, with safe) for ever, and Node hangs with it. Such a rem, or
      // the default rem for this add, is refused as one not below add is.
      if (!unwrap(natives('primeClassHasPrimes', !!safe, true, this.add,
                          this.rem !== undefined, this.rem === undefined ? new Uint8Array(0) : this.rem))) {
        throw bindingError(RangeError, 'ERR_OUT_OF_RANGE',
                           this.rem !== undefined ? 'invalid options.rem' : 'invalid options.add');
      }
    }
  }
  run() {
    return this.submit('primeJob', [this.size, !!this.safe,
      this.add !== undefined, this.add === undefined ? new Uint8Array(0) : this.add,
      this.rem !== undefined, this.rem === undefined ? new Uint8Array(0) : this.rem]);
  }
  convertResult(result) { return arrayBufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class CheckPrimeJob extends CryptoJobBase {
  constructor(mode, candidate, checks) { super(mode); this.candidate = candidate; this.checks = checks; }
  run() { return this.submit('checkPrimeJob', [copyBytes(this.candidate), this.checks]); }
}

class PBKDF2Job extends CryptoJobBase {
  constructor(mode, password, salt, iterations, keylen, digest) {
    super(mode);
    this.args = [copyBytes(password), copyBytes(salt), iterations, keylen, digest];
  }
  run() {
    if (!unwrap(natives('hashValid', this.args[4])))
      return this.invalidDigestJob();
    return this.submit('pbkdf2Job', this.args);
  }
  invalidDigestJob() {
    if (this.mode === kCryptoJobSync) return [new ERR_CRYPTO_INVALID_DIGEST(this.args[4]), undefined];
    queueTask(() => this.complete(new ERR_CRYPTO_INVALID_DIGEST(this.args[4]), undefined));
    return undefined;
  }
  convertResult(result) { return arrayBufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class ScryptJob extends CryptoJobBase {
  constructor(mode, password, salt, n, r, p, maxmem, keylen) {
    super(mode);
    this.args = [copyBytes(password), copyBytes(salt), n, r, p, maxmem, keylen];
  }
  run() { return this.submit('scryptJob', this.args); }
  convertResult(result) { return arrayBufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class HKDFJob extends CryptoJobBase {
  constructor(mode, hash, key, salt, info, length) {
    super(mode);
    const material = key instanceof KeyObjectHandle ? keyMaterial(key) : copyBytes(key);
    this.args = [hash, material, copyBytes(salt), copyBytes(info), length];
  }
  run() {
    if (!unwrap(natives('hashValid', this.args[0]))) {
      const error = new ERR_CRYPTO_INVALID_DIGEST(this.args[0]);
      if (this.mode === kCryptoJobSync) return [error, undefined];
      queueTask(() => this.complete(error, undefined));
      return undefined;
    }
    return this.submit('hkdfJob', this.args);
  }
  convertResult(result) { return arrayBufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class Argon2Job extends CryptoJobBase {
  constructor(mode, message, nonce, parallelism, tagLength, memory, passes, secret, associatedData, type) {
    super(mode);
    const secretBytes = secret === undefined ? new Uint8Array(0) :
      secret instanceof KeyObjectHandle ? keyMaterial(secret) : copyBytes(secret);
    this.args = [type, copyBytes(message), copyBytes(nonce), parallelism, tagLength, memory, passes,
      secretBytes, associatedData === undefined ? new Uint8Array(0) : copyBytes(associatedData)];
  }
  run() { return this.submit('argon2Job', this.args); }
  convertResult(result) { return arrayBufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class HashJob extends CryptoJobBase {
  constructor(mode, algorithm, data, outputLength) {
    super(mode);
    this.args = [algorithm, copyBytes(data), outputLength === undefined ? -1 : outputLength];
  }
  run() {
    if (this.mode === kCryptoJobSync) {
      const out = oneShotDigest(this.args[0], -1, null, this.args[1], undefined, undefined, this.args[2]);
      return [null, out];
    }
    // A digest is short enough that a one-shot native job wrapper is not
    // needed: run it through the generic asynchronous digest operation.
    if (this.mode === kCryptoJobWebCrypto) {
      const { promise, resolve } = PromiseWithResolvers();
      queueTask(() => resolve(oneShotDigest(this.args[0], -1, null, this.args[1], undefined, undefined, this.args[2])));
      return promise;
    }
    queueTask(() => {
      try {
        this.complete(null, oneShotDigest(this.args[0], -1, null, this.args[1], undefined, undefined, this.args[2]));
      } catch (e) {
        this.complete(e, undefined);
      }
    });
    return undefined;
  }
}

// --- Ciphers ---

class CipherBase {
  constructor(isEncrypt, cipher, credential, iv, authTagLength, ctsMode, xtsStandard) {
    if (ctsMode !== undefined || xtsStandard !== undefined)
      throw new Error('cbc-cts and alternate XTS standards are not implemented');
    const key = credential instanceof KeyObjectHandle ? keyMaterial(credential) : copyBytes(credential);
    const tagLen = authTagLength === undefined ? -1 : authTagLength;
    const result = natives('cipherNew', cipher, !!isEncrypt, key,
      iv === null ? new Uint8Array(0) : copyBytes(iv), tagLen, true);
    if (!result[0]) throw makeNativeError(result[2]);
    this._id = registerHandle(this, result[1]);
    this._finalized = false;
  }

  update(data, encoding) {
    if (this._finalized) throw new Error('Trying to add data in unsupported state');
    const out = unwrap(natives('cipherUpdate', this._id, copyBytes(data, encoding)));
    return bufferOf(out);
  }

  final(encoding) {
    if (this._finalized) {
      const e = new Error('Invalid state');
      e.code = 'ERR_CRYPTO_INVALID_STATE';
      throw e;
    }
    const result = natives('cipherFinal', this._id);
    this._finalized = true;
    if (result[0]) {
      const tag = natives('cipherGetAuthTag', this._id);
      if (tag && tag[0] && tag[1] !== null) this._authTag = bufferOf(tag[1]);
    }
    releaseHandle(this, this._id);
    if (!result[0]) throw makeNativeError(result[2]);
    return outputBytes(result[1], encoding);
  }

  setAutoPadding(autoPadding) {
    if (this._finalized) return false;
    unwrap(natives('cipherSetAutoPadding', this._id, !!autoPadding));
    return true;
  }

  setAAD(aad, plaintextLength) {
    if (this._finalized) return false;
    const result = natives('cipherSetAAD', this._id, copyBytes(aad),
      plaintextLength === undefined ? -1 : plaintextLength);
    if (!result[0]) throw makeNativeError(result[2]);
    return result[1];
  }

  setAuthTag(tag) {
    if (this._finalized) return false;
    const result = natives('cipherSetAuthTag', this._id, copyBytes(tag));
    if (!result[0]) throw makeNativeError(result[2]);
    return result[1];
  }

  getAuthTag() {
    if (this._authTag !== undefined) return this._authTag;
    if (this._finalized) return undefined;
    const result = natives('cipherGetAuthTag', this._id);
    if (!result[0] || result[1] === null) return undefined;
    return bufferOf(result[1]);
  }
}

function validCipherLengthOption(info, keyLength, ivLength) {
  if (keyLength !== undefined && keyLength !== info.keyLength) return false;
  if (ivLength === undefined) return true;
  switch (info.mode) {
    case 'gcm': return ivLength >= 1 && ivLength <= 128;
    case 'ccm': return ivLength >= 7 && ivLength <= 13;
    case 'ocb': return ivLength >= 1 && ivLength <= 15;
  }
  if (info.name === 'chacha20-poly1305') return ivLength === 12;
  if (info.ivLength === undefined) return ivLength === 0;
  return ivLength === info.ivLength;
}

function getCipherInfo(nameOrNid, keyLength, ivLength) {
  let lookup = nameOrNid;
  if (typeof nameOrNid === 'number') {
    lookup = undefined;
    const ciphers = getCiphers();
    for (let i = 0; i < ciphers.length; i++) {
      const candidate = unwrap(natives('cipherInfo', ciphers[i]));
      if (candidate !== null && candidate.nid === nameOrNid) {
        lookup = ciphers[i];
        break;
      }
    }
    if (lookup === undefined) return undefined;
  }
  const info = unwrap(natives('cipherInfo', lookup));
  if (info === null || !validCipherLengthOption(info, keyLength, ivLength)) return undefined;
  // Node's GetCipherInfo reports the checked lengths, not the cipher's
  // defaults, when the caller supplies usable keyLength or ivLength options.
  if (keyLength !== undefined) info.keyLength = keyLength;
  if (ivLength !== undefined) info.ivLength = ivLength === 0 ? undefined : ivLength;
  if (info.mode === 'stream' && !('blockSize' in info)) info.blockSize = undefined;
  ObjectSetPrototypeOf(info, null);
  return info;
}


// Ramune does not implement X509Certificate: constructing one throws Node's
// error for a feature that is unavailable on the platform.
function x509Unavailable() {
  return new ERR_FEATURE_UNAVAILABLE_ON_PLATFORM('crypto.X509Certificate');
}

function createX509CertificateClass(callback) {
  class NativeX509Certificate {
    constructor() {
      throw x509Unavailable();
    }
  }
  return callback(NativeX509Certificate);
}
function getX509CertificateSnapshot() { return undefined; }
function isX509Certificate() { return false; }
function parseX509Snapshot() {
  throw x509Unavailable();
}

function generatedKeyHandle(tuple, type) {
  const handle = new KeyObjectHandle();
  canonicalKeyHandle(handle, type, tuple[0], tuple[1],
    type === kKeyTypePrivate ? tuple[2] : null);
  return handle;
}

function encodeGeneratedKey(handle, format, type, cipher, passphrase) {
  if (format === undefined) return handle;
  if (format === kKeyFormatJWK) return handle.exportJwk({ __proto__: null }, false);
  return handle.export(format, type, cipher, passphrase);
}

class KeyPairGenJobBase extends CryptoJobBase {
  constructor(mode, encoding) {
    super(mode);
    this.encoding = encoding;
  }
  convertResult(result) {
    const enc = this.encoding;
    const publicHandle = generatedKeyHandle(result, kKeyTypePublic);
    const privateHandle = generatedKeyHandle(result, kKeyTypePrivate);
    return [
      encodeGeneratedKey(publicHandle, enc[0], enc[1]),
      encodeGeneratedKey(privateHandle, enc[2], enc[3], enc[4], enc[5]),
    ];
  }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

function tailEncoding(args) {
  return args.slice(-6);
}

class RsaKeyPairGenJob extends KeyPairGenJobBase {
  constructor(mode, variant, modulusLength, publicExponent, ...rest) {
    super(mode, tailEncoding(rest));
    this.variant = variant;
    this.modulusLength = modulusLength;
    this.publicExponent = publicExponent;
    const params = rest.slice(0, -6);
    this.hashAlgorithm = params[0];
    this.mgf1HashAlgorithm = params[1];
    this.saltLength = params[2];
  }
  run() {
    return this.submit('rsaKeyGenJob', [this.variant, this.modulusLength,
      this.publicExponent, this.hashAlgorithm === undefined ? '' : this.hashAlgorithm,
      this.mgf1HashAlgorithm === undefined ? '' : this.mgf1HashAlgorithm,
      this.saltLength === undefined ? 0 : this.saltLength, this.saltLength !== undefined]);
  }
}

class DsaKeyPairGenJob extends KeyPairGenJobBase {
  constructor(mode, modulusLength, divisorLength, ...rest) {
    super(mode, tailEncoding(rest));
    this.modulusLength = modulusLength;
    this.divisorLength = divisorLength;
  }
  run() {
    return this.submit('dsaKeyGenJob', [this.modulusLength,
      this.divisorLength]);
  }
}

class EcKeyPairGenJob extends KeyPairGenJobBase {
  constructor(mode, namedCurve, paramEncoding, ...rest) {
    super(mode, tailEncoding(rest));
    this.namedCurve = namedCurve;
    this.paramEncoding = paramEncoding;
  }
  run() {
    return this.submit('ecKeyGenJob', [this.namedCurve]);
  }
}

class DhKeyPairGenJob extends KeyPairGenJobBase {
  constructor(mode, primeOrGroup, generator, ...rest) {
    // Node calls (mode, group, ...encoding) for a named group but
    // (mode, primeOrLength, generator, ...encoding) otherwise, so for the
    // string form the generator parameter is really the first encoding slot.
    if (typeof primeOrGroup === 'string') {
      super(mode, tailEncoding([generator, ...rest]));
    } else {
      super(mode, tailEncoding(rest));
    }
    this.primeOrGroup = primeOrGroup;
    this.generator = generator;
  }
  run() {
    if (typeof this.primeOrGroup === 'string') {
      return this.submit('dhKeyGenJob', [this.primeOrGroup, new Uint8Array(0), 2, 0]);
    }
    if (typeof this.primeOrGroup === 'number') {
      return this.submit('dhKeyGenJob', ['', new Uint8Array(0),
        this.generator === undefined ? 2 : this.generator, this.primeOrGroup]);
    }
    return this.submit('dhKeyGenJob', ['', copyBytes(this.primeOrGroup),
      this.generator === undefined ? 2 : this.generator, 0]);
  }
}

const namedKeyGenTypes = new Set([
  'ed25519', 'ed448', 'x25519', 'x448',
  'ml-dsa-44', 'ml-dsa-65', 'ml-dsa-87',
  'ml-kem-512', 'ml-kem-768', 'ml-kem-1024',
  'slh-dsa-sha2-128s', 'slh-dsa-sha2-128f', 'slh-dsa-sha2-192s', 'slh-dsa-sha2-192f',
  'slh-dsa-sha2-256s', 'slh-dsa-sha2-256f', 'slh-dsa-shake-128s', 'slh-dsa-shake-128f',
  'slh-dsa-shake-192s', 'slh-dsa-shake-192f', 'slh-dsa-shake-256s', 'slh-dsa-shake-256f',
]);

class NamedKeyPairGenJob extends KeyPairGenJobBase {
  constructor(mode, type, ...rest) {
    super(mode, tailEncoding(rest));
    if (!namedKeyGenTypes.has(type)) {
      const e = new TypeError(`The argument 'type' must be a supported key type. Received '${type}'`);
      e.code = 'ERR_INVALID_ARG_VALUE';
      throw e;
    }
    this.type = type;
  }
  run() { return this.submit('namedKeyGenJob', [this.type]); }
}

class SecretKeyGenJob extends CryptoJobBase {
  constructor(mode, length) {
    super(mode);
    this.length = length;
  }
  run() { return this.submit('secretKeyGenJob', [this.length]); }
  convertResult(result) {
    const handle = new KeyObjectHandle();
    handle.init(kKeyTypeSecret, bufferOf(result));
    return handle;
  }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

function resolvedKeyHandle(data, format, type, passphrase, namedCurve, wantPrivate) {
  if (data instanceof KeyObjectHandle) return data;
  const handle = new KeyObjectHandle();
  handle.init(wantPrivate ? kKeyTypePrivate : kKeyTypePublic, data, format, type,
    passphrase, namedCurve);
  return handle;
}

function nativeKeyTriple(handle) {
  const data = asymmetricKeyData(handle);
  return [data.asymmetricKeyType, data.publicDER, data.privateDER];
}

function signatureNativeArgs(data, format, type, passphrase, namedCurve, wantPrivate,
  input, algorithm, saltLength, padding, dsaEncoding, context, signature, signing) {
  const handle = resolvedKeyHandle(data, format, type, passphrase, namedCurve, wantPrivate);
  return [...nativeKeyTriple(handle), copyBytes(input),
    algorithm == null ? '' : algorithm,
    saltLength === undefined ? -999 : saltLength,
    padding === undefined ? 0 : padding,
    dsaEncoding === undefined ? 0 : dsaEncoding,
    context === undefined ? new Uint8Array(0) : copyBytes(context),
    signature === undefined ? new Uint8Array(0) : copyBytes(signature),
    !!signing];
}

function kemNativeArgs(data, format, type, passphrase, namedCurve, wantPrivate) {
  const handle = resolvedKeyHandle(data, format, type, passphrase, namedCurve, wantPrivate);
  return nativeKeyTriple(handle);
}

class KEMEncapsulateJob extends CryptoJobBase {
  constructor(mode, keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve) {
    super(mode);
    this.keyArgs = [keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve];
  }
  run() {
    return this.submit('kemEncapsulateJob', [kemNativeArgs(...this.keyArgs, false)].flat());
  }
  convertResult(result) {
    return [bufferOf(result[0]), bufferOf(result[1])];
  }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class KEMDecapsulateJob extends CryptoJobBase {
  constructor(mode, keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve, ciphertext) {
    super(mode);
    this.keyArgs = [keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve];
    this.ciphertext = copyBytes(ciphertext);
  }
  run() {
    return this.submit('kemDecapsulateJob', [[...kemNativeArgs(...this.keyArgs, true), this.ciphertext]].flat());
  }
  convertResult(result) { return bufferOf(result); }
  complete(error, result) {
    if (!error) result = this.convertResult(result);
    super.complete(error, result);
  }
}

class SignJob extends CryptoJobBase {
  constructor(mode, signMode, keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve,
    data, algorithm, pssSaltLength, rsaPadding, dsaSigEnc, context, signature) {
    super(mode);
    this.signMode = signMode;
    this.keyArgs = [keyData, keyFormat, keyType, keyPassphrase, keyNamedCurve];
    this.args = [data, algorithm, pssSaltLength, rsaPadding, dsaSigEnc, context, signature];
  }
  run() {
    const signing = this.signMode === 0;
    return this.submit('signJob', [signatureNativeArgs(...this.keyArgs,
      signing,
      ...this.args, signing)].flat());
  }
}

function bufferedCopyBytes(chunks, length) {
  return joinedBytes(chunks, length);
}

class Sign {
  init(algorithm) {
    if (!unwrap(natives('hashValid', algorithm))) {
      const e = new TypeError('Invalid digest');
      e.code = 'ERR_CRYPTO_INVALID_DIGEST';
      throw e;
    }
    this._algorithm = algorithm;
    this._chunks = [];
    this._length = 0;
  }
  update(data, encoding) {
    const bytes = copyBytes(data, encoding);
    this._chunks.push(bytes);
    this._length += bytes.byteLength;
    return true;
  }
  sign(data, format, type, passphrase, namedCurve, padding, saltLength, dsaEncoding) {
    if (this._chunks === null) throw invalidStateError('Not initialised');
    const input = joinedBytes(this._chunks, this._length);
    this._chunks = null;
    const handle = resolvedKeyHandle(data, format, type, passphrase, namedCurve, true);
    if (handle.getAsymmetricKeyType() === 'ed25519') {
      const e = new Error('Unsupported crypto operation');
      e.code = 'ERR_CRYPTO_UNSUPPORTED_OPERATION';
      throw e;
    }
    const args = signatureNativeArgs(data, format, type, passphrase, namedCurve, true,
      input, this._algorithm, saltLength, padding, dsaEncoding, undefined, undefined, true);
    return bufferOf(unwrap(natives('signOnce', ...args)));
  }
}

class Verify {
  init(algorithm) {
    if (!unwrap(natives('hashValid', algorithm))) {
      const e = new TypeError('Invalid digest');
      e.code = 'ERR_CRYPTO_INVALID_DIGEST';
      throw e;
    }
    this._algorithm = algorithm;
    this._chunks = [];
    this._length = 0;
  }
  update(data, encoding) {
    const bytes = copyBytes(data, encoding);
    this._chunks.push(bytes);
    this._length += bytes.byteLength;
    return true;
  }
  verify(data, format, type, passphrase, namedCurve, signature, padding, saltLength, dsaEncoding) {
    if (this._chunks === null) throw invalidStateError('Not initialised');
    const input = joinedBytes(this._chunks, this._length);
    this._chunks = null;
    const handle = resolvedKeyHandle(data, format, type, passphrase, namedCurve, false);
    if (handle.getAsymmetricKeyType() === 'ed25519') {
      const e = new Error('Unsupported crypto operation');
      e.code = 'ERR_CRYPTO_UNSUPPORTED_OPERATION';
      throw e;
    }
    const args = signatureNativeArgs(data, format, type, passphrase, namedCurve, false,
      input, this._algorithm, saltLength, padding, dsaEncoding, undefined, signature, false);
    return !!unwrap(natives('signOnce', ...args));
  }
}

// --- RSA encryption and Diffie-Hellman ---

function rsaCryptBinding(privateOperation, encrypt, data, format, type, passphrase,
  namedCurve, input, padding, oaepHash, oaepLabel, mgf1Hash) {
  const handle = resolvedKeyHandle(data, format, type, passphrase, namedCurve,
    privateOperation);
  const args = [!!privateOperation, !!encrypt, ...nativeKeyTriple(handle),
    copyBytes(input), padding === undefined ? 0 : padding,
    oaepHash === undefined ? 'sha1' : oaepHash,
    oaepLabel === undefined ? new Uint8Array(0) : copyBytes(oaepLabel),
    mgf1Hash === undefined ? '' : mgf1Hash];
  return bufferOf(unwrap(natives('rsaCrypt', ...args)));
}

function privateDecrypt(...args) { return rsaCryptBinding(true, false, ...args); }
function privateEncrypt(...args) { return rsaCryptBinding(true, true, ...args); }
function publicDecrypt(...args) { return rsaCryptBinding(false, false, ...args); }
function publicEncrypt(...args) { return rsaCryptBinding(false, true, ...args); }

function intBytesLEastSignificant(n) {
  const out = [];
  do {
    out.unshift(n & 0xff);
    n = Math.floor(n / 256);
  } while (n !== 0);
  return new Uint8Array(out);
}

class DiffieHellmanState {
  constructor(prime, generator) {
    this._prime = copyBytes(prime);
    this._generator = typeof generator === 'number' ? intBytesLEastSignificant(generator) : copyBytes(generator);
    this._privateKey = null;
    this._publicKey = null;
    this.verifyError = unwrap(natives('dhCheck', this._prime, this._generator));
  }
  generateKeys() {
    if ((this._prime.length * 8) - (this._prime[0] === 0 ? 8 : 0) < 512) {
      const e = new Error('Key generation failed');
      e.code = 'ERR_CRYPTO_OPERATION_FAILED';
      throw e;
    }
    if (this._privateKey !== null) {
      this._publicKey = copyBytes(unwrap(natives('dhPublicKey', this._prime, this._generator, this._privateKey)));
      return bufferOf(this._publicKey);
    }
    const pair = unwrap(natives('dhGenerateKeys', this._prime, this._generator));
    this._privateKey = copyBytes(pair[0]);
    this._publicKey = copyBytes(pair[1]);
    return bufferOf(this._publicKey);
  }
  computeSecret(key) {
    if (this._privateKey === null) {
      const e = new Error('Failed to compute shared secret');
      e.code = 'ERR_CRYPTO_OPERATION_FAILED';
      throw e;
    }
    return bufferOf(unwrap(natives('dhComputeSecret', this._prime, this._privateKey, copyBytes(key))));
  }
  getPrime() { return bufferOf(this._prime); }
  getGenerator() { return bufferOf(this._generator); }
  getPublicKey() {
    if (this._publicKey === null) throw invalidStateError('No public key - did you forget to generate one?');
    return bufferOf(this._publicKey);
  }
  getPrivateKey() {
    if (this._privateKey === null) throw invalidStateError('No private key - did you forget to generate one?');
    return bufferOf(this._privateKey);
  }
  setPublicKey(key) { this._publicKey = copyBytes(key); }
  setPrivateKey(key) { this._privateKey = copyBytes(key); }
}

class DiffieHellman extends DiffieHellmanState {
  constructor(sizeOrKey, generator) {
    // New in src/crypto/crypto_dh.cc: a size makes new parameters for an
    // int32 generator.
    if (typeof sizeOrKey === 'number' && (sizeOrKey | 0) === sizeOrKey) {
      if (sizeOrKey < 2) {
        throw makeNativeError(['error:0280007E:Diffie-Hellman routines::modulus too small',
          'ERR_OSSL_DH_MODULUS_TOO_SMALL', 'Diffie-Hellman routines', 'modulus too small']);
      }
      if (typeof generator !== 'number' || (generator | 0) !== generator)
        throw bindingError(TypeError, 'ERR_INVALID_ARG_TYPE', 'Second argument must be an int32');
      if (generator < 2) {
        throw makeNativeError(['error:02800065:Diffie-Hellman routines::bad generator',
          'ERR_OSSL_DH_BAD_GENERATOR', 'Diffie-Hellman routines', 'bad generator']);
      }
      // DHPointer::New(bits, generator) fails for a size OpenSSL refuses.
      const result = natives('dhNewPrime', sizeOrKey, generator);
      if (!result || result[0] !== true)
        throw bindingError(TypeError, 'ERR_INVALID_ARG_VALUE', 'Invalid DH parameters');
      super(result[1], generator);
    } else {
      super(sizeOrKey, generator === undefined ? 2 : generator);
    }
  }
}

class DiffieHellmanGroup extends DiffieHellmanState {
  constructor(name) {
    super(unwrap(natives('dhGroupPrime', name)), 2);
  }
}

class ECDH {
  constructor(curve) {
    this._curve = curve;
    if (/^x25519$/i.test(curve)) {
      const e = new Error('Failed to create key using named curve');
      e.code = 'ERR_CRYPTO_OPERATION_FAILED';
      throw e;
    }
    // Constructing the native curve validates its name and platform support.
    unwrap(natives('ecdhGenerateKeys', curve));
    this._privateKey = null;
    this._publicKey = null;
  }
  generateKeys() {
    const pair = unwrap(natives('ecdhGenerateKeys', this._curve));
    this._privateKey = copyBytes(pair[0]);
    this._publicKey = copyBytes(pair[1]);
    return bufferOf(this._publicKey);
  }
  computeSecret(key) {
    if (this._privateKey === null) throw new Error('ECDH key generation is required');
    return bufferOf(unwrap(natives('ecdhComputeSecret', this._curve, this._privateKey, copyBytes(key))));
  }
  getPublicKey(form) {
    if (this._publicKey === null) return bufferOf(new Uint8Array(0));
    return bufferOf(unwrap(natives('ecdhConvertKey', this._curve, this._publicKey, form === undefined ? 4 : form)));
  }
  getPrivateKey() { return this._privateKey === null ? bufferOf(new Uint8Array(0)) : bufferOf(this._privateKey); }
  setPrivateKey(key) {
    this._privateKey = copyBytes(key);
    this._publicKey = copyBytes(unwrap(natives('ecdhPublic', this._curve, this._privateKey, 4)));
  }
  setPublicKey(key) { this._publicKey = copyBytes(key); }
}

function ECDHConvertKey(key, curve, form) {
  return bufferOf(unwrap(natives('ecdhConvertKey', curve, copyBytes(key), form)));
}

class DHBitsJob extends CryptoJobBase {
  constructor(mode, pubData, pubFormat, pubType, pubPassphrase, pubNamedCurve,
    privData, privFormat, privType, privPassphrase, privNamedCurve) {
    super(mode);
    this.pubArgs = [pubData, pubFormat, pubType, pubPassphrase, pubNamedCurve];
    this.privArgs = [privData, privFormat, privType, privPassphrase, privNamedCurve];
  }
  run() {
    const priv = resolvedKeyHandle(...this.privArgs, true);
    const pub = resolvedKeyHandle(...this.pubArgs, false);
    return this.submit('dhBitsJob', [...nativeKeyTriple(priv), ...nativeKeyTriple(pub)]);
  }
}

// --- Random and miscellaneous binding functions ---

function randomFillSync(buf, offset, size) {
  const out = unwrap(natives('randomBytes', size));
  writeInto(buf, offset, out);
}

function secureBuffer(size) {
  return new FastBuffer(size);
}

function timingSafeEqual(a, b) {
  if (!isArrayBufferView(a) || !isArrayBufferView(b))
    throw new ERR_INVALID_ARG_TYPE('buf1', ['Buffer', 'TypedArray', 'DataView'], !isArrayBufferView(a) ? a : b);
  const result = natives('timingSafeEqual', copyBytes(a), copyBytes(b));
  if (!result[0]) throw makeNativeError(result[2]);
  return result[1];
}

function getCiphers() { return unwrap(natives('lists'))[1]; }
function getHashes() { return unwrap(natives('lists'))[0]; }
function getCurves() { return unwrap(natives('lists'))[2]; }
function getMacs() { return unwrap(natives('lists'))[3]; }

function setEngine() {
  const err = new Error('Custom engines not supported by this OpenSSL');
  err.code = 'ERR_CRYPTO_CUSTOM_ENGINE_NOT_SUPPORTED';
  throw err;
}

function secureHeapUsed() { return 0; }
function getOpenSSLSecLevelCrypto() { return 1; }
function getCachedAliases() { return { __proto__: null }; }
function getCachedMacAliases() { return { __proto__: null }; }
function getFipsCrypto() { return 0; }
function getFipsCryptoGeneration() { return 1; }
function setFipsCrypto() { return undefined; }
function testFipsCrypto() { return 1; }
function isKeyAlgorithmAvailable() { return false; }

module.exports = {
  __proto__: null,

  kCryptoJobAsync,
  kCryptoJobSync,
  kCryptoJobWebCrypto,

  kKeyTypeSecret,
  kKeyTypePublic,
  kKeyTypePrivate,
  kKeyFormatPEM,
  kKeyFormatDER,
  kKeyFormatJWK,
  kKeyFormatRawPublic,
  kKeyFormatRawPrivate,
  kKeyFormatRawSeed,
  kKeyFormatStore,
  kKeyEncodingPKCS1,
  kKeyEncodingPKCS8,
  kKeyEncodingSPKI,
  kKeyEncodingSEC1,

  KeyObjectHandle,
  createNativeKeyObjectClass,
  getKeyObjectSlots: getNativeKeyObjectSlots,
  isKeyObject: (value) => value != null && typeof value === 'object' && isNativeKeyObjectBrand(value),
  createCryptoKeyClass,
  getCryptoKeySlots: cryptoKeySlots,
  keyObjectToCryptoKey,
  isCryptoKey: (value) => value != null && typeof value === 'object' && isCryptoKeyBrand(value),

  Hash,
  Hmac,
  HashJob,
  oneShotDigest,
  TurboShakeJob: undefined,
  KangarooTwelveJob: undefined,

  RandomBytesJob,
  RandomPrimeJob,
  CheckPrimeJob,
  PBKDF2Job,
  ScryptJob,
  HKDFJob,
  Argon2Job,
  randomFillSync,
  secureBuffer,

  CipherBase,
  getCipherInfo,

  getCiphers,
  getCurves,
  getHashes,
  getMacs,
  setEngine,
  secureHeapUsed,
  getCachedAliases,
  getCachedMacAliases,
  getOpenSSLSecLevelCrypto,
  kKeyVariantAES_OCB_128: true,
  getFipsCrypto,
  getFipsCryptoGeneration,
  setFipsCrypto,
  testFipsCrypto,
  isKeyAlgorithmAvailable,
  timingSafeEqual,

  kTypeArgon2d: 1,
  kTypeArgon2i: 2,
  kTypeArgon2id: 3,

  parsePKCS12: unavailable('crypto.parsePKCS12'),
  Sign,
  SignJob,
  Verify,
  KeyGenJob: CryptoJobBase,
  kSignJobModeSign: 0,
  kSignJobModeVerify: 1,
  kSigEncDER: 0,
  kSigEncP1363: 1,
  RsaKeyPairGenJob,
  DsaKeyPairGenJob,
  EcKeyPairGenJob,
  DhKeyPairGenJob,
  NamedKeyPairGenJob,
  SecretKeyGenJob,
  kKeyVariantRSA_PSS: 1,
  kKeyVariantRSA_SSA_PKCS1_v1_5: 0,
  OPENSSL_EC_NAMED_CURVE: 1,
  OPENSSL_EC_EXPLICIT_CURVE: 0,
  DiffieHellman,
  DiffieHellmanGroup,
  ECDH,
  DHBitsJob,
  ECDHConvertKey,
  createX509CertificateClass,
  getX509CertificateSnapshot,
  isX509Certificate,
  parseX509Snapshot,
  X509_CHECK_FLAG_ALWAYS_CHECK_SUBJECT: 1,
  X509_CHECK_FLAG_NEVER_CHECK_SUBJECT: 2,
  X509_CHECK_FLAG_NO_WILDCARDS: 4,
  X509_CHECK_FLAG_NO_PARTIAL_WILDCARDS: 8,
  X509_CHECK_FLAG_MULTI_LABEL_WILDCARDS: 16,
  X509_CHECK_FLAG_SINGLE_LABEL_SUBDOMAINS: 32,
  X509Certificate: undefined,
  Certificate: { __proto__: null },
  KEMEncapsulateJob,
  KEMDecapsulateJob,
  privateDecrypt,
  privateEncrypt,
  publicDecrypt,
  publicEncrypt,
  exportEncryptionKey: unavailable('crypto.exportEncryptionKey'),
  importEncryptionKey: unavailable('crypto.importEncryptionKey'),
};

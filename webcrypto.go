package ramune

import (
	"crypto/rand"
	"fmt"
)

// installWebCrypto installs the Web Cryptography API
// (https://w3c.github.io/webcrypto/): crypto, Crypto, SubtleCrypto and
// CryptoKey. The operations run in Go. A CryptoKey keeps its key's material
// (see webcryptoMaterial) in a private field and passes it to them, so a key
// lives exactly as long as the objects that hold it. Installing it again is a
// no-op.
func (r *Runtime) installWebCrypto() error {
	if r.webcryptoKeys != nil {
		return nil
	}
	if err := webcryptoGoCallbacks(r); err != nil {
		return err
	}
	return r.execLocked(webCryptoJSSource())
}

func goCryptoRandomFill(args []any) (any, error) {
	n, _ := args[0].(float64)
	if n < 0 || n > 65536 {
		return nil, fmt.Errorf("getRandomValues: invalid length %v", n)
	}
	buf := make([]byte, int(n))
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// subtleSafe keeps a missed invalid input in a crypto package from taking the
// process down; validation errors are reported as OperationError instead.
func subtleSafe(name string, fn func([]any) (any, error)) func([]any) (any, error) {
	return func(args []any) (res any, err error) {
		defer func() {
			if p := recover(); p != nil {
				res, err = nil, fmt.Errorf("OperationError: %s: %v", name, p)
			}
		}()
		return fn(args)
	}
}

func webCryptoJSSource() string {
	return `
(function() {
'use strict';
var web = globalThis.__webEvents;
var defineGlobal = web.defineGlobal;
var defineAccessor = web.defineAccessor;
var defineMethod = web.defineMethod;
var defineToStringTag = web.defineToStringTag;
var setLength = web.setLength;
var webIDLString = web.webIDLString;
var jsonStringify = JSON.stringify;
var jsonParse = JSON.parse;
var utf8Encoder = new TextEncoder();
var utf8Decoder = new TextDecoder();
var call = Function.prototype.call.bind(Function.prototype.call);
var emptyBytes = new Uint8Array(0);

function typeError(message) {
	return new TypeError(message);
}

function domException(name, message) {
	return new DOMException(message, name);
}

// --- Go operations ---

var goErrorPattern = new RegExp('^(TypeError|NotSupportedError|SyntaxError|InvalidAccessError|DataError|' +
	'OperationError|QuotaExceededError|TypeMismatchError): ([\\s\\S]*)$');

// The error a Go operation reports is a message that starts with the name of
// the exception to throw.
function goException(e) {
	var message = typeof e === 'string' ? e : (e && e.message !== undefined ? String(e.message) : String(e));
	var match = goErrorPattern.exec(message);
	if (!match) return domException('OperationError', message);
	return match[1] === 'TypeError' ? typeError(match[2]) : domException(match[1], match[2]);
}

function goOperation(name) {
	var fn = globalThis[name];
	delete globalThis[name];
	return function() {
		try {
			return fn.apply(undefined, arguments);
		} catch (e) {
			throw goException(e);
		}
	};
}

var go = {
	digest: goOperation('__go_wc_digest'),
	generateKey: goOperation('__go_wc_generate'),
	sign: goOperation('__go_wc_sign'),
	verify: goOperation('__go_wc_verify'),
	encrypt: goOperation('__go_wc_encrypt'),
	decrypt: goOperation('__go_wc_decrypt'),
	rsaEncrypt: goOperation('__go_wc_rsa_encrypt'),
	rsaDecrypt: goOperation('__go_wc_rsa_decrypt'),
	deriveBits: goOperation('__go_wc_derive'),
	importKey: goOperation('__go_wc_import'),
	exportKey: goOperation('__go_wc_export'),
	encapsulate: goOperation('__go_wc_encapsulate'),
	decapsulate: goOperation('__go_wc_decapsulate'),
	publicMaterial: goOperation('__go_wc_public_material'),
	randomFill: goOperation('__go_crypto_random_fill')
};

// --- WebIDL conversions ---

function getter(prototype, name) {
	var descriptor = Object.getOwnPropertyDescriptor(prototype, name);
	return descriptor ? descriptor.get : undefined;
}

var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
var typedArrayBuffer = getter(typedArrayPrototype, 'buffer');
var typedArrayByteOffset = getter(typedArrayPrototype, 'byteOffset');
var typedArrayByteLength = getter(typedArrayPrototype, 'byteLength');
var typedArrayName = getter(typedArrayPrototype, Symbol.toStringTag);
var dataViewBuffer = getter(DataView.prototype, 'buffer');
var dataViewByteOffset = getter(DataView.prototype, 'byteOffset');
var dataViewByteLength = getter(DataView.prototype, 'byteLength');
var arrayBufferByteLength = getter(ArrayBuffer.prototype, 'byteLength');
var arrayBufferResizable = getter(ArrayBuffer.prototype, 'resizable');

function isObject(value) {
	return value !== null && (typeof value === 'object' || typeof value === 'function');
}

function asciiLowercase(s) {
	return s.replace(/[A-Z]/g, function(c) {
		return String.fromCharCode(c.charCodeAt(0) + 32);
	});
}

function requireArguments(count, required, method) {
	if (count < required) {
		throw typeError("Failed to execute '" + method + "': " + required + ' arguments required, but only ' +
			count + ' present');
	}
}

// An ArrayBuffer has an [[ArrayBufferData]] internal slot that is not shared.
// NodeCompat's SharedArrayBuffers on JavaScriptCore (sharedbuf_jsc.go) pass
// ArrayBuffer's brand check; isSharedArrayBuffer (webmessaging.go) tells
// them apart.
var platformInternal = globalThis.__ramuneWebInternal;
var isSharedArrayBuffer = platformInternal && typeof platformInternal.isSharedArrayBuffer === 'function' ?
	platformInternal.isSharedArrayBuffer : function() { return false; };
function isArrayBuffer(value) {
	try {
		call(arrayBufferByteLength, value);
	} catch (notArrayBuffer) {
		return false;
	}
	return !isSharedArrayBuffer(value);
}

function isTypedArray(value) {
	return call(typedArrayName, value) !== undefined;
}

// A buffer a BufferSource may view: neither shared nor resizable.
function isPlainArrayBuffer(buffer) {
	return isArrayBuffer(buffer) && !(arrayBufferResizable && call(arrayBufferResizable, buffer));
}

function viewedBuffer(view) {
	return isTypedArray(view) ? call(typedArrayBuffer, view) : call(dataViewBuffer, view);
}

// https://webidl.spec.whatwg.org/#BufferSource
function isBufferSource(value) {
	if (ArrayBuffer.isView(value)) return isPlainArrayBuffer(viewedBuffer(value));
	return isPlainArrayBuffer(value);
}

function bufferSource(value, what) {
	if (!isBufferSource(value)) throw typeError(what + ' is not a BufferSource');
	return value;
}

// https://webidl.spec.whatwg.org/#dfn-get-buffer-source-copy
function copyBytes(source) {
	var buffer, offset, length;
	if (ArrayBuffer.isView(source)) {
		try {
			if (isTypedArray(source)) {
				buffer = call(typedArrayBuffer, source);
				offset = call(typedArrayByteOffset, source);
				length = call(typedArrayByteLength, source);
			} else {
				buffer = call(dataViewBuffer, source);
				offset = call(dataViewByteOffset, source);
				length = call(dataViewByteLength, source);
			}
		} catch (detached) {
			return new Uint8Array(0);
		}
	} else {
		buffer = source;
		offset = 0;
		length = call(arrayBufferByteLength, source);
	}
	var out = new Uint8Array(length);
	if (length > 0) out.set(new Uint8Array(buffer, offset, length));
	return out;
}

// The ArrayBuffer of bytes that came from Go.
function arrayBuffer(bytes) {
	if (bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength) return bytes.buffer;
	return bytes.slice().buffer;
}

// https://webidl.spec.whatwg.org/#abstract-opdef-converttoint for an
// [EnforceRange] unsigned integer type whose largest value is max.
function enforceRange(value, max, what) {
	var x = +value;
	if (x !== x || x === Infinity || x === -Infinity) throw typeError(what + ' is not a finite number');
	x = Math.trunc(x) + 0;
	if (x < 0 || x > max) throw typeError(what + ' is outside the range from 0 to ' + max);
	return x;
}

// https://webidl.spec.whatwg.org/#es-unsigned-long
function unsignedLong(value) {
	var x = +value;
	if (x !== x || x === Infinity || x === -Infinity) return 0;
	x = Math.trunc(x) % 4294967296;
	return x < 0 ? x + 4294967296 : x + 0;
}

// https://webidl.spec.whatwg.org/#es-sequence: the values an iterable
// object yields, each converted with convert.
function sequence(value, what, convert) {
	if (!isObject(value)) throw typeError(what + ' is not a sequence');
	var method = value[Symbol.iterator];
	if (typeof method !== 'function') throw typeError(what + ' is not iterable');
	var iterator = call(method, value);
	if (!isObject(iterator)) throw typeError(what + ' has an iterator that is not an object');
	var next = iterator.next;
	var out = [];
	for (;;) {
		var result = call(next, iterator);
		if (!isObject(result)) throw typeError(what + ' has an iterator result that is not an object');
		if (result.done) return out;
		out.push(convert(result.value));
	}
}

// AlgorithmIdentifier and HashAlgorithmIdentifier: (object or DOMString).
function algorithmIdentifier(value) {
	return isObject(value) ? value : webIDLString(value);
}

var keyUsageValues = ['encrypt', 'decrypt', 'sign', 'verify', 'deriveKey', 'deriveBits', 'wrapKey', 'unwrapKey',
	'encapsulateKey', 'encapsulateBits', 'decapsulateKey', 'decapsulateBits'];

function keyUsage(value) {
	var usage = webIDLString(value);
	if (keyUsageValues.indexOf(usage) < 0) throw typeError("'" + usage + "' is not a valid KeyUsage");
	return usage;
}

function keyUsages(value) {
	return sequence(value, 'keyUsages', keyUsage);
}

var keyFormatValues = ['raw', 'raw-public', 'raw-private', 'raw-seed', 'raw-secret', 'spki', 'pkcs8', 'jwk'];

function keyFormat(value) {
	var format = webIDLString(value);
	if (keyFormatValues.indexOf(format) < 0) throw typeError("'" + format + "' is not a valid KeyFormat");
	return format;
}

// https://w3c.github.io/webcrypto/#JsonWebKey-dictionary: its members in the
// order WebIDL converts them.
var jsonWebKeyMembers = [
	['alg', 'string'], ['crv', 'string'], ['d', 'string'], ['dp', 'string'], ['dq', 'string'], ['e', 'string'],
	['ext', 'boolean'], ['k', 'string'], ['key_ops', 'strings'], ['kty', 'string'], ['n', 'string'],
	['oth', 'primes'], ['p', 'string'], ['q', 'string'], ['qi', 'string'], ['use', 'string'], ['x', 'string'],
	['y', 'string'], ['pub', 'string'], ['priv', 'string']
];
var otherPrimesInfoMembers = ['d', 'r', 't'];

function otherPrimesInfo(value) {
	if (value !== undefined && value !== null && !isObject(value)) {
		throw typeError('An oth member is not an RsaOtherPrimesInfo');
	}
	var out = {};
	for (var i = 0; i < otherPrimesInfoMembers.length; i++) {
		var name = otherPrimesInfoMembers[i];
		var member = value == null ? undefined : value[name];
		if (member !== undefined) out[name] = webIDLString(member);
	}
	return out;
}

// https://webidl.spec.whatwg.org/#es-dictionary for JsonWebKey.
function jsonWebKey(value) {
	if (value !== undefined && value !== null && !isObject(value)) throw typeError('keyData is not a JsonWebKey');
	var out = {};
	if (value === undefined || value === null) return out;
	for (var i = 0; i < jsonWebKeyMembers.length; i++) {
		var name = jsonWebKeyMembers[i][0];
		var member = value[name];
		if (member === undefined) continue;
		switch (jsonWebKeyMembers[i][1]) {
		case 'string':
			out[name] = webIDLString(member);
			break;
		case 'boolean':
			out[name] = !!member;
			break;
		case 'strings':
			out[name] = sequence(member, name, webIDLString);
			break;
		case 'primes':
			out[name] = sequence(member, name, otherPrimesInfo);
			break;
		}
	}
	return out;
}

// (BufferSource or JsonWebKey): which of the two keyData is, and its value.
function keyData(value) {
	if (isObject(value)) {
		if (ArrayBuffer.isView(value) || isArrayBuffer(value) || isSharedArrayBuffer(value)) {
			return { isJWK: false, value: bufferSource(value, 'keyData') };
		}
		return { isJWK: true, value: jsonWebKey(value) };
	}
	if (value === undefined || value === null) return { isJWK: true, value: jsonWebKey(value) };
	throw typeError('keyData is not a BufferSource or a JsonWebKey');
}

var sharedArrayBufferByteLength = typeof SharedArrayBuffer === 'function' ?
	getter(SharedArrayBuffer.prototype, 'byteLength') : undefined;

function isSharedArrayBuffer(value) {
	if (!sharedArrayBufferByteLength) return false;
	try {
		call(sharedArrayBufferByteLength, value);
		return true;
	} catch (notShared) {
		return false;
	}
}

// The JsonWebKey dictionary converted to an ECMAScript object, from a JWK Go
// exported.
function jsonWebKeyObject(jwk) {
	var out = {};
	for (var i = 0; i < jsonWebKeyMembers.length; i++) {
		var name = jsonWebKeyMembers[i][0];
		if (jwk[name] === undefined) continue;
		out[name] = name === 'key_ops' ? Array.prototype.slice.call(jwk[name]) : jwk[name];
	}
	return out;
}

// The JSON text of a JWK that exportKey made, whose members are strings,
// booleans and arrays of strings. Serializing them directly keeps toJSON
// methods on the prototypes out of it.
function jsonWebKeyText(jwk) {
	var members = [];
	for (var i = 0; i < jsonWebKeyMembers.length; i++) {
		var name = jsonWebKeyMembers[i][0];
		var value = jwk[name];
		if (value === undefined) continue;
		var text;
		if (typeof value === 'boolean') {
			text = value ? 'true' : 'false';
		} else if (typeof value === 'string') {
			text = jsonStringify(value);
		} else {
			var items = [];
			for (var j = 0; j < value.length; j++) items.push(jsonStringify(value[j]));
			text = '[' + items.join(',') + ']';
		}
		members.push(jsonStringify(name) + ':' + text);
	}
	return '{' + members.join(',') + '}';
}

// https://w3c.github.io/webcrypto/#concept-parse-a-jwk
function parseJWK(bytes) {
	var result;
	try {
		result = jsonParse(utf8Decoder.decode(bytes));
	} catch (e) {
		throw domException('DataError', 'The unwrapped key is not a JSON Web Key');
	}
	if (!isObject(result)) throw domException('DataError', 'The unwrapped key is not a JSON Web Key');
	var key = jsonWebKey(result);
	if (key.kty === undefined) throw domException('DataError', 'The unwrapped JSON Web Key has no kty member');
	return key;
}

// --- Algorithm normalization ---

// https://w3c.github.io/webcrypto/#dfn-supportedAlgorithms: the algorithms
// registered for each operation, with the dictionary type of their
// parameters.
var aesCipher = { 'AES-CTR': 'AesCtrParams', 'AES-CBC': 'AesCbcParams', 'AES-GCM': 'AesGcmParams', 'AES-OCB': 'AeadParams' };
var cipherAlgorithms = {
	'RSA-OAEP': 'RsaOaepParams',
	'AES-CTR': aesCipher['AES-CTR'],
	'AES-CBC': aesCipher['AES-CBC'],
	'AES-GCM': aesCipher['AES-GCM'],
	'AES-OCB': 'AeadParams',
	'ChaCha20-Poly1305': 'AeadParams'
};
var signatureAlgorithms = {
	'RSASSA-PKCS1-v1_5': 'Algorithm',
	'RSA-PSS': 'RsaPssParams',
	'ECDSA': 'EcdsaParams',
	'HMAC': 'Algorithm',
	'Ed25519': 'Algorithm',
	'KMAC128': 'KmacParams',
	'KMAC256': 'KmacParams',
	'ML-DSA-44': 'ContextParams',
	'ML-DSA-65': 'ContextParams',
	'ML-DSA-87': 'ContextParams'
};
var kemAlgorithms = {
	'ML-KEM-512': 'Algorithm', 'ML-KEM-768': 'Algorithm', 'ML-KEM-1024': 'Algorithm',
	'MLKEM768-P256': 'Algorithm', 'MLKEM768-X25519': 'Algorithm', 'MLKEM1024-P384': 'Algorithm'
};
var supportedAlgorithms = {
	encrypt: cipherAlgorithms,
	decrypt: cipherAlgorithms,
	sign: signatureAlgorithms,
	verify: signatureAlgorithms,
	digest: {
		'SHA-1': 'Algorithm', 'SHA-256': 'Algorithm', 'SHA-384': 'Algorithm', 'SHA-512': 'Algorithm',
		'SHA3-256': 'Algorithm', 'SHA3-384': 'Algorithm', 'SHA3-512': 'Algorithm',
		'cSHAKE128': 'CShakeParams', 'cSHAKE256': 'CShakeParams',
		'TurboSHAKE128': 'TurboShakeParams', 'TurboSHAKE256': 'TurboShakeParams',
		'KT128': 'KangarooTwelveParams', 'KT256': 'KangarooTwelveParams'
	},
	generateKey: {
		'RSASSA-PKCS1-v1_5': 'RsaHashedKeyGenParams',
		'RSA-PSS': 'RsaHashedKeyGenParams',
		'RSA-OAEP': 'RsaHashedKeyGenParams',
		'ECDSA': 'EcKeyGenParams',
		'ECDH': 'EcKeyGenParams',
		'AES-CTR': 'AesKeyGenParams',
		'AES-CBC': 'AesKeyGenParams',
		'AES-GCM': 'AesKeyGenParams',
		'AES-KW': 'AesKeyGenParams',
		'HMAC': 'HmacKeyGenParams',
		'Ed25519': 'Algorithm',
		'X25519': 'Algorithm',
		'AES-OCB': 'AesKeyGenParams',
		'ChaCha20-Poly1305': 'Algorithm',
		'KMAC128': 'KmacKeyGenParams',
		'KMAC256': 'KmacKeyGenParams',
		'ML-DSA-44': 'Algorithm',
		'ML-DSA-65': 'Algorithm',
		'ML-DSA-87': 'Algorithm',
		'ML-KEM-512': 'Algorithm',
		'ML-KEM-768': 'Algorithm',
		'ML-KEM-1024': 'Algorithm',
		'MLKEM768-P256': 'Algorithm',
		'MLKEM768-X25519': 'Algorithm',
		'MLKEM1024-P384': 'Algorithm'
	},
	deriveBits: {
		'ECDH': 'EcdhKeyDeriveParams',
		'X25519': 'EcdhKeyDeriveParams',
		'HKDF': 'HkdfParams',
		'PBKDF2': 'Pbkdf2Params',
		'Argon2d': 'Argon2Params',
		'Argon2i': 'Argon2Params',
		'Argon2id': 'Argon2Params'
	},
	importKey: {
		'RSASSA-PKCS1-v1_5': 'RsaHashedImportParams',
		'RSA-PSS': 'RsaHashedImportParams',
		'RSA-OAEP': 'RsaHashedImportParams',
		'ECDSA': 'EcKeyImportParams',
		'ECDH': 'EcKeyImportParams',
		'AES-CTR': 'Algorithm',
		'AES-CBC': 'Algorithm',
		'AES-GCM': 'Algorithm',
		'AES-KW': 'Algorithm',
		'HMAC': 'HmacImportParams',
		'Ed25519': 'Algorithm',
		'X25519': 'Algorithm',
		'HKDF': 'Algorithm',
		'PBKDF2': 'Algorithm',
		'Argon2d': 'Algorithm',
		'Argon2i': 'Algorithm',
		'Argon2id': 'Algorithm',
		'AES-OCB': 'Algorithm',
		'ChaCha20-Poly1305': 'Algorithm',
		'KMAC128': 'KmacImportParams',
		'KMAC256': 'KmacImportParams',
		'ML-DSA-44': 'Algorithm',
		'ML-DSA-65': 'Algorithm',
		'ML-DSA-87': 'Algorithm',
		'ML-KEM-512': 'Algorithm',
		'ML-KEM-768': 'Algorithm',
		'ML-KEM-1024': 'Algorithm',
		'MLKEM768-P256': 'Algorithm',
		'MLKEM768-X25519': 'Algorithm',
		'MLKEM1024-P384': 'Algorithm'
	},
	'get key length': {
		'AES-CTR': 'AesDerivedKeyParams',
		'AES-CBC': 'AesDerivedKeyParams',
		'AES-GCM': 'AesDerivedKeyParams',
		'AES-KW': 'AesDerivedKeyParams',
		'HMAC': 'HmacImportParams',
		'HKDF': 'Algorithm',
		'PBKDF2': 'Algorithm',
		'AES-OCB': 'AesDerivedKeyParams',
		'ChaCha20-Poly1305': 'Algorithm',
		'KMAC128': 'KmacImportParams',
		'KMAC256': 'KmacImportParams',
		'Argon2d': 'Algorithm',
		'Argon2i': 'Algorithm',
		'Argon2id': 'Algorithm'
	},
	// The other encryption algorithms wrap and unwrap keys with their
	// encrypt and decrypt operations.
	wrapKey: { 'AES-KW': 'Algorithm' },
	unwrapKey: { 'AES-KW': 'Algorithm' },
	encapsulate: kemAlgorithms,
	decapsulate: kemAlgorithms,
	'get shared key length': kemAlgorithms,
	// Only SubtleCrypto.supports() normalizes for exportKey (and
	// getPublicKey): exportKey() uses the key's algorithm.
	exportKey: {
		'RSASSA-PKCS1-v1_5': 'Algorithm', 'RSA-PSS': 'Algorithm', 'RSA-OAEP': 'Algorithm',
		'ECDSA': 'Algorithm', 'ECDH': 'Algorithm', 'Ed25519': 'Algorithm', 'X25519': 'Algorithm',
		'AES-CTR': 'Algorithm', 'AES-CBC': 'Algorithm', 'AES-GCM': 'Algorithm', 'AES-KW': 'Algorithm', 'HMAC': 'Algorithm',
		'AES-OCB': 'Algorithm', 'ChaCha20-Poly1305': 'Algorithm', 'KMAC128': 'Algorithm', 'KMAC256': 'Algorithm',
		'ML-DSA-44': 'Algorithm', 'ML-DSA-65': 'Algorithm', 'ML-DSA-87': 'Algorithm',
		'ML-KEM-512': 'Algorithm', 'ML-KEM-768': 'Algorithm', 'ML-KEM-1024': 'Algorithm',
		'MLKEM768-P256': 'Algorithm', 'MLKEM768-X25519': 'Algorithm', 'MLKEM1024-P384': 'Algorithm'
	}
};

// The parameter dictionaries: the dictionary each inherits from, and the
// members it adds in the order WebIDL converts them, with their types and
// whether they are required. Every integer member is [EnforceRange].
var dictionaries = {
	Algorithm: { parent: null, members: [] },
	AesCbcParams: { parent: 'Algorithm', members: [['iv', 'BufferSource', true]] },
	AesCtrParams: { parent: 'Algorithm', members: [['counter', 'BufferSource', true], ['length', 'octet', true]] },
	AesDerivedKeyParams: { parent: 'Algorithm', members: [['length', 'unsigned short', true]] },
	AesGcmParams: {
		parent: 'Algorithm',
		members: [['additionalData', 'BufferSource', false], ['iv', 'BufferSource', true], ['tagLength', 'octet', false]]
	},
	AesKeyGenParams: { parent: 'Algorithm', members: [['length', 'unsigned short', true]] },
	EcdhKeyDeriveParams: { parent: 'Algorithm', members: [['public', 'CryptoKey', true]] },
	EcdsaParams: { parent: 'Algorithm', members: [['hash', 'HashAlgorithmIdentifier', true]] },
	EcKeyGenParams: { parent: 'Algorithm', members: [['namedCurve', 'DOMString', true]] },
	EcKeyImportParams: { parent: 'Algorithm', members: [['namedCurve', 'DOMString', true]] },
	HkdfParams: {
		parent: 'Algorithm',
		members: [['hash', 'HashAlgorithmIdentifier', true], ['info', 'BufferSource', true], ['salt', 'BufferSource', true]]
	},
	HmacImportParams: {
		parent: 'Algorithm',
		members: [['hash', 'HashAlgorithmIdentifier', true], ['length', 'unsigned long', false]]
	},
	HmacKeyGenParams: {
		parent: 'Algorithm',
		members: [['hash', 'HashAlgorithmIdentifier', true], ['length', 'unsigned long', false]]
	},
	Pbkdf2Params: {
		parent: 'Algorithm',
		members: [
			['hash', 'HashAlgorithmIdentifier', true],
			['iterations', 'unsigned long', true],
			['salt', 'BufferSource', true]
		]
	},
	RsaHashedImportParams: { parent: 'Algorithm', members: [['hash', 'HashAlgorithmIdentifier', true]] },
	RsaHashedKeyGenParams: { parent: 'RsaKeyGenParams', members: [['hash', 'HashAlgorithmIdentifier', true]] },
	RsaKeyGenParams: {
		parent: 'Algorithm',
		members: [['modulusLength', 'unsigned long', true], ['publicExponent', 'BigInteger', true]]
	},
	RsaOaepParams: { parent: 'Algorithm', members: [['label', 'BufferSource', false]] },
	AeadParams: {
		parent: 'Algorithm',
		members: [['additionalData', 'BufferSource', false], ['iv', 'BufferSource', true], ['tagLength', 'octet', false]]
	},
	Argon2Params: {
		parent: 'Algorithm',
		members: [['associatedData', 'BufferSource', false], ['memory', 'unsigned long', true], ['nonce', 'BufferSource', true],
			['parallelism', 'unsigned long', true], ['passes', 'unsigned long', true], ['secretValue', 'BufferSource', false],
			['version', 'octet', false]]
	},
	ContextParams: { parent: 'Algorithm', members: [['context', 'BufferSource', false]] },
	CShakeParams: {
		parent: 'Algorithm',
		members: [['customization', 'BufferSource', false], ['functionName', 'BufferSource', false], ['outputLength', 'unsigned long', true]]
	},
	KangarooTwelveParams: {
		parent: 'Algorithm',
		members: [['customization', 'BufferSource', false], ['outputLength', 'unsigned long', true]]
	},
	KmacImportParams: { parent: 'Algorithm', members: [['length', 'unsigned long', false]] },
	KmacKeyGenParams: { parent: 'Algorithm', members: [['length', 'unsigned long', false]] },
	KmacParams: {
		parent: 'Algorithm',
		members: [['customization', 'BufferSource', false], ['outputLength', 'unsigned long', true]]
	},
	TurboShakeParams: {
		parent: 'Algorithm',
		members: [['domainSeparation', 'octet', false], ['outputLength', 'unsigned long', true]]
	},
	RsaPssParams: { parent: 'Algorithm', members: [['saltLength', 'unsigned long', true]] }
};

function convertMember(type, value, what) {
	switch (type) {
	case 'DOMString':
		return webIDLString(value);
	case 'BufferSource':
		return bufferSource(value, what);
	case 'octet':
		return enforceRange(value, 255, what);
	case 'unsigned short':
		return enforceRange(value, 65535, what);
	case 'unsigned long':
		return enforceRange(value, 4294967295, what);
	case 'HashAlgorithmIdentifier':
		return algorithmIdentifier(value);
	case 'BigInteger':
		// typedef Uint8Array BigInteger
		if (!ArrayBuffer.isView(value) || call(typedArrayName, value) !== 'Uint8Array' ||
			!isPlainArrayBuffer(viewedBuffer(value))) {
			throw typeError(what + ' is not a Uint8Array');
		}
		return value;
	case 'CryptoKey':
		if (!isCryptoKey(value)) throw typeError(what + ' is not a CryptoKey');
		return value;
	}
	throw typeError('unknown member type ' + type);
}

// https://w3c.github.io/webcrypto/#algorithm-normalization-normalize-an-algorithm
function normalizeAlgorithm(op, alg) {
	if (!isObject(alg)) return normalizeAlgorithm(op, { name: alg });
	// Convert alg to the Algorithm dictionary.
	var algName = alg.name;
	if (algName === undefined) throw typeError('The algorithm name is required');
	algName = webIDLString(algName);
	var registered = supportedAlgorithms[op];
	var desiredType;
	var lower = asciiLowercase(algName);
	for (var name in registered) {
		if (asciiLowercase(name) === lower) {
			algName = name;
			desiredType = registered[name];
			break;
		}
	}
	if (desiredType === undefined) {
		throw domException('NotSupportedError', "The algorithm '" + algName + "' is not supported for " + op);
	}
	// Convert alg to desiredType: the members of the dictionaries it
	// inherits from first. Like browsers, and as the web platform tests
	// expect, this does not read the name member a second time.
	var chain = [];
	for (var type = desiredType; type !== null; type = dictionaries[type].parent) chain.unshift(dictionaries[type]);
	var normalized = {};
	var i, j, member;
	for (i = 0; i < chain.length; i++) {
		for (j = 0; j < chain[i].members.length; j++) {
			member = chain[i].members[j];
			var value = alg[member[0]];
			if (value === undefined) {
				if (member[2]) throw typeError('The ' + member[0] + ' member of ' + algName + ' parameters is required');
				continue;
			}
			normalized[member[0]] = convertMember(member[1], value, member[0]);
		}
	}
	normalized.name = algName;
	for (i = 0; i < chain.length; i++) {
		for (j = 0; j < chain[i].members.length; j++) {
			member = chain[i].members[j];
			if (normalized[member[0]] === undefined) continue;
			if (member[1] === 'BufferSource') normalized[member[0]] = copyBytes(normalized[member[0]]);
			else if (member[1] === 'HashAlgorithmIdentifier') {
				normalized[member[0]] = normalizeAlgorithm('digest', normalized[member[0]]);
			}
		}
	}
	return normalized;
}

// --- Keys ---

// The usages each algorithm's keys can have: secret keys, and the public and
// private keys of a pair.
var secretUsages = {
	'AES-CTR': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'AES-CBC': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'AES-GCM': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'AES-KW': ['wrapKey', 'unwrapKey'],
	'HMAC': ['sign', 'verify'],
	'HKDF': ['deriveKey', 'deriveBits'],
	'PBKDF2': ['deriveKey', 'deriveBits'],
	'Argon2d': ['deriveKey', 'deriveBits'],
	'Argon2i': ['deriveKey', 'deriveBits'],
	'Argon2id': ['deriveKey', 'deriveBits'],
	'AES-OCB': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'ChaCha20-Poly1305': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'KMAC128': ['sign', 'verify'],
	'KMAC256': ['sign', 'verify']
};
var publicUsages = {
	'RSASSA-PKCS1-v1_5': ['verify'],
	'RSA-PSS': ['verify'],
	'RSA-OAEP': ['encrypt', 'wrapKey'],
	'ECDSA': ['verify'],
	'ECDH': [],
	'Ed25519': ['verify'],
	'X25519': [],
	'ML-DSA-44': ['verify'],
	'ML-DSA-65': ['verify'],
	'ML-DSA-87': ['verify'],
	'ML-KEM-512': ['encapsulateKey', 'encapsulateBits'],
	'ML-KEM-768': ['encapsulateKey', 'encapsulateBits'],
	'ML-KEM-1024': ['encapsulateKey', 'encapsulateBits'],
	'MLKEM768-P256': ['encapsulateKey', 'encapsulateBits'],
	'MLKEM768-X25519': ['encapsulateKey', 'encapsulateBits'],
	'MLKEM1024-P384': ['encapsulateKey', 'encapsulateBits']
};
var privateUsages = {
	'RSASSA-PKCS1-v1_5': ['sign'],
	'RSA-PSS': ['sign'],
	'RSA-OAEP': ['decrypt', 'unwrapKey'],
	'ECDSA': ['sign'],
	'ECDH': ['deriveKey', 'deriveBits'],
	'Ed25519': ['sign'],
	'X25519': ['deriveKey', 'deriveBits'],
	'ML-DSA-44': ['sign'],
	'ML-DSA-65': ['sign'],
	'ML-DSA-87': ['sign'],
	'ML-KEM-512': ['decapsulateKey', 'decapsulateBits'],
	'ML-KEM-768': ['decapsulateKey', 'decapsulateBits'],
	'ML-KEM-1024': ['decapsulateKey', 'decapsulateBits'],
	'MLKEM768-P256': ['decapsulateKey', 'decapsulateBits'],
	'MLKEM768-X25519': ['decapsulateKey', 'decapsulateBits'],
	'MLKEM1024-P384': ['decapsulateKey', 'decapsulateBits']
};

// The formats each algorithm imports keys from.
var rsaFormats = ['spki', 'pkcs8', 'jwk'];
var curveFormats = ['spki', 'pkcs8', 'jwk', 'raw', 'raw-public'];
var importFormats = {
	'AES-CTR': ['raw', 'raw-secret', 'jwk'],
	'AES-CBC': ['raw', 'raw-secret', 'jwk'],
	'AES-GCM': ['raw', 'raw-secret', 'jwk'],
	'AES-KW': ['raw', 'raw-secret', 'jwk'],
	'HMAC': ['raw', 'raw-secret', 'jwk'],
	'HKDF': ['raw', 'raw-secret'],
	'PBKDF2': ['raw', 'raw-secret'],
	'RSASSA-PKCS1-v1_5': rsaFormats,
	'RSA-PSS': rsaFormats,
	'RSA-OAEP': rsaFormats,
	'ECDSA': curveFormats,
	'ECDH': curveFormats,
	'Ed25519': curveFormats,
	'X25519': curveFormats,
	// The Modern Algorithms draft's secret keys have no "raw" format: it
	// is an alias of "raw-secret" only for the algorithms before it.
	'AES-OCB': ['raw-secret', 'jwk'],
	'ChaCha20-Poly1305': ['raw-secret', 'jwk'],
	'KMAC128': ['raw-secret', 'jwk'],
	'KMAC256': ['raw-secret', 'jwk'],
	'Argon2d': ['raw-secret'],
	'Argon2i': ['raw-secret'],
	'Argon2id': ['raw-secret'],
	'ML-DSA-44': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'ML-DSA-65': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'ML-DSA-87': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'ML-KEM-512': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'ML-KEM-768': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'ML-KEM-1024': ['spki', 'pkcs8', 'jwk', 'raw-public', 'raw-seed'],
	'MLKEM768-P256': ['jwk', 'raw-public', 'raw-seed'],
	'MLKEM768-X25519': ['jwk', 'raw-public', 'raw-seed'],
	'MLKEM1024-P384': ['jwk', 'raw-public', 'raw-seed']
};

// The formats each algorithm exports keys to, with the type of key a format
// holds (null: any).
var secretExport = { raw: 'secret', 'raw-secret': 'secret', jwk: 'secret' };
var modernSecretExport = { 'raw-secret': 'secret', jwk: 'secret' };
var rsaExport = { spki: 'public', pkcs8: 'private', jwk: null };
var curveExport = { spki: 'public', pkcs8: 'private', jwk: null, raw: 'public', 'raw-public': 'public' };
var modernMLExport = { spki: 'public', pkcs8: 'private', jwk: null, 'raw-public': 'public', 'raw-seed': 'private' };
var hybridKEMExport = { jwk: null, 'raw-public': 'public', 'raw-seed': 'private' };
var exportFormats = {
	'AES-CTR': secretExport,
	'AES-CBC': secretExport,
	'AES-GCM': secretExport,
	'AES-KW': secretExport,
	'HMAC': secretExport,
	'RSASSA-PKCS1-v1_5': rsaExport,
	'RSA-PSS': rsaExport,
	'RSA-OAEP': rsaExport,
	'ECDSA': curveExport,
	'ECDH': curveExport,
	'Ed25519': curveExport,
	'X25519': curveExport,
	'AES-OCB': modernSecretExport,
	'ChaCha20-Poly1305': modernSecretExport,
	'KMAC128': modernSecretExport,
	'KMAC256': modernSecretExport,
	'ML-DSA-44': modernMLExport,
	'ML-DSA-65': modernMLExport,
	'ML-DSA-87': modernMLExport,
	'ML-KEM-512': modernMLExport,
	'ML-KEM-768': modernMLExport,
	'ML-KEM-1024': modernMLExport,
	'MLKEM768-P256': hybridKEMExport,
	'MLKEM768-X25519': hybridKEMExport,
	'MLKEM1024-P384': hybridKEMExport
};

// The usage intersection of usages and allowed, in the order of the
// KeyUsage enumeration: https://w3c.github.io/webcrypto/#concept-usage-intersection
function usageIntersection(usages, allowed) {
	return keyUsageValues.filter(function(usage) {
		return usages.indexOf(usage) >= 0 && allowed.indexOf(usage) >= 0;
	});
}

function checkUsages(usages, allowed, name) {
	for (var i = 0; i < usages.length; i++) {
		if (allowed.indexOf(usages[i]) < 0) {
			throw domException('SyntaxError', "A " + name + " key cannot have the usage '" + usages[i] + "'");
		}
	}
}

// The [[algorithm]] of a key converted to an ECMAScript object: the members
// of its KeyAlgorithm dictionary in WebIDL order.
function keyAlgorithmObject(algorithm) {
	var out = { name: algorithm.name };
	if (algorithm.modulusLength !== undefined) {
		out.modulusLength = algorithm.modulusLength;
		out.publicExponent = new Uint8Array(algorithm.publicExponent);
	}
	if (algorithm.hash !== undefined) out.hash = { name: algorithm.hash.name };
	if (algorithm.namedCurve !== undefined) out.namedCurve = algorithm.namedCurve;
	if (algorithm.length !== undefined) out.length = algorithm.length;
	return out;
}

// Node's util.inspect, which CryptoKey's inspect.custom calls as Node's
// does (the inspect module loads on first use).
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');

// https://w3c.github.io/webcrypto/#cryptokey-interface
var keyToken = {};
var keyInternals;

class CryptoKey {
	// The key's material, which only Go reads: see webcryptoMaterial.
	#material;
	#type;
	#extractable;
	#algorithm;
	#usages;
	#algorithmObject;
	#usagesObject;

	constructor(token, type, extractable, algorithm, usages, material) {
		if (token !== keyToken) throw new TypeError('Illegal constructor');
		this.#type = type;
		this.#extractable = extractable;
		this.#algorithm = algorithm;
		this.#usages = usages;
		this.#material = material;
	}

	get type() {
		return this.#type;
	}

	get extractable() {
		return this.#extractable;
	}

	// [[algorithm_cached]]
	get algorithm() {
		if (this.#algorithmObject === undefined) this.#algorithmObject = keyAlgorithmObject(this.#algorithm);
		return this.#algorithmObject;
	}

	// [[usages_cached]]
	get usages() {
		if (this.#usagesObject === undefined) this.#usagesObject = this.#usages.slice();
		return this.#usagesObject;
	}

	// Node's (lib/internal/crypto/keys.js): the key's attributes.
	[customInspectSymbol](depth, options) {
		if (depth < 0)
			return this;

		const opts = {
			...options,
			depth: options.depth == null ? null : options.depth - 1,
		};

		return 'CryptoKey ' + ramuneUtil.load().inspect({
			type: this.type,
			extractable: this.extractable,
			algorithm: this.algorithm,
			usages: this.usages,
		}, opts);
	}

	static {
		keyInternals = {
			is: function(value) {
				return isObject(value) && #material in value;
			},
			slots: function(key) {
				return {
					type: key.#type,
					extractable: key.#extractable,
					algorithm: key.#algorithm,
					usages: key.#usages,
					material: key.#material
				};
			},
			// https://w3c.github.io/webcrypto/#cryptokey-interface-clone:
			// a new CryptoKey with the same internal slots.
			clone: function(key) {
				return new CryptoKey(keyToken, key.#type, key.#extractable, key.#algorithm, key.#usages, key.#material);
			}
		};
	}
}

function isCryptoKey(value) {
	return keyInternals.is(value);
}

function cryptoKey(value, what) {
	if (!isCryptoKey(value)) throw typeError(what + ' is not a CryptoKey');
	return value;
}

function keySlots(key) {
	return keyInternals.slots(key);
}

function createKey(type, extractable, algorithm, usages, material) {
	return new CryptoKey(keyToken, type, extractable, algorithm, usages, material);
}

// The internal slots of a CryptoKey, or undefined for any other value, for
// Node's internal/crypto/keys (util.types.isCryptoKey, and the comparisons
// of keys in util.isDeepStrictEqual and assert).
var webInternal = globalThis.__ramuneWebInternal;
if (!webInternal) {
	webInternal = {};
	Object.defineProperty(globalThis, '__ramuneWebInternal', {
		value: webInternal, writable: false, enumerable: false, configurable: true
	});
}
webInternal.cryptoKeySlots = function(value) {
	return isCryptoKey(value) ? keySlots(value) : undefined;
};

// keyObject.toCryptoKey in Node: the importKey steps over a KeyObject's key,
// after the conversions of the method's arguments in Node's order, which
// normalizes the algorithm before it converts the others. keyData() then
// gives the key's format and bytes: its raw secret, SubjectPublicKeyInfo or
// PKCS #8 encoding.
webInternal.keyObjectToCryptoKey = function(keyData, algorithm, extractable, usages) {
	var normalized = normalizeAlgorithm('importKey', algorithmIdentifier(algorithm));
	extractable = !!extractable;
	usages = keyUsages(usages);
	var key = keyData();
	return importKey(key.format, copyBytes(key.bytes), normalized, extractable, usages);
};

web.registerPlatformObjectSerializer(function(value, memory) {
	if (!isCryptoKey(value)) return undefined;
	var clone = keyInternals.clone(value);
	memory.set(value, clone);
	return clone;
});

// The checks of an operation's key: its algorithm is the operation's, and
// its usages include the operation.
function checkKeyFor(key, normalized, usage) {
	var slots = keySlots(key);
	if (slots.algorithm.name !== normalized.name) {
		throw domException('InvalidAccessError', 'The key is not a ' + normalized.name + ' key');
	}
	if (slots.usages.indexOf(usage) < 0) {
		throw domException('InvalidAccessError', "The key's usages do not include '" + usage + "'");
	}
	return slots;
}

function checkKeyType(slots, type) {
	if (slots.type !== type) throw domException('InvalidAccessError', 'The key is not a ' + type + ' key');
}

// --- Operations ---

// The encrypt and decrypt operations of the encryption algorithms, which
// wrapKey and unwrapKey also use.
function cipher(normalized, slots, bytes, encrypt) {
	runParameterSteps(encrypt ? 'encrypt' : 'decrypt', normalized, null);
	if (normalized.name === 'RSA-OAEP') {
		checkKeyType(slots, encrypt ? 'public' : 'private');
		return (encrypt ? go.rsaEncrypt : go.rsaDecrypt)(slots.type, slots.material, bytes,
			normalized.label || emptyBytes, slots.algorithm.hash.name);
	}
	var ivOrCounter = normalized.name === 'AES-CTR' ? normalized.counter : normalized.iv;
	var tagLength = normalized.tagLength === undefined ? 128 : normalized.tagLength;
	return (encrypt ? go.encrypt : go.decrypt)(normalized.name, slots.material, bytes, ivOrCounter || emptyBytes,
		normalized.additionalData || emptyBytes, normalized.length || 0, tagLength);
}

// The hash a signature algorithm uses: the parameters' (ECDSA), else the
// key's (RSA, HMAC).
function signatureHash(normalized, slots) {
	if (normalized.hash !== undefined) return normalized.hash.name;
	return slots.algorithm.hash !== undefined ? slots.algorithm.hash.name : '';
}

// The derive bits operation of the algorithm; length is null or a number
// of bits.
function deriveBits(normalized, slots, length) {
	var name = normalized.name;
	runParameterSteps('deriveBits', normalized, length);
	var publicMaterial = null;
	if (name === 'ECDH' || name === 'X25519') {
		checkKeyType(slots, 'private');
		var publicKey = keySlots(normalized['public']);
		if (publicKey.algorithm.name !== slots.algorithm.name) {
			throw domException('InvalidAccessError', 'The public key is not a ' + name + ' key');
		}
		if (name === 'ECDH' && publicKey.algorithm.namedCurve !== slots.algorithm.namedCurve) {
			throw domException('InvalidAccessError', 'The public key is on a different curve');
		}
		publicMaterial = publicKey.material;
	}
	var hash = normalized.hash !== undefined ? normalized.hash.name : '';
	return go.deriveBits(name, slots.type, slots.material, length === null ? -1 : length, hash,
		normalized.salt || normalized.nonce || emptyBytes, normalized.info || emptyBytes, normalized.iterations || 0, publicMaterial,
		normalized.secretValue || emptyBytes, normalized.associatedData || emptyBytes, normalized.parallelism || 0,
		normalized.memory || 0, normalized.passes || 0, normalized.version === undefined ? -1 : normalized.version);
}

// --- Parameters ---

// The hash functions of the keyed algorithms (HMAC, RSASSA-PKCS1-v1_5,
// RSA-PSS, RSA-OAEP, ECDSA, HKDF and PBKDF2), with their output lengths and
// the block sizes that are HMAC keys' default lengths (Table 2 of NIST SP
// 800-224, and 512 bits for SHA-1). cSHAKE, TurboSHAKE and KangarooTwelve,
// whose output length is a parameter, are digest algorithms only: the
// Modern Algorithms draft does not expect another algorithm to use them.
var keyedHashes = {
	__proto__: null,
	'SHA-1': { outputLength: 160, blockSize: 512 },
	'SHA-256': { outputLength: 256, blockSize: 512 },
	'SHA-384': { outputLength: 384, blockSize: 1024 },
	'SHA-512': { outputLength: 512, blockSize: 1024 },
	'SHA3-256': { outputLength: 256, blockSize: 1088 },
	'SHA3-384': { outputLength: 384, blockSize: 832 },
	'SHA3-512': { outputLength: 512, blockSize: 576 }
};

// The hash function of normalized's hash member, which a NotSupportedError
// rejects when the algorithm cannot use it.
function keyedHash(normalized) {
	var hash = keyedHashes[normalized.hash.name];
	if (hash === undefined) {
		throw domException('NotSupportedError', normalized.name + ' cannot use the hash ' + normalized.hash.name);
	}
	return hash;
}

var namedCurves = ['P-256', 'P-384', 'P-521'];

// The length in bits of an ECDH secret: the field element to octet string
// conversion's for the curve (RFC 6090, 6.2).
var ecdhSecretLengths = { __proto__: null, 'P-256': 256, 'P-384': 384, 'P-521': 528 };

// The most bits PBKDF2 derives here (webcryptoMaxPBKDF2Bytes in
// webcrypto_ops.go).
var maxPBKDF2Length = 65536 * 8;

// The value of a BigInteger, a big-endian Uint8Array, up to 2^31 - 1, and
// Infinity above.
function smallBigInteger(bytes) {
	var value = 0;
	for (var i = 0; i < bytes.length; i++) {
		value = value * 256 + bytes[i];
		if (value > 0x7fffffff) return Infinity;
	}
	return value;
}

function aesLength(normalized) {
	if (normalized.length !== 128 && normalized.length !== 192 && normalized.length !== 256) {
		throw domException('OperationError', 'The AES key length must be 128, 192 or 256');
	}
	return normalized.length;
}

function aesCtrParameters(normalized) {
	if (normalized.counter.length !== 16) throw domException('OperationError', 'The counter must be 16 bytes');
	if (normalized.length === 0 || normalized.length > 128) {
		throw domException('OperationError', 'The counter length must be from 1 to 128 bits');
	}
}

function aesCbcParameters(normalized) {
	if (normalized.iv.length !== 16) throw domException('OperationError', 'The iv must be 16 bytes');
}

// The steps on AES-GCM's iv and additional data reject more than 2^64 - 1
// bytes, which no buffer holds. GCM itself takes an iv of at least one bit
// (NIST SP 800-38D, 5.2.1.1).
function aesGcmIV(normalized) {
	if (normalized.iv.length === 0) throw domException('OperationError', 'The iv must not be empty');
}

function aesGcmTagLength(normalized) {
	var tagLength = normalized.tagLength;
	if (tagLength !== undefined && tagLength !== 32 && tagLength !== 64 && tagLength !== 96 && tagLength !== 104 &&
		tagLength !== 112 && tagLength !== 120 && tagLength !== 128) {
		throw domException('OperationError', 'The tag length must be 32, 64, 96, 104, 112, 120 or 128');
	}
}

// AES-OCB: this implementation, as OpenSSL, takes no empty nonce.
function aesOcbParameters(normalized) {
	if (normalized.iv.length === 0) throw domException('OperationError', 'The iv must not be empty');
	if (normalized.iv.length > 15) throw domException('OperationError', 'The iv must be at most 15 bytes');
	var tagLength = normalized.tagLength;
	if (tagLength !== undefined && tagLength !== 64 && tagLength !== 96 && tagLength !== 128) {
		throw domException('OperationError', 'The tag length must be 64, 96 or 128');
	}
}

function chaChaParameters(normalized) {
	if (normalized.iv.length !== 12) throw domException('OperationError', 'The iv must be 12 bytes');
	if (normalized.tagLength !== undefined && normalized.tagLength !== 128) {
		throw domException('OperationError', 'The tag length must be 128');
	}
}

function ecdsaParameters(normalized) {
	keyedHash(normalized);
}

function mldsaParameters(normalized) {
	if (normalized.context !== undefined && normalized.context.length > 255) {
		throw domException('OperationError', 'The context must be at most 255 bytes');
	}
}

// This KMAC, cSHAKE and KMAC key are byte-oriented: the draft has such an
// implementation reject a length that is not a whole number of bytes with
// a NotSupportedError.
function kmacParameters(normalized) {
	if (normalized.outputLength % 8 !== 0) {
		throw domException('NotSupportedError', 'The KMAC outputLength must be a multiple of 8');
	}
}

function kmacKeyParameters(normalized) {
	if (normalized.length !== undefined && normalized.length % 8 !== 0) {
		throw domException('NotSupportedError', 'The KMAC key length must be a multiple of 8');
	}
}

function cShakeParameters(normalized) {
	if (normalized.outputLength % 8 !== 0) {
		throw domException('NotSupportedError', 'The cSHAKE outputLength must be a multiple of 8');
	}
}

function turboShakeParameters(normalized) {
	if (normalized.outputLength === 0 || normalized.outputLength % 8 !== 0) {
		throw domException('OperationError', 'The outputLength must be a positive multiple of 8');
	}
	var domainSeparation = normalized.domainSeparation === undefined ? 0x1f : normalized.domainSeparation;
	if (domainSeparation < 0x01 || domainSeparation > 0x7f) {
		throw domException('OperationError', 'The domainSeparation must be from 0x01 to 0x7F');
	}
}

function kangarooTwelveParameters(normalized) {
	if (normalized.outputLength === 0 || normalized.outputLength % 8 !== 0) {
		throw domException('OperationError', 'The outputLength must be a positive multiple of 8');
	}
}

// HMAC's generate key steps compute the key's length.
function hmacKeyGenParameters(normalized) {
	var hash = keyedHash(normalized);
	if (normalized.length === undefined) return hash.blockSize;
	if (normalized.length === 0) throw domException('OperationError', 'The HMAC key length must not be zero');
	return normalized.length;
}

// https://w3c.github.io/webcrypto/#dfn-validate-rsa-key-generation-parameters,
// after the limits of this implementation (those of Node, whose messages
// these are): moduli of 512 to 16384 bits, public exponents of up to 2^31 - 1.
function rsaKeyGenParameters(normalized) {
	keyedHash(normalized);
	var modulusLength = normalized.modulusLength;
	var publicExponent = smallBigInteger(copyBytes(normalized.publicExponent));
	if (modulusLength < 512) throw domException('OperationError', 'algorithm.modulusLength must be at least 512');
	if (modulusLength > 16384) throw domException('OperationError', 'modulusLength must be from 512 to 16384');
	if (publicExponent > 0x7fffffff) {
		throw domException('OperationError', 'algorithm.publicExponent must be at most 2^31 - 1');
	}
	if (modulusLength < 4 || publicExponent < 3 || publicExponent % 2 === 0 ||
		publicExponent >= Math.pow(2, modulusLength) - 1) {
		throw domException('OperationError', 'algorithm.publicExponent is not valid for the modulus length');
	}
}

function ecParameters(normalized) {
	if (namedCurves.indexOf(normalized.namedCurve) < 0) {
		throw domException('NotSupportedError', "The named curve '" + normalized.namedCurve + "' is not supported");
	}
}

function rsaImportParameters(normalized) {
	keyedHash(normalized);
}

function hmacImportParameters(normalized) {
	keyedHash(normalized);
	if (normalized.length === 0) throw domException('DataError', 'The HMAC key length must not be zero');
}

// ECDH and X25519: the checks of the public member and of the length.
function ecdhParameters(normalized, length) {
	var publicKey = keySlots(normalized['public']);
	if (publicKey.type !== 'public') throw domException('InvalidAccessError', 'The public member is not a public key');
	if (publicKey.algorithm.name !== normalized.name) {
		throw domException('InvalidAccessError', 'The public key is not a ' + normalized.name + ' key');
	}
	var maximumLength = normalized.name === 'X25519' ? 256 : ecdhSecretLengths[publicKey.algorithm.namedCurve];
	if (length !== null && length > maximumLength) {
		throw domException('OperationError', 'The length must be at most ' + maximumLength + ' bits');
	}
}

function hkdfParameters(normalized, length) {
	var hash = keyedHash(normalized);
	if (length === null || length % 8 !== 0) throw domException('OperationError', 'The length must be a multiple of 8');
	if (length > 255 * hash.outputLength) {
		throw domException('OperationError', 'The length must be at most ' + 255 * hash.outputLength + ' bits');
	}
}

function pbkdf2Parameters(normalized, length) {
	keyedHash(normalized);
	if (length !== null && length > maxPBKDF2Length) {
		throw domException('OperationError', 'PBKDF2 derives at most ' + maxPBKDF2Length / 8 + ' bytes');
	}
	if (length === null || length % 8 !== 0) throw domException('OperationError', 'The length must be a multiple of 8');
	if (normalized.iterations === 0) throw domException('OperationError', 'The iterations must not be zero');
}

function argon2Parameters(normalized, length) {
	if (length === null || length < 32 || length % 8 !== 0) {
		throw domException('OperationError', 'The length must be a multiple of 8 of at least 32');
	}
	if (normalized.version !== undefined && normalized.version !== 0x13) {
		throw domException('OperationError', 'The Argon2 version must be 19 (0x13)');
	}
	if (normalized.parallelism === 0 || normalized.parallelism > 16777215) {
		throw domException('OperationError', 'The parallelism must be from 1 to 16777215');
	}
	if (normalized.memory < 8 * normalized.parallelism) {
		throw domException('OperationError', 'The memory must be at least 8 times the parallelism');
	}
	if (normalized.passes === 0) throw domException('OperationError', 'The passes must not be zero');
}

// HMAC's get key length operation.
function hmacKeyLength(normalized) {
	var hash = keyedHash(normalized);
	if (normalized.length === undefined) return hash.blockSize;
	if (normalized.length === 0) throw typeError('The HMAC key length must not be zero');
	return normalized.length;
}

function kmacKeyLength(normalized) {
	if (normalized.length !== undefined) return normalized.length;
	return normalized.name === 'KMAC128' ? 128 : 256;
}

function chaChaKeyLength() {
	return 256;
}

// HKDF, PBKDF2 and Argon2 keys take what the derivation gives.
function kdfKeyLength() {
	return null;
}

// The steps of each algorithm's operations that read only the parameters:
// those before the first step that uses a key, data or key data, generates
// a key or returns a value, in the specification's order, after the limits
// of this implementation. Each operation runs them first, and
// SubtleCrypto.supports() runs nothing else, so the two agree:
// https://wicg.github.io/webcrypto-modern-algos/#dfn-determine-support-from-operation-steps
// The usages of generateKey are checked before these, by the method, as the
// generate key operations check them first. The other operations' first
// steps use the key or the data: export key, wrap key, unwrap key,
// encapsulate and decapsulate.
var signatureSteps = {
	__proto__: null,
	'ECDSA': ecdsaParameters,
	'KMAC128': kmacParameters,
	'KMAC256': kmacParameters,
	'ML-DSA-44': mldsaParameters,
	'ML-DSA-65': mldsaParameters,
	'ML-DSA-87': mldsaParameters
};
var noParameterSteps = { __proto__: null };
var parameterSteps = {
	__proto__: null,
	encrypt: {
		__proto__: null,
		'AES-CTR': aesCtrParameters,
		'AES-CBC': aesCbcParameters,
		'AES-GCM': function(normalized) {
			aesGcmIV(normalized);
			aesGcmTagLength(normalized);
		},
		'AES-OCB': aesOcbParameters,
		'ChaCha20-Poly1305': chaChaParameters
	},
	decrypt: {
		__proto__: null,
		'AES-CTR': aesCtrParameters,
		'AES-CBC': aesCbcParameters,
		'AES-GCM': function(normalized) {
			aesGcmTagLength(normalized);
			aesGcmIV(normalized);
		},
		'AES-OCB': aesOcbParameters,
		'ChaCha20-Poly1305': chaChaParameters
	},
	sign: signatureSteps,
	verify: signatureSteps,
	exportKey: noParameterSteps,
	wrapKey: noParameterSteps,
	unwrapKey: noParameterSteps,
	encapsulate: noParameterSteps,
	decapsulate: noParameterSteps,
	digest: {
		__proto__: null,
		'cSHAKE128': cShakeParameters,
		'cSHAKE256': cShakeParameters,
		'TurboSHAKE128': turboShakeParameters,
		'TurboSHAKE256': turboShakeParameters,
		'KT128': kangarooTwelveParameters,
		'KT256': kangarooTwelveParameters
	},
	generateKey: {
		__proto__: null,
		'RSASSA-PKCS1-v1_5': rsaKeyGenParameters,
		'RSA-PSS': rsaKeyGenParameters,
		'RSA-OAEP': rsaKeyGenParameters,
		'ECDSA': ecParameters,
		'ECDH': ecParameters,
		'AES-CTR': aesLength,
		'AES-CBC': aesLength,
		'AES-GCM': aesLength,
		'AES-KW': aesLength,
		'AES-OCB': aesLength,
		'HMAC': hmacKeyGenParameters,
		'KMAC128': kmacKeyParameters,
		'KMAC256': kmacKeyParameters
	},
	importKey: {
		__proto__: null,
		'RSASSA-PKCS1-v1_5': rsaImportParameters,
		'RSA-PSS': rsaImportParameters,
		'RSA-OAEP': rsaImportParameters,
		'ECDSA': ecParameters,
		'ECDH': ecParameters,
		'HMAC': hmacImportParameters,
		'KMAC128': kmacKeyParameters,
		'KMAC256': kmacKeyParameters
	},
	deriveBits: {
		__proto__: null,
		'ECDH': ecdhParameters,
		'X25519': ecdhParameters,
		'HKDF': hkdfParameters,
		'PBKDF2': pbkdf2Parameters,
		'Argon2d': argon2Parameters,
		'Argon2i': argon2Parameters,
		'Argon2id': argon2Parameters
	},
	'get key length': {
		__proto__: null,
		'AES-CTR': aesLength,
		'AES-CBC': aesLength,
		'AES-GCM': aesLength,
		'AES-KW': aesLength,
		'AES-OCB': aesLength,
		'HMAC': hmacKeyLength,
		'KMAC128': kmacKeyLength,
		'KMAC256': kmacKeyLength,
		'ChaCha20-Poly1305': chaChaKeyLength,
		'HKDF': kdfKeyLength,
		'PBKDF2': kdfKeyLength,
		'Argon2d': kdfKeyLength,
		'Argon2i': kdfKeyLength,
		'Argon2id': kdfKeyLength
	}
};

// Runs the parameter steps of op for normalized's algorithm and returns
// what they compute (an HMAC key's length, a derived key's length), or
// undefined.
function runParameterSteps(op, normalized, length) {
	var steps = parameterSteps[op][normalized.name];
	return steps === undefined ? undefined : steps(normalized, length);
}

// The get key length operation of a derived key's algorithm, whose steps all
// read only the parameters: null for HKDF, PBKDF2 and Argon2.
function keyLength(normalized) {
	return runParameterSteps('get key length', normalized, null);
}

// The steps of an algorithm's import key operation that come before it reads
// the key data: the checks of the format and the usages, in its order.
function checkImport(name, format, data, extractable, usages) {
	var formats = importFormats[name];
	if (name === 'HKDF' || name === 'PBKDF2' || name === 'Argon2d' || name === 'Argon2i' || name === 'Argon2id') {
		if (formats.indexOf(format) < 0) {
			throw domException('NotSupportedError', name + ' keys cannot be imported from ' + format);
		}
		checkUsages(usages, secretUsages[name], name);
		if (extractable) throw domException('SyntaxError', name + ' keys cannot be extractable');
		return;
	}
	if (secretUsages[name]) {
		checkUsages(usages, secretUsages[name], name);
		if (formats.indexOf(format) < 0) {
			throw domException('NotSupportedError', name + ' keys cannot be imported from ' + format);
		}
		return;
	}
	if (formats.indexOf(format) < 0) {
		throw domException('NotSupportedError', name + ' keys cannot be imported from ' + format);
	}
	var isPrivate = format === 'pkcs8' || format === 'raw-seed' || format === 'raw-private' ||
		(format === 'jwk' && (data.d !== undefined || data.priv !== undefined));
	checkUsages(usages, isPrivate ? privateUsages[name] : publicUsages[name], name);
}

// The algorithm of an imported key, from the parameters and what Go read
// from the key.
function importedAlgorithm(normalized, result) {
	var algorithm = { name: normalized.name };
	if (result.modulusLength !== undefined) {
		algorithm.modulusLength = result.modulusLength;
		algorithm.publicExponent = new Uint8Array(result.publicExponent);
	}
	if (normalized.hash !== undefined) algorithm.hash = { name: normalized.hash.name };
	if (normalized.namedCurve !== undefined) algorithm.namedCurve = normalized.namedCurve;
	if (result.length !== undefined) algorithm.length = result.length;
	return algorithm;
}

// The import key operation of the algorithm, and the steps of importKey()
// that follow it.
function importKey(format, data, normalized, extractable, usages) {
	var name = normalized.name;
	runParameterSteps('importKey', normalized, null);
	checkImport(name, format, data, extractable, usages);
	var hash = normalized.hash !== undefined ? normalized.hash.name : '';
	var length = normalized.length === undefined ? -1 : normalized.length;
	var result = go.importKey(format, data, name, hash, normalized.namedCurve || '', length, extractable,
		usages.join(','));
	if ((result.type === 'secret' || result.type === 'private') && usages.length === 0) {
		throw domException('SyntaxError', 'A ' + result.type + ' key must have at least one usage');
	}
	return createKey(result.type, extractable, importedAlgorithm(normalized, result),
		usageIntersection(usages, keyUsageValues), result.key);
}

// The export key operation of the key's algorithm.
function exportKey(format, slots) {
	var algorithm = slots.algorithm;
	var formats = exportFormats[algorithm.name];
	var type = formats[format];
	if (type === undefined) {
		throw domException('NotSupportedError', algorithm.name + ' keys cannot be exported to ' + format);
	}
	if (type !== null && type !== slots.type) {
		throw domException('InvalidAccessError', 'A ' + slots.type + ' key cannot be exported to ' + format);
	}
	var hash = algorithm.hash !== undefined ? algorithm.hash.name : '';
	return go.exportKey(format, slots.type, slots.material, algorithm.name, hash, algorithm.namedCurve || '',
		slots.usages.join(','));
}

// The checks of exportKey() and wrapKey() before the export key operation.
function checkExportable(slots) {
	if (exportFormats[slots.algorithm.name] === undefined) {
		throw domException('NotSupportedError', slots.algorithm.name + ' keys cannot be exported');
	}
	if (!slots.extractable) throw domException('InvalidAccessError', 'The key is not extractable');
}

// --- SubtleCrypto ---

var subtleToken = {};
var isSubtleCrypto;

// https://w3c.github.io/webcrypto/#subtlecrypto-interface
class SubtleCrypto {
	#brand;

	constructor(token) {
		if (token !== subtleToken) throw new TypeError('Illegal constructor');
		this.#brand = true;
	}

	static {
		isSubtleCrypto = function(value) {
			return isObject(value) && #brand in value;
		};
	}
}

// Defines a method of SubtleCrypto: it returns a promise of what steps
// return, and rejects it with what they throw, the errors of the argument
// conversions included.
function subtleMethod(name, length, steps) {
	var method = {
		[name]: function() {
			try {
				if (!isSubtleCrypto(this)) throw typeError('Illegal invocation');
				requireArguments(arguments.length, length, name);
				return Promise.resolve(steps.apply(undefined, arguments));
			} catch (e) {
				return Promise.reject(e);
			}
		}
	}[name];
	setLength(method, length);
	defineMethod(SubtleCrypto.prototype, name, method);
}

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-encrypt
subtleMethod('encrypt', 3, function(algorithm, key, data) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(key, 'key');
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('encrypt', algorithm);
	var bytes = copyBytes(data);
	var slots = checkKeyFor(key, normalized, 'encrypt');
	return arrayBuffer(cipher(normalized, slots, bytes, true));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-decrypt
subtleMethod('decrypt', 3, function(algorithm, key, data) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(key, 'key');
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('decrypt', algorithm);
	var bytes = copyBytes(data);
	var slots = checkKeyFor(key, normalized, 'decrypt');
	return arrayBuffer(cipher(normalized, slots, bytes, false));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-sign
subtleMethod('sign', 3, function(algorithm, key, data) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(key, 'key');
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('sign', algorithm);
	var bytes = copyBytes(data);
	var slots = checkKeyFor(key, normalized, 'sign');
	runParameterSteps('sign', normalized, null);
	if (normalized.name !== 'HMAC' && normalized.name !== 'KMAC128' && normalized.name !== 'KMAC256') checkKeyType(slots, 'private');
	return arrayBuffer(go.sign(normalized.name, slots.type, slots.material, bytes, signatureHash(normalized, slots),
		normalized.saltLength || 0, normalized.customization || emptyBytes, normalized.context || emptyBytes,
		normalized.outputLength || 0));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-verify
subtleMethod('verify', 4, function(algorithm, key, signature, data) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(key, 'key');
	bufferSource(signature, 'signature');
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('verify', algorithm);
	var signatureBytes = copyBytes(signature);
	var bytes = copyBytes(data);
	var slots = checkKeyFor(key, normalized, 'verify');
	runParameterSteps('verify', normalized, null);
	if (normalized.name !== 'HMAC' && normalized.name !== 'KMAC128' && normalized.name !== 'KMAC256') checkKeyType(slots, 'public');
	return !!go.verify(normalized.name, slots.type, slots.material, signatureBytes, bytes,
		signatureHash(normalized, slots), normalized.saltLength || 0, normalized.customization || emptyBytes,
		normalized.context || emptyBytes, normalized.outputLength || 0);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-digest
subtleMethod('digest', 2, function(algorithm, data) {
	algorithm = algorithmIdentifier(algorithm);
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('digest', algorithm);
	var bytes = copyBytes(data);
	runParameterSteps('digest', normalized, null);
	return arrayBuffer(go.digest(normalized.name, bytes, normalized.functionName || emptyBytes,
		normalized.customization || emptyBytes, normalized.outputLength || 0,
		normalized.domainSeparation === undefined ? 0x1f : normalized.domainSeparation));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-generateKey
subtleMethod('generateKey', 3, function(algorithm, extractable, usages) {
	algorithm = algorithmIdentifier(algorithm);
	extractable = !!extractable;
	usages = keyUsages(usages);
	var normalized = normalizeAlgorithm('generateKey', algorithm);
	var name = normalized.name;
	var allowed = secretUsages[name] || publicUsages[name].concat(privateUsages[name]);
	checkUsages(usages, allowed, name);
	// The parameter steps give AES and HMAC keys their lengths.
	var length = runParameterSteps('generateKey', normalized, null);
	if (length === undefined) length = normalized.length === undefined ? -1 : normalized.length;
	var hash = normalized.hash !== undefined ? normalized.hash.name : '';
	var result = go.generateKey(name, length, normalized.modulusLength || 0, normalized.publicExponent || emptyBytes,
		hash, normalized.namedCurve || '');
	var keyAlgorithm = { name: name };
	if (normalized.modulusLength !== undefined) {
		keyAlgorithm.modulusLength = normalized.modulusLength;
		keyAlgorithm.publicExponent = copyBytes(normalized.publicExponent);
	}
	if (normalized.hash !== undefined) keyAlgorithm.hash = { name: hash };
	if (normalized.namedCurve !== undefined) keyAlgorithm.namedCurve = normalized.namedCurve;
	if (result.length !== undefined) keyAlgorithm.length = result.length;
	if (result.key !== undefined) {
		var key = createKey('secret', extractable, keyAlgorithm, usageIntersection(usages, allowed), result.key);
		if (usages.length === 0) throw domException('SyntaxError', 'A secret key must have at least one usage');
		return key;
	}
	var privateKey = createKey('private', extractable, keyAlgorithm, usageIntersection(usages, privateUsages[name]),
		result.privateKey);
	var publicKey = createKey('public', true, keyAlgorithm, usageIntersection(usages, publicUsages[name]),
		result.publicKey);
	if (keySlots(privateKey).usages.length === 0) {
		throw domException('SyntaxError', 'A private key must have at least one usage');
	}
	// CryptoKeyPair converted to an ECMAScript object: members in
	// lexicographic order.
	return { privateKey: privateKey, publicKey: publicKey };
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-deriveKey
subtleMethod('deriveKey', 5, function(algorithm, baseKey, derivedKeyType, extractable, usages) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(baseKey, 'baseKey');
	derivedKeyType = algorithmIdentifier(derivedKeyType);
	extractable = !!extractable;
	usages = keyUsages(usages);
	var normalized = normalizeAlgorithm('deriveBits', algorithm);
	var importAlgorithm = normalizeAlgorithm('importKey', derivedKeyType);
	var lengthAlgorithm = normalizeAlgorithm('get key length', derivedKeyType);
	var slots = checkKeyFor(baseKey, normalized, 'deriveKey');
	var secret = deriveBits(normalized, slots, keyLength(lengthAlgorithm));
	return importKey('raw-secret', secret, importAlgorithm, extractable, usages);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-deriveBits
subtleMethod('deriveBits', 2, function(algorithm, baseKey, length) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(baseKey, 'baseKey');
	length = length === undefined || length === null ? null : enforceRange(length, 4294967295, 'length');
	var normalized = normalizeAlgorithm('deriveBits', algorithm);
	var slots = checkKeyFor(baseKey, normalized, 'deriveBits');
	return arrayBuffer(deriveBits(normalized, slots, length));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-importKey
subtleMethod('importKey', 5, function(format, data, algorithm, extractable, usages) {
	format = keyFormat(format);
	data = keyData(data);
	algorithm = algorithmIdentifier(algorithm);
	extractable = !!extractable;
	usages = keyUsages(usages);
	var normalized = normalizeAlgorithm('importKey', algorithm);
	if (format === 'jwk') {
		if (!data.isJWK) throw typeError('keyData is not a JsonWebKey');
		data = data.value;
	} else {
		if (data.isJWK) throw typeError('keyData is not a BufferSource');
		data = copyBytes(data.value);
	}
	return importKey(format, data, normalized, extractable, usages);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-exportKey
subtleMethod('exportKey', 2, function(format, key) {
	format = keyFormat(format);
	cryptoKey(key, 'key');
	var slots = keySlots(key);
	checkExportable(slots);
	var exported = exportKey(format, slots);
	return format === 'jwk' ? jsonWebKeyObject(exported) : arrayBuffer(exported);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-wrapKey
subtleMethod('wrapKey', 4, function(format, key, wrappingKey, wrapAlgorithm) {
	format = keyFormat(format);
	cryptoKey(key, 'key');
	cryptoKey(wrappingKey, 'wrappingKey');
	wrapAlgorithm = algorithmIdentifier(wrapAlgorithm);
	var normalized;
	try {
		normalized = normalizeAlgorithm('wrapKey', wrapAlgorithm);
	} catch (notWrapKey) {
		normalized = normalizeAlgorithm('encrypt', wrapAlgorithm);
	}
	var wrapping = checkKeyFor(wrappingKey, normalized, 'wrapKey');
	var slots = keySlots(key);
	checkExportable(slots);
	var exported = exportKey(format, slots);
	var bytes = format === 'jwk' ? utf8Encoder.encode(jsonWebKeyText(exported)) : exported;
	return arrayBuffer(cipher(normalized, wrapping, bytes, true));
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-unwrapKey
subtleMethod('unwrapKey', 7, function(format, wrappedKey, unwrappingKey, unwrapAlgorithm, unwrappedKeyAlgorithm,
	extractable, usages) {
	format = keyFormat(format);
	bufferSource(wrappedKey, 'wrappedKey');
	cryptoKey(unwrappingKey, 'unwrappingKey');
	unwrapAlgorithm = algorithmIdentifier(unwrapAlgorithm);
	unwrappedKeyAlgorithm = algorithmIdentifier(unwrappedKeyAlgorithm);
	extractable = !!extractable;
	usages = keyUsages(usages);
	var normalized;
	try {
		normalized = normalizeAlgorithm('unwrapKey', unwrapAlgorithm);
	} catch (notUnwrapKey) {
		normalized = normalizeAlgorithm('decrypt', unwrapAlgorithm);
	}
	var normalizedKeyAlgorithm = normalizeAlgorithm('importKey', unwrappedKeyAlgorithm);
	var wrapped = copyBytes(wrappedKey);
	var unwrapping = checkKeyFor(unwrappingKey, normalized, 'unwrapKey');
	var bytes = cipher(normalized, unwrapping, wrapped, false);
	var data = format === 'jwk' ? parseJWK(bytes) : bytes;
	return importKey(format, data, normalizedKeyAlgorithm, extractable, usages);
});

// https://wicg.github.io/webcrypto-modern-algos/#SubtleCrypto-method-encapsulateBits
subtleMethod('encapsulateBits', 2, function(algorithm, encapsulationKey) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(encapsulationKey, 'encapsulationKey');
	var normalized = normalizeAlgorithm('encapsulate', algorithm);
	var slots = checkKeyFor(encapsulationKey, normalized, 'encapsulateBits');
	checkKeyType(slots, 'public');
	var result = go.encapsulate(normalized.name, slots.type, slots.material);
	return { sharedKey: arrayBuffer(result[0]), ciphertext: arrayBuffer(result[1]) };
});

// https://wicg.github.io/webcrypto-modern-algos/#SubtleCrypto-method-decapsulateBits
subtleMethod('decapsulateBits', 3, function(algorithm, decapsulationKey, ciphertext) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(decapsulationKey, 'decapsulationKey');
	bufferSource(ciphertext, 'ciphertext');
	var normalized = normalizeAlgorithm('decapsulate', algorithm);
	var bytes = copyBytes(ciphertext);
	var slots = checkKeyFor(decapsulationKey, normalized, 'decapsulateBits');
	checkKeyType(slots, 'private');
	return arrayBuffer(go.decapsulate(normalized.name, slots.type, slots.material, bytes));
});

subtleMethod('encapsulateKey', 5, function(algorithm, encapsulationKey, sharedKeyAlgorithm, extractable, usageValues) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(encapsulationKey, 'encapsulationKey');
	sharedKeyAlgorithm = algorithmIdentifier(sharedKeyAlgorithm);
	extractable = !!extractable;
	usageValues = keyUsages(usageValues);
	var normalized = normalizeAlgorithm('encapsulate', algorithm);
	var shared = normalizeAlgorithm('importKey', sharedKeyAlgorithm);
	var slots = checkKeyFor(encapsulationKey, normalized, 'encapsulateKey');
	checkKeyType(slots, 'public');
	var result = go.encapsulate(normalized.name, slots.type, slots.material);
	return { sharedKey: importKey('raw-secret', result[0], shared, extractable, usageValues), ciphertext: arrayBuffer(result[1]) };
});

subtleMethod('decapsulateKey', 6, function(algorithm, decapsulationKey, ciphertext, sharedKeyAlgorithm, extractable, usageValues) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(decapsulationKey, 'decapsulationKey');
	bufferSource(ciphertext, 'ciphertext');
	sharedKeyAlgorithm = algorithmIdentifier(sharedKeyAlgorithm);
	extractable = !!extractable;
	usageValues = keyUsages(usageValues);
	var normalized = normalizeAlgorithm('decapsulate', algorithm);
	var shared = normalizeAlgorithm('importKey', sharedKeyAlgorithm);
	var bytes = copyBytes(ciphertext);
	var slots = checkKeyFor(decapsulationKey, normalized, 'decapsulateKey');
	checkKeyType(slots, 'private');
	var secret = go.decapsulate(normalized.name, slots.type, slots.material, bytes);
	return importKey('raw-secret', secret, shared, extractable, usageValues);
});

subtleMethod('getPublicKey', 2, function(key, usageValues) {
	cryptoKey(key, 'key');
	usageValues = keyUsages(usageValues);
	var slots = keySlots(key);
	if (slots.type !== 'private') {
		if (slots.type === 'public') throw domException('InvalidAccessError', 'The key is not a private key');
		throw domException('NotSupportedError', slots.algorithm.name + ' keys do not have public keys');
	}
	var allowed = publicUsages[slots.algorithm.name];
	if (allowed === undefined) throw domException('NotSupportedError', slots.algorithm.name + ' keys do not have public keys');
	checkUsages(usageValues, allowed, slots.algorithm.name);
	return createKey('public', true, slots.algorithm, usageIntersection(usageValues, allowed),
		go.publicMaterial(slots.algorithm.name, slots.material));
});

// --- SubtleCrypto.supports() ---

var hasOwnProperty = Object.prototype.hasOwnProperty;

var supportsOperations = ['encrypt', 'decrypt', 'sign', 'verify', 'digest', 'generateKey', 'deriveKey', 'deriveBits',
	'importKey', 'exportKey', 'wrapKey', 'unwrapKey', 'encapsulateKey', 'encapsulateBits', 'decapsulateKey',
	'decapsulateBits', 'getPublicKey'];

// The algorithm normalized, or null where normalizing throws.
function tryNormalizeAlgorithm(op, alg) {
	try {
		return normalizeAlgorithm(op, alg);
	} catch (e) {
		return null;
	}
}

// https://wicg.github.io/webcrypto-modern-algos/#dfn-determine-support-from-operation-steps
function determineSupport(op, normalized, length) {
	try {
		runParameterSteps(op, normalized, length);
	} catch (e) {
		return false;
	}
	return true;
}

// https://wicg.github.io/webcrypto-modern-algos/#dfn-check-support-for-an-algorithm
function checkSupport(op, alg, length) {
	if (op === 'encapsulateKey' || op === 'encapsulateBits') op = 'encapsulate';
	if (op === 'decapsulateKey' || op === 'decapsulateBits') op = 'decapsulate';
	var normalized;
	if (op === 'getPublicKey') {
		// The algorithms that derive a public key from a private one are
		// those whose keys come in pairs.
		normalized = tryNormalizeAlgorithm('exportKey', alg);
		return normalized !== null && call(hasOwnProperty, publicUsages, normalized.name);
	}
	normalized = tryNormalizeAlgorithm(op, alg);
	if (normalized === null) {
		if (op === 'wrapKey') return checkSupport('encrypt', alg, length);
		if (op === 'unwrapKey') return checkSupport('decrypt', alg, length);
		return false;
	}
	return determineSupport(op, normalized, length);
}

// Whether importing bits bits of key data in the "raw-secret" format can
// succeed. The algorithms that take that format check only the length of
// the data, so zero bytes of that length stand for all data of that length.
function rawSecretImportPossible(normalized, bits) {
	var name = normalized.name;
	if (importFormats[name].indexOf('raw-secret') < 0) return false;
	try {
		go.importKey('raw-secret', new Uint8Array(bits / 8), name, normalized.hash !== undefined ? normalized.hash.name : '',
			normalized.namedCurve || '', normalized.length === undefined ? -1 : normalized.length, false, '');
	} catch (e) {
		return false;
	}
	return true;
}

// The get shared key length operation: ML-KEM's and the hybrid KEMs' shared
// keys are all 256 bits.
function sharedKeyLength() {
	return 256;
}

// https://wicg.github.io/webcrypto-modern-algos/#SubtleCrypto-method-supports
function supportsWithLength(operation, algorithm, length) {
	if (supportsOperations.indexOf(operation) < 0) return false;
	return checkSupport(operation, algorithm, length);
}

function supportsWithAdditionalAlgorithm(operation, algorithm, additionalAlgorithm) {
	if (supportsOperations.indexOf(operation) < 0) return false;
	if (operation === 'deriveKey' || operation === 'unwrapKey') {
		if (!checkSupport('importKey', additionalAlgorithm, null)) return false;
	} else if (operation === 'wrapKey') {
		if (!checkSupport('exportKey', additionalAlgorithm, null)) return false;
	}
	if (operation === 'encapsulateKey' || operation === 'decapsulateKey') {
		var normalized = tryNormalizeAlgorithm('get shared key length', algorithm);
		if (normalized === null) return false;
		var bits = sharedKeyLength(normalized);
		var normalizedAdditional = tryNormalizeAlgorithm('importKey', additionalAlgorithm);
		if (normalizedAdditional === null) return false;
		if (!determineSupport('importKey', normalizedAdditional, null)) return false;
		if (!rawSecretImportPossible(normalizedAdditional, bits)) return false;
	}
	var length = null;
	if (operation === 'deriveKey') {
		if (!checkSupport('get key length', additionalAlgorithm, null)) return false;
		// Normalized again, as the draft has it. Getters that answer
		// differently the second time can still make it throw.
		var lengthAlgorithm = tryNormalizeAlgorithm('get key length', additionalAlgorithm);
		if (lengthAlgorithm === null || !determineSupport('get key length', lengthAlgorithm, null)) return false;
		length = keyLength(lengthAlgorithm);
		operation = 'deriveBits';
	}
	return checkSupport(operation, algorithm, length);
}

defineMethod(SubtleCrypto, 'supports', {
	supports(operation, algorithm) {
		var count = arguments.length;
		requireArguments(count, 2, 'supports');
		operation = webIDLString(operation);
		algorithm = algorithmIdentifier(algorithm);
		var last = arguments[2];
		// WebIDL's overload resolution at the third argument: undefined,
		// null and numbers are a length, anything else an additional
		// algorithm.
		if (count < 3 || last === undefined || last === null || typeof last === 'number') {
			var length = last === undefined || last === null ? null : enforceRange(last, 4294967295, 'length');
			return supportsWithLength(operation, algorithm, length);
		}
		return supportsWithAdditionalAlgorithm(operation, algorithm, algorithmIdentifier(last));
	}
}.supports);

// --- Crypto ---

var cryptoToken = {};
var integerArrays = [
	'Int8Array', 'Uint8Array', 'Uint8ClampedArray', 'Int16Array', 'Uint16Array', 'Int32Array', 'Uint32Array',
	'BigInt64Array', 'BigUint64Array'
];

// https://w3c.github.io/webcrypto/#crypto-interface
class Crypto {
	#subtle;

	constructor(token) {
		if (token !== cryptoToken) throw new TypeError('Illegal constructor');
		this.#subtle = new SubtleCrypto(subtleToken);
	}

	get subtle() {
		return this.#subtle;
	}

	// https://w3c.github.io/webcrypto/#Crypto-method-getRandomValues
	getRandomValues(array) {
		this.#subtle;
		requireArguments(arguments.length, 1, 'getRandomValues');
		if (!ArrayBuffer.isView(array) || !isPlainArrayBuffer(viewedBuffer(array))) {
			throw typeError('The argument is not an ArrayBufferView');
		}
		if (integerArrays.indexOf(call(typedArrayName, array)) < 0) {
			throw domException('TypeMismatchError', 'The argument is not an integer typed array');
		}
		var byteLength = call(typedArrayByteLength, array);
		if (byteLength > 65536) {
			throw new QuotaExceededError('The byte length of the array (' + byteLength + ') exceeds 65536');
		}
		if (byteLength > 0) {
			var bytes = new Uint8Array(call(typedArrayBuffer, array), call(typedArrayByteOffset, array), byteLength);
			bytes.set(go.randomFill(byteLength));
		}
		return array;
	}

	// https://w3c.github.io/webcrypto/#Crypto-method-randomUUID
	randomUUID() {
		this.#subtle;
		var bytes = go.randomFill(16);
		bytes[6] = (bytes[6] & 0x0f) | 0x40;
		bytes[8] = (bytes[8] & 0x3f) | 0x80;
		var hex = [];
		for (var i = 0; i < 16; i++) hex.push((bytes[i] + 0x100).toString(16).slice(1));
		return hex.slice(0, 4).join('') + '-' + hex.slice(4, 6).join('') + '-' + hex.slice(6, 8).join('') + '-' +
			hex.slice(8, 10).join('') + '-' + hex.slice(10, 16).join('');
	}
}

// WebIDL makes interface members enumerable and gives operations the number
// of their required arguments as length.
function finishInterface(C, name, methods, attributes) {
	Object.defineProperty(C, 'length', { value: 0, configurable: true });
	defineToStringTag(C.prototype, name);
	methods.forEach(function(entry) {
		var method = C.prototype[entry[0]];
		setLength(method, entry[1]);
		defineMethod(C.prototype, entry[0], method);
	});
	attributes.forEach(function(attribute) {
		var descriptor = Object.getOwnPropertyDescriptor(C.prototype, attribute);
		defineAccessor(C.prototype, attribute, descriptor.get, descriptor.set);
	});
}

finishInterface(CryptoKey, 'CryptoKey', [], ['type', 'extractable', 'algorithm', 'usages']);
finishInterface(SubtleCrypto, 'SubtleCrypto', [], []);
finishInterface(Crypto, 'Crypto', [['getRandomValues', 1], ['randomUUID', 0]], ['subtle']);
defineGlobal('CryptoKey', CryptoKey);
defineGlobal('SubtleCrypto', SubtleCrypto);
defineGlobal('Crypto', Crypto);

// The crypto attribute of the global scope. Assigning to it replaces it, as
// in Node.js, where scripts install a crypto of their own.
var cryptoInstance = new Crypto(cryptoToken);
defineAccessor(globalThis, 'crypto', function() {
	if (this !== undefined && this !== null && this !== globalThis) throw typeError('Illegal invocation');
	return cryptoInstance;
}, function(value) {
	Object.defineProperty(globalThis, 'crypto', { value: value, writable: true, enumerable: true, configurable: true });
});
})();
`
}

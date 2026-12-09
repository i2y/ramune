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

var keyUsageValues = ['encrypt', 'decrypt', 'sign', 'verify', 'deriveKey', 'deriveBits', 'wrapKey', 'unwrapKey'];

function keyUsage(value) {
	var usage = webIDLString(value);
	if (keyUsageValues.indexOf(usage) < 0) throw typeError("'" + usage + "' is not a valid KeyUsage");
	return usage;
}

function keyUsages(value) {
	return sequence(value, 'keyUsages', keyUsage);
}

var keyFormatValues = ['raw', 'spki', 'pkcs8', 'jwk'];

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
	['y', 'string']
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
var aesCipher = { 'AES-CTR': 'AesCtrParams', 'AES-CBC': 'AesCbcParams', 'AES-GCM': 'AesGcmParams' };
var cipherAlgorithms = {
	'RSA-OAEP': 'RsaOaepParams',
	'AES-CTR': aesCipher['AES-CTR'],
	'AES-CBC': aesCipher['AES-CBC'],
	'AES-GCM': aesCipher['AES-GCM']
};
var signatureAlgorithms = {
	'RSASSA-PKCS1-v1_5': 'Algorithm',
	'RSA-PSS': 'RsaPssParams',
	'ECDSA': 'EcdsaParams',
	'HMAC': 'Algorithm',
	'Ed25519': 'Algorithm'
};
var supportedAlgorithms = {
	encrypt: cipherAlgorithms,
	decrypt: cipherAlgorithms,
	sign: signatureAlgorithms,
	verify: signatureAlgorithms,
	digest: { 'SHA-1': 'Algorithm', 'SHA-256': 'Algorithm', 'SHA-384': 'Algorithm', 'SHA-512': 'Algorithm' },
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
		'X25519': 'Algorithm'
	},
	deriveBits: {
		'ECDH': 'EcdhKeyDeriveParams',
		'X25519': 'EcdhKeyDeriveParams',
		'HKDF': 'HkdfParams',
		'PBKDF2': 'Pbkdf2Params'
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
		'PBKDF2': 'Algorithm'
	},
	'get key length': {
		'AES-CTR': 'AesDerivedKeyParams',
		'AES-CBC': 'AesDerivedKeyParams',
		'AES-GCM': 'AesDerivedKeyParams',
		'AES-KW': 'AesDerivedKeyParams',
		'HMAC': 'HmacImportParams',
		'HKDF': 'Algorithm',
		'PBKDF2': 'Algorithm'
	},
	wrapKey: { 'AES-KW': 'Algorithm' },
	unwrapKey: { 'AES-KW': 'Algorithm' }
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
	'PBKDF2': ['deriveKey', 'deriveBits']
};
var publicUsages = {
	'RSASSA-PKCS1-v1_5': ['verify'],
	'RSA-PSS': ['verify'],
	'RSA-OAEP': ['encrypt', 'wrapKey'],
	'ECDSA': ['verify'],
	'ECDH': [],
	'Ed25519': ['verify'],
	'X25519': []
};
var privateUsages = {
	'RSASSA-PKCS1-v1_5': ['sign'],
	'RSA-PSS': ['sign'],
	'RSA-OAEP': ['decrypt', 'unwrapKey'],
	'ECDSA': ['sign'],
	'ECDH': ['deriveKey', 'deriveBits'],
	'Ed25519': ['sign'],
	'X25519': ['deriveKey', 'deriveBits']
};

// The formats each algorithm imports keys from.
var rsaFormats = ['spki', 'pkcs8', 'jwk'];
var curveFormats = ['spki', 'pkcs8', 'jwk', 'raw'];
var importFormats = {
	'AES-CTR': ['raw', 'jwk'],
	'AES-CBC': ['raw', 'jwk'],
	'AES-GCM': ['raw', 'jwk'],
	'AES-KW': ['raw', 'jwk'],
	'HMAC': ['raw', 'jwk'],
	'HKDF': ['raw'],
	'PBKDF2': ['raw'],
	'RSASSA-PKCS1-v1_5': rsaFormats,
	'RSA-PSS': rsaFormats,
	'RSA-OAEP': rsaFormats,
	'ECDSA': curveFormats,
	'ECDH': curveFormats,
	'Ed25519': curveFormats,
	'X25519': curveFormats
};

// The formats each algorithm exports keys to, with the type of key a format
// holds (null: any).
var secretExport = { raw: 'secret', jwk: 'secret' };
var rsaExport = { spki: 'public', pkcs8: 'private', jwk: null };
var curveExport = { spki: 'public', pkcs8: 'private', jwk: null, raw: 'public' };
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
	'X25519': curveExport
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
	var publicMaterial = null;
	if (name === 'ECDH' || name === 'X25519') {
		checkKeyType(slots, 'private');
		var publicKey = keySlots(normalized['public']);
		checkKeyType(publicKey, 'public');
		if (publicKey.algorithm.name !== slots.algorithm.name) {
			throw domException('InvalidAccessError', 'The public key is not a ' + name + ' key');
		}
		if (name === 'ECDH' && publicKey.algorithm.namedCurve !== slots.algorithm.namedCurve) {
			throw domException('InvalidAccessError', 'The public key is on a different curve');
		}
		publicMaterial = publicKey.material;
	} else if (length === null || length % 8 !== 0) {
		throw domException('OperationError', 'The length must be a multiple of 8');
	}
	var hash = normalized.hash !== undefined ? normalized.hash.name : '';
	return go.deriveBits(name, slots.type, slots.material, length === null ? -1 : length, hash,
		normalized.salt || emptyBytes, normalized.info || emptyBytes, normalized.iterations || 0, publicMaterial);
}

// The get key length operation of a derived key's algorithm: null for HKDF
// and PBKDF2, whose keys take what the derivation gives.
function keyLength(normalized) {
	switch (normalized.name) {
	case 'AES-CTR':
	case 'AES-CBC':
	case 'AES-GCM':
	case 'AES-KW':
		if (normalized.length !== 128 && normalized.length !== 192 && normalized.length !== 256) {
			throw domException('OperationError', 'The AES key length must be 128, 192 or 256');
		}
		return normalized.length;
	case 'HMAC':
		if (normalized.length === undefined) {
			var hash = normalized.hash.name;
			if (hash === 'SHA-1' || hash === 'SHA-256') return 512;
			if (hash === 'SHA-384' || hash === 'SHA-512') return 1024;
			throw domException('NotSupportedError', 'The hash ' + hash + ' has no block size');
		}
		if (normalized.length === 0) throw typeError('The HMAC key length must not be zero');
		return normalized.length;
	}
	return null;
}

// The steps of an algorithm's import key operation that come before it reads
// the key data: the checks of the format and the usages, in its order.
function checkImport(name, format, data, extractable, usages) {
	var formats = importFormats[name];
	if (name === 'HKDF' || name === 'PBKDF2') {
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
	var isPrivate = format === 'pkcs8' || (format === 'jwk' && data.d !== undefined);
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
	if (normalized.name !== 'HMAC') checkKeyType(slots, 'private');
	return arrayBuffer(go.sign(normalized.name, slots.type, slots.material, bytes, signatureHash(normalized, slots),
		normalized.saltLength || 0));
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
	if (normalized.name !== 'HMAC') checkKeyType(slots, 'public');
	return !!go.verify(normalized.name, slots.type, slots.material, signatureBytes, bytes,
		signatureHash(normalized, slots), normalized.saltLength || 0);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-digest
subtleMethod('digest', 2, function(algorithm, data) {
	algorithm = algorithmIdentifier(algorithm);
	bufferSource(data, 'data');
	var normalized = normalizeAlgorithm('digest', algorithm);
	return arrayBuffer(go.digest(normalized.name, copyBytes(data)));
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
	var length = normalized.length === undefined ? -1 : normalized.length;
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
	return importKey('raw', secret, importAlgorithm, extractable, usages);
});

// https://w3c.github.io/webcrypto/#SubtleCrypto-method-deriveBits
subtleMethod('deriveBits', 2, function(algorithm, baseKey, length) {
	algorithm = algorithmIdentifier(algorithm);
	cryptoKey(baseKey, 'baseKey');
	length = length === undefined || length === null ? null : unsignedLong(length);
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

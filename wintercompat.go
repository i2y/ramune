package ramune

// WithWinterTC installs the WinterTC Minimum Common Web API (ECMA-429): its
// interfaces and global functions, fetch() and the Web Cryptography API
// included, without the Node.js compatibility layer, which installs all of
// them too. WebAssembly, which every Runtime has, is JavaScriptCore's own on
// the JSC backend and runs on wazero's interpreter on Ekuma. fetch() reaches
// only the hosts the Runtime's Permissions allow.
func WithWinterTC() Option {
	return func(c *config) { c.winterTC = true }
}

// installWinterTC registers the WinterTC gap APIs.
// Must be called with rt.mu held, after installWebStreams and installNodeCompat
// (requires TransformStream and Event).
func (r *Runtime) installWinterTC() error {
	if err := r.installCompressionStreams(); err != nil {
		return err
	}
	// The encoding streams build on TransformStream, which the caller installs first.
	if err := r.installWebEncodingStreams(); err != nil {
		return err
	}
	if err := r.execLocked(winterTCJSSource()); err != nil {
		return err
	}
	return r.installGlobalScope()
}

func winterTCJSSource() string {
	return `
(function() {
	// --- atob / btoa ---
	// https://html.spec.whatwg.org/multipage/webappapis.html#atob
	// Node's atob and btoa globals are its buffer module's functions, and the
	// buffer module here exports these globals (nodelib/buffer.js). So they
	// behave as Node's: its errors, and the error classes of the simdutf
	// forgiving-base64 decoder Node uses. They read only what they captured
	// here, before user code could replace it.
	(function installBase64() {
		if (typeof globalThis.atob !== 'undefined' && typeof globalThis.btoa !== 'undefined') return;
		var ramuneUtil = globalThis.__ramuneUtil;
		var DOMExceptionCtor = globalThis.DOMException;
		var Uint8ArrayCtor = Uint8Array;
		var call = Function.prototype.call;
		var uncurry = call.bind.bind(call);
		var stringCharCodeAt = String.prototype.charCodeAt;
		var charCodeAtUncurried = uncurry(stringCharCodeAt);
		var stringPrototype = String.prototype;
		var getOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
		var defineProperty = Object.defineProperty;
		var mathFloor = Math.floor;
		var fromCharCodeApply = Function.prototype.apply.bind(String.fromCharCode, null);
		var fromBase64 = typeof Uint8Array.fromBase64 === 'function' ? Uint8Array.fromBase64 : undefined;
		var toBase64 = typeof Uint8Array.prototype.toBase64 === 'function' ? uncurry(Uint8Array.prototype.toBase64) : undefined;
		var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
		var lengthGetter = getOwnPropertyDescriptor(typedArrayPrototype, 'length').get;
		var lengthOf = uncurry(lengthGetter);
		var bufferOf = uncurry(getOwnPropertyDescriptor(typedArrayPrototype, 'buffer').get);
		var byteOffsetOf = uncurry(getOwnPropertyDescriptor(typedArrayPrototype, 'byteOffset').get);
		var base64Alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
		var base64Values = new Int8Array(128).fill(-1);
		for (var k = 0; k < 64; k++) base64Values[base64Alphabet.charCodeAt(k)] = k;

		// s.charCodeAt(i) calls the intrinsic as long as String.prototype's
		// charCodeAt is still it, at a fraction of the cost of the uncurried
		// call; each conversion checks that once.
		function directCharCodeAt(s, i) { return s.charCodeAt(i); }
		function charCodeAtFunction() {
			var d = getOwnPropertyDescriptor(stringPrototype, 'charCodeAt');
			return d !== undefined && d.value === stringCharCodeAt ? directCharCodeAt : charCodeAtUncurried;
		}
		function missingArgs() {
			return new (ramuneUtil.requireNode('internal/errors').codes.ERR_MISSING_ARGS)('input');
		}
		function invalidCharacter(message) {
			return new DOMExceptionCtor(message, 'InvalidCharacterError');
		}
		// The string of the bytes' values. fromCharCode reads the length of
		// each window, which inherits it from %TypedArray%.prototype unless
		// the window has its own, given when that getter was replaced.
		function latin1(bytes, n) {
			var d = getOwnPropertyDescriptor(typedArrayPrototype, 'length');
			var intact = d !== undefined && d.get === lengthGetter;
			var buffer = bufferOf(bytes);
			var base = byteOffsetOf(bytes);
			var out = '';
			for (var i = 0; i < n; i += 8192) {
				var count = n - i < 8192 ? n - i : 8192;
				var w = new Uint8ArrayCtor(buffer, base + i, count);
				if (!intact) defineProperty(w, 'length', { __proto__: null, value: count });
				out += fromCharCodeApply(w);
			}
			return out;
		}

		globalThis.btoa = function btoa(input) {
			if (arguments.length === 0) throw missingArgs();
			input = ` + "`${input}`" + `;
			var charCodeAt = charCodeAtFunction();
			var n = input.length;
			var bytes = new Uint8ArrayCtor(n);
			for (var i = 0; i < n; i++) {
				var c = charCodeAt(input, i);
				if (c > 0xff) throw invalidCharacter('Invalid character');
				bytes[i] = c;
			}
			if (toBase64 !== undefined) return toBase64(bytes);
			var out = '';
			for (i = 0; i < n; i += 3) {
				var x = (bytes[i] << 16) | (i + 1 < n ? bytes[i + 1] << 8 : 0) | (i + 2 < n ? bytes[i + 2] : 0);
				out += base64Alphabet[(x >> 18) & 63] + base64Alphabet[(x >> 12) & 63];
				out += i + 1 < n ? base64Alphabet[(x >> 6) & 63] : '=';
				out += i + 2 < n ? base64Alphabet[x & 63] : '=';
			}
			return out;
		};

		// The forgiving-base64 decode of input into bytes, which returns the
		// number of bytes or a negative number: -1 when one digit is left over
		// (after ASCII whitespace is removed and one or two final "=" are set
		// aside), -2 for an invalid character or "=".
		function decode(input, bytes) {
			var charCodeAt = charCodeAtFunction();
			var digits = 0;
			var pads = 0;
			var bits = 0;
			var value = 0;
			var k = 0;
			for (var i = 0; i < input.length; i++) {
				var c = charCodeAt(input, i);
				if (c === 0x09 || c === 0x0a || c === 0x0c || c === 0x0d || c === 0x20) continue;
				if (c === 0x3d) {
					pads++;
					continue;
				}
				var d = c < 0x80 ? base64Values[c] : -1;
				if (pads > 0 || d < 0) return -2;
				digits++;
				value = (value << 6) | d;
				bits += 6;
				if (bits >= 8) {
					bits -= 8;
					bytes[k++] = (value >> bits) & 0xff;
				}
			}
			if (pads > 2) return -2;
			if (digits % 4 === 1) return -1;
			if (pads > 0 && (digits + pads) % 4 !== 0) return -2;
			return k;
		}

		globalThis.atob = function atob(input) {
			if (arguments.length === 0) throw missingArgs();
			input = ` + "`${input}`" + `;
			// Uint8Array.fromBase64 is the same decoder, without the error
			// classes; it runs first and the loop only for invalid input.
			if (fromBase64 !== undefined) {
				var decoded;
				try {
					decoded = fromBase64(input);
				} catch (e) {
					decoded = undefined;
				}
				if (decoded !== undefined) return latin1(decoded, lengthOf(decoded));
			}
			var bytes = new Uint8ArrayCtor(mathFloor(input.length * 3 / 4) + 3);
			var n = decode(input, bytes);
			if (n === -2) throw invalidCharacter('Invalid character');
			if (n === -1) throw invalidCharacter('The string to be decoded is not correctly encoded.');
			return latin1(bytes, n);
		};
	})();

	// --- WebAssembly.compileStreaming / instantiateStreaming ---
	// https://webassembly.github.io/spec/web-api/#streaming-modules
	// JavaScriptCore's native methods brand-check its own Response objects and
	// Ramune's Response is a JavaScript implementation, so the spec algorithms
	// are used on both backends. They compile and instantiate asynchronously,
	// with the WebAssembly functions of the time they were installed.
	if (typeof WebAssembly !== 'undefined') {
		const compile = WebAssembly.compile;
		const instantiate = WebAssembly.instantiate;
		// https://webassembly.github.io/spec/web-api/#compile-a-potential-webassembly-response
		const compilePotentialWebAssemblyResponse = function(source) {
			return Promise.resolve(source).then(function(response) {
				if (!(response instanceof Response)) throw new TypeError('source must resolve to a Response');
				let mimeType = response.headers.get('content-type');
				if (mimeType === null) throw new TypeError('the response has no MIME type');
				// Only HTTP tab and space are trimmed, and no parameter is
				// allowed, not even an empty one.
				mimeType = mimeType.replace(/^[\t ]+|[\t ]+$/g, '');
				if (mimeType.toLowerCase() !== 'application/wasm') throw new TypeError('the response MIME type is not application/wasm');
				if (response.type === 'opaque' || response.type === 'opaqueredirect' || response.type === 'error') {
					throw new TypeError('the response is not CORS-same-origin');
				}
				if (!response.ok) throw new TypeError('the response status is not ok');
				if (response.bodyUsed || (response.body !== null && response.body.locked)) throw new TypeError('the response body is used or locked');
				return response.arrayBuffer();
			}).then(function(bytes) {
				return compile.call(WebAssembly, bytes);
			});
		};
		const compileStreaming = function compileStreaming(source) {
			return compilePotentialWebAssemblyResponse(source);
		};
		Object.defineProperty(WebAssembly, 'compileStreaming', {
			value: compileStreaming, writable: true, enumerable: true, configurable: true
		});
		// https://webassembly.github.io/spec/web-api/#dom-webassembly-instantiatestreaming
		const instantiateStreaming = function instantiateStreaming(source, importObject) {
			return compilePotentialWebAssemblyResponse(source).then(function(module) {
				return instantiate.call(WebAssembly, module, importObject).then(function(instance) {
					return { module: module, instance: instance };
				});
			});
		};
		Object.defineProperty(instantiateStreaming, 'length', { value: 1, configurable: true });
		Object.defineProperty(WebAssembly, 'instantiateStreaming', {
			value: instantiateStreaming, writable: true, enumerable: true, configurable: true
		});
	}

})();
`
}

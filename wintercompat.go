package ramune

// WithWinterTC installs the WinterTC Minimum Common Web API (ECMA-429): its
// interfaces and global functions, fetch() and the Web Cryptography API
// included, without the Node.js compatibility layer, which installs all of
// them too. WebAssembly is only on the JSC backend. fetch() reaches only the
// hosts the Runtime's Permissions allow.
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
	var base64Alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
	function invalidCharacter(message) {
		return new DOMException(message, 'InvalidCharacterError');
	}
	// The WebIDL conversion to DOMString, which a Symbol fails.
	function domString(value, method) {
		if (typeof value === 'symbol') throw new TypeError("Failed to execute '" + method + "': a Symbol cannot be converted to a string");
		return String(value);
	}
	if (typeof globalThis.btoa === 'undefined') {
		globalThis.btoa = function btoa(data) {
			if (arguments.length === 0) throw new TypeError("Failed to execute 'btoa': 1 argument required");
			data = domString(data, 'btoa');
			for (var i = 0; i < data.length; i++) {
				if (data.charCodeAt(i) > 255) throw invalidCharacter('The string to be encoded contains characters outside of the Latin1 range.');
			}
			var out = '';
			i = 0;
			while (i < data.length) {
				var a = data.charCodeAt(i++), b = i < data.length ? data.charCodeAt(i++) : NaN, c = i < data.length ? data.charCodeAt(i++) : NaN;
				var n = (a << 16) | ((isNaN(b) ? 0 : b) << 8) | (isNaN(c) ? 0 : c);
				out += base64Alphabet[(n >> 18) & 63] + base64Alphabet[(n >> 12) & 63];
				out += isNaN(b) ? '=' : base64Alphabet[(n >> 6) & 63];
				out += isNaN(c) ? '=' : base64Alphabet[n & 63];
			}
			return out;
		};
	}
	if (typeof globalThis.atob === 'undefined') {
		var base64Values = new Int8Array(128);
		base64Values.fill(-1);
		for (var k = 0; k < base64Alphabet.length; k++) base64Values[base64Alphabet.charCodeAt(k)] = k;
		// https://infra.spec.whatwg.org/#forgiving-base64-decode
		globalThis.atob = function atob(data) {
			if (arguments.length === 0) throw new TypeError("Failed to execute 'atob': 1 argument required");
			data = domString(data, 'atob').replace(/[\t\n\f\r ]+/g, '');
			var length = data.length;
			if (length % 4 === 0 && length > 0 && data.charCodeAt(length - 1) === 0x3D) {
				length--;
				if (data.charCodeAt(length - 1) === 0x3D) length--;
			}
			if (length % 4 === 1) throw invalidCharacter('The string to be decoded is not correctly encoded.');
			var out = '', buffer = 0, bits = 0;
			for (var i = 0; i < length; i++) {
				var c = data.charCodeAt(i);
				var value = c < 0x80 ? base64Values[c] : -1;
				if (value < 0) throw invalidCharacter('The string to be decoded is not correctly encoded.');
				buffer = (buffer << 6) | value;
				bits += 6;
				if (bits === 24) {
					out += String.fromCharCode(buffer >> 16, (buffer >> 8) & 0xFF, buffer & 0xFF);
					buffer = 0;
					bits = 0;
				}
			}
			// 12 or 18 bits are left over: their last 4 or 2 are discarded.
			if (bits === 12) out += String.fromCharCode(buffer >> 4);
			else if (bits === 18) out += String.fromCharCode(buffer >> 10, (buffer >> 2) & 0xFF);
			return out;
		};
	}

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

package ramune

// WithWinterTC installs the WinterTC (ECMA-429) Minimum Common Web API
// surface. This includes CompressionStream, DecompressionStream,
// MessageChannel, MessagePort, MessageEvent, ErrorEvent,
// PromiseRejectionEvent.
//
// When used with NodeCompat(), these APIs are installed automatically.
// Use WithWinterTC() for standalone WinterTC compliance without the
// full Node.js compatibility layer.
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

	// --- WebAssembly.compileStreaming / instantiateStreaming polyfill ---
	if (typeof WebAssembly !== 'undefined') {
		if (!WebAssembly.compileStreaming) {
			WebAssembly.compileStreaming = function(source) {
				return Promise.resolve(source).then(function(r) { return r.arrayBuffer(); }).then(WebAssembly.compile);
			};
		}
		if (!WebAssembly.instantiateStreaming) {
			WebAssembly.instantiateStreaming = function(source, imports) {
				return Promise.resolve(source).then(function(r) { return r.arrayBuffer(); }).then(function(b) { return WebAssembly.instantiate(b, imports); });
			};
		}
	}

})();
`
}

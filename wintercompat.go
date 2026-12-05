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
	// --- atob / btoa (WPT spec-compliant) ---
	if (typeof globalThis.btoa === 'undefined') {
		var _b64chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
		globalThis.btoa = function btoa(str) {
			if (arguments.length === 0) throw new TypeError("Failed to execute 'btoa': 1 argument required");
			str = String(str);
			for (var i = 0; i < str.length; i++) {
				if (str.charCodeAt(i) > 255) throw new DOMException('The string to be encoded contains characters outside of the Latin1 range.', 'InvalidCharacterError');
			}
			var out = '', i = 0;
			while (i < str.length) {
				var a = str.charCodeAt(i++), b = i < str.length ? str.charCodeAt(i++) : NaN, c = i < str.length ? str.charCodeAt(i++) : NaN;
				var n = (a << 16) | ((isNaN(b) ? 0 : b) << 8) | (isNaN(c) ? 0 : c);
				out += _b64chars[(n >> 18) & 63] + _b64chars[(n >> 12) & 63];
				out += isNaN(b) ? '=' : _b64chars[(n >> 6) & 63];
				out += isNaN(c) ? '=' : _b64chars[n & 63];
			}
			return out;
		};
	}
	if (typeof globalThis.atob === 'undefined') {
		globalThis.atob = function atob(str) {
			str = String(str).replace(/[\t\n\f\r ]/g, '');
			if (str.length % 4 === 1) throw new DOMException("The string to be decoded is not correctly encoded.", 'InvalidCharacterError');
			var out = '', i = 0, lookup = {};
			var chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=';
			for (var j = 0; j < chars.length; j++) lookup[chars[j]] = j;
			while (i < str.length) {
				var a = lookup[str[i++]], b = lookup[str[i++]], c = lookup[str[i++]], d = lookup[str[i++]];
				if (a === undefined || b === undefined) throw new DOMException("The string to be decoded is not correctly encoded.", 'InvalidCharacterError');
				out += String.fromCharCode(((a & 63) << 2) | (b >> 4));
				if (c !== 64 && c !== undefined) out += String.fromCharCode(((b & 15) << 4) | (c >> 2));
				if (d !== 64 && d !== undefined) out += String.fromCharCode(((c & 3) << 6) | d);
			}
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

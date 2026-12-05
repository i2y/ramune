package ramune

// WithWinterTC installs the WinterTC (ECMA-429) Minimum Common Web API
// surface. This includes CompressionStream, DecompressionStream,
// MessageChannel, MessagePort, MessageEvent, ErrorEvent,
// PromiseRejectionEvent, and URLPattern.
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

	// --- TextEncoderStream / TextDecoderStream ---
	if (typeof globalThis.TextEncoderStream === 'undefined') {
		globalThis.TextEncoderStream = function TextEncoderStream() {
			var enc = new TextEncoder();
			var ts = new TransformStream({
				transform: function(chunk, controller) {
					controller.enqueue(enc.encode(String(chunk)));
				}
			});
			this.readable = ts.readable;
			this.writable = ts.writable;
			this.encoding = 'utf-8';
		};
	}
	if (typeof globalThis.TextDecoderStream === 'undefined') {
		globalThis.TextDecoderStream = function TextDecoderStream(label, options) {
			var dec = new TextDecoder(label || 'utf-8', options);
			var ts = new TransformStream({
				transform: function(chunk, controller) {
					var u8 = chunk instanceof Uint8Array ? chunk : new Uint8Array(chunk.buffer ? chunk.buffer : chunk);
					var text = dec.decode(u8, { stream: true });
					if (text.length > 0) controller.enqueue(text);
				},
				flush: function(controller) {
					var text = dec.decode();
					if (text.length > 0) controller.enqueue(text);
				}
			});
			this.readable = ts.readable;
			this.writable = ts.writable;
			this.encoding = dec.encoding;
			this.fatal = dec.fatal || false;
			this.ignoreBOM = dec.ignoreBOM || false;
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

	// --- URLPattern (Web Standard) ---
	if (typeof globalThis.URLPattern === 'undefined') {
		function _patternToRegex(pat, isPath) {
			if (!pat || pat === '*') return { re: /^.*$/, names: [] };
			var names = [], regex = '^', i = 0;
			while (i < pat.length) {
				var ch = pat[i];
				if (ch === ':') {
					var name = '', j = i + 1;
					while (j < pat.length && /\w/.test(pat[j])) name += pat[j++];
					names.push(name);
					regex += '([^' + (isPath ? '/' : '') + ']+)';
					i = j;
				} else if (ch === '*') {
					names.push('0');
					regex += '(.*)';
					i++;
				} else {
					regex += ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
					i++;
				}
			}
			regex += '$';
			return { re: new RegExp(regex), names: names };
		}
		function _parsePattern(input, baseURL) {
			var p = { protocol: '*', hostname: '*', port: '*', pathname: '*', search: '*', hash: '*' };
			if (typeof input === 'string') {
				if (baseURL) {
					var base = new URL(baseURL);
					p.protocol = base.protocol.replace(/:$/, '');
					p.hostname = base.hostname;
					p.port = base.port;
				}
				p.pathname = input;
			} else if (input && typeof input === 'object') {
				if (input.protocol !== undefined) p.protocol = input.protocol.replace(/:$/, '');
				if (input.hostname !== undefined) p.hostname = input.hostname;
				if (input.port !== undefined) p.port = String(input.port);
				if (input.pathname !== undefined) p.pathname = input.pathname;
				if (input.search !== undefined) p.search = input.search.replace(/^\?/, '');
				if (input.hash !== undefined) p.hash = input.hash.replace(/^#/, '');
			}
			return p;
		}
		function _matchCompiled(compiled, value) {
			var m = compiled.re.exec(value || '');
			if (!m) return null;
			var groups = {};
			for (var i = 0; i < compiled.names.length; i++) groups[compiled.names[i]] = m[i + 1] || '';
			return { input: value || '', groups: groups };
		}
		globalThis.URLPattern = function URLPattern(input, baseURL) {
			var p = _parsePattern(input, baseURL);
			this.protocol = p.protocol;
			this.hostname = p.hostname;
			this.port = p.port;
			this.pathname = p.pathname;
			this.search = p.search;
			this.hash = p.hash;
			this._compiled = {
				protocol: _patternToRegex(p.protocol, false),
				hostname: _patternToRegex(p.hostname, false),
				port: _patternToRegex(p.port, false),
				pathname: _patternToRegex(p.pathname, true),
				search: _patternToRegex(p.search, false),
				hash: _patternToRegex(p.hash, false)
			};
		};
		globalThis.URLPattern.prototype.test = function(input) {
			return this.exec(input) !== null;
		};
		globalThis.URLPattern.prototype.exec = function(input) {
			var url;
			if (typeof input === 'string') {
				try { url = new URL(input); } catch(e) { return null; }
			} else if (input && typeof input === 'object') {
				try { url = new URL(input.pathname || '/', 'http://' + (input.hostname || 'localhost')); } catch(e) { return null; }
			} else { return null; }
			var result = {}, c = this._compiled;
			var components = [
				['protocol', url.protocol.replace(/:$/, '')],
				['hostname', url.hostname],
				['port', url.port],
				['pathname', url.pathname],
				['search', url.search.replace(/^\?/, '')],
				['hash', url.hash.replace(/^#/, '')]
			];
			for (var i = 0; i < components.length; i++) {
				var name = components[i][0], val = components[i][1];
				var m = _matchCompiled(c[name], val);
				if (!m) return null;
				result[name] = m;
			}
			result.inputs = [typeof input === 'string' ? input : input];
			return result;
		};
	}
})();
`
}

package ramune

func webEncodingJSSource() string {
	return `
(function() {
	var g = globalThis;
	var emptyBytes = new Uint8Array(0);
	var NativeUint8Array = Uint8Array;
	var call = Function.prototype.call.bind(Function.prototype.call);
	var isView = ArrayBuffer.isView;
	var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
	function getter(prototype, name) {
		var desc = Object.getOwnPropertyDescriptor(prototype, name);
		return desc && desc.get;
	}
	var typedArrayName = getter(typedArrayPrototype, Symbol.toStringTag);
	var typedArrayLength = getter(typedArrayPrototype, 'length');
	var typedArrayBuffer = getter(typedArrayPrototype, 'buffer');
	var typedArraySet = typedArrayPrototype.set;
	var bufferByteLengths = [getter(ArrayBuffer.prototype, 'byteLength')];
	if (typeof SharedArrayBuffer === 'function' && getter(SharedArrayBuffer.prototype, 'byteLength')) {
		bufferByteLengths.push(getter(SharedArrayBuffer.prototype, 'byteLength'));
	}

	function isObjectOrFunction(value) {
		return (typeof value === 'object' && value !== null) || typeof value === 'function';
	}
	function webidlString(value) {
		if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
		return String(value);
	}
	function dictionary(value, name) {
		if (value === undefined || value === null) return null;
		if (!isObjectOrFunction(value)) throw new TypeError('The provided value is not of type ' + name);
		return value;
	}
	// AllowSharedBufferSource: an ArrayBuffer, a SharedArrayBuffer or a view,
	// told apart by their internal slots.
	function isBufferSource(value) {
		if (isView(value)) return true;
		for (var i = 0; i < bufferByteLengths.length; i++) {
			try {
				call(bufferByteLengths[i], value);
				return true;
			} catch (notThisBuffer) {}
		}
		return false;
	}
	function requireBufferSource(value) {
		if (!isBufferSource(value)) throw new TypeError('The provided value is not of type BufferSource');
		return value;
	}
	function toUSVString(value) {
		var s = webidlString(value);
		var out = null;
		for (var i = 0; i < s.length; i++) {
			var c = s.charCodeAt(i);
			if (c >= 0xd800 && c <= 0xdbff) {
				if (i + 1 < s.length) {
					var d = s.charCodeAt(i + 1);
					if (d >= 0xdc00 && d <= 0xdfff) {
						if (out !== null) out += s[i] + s[i + 1];
						i++;
						continue;
					}
				}
				if (out === null) out = s.slice(0, i);
				out += '\ufffd';
				continue;
			}
			if (c >= 0xdc00 && c <= 0xdfff) {
				if (out === null) out = s.slice(0, i);
				out += '\ufffd';
				continue;
			}
			if (out !== null) out += s[i];
		}
		return out === null ? s : out;
	}
	function incompatible(name) {
		throw new TypeError(name + ' method called on incompatible receiver');
	}
	function makeEnumerable(proto, names) {
		for (var i = 0; i < names.length; i++) {
			var desc = Object.getOwnPropertyDescriptor(proto, names[i]);
			if (!desc) continue;
			desc.enumerable = true;
			Object.defineProperty(proto, names[i], desc);
		}
	}
	function setLength(fn, length) {
		Object.defineProperty(fn, 'length', { value: length, writable: false, enumerable: false, configurable: true });
	}
	function installClass(name, cls, constructorLength, members) {
		setLength(cls, constructorLength);
		makeEnumerable(cls.prototype, members);
		Object.defineProperty(cls.prototype, Symbol.toStringTag, { value: name, writable: false, enumerable: false, configurable: true });
		Object.defineProperty(g, name, { value: cls, writable: true, enumerable: false, configurable: true });
	}

	class TextDecoder {
		#encoding;
		#fatal;
		#ignoreBOM;
		#state = 0;

		constructor(label, options) {
			var labelValue = label === undefined ? 'utf-8' : webidlString(label);
			var opts = dictionary(options, 'TextDecoderOptions');
			var name = __go_webenc_label(labelValue);
			if (!name || name === 'replacement') throw new RangeError('The encoding label provided is not valid');
			this.#encoding = name;
			this.#fatal = !!(opts && opts.fatal);
			this.#ignoreBOM = !!(opts && opts.ignoreBOM);
		}
		get encoding() {
			if (!(#state in this)) incompatible('TextDecoder');
			return this.#encoding;
		}
		get fatal() {
			if (!(#state in this)) incompatible('TextDecoder');
			return this.#fatal;
		}
		get ignoreBOM() {
			if (!(#state in this)) incompatible('TextDecoder');
			return this.#ignoreBOM;
		}
		decode(input, options) {
			if (!(#state in this)) incompatible('TextDecoder');
			var inputBytes = emptyBytes;
			if (input !== undefined) requireBufferSource(input);
			var opts = dictionary(options, 'TextDecodeOptions');
			var stream = !!(opts && opts.stream);
			// The Go callback gets a copy of the bytes the input covers at this
			// point, none if converting the options detached its buffer.
			if (input !== undefined) inputBytes = input;
			var stateIn = this.#state;
			// Keep this as arithmetic: bit 31 can be set when three high-bit
			// bytes are pending, and JS bitwise operators would make it negative.
			if (this.#ignoreBOM && stateIn % 16 < 8) stateIn += 8;
			var packed = __go_webenc_decode(this.#encoding, inputBytes, !stream, stateIn, this.#fatal);
			var errored = packed.charCodeAt(0) === 49;
			var newState = parseInt(packed.slice(1, 9), 16);
			if (!stream) this.#state = 0;
			else this.#state = newState;
			if (errored && this.#fatal) throw new TypeError('The encoded data was not valid');
			return packed.slice(9);
		}
	}

	class TextEncoder {
		#brand = true;

		get encoding() {
			if (!(#brand in this)) incompatible('TextEncoder');
			return 'utf-8';
		}
		encode(input) {
			if (!(#brand in this)) incompatible('TextEncoder');
			if (input === undefined) input = '';
			return __go_webenc_encode(toUSVString(input));
		}
		encodeInto(source, destination) {
			if (!(#brand in this)) incompatible('TextEncoder');
			if (arguments.length < 2) throw new TypeError('2 arguments required');
			var text = toUSVString(source);
			if (call(typedArrayName, destination) !== 'Uint8Array') throw new TypeError('The provided value is not of type Uint8Array');
			var packed = __go_webenc_encodeinto(text, call(typedArrayLength, destination));
			var read = ((packed[0] << 24) | (packed[1] << 16) | (packed[2] << 8) | packed[3]) >>> 0;
			var written = ((packed[4] << 24) | (packed[5] << 16) | (packed[6] << 8) | packed[7]) >>> 0;
			if (written > 0) call(typedArraySet, destination, new NativeUint8Array(call(typedArrayBuffer, packed), 8, written));
			return { read: read, written: written };
		}
	}

	setLength(TextDecoder.prototype.decode, 0);
	setLength(TextEncoder.prototype.encode, 0);
	setLength(TextEncoder.prototype.encodeInto, 2);
	installClass('TextDecoder', TextDecoder, 0, ['encoding', 'fatal', 'ignoreBOM', 'decode']);
	installClass('TextEncoder', TextEncoder, 0, ['encoding', 'encode', 'encodeInto']);
})();
`
}

func webEncodingStreamsJSSource() string {
	return `
(function() {
	var g = globalThis;
	var call = Function.prototype.call.bind(Function.prototype.call);
	var isView = ArrayBuffer.isView;
	function getter(prototype, name) {
		var desc = Object.getOwnPropertyDescriptor(prototype, name);
		return desc && desc.get;
	}
	var bufferByteLengths = [getter(ArrayBuffer.prototype, 'byteLength')];
	if (typeof SharedArrayBuffer === 'function' && getter(SharedArrayBuffer.prototype, 'byteLength')) {
		bufferByteLengths.push(getter(SharedArrayBuffer.prototype, 'byteLength'));
	}

	// AllowSharedBufferSource: an ArrayBuffer, a SharedArrayBuffer or a view,
	// told apart by their internal slots.
	function isBufferSource(value) {
		if (isView(value)) return true;
		for (var i = 0; i < bufferByteLengths.length; i++) {
			try {
				call(bufferByteLengths[i], value);
				return true;
			} catch (notThisBuffer) {}
		}
		return false;
	}
	function incompatible(name) {
		throw new TypeError(name + ' method called on incompatible receiver');
	}
	function webidlString(value) {
		if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
		return String(value);
	}
	function toUSVString(value) {
		var s = webidlString(value);
		var out = null;
		for (var i = 0; i < s.length; i++) {
			var c = s.charCodeAt(i);
			if (c >= 0xd800 && c <= 0xdbff) {
				if (i + 1 < s.length) {
					var d = s.charCodeAt(i + 1);
					if (d >= 0xdc00 && d <= 0xdfff) {
						if (out !== null) out += s[i] + s[i + 1];
						i++;
						continue;
					}
				}
				if (out === null) out = s.slice(0, i);
				out += '\ufffd';
				continue;
			}
			if (c >= 0xdc00 && c <= 0xdfff) {
				if (out === null) out = s.slice(0, i);
				out += '\ufffd';
				continue;
			}
			if (out !== null) out += s[i];
		}
		return out === null ? s : out;
	}
	function makeEnumerable(proto, names) {
		for (var i = 0; i < names.length; i++) {
			var desc = Object.getOwnPropertyDescriptor(proto, names[i]);
			if (!desc) continue;
			desc.enumerable = true;
			Object.defineProperty(proto, names[i], desc);
		}
	}
	function setLength(fn, length) {
		Object.defineProperty(fn, 'length', { value: length, writable: false, enumerable: false, configurable: true });
	}
	function installClass(name, cls, constructorLength, members) {
		setLength(cls, constructorLength);
		makeEnumerable(cls.prototype, members);
		Object.defineProperty(cls.prototype, Symbol.toStringTag, { value: name, writable: false, enumerable: false, configurable: true });
		Object.defineProperty(g, name, { value: cls, writable: true, enumerable: false, configurable: true });
	}

	class TextDecoderStream {
		#decoder;
		#transform;

		constructor(label, options) {
			var decoder = new TextDecoder(label, options);
			var transform = new TransformStream({
				transform: function(chunk, controller) {
					if (!isBufferSource(chunk)) throw new TypeError('The provided chunk is not a BufferSource');
					var text = decoder.decode(chunk, { stream: true });
					if (text) controller.enqueue(text);
				},
				flush: function(controller) {
					var text = decoder.decode();
					if (text) controller.enqueue(text);
				}
			});
			this.#decoder = decoder;
			this.#transform = transform;
		}
		get encoding() {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return this.#decoder.encoding;
		}
		get fatal() {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return this.#decoder.fatal;
		}
		get ignoreBOM() {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return this.#decoder.ignoreBOM;
		}
		get readable() {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return this.#transform.readable;
		}
		get writable() {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return this.#transform.writable;
		}
	}

	class TextEncoderStream {
		#transform;

		constructor() {
			var encoder = new TextEncoder();
			var pendingHigh = '';
			var transform = new TransformStream({
				transform: function(chunk, controller) {
					var s = webidlString(chunk);
					if (pendingHigh) {
						s = pendingHigh + s;
						pendingHigh = '';
					}
					if (!s) return;
					var last = s.charCodeAt(s.length - 1);
					if (last >= 0xd800 && last <= 0xdbff) {
						pendingHigh = s[s.length - 1];
						s = s.slice(0, -1);
					}
					if (s) controller.enqueue(encoder.encode(s));
				},
				flush: function(controller) {
					if (pendingHigh) {
						controller.enqueue(encoder.encode(pendingHigh));
						pendingHigh = '';
					}
				}
			});
			this.#transform = transform;
		}
		get encoding() {
			if (!(#transform in this)) incompatible('TextEncoderStream');
			return 'utf-8';
		}
		get readable() {
			if (!(#transform in this)) incompatible('TextEncoderStream');
			return this.#transform.readable;
		}
		get writable() {
			if (!(#transform in this)) incompatible('TextEncoderStream');
			return this.#transform.writable;
		}
	}

	installClass('TextDecoderStream', TextDecoderStream, 0, ['encoding', 'fatal', 'ignoreBOM', 'readable', 'writable']);
	installClass('TextEncoderStream', TextEncoderStream, 0, ['encoding', 'readable', 'writable']);
})();
`
}

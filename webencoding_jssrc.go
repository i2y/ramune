package ramune

import "strconv"

// webEncodingJSSource returns the script that installs TextDecoder and
// TextEncoder. With utf8InJS the script converts UTF-8 itself; otherwise Go
// converts every encoding (see installWebEncoding).
func webEncodingJSSource(utf8InJS bool) string {
	return `
(function() {
	var g = globalThis;
	var utf8InJS = ` + strconv.FormatBool(utf8InJS) + `;
	var emptyBytes = new Uint8Array(0);
	var NativeUint8Array = Uint8Array;
	var NativeUint16Array = Uint16Array;
	var uint8ArrayPrototype = Uint8Array.prototype;
	var uint16ArrayPrototype = Uint16Array.prototype;
	var nativeString = String;
	var nativeParseInt = parseInt;
	var stringPrototype = String.prototype;
	var stringCharCodeAt = stringPrototype.charCodeAt;
	var stringSlice = stringPrototype.slice;
	var stringIsWellFormed = stringPrototype.isWellFormed;
	var stringToWellFormed = stringPrototype.toWellFormed;
	var stringFromCharCode = String.fromCharCode;
	var functionApply = Function.prototype.apply;
	var lookupGetter = Object.prototype.__lookupGetter__;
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
	var typedArrayByteOffset = getter(typedArrayPrototype, 'byteOffset');
	var typedArraySet = typedArrayPrototype.set;
	var bufferByteLengths = [getter(ArrayBuffer.prototype, 'byteLength')];
	if (typeof SharedArrayBuffer === 'function' && getter(SharedArrayBuffer.prototype, 'byteLength')) {
		bufferByteLengths.push(getter(SharedArrayBuffer.prototype, 'byteLength'));
	}
	var bufferSourceView = ` + bufferSourceViewJS + `;

	function isObjectOrFunction(value) {
		return (typeof value === 'object' && value !== null) || typeof value === 'function';
	}
	function webidlString(value) {
		if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
		return nativeString(value);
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
		if (typeof stringIsWellFormed === 'function' && typeof stringToWellFormed === 'function') {
			return call(stringIsWellFormed, s) ? s : call(stringToWellFormed, s);
		}
		var out = null;
		for (var i = 0; i < s.length; i++) {
			var c = call(stringCharCodeAt, s, i);
			if (c >= 0xd800 && c <= 0xdbff) {
				if (i + 1 < s.length) {
					var d = call(stringCharCodeAt, s, i + 1);
					if (d >= 0xdc00 && d <= 0xdfff) {
						if (out !== null) out += s[i] + s[i + 1];
						i++;
						continue;
					}
				}
				if (out === null) out = call(stringSlice, s, 0, i);
				out += '�';
				continue;
			}
			if (c >= 0xdc00 && c <= 0xdfff) {
				if (out === null) out = call(stringSlice, s, 0, i);
				out += '�';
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

	// utf8Label is the UTF-8 part of the Standard's "get an encoding": 'utf-8'
	// when label is one of UTF-8's labels, else null. It strips ASCII
	// whitespace and lowercases ASCII letters only (U+212A KELVIN SIGN must
	// not become "k"), as resolveWebEncoding does. Without utf8InJS, Go
	// resolves all but the usual spellings faster.
	function asciiWhitespace(code) {
		return code === 9 || code === 10 || code === 12 || code === 13 || code === 32;
	}
	function utf8Label(label) {
		if (label === 'utf-8' || label === 'utf8') return 'utf-8';
		if (!utf8InJS) return null;
		var start = 0, end = label.length;
		while (start < end && asciiWhitespace(call(stringCharCodeAt, label, start))) start++;
		while (end > start && asciiWhitespace(call(stringCharCodeAt, label, end - 1))) end--;
		var n = end - start;
		if (n !== 4 && n !== 5 && n !== 13 && n !== 15 && n !== 17) return null;
		var lower = '';
		for (var i = start; i < end; i++) {
			var c = call(stringCharCodeAt, label, i);
			if (c >= 65 && c <= 90) c += 32;
			lower += call(stringFromCharCode, null, c);
		}
		return lower === 'unicode-1-1-utf-8' || lower === 'unicode11utf8' || lower === 'unicode20utf8' ||
			lower === 'utf-8' || lower === 'utf8' || lower === 'x-unicode20utf8' ? 'utf-8' : null;
	}

	// The UTF-8 conversions below are ports of decodeUTF8WHATWG and the UTF-8
	// part of decodeWHATWG (with the same packed streaming state), of
	// encodeUSVUTF8 and of goWebEncodingEncodeInto in webencoding.go.
	//
	// On JavaScriptCore a call through call() costs dozens of times more than
	// the method call text.charCodeAt(i), which gives the same result while
	// String.prototype.charCodeAt is the built-in. __lookupGetter__ tells
	// whether it is without running a getter. The conversions take the
	// results of these checks as arguments: JavaScriptCore optimizes their
	// loops much worse when the checks are inlined into them.
	function charCodeAtIsBuiltIn() {
		return lookupGetter !== undefined && call(lookupGetter, stringPrototype, 'charCodeAt') === undefined &&
			stringPrototype.charCodeAt === stringCharCodeAt;
	}
	// The decoder makes strings with String.fromCharCode, applied to the
	// UTF-16 code units it collects in utf16Scratch and to the bytes of long
	// ASCII runs in its input. Function.prototype.apply reads the length of
	// the array-like it is given with an ordinary property access, which
	// reaches the built-in accessor unless a script replaced it;
	// lengthIsBuiltIn tells, for the prototype of the typed arrays given.
	// Otherwise the decoder makes strings one code unit at a time.
	var utf16ScratchLength = 8192;
	var utf16Scratch = new NativeUint16Array(utf16ScratchLength);
	var utf16ScratchBuffer = call(typedArrayBuffer, utf16Scratch);
	var asciiRunMin = 64;
	function lengthIsBuiltIn(prototype) {
		return lookupGetter !== undefined && call(lookupGetter, prototype, 'length') === typedArrayLength;
	}
	function scratchString(count, applyOK) {
		if (applyOK) {
			var units = count === utf16ScratchLength ? utf16Scratch : new NativeUint16Array(utf16ScratchBuffer, 0, count);
			return call(functionApply, stringFromCharCode, null, units);
		}
		var s = '';
		for (var i = 0; i < count; i++) s += call(stringFromCharCode, null, utf16Scratch[i]);
		return s;
	}
	function packUTF8State(bomSeen, pendingCount, pending0, pending1, pending2) {
		// Arithmetic, rather than | and <<, keeps bit 31 a positive 0x80000000.
		return (bomSeen ? 8 : 0) + pendingCount * 16 + pending0 * 0x100 + pending1 * 0x10000 + pending2 * 0x1000000;
	}

	// decodeUTF8JS decodes input, a Uint8Array, and leaves the new state and
	// whether input had errors in utf8DecodeState and utf8DecodeInvalid.
	// applyOK tells that String.fromCharCode can be applied to Uint16Arrays,
	// and to Uint8Arrays if input has asciiRunMin bytes or more.
	var utf8DecodeState = 0;
	var utf8DecodeInvalid = false;
	function decodeUTF8JS(input, flush, state, fatal, applyOK) {
		var bomSeen = (state & 8) !== 0;
		var pendingCount = (state >>> 4) & 3;
		var data = input;
		var len = call(typedArrayLength, input);
		if (pendingCount !== 0) {
			data = new NativeUint8Array(pendingCount + len);
			data[0] = (state >>> 8) & 255;
			if (pendingCount > 1) data[1] = (state >>> 16) & 255;
			if (pendingCount > 2) data[2] = (state >>> 24) & 255;
			if (len !== 0) call(typedArraySet, data, input, pendingCount);
			len += pendingCount;
		}

		// Strip the BOM once, at the very start of the stream. A possible
		// split BOM is held back while streaming until it can be decided.
		var i = 0;
		if (!bomSeen && len > 0) {
			var bomPrefix = data[0] === 0xef && (len < 2 || data[1] === 0xbb) && (len < 3 || data[2] === 0xbf);
			if (len < 3 && bomPrefix && !flush) {
				utf8DecodeState = packUTF8State(false, len, data[0], len > 1 ? data[1] : 0, 0);
				utf8DecodeInvalid = false;
				return '';
			}
			bomSeen = true;
			if (len >= 3 && bomPrefix) i = 3;
		}

		var dataBuffer = null, dataByteOffset = 0;
		var out = '', pos = 0, invalid = false;
		while (i < len) {
			var b0 = data[i];
			if (b0 < 0x80) {
				var runStart = i;
				do i++; while (i < len && data[i] < 0x80);
				if (applyOK && i - runStart >= asciiRunMin) {
					// A long run becomes strings straight from the input's
					// bytes, which are their own code units.
					if (pos !== 0) {
						out += scratchString(pos, true);
						pos = 0;
					}
					if (dataBuffer === null) {
						dataBuffer = call(typedArrayBuffer, data);
						dataByteOffset = call(typedArrayByteOffset, data);
					}
					for (var start = runStart; start < i; start += utf16ScratchLength) {
						var count = i - start < utf16ScratchLength ? i - start : utf16ScratchLength;
						out += call(functionApply, stringFromCharCode, null, new NativeUint8Array(dataBuffer, dataByteOffset + start, count));
					}
					continue;
				}
				for (var k = runStart; k < i; k++) {
					if (pos === utf16ScratchLength) {
						out += scratchString(pos, applyOK);
						pos = 0;
					}
					utf16Scratch[pos++] = data[k];
				}
				continue;
			}

			var size = 0, lo = 0x80, hi = 0xbf;
			if (b0 >= 0xc2 && b0 <= 0xdf) {
				size = 2;
			} else if (b0 === 0xe0) {
				size = 3; lo = 0xa0;
			} else if (b0 >= 0xe1 && b0 <= 0xec) {
				size = 3;
			} else if (b0 === 0xed) {
				size = 3; hi = 0x9f;
			} else if (b0 >= 0xee && b0 <= 0xef) {
				size = 3;
			} else if (b0 === 0xf0) {
				size = 4; lo = 0x90;
			} else if (b0 >= 0xf1 && b0 <= 0xf3) {
				size = 4;
			} else if (b0 === 0xf4) {
				size = 4; hi = 0x8f;
			}
			var valid = 1;
			if (size !== 0) {
				while (valid < size && i + valid < len) {
					var c = data[i + valid];
					if (valid === 1 ? c < lo || c > hi : c < 0x80 || c > 0xbf) break;
					valid++;
				}
				if (valid < size && valid === len - i && !flush) {
					// A valid but incomplete sequence at the end is the
					// streaming state, unless an error makes a fatal decoder
					// drop it.
					var keep = invalid && fatal ? 0 : len - i;
					if (pos !== 0) out += scratchString(pos, applyOK);
					utf8DecodeState = packUTF8State(bomSeen, keep,
						keep > 0 ? data[i] : 0, keep > 1 ? data[i + 1] : 0, keep > 2 ? data[i + 2] : 0);
					utf8DecodeInvalid = invalid;
					return out;
				}
			}
			if (pos >= utf16ScratchLength - 1) {
				out += scratchString(pos, applyOK);
				pos = 0;
			}
			if (size === 0 || valid < size) {
				// Not a lead byte, or the maximal valid subpart of a sequence:
				// one U+FFFD, and the byte that ended it is decoded again.
				utf16Scratch[pos++] = 0xfffd;
				invalid = true;
				i += valid;
				continue;
			}
			var cp;
			if (size === 2) {
				cp = ((b0 & 0x1f) << 6) | (data[i + 1] & 0x3f);
			} else if (size === 3) {
				cp = ((b0 & 0x0f) << 12) | ((data[i + 1] & 0x3f) << 6) | (data[i + 2] & 0x3f);
			} else {
				cp = ((b0 & 0x07) << 18) | ((data[i + 1] & 0x3f) << 12) | ((data[i + 2] & 0x3f) << 6) | (data[i + 3] & 0x3f);
			}
			if (cp < 0x10000) {
				utf16Scratch[pos++] = cp;
			} else {
				cp -= 0x10000;
				utf16Scratch[pos++] = 0xd800 + (cp >> 10);
				utf16Scratch[pos++] = 0xdc00 + (cp & 0x3ff);
			}
			i += size;
		}
		if (pos !== 0) out += scratchString(pos, applyOK);
		utf8DecodeState = packUTF8State(bomSeen, 0, 0, 0, 0);
		utf8DecodeInvalid = invalid;
		return out;
	}

	// encodeUTF8JS returns a new Uint8Array with the UTF-8 of text, a
	// USVString, whose buffer is exactly as long as the bytes. direct is
	// charCodeAtIsBuiltIn().
	var encodeScratchLength = 3 * utf16ScratchLength;
	var encodeScratch = new NativeUint8Array(encodeScratchLength);
	var encodeScratchBuffer = call(typedArrayBuffer, encodeScratch);
	function encodeUTF8JS(text, direct) {
		var len = text.length;
		// ASCII text is written straight into the result. Anything else
		// starts over in a scratch buffer with room for three bytes per code
		// unit, the most UTF-8 takes, and the result is a copy of its start.
		var ascii = new NativeUint8Array(len);
		var i = 0;
		for (; i < len; i++) {
			var a = direct ? text.charCodeAt(i) : call(stringCharCodeAt, text, i);
			if (a >= 0x80) break;
			ascii[i] = a;
		}
		if (i === len) return ascii;
		var scratch = encodeScratch, scratchBuffer = encodeScratchBuffer;
		if (3 * len > encodeScratchLength) {
			scratch = new NativeUint8Array(3 * len);
			scratchBuffer = call(typedArrayBuffer, scratch);
		}
		var written = 0;
		for (i = 0; i < len; i++) {
			var c = direct ? text.charCodeAt(i) : call(stringCharCodeAt, text, i);
			if (c < 0x80) {
				scratch[written++] = c;
			} else if (c < 0x800) {
				scratch[written++] = 0xc0 | (c >> 6);
				scratch[written++] = 0x80 | (c & 0x3f);
			} else if (c < 0xd800 || c > 0xdfff) {
				scratch[written++] = 0xe0 | (c >> 12);
				scratch[written++] = 0x80 | ((c >> 6) & 0x3f);
				scratch[written++] = 0x80 | (c & 0x3f);
			} else {
				// A USVString has only pairs: a high surrogate, then a low one.
				var cp = 0x10000 + ((c - 0xd800) << 10) + (direct ? text.charCodeAt(i + 1) : call(stringCharCodeAt, text, i + 1)) - 0xdc00;
				scratch[written++] = 0xf0 | (cp >> 18);
				scratch[written++] = 0x80 | ((cp >> 12) & 0x3f);
				scratch[written++] = 0x80 | ((cp >> 6) & 0x3f);
				scratch[written++] = 0x80 | (cp & 0x3f);
				i++;
			}
		}
		var result = new NativeUint8Array(written);
		call(typedArraySet, result, new NativeUint8Array(scratchBuffer, 0, written));
		return result;
	}

	// encodeIntoUTF8JS writes the UTF-8 of text, a USVString, into
	// destination, which has room for capacity bytes, up to the first scalar
	// value that does not fit, and returns the counts of code units read and
	// bytes written. direct is charCodeAtIsBuiltIn().
	function encodeIntoUTF8JS(text, destination, capacity, direct) {
		var len = text.length;
		var read = 0, written = 0;
		while (read < len) {
			var c = direct ? text.charCodeAt(read) : call(stringCharCodeAt, text, read);
			if (c < 0x80) {
				if (written + 1 > capacity) break;
				destination[written++] = c;
				read++;
			} else if (c < 0x800) {
				if (written + 2 > capacity) break;
				destination[written++] = 0xc0 | (c >> 6);
				destination[written++] = 0x80 | (c & 0x3f);
				read++;
			} else if (c < 0xd800 || c > 0xdfff) {
				if (written + 3 > capacity) break;
				destination[written++] = 0xe0 | (c >> 12);
				destination[written++] = 0x80 | ((c >> 6) & 0x3f);
				destination[written++] = 0x80 | (c & 0x3f);
				read++;
			} else {
				if (written + 4 > capacity) break;
				var cp = 0x10000 + ((c - 0xd800) << 10) + (direct ? text.charCodeAt(read + 1) : call(stringCharCodeAt, text, read + 1)) - 0xdc00;
				destination[written++] = 0xf0 | (cp >> 18);
				destination[written++] = 0x80 | ((cp >> 12) & 0x3f);
				destination[written++] = 0x80 | ((cp >> 6) & 0x3f);
				destination[written++] = 0x80 | (cp & 0x3f);
				read += 2;
			}
		}
		return { read: read, written: written };
	}

	// Node's util.inspect, which the classes' inspect.custom methods call as
	// Node's do (lib/internal/encoding.js); the inspect module loads on
	// first use.
	var ramuneUtil = g.__ramuneUtil;
	var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');

	class TextDecoder {
		#encoding;
		#fatal;
		#ignoreBOM;
		#state = 0;

		constructor(label, options) {
			var labelValue = label === undefined ? 'utf-8' : webidlString(label);
			var opts = dictionary(options, 'TextDecoderOptions');
			var name = utf8Label(labelValue);
			if (name === null) name = __go_webenc_label(labelValue);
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
			if (input !== undefined) requireBufferSource(input);
			var opts = dictionary(options, 'TextDecodeOptions');
			var stream = !!(opts && opts.stream);
			var stateIn = this.#state;
			// Keep this as arithmetic: bit 31 can be set when three high-bit
			// bytes are pending, and JS bitwise operators would make it negative.
			if (this.#ignoreBOM && stateIn % 16 < 8) stateIn += 8;
			// The input's bytes are the ones it covers now, after converting
			// the options, which can detach its buffer.
			var text, errored, newState;
			if (utf8InJS && this.#encoding === 'utf-8') {
				var view = input === undefined ? emptyBytes : bufferSourceView(input);
				var applyOK = lengthIsBuiltIn(uint16ArrayPrototype) &&
					(call(typedArrayLength, view) < asciiRunMin || lengthIsBuiltIn(uint8ArrayPrototype));
				text = decodeUTF8JS(view, !stream, stateIn, this.#fatal, applyOK);
				errored = utf8DecodeInvalid;
				newState = utf8DecodeState;
			} else {
				var packed = __go_webenc_decode(this.#encoding, input === undefined ? emptyBytes : input, !stream, stateIn, this.#fatal);
				errored = packed[0] === '1';
				newState = nativeParseInt(call(stringSlice, packed, 1, 9), 16);
				text = call(stringSlice, packed, 9);
			}
			// An error sets do not flush to false, as a call that is not
			// streaming does, so the next call starts with a new decoder
			// and BOM seen false.
			if (!stream || (errored && this.#fatal)) this.#state = 0;
			else this.#state = newState;
			if (errored && this.#fatal) throw new TypeError('The encoded data was not valid');
			return text;
		}
		// Node's. With showHidden, Node's also shows its decoder's internal
		// flags and handle, which this decoder does not have.
		[customInspectSymbol](depth, opts) {
			if (!(#state in this)) incompatible('TextDecoder');
			if (typeof depth === 'number' && depth < 0)
				return this;
			const constructor = ramuneUtil.requireNode('internal/util').getConstructorOf(this) || TextDecoder;
			const obj = { __proto__: { constructor } };
			obj.encoding = this.encoding;
			obj.fatal = this.fatal;
			obj.ignoreBOM = this.ignoreBOM;
			const { inspect } = ramuneUtil.load();
			return constructor.name + ' ' + inspect(obj);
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
			// The conversion to a USVString also flattens a rope. Once the
			// encoders' loops have read a rope of two-byte characters,
			// JavaScriptCore runs them several times slower.
			var text = toUSVString(input);
			return utf8InJS ? encodeUTF8JS(text, charCodeAtIsBuiltIn()) : __go_webenc_encode(text);
		}
		encodeInto(source, destination) {
			if (!(#brand in this)) incompatible('TextEncoder');
			if (arguments.length < 2) throw new TypeError('2 arguments required');
			var text = toUSVString(source);
			if (call(typedArrayName, destination) !== 'Uint8Array') throw new TypeError('The provided value is not of type Uint8Array');
			var capacity = call(typedArrayLength, destination);
			if (utf8InJS) return encodeIntoUTF8JS(text, destination, capacity, charCodeAtIsBuiltIn());
			var packed = __go_webenc_encodeinto(text, capacity);
			var read = ((packed[0] << 24) | (packed[1] << 16) | (packed[2] << 8) | packed[3]) >>> 0;
			var written = ((packed[4] << 24) | (packed[5] << 16) | (packed[6] << 8) | packed[7]) >>> 0;
			if (written > 0) call(typedArraySet, destination, new NativeUint8Array(call(typedArrayBuffer, packed), 8, written));
			return { read: read, written: written };
		}
		// Node's.
		[customInspectSymbol](depth, opts) {
			if (typeof depth === 'number' && depth < 0)
				return this;
			const ctor = ramuneUtil.requireNode('internal/util').getConstructorOf(this);
			const obj = { __proto__: {
				constructor: ctor === null ? TextEncoder : ctor,
			} };
			if (!(#brand in this)) incompatible('TextEncoder');
			obj.encoding = 'utf-8';
			return ramuneUtil.load().inspect(obj, opts);
		}
	}

	setLength(TextDecoder.prototype.decode, 0);
	setLength(TextEncoder.prototype.encode, 0);
	setLength(TextEncoder.prototype.encodeInto, 2);
	installClass('TextDecoder', TextDecoder, 0, ['encoding', 'fatal', 'ignoreBOM', 'decode']);
	installClass('TextEncoder', TextEncoder, 0, ['encoding', 'encode', 'encodeInto']);

	// The algorithms of a TextDecoderStream set up with UTF-8
	// (https://encoding.spec.whatwg.org/#set-up-a-text-decoder-stream), for
	// the objects whose textStream() pipes their bytes through one (Blob,
	// Body), which the Web Streams installed later run:
	// transform(chunk, enqueue) decodes and enqueues a chunk, which must be
	// an AllowSharedBufferSource
	// (https://encoding.spec.whatwg.org/#decode-and-enqueue-a-chunk), and
	// flush(enqueue) flushes and enqueues.
	var decodeMethod = TextDecoder.prototype.decode;
	var streamOptions = { __proto__: null, stream: true };
	var webInternal = g.__ramuneWebInternal;
	if (!webInternal) {
		webInternal = {};
		Object.defineProperty(g, '__ramuneWebInternal', {
			value: webInternal, writable: false, enumerable: false, configurable: true
		});
	}
	webInternal.utf8DecoderAlgorithms = function utf8DecoderAlgorithms() {
		var decoder = new TextDecoder();
		return {
			transform: function(chunk, enqueue) {
				var text = call(decodeMethod, decoder, requireBufferSource(chunk), streamOptions);
				if (text !== '') enqueue(text);
			},
			flush: function(enqueue) {
				var text = call(decodeMethod, decoder);
				if (text !== '') enqueue(text);
			}
		};
	};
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

	// Node's util.inspect of the two classes (lib/internal/webstreams/
	// encoding.js), through the Web Streams' customInspect.
	var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
	var customInspect = g.__ramuneWebInternal.streams.customInspect;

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
		[customInspectSymbol](depth, options) {
			if (!(#transform in this)) incompatible('TextDecoderStream');
			return customInspect(depth, options, 'TextDecoderStream', {
				encoding: this.#decoder.encoding,
				fatal: this.#decoder.fatal,
				ignoreBOM: this.#decoder.ignoreBOM,
				readable: this.#transform.readable,
				writable: this.#transform.writable,
			});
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
		[customInspectSymbol](depth, options) {
			if (!(#transform in this)) incompatible('TextEncoderStream');
			return customInspect(depth, options, 'TextEncoderStream', {
				encoding: 'utf-8',
				readable: this.#transform.readable,
				writable: this.#transform.writable,
			});
		}
	}

	installClass('TextDecoderStream', TextDecoderStream, 0, ['encoding', 'fatal', 'ignoreBOM', 'readable', 'writable']);
	installClass('TextEncoderStream', TextEncoderStream, 0, ['encoding', 'readable', 'writable']);
})();
`
}

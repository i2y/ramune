package ramune

import "uuid"

// installWebFile installs the byte-exact Blob, File, and FormData Web API
// implementations, and the blob URLs of URL.createObjectURL(). The JavaScript
// source is shared by both engine backends.
func (r *Runtime) installWebFile() error {
	if err := r.registerFuncLocked("__go_blob_url_uuid", func([]any) (any, error) {
		return randomUUID(), nil
	}); err != nil {
		return err
	}
	return r.execLocked(webFileJSSource())
}

// randomUUID returns a version 4 UUID in its string form, as RFC 9562 gives
// it: https://www.rfc-editor.org/rfc/rfc9562#section-5.4.
func randomUUID() string {
	return uuid.NewV4().String()
}

func webFileJSSource() string {
	return `
(function() {
'use strict';

if (globalThis.Blob && globalThis.File && globalThis.FormData && globalThis.__ramuneWebInternal) return;

var objectToString = Object.prototype.toString;
var iteratorBase = Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]()));

function defineGlobal(name, value) {
	Object.defineProperty(globalThis, name, {
		value: value, writable: true, enumerable: false, configurable: true
	});
}
function defineMethod(object, name, length, fn) {
	Object.defineProperty(fn, 'name', { value: name, configurable: true });
	Object.defineProperty(fn, 'length', { value: length, configurable: true });
	Object.defineProperty(object, name, {
		value: fn, writable: true, enumerable: true, configurable: true
	});
}
function defineAccessor(object, name, getter) {
	Object.defineProperty(getter, 'name', { value: 'get ' + name, configurable: true });
	Object.defineProperty(getter, 'length', { value: 0, configurable: true });
	Object.defineProperty(object, name, {
		get: getter, enumerable: true, configurable: true
	});
}
function defineClass(name, ctor, proto, length) {
	Object.defineProperty(ctor, 'name', { value: name, configurable: true });
	Object.defineProperty(ctor, 'length', { value: length, configurable: true });
	Object.defineProperty(ctor, 'prototype', { value: proto, writable: false, enumerable: false, configurable: false });
	Object.defineProperty(proto, 'constructor', { value: ctor, writable: true, enumerable: false, configurable: true });
	Object.defineProperty(proto, Symbol.toStringTag, { value: name, writable: false, enumerable: false, configurable: true });
	defineGlobal(name, ctor);
}
// Node's util.inspect and formatWithOptions, which the classes'
// inspect.custom methods call as Node's and undici's call theirs (the
// inspect module loads on first use).
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
// The inspect.custom method of methods, as a class method of proto.
function defineInspect(proto, methods) {
	Object.defineProperty(proto, customInspectSymbol, {
		value: methods[customInspectSymbol], writable: true, enumerable: false, configurable: true
	});
}
function webIDLString(value) {
	if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	return String(value);
}
function usvString(value) {
	var s = webIDLString(value), hasSurrogate = false;
	for (var i = 0; i < s.length; i++) {
		var c0 = s.charCodeAt(i);
		if (c0 >= 0xD800 && c0 <= 0xDFFF) { hasSurrogate = true; break; }
	}
	if (!hasSurrogate) return s;
	var out = '';
	for (i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c >= 0xD800 && c <= 0xDBFF && i + 1 < s.length) {
			var d = s.charCodeAt(i + 1);
			if (d >= 0xDC00 && d <= 0xDFFF) {
				out += s.charAt(i) + s.charAt(i + 1);
				i++;
				continue;
			}
		}
		if (c >= 0xD800 && c <= 0xDFFF) out += '\ufffd';
		else out += s.charAt(i);
	}
	return out;
}
// The WHATWG Encoding implementation (webencoding_jssrc.go) is installed
// before this file; capture it so that user code replacing the globals cannot
// change how Blob and Body convert text.
if (typeof TextEncoder !== 'function' || typeof TextDecoder !== 'function') {
	throw new Error('TextEncoder and TextDecoder must be installed before Blob');
}
var callFunction = Function.prototype.call.bind(Function.prototype.call);
var textEncoder = new TextEncoder();
var textEncoderEncode = TextEncoder.prototype.encode;
var textDecoder = new TextDecoder('utf-8');
var textDecoderWithoutBOM = new TextDecoder('utf-8', { ignoreBOM: true });
var textDecoderDecode = TextDecoder.prototype.decode;
// The realm's Promise and Date.now, captured before user code runs.
var promiseResolve = Promise.resolve.bind(Promise);
var promiseReject = Promise.reject.bind(Promise);
var dateNow = Date.now;
// https://encoding.spec.whatwg.org/#utf-8-encode
function utf8Encode(s) {
	return callFunction(textEncoderEncode, textEncoder, s);
}
// https://encoding.spec.whatwg.org/#utf-8-decode
function utf8Decode(bytes) {
	return callFunction(textDecoderDecode, textDecoder, bytes);
}
// https://encoding.spec.whatwg.org/#utf-8-decode-without-bom
function utf8DecodeWithoutBOM(bytes) {
	return callFunction(textDecoderDecode, textDecoderWithoutBOM, bytes);
}
function copyBytes(bytes) {
	var out = new Uint8Array(bytes.length);
	out.set(bytes);
	return out;
}
// https://webidl.spec.whatwg.org/#dfn-get-buffer-source-copy: the bytes of a
// detached buffer are the empty byte sequence.
var arrayBufferDetached = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'detached').get;
function bytesFromArrayBuffer(buffer) {
	if (callFunction(arrayBufferDetached, buffer)) return new Uint8Array(0);
	return copyBytes(new Uint8Array(buffer));
}
function bytesFromView(view) {
	if (callFunction(arrayBufferDetached, view.buffer)) return new Uint8Array(0);
	return copyBytes(new Uint8Array(view.buffer, view.byteOffset, view.byteLength));
}
function concatBytes(chunks) {
	var total = 0, i;
	for (i = 0; i < chunks.length; i++) total += chunks[i].length;
	var out = new Uint8Array(total), at = 0;
	for (i = 0; i < chunks.length; i++) {
		out.set(chunks[i], at);
		at += chunks[i].length;
	}
	return out;
}
function asciiLower(s) {
	// Callers validate that header names and MIME types contain only
	// printable ASCII before lowercasing, for which ASCII and Unicode
	// lowercasing are the same operation.
	return s.toLowerCase();
}
function normalizeBlobType(value) {
	var s = webIDLString(value);
	for (var i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c < 0x20 || c > 0x7e) return '';
	}
	return asciiLower(s);
}
function integerRoundHalfEven(value) {
	var n = Number(value);
	if (isNaN(n)) return 0;
	if (!isFinite(n)) return n;
	var floor = Math.floor(n), diff = n - floor;
	if (diff > 0.5) floor += 1;
	else if (diff === 0.5 && floor % 2 !== 0) floor += 1;
	return floor;
}
function clampLongLong(value) {
	var n = integerRoundHalfEven(value);
	var max = 9223372036854775807;
	var min = -9223372036854775808;
	if (n === Infinity) return max;
	if (n === -Infinity) return min;
	if (n > max) return max;
	if (n < min) return min;
	return n;
}

var internal = globalThis.__ramuneWebInternal || {};
if (!globalThis.__ramuneWebInternal) {
	Object.defineProperty(globalThis, '__ramuneWebInternal', {
		value: internal, writable: false, enumerable: false, configurable: true
	});
}
var streams = internal.streams;
if (!streams) throw new Error('Web Streams must be installed before Blob');
var utf8DecoderAlgorithms = internal.utf8DecoderAlgorithms;
// The result of stream piped through a new TextDecoderStream set up with
// UTF-8, which textStream() returns
// (https://w3c.github.io/FileAPI/#text-stream-method-algo,
// https://fetch.spec.whatwg.org/#dom-body-textstream).
function utf8DecodeStream(stream) {
	var algorithms = utf8DecoderAlgorithms();
	return streams.pipeThroughNewTransform(stream, algorithms.transform, algorithms.flush);
}
// A BlobPart's BufferSource is neither a SharedArrayBuffer nor a view on one
// (isSharedArrayBuffer, webmessaging.go). A SharedArrayBuffer matches none of
// the union's buffer types and becomes a string; a view on one converts to
// its typed array type, which throws.
// https://webidl.spec.whatwg.org/#es-union
var isSharedArrayBuffer = typeof internal.isSharedArrayBuffer === 'function' ? internal.isSharedArrayBuffer : function() { return false; };

var blobStates = new WeakMap();
var fileStates = new WeakMap();
var formDataStates = new WeakMap();

function convertNewlinesNative(s) {
	return s.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
}
function blobPartsToItems(parts) {
	if (parts === undefined) return [];
	if (parts === null || (typeof parts !== 'object' && typeof parts !== 'function')) {
		throw new TypeError("Failed to construct 'Blob': blobParts is not a sequence");
	}
	var iterMethod = parts[Symbol.iterator];
	if (iterMethod === undefined || iterMethod === null) {
		throw new TypeError("Failed to construct 'Blob': blobParts is not iterable");
	}
	if (typeof iterMethod !== 'function') throw new TypeError("Failed to construct 'Blob': blobParts iterator is not callable");
	var iterator = iterMethod.call(parts);
	if (iterator === null || (typeof iterator !== 'object' && typeof iterator !== 'function')) {
		throw new TypeError('Blob parts iterator is not an object');
	}
	var items = [];
	while (true) {
		var next = iterator.next();
		if (next === null || (typeof next !== 'object' && typeof next !== 'function')) {
			throw new TypeError('Blob parts iterator result is not an object');
		}
		if (next.done) break;
		var part = next.value;
		if (isSharedArrayBuffer(part)) {
			items.push({ string: usvString(part) });
		} else if (part instanceof ArrayBuffer) {
			items.push({ bytes: bytesFromArrayBuffer(part) });
		} else if (ArrayBuffer.isView(part)) {
			if (isSharedArrayBuffer(part.buffer)) {
				throw new TypeError("Failed to construct 'Blob': The provided ArrayBufferView value must not be shared.");
			}
			items.push({ bytes: bytesFromView(part) });
		} else if (blobStates.has(part)) {
			items.push({ bytes: blobStates.get(part).bytes });
		} else {
			items.push({ string: usvString(part) });
		}
	}
	return items;
}
function blobOptions(options, includeFileFields) {
	if (options === undefined || options === null) {
		return { endings: 'transparent', type: '', lastModified: undefined };
	}
	if (typeof options !== 'object' && typeof options !== 'function') {
		throw new TypeError("Failed to construct 'Blob': options is not an object");
	}
	var endingsValue = options.endings;
	var endings = endingsValue === undefined ? 'transparent' : webIDLString(endingsValue);
	if (endings !== 'transparent' && endings !== 'native') {
		throw new TypeError("Failed to construct 'Blob': invalid endings value");
	}
	var lastModified;
	if (includeFileFields) {
		lastModified = options.lastModified;
		if (lastModified !== undefined) lastModified = clampLongLong(lastModified);
	}
	var typeValue = options.type;
	var type = typeValue === undefined ? '' : normalizeBlobType(typeValue);
	return { endings: endings, type: type, lastModified: lastModified };
}
function makeBlobBytes(items, endings) {
	var chunks = [];
	for (var i = 0; i < items.length; i++) {
		if (items[i].bytes) chunks.push(items[i].bytes);
		else {
			var s = items[i].string;
			if (endings === 'native') s = convertNewlinesNative(s);
			chunks.push(utf8Encode(s));
		}
	}
	return concatBytes(chunks);
}
function createBlobState(object, parts, options, includeFileFields) {
	var items = blobPartsToItems(parts);
	var opts = blobOptions(options, includeFileFields);
	blobStates.set(object, {
		bytes: makeBlobBytes(items, opts.endings),
		type: opts.type
	});
	return opts;
}
function blobStateOf(object, operation) {
	var state = blobStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}

function Blob(blobParts, options) {
	if (!new.target) throw new TypeError("Failed to construct 'Blob': please use the 'new' operator");
	createBlobState(this, blobParts, options, false);
}
Blob.prototype = Object.create(Object.prototype);
defineClass('Blob', Blob, Blob.prototype, 0);

defineAccessor(Blob.prototype, 'size', function size() {
	return blobStateOf(this, 'Blob size getter').bytes.length;
});
defineAccessor(Blob.prototype, 'type', function type() {
	return blobStateOf(this, 'Blob type getter').type;
});
// Node's (lib/internal/blob.js).
defineInspect(Blob.prototype, {
	[customInspectSymbol](depth, options) {
		if (depth < 0)
			return this;

		var opts = {
			...options,
			depth: options.depth == null ? null : options.depth - 1,
		};

		return 'Blob ' + ramuneUtil.load().inspect({
			size: this.size,
			type: this.type,
		}, opts);
	}
});
defineMethod(Blob.prototype, 'slice', 0, function slice(start, end, contentType) {
	var state = blobStateOf(this, 'Blob slice');
	var size = state.bytes.length;
	var relativeStart;
	if (start === undefined) relativeStart = 0;
	else {
		start = clampLongLong(start);
		relativeStart = start < 0 ? Math.max(size + start, 0) : Math.min(start, size);
	}
	var relativeEnd;
	if (end === undefined) relativeEnd = size;
	else {
		end = clampLongLong(end);
		relativeEnd = end < 0 ? Math.max(size + end, 0) : Math.min(end, size);
	}
	var span = Math.max(relativeEnd - relativeStart, 0);
	var type = contentType === undefined ? '' : normalizeBlobType(contentType);
	var out = new Blob([], { type: type });
	blobStates.get(out).bytes = copyBytes(state.bytes.subarray(relativeStart, relativeStart + span));
	return out;
});
defineMethod(Blob.prototype, 'stream', 0, function stream() {
	// https://w3c.github.io/FileAPI/#blob-get-stream
	return streams.createBytesStream(blobStateOf(this, 'Blob stream').bytes);
});
defineMethod(Blob.prototype, 'text', 0, function text() {
	try {
		var state = blobStateOf(this, 'Blob text');
		return promiseResolve(utf8Decode(state.bytes));
	} catch (e) { return promiseReject(e); }
});
defineMethod(Blob.prototype, 'arrayBuffer', 0, function arrayBuffer() {
	try {
		var state = blobStateOf(this, 'Blob arrayBuffer');
		return promiseResolve(copyBytes(state.bytes).buffer);
	} catch (e) { return promiseReject(e); }
});
defineMethod(Blob.prototype, 'textStream', 0, function textStream() {
	// https://w3c.github.io/FileAPI/#text-stream-method-algo
	return utf8DecodeStream(streams.createBytesStream(blobStateOf(this, 'Blob textStream').bytes));
});
defineMethod(Blob.prototype, 'bytes', 0, function bytes() {
	try {
		var state = blobStateOf(this, 'Blob bytes');
		return promiseResolve(copyBytes(state.bytes));
	} catch (e) { return promiseReject(e); }
});

function File(fileBits, fileName, options) {
	if (!new.target) throw new TypeError("Failed to construct 'File': please use the 'new' operator");
	if (arguments.length < 2) throw new TypeError("Failed to construct 'File': 2 arguments required");
	var opts = createBlobState(this, fileBits, options, true);
	fileStates.set(this, {
		name: usvString(fileName),
		lastModified: opts.lastModified === undefined ? dateNow() : opts.lastModified
	});
}
File.prototype = Object.create(Blob.prototype);
defineClass('File', File, File.prototype, 2);
if (Object.setPrototypeOf) Object.setPrototypeOf(File, Blob);
defineAccessor(File.prototype, 'name', function name() {
	var state = fileStates.get(this);
	if (!state) throw new TypeError('File name getter called on an incompatible object');
	return state.name;
});
defineAccessor(File.prototype, 'lastModified', function lastModified() {
	var state = fileStates.get(this);
	if (!state) throw new TypeError('File lastModified getter called on an incompatible object');
	return state.lastModified;
});
// Node's (lib/internal/file.js).
defineInspect(File.prototype, {
	[customInspectSymbol](depth, options) {
		if (depth < 0)
			return this;

		var opts = {
			...options,
			depth: options.depth == null ? null : options.depth - 1,
		};

		var size = this.size;
		var type = this.type;
		var state = fileStates.get(this);
		if (!state) throw new TypeError('File inspect called on an incompatible object');
		return 'File ' + ramuneUtil.load().inspect({
			size: size,
			type: type,
			name: state.name,
			lastModified: state.lastModified,
		}, opts);
	}
});

function formDataStateOf(object, operation) {
	var state = formDataStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}
// A new File over the bytes of the Blob blob, with its type, named name and
// last modified at lastModified.
function fileFromBlob(blob, name, lastModified) {
	var state = blobStates.get(blob);
	var out = Object.create(File.prototype);
	blobStates.set(out, { bytes: state.bytes, type: state.type });
	fileStates.set(out, { name: name, lastModified: lastModified });
	return out;
}
// https://xhr.spec.whatwg.org/#create-an-entry: a Blob that is not a File
// becomes a File named "blob", and a filename makes a new File with that
// name; either represents the same bytes, and a File keeps its type and last
// modified time.
function convertFormDataValue(value, filename) {
	if (blobStates.has(value)) {
		var fileState = fileStates.get(value);
		if (filename !== undefined) {
			filename = usvString(filename);
			return fileFromBlob(value, filename, fileState ? fileState.lastModified : dateNow());
		}
		if (fileState) return value;
		return fileFromBlob(value, 'blob', dateNow());
	}
	if (filename !== undefined) {
		throw new TypeError('filename may only be supplied when the value is a Blob');
	}
	return usvString(value);
}
function formDataAppend(state, name, value, filename) {
	name = usvString(name);
	value = convertFormDataValue(value, filename);
	state.entries.push({ name: name, value: value });
}
function formDataSet(state, name, value, filename) {
	name = usvString(name);
	value = convertFormDataValue(value, filename);
	var found = false;
	var out = [];
	for (var i = 0; i < state.entries.length; i++) {
		var entry = state.entries[i];
		if (entry.name !== name) out.push(entry);
		else if (!found) {
			out.push({ name: name, value: value });
			found = true;
		}
	}
	if (!found) out.push({ name: name, value: value });
	state.entries = out;
}

function FormData(form, submitter) {
	if (!new.target) throw new TypeError("Failed to construct 'FormData': please use the 'new' operator");
	if (form !== undefined) throw new TypeError('FormData form construction is not supported in this runtime');
	formDataStates.set(this, { entries: [] });
}
FormData.prototype = Object.create(Object.prototype);
defineClass('FormData', FormData, FormData.prototype, 0);

// undici's (lib/web/fetch/formdata.js): the entries by name, a name's
// values as an array when there are more.
defineInspect(FormData.prototype, {
	[customInspectSymbol](depth, options) {
		var state = formDataStateOf(this, 'FormData inspect').entries.reduce(function(a, b) {
			if (a[b.name]) {
				if (Array.isArray(a[b.name])) {
					a[b.name].push(b.value);
				} else {
					a[b.name] = [a[b.name], b.value];
				}
			} else {
				a[b.name] = b.value;
			}

			return a;
		}, { __proto__: null });

		options.depth ??= depth;
		options.colors ??= true;

		var output = ramuneUtil.load().formatWithOptions(options, state);

		// remove [Object null prototype]
		return 'FormData ' + output.slice(output.indexOf(']') + 2);
	}
});
defineMethod(FormData.prototype, 'append', 2, function append(name, value, filename) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'append' on 'FormData': 2 arguments required");
	formDataAppend(formDataStateOf(this, 'FormData append'), name, value, filename);
});
defineMethod(FormData.prototype, 'delete', 1, function deleteEntry(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'delete' on 'FormData': 1 argument required");
	var state = formDataStateOf(this, 'FormData delete');
	name = usvString(name);
	state.entries = state.entries.filter(function(entry) { return entry.name !== name; });
});
defineMethod(FormData.prototype, 'get', 1, function get(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'get' on 'FormData': 1 argument required");
	var state = formDataStateOf(this, 'FormData get');
	name = usvString(name);
	for (var i = 0; i < state.entries.length; i++) {
		if (state.entries[i].name === name) return state.entries[i].value;
	}
	return null;
});
defineMethod(FormData.prototype, 'getAll', 1, function getAll(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'getAll' on 'FormData': 1 argument required");
	var state = formDataStateOf(this, 'FormData getAll');
	name = usvString(name);
	var out = [];
	for (var i = 0; i < state.entries.length; i++) {
		if (state.entries[i].name === name) out.push(state.entries[i].value);
	}
	return out;
});
defineMethod(FormData.prototype, 'has', 1, function has(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'has' on 'FormData': 1 argument required");
	var state = formDataStateOf(this, 'FormData has');
	name = usvString(name);
	for (var i = 0; i < state.entries.length; i++) {
		if (state.entries[i].name === name) return true;
	}
	return false;
});
defineMethod(FormData.prototype, 'set', 2, function set(name, value, filename) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'set' on 'FormData': 2 arguments required");
	formDataSet(formDataStateOf(this, 'FormData set'), name, value, filename);
});
defineMethod(FormData.prototype, 'forEach', 1, function forEach(callback, thisArg) {
	if (arguments.length < 1 || typeof callback !== 'function') throw new TypeError('FormData forEach requires a callable callback');
	var state = formDataStateOf(this, 'FormData forEach');
	for (var i = 0; i < state.entries.length; i++) {
		var entry = state.entries[i];
		callback.call(thisArg, entry.value, entry.name, this);
	}
});

var formDataIteratorStates = new WeakMap();
var formDataIteratorPrototype = Object.create(iteratorBase);
defineMethod(formDataIteratorPrototype, 'next', 0, function next() {
	var state = formDataIteratorStates.get(this);
	if (!state) throw new TypeError('FormData iterator next called on an incompatible object');
	var entries = formDataStateOf(state.formData, 'FormData iterator').entries;
	if (state.index >= entries.length) return { value: undefined, done: true };
	var entry = entries[state.index++];
	if (state.kind === 'keys') return { value: entry.name, done: false };
	if (state.kind === 'values') return { value: entry.value, done: false };
	return { value: [entry.name, entry.value], done: false };
});
Object.defineProperty(formDataIteratorPrototype, Symbol.iterator, {
	value: function() { return this; }, writable: true, enumerable: false, configurable: true
});
Object.defineProperty(formDataIteratorPrototype, Symbol.toStringTag, {
	value: 'FormData Iterator', writable: false, enumerable: false, configurable: true
});
function makeFormDataIterator(formData, kind) {
	var it = Object.create(formDataIteratorPrototype);
	formDataIteratorStates.set(it, { formData: formData, kind: kind, index: 0 });
	return it;
}
defineMethod(FormData.prototype, 'entries', 0, function entries() {
	formDataStateOf(this, 'FormData entries');
	return makeFormDataIterator(this, 'entries');
});
defineMethod(FormData.prototype, 'keys', 0, function keys() {
	formDataStateOf(this, 'FormData keys');
	return makeFormDataIterator(this, 'keys');
});
defineMethod(FormData.prototype, 'values', 0, function values() {
	formDataStateOf(this, 'FormData values');
	return makeFormDataIterator(this, 'values');
});
Object.defineProperty(FormData.prototype, Symbol.iterator, {
	value: FormData.prototype.entries, writable: true, enumerable: false, configurable: true
});

var CRLF_STRING = String.fromCharCode(0x0D, 0x0A);
var CRLF_BYTES = new Uint8Array([0x0D, 0x0A]);
// A CR not followed by LF, and an LF not preceded by CR, become CRLF.
function normalizeLineBreaks(s) {
	if (s.indexOf(String.fromCharCode(0x0D)) < 0 && s.indexOf(String.fromCharCode(0x0A)) < 0) return s;
	var out = '', start = 0;
	for (var i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c !== 0x0D && c !== 0x0A) continue;
		out += s.slice(start, i) + CRLF_STRING;
		if (c === 0x0D && s.charCodeAt(i + 1) === 0x0A) i++;
		start = i + 1;
	}
	return out + s.slice(start);
}
// Field names and filenames escape only LF, CR and the quotation mark.
function escapeMultipartName(s) {
	var out = '';
	for (var i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c === 0x0A) out += '%0A';
		else if (c === 0x0D) out += '%0D';
		else if (c === 0x22) out += '%22';
		else out += s.charAt(i);
	}
	return out;
}
// https://html.spec.whatwg.org/multipage/form-control-infrastructure.html#multipart/form-data-encoding-algorithm
function serializeFormData(formData, boundary) {
	var state = formDataStateOf(formData, 'serializeFormData');
	var chunks = [];
	for (var i = 0; i < state.entries.length; i++) {
		var entry = state.entries[i];
		var head = '--' + boundary + CRLF_STRING + 'Content-Disposition: form-data; name="' +
			escapeMultipartName(normalizeLineBreaks(entry.name)) + '"';
		var blobState = blobStates.get(entry.value);
		if (blobState) {
			var fileState = fileStates.get(entry.value);
			head += '; filename="' + escapeMultipartName(fileState ? fileState.name : 'blob') + '"' + CRLF_STRING +
				'Content-Type: ' + (blobState.type || 'application/octet-stream') + CRLF_STRING + CRLF_STRING;
			chunks.push(utf8Encode(head), blobState.bytes, CRLF_BYTES);
		} else {
			chunks.push(utf8Encode(head + CRLF_STRING + CRLF_STRING + normalizeLineBreaks(entry.value) + CRLF_STRING));
		}
	}
	// The close delimiter ends every body, an empty entry list included, as
	// in browsers: it keeps an empty FormData readable by formData(). WPT's
	// request-consume-empty and response-consume-empty expect "" instead,
	// with a FIXME that the expectation is unclear (wpt PR 3950).
	chunks.push(utf8Encode('--' + boundary + '--' + CRLF_STRING));
	return concatBytes(chunks);
}

internal.isBlob = function(value) { return blobStates.has(value); };
// cloneBlob is the structured clone of a Blob or File: a new object of the
// same interface over the same bytes, which no Blob ever changes or exposes.
internal.cloneBlob = function(value) {
	var state = blobStates.get(value);
	if (!state) return null;
	var fileState = fileStates.get(value);
	var out = Object.create(fileState ? File.prototype : Blob.prototype);
	blobStates.set(out, { bytes: state.bytes, type: state.type });
	if (fileState) fileStates.set(out, { name: fileState.name, lastModified: fileState.lastModified });
	return out;
};
internal.isFile = function(value) { return fileStates.has(value); };
internal.isFormData = function(value) { return formDataStates.has(value); };
internal.blobBytes = function(value) {
	var state = blobStates.get(value);
	return state ? state.bytes : null;
};
internal.blobType = function(value) {
	var state = blobStates.get(value);
	return state ? state.type : null;
};
internal.fileName = function(value) {
	var state = fileStates.get(value);
	return state ? state.name : null;
};
internal.formDataEntries = function(value) {
	var state = formDataStates.get(value);
	return state ? state.entries : null;
};
internal.serializeFormData = serializeFormData;
internal.utf8Encode = utf8Encode;
internal.utf8DecodeWithoutBOM = utf8DecodeWithoutBOM;
// A Blob over bytes with type exactly type, as Body's blob() makes it; the
// Blob takes the bytes, which must not change afterwards.
internal.createBlob = function(bytes, type) {
	var out = Object.create(Blob.prototype);
	blobStates.set(out, { bytes: bytes, type: type });
	return out;
};
// A File over bytes, as a multipart/form-data part makes it: name and type
// are taken as they are, and the File takes the bytes. Its last
// modification date is lastModified, or now when that is undefined.
internal.createFile = function(bytes, name, type, lastModified) {
	var out = Object.create(File.prototype);
	blobStates.set(out, { bytes: bytes, type: type });
	fileStates.set(out, { name: name, lastModified: lastModified === undefined ? dateNow() : lastModified });
	return out;
};
internal.fileLastModified = function(value) {
	var state = fileStates.get(value);
	return state ? state.lastModified : null;
};
// A FormData whose entry list is entries, a list of { name, value }.
internal.createFormData = function(entries) {
	var out = Object.create(FormData.prototype);
	formDataStates.set(out, { entries: entries });
	return out;
};
// --- Blob URLs (File API, "A URL for Blob and MediaSource reference") ---
// https://w3c.github.io/FileAPI/#url

// The blob URL store: the blob URL entries by URL. An entry holds the Blob a
// URL names; the environment that made it is the Runtime's only one. An entry
// stays until its URL is revoked or the Runtime closes.
var blobURLStore = new Map();
var generateUUID = globalThis.__go_blob_url_uuid;

// https://w3c.github.io/FileAPI/#unicodeBlobURL: "blob:", the serialization
// of the environment's origin, "/" and a UUID. For an opaque origin, which
// serializes as "null", the value is the implementation's to choose; Ramune
// keeps "null", as browsers do.
function generateBlobURL() {
	return 'blob:' + internal.environmentOrigin() + '/' + generateUUID();
}

// https://w3c.github.io/FileAPI/#blob-url-resolve: the entry of the URL
// record url, whose scheme is "blob", or null. The store's keys have no
// fragment, and a fragment does not change what a URL names.
function resolveBlobURL(url) {
	var key = url.fragment === null ? url.href : url.href.slice(0, url.href.length - url.fragment.length - 1);
	var entry = blobURLStore.get(key);
	return entry === undefined ? null : entry;
}

// With NodeCompat, URL.createObjectURL and URL.revokeObjectURL throw the
// errors of Node's (internal.nodeErrorOr, weburl_bindings.go): Node's
// createObjectURL counts no arguments, it validates the Blob.
function createObjectURL(obj) {
	// (Blob or MediaSource) obj: a Runtime has no MediaSource.
	if (!blobStates.has(obj)) {
		throw internal.nodeErrorOr('ERR_INVALID_ARG_TYPE', ['obj', 'Blob', obj], arguments.length === 0 ?
			new TypeError("Failed to execute 'createObjectURL' on 'URL': 1 argument required, but only 0 present.") :
			new TypeError("Failed to execute 'createObjectURL' on 'URL': parameter 1 is not of type 'Blob'."));
	}
	var url = generateBlobURL();
	blobURLStore.set(url, { object: obj });
	return url;
}

function revokeObjectURL(url) {
	if (arguments.length === 0) throw internal.nodeErrorOr('ERR_MISSING_ARGS', ['url'], new TypeError("Failed to execute 'revokeObjectURL' on 'URL': 1 argument required, but only 0 present."));
	var urlRecord = internal.parseURL(webIDLString(url), null);
	if (urlRecord === null || urlRecord.scheme !== 'blob') return;
	if (resolveBlobURL(urlRecord) === null) return;
	// "Remove an entry from the Blob URL Store for url" removes the entry of
	// the URL as it is, its fragment included: a URL with a fragment revokes
	// nothing.
	blobURLStore.delete(urlRecord.href);
}

defineMethod(URL, 'createObjectURL', 1, createObjectURL);
defineMethod(URL, 'revokeObjectURL', 1, revokeObjectURL);
internal.resolveBlobURL = resolveBlobURL;

internal.utf8Decode = utf8Decode;
internal.utf8DecodeStream = utf8DecodeStream;
internal.copyBytes = copyBytes;
internal.concatBytes = concatBytes;
internal.usvString = usvString;
internal.webIDLString = webIDLString;
internal.asciiLower = asciiLower;
internal.defineGlobal = defineGlobal;
internal.defineMethod = defineMethod;
internal.defineAccessor = defineAccessor;
internal.defineClass = defineClass;
internal.defineInspect = defineInspect;
internal.customInspectSymbol = customInspectSymbol;
internal.iteratorBase = iteratorBase;
internal.objectToString = objectToString;
})();
`
}

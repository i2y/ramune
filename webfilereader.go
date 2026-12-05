package ramune

// installFileReader installs the File API's FileReader. It runs after
// installWebFetch, whose MIME type parser readAsText() reads a Blob's charset
// with, and fires the ProgressEvents of webevents.
func (r *Runtime) installFileReader() error {
	return r.execLocked(fileReaderJSSource)
}

// fileReaderJSSource is FileReader, from the File API's "Reading data":
// https://w3c.github.io/FileAPI/#reading-data-section. FileReaderSync is for
// workers that may block, which a Runtime's are not.
const fileReaderJSSource = `
(function() {
'use strict';

var internal = globalThis.__ramuneWebInternal;
var webEvents = globalThis.__webEvents;
if (!internal || !internal.parseMIMEType || !webEvents || typeof globalThis.ProgressEvent !== 'function' ||
		typeof globalThis.__go_webenc_label !== 'function') {
	throw new Error('webevents, webencoding, webfile and webfetch must be installed before FileReader');
}
if (globalThis.FileReader) return;

var EventTargetConstructor = globalThis.EventTarget;
var ProgressEventConstructor = globalThis.ProgressEvent;
var TextDecoderConstructor = globalThis.TextDecoder;
var textDecoderDecode = TextDecoderConstructor.prototype.decode;
var callFunction = Function.prototype.call.bind(Function.prototype.call);
var reflectApply = Reflect.apply;
var typedArraySubarray = Object.getPrototypeOf(Uint8Array.prototype).subarray;
var fromCharCode = String.fromCharCode;
var webEncodingLabel = globalThis.__go_webenc_label;
var parseMIMEType = internal.parseMIMEType;
var mimeParameter = internal.mimeParameter;
var base64Digits = internal.utf8Encode('ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/');
var EMPTY = 0, LOADING = 1, DONE = 2;
var fileReaderStates = new WeakMap();

function fileReaderStateOf(object, operation) {
	var state = fileReaderStates.get(object);
	if (!state) throw new TypeError("Failed to execute '" + operation + "' on 'FileReader': Illegal invocation");
	return state;
}

// A progress event neither bubbles nor can be canceled. It carries the read's
// progress, as browsers fire it.
function progressEvent(type, read) {
	var init = Object.create(null);
	init.lengthComputable = true;
	init.loaded = read.loaded;
	init.total = read.total;
	return new ProgressEventConstructor(type, init);
}
// Firing a progress event from a task of the read: steps that pause after
// each listener (see webevents' dispatchSteps).
function fireProgressEventSteps(reader, type, read) {
	return webEvents.dispatchSteps(reader, progressEvent(type, read), true);
}

// The bytes as a string of the code points of the same values.
function binaryString(bytes) {
	var out = '';
	for (var i = 0; i < bytes.length; i += 0x8000) {
		out += reflectApply(fromCharCode, null, callFunction(typedArraySubarray, bytes, i, i + 0x8000));
	}
	return out;
}

// Infra's forgiving-base64 encode.
function base64Encode(bytes) {
	var n = bytes.length;
	var out = new Uint8Array(Math.ceil(n / 3) * 4);
	var i = 0, j = 0, v;
	for (; i + 2 < n; i += 3) {
		v = bytes[i] << 16 | bytes[i + 1] << 8 | bytes[i + 2];
		out[j++] = base64Digits[v >> 18];
		out[j++] = base64Digits[v >> 12 & 63];
		out[j++] = base64Digits[v >> 6 & 63];
		out[j++] = base64Digits[v & 63];
	}
	if (i < n) {
		v = bytes[i] << 16 | (i + 1 < n ? bytes[i + 1] << 8 : 0);
		out[j++] = base64Digits[v >> 18];
		out[j++] = base64Digits[v >> 12 & 63];
		out[j++] = i + 1 < n ? base64Digits[v >> 6 & 63] : 0x3D;
		out[j++] = 0x3D;
	}
	return internal.utf8DecodeWithoutBOM(out);
}

// The Encoding Standard's "get an encoding": the encoding a label names, or
// null.
function encodingForLabel(label) {
	return webEncodingLabel(label) || null;
}

// The Encoding Standard's "decode": a byte order mark picks the encoding over
// the fallback, and the decoder for it drops the mark.
function decodeText(bytes, fallback) {
	var encoding = fallback;
	if (bytes.length >= 3 && bytes[0] === 0xEF && bytes[1] === 0xBB && bytes[2] === 0xBF) encoding = 'utf-8';
	else if (bytes.length >= 2 && bytes[0] === 0xFE && bytes[1] === 0xFF) encoding = 'utf-16be';
	else if (bytes.length >= 2 && bytes[0] === 0xFF && bytes[1] === 0xFE) encoding = 'utf-16le';
	// The replacement decoder gives one replacement character for any input.
	if (encoding === 'replacement') return bytes.length === 0 ? '' : fromCharCode(0xFFFD);
	return callFunction(textDecoderDecode, new TextDecoderConstructor(encoding), bytes);
}

// The File API's "package data": the result of a read.
function packageData(bytes, type, mimeType, encodingName) {
	if (type === 'DataURL') {
		// The File API leaves the media type out for a Blob without a type;
		// browsers give application/octet-stream, as WPT expects.
		return 'data:' + (mimeType === '' ? 'application/octet-stream' : mimeType) + ';base64,' + base64Encode(bytes);
	}
	if (type === 'Text') {
		var encoding = encodingName === undefined ? null : encodingForLabel(encodingName);
		if (encoding === null && mimeType !== '') {
			var parsed = parseMIMEType(mimeType);
			var charset = parsed === null ? null : mimeParameter(parsed, 'charset');
			if (charset !== null) encoding = encodingForLabel(charset);
		}
		return decodeText(bytes, encoding === null ? 'utf-8' : encoding);
	}
	if (type === 'ArrayBuffer') return internal.copyBytes(bytes).buffer;
	return binaryString(bytes);
}

// The File API's read operation. A Blob's bytes are all in memory, so its
// stream gives them in one chunk, and the steps queue a task for each step a
// script can see: loadstart once the first read is done, progress once the
// chunk is in, then the end of the read. abort() takes a read's tasks off the
// queue: they find the reader on another read, or on none. The tasks fire
// their events as steps, so that the microtasks a listener queues run before
// the next listener, or the next event of the task, as in a browser.
function readOperation(reader, state, blob, type, encodingName, operation) {
	if (state.readyState === LOADING) {
		throw webEvents.invalidStateError("Failed to execute '" + operation + "' on 'FileReader': The object is already busy reading Blobs.");
	}
	state.readyState = LOADING;
	state.result = null;
	state.error = null;
	var bytes = internal.blobBytes(blob);
	var mimeType = internal.blobType(blob);
	var read = { loaded: 0, total: bytes.length };
	state.read = read;
	webEvents.queueSteps(function* () {
		if (state.read === read) yield* fireProgressEventSteps(reader, 'loadstart', read);
	});
	if (bytes.length > 0) {
		webEvents.queueSteps(function* () {
			if (state.read !== read) return;
			read.loaded = bytes.length;
			yield* fireProgressEventSteps(reader, 'progress', read);
		});
	}
	webEvents.queueSteps(function* () {
		if (state.read !== read) return;
		state.read = null;
		state.readyState = DONE;
		var result, failure = null;
		try {
			result = packageData(bytes, type, mimeType, encodingName);
		} catch (e) {
			failure = { error: e };
		}
		if (failure !== null) {
			state.error = failure.error;
			yield* fireProgressEventSteps(reader, 'error', read);
		} else {
			state.result = result;
			yield* fireProgressEventSteps(reader, 'load', read);
		}
		// A handler of load or error that started another read gets that
		// read's loadend instead.
		if (state.readyState !== LOADING) yield* fireProgressEventSteps(reader, 'loadend', read);
	});
}

function startRead(reader, args, operation, type) {
	var state = fileReaderStateOf(reader, operation);
	if (args.length === 0) {
		throw new TypeError("Failed to execute '" + operation + "' on 'FileReader': 1 argument required, but only 0 present.");
	}
	var blob = args[0];
	if (!internal.isBlob(blob)) {
		throw new TypeError("Failed to execute '" + operation + "' on 'FileReader': parameter 1 is not of type 'Blob'.");
	}
	var encodingName;
	if (type === 'Text' && args.length > 1 && args[1] !== undefined) encodingName = internal.webIDLString(args[1]);
	readOperation(reader, state, blob, type, encodingName, operation);
}

class FileReader extends EventTargetConstructor {
	constructor() {
		super();
		fileReaderStates.set(this, { readyState: EMPTY, result: null, error: null, read: null });
	}
	readAsArrayBuffer(blob) { startRead(this, arguments, 'readAsArrayBuffer', 'ArrayBuffer'); }
	readAsBinaryString(blob) { startRead(this, arguments, 'readAsBinaryString', 'BinaryString'); }
	readAsText(blob, encoding) { startRead(this, arguments, 'readAsText', 'Text'); }
	readAsDataURL(blob) { startRead(this, arguments, 'readAsDataURL', 'DataURL'); }
	abort() {
		var state = fileReaderStateOf(this, 'abort');
		if (state.readyState === EMPTY || state.readyState === DONE) {
			state.result = null;
			return;
		}
		var read = state.read;
		state.readyState = DONE;
		state.result = null;
		state.read = null;
		webEvents.dispatchEvent(this, progressEvent('abort', read), true);
		if (state.readyState !== LOADING) webEvents.dispatchEvent(this, progressEvent('loadend', read), true);
	}
	get readyState() { return fileReaderStateOf(this, 'readyState').readyState; }
	get result() { return fileReaderStateOf(this, 'result').result; }
	get error() { return fileReaderStateOf(this, 'error').error; }
}

var proto = FileReader.prototype;
[['readAsArrayBuffer', 1], ['readAsBinaryString', 1], ['readAsText', 1], ['readAsDataURL', 1], ['abort', 0]].forEach(function(pair) {
	internal.defineMethod(proto, pair[0], pair[1], proto[pair[0]]);
});
['readyState', 'result', 'error'].forEach(function(name) {
	internal.defineAccessor(proto, name, Object.getOwnPropertyDescriptor(proto, name).get);
});
[['EMPTY', EMPTY], ['LOADING', LOADING], ['DONE', DONE]].forEach(function(pair) {
	var constant = { value: pair[1], writable: false, enumerable: true, configurable: false };
	Object.defineProperty(FileReader, pair[0], constant);
	Object.defineProperty(proto, pair[0], constant);
});
['loadstart', 'progress', 'load', 'abort', 'error', 'loadend'].forEach(function(type) {
	webEvents.defineEventHandlerAttribute(proto, type, 'on' + type);
});
Object.defineProperty(proto, Symbol.toStringTag, { value: 'FileReader', writable: false, enumerable: false, configurable: true });
internal.defineGlobal('FileReader', FileReader);
})();
`

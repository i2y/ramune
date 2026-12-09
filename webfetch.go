package ramune

import "crypto/rand"

// installWebFetch installs WHATWG-fetch Headers, Request, Response, and the
// Body mixin. It expects installWebFile to have installed the shared internal
// helper object first.
func (r *Runtime) installWebFetch() error {
	if err := r.registerFuncLocked("__go_form_boundary", func(args []any) (any, error) {
		return newFormBoundary(), nil
	}); err != nil {
		return err
	}
	return r.execLocked(webFetchJSSource())
}

// newFormBoundary returns a multipart/form-data boundary string with about
// 140 bits from crypto/rand, so that no body part contains it by chance or
// by design. https://andreubotella.github.io/multipart-form-data/#multipart-form-data-boundary
func newFormBoundary() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var random [24]byte
	_, _ = rand.Read(random[:])
	out := []byte("----RamuneFormBoundary")
	for _, b := range random {
		out = append(out, alphabet[int(b)%len(alphabet)])
	}
	return string(out)
}

func webFetchJSSource() string {
	return `
(function() {
'use strict';

var internal = globalThis.__ramuneWebInternal;
if (!internal) throw new Error('webfile must be installed before webfetch');
if (globalThis.Headers && globalThis.Request && globalThis.Response) return;
// The URL parser, without the URL object (see weburl_bindings.go).
var parseURL = internal.parseURL;
if (typeof parseURL !== 'function') throw new Error('URL must be installed before webfetch');

var defineGlobal = internal.defineGlobal;
var defineMethod = internal.defineMethod;
var defineAccessor = internal.defineAccessor;
var defineClass = internal.defineClass;
var defineInspect = internal.defineInspect;
var customInspectSymbol = internal.customInspectSymbol;
// Node's util.inspect and formatWithOptions, which undici's inspect.custom
// methods call (the inspect module loads on first use).
var ramuneUtil = globalThis.__ramuneUtil;
var utf8Encode = internal.utf8Encode;
var utf8Decode = internal.utf8Decode;
var copyBytes = internal.copyBytes;
var concatBytes = internal.concatBytes;
var usvString = internal.usvString;
var webIDLString = internal.webIDLString;
var asciiLower = internal.asciiLower;
var iteratorBase = internal.iteratorBase;
var streams = internal.streams;
if (!streams) throw new Error('Web Streams must be installed before webfetch');
var callFunction = Function.prototype.call.bind(Function.prototype.call);
var jsonStringify = JSON.stringify;
var newFormBoundary = globalThis.__go_form_boundary;
var utf8DecodeWithoutBOM = internal.utf8DecodeWithoutBOM;
var utf8DecodeStream = internal.utf8DecodeStream;
// The realm's Promise, captured before user code runs.
var PromiseConstructor = Promise;
var promiseResolve = Promise.resolve.bind(Promise);
var promiseReject = Promise.reject.bind(Promise);

// https://webidl.spec.whatwg.org/#es-ByteString
function byteString(value) {
	if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	var s = String(value);
	for (var i = 0; i < s.length; i++) {
		if (s.charCodeAt(i) > 0xff) throw new TypeError('ByteString conversion failed');
	}
	return s;
}
function isTokenCharCode(c) {
	if ((c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122)) return true;
	return c === 33 || c === 35 || c === 36 || c === 37 || c === 38 || c === 39 ||
		c === 42 || c === 43 || c === 45 || c === 46 || c === 94 || c === 95 ||
		c === 96 || c === 124 || c === 126;
}
function headerName(value) {
	var s = byteString(value);
	if (s.length === 0) throw new TypeError('Invalid header name');
	for (var i = 0; i < s.length; i++) {
		if (!isTokenCharCode(s.charCodeAt(i))) throw new TypeError('Invalid header name');
	}
	return asciiLower(s);
}
function headerValue(value) {
	var s = byteString(value);
	var start = 0, end = s.length;
	while (start < end) {
		var cs = s.charCodeAt(start);
		if (cs !== 9 && cs !== 10 && cs !== 13 && cs !== 32) break;
		start++;
	}
	while (end > start) {
		var ce = s.charCodeAt(end - 1);
		if (ce !== 9 && ce !== 10 && ce !== 13 && ce !== 32) break;
		end--;
	}
	s = s.slice(start, end);
	for (var i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (c === 0 || c === 10 || c === 13) throw new TypeError('Invalid header value');
	}
	return s;
}

var headerStates = new WeakMap();
function headerStateOf(object, operation) {
	var state = headerStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}
function safeListByte(c) {
	return (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) ||
		c === 32 || c === 42 || c === 44 || c === 45 || c === 46 || c === 59 || c === 61;
}
// https://fetch.spec.whatwg.org/#cors-unsafe-request-header-byte
function isCORSUnsafeRequestHeaderByte(c) {
	return (c < 0x20 && c !== 0x09) || c === 0x22 || c === 0x28 || c === 0x29 || c === 0x3A ||
		c === 0x3C || c === 0x3E || c === 0x3F || c === 0x40 || c === 0x5B || c === 0x5C ||
		c === 0x5D || c === 0x7B || c === 0x7D || c === 0x7F;
}
function someCharCode(s, predicate) {
	for (var i = 0; i < s.length; i++) {
		if (predicate(s.charCodeAt(i))) return true;
	}
	return false;
}
// https://fetch.spec.whatwg.org/#no-cors-safelisted-request-header
function isNoCORSSafelistedRequestHeader(name, value) {
	if (value.length > 128) return false;
	if (name === 'accept') return !someCharCode(value, isCORSUnsafeRequestHeaderByte);
	if (name === 'accept-language' || name === 'content-language') {
		return !someCharCode(value, function(c) { return !safeListByte(c); });
	}
	if (name === 'content-type') {
		if (someCharCode(value, isCORSUnsafeRequestHeaderByte)) return false;
		var mimeType = parseMIMEType(value);
		if (mimeType === null) return false;
		var essence = mimeEssence(mimeType);
		return essence === 'application/x-www-form-urlencoded' || essence === 'multipart/form-data' || essence === 'text/plain';
	}
	return false;
}
// Appending checks the value the header would combine to; setting, the value.
function corsSafelisted(state, name, value, replacing) {
	var temporaryValue = value;
	if (!replacing) {
		var existing = headerListGet(state, name);
		if (existing !== null) temporaryValue = existing + ', ' + value;
	}
	return isNoCORSSafelistedRequestHeader(name, temporaryValue);
}
function mutationAllowed(state, name, value, replacing) {
	if (state.guard === 'immutable') throw new TypeError('Headers are immutable');
	if (state.guard === 'request-no-cors') return corsSafelisted(state, name, value, replacing);
	// Server runtimes intentionally expose Set-Cookie and do not impose the
	// browser-only forbidden header name filtering for request/response guards.
	return true;
}
function appendHeader(state, name, value, skipGuard) {
	if (!skipGuard && !mutationAllowed(state, name, value, false)) return;
	state.list.push([name, value]);
}
// The WebIDL conversion of a HeadersInit, (sequence<sequence<ByteString>> or
// record<ByteString, ByteString>), to { sequence, list } with the converted
// entries in list. https://webidl.spec.whatwg.org/#es-union
function convertHeadersInit(init) {
	if (init === null || (typeof init !== 'object' && typeof init !== 'function')) {
		throw new TypeError('HeadersInit is not an object');
	}
	var list = [];
	var iteratorMethod = init[Symbol.iterator];
	if (iteratorMethod !== undefined && iteratorMethod !== null) {
		if (typeof iteratorMethod !== 'function') throw new TypeError('The HeadersInit iterator is not callable');
		iterateSequence(init, iteratorMethod, function(entry) { list.push(byteStringSequence(entry)); });
		return { sequence: true, list: list };
	}
	var keys = Reflect.ownKeys(init);
	for (var i = 0; i < keys.length; i++) {
		var key = keys[i];
		var desc = Reflect.getOwnPropertyDescriptor(init, key);
		if (desc === undefined || !desc.enumerable) continue;
		var typedKey = byteString(key);
		list.push([typedKey, byteString(init[key])]);
	}
	return { sequence: false, list: list };
}
// https://webidl.spec.whatwg.org/#create-sequence-from-iterable
function iterateSequence(object, method, each) {
	var iterator = callFunction(method, object);
	if (iterator === null || (typeof iterator !== 'object' && typeof iterator !== 'function')) {
		throw new TypeError('The iterator is not an object');
	}
	var next = iterator.next;
	while (true) {
		var result = callFunction(next, iterator);
		if (result === null || (typeof result !== 'object' && typeof result !== 'function')) {
			throw new TypeError('The iterator result is not an object');
		}
		if (result.done) return;
		each(result.value);
	}
}
function byteStringSequence(value) {
	if (value === null || (typeof value !== 'object' && typeof value !== 'function')) {
		throw new TypeError('A HeadersInit entry is not a sequence');
	}
	var method = value[Symbol.iterator];
	if (typeof method !== 'function') throw new TypeError('A HeadersInit entry is not iterable');
	var out = [];
	iterateSequence(value, method, function(item) { out.push(byteString(item)); });
	return out;
}
// https://fetch.spec.whatwg.org/#concept-headers-fill
function fillHeaders(state, converted) {
	var list = converted.list;
	for (var i = 0; i < list.length; i++) {
		if (converted.sequence && list[i].length !== 2) throw new TypeError('A HeadersInit entry must have exactly two items');
		appendHeader(state, headerName(list[i][0]), headerValue(list[i][1]), false);
	}
}
function sortedHeaderEntries(state) {
	var names = [], seen = Object.create(null), i;
	for (i = 0; i < state.list.length; i++) {
		var n = state.list[i][0];
		if (!seen[n]) { seen[n] = true; names.push(n); }
	}
	names.sort();
	var out = [];
	for (var ni = 0; ni < names.length; ni++) {
		var name = names[ni], values = [];
		for (i = 0; i < state.list.length; i++) {
			if (state.list[i][0] === name) values.push(state.list[i][1]);
		}
		if (name === 'set-cookie') {
			for (i = 0; i < values.length; i++) out.push([name, values[i]]);
		} else {
			out.push([name, values.join(', ')]);
		}
	}
	return out;
}

function Headers(init) {
	if (!new.target) throw new TypeError("Failed to construct 'Headers': please use the 'new' operator");
	var converted = init === undefined ? null : convertHeadersInit(init);
	var state = { list: [], guard: 'none' };
	headerStates.set(this, state);
	if (converted !== null) fillHeaders(state, converted);
}
Headers.prototype = Object.create(Object.prototype);
defineClass('Headers', Headers, Headers.prototype, 0);

// undici's (lib/web/fetch/headers.js): its header map's entries, one per
// name at the place of the name's first header, the values combined as
// undici's append combines them.
defineInspect(Headers.prototype, {
	[customInspectSymbol](depth, options) {
		var list = headerStateOf(this, 'Headers inspect').list;
		var entries = {};
		for (var i = 0; i < list.length; i++) {
			var name = list[i][0], value = list[i][1];
			if (Object.prototype.hasOwnProperty.call(entries, name)) {
				value = entries[name] + (name === 'cookie' ? '; ' : ', ') + value;
			}
			// undici's setHeader: a __proto__ header is an own property.
			Object.defineProperty(entries, name, { value: value, enumerable: true, configurable: true, writable: true });
		}

		options.depth ??= depth;

		return 'Headers ' + ramuneUtil.load().formatWithOptions(options, entries);
	}
});
defineMethod(Headers.prototype, 'append', 2, function append(name, value) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'append' on 'Headers': 2 arguments required");
	var state = headerStateOf(this, 'Headers append');
	name = headerName(name);
	value = headerValue(value);
	appendHeader(state, name, value, false);
});
defineMethod(Headers.prototype, 'delete', 1, function deleteEntry(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'delete' on 'Headers': 1 argument required");
	var state = headerStateOf(this, 'Headers delete');
	name = headerName(name);
	if (state.guard === 'immutable') throw new TypeError('Headers are immutable');
	// A no-CORS-safelisted or privileged no-CORS request-header name.
	if (state.guard === 'request-no-cors') {
		if (name !== 'accept' && name !== 'accept-language' && name !== 'content-language' && name !== 'content-type' && name !== 'range') return;
	}
	state.list = state.list.filter(function(entry) { return entry[0] !== name; });
});
defineMethod(Headers.prototype, 'get', 1, function get(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'get' on 'Headers': 1 argument required");
	var state = headerStateOf(this, 'Headers get');
	name = headerName(name);
	var values = [];
	for (var i = 0; i < state.list.length; i++) {
		if (state.list[i][0] === name) values.push(state.list[i][1]);
	}
	return values.length ? values.join(', ') : null;
});
defineMethod(Headers.prototype, 'getSetCookie', 0, function getSetCookie() {
	var state = headerStateOf(this, 'Headers getSetCookie');
	var out = [];
	for (var i = 0; i < state.list.length; i++) {
		if (state.list[i][0] === 'set-cookie') out.push(state.list[i][1]);
	}
	return out;
});
defineMethod(Headers.prototype, 'has', 1, function has(name) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'has' on 'Headers': 1 argument required");
	var state = headerStateOf(this, 'Headers has');
	name = headerName(name);
	for (var i = 0; i < state.list.length; i++) {
		if (state.list[i][0] === name) return true;
	}
	return false;
});
defineMethod(Headers.prototype, 'set', 2, function set(name, value) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'set' on 'Headers': 2 arguments required");
	var state = headerStateOf(this, 'Headers set');
	name = headerName(name);
	value = headerValue(value);
	if (!mutationAllowed(state, name, value, true)) return;
	var out = [], inserted = false;
	for (var i = 0; i < state.list.length; i++) {
		var entry = state.list[i];
		if (entry[0] !== name) out.push(entry);
		else if (!inserted) {
			out.push([name, value]);
			inserted = true;
		}
	}
	if (!inserted) out.push([name, value]);
	state.list = out;
});
defineMethod(Headers.prototype, 'forEach', 1, function forEach(callback, thisArg) {
	if (arguments.length < 1 || typeof callback !== 'function') throw new TypeError('Headers forEach requires a callable callback');
	var state = headerStateOf(this, 'Headers forEach');
	var entries = sortedHeaderEntries(state);
	for (var i = 0; i < entries.length; i++) {
		callback.call(thisArg, entries[i][1], entries[i][0], this);
	}
});

var headersIteratorStates = new WeakMap();
var headersIteratorPrototype = Object.create(iteratorBase);
defineMethod(headersIteratorPrototype, 'next', 0, function next() {
	var it = headersIteratorStates.get(this);
	if (!it) throw new TypeError('Headers iterator next called on an incompatible object');
	var entries = sortedHeaderEntries(headerStateOf(it.headers, 'Headers iterator'));
	if (it.index >= entries.length) return { value: undefined, done: true };
	var entry = entries[it.index++];
	if (it.kind === 'keys') return { value: entry[0], done: false };
	if (it.kind === 'values') return { value: entry[1], done: false };
	return { value: [entry[0], entry[1]], done: false };
});
Object.defineProperty(headersIteratorPrototype, Symbol.iterator, {
	value: function() { return this; }, writable: true, enumerable: false, configurable: true
});
Object.defineProperty(headersIteratorPrototype, Symbol.toStringTag, {
	value: 'Headers Iterator', writable: false, enumerable: false, configurable: true
});
function makeHeadersIterator(headers, kind) {
	var it = Object.create(headersIteratorPrototype);
	headersIteratorStates.set(it, { headers: headers, kind: kind, index: 0 });
	return it;
}
defineMethod(Headers.prototype, 'entries', 0, function entries() {
	headerStateOf(this, 'Headers entries');
	return makeHeadersIterator(this, 'entries');
});
defineMethod(Headers.prototype, 'keys', 0, function keys() {
	headerStateOf(this, 'Headers keys');
	return makeHeadersIterator(this, 'keys');
});
defineMethod(Headers.prototype, 'values', 0, function values() {
	headerStateOf(this, 'Headers values');
	return makeHeadersIterator(this, 'values');
});
Object.defineProperty(Headers.prototype, Symbol.iterator, {
	value: Headers.prototype.entries, writable: true, enumerable: false, configurable: true
});

// A new Headers object with source's guard and a copy of its header list, as
// a cloned request or response has: the list is copied as is, so the clone of
// an immutable list (a fetch() response's) works
// (https://fetch.spec.whatwg.org/#concept-response-clone).
function cloneHeaders(source) {
	var out = new Headers();
	var outState = headerStates.get(out);
	var srcState = headerStateOf(source, 'clone headers');
	for (var i = 0; i < srcState.list.length; i++) {
		outState.list.push([srcState.list[i][0], srcState.list[i][1]]);
	}
	outState.guard = srcState.guard;
	return out;
}
// A new Headers object with guard, to which each header of source's header
// list is appended; the guard can refuse a header (step 33 of the Request
// constructor).
function appendHeadersWithGuard(source, guard) {
	var out = new Headers();
	var outState = headerStates.get(out);
	var srcState = headerStateOf(source, 'copy headers');
	outState.guard = guard;
	for (var i = 0; i < srcState.list.length; i++) {
		appendHeader(outState, srcState.list[i][0], srcState.list[i][1], false);
	}
	return out;
}

// --- Body mixin internals ---

var bodyStates = new WeakMap();
function bodyStateOf(object, operation) {
	var state = bodyStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}
// A body state is { present, text, bytes, stream, disturbed, consumerReader,
// fileObj }. A body made from a string keeps the string (text) and makes its
// UTF-8 bytes only when something needs them; a body made from bytes keeps
// the bytes. The stream is made on demand from the buffered content, or is
// the ReadableStream the body was made from.
function noBody() {
	return { present: false, text: null, bytes: null, stream: null, disturbed: false, consumerReader: null, fileObj: null };
}
function textBody(text) {
	return { present: true, text: text, bytes: null, stream: null, disturbed: false, consumerReader: null, fileObj: null };
}
function bytesBody(bytes) {
	return { present: true, text: null, bytes: bytes, stream: null, disturbed: false, consumerReader: null, fileObj: null };
}
function streamBody(stream) {
	return { present: true, text: null, bytes: null, stream: stream, disturbed: false, consumerReader: null, fileObj: null };
}
// A copy of a buffered body; text and bytes are immutable, so they are shared.
function bufferedBodyCopy(state) {
	var copy = noBody();
	copy.present = true;
	copy.text = state.text;
	copy.bytes = state.bytes;
	return copy;
}
function isBuffered(state) {
	return state.text !== null || state.bytes !== null;
}
function bufferedBytes(state) {
	if (state.bytes === null) state.bytes = utf8Encode(state.text);
	return state.bytes;
}
function streamIsDisturbed(stream) {
	return !!(stream && streams.isDisturbed(stream));
}
function streamIsLockedOrDisturbed(stream) {
	return !!(stream && (streams.isDisturbed(stream) || streams.isLocked(stream)));
}
// BufferSource conversion with the built-in accessors, kept before user code
// runs: a BufferSource is an ArrayBuffer or a view on one, not a
// SharedArrayBuffer. https://webidl.spec.whatwg.org/#BufferSource
// NodeCompat's SharedArrayBuffers on JavaScriptCore (sharedbuf_jsc.go) pass
// ArrayBuffer's brand check; isSharedArrayBuffer (webmessaging.go) tells
// them apart.
var bufferSourceView = ` + bufferSourceViewJS + `;
var isSharedArrayBuffer = typeof internal.isSharedArrayBuffer === 'function' ? internal.isSharedArrayBuffer : function() { return false; };
var arrayBufferByteLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
var typedArrayName = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), Symbol.toStringTag).get;
var typedArrayBuffer = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), 'buffer').get;
var dataViewBuffer = Object.getOwnPropertyDescriptor(DataView.prototype, 'buffer').get;
var isView = ArrayBuffer.isView;
function isArrayBuffer(value) {
	try { callFunction(arrayBufferByteLength, value); } catch (e) { return false; }
	return !isSharedArrayBuffer(value);
}
// The buffer a typed array or a DataView views. The toStringTag accessor
// returns undefined for anything but a typed array, so telling them apart
// throws no exception.
function viewedBuffer(view) {
	return callFunction(typedArrayName, view) !== undefined ? callFunction(typedArrayBuffer, view) : callFunction(dataViewBuffer, view);
}
function BufferSourceBytes(bytes) {
	this.bytes = bytes;
}
function isBunFile(value) {
	return typeof value === 'object' && value !== null && typeof value._path === 'string';
}
// The WebIDL conversion of a BodyInit, (ReadableStream or Blob or BufferSource
// or FormData or URLSearchParams or USVString): platform objects stay as they
// are, a BufferSource becomes a copy of its bytes and anything else a string.
// Bun.file() objects, which are not a BodyInit, stay as they are too.
function convertBodyInit(body) {
	if ((typeof body === 'object' && body !== null) || typeof body === 'function') {
		if (isBunFile(body) || streams.isReadableStream(body) || internal.isBlob(body) || internal.isFormData(body)) return body;
		if (typeof URLSearchParams !== 'undefined' && body instanceof URLSearchParams) return body;
		if (isView(body)) {
			if (!isArrayBuffer(viewedBuffer(body))) throw new TypeError('A view on a SharedArrayBuffer is not a BufferSource');
			return new BufferSourceBytes(copyBytes(bufferSourceView(body)));
		}
		if (isArrayBuffer(body)) return new BufferSourceBytes(copyBytes(bufferSourceView(body)));
	}
	// A SharedArrayBuffer matches none of the union's buffer types, so it
	// becomes a string, as any other object.
	return usvString(body);
}
// https://fetch.spec.whatwg.org/#concept-bodyinit-extract, given a value
// convertBodyInit returned.
function extractBody(body) {
	if (typeof body === 'string') return { body: textBody(body), contentType: 'text/plain;charset=UTF-8' };
	if (body instanceof BufferSourceBytes) return { body: bytesBody(body.bytes), contentType: null };
	// Bun.file() is a host file object rather than a standard BodyInit. Keep
	// it out-of-band so the server fast path can stream the file from disk.
	if (isBunFile(body)) {
		var fileState = noBody();
		fileState.fileObj = body;
		return { body: fileState, contentType: null };
	}
	if (streams.isReadableStream(body)) {
		if (streamIsLockedOrDisturbed(body)) throw new TypeError('Cannot use a locked or disturbed ReadableStream as a body');
		return { body: streamBody(body), contentType: null };
	}
	if (internal.isBlob(body)) {
		return { body: bytesBody(internal.blobBytes(body)), contentType: body.type || null };
	}
	if (internal.isFormData(body)) {
		var boundary = newFormBoundary();
		return { body: bytesBody(internal.serializeFormData(body, boundary)), contentType: 'multipart/form-data; boundary=' + boundary };
	}
	// URLSearchParams: the application/x-www-form-urlencoded serializer's output.
	return { body: textBody(usvString(body)), contentType: 'application/x-www-form-urlencoded;charset=UTF-8' };
}
function cloneBody(sourceState) {
	if (sourceState.fileObj) {
		var fileClone = noBody();
		fileClone.fileObj = sourceState.fileObj;
		return fileClone;
	}
	if (!sourceState.present) return noBody();
	if (streamIsLockedOrDisturbed(sourceState.stream) || sourceState.disturbed) throw new TypeError('Cannot clone a used or locked body');
	if (sourceState.stream === null) return bufferedBodyCopy(sourceState);
	// "Let « out1, out2 » be the result of teeing body's stream."
	var branches = streams.tee(sourceState.stream, true);
	sourceState.stream = branches[0];
	// "Return a body whose stream is out2 and other members are copied from body."
	var cloned = bufferedBodyCopy(sourceState);
	cloned.present = true;
	cloned.stream = branches[1];
	return cloned;
}
// --- MIME types: https://mimesniff.spec.whatwg.org/#mime-type-representation ---
// A MIME type is { type, subtype, parameters }, parameters an ordered list
// of [name, value] pairs.
function isHTTPWhitespace(c) {
	return c === 0x0A || c === 0x0D || c === 0x09 || c === 0x20;
}
function isHTTPTabOrSpace(c) {
	return c === 0x09 || c === 0x20;
}
function solelyTokenCodePoints(s) {
	for (var i = 0; i < s.length; i++) {
		if (!isTokenCharCode(s.charCodeAt(i))) return false;
	}
	return true;
}
function solelyQuotedStringTokenCodePoints(s) {
	for (var i = 0; i < s.length; i++) {
		var c = s.charCodeAt(i);
		if (!(c === 0x09 || (c >= 0x20 && c <= 0x7E) || (c >= 0x80 && c <= 0xFF))) return false;
	}
	return true;
}
// Collects the code points from position.at on that satisfy predicate.
function collectCodePoints(input, position, predicate) {
	var start = position.at;
	while (position.at < input.length && predicate(input.charCodeAt(position.at))) position.at++;
	return input.slice(start, position.at);
}
function trimCodePoints(s, predicate, leading) {
	var start = 0, end = s.length;
	if (leading) {
		while (start < end && predicate(s.charCodeAt(start))) start++;
	}
	while (end > start && predicate(s.charCodeAt(end - 1))) end--;
	return s.slice(start, end);
}
// https://fetch.spec.whatwg.org/#collect-an-http-quoted-string
function collectHTTPQuotedString(input, position, extractValue) {
	var positionStart = position.at;
	var value = '';
	position.at++;
	while (true) {
		value += collectCodePoints(input, position, function(c) { return c !== 0x22 && c !== 0x5C; });
		if (position.at >= input.length) break;
		var quoteOrBackslash = input.charCodeAt(position.at);
		position.at++;
		if (quoteOrBackslash === 0x5C) {
			if (position.at >= input.length) {
				value += String.fromCharCode(0x5C);
				break;
			}
			value += input.charAt(position.at);
			position.at++;
		} else {
			break;
		}
	}
	if (extractValue) return value;
	return input.slice(positionStart, position.at);
}
function mimeEssence(mimeType) {
	return mimeType.type + '/' + mimeType.subtype;
}
function mimeParameter(mimeType, name) {
	for (var i = 0; i < mimeType.parameters.length; i++) {
		if (mimeType.parameters[i][0] === name) return mimeType.parameters[i][1];
	}
	return null;
}
// https://mimesniff.spec.whatwg.org/#parse-a-mime-type
function parseMIMEType(input) {
	input = trimCodePoints(input, isHTTPWhitespace, true);
	var position = { at: 0 };
	var type = collectCodePoints(input, position, function(c) { return c !== 0x2F; });
	if (type === '' || !solelyTokenCodePoints(type)) return null;
	if (position.at >= input.length) return null;
	position.at++;
	var subtype = collectCodePoints(input, position, function(c) { return c !== 0x3B; });
	subtype = trimCodePoints(subtype, isHTTPWhitespace, false);
	if (subtype === '' || !solelyTokenCodePoints(subtype)) return null;
	var mimeType = { type: asciiLower(type), subtype: asciiLower(subtype), parameters: [] };
	while (position.at < input.length) {
		position.at++;
		collectCodePoints(input, position, isHTTPWhitespace);
		var parameterName = asciiLower(collectCodePoints(input, position, function(c) { return c !== 0x3B && c !== 0x3D; }));
		if (position.at < input.length) {
			if (input.charCodeAt(position.at) === 0x3B) continue;
			position.at++;
		}
		if (position.at >= input.length) break;
		var parameterValue;
		if (input.charCodeAt(position.at) === 0x22) {
			parameterValue = collectHTTPQuotedString(input, position, true);
			collectCodePoints(input, position, function(c) { return c !== 0x3B; });
		} else {
			parameterValue = collectCodePoints(input, position, function(c) { return c !== 0x3B; });
			parameterValue = trimCodePoints(parameterValue, isHTTPWhitespace, false);
			if (parameterValue === '') continue;
		}
		if (parameterName !== '' && solelyTokenCodePoints(parameterName) &&
			solelyQuotedStringTokenCodePoints(parameterValue) && mimeParameter(mimeType, parameterName) === null) {
			mimeType.parameters.push([parameterName, parameterValue]);
		}
	}
	return mimeType;
}
// https://mimesniff.spec.whatwg.org/#serialize-a-mime-type
function serializeMIMEType(mimeType) {
	var serialization = mimeEssence(mimeType);
	for (var i = 0; i < mimeType.parameters.length; i++) {
		var value = mimeType.parameters[i][1];
		serialization += ';' + mimeType.parameters[i][0] + '=';
		if (value === '' || !solelyTokenCodePoints(value)) {
			var quoted = '"';
			for (var j = 0; j < value.length; j++) {
				var c = value.charCodeAt(j);
				if (c === 0x22 || c === 0x5C) quoted += String.fromCharCode(0x5C);
				quoted += value.charAt(j);
			}
			value = quoted + '"';
		}
		serialization += value;
	}
	return serialization;
}
// https://fetch.spec.whatwg.org/#concept-header-list-get
function headerListGet(state, name) {
	var values = [];
	for (var i = 0; i < state.list.length; i++) {
		if (state.list[i][0] === name) values.push(state.list[i][1]);
	}
	return values.length ? values.join(', ') : null;
}
// https://fetch.spec.whatwg.org/#header-value-get-decode-and-split; header
// values are byte strings, so isomorphic decoding leaves them as they are.
function getDecodeSplit(input) {
	var position = { at: 0 };
	var values = [];
	var temporaryValue = '';
	while (true) {
		temporaryValue += collectCodePoints(input, position, function(c) { return c !== 0x22 && c !== 0x2C; });
		if (position.at < input.length && input.charCodeAt(position.at) === 0x22) {
			temporaryValue += collectHTTPQuotedString(input, position, false);
			if (position.at < input.length) continue;
		}
		values.push(trimCodePoints(temporaryValue, isHTTPTabOrSpace, true));
		temporaryValue = '';
		if (position.at >= input.length) return values;
		position.at++;
	}
}
// https://fetch.spec.whatwg.org/#concept-header-extract-mime-type
function extractMIMEType(headerState) {
	var combined = headerListGet(headerState, 'content-type');
	if (combined === null) return null;
	var values = getDecodeSplit(combined);
	var charset = null, essence = null, mimeType = null;
	for (var i = 0; i < values.length; i++) {
		var temporaryMimeType = parseMIMEType(values[i]);
		if (temporaryMimeType === null || mimeEssence(temporaryMimeType) === '*/*') continue;
		mimeType = temporaryMimeType;
		if (mimeEssence(mimeType) !== essence) {
			charset = mimeParameter(mimeType, 'charset');
			essence = mimeEssence(mimeType);
		} else if (mimeParameter(mimeType, 'charset') === null && charset !== null) {
			mimeType.parameters.push(['charset', charset]);
		}
	}
	return mimeType;
}

// --- Form bodies ---
function isHexByte(b) {
	return (b >= 0x30 && b <= 0x39) || (b >= 0x41 && b <= 0x46) || (b >= 0x61 && b <= 0x66);
}
function hexByteValue(b) {
	return b <= 0x39 ? b - 0x30 : (b | 0x20) - 0x61 + 10;
}
// https://url.spec.whatwg.org/#concept-urlencoded-parser
function parseURLEncoded(bytes) {
	var entries = [];
	var start = 0;
	for (var i = 0; i <= bytes.length; i++) {
		if (i < bytes.length && bytes[i] !== 0x26) continue;
		if (i > start) {
			var equals = i;
			for (var k = start; k < i; k++) {
				if (bytes[k] === 0x3D) { equals = k; break; }
			}
			entries.push({
				name: utf8DecodeWithoutBOM(urlencodedDecode(bytes, start, equals)),
				value: utf8DecodeWithoutBOM(urlencodedDecode(bytes, equals < i ? equals + 1 : i, i))
			});
		}
		start = i + 1;
	}
	return entries;
}
// Replaces 0x2B (+) with 0x20 (SP) and percent-decodes bytes[start, end).
// https://url.spec.whatwg.org/#percent-decode
function urlencodedDecode(bytes, start, end) {
	var out = new Uint8Array(end - start), n = 0;
	for (var i = start; i < end; i++) {
		var b = bytes[i];
		if (b === 0x2B) {
			out[n++] = 0x20;
		} else if (b === 0x25 && i + 2 < end && isHexByte(bytes[i + 1]) && isHexByte(bytes[i + 2])) {
			out[n++] = hexByteValue(bytes[i + 1]) * 16 + hexByteValue(bytes[i + 2]);
			i += 2;
		} else {
			out[n++] = b;
		}
	}
	return new Uint8Array(out.buffer, 0, n);
}
function bytesStartWith(input, position, sequence) {
	if (position + sequence.length > input.length) return false;
	for (var i = 0; i < sequence.length; i++) {
		if (input[position + i] !== sequence[i]) return false;
	}
	return true;
}
function indexOfBytes(input, sequence, from) {
	var last = input.length - sequence.length;
	search: for (var i = from; i <= last; i++) {
		for (var j = 0; j < sequence.length; j++) {
			if (input[i + j] !== sequence[j]) continue search;
		}
		return i;
	}
	return -1;
}
function isomorphicDecode(bytes, start, end) {
	var s = '';
	for (var i = start; i < end; i++) s += String.fromCharCode(bytes[i]);
	return s;
}
function copyByteRange(bytes, start, end) {
	var out = new Uint8Array(end - start);
	for (var i = start; i < end; i++) out[i - start] = bytes[i];
	return out;
}
// A quoted name or filename of a part's Content-Disposition, from
// bytes[position] past the opening quote: no backslash escapes, and %0A,
// %0D and %22 stand for LF, CR and the quote, as the multipart/form-data
// encoding writes them. https://andreubotella.github.io/multipart-form-data/
function parseMultipartName(bytes, position, end) {
	var out = [];
	while (position < end && bytes[position] !== 0x22) {
		var b = bytes[position];
		if (b === 0x25 && position + 2 < end && bytes[position + 1] === 0x30 &&
			(bytes[position + 2] === 0x41 || bytes[position + 2] === 0x44)) {
			out.push(bytes[position + 2] === 0x41 ? 0x0A : 0x0D);
			position += 3;
		} else if (b === 0x25 && position + 2 < end && bytes[position + 1] === 0x32 && bytes[position + 2] === 0x32) {
			out.push(0x22);
			position += 3;
		} else {
			out.push(b);
			position++;
		}
	}
	if (position >= end) return null;
	return { value: utf8DecodeWithoutBOM(new Uint8Array(out)), position: position + 1 };
}
// The form-data disposition of bytes[position, end): its name and filename
// parameters; others, such as filename*, are ignored.
function parseFormDataDisposition(bytes, position, end) {
	var type = asciiLower(isomorphicDecode(bytes, position, Math.min(position + 9, end)));
	if (type !== 'form-data') return null;
	position += 9;
	var result = { name: null, filename: null };
	while (true) {
		while (position < end && isHTTPTabOrSpace(bytes[position])) position++;
		if (position >= end) break;
		if (bytes[position] !== 0x3B) return null;
		position++;
		while (position < end && isHTTPTabOrSpace(bytes[position])) position++;
		var nameStart = position;
		while (position < end && isTokenCharCode(bytes[position])) position++;
		var parameterName = asciiLower(isomorphicDecode(bytes, nameStart, position));
		if (parameterName === '' || position >= end || bytes[position] !== 0x3D) return null;
		position++;
		var value;
		if (position < end && bytes[position] === 0x22) {
			var quoted = parseMultipartName(bytes, position + 1, end);
			if (quoted === null) return null;
			value = quoted.value;
			position = quoted.position;
		} else {
			var valueStart = position;
			while (position < end && isTokenCharCode(bytes[position])) position++;
			if (position === valueStart) return null;
			value = isomorphicDecode(bytes, valueStart, position);
		}
		if (parameterName === 'name' && result.name === null) result.name = value;
		else if (parameterName === 'filename' && result.filename === null) result.filename = value;
	}
	return result.name === null ? null : result;
}
var CRLF = [0x0D, 0x0A];
// https://andreubotella.github.io/multipart-form-data/#parse-multipart-form-data-headers
function parseMultipartHeaders(bytes, position) {
	var name = null, filename = null, contentType = null;
	while (true) {
		if (bytesStartWith(bytes, position, CRLF)) {
			if (name === null) return null;
			return { name: name, filename: filename, contentType: contentType, position: position + 2 };
		}
		var nameStart = position;
		while (position < bytes.length && bytes[position] !== 0x0A && bytes[position] !== 0x0D && bytes[position] !== 0x3A) position++;
		var headerField = trimCodePoints(isomorphicDecode(bytes, nameStart, position), isHTTPTabOrSpace, true);
		if (headerField === '' || !solelyTokenCodePoints(headerField)) return null;
		if (bytes[position] !== 0x3A) return null;
		position++;
		while (position < bytes.length && isHTTPTabOrSpace(bytes[position])) position++;
		var valueStart = position;
		while (position < bytes.length && bytes[position] !== 0x0A && bytes[position] !== 0x0D) position++;
		var valueEnd = position;
		while (valueEnd > valueStart && isHTTPTabOrSpace(bytes[valueEnd - 1])) valueEnd--;
		var field = asciiLower(headerField);
		if (field === 'content-disposition') {
			var disposition = parseFormDataDisposition(bytes, valueStart, valueEnd);
			if (disposition === null) return null;
			name = disposition.name;
			filename = disposition.filename;
		} else if (field === 'content-type') {
			contentType = isomorphicDecode(bytes, valueStart, valueEnd);
		}
		if (!bytesStartWith(bytes, position, CRLF)) return null;
		position += 2;
	}
}
function isASCIIString(s) {
	for (var i = 0; i < s.length; i++) {
		if (s.charCodeAt(i) > 0x7F) return false;
	}
	return true;
}
// https://andreubotella.github.io/multipart-form-data/#multipart-form-data-parser,
// following RFC 2046 where that draft is stricter: a preamble before the
// first delimiter, spaces or tabs after a delimiter and anything after the
// close delimiter are ignored. Returns the entry list, or null on failure.
function parseMultipartFormData(bytes, mimeType) {
	var boundaryString = mimeParameter(mimeType, 'boundary');
	if (boundaryString === null) return null;
	var dashBoundary = [0x2D, 0x2D];
	for (var i = 0; i < boundaryString.length; i++) dashBoundary.push(boundaryString.charCodeAt(i));
	var delimiter = CRLF.concat(dashBoundary);
	var position = 0;
	if (!bytesStartWith(bytes, 0, dashBoundary)) {
		position = indexOfBytes(bytes, delimiter, 0);
		if (position < 0) return null;
		position += 2;
	}
	var entries = [];
	while (true) {
		position += dashBoundary.length;
		if (bytesStartWith(bytes, position, [0x2D, 0x2D])) return entries;
		while (position < bytes.length && isHTTPTabOrSpace(bytes[position])) position++;
		if (!bytesStartWith(bytes, position, CRLF)) return null;
		var headers = parseMultipartHeaders(bytes, position + 2);
		if (headers === null) return null;
		var bodyEnd = indexOfBytes(bytes, delimiter, headers.position);
		if (bodyEnd < 0) return null;
		var body = copyByteRange(bytes, headers.position, bodyEnd);
		var value;
		if (headers.filename !== null) {
			var contentType = headers.contentType === null ? 'text/plain' : headers.contentType;
			if (!isASCIIString(contentType)) contentType = '';
			value = internal.createFile(body, headers.filename, contentType);
		} else {
			value = utf8DecodeWithoutBOM(body);
		}
		entries.push({ name: headers.name, value: value });
		position = bodyEnd + 2;
	}
}

// --- Body consumption ---
// The result of consuming a buffered body. For a text body, text() and json()
// skip the UTF-8 round trip; UTF-8 decode would drop one leading BOM, so they
// drop a leading U+FEFF too.
function convertBuffered(kind, state, headerState) {
	if (state.bytes === null && (kind === 'text' || kind === 'json')) {
		var text = state.text;
		if (text.charCodeAt(0) === 0xFEFF) text = text.slice(1);
		return kind === 'text' ? text : JSON.parse(text);
	}
	return convertConsumed(kind, bufferedBytes(state), headerState);
}
// The bytes are the body's own, which nothing changes or exposes, so a Blob
// may take them.
function convertConsumed(kind, bytes, headerState) {
	if (kind === 'arrayBuffer') return copyBytes(bytes).buffer;
	if (kind === 'bytes') return copyBytes(bytes);
	if (kind === 'text') return utf8Decode(bytes);
	if (kind === 'json') return JSON.parse(utf8Decode(bytes));
	// https://fetch.spec.whatwg.org/#concept-body-mime-type
	var mimeType = headerState ? extractMIMEType(headerState) : null;
	if (kind === 'blob') return internal.createBlob(bytes, mimeType === null ? '' : serializeMIMEType(mimeType));
	if (kind === 'formData') {
		var essence = mimeType === null ? null : mimeEssence(mimeType);
		if (essence === 'multipart/form-data') {
			var entries = parseMultipartFormData(bytes, mimeType);
			if (entries === null) throw new TypeError('The body is not valid multipart/form-data');
			return internal.createFormData(entries);
		}
		if (essence === 'application/x-www-form-urlencoded') return internal.createFormData(parseURLEncoded(bytes));
		throw new TypeError('The body is neither multipart/form-data nor application/x-www-form-urlencoded');
	}
	throw new TypeError('unknown body consumption type');
}
function headerStateOfBodyOwner(object) {
	var owner = requestStates.get(object) || responseStates.get(object);
	return owner ? headerStateOf(owner.headers, 'body') : null;
}
// https://fetch.spec.whatwg.org/#concept-body-consume-body
function consumeBody(object, kind) {
	var state = bodyStateOf(object, kind);
	var headerState = headerStateOfBodyOwner(object);
	if (!state.present) {
		try { return promiseResolve(convertConsumed(kind, new Uint8Array(0), headerState)); }
		catch (e) { return promiseReject(e); }
	}
	if (state.disturbed || streamIsLockedOrDisturbed(state.stream)) {
		return promiseReject(new TypeError('Body has already been consumed or is locked'));
	}
	state.disturbed = true;
	if (isBuffered(state)) {
		// The stream, when one was made, still holds exactly the buffered
		// content: lock it, as reading it would.
		if (state.stream && !streams.isLocked(state.stream)) state.consumerReader = streams.acquireReader(state.stream);
		try { return promiseResolve(convertBuffered(kind, state, headerState)); }
		catch (e) { return promiseReject(e); }
	}
	// https://fetch.spec.whatwg.org/#body-fully-read: the bytes go to the
	// conversion directly, and only its result resolves the promise.
	var reader = streams.acquireReader(state.stream);
	state.consumerReader = reader;
	return new PromiseConstructor(function(resolve, reject) {
		streams.readAllBytes(reader, function(bytes) {
			var value;
			try { value = convertConsumed(kind, bytes, headerState); }
			catch (e) { reject(e); return; }
			resolve(value);
		}, reject);
	});
}
function bodyUsed(state) {
	return !!(state.present && (state.disturbed || streamIsDisturbed(state.stream)));
}
function bodyStreamForState(state) {
	if (!state.present) return null;
	if (!state.stream) {
		state.stream = streams.createBytesStream(bufferedBytes(state));
		if (state.disturbed) state.consumerReader = streams.acquireReader(state.stream);
	}
	return state.stream;
}
function defineBodyMethods(proto, className) {
	defineAccessor(proto, 'body', function body() {
		return bodyStreamForState(bodyStateOf(this, className + ' body getter'));
	});
	defineAccessor(proto, 'bodyUsed', function bodyUsedAttr() {
		return bodyUsed(bodyStateOf(this, className + ' bodyUsed getter'));
	});
	['arrayBuffer', 'blob', 'bytes', 'formData', 'json', 'text'].forEach(function(kind) {
		defineMethod(proto, kind, 0, function() {
			try { return consumeBody(this, kind); }
			catch (e) { return promiseReject(e); }
		});
	});
	// https://fetch.spec.whatwg.org/#dom-body-textstream
	defineMethod(proto, 'textStream', 0, function textStream() {
		var state = bodyStateOf(this, className + ' textStream');
		if (!state.present) return streams.createClosedStream();
		if (state.disturbed || streamIsLockedOrDisturbed(state.stream)) {
			throw new TypeError('Body has already been consumed or is locked');
		}
		return utf8DecodeStream(bodyStreamForState(state));
	});
}

// --- Request ---

var requestStates = new WeakMap();
function requestStateOf(object, operation) {
	var state = requestStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}
function currentBaseURL() {
	var url = internal.creationURL();
	return url === null ? null : url.href;
}
// The URL record of a request's URL. The URL parser gives a blob: URL the
// blob URL entry it names then, so a request keeps the Blob when the URL is
// revoked before the fetch.
function parseRequestURL(value) {
	var record = parseURL(usvString(value), currentBaseURL());
	if (record === null) throw new TypeError('Invalid request URL');
	if (record.username !== '' || record.password !== '') throw new TypeError('Request URL must not include credentials');
	return record;
}
function validEnum(value, values) {
	return values.indexOf(value) >= 0;
}
function normalizeMethod(value) {
	var method = byteString(value);
	for (var i = 0; i < method.length; i++) {
		if (!isTokenCharCode(method.charCodeAt(i))) throw new TypeError('Invalid request method');
	}
	var lower = asciiLower(method);
	if (lower === 'connect' || lower === 'trace' || lower === 'track') throw new TypeError('Forbidden request method');
	if (lower === 'delete' || lower === 'get' || lower === 'head' || lower === 'options' || lower === 'post' || lower === 'put') {
		return lower.toUpperCase();
	}
	return method;
}
function isSimpleMethod(method) {
	return method === 'GET' || method === 'HEAD' || method === 'POST';
}
function dependentSignal(signals) {
	if (signals.length) return AbortSignal.any(signals);
	return new AbortController().signal;
}
function validateSignal(value) {
	if (value instanceof AbortSignal) return value;
	throw new TypeError('RequestInit signal must be an AbortSignal');
}
// https://fetch.spec.whatwg.org/#dom-request (step 41): "Set finalBody to the
// result of creating a proxy for inputBody." Piping inputBody's stream into
// the proxy locks and disturbs it. A buffered body whose stream was never
// made gives the same content; it is marked disturbed, and its stream, if it
// is made later, comes locked.
function proxyInputBody(body) {
	if (!body.present) return noBody();
	body.disturbed = true;
	if (body.stream === null) return bufferedBodyCopy(body);
	var proxied = bufferedBodyCopy(body);
	proxied.present = true;
	proxied.stream = streams.createProxy(body.stream);
	return proxied;
}

function Request(input, init) {
	if (!new.target) throw new TypeError("Failed to construct 'Request': please use the 'new' operator");
	if (arguments.length < 1) throw new TypeError("Failed to construct 'Request': 1 argument required");
	initializeRequest(this, input, init, null);
}
// The steps of the Request constructor on object. trustedURL is null, or the
// URL of a request the host received: already parsed and serialized, with no
// credentials, so input is not parsed again.
function initializeRequest(object, input, init, trustedURL) {
	if (init === undefined) init = {};
	if (init === null || (typeof init !== 'object' && typeof init !== 'function')) throw new TypeError('RequestInit must be an object');

	var inputState = requestStates.get(input);
	var inputBodyState = inputState ? bodyStates.get(inputState.object) : null;

	var windowValue = init.window;
	if (windowValue !== undefined && windowValue !== null) throw new TypeError('RequestInit window must be null');

	var url, blobURLEntry = null;
	if (inputState) {
		url = inputState.url;
		blobURLEntry = inputState.blobURLEntry;
	} else if (trustedURL !== null) {
		url = trustedURL;
	} else {
		var parsedURL = parseRequestURL(input);
		url = parsedURL.href;
		if (parsedURL.scheme === 'blob') blobURLEntry = internal.resolveBlobURL(parsedURL);
	}

	var initMethod = init.method;
	var method = initMethod !== undefined ? normalizeMethod(initMethod) : (inputState ? inputState.method : 'GET');
	var initMode = init.mode;
	var mode = initMode !== undefined ? webIDLString(initMode) : (inputState ? inputState.mode : 'cors');
	if (!validEnum(mode, ['navigate', 'same-origin', 'no-cors', 'cors'])) throw new TypeError('Invalid request mode');
	if (mode === 'navigate') throw new TypeError('Request mode navigate is not supported');
	if (mode === 'no-cors' && !isSimpleMethod(method)) throw new TypeError('no-cors requests require a simple method');

	var initCredentials = init.credentials;
	var credentials = initCredentials !== undefined ? webIDLString(initCredentials) : (inputState ? inputState.credentials : 'same-origin');
	if (!validEnum(credentials, ['omit', 'same-origin', 'include'])) throw new TypeError('Invalid request credentials');
	var initCache = init.cache;
	var cache = initCache !== undefined ? webIDLString(initCache) : (inputState ? inputState.cache : 'default');
	if (!validEnum(cache, ['default', 'no-store', 'reload', 'no-cache', 'force-cache', 'only-if-cached'])) throw new TypeError('Invalid request cache');
	if (cache === 'only-if-cached' && mode !== 'same-origin') throw new TypeError('only-if-cached requires same-origin mode');
	var initRedirect = init.redirect;
	var redirect = initRedirect !== undefined ? webIDLString(initRedirect) : (inputState ? inputState.redirect : 'follow');
	if (!validEnum(redirect, ['follow', 'error', 'manual'])) throw new TypeError('Invalid request redirect');
	var initReferrerPolicy = init.referrerPolicy;
	var referrerPolicy = initReferrerPolicy !== undefined ? webIDLString(initReferrerPolicy) : (inputState ? inputState.referrerPolicy : '');
	if (!validEnum(referrerPolicy, ['', 'no-referrer', 'no-referrer-when-downgrade', 'same-origin', 'origin', 'strict-origin', 'strict-origin-when-cross-origin', 'origin-when-cross-origin', 'unsafe-url'])) throw new TypeError('Invalid referrerPolicy');
	var initPriority = init.priority;
	if (initPriority !== undefined && !validEnum(webIDLString(initPriority), ['high', 'low', 'auto'])) throw new TypeError('Invalid request priority');
	var initDuplex = init.duplex;
	if (initDuplex !== undefined && webIDLString(initDuplex) !== 'half') throw new TypeError('Invalid request duplex');

	var initBodyValue = init.body;
	var hasInitBody = initBodyValue !== undefined && initBodyValue !== null;
	if ((method === 'GET' || method === 'HEAD') && (hasInitBody || (!inputState ? false : inputBodyState && inputBodyState.present))) {
		throw new TypeError('Request with GET/HEAD cannot have a body');
	}
	// "If initBody is non-null and init["duplex"] does not exist, then throw a TypeError."
	if (hasInitBody && streams.isReadableStream(initBodyValue) && initDuplex === undefined) {
		throw new TypeError('A ReadableStream body requires duplex: half');
	}
	var initKeepalive = init.keepalive;
	var keepalive = initKeepalive !== undefined ? !!initKeepalive : (inputState ? inputState.keepalive : false);
	if (keepalive && hasInitBody && streams.isReadableStream(initBodyValue)) {
		throw new TypeError('keepalive requests cannot use a streaming body');
	}

	var extractedInitBody = null;
	if (hasInitBody) extractedInitBody = extractBody(convertBodyInit(initBodyValue));
	// "If initBody is null and inputBody is non-null": only a body the new
	// request takes over is checked and proxied, so an init body leaves the
	// input request as it was.
	var inheritedBody = null;
	if (!hasInitBody && inputBodyState && inputBodyState.present) {
		if (inputBodyState.disturbed || streamIsLockedOrDisturbed(inputBodyState.stream)) {
			throw new TypeError('Input request body is disturbed or locked');
		}
		inheritedBody = proxyInputBody(inputBodyState);
	}
	var finalBody = extractedInitBody ? extractedInitBody.body : (inheritedBody || noBody());
	var bodyContentType = extractedInitBody ? extractedInitBody.contentType : null;

	var headers;
	if (init.headers !== undefined) headers = new Headers(init.headers);
	else if (inputState) headers = inputState.headers;
	else headers = new Headers();
	var guard = mode === 'no-cors' ? 'request-no-cors' : 'request';
	headers = appendHeadersWithGuard(headers, guard);
	if (bodyContentType && !headers.has('content-type')) {
		headerStates.get(headers).guard = 'none';
		headers.append('content-type', bodyContentType);
		headerStates.get(headers).guard = guard;
	}

	var referrer;
	if (init.referrer !== undefined) {
		referrer = usvString(init.referrer);
		if (referrer !== '') {
			var parsedReferrer = parseURL(referrer, currentBaseURL());
			if (parsedReferrer === null) throw new TypeError('Invalid referrer');
			referrer = parsedReferrer.href;
		}
	} else referrer = inputState ? inputState.referrer : 'about:client';

	var signalSources = [];
	if (inputState && init.signal === undefined && inputState.signal) signalSources.push(inputState.signal);
	if (init.signal !== undefined && init.signal !== null) signalSources.push(validateSignal(init.signal));
	var signal = dependentSignal(signalSources);

	var state = {
		object: object,
		method: method,
		url: url,
		blobURLEntry: blobURLEntry,
		headers: headers,
		destination: '',
		referrer: referrer,
		referrerPolicy: referrerPolicy,
		mode: mode,
		credentials: credentials,
		cache: cache,
		redirect: redirect,
		integrity: init.integrity !== undefined ? webIDLString(init.integrity) : (inputState ? inputState.integrity : ''),
		keepalive: keepalive,
		signal: signal
	};
	requestStates.set(object, state);
	bodyStates.set(object, finalBody);
}
Request.prototype = Object.create(Object.prototype);
defineClass('Request', Request, Request.prototype, 1);
// undici's (lib/web/fetch/request.js).
defineInspect(Request.prototype, {
	[customInspectSymbol](depth, options) {
		if (options.depth === null) {
			options.depth = 2;
		}

		options.colors ??= true;

		var properties = {
			method: this.method,
			url: this.url,
			headers: this.headers,
			destination: this.destination,
			referrer: this.referrer,
			referrerPolicy: this.referrerPolicy,
			mode: this.mode,
			credentials: this.credentials,
			cache: this.cache,
			redirect: this.redirect,
			integrity: this.integrity,
			keepalive: this.keepalive,
			isReloadNavigation: this.isReloadNavigation,
			isHistoryNavigation: this.isHistoryNavigation,
			signal: this.signal
		};

		return 'Request ' + ramuneUtil.load().formatWithOptions(options, properties);
	}
});
// createRequest makes a Request for one the host received: url is its URL,
// serialized by the URL parser (see incomingRequestHref in buncompat.go).
// The MIME type parser, for FileReader's readAsText().
internal.parseMIMEType = parseMIMEType;
internal.mimeParameter = mimeParameter;
internal.createRequest = function(url, init) {
	var object = Object.create(Request.prototype);
	initializeRequest(object, url, init, url);
	return object;
};

defineAccessor(Request.prototype, 'method', function method() { return requestStateOf(this, 'Request method getter').method; });
defineAccessor(Request.prototype, 'url', function url() { return requestStateOf(this, 'Request url getter').url; });
defineAccessor(Request.prototype, 'headers', function headers() { return requestStateOf(this, 'Request headers getter').headers; });
defineAccessor(Request.prototype, 'destination', function destination() { return requestStateOf(this, 'Request destination getter').destination; });
defineAccessor(Request.prototype, 'referrer', function referrer() { return requestStateOf(this, 'Request referrer getter').referrer; });
defineAccessor(Request.prototype, 'referrerPolicy', function referrerPolicy() { return requestStateOf(this, 'Request referrerPolicy getter').referrerPolicy; });
defineAccessor(Request.prototype, 'mode', function mode() { return requestStateOf(this, 'Request mode getter').mode; });
defineAccessor(Request.prototype, 'credentials', function credentials() { return requestStateOf(this, 'Request credentials getter').credentials; });
defineAccessor(Request.prototype, 'cache', function cache() { return requestStateOf(this, 'Request cache getter').cache; });
defineAccessor(Request.prototype, 'redirect', function redirect() { return requestStateOf(this, 'Request redirect getter').redirect; });
defineAccessor(Request.prototype, 'integrity', function integrity() { return requestStateOf(this, 'Request integrity getter').integrity; });
defineAccessor(Request.prototype, 'keepalive', function keepalive() { return requestStateOf(this, 'Request keepalive getter').keepalive; });
defineAccessor(Request.prototype, 'isReloadNavigation', function isReloadNavigation() { requestStateOf(this, 'Request isReloadNavigation getter'); return false; });
defineAccessor(Request.prototype, 'isHistoryNavigation', function isHistoryNavigation() { requestStateOf(this, 'Request isHistoryNavigation getter'); return false; });
defineAccessor(Request.prototype, 'signal', function signal() { return requestStateOf(this, 'Request signal getter').signal; });
defineAccessor(Request.prototype, 'duplex', function duplex() { requestStateOf(this, 'Request duplex getter'); return 'half'; });
defineBodyMethods(Request.prototype, 'Request');
defineMethod(Request.prototype, 'clone', 0, function clone() {
	var state = requestStateOf(this, 'Request clone');
	var body = bodyStateOf(this, 'Request clone');
	var clonedBody = cloneBody(body);
	var cloneObject = Object.create(Request.prototype);
	var clonedState = {
		object: cloneObject,
		method: state.method,
		url: state.url,
		blobURLEntry: state.blobURLEntry,
		headers: cloneHeaders(state.headers),
		destination: state.destination,
		referrer: state.referrer,
		referrerPolicy: state.referrerPolicy,
		mode: state.mode,
		credentials: state.credentials,
		cache: state.cache,
		redirect: state.redirect,
		integrity: state.integrity,
		keepalive: state.keepalive,
		signal: dependentSignal([state.signal])
	};
	requestStates.set(cloneObject, clonedState);
	bodyStates.set(cloneObject, clonedBody);
	return cloneObject;
});

// --- Response ---

var responseStates = new WeakMap();
function responseStateOf(object, operation) {
	var state = responseStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible object');
	return state;
}
// https://webidl.spec.whatwg.org/#es-unsigned-short
function unsignedShort(value) {
	var n = +value;
	if (n !== n || n === Infinity || n === -Infinity) return 0;
	n = Math.trunc(n) % 65536;
	return n < 0 ? n + 65536 : n + 0;
}
function nullBodyStatus(status) {
	return status === 101 || status === 103 || status === 204 || status === 205 || status === 304;
}
// reason-phrase = *( HTAB / SP / VCHAR / obs-text ), for a ByteString.
function isReasonPhrase(text) {
	for (var i = 0; i < text.length; i++) {
		var c = text.charCodeAt(i);
		if (c !== 9 && (c < 0x20 || c === 0x7f)) return false;
	}
	return true;
}
// The WebIDL conversion of a ResponseInit dictionary, members in order.
function convertResponseInit(init) {
	if (init === undefined || init === null) return { headers: null, status: 200, statusText: '' };
	if (typeof init !== 'object' && typeof init !== 'function') throw new TypeError('ResponseInit is not an object');
	var headers = init.headers;
	var convertedHeaders = headers === undefined ? null : convertHeadersInit(headers);
	var status = init.status;
	status = status === undefined ? 200 : unsignedShort(status);
	var statusText = init.statusText;
	statusText = statusText === undefined ? '' : byteString(statusText);
	return { headers: convertedHeaders, status: status, statusText: statusText };
}
function newResponseState(object, type) {
	var headers = new Headers();
	headerStates.get(headers).guard = type === 'error' ? 'immutable' : 'response';
	var state = {
		object: object, type: type, url: '', redirected: false,
		status: 200, statusText: '', headers: headers
	};
	responseStates.set(object, state);
	bodyStates.set(object, noBody());
	return state;
}
// https://fetch.spec.whatwg.org/#initialize-a-response
function initializeResponse(object, init, bodyWithType) {
	if (init.status < 200 || init.status > 599) throw new RangeError('Response status must be between 200 and 599');
	if (init.statusText !== '' && !isReasonPhrase(init.statusText)) throw new TypeError('Invalid statusText');
	var state = responseStates.get(object);
	state.status = init.status;
	state.statusText = init.statusText;
	var headersState = headerStates.get(state.headers);
	if (init.headers !== null) fillHeaders(headersState, init.headers);
	if (bodyWithType !== null) {
		if (nullBodyStatus(state.status)) throw new TypeError('Response with this status cannot have a body');
		bodyStates.set(object, bodyWithType.body);
		if (bodyWithType.contentType !== null && !headersHas(headersState, 'content-type')) {
			appendHeader(headersState, 'content-type', bodyWithType.contentType, true);
		}
	}
}
function headersHas(state, name) {
	for (var i = 0; i < state.list.length; i++) {
		if (state.list[i][0] === name) return true;
	}
	return false;
}
function Response(body, init) {
	if (!new.target) throw new TypeError("Failed to construct 'Response': please use the 'new' operator");
	var bodyInit = body === undefined || body === null ? null : convertBodyInit(body);
	var responseInit = convertResponseInit(init);
	newResponseState(this, 'default');
	initializeResponse(this, responseInit, bodyInit === null ? null : extractBody(bodyInit));
}
Response.prototype = Object.create(Object.prototype);
defineClass('Response', Response, Response.prototype, 0);
// undici's (lib/web/fetch/response.js).
defineInspect(Response.prototype, {
	[customInspectSymbol](depth, options) {
		if (options.depth === null) {
			options.depth = 2;
		}

		options.colors ??= true;

		var properties = {
			status: this.status,
			statusText: this.statusText,
			headers: this.headers,
			body: this.body,
			bodyUsed: this.bodyUsed,
			ok: this.ok,
			redirected: this.redirected,
			type: this.type,
			url: this.url
		};

		return 'Response ' + ramuneUtil.load().formatWithOptions(options, properties);
	}
});

defineAccessor(Response.prototype, 'type', function type() { return responseStateOf(this, 'Response type getter').type; });
defineAccessor(Response.prototype, 'url', function url() { return responseStateOf(this, 'Response url getter').url; });
defineAccessor(Response.prototype, 'redirected', function redirected() { return responseStateOf(this, 'Response redirected getter').redirected; });
defineAccessor(Response.prototype, 'status', function status() { return responseStateOf(this, 'Response status getter').status; });
defineAccessor(Response.prototype, 'ok', function ok() {
	var state = responseStateOf(this, 'Response ok getter');
	return state.status >= 200 && state.status <= 299;
});
defineAccessor(Response.prototype, 'statusText', function statusText() { return responseStateOf(this, 'Response statusText getter').statusText; });
defineAccessor(Response.prototype, 'headers', function headers() { return responseStateOf(this, 'Response headers getter').headers; });
defineBodyMethods(Response.prototype, 'Response');
defineMethod(Response.prototype, 'clone', 0, function clone() {
	var state = responseStateOf(this, 'Response clone');
	var body = bodyStateOf(this, 'Response clone');
	var clonedBody = cloneBody(body);
	var cloneObject = Object.create(Response.prototype);
	responseStates.set(cloneObject, {
		object: cloneObject,
		type: state.type,
		url: state.url,
		redirected: state.redirected,
		status: state.status,
		statusText: state.statusText,
		headers: cloneHeaders(state.headers)
	});
	bodyStates.set(cloneObject, clonedBody);
	return cloneObject;
});
defineMethod(Response, 'error', 0, function error() {
	var object = Object.create(Response.prototype);
	newResponseState(object, 'error').status = 0;
	return object;
});
Object.defineProperty(Response.error, 'name', { value: 'error', configurable: true });
defineMethod(Response, 'redirect', 1, function redirect(url, status) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'redirect' on 'Response': 1 argument required");
	var record = parseURL(usvString(url), currentBaseURL());
	if (record === null) throw new TypeError('Invalid redirect URL');
	var parsed = record.href;
	status = status === undefined ? 302 : unsignedShort(status);
	if ([301, 302, 303, 307, 308].indexOf(status) < 0) throw new RangeError('Invalid redirect status');
	var object = Object.create(Response.prototype);
	var headers = new Headers();
	headerStates.get(headers).guard = 'none';
	headers.set('location', parsed);
	headerStates.get(headers).guard = 'immutable';
	responseStates.set(object, {
		object: object, type: 'default', url: '', redirected: false,
		status: status, statusText: '', headers: headers
	});
	bodyStates.set(object, noBody());
	return object;
});
Object.defineProperty(Response.redirect, 'name', { value: 'redirect', configurable: true });
// https://fetch.spec.whatwg.org/#dom-response-json
defineMethod(Response, 'json', 1, function json(data, init) {
	if (arguments.length < 1) throw new TypeError("Failed to execute 'json' on 'Response': 1 argument required");
	var responseInit = convertResponseInit(init);
	var text = jsonStringify(data);
	if (text === undefined) throw new TypeError('Response.json data is not JSON serializable');
	var object = Object.create(Response.prototype);
	newResponseState(object, 'default');
	initializeResponse(object, responseInit, { body: textBody(text), contentType: 'application/json' });
	return object;
});
Object.defineProperty(Response.json, 'name', { value: 'json', configurable: true });

// What a server or the fetch transport sends for a Request or a Response
// body: { kind, text, bytes, stream, fileObj } with kind 'none', 'text' (a
// string body, sent as its UTF-8 encoding), 'bytes', 'stream' or 'file' (a
// Bun.file() body). A buffered body goes as its content unless its stream was
// made and then read or locked; then the stream goes.
internal.bodySnapshot = function(object) {
	var state = bodyStates.get(object);
	var snapshot = { kind: 'none', text: null, bytes: null, stream: null, fileObj: null };
	if (!state) return snapshot;
	if (state.fileObj) {
		snapshot.kind = 'file';
		snapshot.fileObj = state.fileObj;
	} else if (!state.present) {
		// no body
	} else if (isBuffered(state) && (state.stream === null || !streamIsLockedOrDisturbed(state.stream))) {
		if (state.bytes !== null) {
			snapshot.kind = 'bytes';
			snapshot.bytes = state.bytes;
		} else {
			snapshot.kind = 'text';
			snapshot.text = state.text;
		}
	} else {
		snapshot.kind = 'stream';
		snapshot.stream = state.stream;
	}
	return snapshot;
};
// The headers a server or the fetch transport sends for a Request or a
// Response: its header list sorted and combined (Set-Cookie values apart), as
// [name, value] pairs; null for any other object.
internal.headerPairs = function(object) {
	var owner = requestStates.get(object) || responseStates.get(object);
	return owner ? sortedHeaderEntries(headerStates.get(owner.headers)) : null;
};
// --- data: URLs ---
function isASCIIWhitespace(c) {
	return c === 0x09 || c === 0x0A || c === 0x0C || c === 0x0D || c === 0x20;
}
// https://url.spec.whatwg.org/#string-percent-decode
function percentDecodeString(input) {
	var bytes = utf8Encode(input), out = new Uint8Array(bytes.length), n = 0;
	for (var i = 0; i < bytes.length; i++) {
		var b = bytes[i];
		if (b === 0x25 && i + 2 < bytes.length && isHexByte(bytes[i + 1]) && isHexByte(bytes[i + 2])) {
			out[n++] = hexByteValue(bytes[i + 1]) * 16 + hexByteValue(bytes[i + 2]);
			i += 2;
		} else {
			out[n++] = b;
		}
	}
	return copyByteRange(out, 0, n);
}
// The values of the base64 alphabet's code points (RFC 4648, table 1); -1 for
// any other code point below U+0080.
var base64Values = new Int8Array(128);
base64Values.fill(-1);
(function() {
	var alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
	for (var i = 0; i < alphabet.length; i++) base64Values[alphabet.charCodeAt(i)] = i;
})();
// https://infra.spec.whatwg.org/#forgiving-base64-decode, of the isomorphic
// decode of bytes: the decoded bytes, or null for failure.
function forgivingBase64Decode(bytes) {
	var data = new Uint8Array(bytes.length), length = 0;
	for (var i = 0; i < bytes.length; i++) {
		if (!isASCIIWhitespace(bytes[i])) data[length++] = bytes[i];
	}
	if (length % 4 === 0 && length > 0 && data[length - 1] === 0x3D) {
		length--;
		if (data[length - 1] === 0x3D) length--;
	}
	if (length % 4 === 1) return null;
	var out = new Uint8Array(Math.floor(length * 3 / 4)), n = 0, buffer = 0, bits = 0;
	for (var j = 0; j < length; j++) {
		var value = data[j] < 0x80 ? base64Values[data[j]] : -1;
		if (value < 0) return null;
		buffer = (buffer << 6) | value;
		bits += 6;
		if (bits === 24) {
			out[n++] = buffer >> 16;
			out[n++] = (buffer >> 8) & 0xFF;
			out[n++] = buffer & 0xFF;
			buffer = 0;
			bits = 0;
		}
	}
	// 12 or 18 bits are left over: their last 4 or 2 are discarded.
	if (bits === 12) {
		out[n++] = buffer >> 4;
	} else if (bits === 18) {
		out[n++] = buffer >> 10;
		out[n++] = (buffer >> 2) & 0xFF;
	}
	return n === out.length ? out : copyByteRange(out, 0, n);
}
// https://fetch.spec.whatwg.org/#data-url-processor, for url serialized: the
// data: URL struct { mimeType: serialized, body: bytes }, or null for failure.
function processDataURL(url) {
	var hash = url.indexOf('#');
	var input = (hash >= 0 ? url.slice(0, hash) : url).slice('data:'.length);
	var comma = input.indexOf(',');
	if (comma < 0) return null;
	var mimeType = trimCodePoints(input.slice(0, comma), isASCIIWhitespace, true);
	var body = percentDecodeString(input.slice(comma + 1));
	// ";", any U+0020 SPACEs, then "base64", case-insensitively.
	if (/;[ ]*base64$/i.test(mimeType)) {
		body = forgivingBase64Decode(body);
		if (body === null) return null;
		mimeType = mimeType.slice(0, mimeType.length - 'base64'.length);
		mimeType = trimCodePoints(mimeType, function(c) { return c === 0x20; }, false);
		mimeType = mimeType.slice(0, mimeType.length - 1);
	}
	if (mimeType.charAt(0) === ';') mimeType = 'text/plain' + mimeType;
	var record = parseMIMEType(mimeType);
	return { mimeType: record === null ? 'text/plain;charset=US-ASCII' : serializeMIMEType(record), body: body };
}
// https://fetch.spec.whatwg.org/#concept-scheme-fetch for a data: URL: the
// response for the serialized URL url, or null for a network error.
internal.fetchDataURL = function(url) {
	var data = processDataURL(url);
	if (data === null) return null;
	var hash = url.indexOf('#');
	var object = Object.create(Response.prototype);
	var state = newResponseState(object, 'basic');
	state.url = hash >= 0 ? url.slice(0, hash) : url;
	state.status = 200;
	state.statusText = 'OK';
	var headersState = headerStates.get(state.headers);
	headersState.list.push(['content-type', data.mimeType]);
	headersState.guard = 'immutable';
	bodyStates.set(object, bytesBody(data.body));
	return object;
};
// https://fetch.spec.whatwg.org/#simple-range-header-value: "parse a single
// range header value", value a byte string: [start, end], either of which may
// be null, or null for failure.
function parseSingleRangeHeaderValue(value, allowWhitespace) {
	var position = { at: 0 };
	function skipWhitespace() {
		if (allowWhitespace) collectCodePoints(value, position, function(c) { return c === 0x09 || c === 0x20; });
	}
	function digits() {
		var collected = collectCodePoints(value, position, function(c) { return c >= 0x30 && c <= 0x39; });
		return collected === '' ? null : Number(collected);
	}
	if (value.slice(0, 5) !== 'bytes') return null;
	position.at = 5;
	skipWhitespace();
	if (value.charCodeAt(position.at) !== 0x3D) return null;
	position.at++;
	skipWhitespace();
	var rangeStart = digits();
	skipWhitespace();
	if (value.charCodeAt(position.at) !== 0x2D) return null;
	position.at++;
	skipWhitespace();
	var rangeEnd = digits();
	if (position.at < value.length) return null;
	if (rangeStart === null && rangeEnd === null) return null;
	if (rangeStart !== null && rangeEnd !== null && rangeStart > rangeEnd) return null;
	return [rangeStart, rangeEnd];
}

// The "blob" branch of https://fetch.spec.whatwg.org/#concept-scheme-fetch:
// the response to request, a Request whose URL is a blob: URL, or the
// message of a network error. Its URL is the one the request parsed: the
// Blob is the one that URL named then, even if it has been revoked since.
internal.fetchBlobURL = function(request) {
	var state = requestStates.get(request);
	var entry = state.blobURLEntry;
	// A network error is undici's message for it. A blob: URL with a query
	// names no Blob; undici says so in a message of its own when the query
	// is not empty.
	var hash = state.url.indexOf('#');
	var withoutFragment = hash >= 0 ? state.url.slice(0, hash) : state.url;
	var query = withoutFragment.indexOf('?');
	if (query >= 0 && query < withoutFragment.length - 1) return 'NetworkError when attempting to fetch resource.';
	if (state.method !== 'GET' || entry === null) return 'invalid method';
	var blob = entry.object;
	if (!internal.isBlob(blob)) return 'invalid method';
	var bytes = internal.blobBytes(blob);
	var type = internal.blobType(blob);
	var fullLength = bytes.length;
	var status = 200, statusText = 'OK';
	var headerList;
	var rangeHeader = headerListGet(headerStates.get(state.headers), 'range');
	if (rangeHeader === null) {
		headerList = [['content-length', String(fullLength)], ['content-type', type]];
	} else {
		var range = parseSingleRangeHeaderValue(rangeHeader, true);
		if (range === null) return 'failed to fetch the data URL';
		var rangeStart = range[0], rangeEnd = range[1];
		if (rangeStart === null) {
			// A suffix range: the last rangeEnd bytes. For a suffix longer
			// than the Blob, the steps would give a negative start; HTTP
			// selects the whole representation then (RFC 9110, 14.1.3), and
			// a suffix of no bytes, like a Blob of none, selects nothing,
			// which is a network error here as a start past the end is.
			if (rangeEnd === 0 || fullLength === 0) return "Range start is greater than the blob's size.";
			rangeStart = rangeEnd >= fullLength ? 0 : fullLength - rangeEnd;
			rangeEnd = fullLength - 1;
		} else {
			if (rangeStart >= fullLength) return "Range start is greater than the blob's size.";
			if (rangeEnd === null || rangeEnd >= fullLength) rangeEnd = fullLength - 1;
		}
		// The Blob's bytes never change, so the body may view them.
		bytes = bytes.subarray(rangeStart, rangeEnd + 1);
		status = 206;
		statusText = 'Partial Content';
		headerList = [
			['content-length', String(bytes.length)],
			['content-type', type],
			['content-range', 'bytes ' + rangeStart + '-' + rangeEnd + '/' + fullLength]
		];
	}
	var object = Object.create(Response.prototype);
	var responseState = newResponseState(object, 'basic');
	responseState.url = withoutFragment;
	responseState.status = status;
	responseState.statusText = statusText;
	var headersState = headerStates.get(responseState.headers);
	for (var i = 0; i < headerList.length; i++) headersState.list.push(headerList[i]);
	headersState.guard = 'immutable';
	bodyStates.set(object, bytesBody(bytes));
	return object;
};
// The essence of one Content-Type header value, as response body info's
// content type is. An invalid or missing MIME type is the empty string.
// https://fetch.spec.whatwg.org/#response-body-info
internal.mimeTypeEssence = function(value) {
	var mimeType = parseMIMEType(value);
	return mimeType === null ? '' : mimeEssence(mimeType);
};
internal.createFetchResponse = function(stream, status, statusText, headerList, url, redirected) {
	var object = Object.create(Response.prototype);
	var state = newResponseState(object, 'basic');
	state.url = url || '';
	state.redirected = !!redirected;
	state.status = status;
	state.statusText = statusText || '';
	var headersState = headerStates.get(state.headers);
	for (var i = 0; i < headerList.length; i++) {
		headersState.list.push([asciiLower(headerList[i][0]), headerList[i][1]]);
	}
	headersState.guard = 'immutable';
	if (stream !== null && !nullBodyStatus(status)) bodyStates.set(object, streamBody(stream));
	return object;
};
})();
`
}

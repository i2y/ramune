package ramune

// webMessagingJSSource implements structured cloning and the HTML message
// passing objects on top of the event primitives in webevents.go. It is a
// separate source because the serializer and port transfer logic are tightly
// coupled, while the event classes are needed by lower-level polyfills.
func webMessagingJSSource() string {
	return `
(function() {
'use strict';

var web = globalThis.__webEvents;
// The hidden object through which the platform polyfills (Blob and the rest,
// installed later) give structured cloning their brand checks and clones.
var webInternal = globalThis.__ramuneWebInternal;
if (!webInternal) {
	webInternal = {};
	Object.defineProperty(globalThis, '__ramuneWebInternal', {
		value: webInternal, writable: false, enumerable: false, configurable: true
	});
}
var defineGlobal = web.defineGlobal;
var defineAccessor = web.defineAccessor;
var defineMethod = web.defineMethod;
var defineToStringTag = web.defineToStringTag;
var dictionaryObject = web.dictionaryObject;
var sequenceOf = web.sequenceOf;
var setLength = web.setLength;
var webIDLString = web.webIDLString;
var hasOwn = Object.prototype.hasOwnProperty;
var objectToString = Object.prototype.toString;

function dataCloneError(message) {
	return web.dataCloneError(message || 'The object could not be cloned.');
}

// codedTypeError is the TypeError of a Node.js error code, as Node.js's
// MessagePort, BroadcastChannel and structuredClone throw them.
function codedTypeError(code, message) {
	var error = new TypeError(message);
	error.code = code;
	return error;
}

function invalidArgTypeError(message) {
	return codedTypeError('ERR_INVALID_ARG_TYPE', message);
}

// --- MessageEvent ---

var messageEventStates = new WeakMap();
function messageEventStateOf(object) {
	var state = messageEventStates.get(object);
	if (!state) throw new TypeError('MessageEvent attribute getter called on an incompatible object');
	return state;
}

function convertPorts(value) {
	if (value === undefined) return Object.freeze([]);
	return Object.freeze(sequenceOf(value, 'MessageEvent ports').slice());
}

class MessageEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError('MessageEvent constructor: 1 argument required, but 0 found.');
		super(type, eventInitDict);
		var init = dictionaryObject(eventInitDict);
		messageEventStates.set(this, {
			data: init === null || init.data === undefined ? null : init.data,
			origin: init === null || init.origin === undefined ? '' : webIDLString(init.origin),
			lastEventId: init === null || init.lastEventId === undefined ? '' : webIDLString(init.lastEventId),
			source: init === null || init.source === undefined ? null : init.source,
			ports: init === null ? Object.freeze([]) : convertPorts(init.ports),
			userActivation: null
		});
	}
	get data() { return messageEventStateOf(this).data; }
	get origin() { return messageEventStateOf(this).origin; }
	get lastEventId() { return messageEventStateOf(this).lastEventId; }
	get source() { return messageEventStateOf(this).source; }
	get ports() { return messageEventStateOf(this).ports; }
	get userActivation() { return messageEventStateOf(this).userActivation; }
	initMessageEvent(type, bubbles, cancelable, data, origin, lastEventId, source, ports) {
		if (arguments.length === 0) throw new TypeError('MessageEvent.initMessageEvent: 1 argument required, but 0 found.');
		this.initEvent(type, bubbles, cancelable);
		var state = messageEventStateOf(this);
		state.data = data === undefined ? null : data;
		state.origin = origin === undefined ? '' : webIDLString(origin);
		state.lastEventId = lastEventId === undefined ? '' : webIDLString(lastEventId);
		state.source = source === undefined ? null : source;
		state.ports = ports === undefined ? Object.freeze([]) : convertPorts(ports);
	}
}
setLength(MessageEvent, 1);
setLength(MessageEvent.prototype.initMessageEvent, 3);
defineToStringTag(MessageEvent.prototype, 'MessageEvent');
Object.defineProperty(MessageEvent.prototype, 'constructor', {
	value: MessageEvent, writable: true, enumerable: false, configurable: true
});
['data', 'origin', 'lastEventId', 'source', 'ports', 'userActivation'].forEach(function(name) {
	defineAccessor(MessageEvent.prototype, name, Object.getOwnPropertyDescriptor(MessageEvent.prototype, name).get);
});
defineMethod(MessageEvent.prototype, 'initMessageEvent', MessageEvent.prototype.initMessageEvent);
defineGlobal('MessageEvent', MessageEvent);

// --- MessagePort representation ---

var messagePortToken = {};
var portStates = new WeakMap();

function createPortEndpoint() {
	return {
		entangled: null,
		queue: [],
		// The event loop's source of the port's tasks, as a Node.js port's
		// uv_async_t: the poll phase serves the ports in the order they were
		// made.
		source: web.createTaskSource(),
		// closeQueued is set once the port's close event is queued.
		closeQueued: false,
		enabled: false,
		closed: false,
		taskScheduled: false,
		owner: null,
		// The endpoint's id in the message hub, once the port it belongs to,
		// or the one entangled with it, went to another Runtime; 0 before.
		hubId: 0,
		// Node.js's ref state of the port (hasRef()): ref'd when it gets
		// its first message listener, unref'd when it loses its last one,
		// and set by ref() and unref(). refed is what the hub was told last.
		handleRefed: false,
		refed: false,
		// closeEventFired is set when the port's close event is dispatched:
		// in Node.js the port's handle is closed then, and no longer ref'd.
		closeEventFired: false
	};
}

function portStateOf(object) {
	var state = portStates.get(object);
	if (!state) throw new TypeError('Illegal invocation');
	return state;
}

// createPort makes a port for endpoint. The port owns the endpoint unless
// it is the clone that a transfer makes, which takes it over only once the
// transfer is committed (commitPortTransfer).
function createPort(endpoint, transferClone) {
	var port = new MessagePort(messagePortToken, endpoint);
	if (!transferClone) endpoint.owner = port;
	return port;
}

// The HTML Standard gives each port a task queue which delivery tasks enter
// when postMessage is called; the queue is merely disabled until start().
// Ramune has one flat task queue, so each message gets its own pump task here.
// A pump that runs while the port is disabled is consumed without effect;
// start() posts fresh pumps for every still-queued message. This keeps the
// relative order of messages against tasks created after start() correct.
function* pumpPortMessage(endpoint) {
	if (!endpoint.enabled) return;
	var record = endpoint.queue.shift();
	if (!record) return;
	var owner = endpoint.owner;
	if (!owner) return;
	// A message from another Runtime that could not be deserialized fires
	// messageerror, whose data is the error, as in Node.js.
	var event = new MessageEvent(record.messageError ? 'messageerror' : 'message', {
		data: record.data,
		ports: record.ports
	});
	// Node.js's on('message') listeners get the data.
	web.setNodeEventValue(event, record.data);
	yield* web.dispatchSteps(owner, event, true);
}

function transferArrayBuffer(buffer) {
	if (isDetached(buffer)) throw dataCloneError('Cannot transfer object of unsupported type.');
	try {
		if (typeof buffer.transfer === 'function') {
			var moved = buffer.transfer();
			transferredArrayBuffers.add(buffer);
			return moved;
		}
	} catch (_) {}
	throw dataCloneError('Cannot transfer object of unsupported type.');
}

// commitPortTransfer detaches port and gives its endpoint to clone, the port
// that serialization made for it.
function commitPortTransfer(port, clone) {
	var state = portStates.get(port);
	if (!state || state.transferred || state.endpoint.closed) {
		throw dataCloneError('MessagePort in transfer list is already detached');
	}
	state.transferred = true;
	state.endpoint.owner = clone;
	// The clone has no listeners yet.
	state.endpoint.handleRefed = false;
	updateHubRef(state.endpoint);
}

// --- Structured serialization ---

var transferredArrayBuffers = new WeakSet();

// The marks of Node.js's markAsUntransferable() and markAsUncloneable(),
// which the Node.js compatibility layer sets: an object marked untransferable
// cannot be in a transfer list, and one marked uncloneable cannot be cloned.
// An ArrayBuffer or a view cannot be marked uncloneable.
var untransferableObjects = new WeakSet();
var uncloneableObjects = new WeakSet();

function checkTransferable(item) {
	if (untransferableObjects.has(item)) throw dataCloneError('Cannot transfer object of unsupported type.');
}

function checkCloneable(value) {
	if (uncloneableObjects.has(value)) throw dataCloneError('Cannot clone object of unsupported type.');
}

// V8's detail string for a value its serializer cannot clone: a function's
// source, a symbol's description, or #<ConstructorName> for an object.
function detailObjectName(value) {
	if (value === globalThis) return 'Object';
	if (typeof Promise === 'function' && value instanceof Promise) return 'Promise';
	if (typeof WeakMap === 'function' && value instanceof WeakMap) return 'WeakMap';
	if (typeof WeakSet === 'function' && value instanceof WeakSet) return 'WeakSet';
	if (typeof WeakRef === 'function' && value instanceof WeakRef) return 'WeakRef';
	if (typeof FinalizationRegistry === 'function' && value instanceof FinalizationRegistry) return 'FinalizationRegistry';
	var tag = '';
	try { tag = objectToString.call(value); } catch (_) {}
	if (tag.substring(0, 8) === '[object ' && tag.charAt(tag.length - 1) === ']') {
		var tagName = tag.substring(8, tag.length - 1);
		if (tagName !== 'Object') return tagName;
	}
	try {
		var proto = Object.getPrototypeOf(value);
		while (proto) {
			var constructor = proto.constructor;
			if (constructor && typeof constructor.name === 'string' && constructor.name !== '') return constructor.name;
			proto = Object.getPrototypeOf(proto);
		}
	} catch (_) {}
	return 'Object';
}

function uncloneableDetail(value) {
	if (typeof value === 'function') {
		try {
			var source = Function.prototype.toString.call(value);
			var open = source.indexOf('{');
			var close = source.lastIndexOf('}');
			if (open >= 0 && close > open &&
				source.substring(open + 1, close).replace(/\s+/g, '') === '[nativecode]') {
				// JavaScriptCore prints native functions over several lines;
				// V8, which Ekuma already follows, uses one line.
				return source.replace(/\s+/g, ' ').replace(/^\s+|\s+$/g, '');
			}
			return source;
		} catch (_) {}
	} else if (typeof value === 'symbol') {
		try { return Symbol.prototype.toString.call(value); } catch (_) {}
	}
	return '#<' + detailObjectName(value) + '>';
}

function throwUncloneable(value) {
	throw dataCloneError(uncloneableDetail(value) + ' could not be cloned.');
}

function usesDetailCloneError(value) {
	return value === globalThis ||
		(typeof Promise === 'function' && value instanceof Promise) ||
		(typeof WeakMap === 'function' && value instanceof WeakMap) ||
		(typeof WeakSet === 'function' && value instanceof WeakSet) ||
		(typeof WeakRef === 'function' && value instanceof WeakRef) ||
		(typeof FinalizationRegistry === 'function' && value instanceof FinalizationRegistry);
}

function needsTransferObject(value) {
	if (portStates.has(value)) return true;
	if (messageChannelStates !== undefined && messageChannelStates.has(value)) return true;
	var streamNames = ['ReadableStream', 'WritableStream', 'TransformStream'];
	for (var i = 0; i < streamNames.length; i++) {
		var ctor = globalThis[streamNames[i]];
		if (typeof ctor === 'function') {
			try { if (value instanceof ctor) return true; } catch (_) {}
		}
	}
	return false;
}

function throwPlatformCloneError(value) {
	if (needsTransferObject(value)) {
		throw dataCloneError('Object that needs transfer was found in message but not listed in transferList');
	}
	if (usesDetailCloneError(value)) throwUncloneable(value);
	throw dataCloneError('Cannot clone object of unsupported type.');
}

// SharedArrayBuffers are what the step that installs them later
// (sharedbuf_*.go) gives webInternal.sharedMemory: is(value), clone(buffer),
// pack(buffers) and unpack(parcel). Without it, an engine's own are cloned
// as themselves and cannot leave the Runtime.
var engineSharedArrayBufferByteLength = typeof SharedArrayBuffer === 'function' ?
	(Object.getOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength') || {}).get : undefined;
function isSharedArrayBuffer(value) {
	var shared = webInternal.sharedMemory;
	if (shared !== undefined) return shared.is(value);
	if (typeof engineSharedArrayBufferByteLength !== 'function' || typeof value !== 'object' || value === null) return false;
	try {
		Reflect.apply(engineSharedArrayBufferByteLength, value, []);
		return true;
	} catch (notShared) {
		return false;
	}
}
// The BufferSource conversions of the other platform objects reject what
// this tells: a buffer that passes ArrayBuffer's brand check may be one of
// NodeCompat's SharedArrayBuffers on JavaScriptCore.
webInternal.isSharedArrayBuffer = isSharedArrayBuffer;

// A SharedArrayBuffer's clone is another SharedArrayBuffer over its memory.
function cloneSharedArrayBuffer(value) {
	var shared = webInternal.sharedMemory;
	return shared !== undefined ? shared.clone(value) : value;
}

function cloneArrayBufferContents(buffer) {
	if (isDetached(buffer)) throw dataCloneError('An ArrayBuffer is detached and could not be cloned.');
	var length = buffer.byteLength;
	var copy;
	if (buffer.resizable) copy = new ArrayBuffer(length, { maxByteLength: buffer.maxByteLength });
	else copy = new ArrayBuffer(length);
	new Uint8Array(copy).set(new Uint8Array(buffer));
	return copy;
}

function copyErrorStack(input, output) {
	if (typeof input.stack === 'string') {
		try { output.stack = input.stack; } catch (_) {}
	}
}

function cloneError(value, memory) {
	var output = web.cloneDOMException(value);
	if (output !== undefined) {
		memory.set(value, output);
		copyErrorStack(value, output);
		return output;
	}
	var constructors = {
		Error: Error, EvalError: EvalError, RangeError: RangeError,
		ReferenceError: ReferenceError, SyntaxError: SyntaxError,
		TypeError: TypeError, URIError: URIError
	};
	var Ctor = constructors[value.name] || Error;
	if (hasOwn.call(value, 'message')) output = new Ctor(value.message);
	else output = new Ctor();
	memory.set(value, output);
	if (hasOwn.call(value, 'cause')) {
		Object.defineProperty(output, 'cause', {
			value: serializeValue(value.cause, memory), writable: true, enumerable: false, configurable: true
		});
	}
	copyErrorStack(value, output);
	return output;
}

function isKnownPlatformObject(value) {
	if (value === globalThis) return true;
	if (typeof Promise === 'function' && value instanceof Promise) return true;
	if (typeof WeakMap === 'function' && value instanceof WeakMap) return true;
	if (typeof WeakSet === 'function' && value instanceof WeakSet) return true;
	if (typeof WeakRef === 'function' && value instanceof WeakRef) return true;
	if (typeof FinalizationRegistry === 'function' && value instanceof FinalizationRegistry) return true;
	if (portStates.has(value)) return true;
	if (typeof Event === 'function' && value instanceof Event) return true;
	if (typeof EventTarget === 'function' && value instanceof EventTarget) return true;
	var names = [
		'Response', 'Request', 'Headers',
		'ReadableStream', 'WritableStream', 'TransformStream',
		'MessageChannel',
		'URL', 'URLSearchParams', 'URLPattern',
		'FormData', 'Location'
	];
	// Ramune's platform objects are plain-script constructors whose prototype
	// objects sometimes lack a constructor back-reference, so test instances
	// against the live constructors as well as constructor names in the chain.
	for (var ni = 0; ni < names.length; ni++) {
		var ctor = globalThis[names[ni]];
		if (typeof ctor === 'function') {
			try { if (value instanceof ctor) return true; } catch (_) {}
		}
	}
	var namesByName = {};
	for (var nb = 0; nb < names.length; nb++) namesByName[names[nb]] = true;
	var proto = Object.getPrototypeOf(value);
	while (proto) {
		if (proto.constructor && namesByName[proto.constructor.name]) return true;
		proto = Object.getPrototypeOf(proto);
	}
	return false;
}

var platformObjectSerializers = [];

var typedArrayName = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), Symbol.toStringTag).get;
var typedArrayConstructors = {
	Int8Array: Int8Array, Uint8Array: Uint8Array, Uint8ClampedArray: Uint8ClampedArray,
	Int16Array: Int16Array, Uint16Array: Uint16Array, Int32Array: Int32Array, Uint32Array: Uint32Array,
	Float32Array: Float32Array, Float64Array: Float64Array,
	BigInt64Array: BigInt64Array, BigUint64Array: BigUint64Array
};
if (typeof Float16Array === 'function') typedArrayConstructors.Float16Array = Float16Array;

// Own data properties of a clone are created, never assigned: assigning a
// key named __proto__ would change the clone's prototype instead.
function createDataProperty(object, key, value) {
	if (key === '__proto__') {
		Object.defineProperty(object, key, { value: value, writable: true, enumerable: true, configurable: true });
	} else {
		object[key] = value;
	}
}

function isDetached(buffer) {
	return transferredArrayBuffers.has(buffer) || buffer.detached === true;
}

function isError(value) {
	if (typeof Error.isError === 'function') return Error.isError(value);
	return value instanceof Error || objectToString.call(value) === '[object Error]';
}

// A view's internal slots, read through the intrinsic accessors: own
// properties or a changed prototype do not change what is serialized.
function intrinsicGetter(object, name) {
	var descriptor = Object.getOwnPropertyDescriptor(object, name);
	return descriptor && descriptor.get;
}
var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
var typedArrayBuffer = intrinsicGetter(typedArrayPrototype, 'buffer');
var typedArrayByteOffset = intrinsicGetter(typedArrayPrototype, 'byteOffset');
var typedArrayByteLength = intrinsicGetter(typedArrayPrototype, 'byteLength');
var typedArrayLength = intrinsicGetter(typedArrayPrototype, 'length');
// Throws a TypeError for a typed array out of bounds, detached ones included.
var typedArrayValues = typedArrayPrototype.values;
var dataViewBuffer = intrinsicGetter(DataView.prototype, 'buffer');
var dataViewByteOffset = intrinsicGetter(DataView.prototype, 'byteOffset');
var dataViewByteLength = intrinsicGetter(DataView.prototype, 'byteLength');
// Throws a TypeError for a DataView out of bounds, detached ones included,
// and a RangeError for one in bounds that has no byte at the index. (Ekuma's
// byteLength accessor gives 0 for a DataView out of bounds, where it should
// throw.)
var dataViewGetUint8 = DataView.prototype.getUint8;
var arrayBufferByteLength = intrinsicGetter(ArrayBuffer.prototype, 'byteLength');
var arrayBufferResizable = intrinsicGetter(ArrayBuffer.prototype, 'resizable');
var arrayBufferMaxByteLength = intrinsicGetter(ArrayBuffer.prototype, 'maxByteLength');
var arrayBufferResize = ArrayBuffer.prototype.resize;

// A transfer list entry is an ArrayBuffer only when it has ArrayBuffer's
// internal slots. instanceof alone accepts an object or a proxy that merely
// has ArrayBuffer.prototype in its chain, which Node.js rejects as invalid.
function hasArrayBufferSlots(value) {
	try {
		arrayBufferByteLength.call(value);
		return true;
	} catch (_) {
		return false;
	}
}

function isNonSharedArrayBuffer(value) {
	return hasArrayBufferSlots(value) && !isSharedArrayBuffer(value);
}

function viewInBounds(view, isDataView) {
	try {
		if (isDataView) dataViewGetUint8.call(view, 0);
		else typedArrayValues.call(view);
		return true;
	} catch (e) {
		return isDataView && e instanceof RangeError;
	}
}

// tracksLength reports whether a view of a resizable ArrayBuffer follows the
// buffer's length: whether its [[ArrayLength]] or [[ByteLength]] is auto.
// No accessor reflects that, and only a view that reaches the end of its
// buffer can, so this resizes the buffer by one element and back, with no
// script running in between, and puts back the bytes the shrinking dropped.
// A view that tracks the length grows or shrinks with the buffer; one of a
// fixed length stays the same or goes out of bounds.
function tracksLength(view, isDataView, buffer, byteOffset, byteLength, elementSize) {
	if (typeof arrayBufferResize !== 'function' || !arrayBufferResizable || !arrayBufferResizable.call(buffer)) return false;
	var bufferLength = arrayBufferByteLength.call(buffer);
	if (bufferLength - byteOffset - byteLength >= elementSize) return false;
	var currentByteLength = function() {
		return isDataView ? dataViewByteLength.call(view) : typedArrayByteLength.call(view);
	};
	if (bufferLength + elementSize <= arrayBufferMaxByteLength.call(buffer)) {
		arrayBufferResize.call(buffer, bufferLength + elementSize);
		var grown = currentByteLength();
		arrayBufferResize.call(buffer, bufferLength);
		return grown !== byteLength;
	}
	// The buffer cannot grow by an element. A view of no bytes at its very
	// end then behaves the same whether it tracks the length or not.
	if (bufferLength - elementSize < byteOffset) return false;
	var Bytes = typedArrayConstructors.Uint8Array;
	var dropped = new Bytes(elementSize);
	dropped.set(new Bytes(buffer, bufferLength - elementSize, elementSize));
	arrayBufferResize.call(buffer, bufferLength - elementSize);
	var tracking = viewInBounds(view, isDataView);
	arrayBufferResize.call(buffer, bufferLength);
	new Bytes(buffer, bufferLength - elementSize, elementSize).set(dropped);
	return tracking;
}

function serializeView(value, memory) {
	var name = typedArrayName.call(value);
	var isDataView = name === undefined;
	var source = isDataView ? dataViewBuffer.call(value) : typedArrayBuffer.call(value);
	if (isDetached(source)) throw dataCloneError('An ArrayBuffer is detached and could not be cloned.');
	if (!viewInBounds(value, isDataView)) throw dataCloneError('ArrayBufferView is out of bounds');
	var byteOffset = isDataView ? dataViewByteOffset.call(value) : typedArrayByteOffset.call(value);
	var byteLength = isDataView ? dataViewByteLength.call(value) : typedArrayByteLength.call(value);
	var Ctor = isDataView ? DataView : typedArrayConstructors[name];
	var elementSize = isDataView ? 1 : Ctor.BYTES_PER_ELEMENT;
	var tracking = !isSharedArrayBuffer(source) && tracksLength(value, isDataView, source, byteOffset, byteLength, elementSize);
	var buffer = serializeValue(source, memory);
	var output;
	if (tracking) output = new Ctor(buffer, byteOffset);
	else if (isDataView) output = new DataView(buffer, byteOffset, byteLength);
	else output = new Ctor(buffer, byteOffset, typedArrayLength.call(value));
	memory.set(value, output);
	return output;
}

function serializeValue(value, memory) {
	var type = typeof value;
	if (value === null || type === 'undefined' || type === 'boolean' || type === 'number' || type === 'string' || type === 'bigint') return value;
	if (type === 'function' || type === 'symbol') throwUncloneable(value);
	if (memory.has(value)) return memory.get(value);

	// instanceof keeps ArrayBuffer's brand check, whose exception is costly,
	// off the other objects, as the classes below are told by instanceof too;
	// the brand check then tells an ArrayBuffer from an object that only
	// inherits from ArrayBuffer.prototype, which clones as an ordinary object.
	if (value instanceof ArrayBuffer && isNonSharedArrayBuffer(value)) {
		var bufferCopy = cloneArrayBufferContents(value);
		memory.set(value, bufferCopy);
		return bufferCopy;
	}
	if (ArrayBuffer.isView(value)) return serializeView(value, memory);
	checkCloneable(value);
	if (value === globalThis) throwPlatformCloneError(value);

	// Hot-path: plain objects and arrays are the common case in libraries.
	// Any object whose immediate prototype is Object.prototype (or which has
	// no prototype) is an ordinary object for the purposes of serialization.
	if (Array.isArray(value)) {
		var fastArray = [];
		fastArray.length = value.length;
		memory.set(value, fastArray);
		var fastKeys = Object.keys(value);
		for (var fa = 0; fa < fastKeys.length; fa++) {
			var fastKey = fastKeys[fa];
			createDataProperty(fastArray, fastKey, serializeValue(value[fastKey], memory));
		}
		return fastArray;
	}
	var fastProto = Object.getPrototypeOf(value);
	if (fastProto === Object.prototype || fastProto === null) {
		var fastObject = {};
		memory.set(value, fastObject);
		var fastObjKeys = Object.keys(value);
		for (var fo = 0; fo < fastObjKeys.length; fo++) {
			var fastObjKey = fastObjKeys[fo];
			createDataProperty(fastObject, fastObjKey, serializeValue(value[fastObjKey], memory));
		}
		return fastObject;
	}
	// The brand check of a SharedArrayBuffer throws for every other object,
	// which made it the most expensive check of the hot path on Ekuma; past
	// the fast paths, a SharedArrayBuffer whose prototype is Object.prototype
	// or null clones as an ordinary object, as the fast path clones any object
	// with internal slots.
	if (isSharedArrayBuffer(value)) {
		var sharedClone = cloneSharedArrayBuffer(value);
		memory.set(value, sharedClone);
		return sharedClone;
	}

	var tag = objectToString.call(value);
	if (tag === '[object Boolean]') {
		var boolCopy = new Boolean(Boolean.prototype.valueOf.call(value));
		memory.set(value, boolCopy);
		return boolCopy;
	}
	if (tag === '[object Number]') {
		var numberCopy = new Number(Number.prototype.valueOf.call(value));
		memory.set(value, numberCopy);
		return numberCopy;
	}
	if (tag === '[object String]') {
		var stringCopy = new String(String.prototype.valueOf.call(value));
		memory.set(value, stringCopy);
		return stringCopy;
	}
	if (tag === '[object BigInt]') {
		var bigIntCopy = Object(BigInt.prototype.valueOf.call(value));
		memory.set(value, bigIntCopy);
		return bigIntCopy;
	}
	if (value instanceof Date) {
		var dateCopy = new Date(value.getTime());
		memory.set(value, dateCopy);
		return dateCopy;
	}
	if (value instanceof RegExp) {
		var regexpCopy = new RegExp(value.source, value.flags);
		memory.set(value, regexpCopy);
		return regexpCopy;
	}
	if (value instanceof DOMException || isError(value)) return cloneError(value, memory);

	for (var psi = 0; psi < platformObjectSerializers.length; psi++) {
		var platformClone = platformObjectSerializers[psi](value, memory);
		if (platformClone !== undefined) return platformClone;
	}

	if (typeof webInternal.isBlob === 'function' && webInternal.isBlob(value)) {
		var blobCopy = webInternal.cloneBlob(value);
		memory.set(value, blobCopy);
		return blobCopy;
	}

	if (value instanceof Map) {
		var mapCopy = new Map();
		memory.set(value, mapCopy);
		value.forEach(function(mapValue, mapKey) {
			mapCopy.set(serializeValue(mapKey, memory), serializeValue(mapValue, memory));
		});
		return mapCopy;
	}
	if (value instanceof Set) {
		var setCopy = new Set();
		memory.set(value, setCopy);
		value.forEach(function(setValue) {
			setCopy.add(serializeValue(setValue, memory));
		});
		return setCopy;
	}
	if (isKnownPlatformObject(value)) throwPlatformCloneError(value);

	// Class instances and other ordinary objects serialize as plain objects.
	var objectCopy = {};
	memory.set(value, objectCopy);
	var keys = Object.keys(value);
	for (var i = 0; i < keys.length; i++) {
		var key = keys[i];
		createDataProperty(objectCopy, key, serializeValue(value[key], memory));
	}
	return objectCopy;
}

function convertTransferList(value, operation) {
	if (value === undefined) return [];
	return sequenceOf(value, operation);
}

function isObjectValue(value) {
	return value !== null && (typeof value === 'object' || typeof value === 'function');
}

// iterateTransfer reads value through the iterator protocol, as the WebIDL
// conversion of a sequence does, and returns undefined when value is not an
// object or its iterator protocol has the wrong shape. Exceptions of user
// code, such as a throwing next(), propagate.
function iterateTransfer(value) {
	if (!isObjectValue(value)) return undefined;
	var method = value[Symbol.iterator];
	if (typeof method !== 'function') return undefined;
	var iterator = method.call(value);
	if (!isObjectValue(iterator)) return undefined;
	var next = iterator.next;
	if (typeof next !== 'function') return undefined;
	var result = [];
	for (;;) {
		var step = next.call(iterator);
		if (!isObjectValue(step)) return undefined;
		if (step.done) return result;
		result.push(step.value);
	}
}

// readTransferIterable is ReadIterable of Node.js's node_messaging.cc, which
// reads the transfer list of postMessage: an Array by its length and
// indices, another object through its iterator.
function readTransferIterable(value) {
	if (!Array.isArray(value)) return iterateTransfer(value);
	var length = value.length;
	var result = [];
	for (var i = 0; i < length; i++) result.push(value[i]);
	return result;
}

function convertStructuredCloneTransfer(value) {
	var transfer = iterateTransfer(value);
	if (transfer === undefined) {
		throw invalidArgTypeError("Failed to execute 'structuredClone': transfer in Options cannot be converted to sequence.");
	}
	for (var i = 0; i < transfer.length; i++) {
		var item = transfer[i];
		if ((typeof item !== 'object' && typeof item !== 'function') || item === null) {
			throw invalidArgTypeError("Failed to execute 'structuredClone': transfer in Options[" + i + '] is not an object.');
		}
	}
	return transfer;
}

function validateTransferList(transfer, sourcePort) {
	var seen = new Set();
	var ports = new Map();
	for (var i = 0; i < transfer.length; i++) {
		var item = transfer[i];
		checkTransferable(item);
		var duplicateType = null;
		if (isNonSharedArrayBuffer(item)) {
			if (isDetached(item)) throw dataCloneError('Cannot transfer object of unsupported type.');
			duplicateType = 'ArrayBuffer';
		} else if (portStates.has(item)) {
			if (sourcePort && item === sourcePort) throw dataCloneError('Transfer list contains source port');
			var state = portStates.get(item);
			if (state.transferred || state.endpoint.closed) throw dataCloneError('MessagePort in transfer list is already detached');
			duplicateType = 'MessagePort';
		} else {
			throw dataCloneError('Found invalid value in transferList.');
		}
		if (seen.has(item)) throw dataCloneError('Transfer list contains duplicate ' + duplicateType);
		seen.add(item);
		if (duplicateType === 'MessagePort') ports.set(item, ports.size);
	}
	return ports;
}

function serializeWithTransfer(value, transferInput, sourcePort) {
	var transfer = convertTransferList(transferInput, 'transfer list');
	validateTransferList(transfer, sourcePort);
	var i;

	// As StructuredSerializeWithTransfer does, serialize first and transfer
	// afterwards, so that serialization, the getters it calls included, sees
	// the transferred objects as they were: a view over a transferred buffer
	// is read while the buffer is still attached, and nothing is transferred
	// when serialization throws. A transferred buffer is serialized as its
	// contents, which the transfer then takes from it; a port's clone takes
	// over its endpoint then.
	var memory = new Map();
	var portClones = [];
	for (i = 0; i < transfer.length; i++) {
		if (portStates.has(transfer[i])) {
			var portClone = createPort(portStates.get(transfer[i]).endpoint, true);
			memory.set(transfer[i], portClone);
			portClones.push(portClone);
		}
	}
	var serialized = serializeValue(value, memory);
	for (i = 0; i < transfer.length; i++) {
		var transferable = transfer[i];
		if (isNonSharedArrayBuffer(transferable)) transferArrayBuffer(transferable);
		else commitPortTransfer(transferable, memory.get(transferable));
	}
	return {
		value: serialized,
		transferredPorts: portClones
	};
}

// transferArgument is the transfer list of postMessage's second argument,
// read as Node.js's MessagePort reads it: the argument when it is an
// iterable, otherwise the transfer member of the options object it is.
function transferArgument(value) {
	if (value === undefined || value === null) return [];
	if (!isObjectValue(value)) throw invalidArgTypeError('Optional transferList argument must be an iterable');
	var transfer = readTransferIterable(value);
	if (transfer !== undefined) return transfer;
	var option = value.transfer;
	if (option === undefined) return [];
	transfer = readTransferIterable(option);
	if (transfer === undefined) throw invalidArgTypeError('Optional options.transfer argument must be an iterable');
	return transfer;
}

// --- MessagePort / MessageChannel ---

class MessagePort extends EventTarget {
	constructor(token, endpoint) {
		super();
		if (token !== messagePortToken) throw codedTypeError('ERR_CONSTRUCT_CALL_INVALID', 'Constructor cannot be called');
		portStates.set(this, {
			endpoint: endpoint,
			transferred: false
		});
		// Node.js refs a port when it gets its first message listener, and
		// unrefs it when it loses its last (setupPortReferencing in
		// lib/internal/worker/io.js).
		var port = this;
		web.setListenerHook(this, function(type, count, added) {
			if (type !== 'message') return;
			var portState = portStates.get(port);
			if (!portState || portState.transferred) return;
			var portEndpoint = portState.endpoint;
			if (added && count === 1) portEndpoint.handleRefed = true;
			else if (!added && count === 0) portEndpoint.handleRefed = false;
			else return;
			updateHubRef(portEndpoint);
		});
	}
	postMessage(message, transferOrOptions) {
		var state = portStateOf(this);
		if (arguments.length === 0) throw codedTypeError('ERR_MISSING_ARGS', 'Not enough arguments to MessagePort.postMessage');
		var transfer = transferArgument(transferOrOptions);
		var endpoint = state.endpoint;
		// Node.js serializes and transfers even when this port is closed or
		// was itself transferred, then drops the message: the errors still
		// surface, a valid transfer list is still detached, and the ports the
		// message carries are closed, which their entangled ports learn.
		if (endpoint.hubId !== 0) {
			var outgoing = serializeForHub(message, transfer, this);
			// The hub drops a message to a closed port itself.
			if (!state.transferred && !endpoint.closed) hub.post(endpoint.hubId, '', outgoing.data, outgoing.ports, outgoing.shared, outgoing.buffers);
			else for (var i = 0; i < outgoing.portIds.length; i++) hub.close(outgoing.portIds[i]);
			return;
		}
		var serialized = serializeWithTransfer(message, transfer, this);
		var target = endpoint.entangled;
		if (state.transferred || !target || endpoint.closed) {
			for (var j = 0; j < serialized.transferredPorts.length; j++) {
				closeEndpoint(portStates.get(serialized.transferredPorts[j]).endpoint);
			}
			return;
		}
		target.queue.push({
			data: serialized.value,
			ports: Object.freeze(serialized.transferredPorts.slice())
		});
		web.queueSteps(function() { return pumpPortMessage(target); }, target.source);
	}
	start() {
		var state = portStateOf(this);
		if (!state.transferred && !state.endpoint.enabled) {
			var endpoint = state.endpoint;
			endpoint.enabled = true;
			for (var i = 0; i < endpoint.queue.length; i++) {
				web.queueSteps(function() { return pumpPortMessage(endpoint); }, endpoint.source);
			}
			updateHubRef(endpoint);
		}
	}
	close() {
		var state = portStateOf(this);
		if (state.transferred) return;
		closeEndpoint(state.endpoint);
	}
}

defineToStringTag(MessagePort.prototype, 'MessagePort');
Object.defineProperty(MessagePort.prototype, 'constructor', {
	value: MessagePort, writable: true, enumerable: false, configurable: true
});
Object.defineProperty(MessagePort, 'length', { value: 0, configurable: true });
[['postMessage', 1], ['start', 0], ['close', 0]].forEach(function(pair) {
	setLength(MessagePort.prototype[pair[0]], pair[1]);
	defineMethod(MessagePort.prototype, pair[0], MessagePort.prototype[pair[0]]);
});
// The close event is Node's (worker_threads), so no onclose: neither the
// HTML Standard's MessagePort nor Node's has one.
web.defineEventHandlerAttribute(MessagePort.prototype, 'message', 'onmessage');
web.defineEventHandlerAttribute(MessagePort.prototype, 'messageerror', 'onmessageerror');
['onmessage', 'onmessageerror'].forEach(function(propertyName) {
	var desc = Object.getOwnPropertyDescriptor(MessagePort.prototype, propertyName);
	var originalSet = desc.set;
	defineAccessor(MessagePort.prototype, propertyName, desc.get, function(value) {
		originalSet.call(this, value);
		if (typeof value === 'function') this.start();
	});
});
defineGlobal('MessagePort', MessagePort);

var messageChannelStates = new WeakMap();
class MessageChannel {
	constructor() {
		var endpoint1 = createPortEndpoint();
		var endpoint2 = createPortEndpoint();
		endpoint1.entangled = endpoint2;
		endpoint2.entangled = endpoint1;
		messageChannelStates.set(this, {
			port1: createPort(endpoint1),
			port2: createPort(endpoint2)
		});
	}
	get port1() {
		var state = messageChannelStates.get(this);
		if (!state) throw new TypeError('MessageChannel port getter called on an incompatible object');
		return state.port1;
	}
	get port2() {
		var state = messageChannelStates.get(this);
		if (!state) throw new TypeError('MessageChannel port getter called on an incompatible object');
		return state.port2;
	}
}
defineToStringTag(MessageChannel.prototype, 'MessageChannel');
Object.defineProperty(MessageChannel.prototype, 'constructor', {
	value: MessageChannel, writable: true, enumerable: false, configurable: true
});
['port1', 'port2'].forEach(function(name) {
	defineAccessor(MessageChannel.prototype, name, Object.getOwnPropertyDescriptor(MessageChannel.prototype, name).get);
});
defineGlobal('MessageChannel', MessageChannel);

// --- BroadcastChannel (HTML, "Broadcasting to other browsing contexts") ---

// A Runtime is one agent with one global, so a message reaches the channels
// of the same name in it, in the order they were made. A channel is listed
// until it is closed.
var broadcastChannels = [];
var broadcastChannelStates = new WeakMap();

// Node's util.inspect, which BroadcastChannel's inspect.custom calls as
// Node's does (lib/internal/worker/io.js); the inspect module loads on first
// use.
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');

function broadcastChannelStateOf(object) {
	var state = broadcastChannelStates.get(object);
	if (!state) throw codedTypeError('ERR_INVALID_THIS', 'Value of "this" must be of type BroadcastChannel');
	return state;
}

// The task postMessage() queues for a destination: deserialize the message
// in it, and fire message, or messageerror when that fails. origin is the
// serialization of the sender's origin.
function* deliverBroadcast(destination, serialized, origin) {
	if (broadcastChannelStates.get(destination).closed) return;
	var data, failed = false;
	try {
		data = serializeWithTransfer(serialized, [], null).value;
	} catch (e) {
		failed = true;
	}
	if (failed) {
		yield* web.dispatchSteps(destination, new MessageEvent('messageerror', { origin: origin }), true);
		return;
	}
	yield* web.dispatchSteps(destination, new MessageEvent('message', { data: data, origin: origin }), true);
}

// The tasks of every channel's messages come from one source, the
// environment's: HTML queues them on the DOM manipulation task source, so
// they run in the order they were posted. (Node.js gives each channel a
// MessagePort of its own, whose messages go in the order the channels were
// made.)
function queueBroadcast(destination, serialized, origin) {
	web.queueSteps(function() { return deliverBroadcast(destination, serialized, origin); });
}

class BroadcastChannel extends EventTarget {
	constructor(name) {
		if (arguments.length === 0) throw codedTypeError('ERR_MISSING_ARGS', 'The "name" argument must be specified');
		name = webIDLString(name);
		super();
		broadcastChannelStates.set(this, { name: name, closed: false });
		broadcastChannels.push(this);
	}
	get name() { return broadcastChannelStateOf(this).name; }
	postMessage(message) {
		var state = broadcastChannelStateOf(this);
		if (arguments.length === 0) throw codedTypeError('ERR_MISSING_ARGS', 'The "message" argument must be specified');
		if (state.closed) throw web.invalidStateError('BroadcastChannel is closed.');
		// The message is serialized once, and each destination deserializes it
		// in its own task: a clone of the clone, which only holds what the
		// serialization kept.
		var serialized = serializeWithTransfer(message, [], null).value;
		// The environment's origin: "null", an opaque origin's, unless the
		// embedder gave the global a location (see the URL polyfill's
		// environmentOrigin).
		var origin = globalThis.__ramuneWebInternal.environmentOrigin();
		for (var i = 0; i < broadcastChannels.length; i++) {
			var destination = broadcastChannels[i];
			if (destination === this || broadcastChannelStates.get(destination).name !== state.name) continue;
			queueBroadcast(destination, serialized, origin);
		}
	}
	close() {
		var state = broadcastChannelStateOf(this);
		if (state.closed) return;
		state.closed = true;
		var i = broadcastChannels.indexOf(this);
		if (i >= 0) broadcastChannels.splice(i, 1);
	}
	// Node's: active until it is closed.
	[customInspectSymbol](depth, options) {
		var state = broadcastChannelStateOf(this);
		if (depth < 0)
			return 'BroadcastChannel';

		const opts = {
			...options,
			depth: options.depth == null ? null : options.depth - 1,
		};

		return 'BroadcastChannel ' + ramuneUtil.load().inspect({
			name: state.name,
			active: !state.closed,
		}, opts);
	}
}
defineToStringTag(BroadcastChannel.prototype, 'BroadcastChannel');
Object.defineProperty(BroadcastChannel.prototype, 'constructor', {
	value: BroadcastChannel, writable: true, enumerable: false, configurable: true
});
setLength(BroadcastChannel, 1);
defineAccessor(BroadcastChannel.prototype, 'name', Object.getOwnPropertyDescriptor(BroadcastChannel.prototype, 'name').get);
[['postMessage', 1], ['close', 0]].forEach(function(pair) {
	setLength(BroadcastChannel.prototype[pair[0]], pair[1]);
	defineMethod(BroadcastChannel.prototype, pair[0], BroadcastChannel.prototype[pair[0]]);
});
web.defineEventHandlerAttribute(BroadcastChannel.prototype, 'message', 'onmessage');
web.defineEventHandlerAttribute(BroadcastChannel.prototype, 'messageerror', 'onmessageerror');
defineGlobal('BroadcastChannel', BroadcastChannel);

// --- structuredClone ---

defineGlobal('structuredClone', Object.defineProperty(function structuredClone(value, options) {
	// Node.js's message, which its ERR_MISSING_ARGS wraps once more.
	if (arguments.length === 0) throw codedTypeError('ERR_MISSING_ARGS', 'The "The value argument must be specified" argument must be specified');
	var transfer;
	if (options === undefined || options === null) transfer = [];
	else {
		if (typeof options !== 'object' && typeof options !== 'function') {
			throw invalidArgTypeError("Failed to execute 'structuredClone': Options cannot be converted to a dictionary");
		}
		var dict = dictionaryObject(options);
		transfer = dict.transfer === undefined ? [] : convertStructuredCloneTransfer(dict.transfer);
	}
	return serializeWithTransfer(value, transfer, null).value;
}, 'length', { value: 1, configurable: true }));

// --- Messages across Runtimes ---
//
// A message for another Runtime (a Worker's, or one a MessagePort that was
// transferred to another Runtime sends) cannot carry this realm's objects. It
// is serialized to a record that the other Runtime deserializes: JSON text,
// the contents of the ArrayBuffers and Blobs it refers to beside it, and the
// message hub endpoints of the MessagePorts it transfers (messagehub.go).
// serializeRecord takes the steps of serializeValue
// (StructuredSerializeInternal) with the same checks, writing the record of
// a value instead of making its copy. In the record, a string, boolean, null
// or finite number other than -0 stands for itself, and an array is a tagged
// entry; each object gets the next index in the order it is first
// serialized, and a later reference to it is ['r', index].

// The natives of the message hub, which the Node.js compatibility layer
// attaches; without them no port leaves the Runtime.
var hub = null;
// The endpoints of this Runtime's ports that the hub entangles, by hub id.
var hubEndpoints = new Map();
// The Workers' and other receivers' functions for the hub endpoints that are
// not a MessagePort's, by hub id: receive(kind, data, ports, code, buffers).
var hubReceivers = new Map();

function encodeNumber(n) {
	if (n !== n) return ['n', 'NaN'];
	if (n === Infinity) return ['n', 'Infinity'];
	if (n === -Infinity) return ['n', '-Infinity'];
	if (n === 0 && 1 / n < 0) return ['n', '-0'];
	return n;
}

function decodeNumber(record) {
	if (typeof record === 'number') return record;
	switch (record[1]) {
	case 'NaN': return NaN;
	case 'Infinity': return Infinity;
	case '-Infinity': return -Infinity;
	case '-0': return -0;
	}
	throw dataCloneError('The message is corrupt');
}

var errorConstructors = {
	__proto__: null,
	Error: Error, EvalError: EvalError, RangeError: RangeError,
	ReferenceError: ReferenceError, SyntaxError: SyntaxError,
	TypeError: TypeError, URIError: URIError
};

// The state of one serialization: the objects serialized so far, the
// buffers, the SharedArrayBuffers, and the transferred ports with their
// indexes in the message's port list.
function RecordWriter(ports) {
	this.memory = new Map();
	this.count = 0;
	this.buffers = [];
	this.shared = [];
	this.ports = ports;
}

function remember(writer, value) {
	writer.memory.set(value, writer.count++);
}

function serializeRecordProperties(value, writer, keys) {
	var out = [];
	for (var i = 0; i < keys.length; i++) {
		var key = keys[i];
		if (!hasOwn.call(value, key)) continue;
		out.push(key, serializeRecord(value[key], writer));
	}
	return out;
}

function serializeRecordView(value, writer) {
	var name = typedArrayName.call(value);
	var isDataView = name === undefined;
	var source = isDataView ? dataViewBuffer.call(value) : typedArrayBuffer.call(value);
	if (isDetached(source)) throw dataCloneError('An ArrayBuffer is detached and could not be cloned.');
	if (!viewInBounds(value, isDataView)) throw dataCloneError('ArrayBufferView is out of bounds');
	var byteOffset = isDataView ? dataViewByteOffset.call(value) : typedArrayByteOffset.call(value);
	var byteLength = isDataView ? dataViewByteLength.call(value) : typedArrayByteLength.call(value);
	var elementSize = isDataView ? 1 : typedArrayConstructors[name].BYTES_PER_ELEMENT;
	var tracking = !isSharedArrayBuffer(source) && tracksLength(value, isDataView, source, byteOffset, byteLength, elementSize);
	remember(writer, value);
	var buffer = serializeRecord(source, writer);
	var length = tracking ? -1 : isDataView ? byteLength : typedArrayLength.call(value);
	return ['V', isDataView ? 'DataView' : name, buffer, byteOffset, length];
}

function serializeRecordBuffer(value, writer) {
	if (isDetached(value)) throw dataCloneError('An ArrayBuffer is detached and could not be cloned.');
	remember(writer, value);
	var length = arrayBufferByteLength.call(value);
	var bytes = new Uint8Array(length);
	bytes.set(new Uint8Array(value, 0, length));
	writer.buffers.push(bytes);
	var maxByteLength = arrayBufferResizable && arrayBufferResizable.call(value) ? arrayBufferMaxByteLength.call(value) : -1;
	return ['B', writer.buffers.length - 1, maxByteLength];
}

function serializeRecordError(value, writer) {
	remember(writer, value);
	var name = value.name;
	if (errorConstructors[name] === undefined) name = 'Error';
	var message = null;
	if (hasOwn.call(value, 'message')) {
		// ToString, which throws for a symbol.
		message = value.message;
		if (typeof message === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
		message = String(message);
	}
	var stack = typeof value.stack === 'string' ? value.stack : null;
	if (!hasOwn.call(value, 'cause')) return ['E', name, message, stack];
	return ['E', name, message, stack, serializeRecord(value.cause, writer)];
}

function serializeRecordDOMException(value, writer) {
	var copy = web.cloneDOMException(value);
	if (copy === undefined) return undefined;
	remember(writer, value);
	var stack = typeof value.stack === 'string' ? value.stack : null;
	if (globalThis.QuotaExceededError && copy instanceof globalThis.QuotaExceededError) {
		return ['Q', copy.message, stack, copy.quota, copy.requested];
	}
	return ['DE', copy.name, copy.message, stack];
}

function serializeRecord(value, writer) {
	var type = typeof value;
	if (value === null || type === 'boolean' || type === 'string') return value;
	if (type === 'undefined') return ['u'];
	if (type === 'number') return encodeNumber(value);
	if (type === 'bigint') return ['i', BigInt.prototype.toString.call(value)];
	if (type === 'function' || type === 'symbol') throwUncloneable(value);
	var index = writer.memory.get(value);
	if (index !== undefined) return ['r', index];

	var portIndex = writer.ports.get(value);
	if (portIndex !== undefined) {
		remember(writer, value);
		return ['P', portIndex];
	}
	// As in serializeValue.
	if (value instanceof ArrayBuffer && isNonSharedArrayBuffer(value)) return serializeRecordBuffer(value, writer);
	if (ArrayBuffer.isView(value)) return serializeRecordView(value, writer);
	checkCloneable(value);
	if (value === globalThis) throwPlatformCloneError(value);

	var keys;
	if (Array.isArray(value)) {
		remember(writer, value);
		keys = Object.keys(value);
		return ['A', value.length, serializeRecordProperties(value, writer, keys)];
	}
	var proto = Object.getPrototypeOf(value);
	if (proto === Object.prototype || proto === null) {
		remember(writer, value);
		keys = Object.keys(value);
		return ['O', serializeRecordProperties(value, writer, keys)];
	}
	// After the fast paths, as in serializeValue.
	if (isSharedArrayBuffer(value)) {
		if (webInternal.sharedMemory === undefined) throw dataCloneError('The SharedArrayBuffer cannot be shared with another thread');
		remember(writer, value);
		writer.shared.push(value);
		return ['SB', writer.shared.length - 1];
	}

	var tag = objectToString.call(value);
	if (tag === '[object Boolean]') {
		remember(writer, value);
		return ['Z', Boolean.prototype.valueOf.call(value)];
	}
	if (tag === '[object Number]') {
		remember(writer, value);
		return ['N', encodeNumber(Number.prototype.valueOf.call(value))];
	}
	if (tag === '[object String]') {
		remember(writer, value);
		return ['S', String.prototype.valueOf.call(value)];
	}
	if (tag === '[object BigInt]') {
		remember(writer, value);
		return ['I', BigInt.prototype.toString.call(BigInt.prototype.valueOf.call(value))];
	}
	if (value instanceof Date) {
		remember(writer, value);
		return ['D', encodeNumber(value.getTime())];
	}
	if (value instanceof RegExp) {
		remember(writer, value);
		return ['X', value.source, value.flags];
	}
	if (value instanceof DOMException) {
		var exception = serializeRecordDOMException(value, writer);
		if (exception !== undefined) return exception;
	}
	if (isError(value)) return serializeRecordError(value, writer);

	for (var psi = 0; psi < platformObjectSerializers.length; psi++) {
		if (platformObjectSerializers[psi](value, new Map()) !== undefined) {
			throw dataCloneError('The object cannot be sent to another thread');
		}
	}

	if (typeof webInternal.isBlob === 'function' && webInternal.isBlob(value)) {
		remember(writer, value);
		writer.buffers.push(webInternal.blobBytes(value));
		var blobIndex = writer.buffers.length - 1;
		if (webInternal.isFile(value)) {
			return ['F', blobIndex, webInternal.blobType(value), webInternal.fileName(value), webInternal.fileLastModified(value)];
		}
		return ['BL', blobIndex, webInternal.blobType(value)];
	}

	if (value instanceof Map) {
		remember(writer, value);
		var mapEntries = [];
		value.forEach(function(mapValue, mapKey) { mapEntries.push(mapKey, mapValue); });
		for (var mi = 0; mi < mapEntries.length; mi++) mapEntries[mi] = serializeRecord(mapEntries[mi], writer);
		return ['M', mapEntries];
	}
	if (value instanceof Set) {
		remember(writer, value);
		var setEntries = [];
		value.forEach(function(setValue) { setEntries.push(setValue); });
		for (var si = 0; si < setEntries.length; si++) setEntries[si] = serializeRecord(setEntries[si], writer);
		return ['T', setEntries];
	}
	if (isKnownPlatformObject(value)) throwPlatformCloneError(value);

	// Class instances and other ordinary objects serialize as plain objects.
	remember(writer, value);
	keys = Object.keys(value);
	return ['O', serializeRecordProperties(value, writer, keys)];
}

// The state of one deserialization.
function RecordReader(buffers, ports, shared) {
	this.objects = [];
	this.buffers = buffers;
	this.ports = ports;
	this.shared = shared || [];
}

function corrupt() {
	return dataCloneError('The message is corrupt');
}

function readProperties(object, list, reader) {
	for (var i = 0; i + 1 < list.length; i += 2) {
		createDataProperty(object, list[i], deserializeRecord(list[i + 1], reader));
	}
}

function deserializeRecord(record, reader) {
	if (record === null || typeof record !== 'object') return record;
	if (!Array.isArray(record)) throw corrupt();
	var objects = reader.objects;
	var index = objects.length;
	var out, i;
	switch (record[0]) {
	case 'u': return undefined;
	case 'n': return decodeNumber(record);
	case 'i': return BigInt(record[1]);
	case 'r':
		if (!(record[1] < index)) throw corrupt();
		return objects[record[1]];
	case 'O':
		out = {};
		objects.push(out);
		readProperties(out, record[1], reader);
		return out;
	case 'A':
		out = new Array(record[1]);
		objects.push(out);
		readProperties(out, record[2], reader);
		return out;
	case 'Z': out = new Boolean(record[1]); break;
	case 'N': out = new Number(decodeNumber(record[1])); break;
	case 'S': out = new String(record[1]); break;
	case 'I': out = Object(BigInt(record[1])); break;
	case 'D': out = new Date(decodeNumber(record[1])); break;
	case 'X': out = new RegExp(record[1], record[2]); break;
	case 'B': {
		var bytes = reader.buffers[record[1]];
		if (bytes === undefined) throw corrupt();
		if (record[2] >= 0) {
			out = new ArrayBuffer(bytes.length, { maxByteLength: record[2] });
			new Uint8Array(out).set(bytes);
		} else if (bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength) {
			out = bytes.buffer;
		} else {
			out = bytes.slice().buffer;
		}
		break;
	}
	case 'SB':
		out = reader.shared[record[1]];
		if (out === undefined) throw corrupt();
		break;
	case 'V': {
		objects.push(undefined);
		var buffer = deserializeRecord(record[2], reader);
		var Ctor = record[1] === 'DataView' ? DataView : typedArrayConstructors[record[1]];
		if (Ctor === undefined) throw corrupt();
		out = record[4] < 0 ? new Ctor(buffer, record[3]) : new Ctor(buffer, record[3], record[4]);
		objects[index] = out;
		return out;
	}
	case 'E': {
		var Ctor = errorConstructors[record[1]] || Error;
		out = record[2] === null ? new Ctor() : new Ctor(record[2]);
		objects.push(out);
		if (record[3] !== null) {
			try { out.stack = record[3]; } catch (_) {}
		}
		if (record.length > 4) {
			Object.defineProperty(out, 'cause', {
				value: deserializeRecord(record[4], reader), writable: true, enumerable: false, configurable: true
			});
		}
		return out;
	}
	case 'DE':
		out = new DOMException(record[2], record[1]);
		if (record[3] !== null) {
			try { out.stack = record[3]; } catch (_) {}
		}
		break;
	case 'Q': {
		var options = {};
		if (record[3] !== null) options.quota = record[3];
		if (record[4] !== null) options.requested = record[4];
		out = new globalThis.QuotaExceededError(record[1], options);
		if (record[2] !== null) {
			try { out.stack = record[2]; } catch (_) {}
		}
		break;
	}
	case 'BL':
		out = webInternal.createBlob(reader.buffers[record[1]], record[2]);
		break;
	case 'F':
		out = webInternal.createFile(reader.buffers[record[1]], record[3], record[2], record[4]);
		break;
	case 'P':
		out = reader.ports[record[1]];
		if (out === undefined) throw corrupt();
		break;
	case 'M':
		out = new Map();
		objects.push(out);
		for (i = 0; i + 1 < record[1].length; i += 2) {
			var key = deserializeRecord(record[1][i], reader);
			out.set(key, deserializeRecord(record[1][i + 1], reader));
		}
		return out;
	case 'T':
		out = new Set();
		objects.push(out);
		for (i = 0; i < record[1].length; i++) out.add(deserializeRecord(record[1][i], reader));
		return out;
	default:
		throw corrupt();
	}
	objects.push(out);
	return out;
}

// hubIdOf gives a port that is about to leave the Runtime an endpoint of the
// hub: a port entangled with another of this Runtime gets a pair of hub
// endpoints in place of the entanglement, and the messages queued for it
// travel to its new Runtime with it.
function hubIdOf(port) {
	var endpoint = portStates.get(port).endpoint;
	if (endpoint.hubId !== 0) return endpoint.hubId;
	var ids = hub.pair();
	var other = endpoint.entangled;
	endpoint.entangled = null;
	if (other !== null) {
		other.entangled = null;
		attachHubEndpoint(other, ids[0]);
	} else {
		// The entangled port was closed: so is the port's new pair.
		hub.close(ids[0]);
	}
	attachHubEndpoint(endpoint, ids[1]);
	var queued = endpoint.queue;
	endpoint.queue = [];
	for (var i = 0; i < queued.length; i++) {
		var item = queued[i];
		if (item.messageError) continue;
		var message = serializeForHub(item.data, item.ports, null);
		hub.postTo(ids[1], '', message.data, message.ports, message.shared, message.buffers);
	}
	return ids[1];
}

function attachHubEndpoint(endpoint, id) {
	endpoint.hubId = id;
	hubEndpoints.set(id, endpoint);
	updateHubRef(endpoint);
}

// serializeForHub is StructuredSerializeWithTransfer for a message that
// leaves the Runtime: the checks of serializeWithTransfer, then the record,
// and then the transfers. It returns the record's JSON text, its buffers and
// the hub ids of the transferred ports.
function serializeForHub(value, transferInput, sourcePort) {
	var transfer = convertTransferList(transferInput, 'transfer list');
	var ports = validateTransferList(transfer, sourcePort);
	var i;
	var writer = new RecordWriter(ports);
	var record = serializeRecord(value, writer);
	var data = JSON.stringify(record);
	var hubIds = [];
	for (i = 0; i < transfer.length; i++) {
		var transferable = transfer[i];
		if (isNonSharedArrayBuffer(transferable)) {
			transferArrayBuffer(transferable);
		} else {
			var id = hubIdOf(transferable);
			var portState = portStates.get(transferable);
			portState.transferred = true;
			portState.endpoint.owner = null;
			hubEndpoints.delete(id);
			hub.release(id);
			hubIds.push(id);
		}
	}
	return { data: data, buffers: writer.buffers, shared: writer.shared, ports: JSON.stringify(hubIds), portIds: hubIds };
}

// packShared gives the natives that post a message the parcel of its
// SharedArrayBuffers' memories (sharedbuf.go), or 0 when it has none. It
// runs just before the native, so that nothing can throw in between.
function packShared(shared) {
	return shared.length === 0 ? 0 : webInternal.sharedMemory.pack(shared);
}

// unpackShared is the SharedArrayBuffers of a delivered message's parcel.
function unpackShared(parcel) {
	return parcel && webInternal.sharedMemory !== undefined ? webInternal.sharedMemory.unpack(parcel) : [];
}

// deserializeFromHub is StructuredDeserializeWithTransfer of a message that
// came through the hub. The Runtime adopts the endpoints the message
// transfers, even when deserialization throws, so that they get closed then.
function deserializeFromHub(data, portsJSON, buffers, shared) {
	var ids = JSON.parse(portsJSON);
	var ports = [];
	for (var i = 0; i < ids.length; i++) {
		if (!hub.adopt(ids[i])) continue;
		var endpoint = createPortEndpoint();
		attachHubEndpoint(endpoint, ids[i]);
		ports.push(createPort(endpoint));
	}
	try {
		var record = JSON.parse(data);
		return { value: deserializeRecord(record, new RecordReader(buffers, ports, shared)), ports: ports };
	} catch (e) {
		for (var pi = 0; pi < ports.length; pi++) ports[pi].close();
		throw e;
	}
}

// The steps of a message that reached a port's endpoint through the hub: the
// port's task, as for a message posted in this Runtime, which fires
// messageerror when the message cannot be deserialized.
function receiveHubMessage(endpoint, data, portsJSON, buffers, shared) {
	var item;
	try {
		var message = deserializeFromHub(data, portsJSON, buffers, shared);
		item = { data: message.value, ports: Object.freeze(message.ports.slice()) };
	} catch (e) {
		item = { data: e, ports: Object.freeze([]), messageError: true };
	}
	if (receivingSynchronously === endpoint) {
		receivedItem = item;
		return;
	}
	endpoint.queue.push(item);
	web.queueSteps(function() { return pumpPortMessage(endpoint); }, endpoint.source);
}

// The entangled endpoint of a port's hub endpoint was closed: Node.js closes
// the port too, after the messages queued for it, and fires close at it once
// its handle closed.
function receiveHubClose(endpoint) {
	web.queueSteps(function* () {
		if (endpoint.closed) return;
		endpoint.closed = true;
		hubEndpoints.delete(endpoint.hubId);
		hub.close(endpoint.hubId);
		updateHubRef(endpoint);
		queuePortCloseEvent(endpoint);
	}, endpoint.source);
}

// The function the hub delivers each message with: (id, kind, data, ports,
// code, parcel, ...buffers). The parcel is unpacked at once, while the call
// that delivers the message holds it.
function hubDeliver(id, kind, data, portsJSON, code, parcel) {
	var buffers = [];
	for (var i = 6; i < arguments.length; i++) buffers.push(arguments[i]);
	var shared = unpackShared(parcel);
	var receiver = hubReceivers.get(id);
	if (receiver !== undefined) {
		receiver(kind, data, portsJSON, code, buffers, shared);
		return;
	}
	var endpoint = hubEndpoints.get(id);
	if (endpoint === undefined) return;
	if (kind === 'close') receiveHubClose(endpoint);
	else receiveHubMessage(endpoint, data, portsJSON, buffers, shared);
}

// receiveMessageOnPort's steps: the port's next message, taken now.
var receivingSynchronously = null;
var receivedItem = null;
function receiveNow(port) {
	var state = portStates.get(port);
	if (!state || state.transferred) return undefined;
	var endpoint = state.endpoint;
	if (endpoint.queue.length !== 0) return endpoint.queue.shift();
	if (endpoint.hubId === 0 || endpoint.closed) return undefined;
	receivingSynchronously = endpoint;
	receivedItem = null;
	try {
		hub.receive(endpoint.hubId);
	} finally {
		receivingSynchronously = null;
	}
	var item = receivedItem;
	receivedItem = null;
	return item === null ? undefined : item;
}

// isRefed tells whether a port's hub endpoint keeps the event loop alive: as
// Node.js's MessagePort, while it is open, started (so that its messages are
// delivered) and ref'd.
function isRefed(endpoint) {
	return !endpoint.closed && endpoint.enabled && endpoint.handleRefed;
}

function updateHubRef(endpoint) {
	var refed = isRefed(endpoint);
	if (endpoint.hubId === 0 || hub === null || refed === endpoint.refed) return;
	endpoint.refed = refed;
	hub.ref(endpoint.hubId, refed);
}

// closeEndpoint is close()'s steps: the port is detached from the port
// entangled with it, which gets a close event in a task (HTML's
// disentangle). Node.js's semantics hold once the Node.js compatibility
// layer attached the hub: the port's handle closes, and in the close phase
// the port fires close; then its entangled port learns of it, closes in its
// turn of a later poll phase, and fires close in the close phase after that
// (node_messaging.cc's MessagePort::OnClose and MessagePortData::Disentangle).
function closeEndpoint(endpoint) {
	if (endpoint.closed) return;
	endpoint.closed = true;
	var other = endpoint.entangled;
	endpoint.entangled = null;
	if (other) other.entangled = null;
	if (endpoint.hubId !== 0) {
		hubEndpoints.delete(endpoint.hubId);
		hub.close(endpoint.hubId);
		updateHubRef(endpoint);
	}
	if (hub === null) {
		if (other) {
			web.queueSteps(function* () {
				other.closeEventFired = true;
				if (other.owner) yield* web.dispatchSteps(other.owner, new Event('close'), true);
			}, other.source);
		}
		return;
	}
	queuePortCloseEvent(endpoint, other);
}

// queuePortCloseEvent queues the close event of endpoint's port for the
// close phase, where Node.js's port fires it once its handle closed; other,
// the port that was entangled with it, closes in its turn of the next poll
// phase.
function queuePortCloseEvent(endpoint, other) {
	if (endpoint.closeQueued) return;
	endpoint.closeQueued = true;
	web.queueCloseSteps(function* () {
		if (other) {
			web.queueSteps(function* () {
				other.closed = true;
				queuePortCloseEvent(other, null);
			}, other.source);
		}
		endpoint.closeEventFired = true;
		if (endpoint.owner) yield* web.dispatchSteps(endpoint.owner, new Event('close'), true);
	});
}

// Internal hooks are useful to the runtime's other web-platform polyfills and
// to tests of the serialization algorithm. They are not enumerable web API.
Object.defineProperty(web, 'serializeWithTransfer', {
	value: serializeWithTransfer, writable: false, enumerable: false, configurable: true
});
Object.defineProperty(web, 'registerPlatformObjectSerializer', {
	value: function(fn) { platformObjectSerializers.push(fn); }, writable: false, enumerable: false, configurable: true
});
Object.defineProperty(web, 'isMessagePort', {
	value: function(value) { return portStates.has(value); }, writable: false, enumerable: false, configurable: true
});

// Node.js's marks (worker_threads' markAsUntransferable(),
// isMarkedAsUntransferable() and markAsUncloneable()), which its Buffer pool
// uses too.
[['markAsUntransferable', function markAsUntransferable(value) {
	if ((typeof value === 'object' || typeof value === 'function') && value !== null) untransferableObjects.add(value);
}], ['isMarkedAsUntransferable', function isMarkedAsUntransferable(value) {
	return value !== null && value !== undefined && untransferableObjects.has(value);
}], ['markAsUncloneable', function markAsUncloneable(value) {
	if ((typeof value === 'object' || typeof value === 'function') && value !== null &&
		!hasArrayBufferSlots(value) && !ArrayBuffer.isView(value) && !isSharedArrayBuffer(value)) {
		uncloneableObjects.add(value);
	}
}]].forEach(function(pair) {
	Object.defineProperty(webInternal, pair[0], {
		value: pair[1], writable: false, enumerable: false, configurable: false
	});
});

// What worker_threads (worker.go) needs of the messaging internals, which
// the Node.js compatibility layer takes once.
Object.defineProperty(webInternal, 'takeMessaging', {
	value: function takeMessaging() {
		delete webInternal.takeMessaging;
		return {
			// attachHub(natives) gives the ports the message hub's natives
			// (worker.go), with which ports can leave the Runtime.
			attachHub: function(natives) {
				var apply = Reflect.apply;
				hub = {
					pair: natives.pair,
					post: function(id, kind, data, ports, shared, buffers) {
						apply(natives.post, undefined, [id, kind, data, ports, packShared(shared)].concat(buffers));
					},
					postTo: function(id, kind, data, ports, shared, buffers) {
						apply(natives.postTo, undefined, [id, kind, data, ports, packShared(shared)].concat(buffers));
					},
					release: natives.release,
					adopt: natives.adopt,
					close: natives.close,
					ref: natives.ref,
					receive: natives.receive
				};
				natives.onDeliver(hubDeliver);
			},
			// serialize(value, transfer) → { data, buffers, shared, ports }
			// and deserialize(data, ports, buffers, shared) → { value,
			// ports }; packShared(shared) is the parcel argument of the
			// natives that post a message.
			serialize: function(value, transfer) { return serializeForHub(value, transfer, null); },
			transferArgument: transferArgument,
			deserialize: deserializeFromHub,
			packShared: packShared,
			// The receiver of the messages of a hub endpoint that is not a
			// port's: receiver(kind, data, ports, code, buffers, shared).
			setReceiver: function(id, receiver) { hubReceivers.set(id, receiver); },
			deleteReceiver: function(id) { hubReceivers.delete(id); },
			// The port of a hub endpoint this Runtime adopts.
			adoptPort: function(id) {
				if (!hub.adopt(id)) return null;
				var endpoint = createPortEndpoint();
				attachHubEndpoint(endpoint, id);
				return createPort(endpoint);
			},
			// receiveMessageOnPort: the port's next message item
			// ({ data, ports, messageError }), or undefined.
			receiveNow: receiveNow,
			// Node.js's ref(), unref() and hasRef() of a port.
			setRefed: function(port, refed) {
				var state = portStates.get(port);
				if (!state || state.transferred) return;
				state.endpoint.handleRefed = refed;
				updateHubRef(state.endpoint);
			},
			// A closed port stays ref'd until its close event, as a Node.js
			// port's handle does until it is closed.
			hasRef: function(port) {
				var state = portStates.get(port);
				return !!state && !state.transferred && !state.endpoint.closeEventFired && state.endpoint.handleRefed;
			},
			isMessagePort: function(value) { return portStates.has(value); }
		};
	},
	writable: false, enumerable: false, configurable: true
});

})();
`
}

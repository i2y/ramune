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
		if (arguments.length === 0) throw new TypeError("Failed to construct 'MessageEvent': 1 argument required");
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
		if (arguments.length === 0) throw new TypeError("Failed to execute 'initMessageEvent': 1 argument required");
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
		enabled: false,
		closed: false,
		taskScheduled: false,
		owner: null
	};
}

function portStateOf(object) {
	var state = portStates.get(object);
	if (!state) throw new TypeError('MessagePort operation called on an incompatible object');
	return state;
}

function createPort(endpoint) {
	return new MessagePort(messagePortToken, endpoint);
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
	var event = new MessageEvent('message', {
		data: record.data,
		ports: record.ports
	});
	yield* web.dispatchSteps(owner, event, true);
}

function transferArrayBuffer(buffer) {
	if (isDetached(buffer)) throw dataCloneError('ArrayBuffer is already detached');
	try {
		if (typeof buffer.transfer === 'function') {
			var moved = buffer.transfer();
			transferredArrayBuffers.add(buffer);
			return moved;
		}
	} catch (_) {}
	throw dataCloneError('ArrayBuffer could not be transferred');
}

// commitPortTransfer detaches port and gives its endpoint to clone, the port
// that serialization made for it.
function commitPortTransfer(port, clone) {
	var state = portStates.get(port);
	if (!state || state.transferred || state.endpoint.closed) {
		throw dataCloneError('MessagePort is detached');
	}
	state.transferred = true;
	state.endpoint.owner = clone;
}

// --- Structured serialization ---

var transferredArrayBuffers = new WeakSet();

function isSharedArrayBuffer(value) {
	return typeof globalThis.SharedArrayBuffer === 'function' && value instanceof globalThis.SharedArrayBuffer;
}

function cloneArrayBufferContents(buffer) {
	if (isDetached(buffer)) throw dataCloneError('ArrayBuffer is detached');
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
	if (!viewInBounds(value, isDataView)) throw dataCloneError('ArrayBufferView is out of bounds');
	var source = isDataView ? dataViewBuffer.call(value) : typedArrayBuffer.call(value);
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
	if (type === 'function' || type === 'symbol') throw dataCloneError('The value is not serializable');
	if (memory.has(value)) return memory.get(value);

	if (isSharedArrayBuffer(value)) {
		memory.set(value, value);
		return value;
	}
	if (value instanceof ArrayBuffer) {
		var bufferCopy = cloneArrayBufferContents(value);
		memory.set(value, bufferCopy);
		return bufferCopy;
	}
	if (ArrayBuffer.isView(value)) return serializeView(value, memory);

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
	if (isKnownPlatformObject(value)) throw dataCloneError('The object is not serializable');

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

function serializeWithTransfer(value, transferInput, sourcePort) {
	var transfer = convertTransferList(transferInput, 'transfer list');
	var seen = new Set();
	var i;
	for (i = 0; i < transfer.length; i++) {
		var item = transfer[i];
		if ((typeof item !== 'object' && typeof item !== 'function') || item === null) throw dataCloneError('Transfer list item is not transferable');
		if (seen.has(item)) throw dataCloneError('Transfer list contains a duplicate object');
		seen.add(item);
		if (sourcePort && item === sourcePort) throw dataCloneError('The source port cannot be transferred');
		if (item instanceof ArrayBuffer && !isSharedArrayBuffer(item)) {
			if (isDetached(item)) throw dataCloneError('ArrayBuffer is already detached');
		} else if (portStates.has(item)) {
			var state = portStates.get(item);
			if (state.transferred || state.endpoint.closed) throw dataCloneError('MessagePort is detached');
		} else {
			throw dataCloneError('Object is not transferable');
		}
	}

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
			var portClone = createPort(portStates.get(transfer[i]).endpoint);
			memory.set(transfer[i], portClone);
			portClones.push(portClone);
		}
	}
	var serialized = serializeValue(value, memory);
	for (i = 0; i < transfer.length; i++) {
		var transferable = transfer[i];
		if (transferable instanceof ArrayBuffer && !isSharedArrayBuffer(transferable)) transferArrayBuffer(transferable);
		else commitPortTransfer(transferable, memory.get(transferable));
	}
	return {
		value: serialized,
		transferredPorts: portClones
	};
}

function transferArgument(value) {
	if (value === undefined) return [];
	if ((typeof value === 'object' || typeof value === 'function') && value !== null &&
		!Array.isArray(value) && typeof value[Symbol.iterator] !== 'function') {
		// The WebIDL union (sequence<object> or StructuredSerializeOptions)
		// treats a non-iterable object as the options dictionary.
		return value.transfer === undefined ? [] : convertTransferList(value.transfer, 'postMessage transfer');
	}
	return convertTransferList(value, 'postMessage transfer');
}

// --- MessagePort / MessageChannel ---

class MessagePort extends EventTarget {
	constructor(token, endpoint) {
		super();
		if (token !== messagePortToken) throw new TypeError('Illegal constructor');
		portStates.set(this, {
			endpoint: endpoint,
			transferred: false
		});
		endpoint.owner = this;
	}
	postMessage(message, transferOrOptions) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'postMessage': 1 argument required");
		var state = portStateOf(this);
		if (state.transferred) return;
		var transfer = transferArgument(transferOrOptions);
		var serialized = serializeWithTransfer(message, transfer, this);
		var endpoint = state.endpoint;
		var target = endpoint.entangled;
		if (!target || endpoint.closed) return;
		target.queue.push({
			data: serialized.value,
			ports: Object.freeze(serialized.transferredPorts.slice())
		});
		web.queueSteps(function() { return pumpPortMessage(target); });
	}
	start() {
		var state = portStateOf(this);
		if (!state.transferred) {
			var endpoint = state.endpoint;
			endpoint.enabled = true;
			for (var i = 0; i < endpoint.queue.length; i++) {
				web.queueSteps(function() { return pumpPortMessage(endpoint); });
			}
		}
	}
	close() {
		var state = portStateOf(this);
		if (state.transferred) return;
		var endpoint = state.endpoint;
		if (endpoint.closed) return;
		endpoint.closed = true;
		var other = endpoint.entangled;
		endpoint.entangled = null;
		if (other) other.entangled = null;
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

function broadcastChannelStateOf(object, operation) {
	var state = broadcastChannelStates.get(object);
	if (!state) throw new TypeError("Failed to execute '" + operation + "' on 'BroadcastChannel': Illegal invocation");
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

function queueBroadcast(destination, serialized, origin) {
	web.queueSteps(function() { return deliverBroadcast(destination, serialized, origin); });
}

class BroadcastChannel extends EventTarget {
	constructor(name) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'BroadcastChannel': 1 argument required, but only 0 present.");
		name = webIDLString(name);
		super();
		broadcastChannelStates.set(this, { name: name, closed: false });
		broadcastChannels.push(this);
	}
	get name() { return broadcastChannelStateOf(this, 'name').name; }
	postMessage(message) {
		var state = broadcastChannelStateOf(this, 'postMessage');
		if (arguments.length === 0) throw new TypeError("Failed to execute 'postMessage' on 'BroadcastChannel': 1 argument required, but only 0 present.");
		if (state.closed) throw web.invalidStateError("Failed to execute 'postMessage' on 'BroadcastChannel': Channel is closed");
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
		var state = broadcastChannelStateOf(this, 'close');
		if (state.closed) return;
		state.closed = true;
		var i = broadcastChannels.indexOf(this);
		if (i >= 0) broadcastChannels.splice(i, 1);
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
	if (arguments.length === 0) throw new TypeError("Failed to execute 'structuredClone': 1 argument required");
	var transfer;
	if (options === undefined || options === null) transfer = [];
	else {
		var dict = dictionaryObject(options);
		transfer = dict.transfer === undefined ? [] : convertTransferList(dict.transfer, 'structuredClone transfer');
	}
	return serializeWithTransfer(value, transfer, null).value;
}, 'length', { value: 1, configurable: true }));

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

})();
`
}

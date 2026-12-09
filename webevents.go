package ramune

import "time"

// installWebEvents installs the DOM event primitives shared by the Node.js
// compatibility layer, the WinterTC surface, fetch, streams, and workers.
// The implementation is JavaScript so both engine backends observe the same
// object model. It must run before any polyfill that uses these classes.
func (r *Runtime) installWebEvents() error {
	// The clock of High Resolution Time, which event timestamps,
	// performance.now() and resource timing read: milliseconds from the time
	// origin, now, on Go's monotonic clock. The Runtime keeps the origin so
	// the network layer of fetch() reports on the same clock.
	r.timeOrigin = time.Now()
	if err := r.registerFuncLocked("__go_performance_now", func([]any) (any, error) {
		return r.highResolutionTimeNow(), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_performance_time_origin", func([]any) (any, error) {
		return float64(r.timeOrigin.UnixNano()) / 1e6, nil
	}); err != nil {
		return err
	}
	if err := r.execLocked(webEventsJSSource()); err != nil {
		return err
	}
	if err := r.execLocked(webMessagingJSSource()); err != nil {
		return err
	}
	return r.reportUnhandledRejections()
}

// highResolutionTimeResolution is the resolution of the times scripts read.
// High Resolution Time coarsens them against timing attacks, to at least 100
// microseconds, or at least 5 in a cross-origin isolated global; a server
// runtime has no other origin's content in its process, so it is the latter.
// 10 microseconds makes every time a whole hundredth of a millisecond, which
// formatting to two decimals does not round across a half.
const highResolutionTimeResolution = 10 * time.Microsecond

// coarsenTime returns d, coarsened, in milliseconds.
func coarsenTime(d time.Duration) float64 {
	return float64(d.Truncate(highResolutionTimeResolution)) / float64(time.Millisecond)
}

// highResolutionTimeNow is the current time of the Runtime's High Resolution
// Time clock, coarsened as scripts read it.
func (r *Runtime) highResolutionTimeNow() float64 {
	return coarsenTime(time.Since(r.timeOrigin))
}

// highResolutionTimestamp converts t, a time on Go's monotonic clock, to the
// Runtime's High Resolution Time clock. The zero time converts to zero, as
// Resource Timing's unset timestamps do.
func (r *Runtime) highResolutionTimestamp(t time.Time) float64 {
	if t.IsZero() {
		return 0
	}
	return coarsenTime(t.Sub(r.timeOrigin))
}

func webEventsJSSource() string {
	return `
(function() {
'use strict';

var objectToString = Object.prototype.toString;
var hasOwn = Object.prototype.hasOwnProperty;

function webIDLString(value) {
	if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	return '' + value;
}

function defineGlobal(name, value) {
	Object.defineProperty(globalThis, name, {
		value: value, writable: true, enumerable: false, configurable: true
	});
}

function defineData(object, name, value, enumerable) {
	Object.defineProperty(object, name, {
		value: value, writable: true, enumerable: enumerable !== false, configurable: true
	});
}

function defineAccessor(object, name, getter, setter) {
	if (getter) {
		Object.defineProperty(getter, 'name', { value: 'get ' + name, configurable: true });
		Object.defineProperty(getter, 'length', { value: 0, configurable: true });
	}
	if (setter) {
		Object.defineProperty(setter, 'name', { value: 'set ' + name, configurable: true });
		Object.defineProperty(setter, 'length', { value: 1, configurable: true });
	}
	Object.defineProperty(object, name, {
		get: getter, set: setter, enumerable: true, configurable: true
	});
}

function defineMethod(object, name, fn) {
	Object.defineProperty(object, name, {
		value: fn, writable: true, enumerable: true, configurable: true
	});
}

function defineConstant(object, name, value) {
	Object.defineProperty(object, name, {
		value: value, writable: false, enumerable: true, configurable: false
	});
}

function defineToStringTag(prototype, name) {
	Object.defineProperty(prototype, Symbol.toStringTag, {
		value: name, writable: false, enumerable: false, configurable: true
	});
}

function setLength(fn, n) {
	Object.defineProperty(fn, 'length', { value: n, configurable: true });
}

// The current high resolution time, in milliseconds from the time origin,
// and the time origin as a time from the Unix epoch.
var currentHighResolutionTime = globalThis.__go_performance_now;
var timeOrigin = globalThis.__go_performance_time_origin();
delete globalThis.__go_performance_now;
delete globalThis.__go_performance_time_origin;

// Event timestamps are relative to the time origin, like performance.now().
function eventNow() {
	return currentHighResolutionTime();
}

function dictionaryObject(value) {
	if (value === undefined || value === null) return null;
	if ((typeof value !== 'object' && typeof value !== 'function')) {
		throw new TypeError('The provided value is not a dictionary');
	}
	return value;
}

// --- DOMException ---

var domExceptionStates = new WeakMap();
var domExceptionCodes = {
	IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4,
	InvalidCharacterError: 5, NoModificationAllowedError: 7, NotFoundError: 8,
	NotSupportedError: 9, InUseAttributeError: 10, InvalidStateError: 11,
	SyntaxError: 12, InvalidModificationError: 13, NamespaceError: 14,
	InvalidAccessError: 15, TypeMismatchError: 17, SecurityError: 18,
	NetworkError: 19, AbortError: 20, URLMismatchError: 21,
	QuotaExceededError: 22, TimeoutError: 23, InvalidNodeTypeError: 24,
	DataCloneError: 25
};

function DOMException(message, name) {
	if (!new.target) throw new TypeError("Failed to construct 'DOMException': please use the 'new' operator");
	if (arguments.length === 0 || message === undefined) message = '';
	else message = webIDLString(message);
	if (arguments.length < 2 || name === undefined) name = 'Error';
	else name = webIDLString(name);
	// Reflect.construct produces an object with an [[ErrorData]] internal slot
	// (so Error.isError is true) while DOMException itself remains a plain
	// function inheriting from Function.prototype class-side, per Web IDL.
	var self = Reflect.construct(Error, [message], new.target);
	domExceptionStates.set(self, {
		message: message,
		name: name,
		code: domExceptionCodes[name] || 0
	});
	if (hasOwn.call(self, 'message')) delete self.message;
	return self;
}

DOMException.prototype = Object.create(Error.prototype);
Object.defineProperty(DOMException, 'prototype', {
	value: DOMException.prototype, writable: false, enumerable: false, configurable: false
});
Object.defineProperty(DOMException.prototype, 'constructor', {
	value: DOMException, writable: true, enumerable: false, configurable: true
});
defineAccessor(DOMException.prototype, 'message', function message() {
	var state = domExceptionStates.get(this);
	if (!state) throw new TypeError('DOMException message getter called on an incompatible object');
	return state.message;
});
defineAccessor(DOMException.prototype, 'name', function name() {
	var state = domExceptionStates.get(this);
	if (!state) throw new TypeError('DOMException name getter called on an incompatible object');
	return state.name;
});
defineAccessor(DOMException.prototype, 'code', function code() {
	var state = domExceptionStates.get(this);
	if (!state) throw new TypeError('DOMException code getter called on an incompatible object');
	return state.code;
});
Object.defineProperty(DOMException, 'length', { value: 0, configurable: true });
Object.defineProperty(DOMException, 'name', { value: 'DOMException', configurable: true });
defineToStringTag(DOMException.prototype, 'DOMException');

var domExceptionConstantNames = [
	'INDEX_SIZE_ERR', 'DOMSTRING_SIZE_ERR', 'HIERARCHY_REQUEST_ERR',
	'WRONG_DOCUMENT_ERR', 'INVALID_CHARACTER_ERR', 'NO_DATA_ALLOWED_ERR',
	'NO_MODIFICATION_ALLOWED_ERR', 'NOT_FOUND_ERR', 'NOT_SUPPORTED_ERR',
	'INUSE_ATTRIBUTE_ERR', 'INVALID_STATE_ERR', 'SYNTAX_ERR',
	'INVALID_MODIFICATION_ERR', 'NAMESPACE_ERR', 'INVALID_ACCESS_ERR',
	'VALIDATION_ERR', 'TYPE_MISMATCH_ERR', 'SECURITY_ERR', 'NETWORK_ERR',
	'ABORT_ERR', 'URL_MISMATCH_ERR', 'QUOTA_EXCEEDED_ERR', 'TIMEOUT_ERR',
	'INVALID_NODE_TYPE_ERR', 'DATA_CLONE_ERR'
];
for (var dei = 0; dei < domExceptionConstantNames.length; dei++) {
	var constantName = domExceptionConstantNames[dei];
	defineConstant(DOMException, constantName, dei + 1);
	defineConstant(DOMException.prototype, constantName, dei + 1);
}
defineGlobal('DOMException', DOMException);

// --- QuotaExceededError ---
// https://webidl.spec.whatwg.org/#quotaexceedederror

var quotaExceededStates = new WeakMap();

// https://webidl.spec.whatwg.org/#js-double: a finite number.
function webIDLDouble(value, what) {
	var x = +value;
	if (x !== x || x === Infinity || x === -Infinity) throw new TypeError(what + ' is not a finite number');
	return x;
}

function QuotaExceededError(message, options) {
	if (!new.target) throw new TypeError("Failed to construct 'QuotaExceededError': please use the 'new' operator");
	message = message === undefined ? '' : webIDLString(message);
	// The QuotaExceededErrorOptions dictionary: its members in order.
	var quota = null, requested = null;
	if (options !== undefined && options !== null) {
		if (typeof options !== 'object' && typeof options !== 'function') {
			throw new TypeError('QuotaExceededErrorOptions is not an object');
		}
		var quotaValue = options.quota;
		if (quotaValue !== undefined) quota = webIDLDouble(quotaValue, 'quota');
		var requestedValue = options.requested;
		if (requestedValue !== undefined) requested = webIDLDouble(requestedValue, 'requested');
	}
	if (quota !== null && quota < 0) throw new RangeError('quota must not be negative');
	if (requested !== null && requested < 0) throw new RangeError('requested must not be negative');
	if (quota !== null && requested !== null && requested < quota) {
		throw new RangeError('requested must not be less than quota');
	}
	var self = Reflect.construct(DOMException, [message, 'QuotaExceededError'], new.target);
	quotaExceededStates.set(self, { quota: quota, requested: requested });
	return self;
}
QuotaExceededError.prototype = Object.create(DOMException.prototype);
Object.defineProperty(QuotaExceededError, 'prototype', {
	value: QuotaExceededError.prototype, writable: false, enumerable: false, configurable: false
});
Object.defineProperty(QuotaExceededError.prototype, 'constructor', {
	value: QuotaExceededError, writable: true, enumerable: false, configurable: true
});
Object.setPrototypeOf(QuotaExceededError, DOMException);
defineAccessor(QuotaExceededError.prototype, 'quota', function quota() {
	var state = quotaExceededStates.get(this);
	if (!state) throw new TypeError('QuotaExceededError quota getter called on an incompatible object');
	return state.quota;
});
defineAccessor(QuotaExceededError.prototype, 'requested', function requested() {
	var state = quotaExceededStates.get(this);
	if (!state) throw new TypeError('QuotaExceededError requested getter called on an incompatible object');
	return state.requested;
});
Object.defineProperty(QuotaExceededError, 'length', { value: 0, configurable: true });
Object.defineProperty(QuotaExceededError, 'name', { value: 'QuotaExceededError', configurable: true });
defineToStringTag(QuotaExceededError.prototype, 'QuotaExceededError');
defineGlobal('QuotaExceededError', QuotaExceededError);

// The serialization and deserialization steps of DOMException and of
// QuotaExceededError, which adds its quota and requested: a copy of value, or
// undefined when value is not one of them.
function cloneDOMException(value) {
	var state = domExceptionStates.get(value);
	if (!state) return undefined;
	var quotaState = quotaExceededStates.get(value);
	if (!quotaState) return new DOMException(state.message, state.name);
	var options = {};
	if (quotaState.quota !== null) options.quota = quotaState.quota;
	if (quotaState.requested !== null) options.requested = quotaState.requested;
	return new QuotaExceededError(state.message, options);
}

// --- Event ---

// Node's util.inspect, which the classes' inspect.custom methods call as
// Node's do (lib/internal/event_target.js, abort_controller.js); the
// inspect module loads on first use.
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');

var eventStates = new WeakMap();

function eventStateOf(object, operation) {
	var state = eventStates.get(object);
	if (!state) throw new TypeError(operation + ' called on an incompatible Event object');
	return state;
}

var eventIsTrustedGetter = function isTrusted() {
	var state = eventStates.get(this);
	if (!state) throw new TypeError('isTrusted getter called on an incompatible object');
	return state.trusted;
};
Object.defineProperty(eventIsTrustedGetter, 'name', { value: 'get isTrusted', configurable: true });
Object.defineProperty(eventIsTrustedGetter, 'length', { value: 0, configurable: true });

class Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'Event': 1 argument required");
		type = webIDLString(type);
		var init = dictionaryObject(eventInitDict);
		var bubbles = false, cancelable = false, composed = false;
		if (init !== null) {
			bubbles = !!init.bubbles;
			cancelable = !!init.cancelable;
			composed = !!init.composed;
		}
		eventStates.set(this, {
			type: type,
			bubbles: bubbles,
			cancelable: cancelable,
			composed: composed,
			timeStamp: eventNow(),
			target: null,
			currentTarget: null,
			eventPhase: Event.NONE,
			stopPropagation: false,
			stopImmediatePropagation: false,
			canceled: false,
			inPassiveListener: false,
			initialized: true,
			dispatching: false,
			path: null,
			trusted: false
		});
		Object.defineProperty(this, 'isTrusted', {
			get: eventIsTrustedGetter, enumerable: true, configurable: false
		});
	}
	[customInspectSymbol](depth, options) {
		var state = eventStateOf(this, 'Event inspect');
		var name = this.constructor.name;
		if (depth < 0)
			return name;

		var opts = {
			...options,
			depth: Number.isInteger(options.depth) ? options.depth - 1 : options.depth,
		};

		return name + ' ' + ramuneUtil.load().inspect({
			type: state.type,
			defaultPrevented: state.canceled,
			cancelable: state.cancelable,
			timeStamp: state.timeStamp,
		}, opts);
	}
	get type() { return eventStateOf(this, 'type getter').type; }
	get target() { return eventStateOf(this, 'target getter').target; }
	get srcElement() { return eventStateOf(this, 'srcElement getter').target; }
	get currentTarget() { return eventStateOf(this, 'currentTarget getter').currentTarget; }
	get eventPhase() { return eventStateOf(this, 'eventPhase getter').eventPhase; }
	get bubbles() { return eventStateOf(this, 'bubbles getter').bubbles; }
	get cancelable() { return eventStateOf(this, 'cancelable getter').cancelable; }
	get defaultPrevented() { return eventStateOf(this, 'defaultPrevented getter').canceled; }
	get composed() { return eventStateOf(this, 'composed getter').composed; }
	get timeStamp() { return eventStateOf(this, 'timeStamp getter').timeStamp; }
	get returnValue() { return !eventStateOf(this, 'returnValue getter').canceled; }
	set returnValue(value) {
		var state = eventStateOf(this, 'returnValue setter');
		if (!value && state.cancelable && !state.inPassiveListener) state.canceled = true;
	}
	get cancelBubble() { return eventStateOf(this, 'cancelBubble getter').stopPropagation; }
	set cancelBubble(value) {
		var state = eventStateOf(this, 'cancelBubble setter');
		if (value) state.stopPropagation = true;
	}
	composedPath() {
		var state = eventStateOf(this, 'composedPath');
		return state.path ? state.path.slice() : [];
	}
	stopPropagation() {
		eventStateOf(this, 'stopPropagation').stopPropagation = true;
	}
	stopImmediatePropagation() {
		var state = eventStateOf(this, 'stopImmediatePropagation');
		state.stopPropagation = true;
		state.stopImmediatePropagation = true;
	}
	preventDefault() {
		var state = eventStateOf(this, 'preventDefault');
		if (state.cancelable && !state.inPassiveListener) state.canceled = true;
	}
	initEvent(type, bubbles, cancelable) {
		var state = eventStateOf(this, 'initEvent');
		if (arguments.length === 0) throw new TypeError("Failed to execute 'initEvent': 1 argument required");
		if (state.dispatching) return;
		state.type = webIDLString(type);
		state.bubbles = !!bubbles;
		state.cancelable = !!cancelable;
		state.initialized = true;
	}
}

setLength(Event, 1);
defineConstant(Event, 'NONE', 0);
defineConstant(Event, 'CAPTURING_PHASE', 1);
defineConstant(Event, 'AT_TARGET', 2);
defineConstant(Event, 'BUBBLING_PHASE', 3);
defineConstant(Event.prototype, 'NONE', 0);
defineConstant(Event.prototype, 'CAPTURING_PHASE', 1);
defineConstant(Event.prototype, 'AT_TARGET', 2);
defineConstant(Event.prototype, 'BUBBLING_PHASE', 3);
defineToStringTag(Event.prototype, 'Event');
Object.defineProperty(Event.prototype, 'constructor', {
	value: Event, writable: true, enumerable: false, configurable: true
});
['type', 'target', 'srcElement', 'currentTarget', 'eventPhase', 'bubbles', 'cancelable',
 'defaultPrevented', 'composed', 'timeStamp', 'returnValue', 'cancelBubble'].forEach(function(name) {
	var desc = Object.getOwnPropertyDescriptor(Event.prototype, name);
	defineAccessor(Event.prototype, name, desc.get, desc.set);
});
[['composedPath', 0], ['stopPropagation', 0], ['stopImmediatePropagation', 0], ['preventDefault', 0], ['initEvent', 1]].forEach(function(pair) {
	setLength(Event.prototype[pair[0]], pair[1]);
	defineMethod(Event.prototype, pair[0], Event.prototype[pair[0]]);
});
defineGlobal('Event', Event);

class CustomEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'CustomEvent': 1 argument required");
		super(type, eventInitDict);
		var init = dictionaryObject(eventInitDict);
		customEventStates.set(this, {
			detail: init === null || init.detail === undefined ? null : init.detail
		});
	}
	get detail() {
		var state = customEventStates.get(this);
		if (!state) throw new TypeError('detail getter called on an incompatible object');
		return state.detail;
	}
	initCustomEvent(type, bubbles, cancelable, detail) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'initCustomEvent': 1 argument required");
		var eventState = eventStateOf(this, 'initCustomEvent');
		if (eventState.dispatching) return;
		this.initEvent(type, bubbles, cancelable);
		customEventStates.get(this).detail = detail === undefined ? null : detail;
	}
}
var customEventStates = new WeakMap();
setLength(CustomEvent, 1);
setLength(CustomEvent.prototype.initCustomEvent, 1);
defineToStringTag(CustomEvent.prototype, 'CustomEvent');
Object.defineProperty(CustomEvent.prototype, 'constructor', {
	value: CustomEvent, writable: true, enumerable: false, configurable: true
});
defineAccessor(CustomEvent.prototype, 'detail', Object.getOwnPropertyDescriptor(CustomEvent.prototype, 'detail').get);
defineMethod(CustomEvent.prototype, 'initCustomEvent', CustomEvent.prototype.initCustomEvent);
defineGlobal('CustomEvent', CustomEvent);

// --- EventTarget ---

var eventTargetStates = new WeakMap();

// Node.js gives an EventTarget a maximum number of listeners for each event
// type and warns once when a type gets more. The maximum starts as
// events.defaultMaxListeners when the target is made, and an AbortSignal has
// none (0). The Node.js compatibility layer sets these hooks; without them a
// target has no maximum.
var nodeListenerLimitHooks = null;

function newEventTargetState() {
	return {
		listeners: new Map(),
		eventHandlers: new Map(),
		maxListeners: nodeListenerLimitHooks === null ? 0 : nodeListenerLimitHooks.defaultMaxListeners(),
		maxListenersWarned: false
	};
}

// Node.js's check after a listener is added; list holds the type's
// listeners, the new one included.
function checkListenerLimit(target, state, type, list) {
	var max = state.maxListeners;
	if (max > 0 && list.length > max && !state.maxListenersWarned && nodeListenerLimitHooks !== null) {
		state.maxListenersWarned = true;
		nodeListenerLimitHooks.limitExceeded(target, type, list.length, max);
	}
}

function eventTargetStateOf(object) {
	var state = eventTargetStates.get(object);
	if (!state) throw new TypeError('EventTarget operation called on an incompatible object');
	return state;
}

function listenersFor(state, type, create) {
	var list = state.listeners.get(type);
	if (!list && create) {
		list = [];
		state.listeners.set(type, list);
	}
	return list;
}

function convertEventListenerOptions(options, forRemoval) {
	var capture = false, passive = false, once = false, signal;
	if (options === undefined || options === null) {
		return { capture: false, passive: false, once: false, signal: undefined };
	}
	if (typeof options === 'boolean') {
		return { capture: options, passive: false, once: false, signal: undefined };
	}
	if (typeof options !== 'object' && typeof options !== 'function') {
		throw new TypeError('Event listener options must be a boolean or an object');
	}
	capture = !!options.capture;
	if (forRemoval) return { capture: capture, passive: false, once: false, signal: undefined };
	passive = !!options.passive;
	once = !!options.once;
	signal = options.signal;
	if (signal !== undefined) {
		if (signal === null || !abortSignalStates.has(signal)) {
			throw new TypeError("The 'signal' option is not an AbortSignal");
		}
	}
	return { capture: capture, passive: passive, once: once, signal: signal };
}

function convertEventListenerCallback(callback) {
	if (callback === null || callback === undefined) return null;
	if (typeof callback !== 'function' && typeof callback !== 'object') {
		throw new TypeError('Event listener callback is not callable or an object');
	}
	return callback;
}

// removeListenerEntry removes entry from list. The runtime's listener hook
// learns it unless quiet is set.
function removeListenerEntry(list, entry, quiet) {
	var index = list.indexOf(entry);
	if (index >= 0) list.splice(index, 1);
	entry.removed = true;
	if (entry.signalState) {
		entry.signalState.algorithms.delete(entry.signalAlgorithm);
		entry.signalState = null;
		entry.signalAlgorithm = null;
	}
	if (entry.owner) {
		updateAbortSignalRetention(entry.owner);
		entry.owner = null;
	}
	if (entry.hookTarget) {
		var hookTarget = entry.hookTarget;
		entry.hookTarget = null;
		if (!quiet) notifyListenerHook(hookTarget, entry.hookType, list, false);
	}
}

// The functions the runtime registers to learn when an object's listeners
// of a type are added or removed, by object: Node.js's MessagePort keeps the
// event loop alive while it has message listeners.
var listenerHooks = new WeakMap();

// notifyListenerHook calls target's hook with the type of the listener that
// was added (added is true) or removed, and the number of listeners of that
// type now.
function notifyListenerHook(target, type, list, added) {
	var hook = listenerHooks.get(target);
	if (hook) hook(type, list.length, added);
}

// trackListener is called with each listener added to target.
function trackListener(target, type, entry, list) {
	trackAbortListener(target, type, entry);
	if (listenerHooks.has(target)) {
		entry.hookTarget = target;
		entry.hookType = type;
		notifyListenerHook(target, type, list, true);
	}
}

function addEventListenerImpl(target, type, callback, options, nodeStyle) {
	var state = eventTargetStateOf(target);
	type = webIDLString(type);
	var converted = convertEventListenerOptions(options, false);
	callback = convertEventListenerCallback(callback);
	if (callback === null) return;
	if (converted.signal && abortSignalStates.get(converted.signal).aborted) return;
	var list = listenersFor(state, type, true);
	for (var i = 0; i < list.length; i++) {
		var existing = list[i];
		if (!existing.eventHandler && existing.callback === callback && existing.capture === converted.capture) return;
	}
	var entry = {
		callback: callback,
		capture: converted.capture,
		passive: converted.passive,
		once: converted.once,
		removed: false,
		eventHandler: false,
		// A listener that Node.js's on() or once() added gets the event's
		// Node.js value in place of the event (nodeEventValues).
		nodeStyle: !!nodeStyle,
		signalState: null,
		signalAlgorithm: null,
		owner: null
	};
	list.push(entry);
	if (converted.signal) {
		var signalState = abortSignalStates.get(converted.signal);
		entry.signalState = signalState;
		entry.signalAlgorithm = function() {
			if (!entry.removed) removeListenerEntry(list, entry);
		};
		signalState.algorithms.add(entry.signalAlgorithm);
	}
	trackListener(target, type, entry, list);
	checkListenerLimit(target, state, type, list);
}

function removeEventListenerImpl(target, type, callback, options) {
	var state = eventTargetStateOf(target);
	type = webIDLString(type);
	var converted = convertEventListenerOptions(options, true);
	callback = convertEventListenerCallback(callback);
	if (callback === null) return;
	var list = listenersFor(state, type, false);
	if (!list) return;
	for (var i = 0; i < list.length; i++) {
		var entry = list[i];
		if (!entry.eventHandler && entry.callback === callback && entry.capture === converted.capture) {
			removeListenerEntry(list, entry);
			return;
		}
	}
}

// HTML's event handler processing algorithm: an error handler on the global
// object gets the five error arguments and cancels the event by returning
// true; any other handler cancels it by returning false.
function invokeEventHandler(target, handler, event, eventState) {
	var errorState = errorEventStates.get(event);
	if (eventState.type === 'error' && errorState && target === globalThis) {
		if (handler.call(target, errorState.message, errorState.filename, errorState.lineno, errorState.colno, errorState.error) === true) {
			cancelEvent(eventState);
		}
	} else if (handler.call(target, event) === false) {
		cancelEvent(eventState);
	}
}

function cancelEvent(eventState) {
	if (eventState.cancelable && !eventState.inPassiveListener) eventState.canceled = true;
}

// The value Node.js passes to the listeners that its on() and once() added,
// for an event that has one: a MessagePort's message event, which Node.js
// dispatches with the message's data. They get any other event itself.
var nodeEventValues = new WeakMap();

function invokeEventListener(target, entry, event, eventState) {
	var callback = entry.callback;
	var argument = event;
	if (entry.nodeStyle && nodeEventValues.has(event)) argument = nodeEventValues.get(event);
	try {
		if (entry.eventHandler) {
			invokeEventHandler(target, callback, event, eventState);
		} else if (typeof callback === 'function') {
			callback.call(target, argument);
		} else {
			var handleEvent = callback.handleEvent;
			if (typeof handleEvent !== 'function') {
				throw new TypeError('Event listener object has no callable handleEvent method');
			}
			handleEvent.call(callback, argument);
		}
	} catch (exception) {
		reportException(exception);
	} finally {
		eventState.inPassiveListener = false;
	}
}

// The DOM Standard's dispatch, for a target that is its own event path.
// startDispatch and finishDispatch are its steps before and after the
// listeners are invoked. The DOM Standard invokes the target twice,
// capturing listeners first, and stopPropagation() in the first pass skips
// the second.
function startDispatch(target, event, trusted) {
	var eventState = eventStates.get(event);
	if (!eventState) throw new TypeError("Failed to execute 'dispatchEvent': parameter is not an Event");
	if (!eventState.initialized || eventState.dispatching) {
		throw new DOMException('The event is already being dispatched or is not initialized', 'InvalidStateError');
	}
	eventState.dispatching = true;
	eventState.trusted = !!trusted;
	eventState.target = target;
	eventState.path = [target];
	eventState.eventPhase = Event.AT_TARGET;
	eventState.currentTarget = target;
	return eventState;
}

function finishDispatch(eventState) {
	eventState.dispatching = false;
	eventState.eventPhase = Event.NONE;
	eventState.currentTarget = null;
	eventState.path = null;
	eventState.inPassiveListener = false;
}

// invokeEntry is "inner invoke" for one listener of the pass: it reports
// whether it invoked the listener.
function invokeEntry(target, list, entry, event, eventState, capturing) {
	if (entry.removed || entry.capture !== capturing) return false;
	if (entry.once) removeListenerEntry(list, entry);
	eventState.inPassiveListener = entry.passive;
	invokeEventListener(target, entry, event, eventState);
	return true;
}

function dispatchEventImpl(target, event, trusted) {
	var targetState = eventTargetStateOf(target);
	var eventState = startDispatch(target, event, trusted);
	var list = listenersFor(targetState, eventState.type, false);
	var snapshot = list ? list.slice() : [];
	try {
		for (var pass = 0; pass < 2; pass++) {
			var capturing = pass === 0;
			if (!capturing && eventState.stopPropagation) break;
			for (var i = 0; i < snapshot.length; i++) {
				if (invokeEntry(target, list, snapshot[i], event, eventState, capturing) && eventState.stopImmediatePropagation) break;
			}
		}
	} finally {
		finishDispatch(eventState);
	}
	return !eventState.canceled;
}

// dispatchSteps is dispatchEventImpl as steps that pause after each listener
// they invoke. A task of the platform's that fires an event runs them through
// the event loop (__eventLoop's queueSteps), which returns to the engine at
// each pause, so a microtask checkpoint follows each listener as HTML's
// "clean up after running a callback" performs when the listener was the
// only script running. dispatchEvent() and the events the platform fires
// while script runs use dispatchEventImpl, which does not pause.
function* dispatchSteps(target, event, trusted) {
	var targetState = eventTargetStateOf(target);
	var eventState = startDispatch(target, event, trusted);
	var list = listenersFor(targetState, eventState.type, false);
	var snapshot = list ? list.slice() : [];
	try {
		for (var pass = 0; pass < 2; pass++) {
			var capturing = pass === 0;
			if (!capturing && eventState.stopPropagation) break;
			for (var i = 0; i < snapshot.length; i++) {
				if (!invokeEntry(target, list, snapshot[i], event, eventState, capturing)) continue;
				if (eventState.stopImmediatePropagation) break;
				yield;
			}
		}
	} finally {
		finishDispatch(eventState);
	}
	return !eventState.canceled;
}

var callFunction = Function.prototype.call.bind(Function.prototype.call);
var generatorNext = Object.getPrototypeOf(dispatchSteps).prototype.next;

// runSteps runs steps through to their end and returns their result.
function runSteps(steps) {
	var step;
	do {
		step = callFunction(generatorNext, steps);
	} while (!step.done);
	return step.value;
}

// queueSteps queues a task of the platform's whose steps fire events: see
// dispatchSteps. source is the event loop's source of the task (its
// createSource), the environment's when undefined.
function queueSteps(stepsFunction, source) {
	globalThis.__eventLoop.queueSteps(stepsFunction, source);
}

class EventTarget {
	constructor() {
		eventTargetStates.set(this, newEventTargetState());
	}
	addEventListener(type, callback, options) {
		if (arguments.length < 2) throw new TypeError("Failed to execute 'addEventListener': 2 arguments required");
		return addEventListenerImpl(this, type, callback, options);
	}
	removeEventListener(type, callback, options) {
		if (arguments.length < 2) throw new TypeError("Failed to execute 'removeEventListener': 2 arguments required");
		return removeEventListenerImpl(this, type, callback, options);
	}
	dispatchEvent(event) {
		return dispatchEventImpl(this, event, false);
	}
	[customInspectSymbol](depth, options) {
		var name = this.constructor.name;
		if (depth < 0)
			return name;

		var opts = {
			...options,
			depth: Number.isInteger(options.depth) ? options.depth - 1 : options.depth,
		};

		return name + ' ' + ramuneUtil.load().inspect({}, opts);
	}
}
defineToStringTag(EventTarget.prototype, 'EventTarget');
Object.defineProperty(EventTarget.prototype, 'constructor', {
	value: EventTarget, writable: true, enumerable: false, configurable: true
});
[['addEventListener', 2], ['removeEventListener', 2], ['dispatchEvent', 1]].forEach(function(pair) {
	setLength(EventTarget.prototype[pair[0]], pair[1]);
	defineMethod(EventTarget.prototype, pair[0], EventTarget.prototype[pair[0]]);
});
defineGlobal('EventTarget', EventTarget);

// Event handler IDL attributes occupy the listener list. Replacing one
// function with another keeps its original position; setting null removes it.
function defineEventHandlerAttribute(prototype, type, propertyName) {
	defineAccessor(prototype, propertyName, function() {
		var state = eventTargetStateOf(this);
		var entry = state.eventHandlers.get(type);
		return entry ? entry.callback : null;
	}, function(value) {
		var state = eventTargetStateOf(this);
		var list = listenersFor(state, type, true);
		var entry = state.eventHandlers.get(type);
		if (typeof value !== 'function') value = null;
		if (value === null) {
			if (entry) {
				removeListenerEntry(list, entry);
				state.eventHandlers.delete(type);
			}
			return;
		}
		if (entry && !entry.removed) {
			entry.callback = value;
			return;
		}
		entry = {
			callback: value,
			capture: false,
			passive: false,
			once: false,
			removed: false,
			eventHandler: true,
			signalState: null,
			signalAlgorithm: null,
			owner: null
		};
		list.push(entry);
		state.eventHandlers.set(type, entry);
		trackListener(this, type, entry, list);
		checkListenerLimit(this, state, type, list);
	});
}

// --- AbortSignal / AbortController ---

var abortSignalStates = new WeakMap();
var abortControllerStates = new WeakMap();
var abortSignalToken = {};
var weakMapHas = WeakMap.prototype.has;
// The brand check of AbortSignal, for Node's internal/abort_controller.
function isAbortSignal(value) {
	return callFunction(weakMapHas, abortSignalStates, value);
}

// Sources and dependents (AbortSignal.any) refer to each other weakly, as in
// the DOM Standard, so combining a long-lived signal with short-lived ones
// does not keep the short-lived ones alive. A dependent with abort listeners
// must stay alive while it can still abort, so it is retained here until it
// aborts, loses its listeners, or loses all of its sources.
var retainedAbortSignals = new Set();
var retainedSweepAt = 64;

function newAbortSignalState(signal) {
	return {
		object: signal,
		aborted: false,
		reason: undefined,
		algorithms: new Set(),
		dependents: null,
		dependentsPruneAt: 8,
		sourceSignals: null,
		dependent: false
	};
}

function liveSourceStates(state) {
	var out = [];
	if (!state.sourceSignals) return out;
	for (var i = 0; i < state.sourceSignals.length; i++) {
		var source = state.sourceSignals[i].deref();
		var sourceState = source && abortSignalStates.get(source);
		if (sourceState) out.push(sourceState);
	}
	return out;
}

function addDependentSignal(sourceState, dependent) {
	var set = sourceState.dependents;
	if (!set) set = sourceState.dependents = new Set();
	if (set.size >= sourceState.dependentsPruneAt) {
		set.forEach(function(ref) { if (ref.deref() === undefined) set.delete(ref); });
		sourceState.dependentsPruneAt = Math.max(8, set.size * 2);
	}
	set.add(new WeakRef(dependent));
}

function trackAbortListener(target, type, entry) {
	if (type !== 'abort') return;
	var state = abortSignalStates.get(target);
	if (!state || !state.dependent) return;
	entry.owner = target;
	updateAbortSignalRetention(target);
}

function updateAbortSignalRetention(signal) {
	var state = abortSignalStates.get(signal);
	if (!state) return;
	var list = eventTargetStates.get(signal).listeners.get('abort');
	if (state.dependent && !state.aborted && list && list.length > 0) {
		if (!retainedAbortSignals.has(signal)) {
			retainedAbortSignals.add(signal);
			if (retainedAbortSignals.size >= retainedSweepAt) sweepRetainedAbortSignals();
		}
	} else {
		retainedAbortSignals.delete(signal);
	}
}

function sweepRetainedAbortSignals() {
	retainedAbortSignals.forEach(function(signal) {
		var state = abortSignalStates.get(signal);
		if (!state || state.aborted || liveSourceStates(state).length === 0) retainedAbortSignals.delete(signal);
	});
	retainedSweepAt = Math.max(64, retainedAbortSignals.size * 2);
}

function abortSignalStateOf(object) {
	var state = abortSignalStates.get(object);
	if (!state) throw new TypeError('AbortSignal operation called on an incompatible object');
	return state;
}

// "signal abort": every dependent gets the reason before any abort steps
// run, then the signal's own steps run, then each dependent's.
function abortSignalImpl(state, reason) {
	runSteps(signalAbortSteps(state, reason));
}

function* signalAbortSteps(state, reason) {
	if (state.aborted) return;
	state.aborted = true;
	state.reason = reason;
	var dependents = [];
	if (state.dependents) {
		state.dependents.forEach(function(ref) {
			var dependent = ref.deref();
			var dependentState = dependent && abortSignalStates.get(dependent);
			if (dependentState && !dependentState.aborted) {
				dependentState.aborted = true;
				dependentState.reason = reason;
				dependents.push(dependentState);
			}
		});
		state.dependents = null;
	}
	yield* runAbortSteps(state);
	for (var i = 0; i < dependents.length; i++) yield* runAbortSteps(dependents[i]);
}

function* runAbortSteps(state) {
	var algorithms = Array.from(state.algorithms);
	state.algorithms.clear();
	for (var i = 0; i < algorithms.length; i++) algorithms[i]();
	yield* dispatchSteps(state.object, new Event('abort'), true);
	updateAbortSignalRetention(state.object);
}

// makeAbortError is the default reason of AbortSignal.abort() and
// AbortController.prototype.abort(): a new "AbortError" DOMException, as the
// DOM Standard says. The standard leaves the message open; this one, and
// AbortSignal.timeout()'s, are Node's (lib/internal/abort_controller.js).
function makeAbortError() {
	return new DOMException('This operation was aborted', 'AbortError');
}

function createAbortSignal() {
	return new AbortSignal(abortSignalToken);
}

// AbortSignal's and AbortController's.
function abortInspect(self, obj, depth, options) {
	if (depth < 0)
		return self;

	var opts = {
		...options,
		depth: options.depth === null ? null : options.depth - 1,
	};

	return self.constructor.name + ' ' + ramuneUtil.load().inspect(obj, opts);
}
class AbortSignal extends EventTarget {
	constructor(token) {
		super();
		if (token !== abortSignalToken) throw new TypeError('Illegal constructor');
		eventTargetStates.get(this).maxListeners = 0;
		abortSignalStates.set(this, newAbortSignalState(this));
	}
	get aborted() { return abortSignalStateOf(this).aborted; }
	get reason() { return abortSignalStateOf(this).reason; }
	throwIfAborted() {
		var state = abortSignalStateOf(this);
		if (state.aborted) throw state.reason;
	}
	[customInspectSymbol](depth, options) {
		return abortInspect(this, {
			aborted: this.aborted,
		}, depth, options);
	}
	static abort(reason) {
		if (arguments.length === 0 || reason === undefined) reason = makeAbortError();
		var signal = createAbortSignal();
		var state = abortSignalStates.get(signal);
		state.aborted = true;
		state.reason = reason;
		return signal;
	}
	static timeout(milliseconds) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'timeout': 1 argument required");
		// [EnforceRange] unsigned long long
		milliseconds = +milliseconds;
		if (!isFinite(milliseconds)) throw new TypeError('Invalid timeout');
		milliseconds = Math.trunc(milliseconds);
		if (milliseconds < 0 || milliseconds > Number.MAX_SAFE_INTEGER) throw new TypeError('Invalid timeout');
		var signal = createAbortSignal();
		var state = abortSignalStates.get(signal);
		// The timeout does not keep the event loop alive, as in Node.js, Deno
		// and Bun: a script that waits for nothing else ends before it.
		globalThis.__eventLoop.scheduleSteps(function() {
			return signalAbortSteps(state, new DOMException('The operation was aborted due to timeout', 'TimeoutError'));
		}, milliseconds, false);
		return signal;
	}
	static any(signals) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'any': 1 argument required");
		var list = sequenceOf(signals, 'AbortSignal.any');
		var states = [];
		for (var i = 0; i < list.length; i++) {
			var state = abortSignalStates.get(list[i]);
			if (!state) throw new TypeError('AbortSignal.any requires an array of AbortSignals');
			states.push(state);
		}
		var dependent = createAbortSignal();
		var dependentState = abortSignalStates.get(dependent);
		for (var k = 0; k < states.length; k++) {
			if (states[k].aborted) {
				dependentState.aborted = true;
				dependentState.reason = states[k].reason;
				return dependent;
			}
		}
		dependentState.dependent = true;
		dependentState.sourceSignals = [];
		var seen = new Set();
		for (var m = 0; m < states.length; m++) {
			// A dependent's own sources stand in for it, so sources are never
			// dependents themselves.
			var sources = states[m].dependent ? liveSourceStates(states[m]) : [states[m]];
			for (var n = 0; n < sources.length; n++) {
				if (seen.has(sources[n])) continue;
				seen.add(sources[n]);
				dependentState.sourceSignals.push(new WeakRef(sources[n].object));
				addDependentSignal(sources[n], dependent);
			}
		}
		return dependent;
	}
}

function sequenceOf(value, operation) {
	if (value === null || value === undefined || typeof value[Symbol.iterator] !== 'function') {
		throw new TypeError(operation + ' requires an iterable sequence');
	}
	var result = [];
	var iterator = value[Symbol.iterator]();
	while (true) {
		var step = iterator.next();
		if (step.done) break;
		result.push(step.value);
	}
	return result;
}

defineToStringTag(AbortSignal.prototype, 'AbortSignal');
Object.defineProperty(AbortSignal.prototype, 'constructor', {
	value: AbortSignal, writable: true, enumerable: false, configurable: true
});
Object.defineProperty(AbortSignal, 'length', { value: 0, configurable: true });
['aborted', 'reason'].forEach(function(name) {
	var desc = Object.getOwnPropertyDescriptor(AbortSignal.prototype, name);
	defineAccessor(AbortSignal.prototype, name, desc.get);
});
setLength(AbortSignal.prototype.throwIfAborted, 0);
defineMethod(AbortSignal.prototype, 'throwIfAborted', AbortSignal.prototype.throwIfAborted);
setLength(AbortSignal.abort, 0);
setLength(AbortSignal.timeout, 1);
setLength(AbortSignal.any, 1);
defineMethod(AbortSignal, 'abort', AbortSignal.abort);
defineMethod(AbortSignal, 'timeout', AbortSignal.timeout);
defineMethod(AbortSignal, 'any', AbortSignal.any);
defineEventHandlerAttribute(AbortSignal.prototype, 'abort', 'onabort');
defineGlobal('AbortSignal', AbortSignal);

class AbortController {
	constructor() {
		abortControllerStates.set(this, { signal: createAbortSignal() });
	}
	get signal() {
		var state = abortControllerStates.get(this);
		if (!state) throw new TypeError('AbortController signal getter called on an incompatible object');
		return state.signal;
	}
	abort(reason) {
		var state = abortControllerStates.get(this);
		if (!state) throw new TypeError('AbortController abort called on an incompatible object');
		if (arguments.length === 0 || reason === undefined) reason = makeAbortError();
		abortSignalImpl(abortSignalStates.get(state.signal), reason);
	}
	[customInspectSymbol](depth, options) {
		return abortInspect(this, {
			signal: this.signal,
		}, depth, options);
	}
}
defineToStringTag(AbortController.prototype, 'AbortController');
Object.defineProperty(AbortController.prototype, 'constructor', {
	value: AbortController, writable: true, enumerable: false, configurable: true
});
defineAccessor(AbortController.prototype, 'signal', Object.getOwnPropertyDescriptor(AbortController.prototype, 'signal').get);
setLength(AbortController.prototype.abort, 0);
defineMethod(AbortController.prototype, 'abort', AbortController.prototype.abort);
defineGlobal('AbortController', AbortController);

// --- ErrorEvent and PromiseRejectionEvent ---

var errorEventStates = new WeakMap();
var stringToWellFormed = String.prototype.toWellFormed;
class ErrorEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'ErrorEvent': 1 argument required");
		super(type, eventInitDict);
		var init = dictionaryObject(eventInitDict);
		// The attributes' initial values (error's is undefined), then
		// ErrorEventInit's members present, converted in the lexicographic
		// order Web IDL converts a dictionary's members in, after those of
		// EventInit. lineno and colno are unsigned longs: ToUint32.
		var state = { message: '', filename: '', lineno: 0, colno: 0, error: undefined };
		if (init !== null) {
			var colno = init.colno;
			if (colno !== undefined) state.colno = colno >>> 0;
			var error = init.error;
			if (error !== undefined) state.error = error;
			var filename = init.filename;
			if (filename !== undefined) state.filename = callFunction(stringToWellFormed, webIDLString(filename));
			var lineno = init.lineno;
			if (lineno !== undefined) state.lineno = lineno >>> 0;
			var message = init.message;
			if (message !== undefined) state.message = webIDLString(message);
		}
		errorEventStates.set(this, state);
	}
	get message() { return errorEventStateOf(this).message; }
	get filename() { return errorEventStateOf(this).filename; }
	get lineno() { return errorEventStateOf(this).lineno; }
	get colno() { return errorEventStateOf(this).colno; }
	get error() { return errorEventStateOf(this).error; }
}
setLength(ErrorEvent, 1);
function errorEventStateOf(object) {
	var state = errorEventStates.get(object);
	if (!state) throw new TypeError('ErrorEvent attribute getter called on an incompatible object');
	return state;
}
defineToStringTag(ErrorEvent.prototype, 'ErrorEvent');
Object.defineProperty(ErrorEvent.prototype, 'constructor', {
	value: ErrorEvent, writable: true, enumerable: false, configurable: true
});
['message', 'filename', 'lineno', 'colno', 'error'].forEach(function(name) {
	defineAccessor(ErrorEvent.prototype, name, Object.getOwnPropertyDescriptor(ErrorEvent.prototype, name).get);
});
defineGlobal('ErrorEvent', ErrorEvent);

var promiseRejectionEventStates = new WeakMap();
class PromiseRejectionEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'PromiseRejectionEvent': 1 argument required");
		super(type, eventInitDict);
		var init = dictionaryObject(eventInitDict);
		if (init === null || init.promise === undefined) {
			throw new TypeError("Failed to construct 'PromiseRejectionEvent': promise is required");
		}
		promiseRejectionEventStates.set(this, {
			promise: init.promise,
			reason: init.reason
		});
	}
	get promise() {
		var state = promiseRejectionEventStates.get(this);
		if (!state) throw new TypeError('promise getter called on an incompatible object');
		return state.promise;
	}
	get reason() {
		var state = promiseRejectionEventStates.get(this);
		if (!state) throw new TypeError('reason getter called on an incompatible object');
		return state.reason;
	}
}
setLength(PromiseRejectionEvent, 2);
defineToStringTag(PromiseRejectionEvent.prototype, 'PromiseRejectionEvent');
Object.defineProperty(PromiseRejectionEvent.prototype, 'constructor', {
	value: PromiseRejectionEvent, writable: true, enumerable: false, configurable: true
});
['promise', 'reason'].forEach(function(name) {
	defineAccessor(PromiseRejectionEvent.prototype, name, Object.getOwnPropertyDescriptor(PromiseRejectionEvent.prototype, name).get);
});
defineGlobal('PromiseRejectionEvent', PromiseRejectionEvent);

// --- ProgressEvent (XMLHttpRequest Standard), which FileReader fires ---

var progressEventStates = new WeakMap();
function progressEventDouble(value, member) {
	var number = +value;
	if (!isFinite(number)) {
		throw new TypeError("Failed to construct 'ProgressEvent': member " + member + ' is not a finite floating-point value');
	}
	return number;
}
class ProgressEvent extends Event {
	constructor(type, eventInitDict) {
		if (arguments.length === 0) throw new TypeError("Failed to construct 'ProgressEvent': 1 argument required");
		super(type, eventInitDict);
		var init = dictionaryObject(eventInitDict);
		var lengthComputable = init === null || init.lengthComputable === undefined ? false : !!init.lengthComputable;
		var loaded = init === null || init.loaded === undefined ? 0 : progressEventDouble(init.loaded, 'loaded');
		var total = init === null || init.total === undefined ? 0 : progressEventDouble(init.total, 'total');
		progressEventStates.set(this, { lengthComputable: lengthComputable, loaded: loaded, total: total });
	}
	get lengthComputable() { return progressEventStateOf(this).lengthComputable; }
	get loaded() { return progressEventStateOf(this).loaded; }
	get total() { return progressEventStateOf(this).total; }
}
setLength(ProgressEvent, 1);
function progressEventStateOf(object) {
	var state = progressEventStates.get(object);
	if (!state) throw new TypeError('ProgressEvent attribute getter called on an incompatible object');
	return state;
}
defineToStringTag(ProgressEvent.prototype, 'ProgressEvent');
Object.defineProperty(ProgressEvent.prototype, 'constructor', {
	value: ProgressEvent, writable: true, enumerable: false, configurable: true
});
['lengthComputable', 'loaded', 'total'].forEach(function(name) {
	defineAccessor(ProgressEvent.prototype, name, Object.getOwnPropertyDescriptor(ProgressEvent.prototype, name).get);
});
defineGlobal('ProgressEvent', ProgressEvent);

// --- Global object event target and error reporting ---

if (!eventTargetStates.has(globalThis)) eventTargetStates.set(globalThis, newEventTargetState());

defineGlobal('addEventListener', function addEventListener(type, callback, options) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'addEventListener': 2 arguments required");
	return addEventListenerImpl(globalThis, type, callback, options);
});
defineGlobal('removeEventListener', function removeEventListener(type, callback, options) {
	if (arguments.length < 2) throw new TypeError("Failed to execute 'removeEventListener': 2 arguments required");
	return removeEventListenerImpl(globalThis, type, callback, options);
});
defineGlobal('dispatchEvent', function dispatchEvent(event) {
	return dispatchEventImpl(globalThis, event, false);
});

defineEventHandlerAttribute(globalThis, 'error', 'onerror');
defineEventHandlerAttribute(globalThis, 'unhandledrejection', 'onunhandledrejection');
defineEventHandlerAttribute(globalThis, 'rejectionhandled', 'onrejectionhandled');

// The Node.js compatibility layer's handling of an exception or a rejection
// that no listener canceled: uncaughtHook(error, fromPromise, promise)
// reports whether it handled it, in place of the report on the console
// (onUncaught in nodecompat.go).
var uncaughtHook = null;

// The global object's "in error reporting mode" (HTML): an exception
// reported while the error event of another is being dispatched, such as
// one that an error listener throws, is not dispatched again.
var inErrorReportingMode = false;

var ErrorConstructor = Error;
var errorIsError = Error.isError;
var objectGetOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
var objectGetPrototypeOf = Object.getPrototypeOf;
var symbolToString = Symbol.prototype.toString;
var stringSplit = String.prototype.split;
var stringStartsWith = String.prototype.startsWith;
var regExpExec = RegExp.prototype.exec;
var weakMapGet = WeakMap.prototype.get;

// The value of the data property key of object or of the first object on its
// prototype chain that has the property, or undefined where that property is
// an accessor: no getter runs.
function dataProperty(object, key) {
	for (var o = object; o !== null; o = objectGetPrototypeOf(o)) {
		var desc = objectGetOwnPropertyDescriptor(o, key);
		if (desc !== undefined) return callFunction(hasOwn, desc, 'value') ? desc.value : undefined;
	}
	return undefined;
}

// A string for value that runs no script code: a symbol's description form,
// and for an object, which converting would call its methods, what
// Object.prototype.toString gives an ordinary object or function.
function describeValue(value) {
	if (typeof value === 'string') return value;
	if (typeof value === 'symbol') return callFunction(symbolToString, value);
	if (typeof value === 'function') return '[object Function]';
	if (value !== null && typeof value === 'object') return '[object Object]';
	return '' + value;
}

// The message of HTML's "extract error information", which leaves it to the
// implementation. As WebKit's sanitizedToString does, an error's is what
// Error.prototype.toString would give, from its name and message data
// properties (a DOMException's own name and message), without running a
// getter; any other value is described as it is.
function exceptionMessage(exception) {
	if (!errorIsError(exception)) return describeValue(exception);
	var name, message;
	var state = callFunction(weakMapGet, domExceptionStates, exception);
	if (state !== undefined) {
		name = state.name;
		message = state.message;
	} else {
		name = dataProperty(exception, 'name');
		message = dataProperty(exception, 'message');
	}
	name = name === undefined ? 'Error' : describeValue(name);
	message = message === undefined ? '' : describeValue(message);
	if (name === '') return message;
	if (message === '') return name;
	return name + ': ' + message;
}

// A frame of a stack trace that names a script: JavaScriptCore writes
// name@url:line:column, Ekuma "    at name (url:line:column)" or
// "    at url:line:column".
var stackFrame = /^(?:[^\n]*@|\s*at (?:[^\n]*\()?)([^\n]+?):(\d+):(\d+)\)?$/;

// The location of the first frame in stack that is in a script of the
// page's, as { filename, lineno, colno }, or null. The runtime's own scripts
// have no URL in JavaScriptCore's traces and are node:internal/ramune
// scripts in Ekuma's, its ports of Node.js's modules are node: scripts, and
// <eval> is the code that embedders pass to Exec and Eval.
function stackLocation(stack) {
	if (typeof stack !== 'string') return null;
	var lines = callFunction(stringSplit, stack, '\n');
	for (var i = 0; i < lines.length; i++) {
		var match = callFunction(regExpExec, stackFrame, lines[i]);
		if (match === null) continue;
		var url = match[1];
		if (url === '<eval>' || url === '[native code]' || callFunction(stringStartsWith, url, 'node:')) continue;
		return { filename: url, lineno: +match[2], colno: +match[3] };
	}
	return null;
}

// Where an error was made: JavaScriptCore's sourceURL, line and column
// properties, or the first frame of its stack. null for other values and for
// errors that carry no location.
function errorLocation(exception) {
	if (exception === null || (typeof exception !== 'object' && typeof exception !== 'function')) return null;
	var url = dataProperty(exception, 'sourceURL');
	var line = dataProperty(exception, 'line');
	var column = dataProperty(exception, 'column');
	if (typeof url === 'string' && url !== '' && typeof line === 'number' && typeof column === 'number') {
		return { filename: url, lineno: line, colno: column };
	}
	if (!errorIsError(exception)) return null;
	return stackLocation(dataProperty(exception, 'stack'));
}

// The location of the running script: the first frame outside the runtime's
// own scripts of a stack taken now.
function runningScriptLocation() {
	return stackLocation(new ErrorConstructor().stack);
}

// HTML's "report an exception" for the global object. locate, if given,
// finds where the exception happened when the value does not carry that:
// reportError's finds its caller.
function reportException(exception, locate) {
	var notHandled = true;
	if (!inErrorReportingMode) {
		// A proxy's traps can throw (a revoked one always does): its
		// message is then empty and its location unknown.
		var message = '', where = null;
		try { message = exceptionMessage(exception); } catch (_) {}
		try { where = errorLocation(exception); } catch (_) {}
		if (where === null && locate !== undefined) {
			try { where = locate(); } catch (_) {}
		}
		// The event's attributes are set, not converted from a dictionary,
		// so error is the exception even when that is undefined.
		var event = new ErrorEvent('error', { cancelable: true });
		var state = callFunction(weakMapGet, errorEventStates, event);
		state.message = message;
		if (where !== null) {
			state.filename = where.filename;
			state.lineno = where.lineno;
			state.colno = where.colno;
		}
		state.error = exception;
		inErrorReportingMode = true;
		try {
			notHandled = dispatchEventImpl(globalThis, event, true);
		} finally {
			inErrorReportingMode = false;
		}
	}
	if (notHandled && (uncaughtHook === null || !uncaughtHook(exception, false)) &&
		typeof console !== 'undefined' && console.error) {
		console.error('Uncaught', exception);
	}
}

// The promises marked as handled (Node's markPromiseAsHandled, V8's
// Promise::MarkAsHandled): their rejections are never reported.
var handledPromises = new WeakSet();
var weakSetAdd = WeakSet.prototype.add;
var weakSetHas = WeakSet.prototype.has;
function markPromiseAsHandled(promise) {
	callFunction(weakSetAdd, handledPromises, promise);
}

// The engine reports each rejected promise that still has no handler once
// the microtask queue is empty. As Node.js's processTicksAndRejections
// does, the rejections reported by the time the event loop goes on are
// handled together, before any other task (the event loop's
// queueRejections; HTML's "notify about rejected promises" queues a task
// instead): for each, the unhandledrejection event fires, and a rejection
// that no listener cancels goes to the uncaught hook or, without one, to the
// console. Neither engine tells when a handler is added later, so
// rejectionhandled is never fired.
var pendingRejections = [];
function notifyUnhandledRejection(promise, reason) {
	if (callFunction(weakSetHas, handledPromises, promise)) return;
	if (pendingRejections.length === 0) globalThis.__eventLoop.queueRejections(rejectionSteps);
	pendingRejections.push(promise, reason);
}
function* rejectionSteps() {
	var list = pendingRejections;
	pendingRejections = [];
	for (var i = 0; i < list.length; i += 2) {
		var promise = list[i];
		var reason = list[i + 1];
		var event = new PromiseRejectionEvent('unhandledrejection', {
			promise: promise,
			reason: reason,
			cancelable: true
		});
		if ((yield* dispatchSteps(globalThis, event, true)) && (uncaughtHook === null || !uncaughtHook(reason, true, promise)) &&
			typeof console !== 'undefined' && console.error) {
			console.error('Uncaught (in promise)', reason);
		}
	}
}

defineGlobal('reportError', function reportError(exception) {
	if (arguments.length === 0) throw new TypeError("Failed to execute 'reportError': 1 argument required");
	reportException(exception, runningScriptLocation);
});

defineGlobal('queueMicrotask', function queueMicrotask(callback) {
	if (arguments.length === 0) throw new TypeError("Failed to execute 'queueMicrotask': 1 argument required");
	if (typeof callback !== 'function') throw new TypeError('The callback is not a function');
	Promise.resolve().then(function() {
		try {
			callback();
		} catch (exception) {
			reportException(exception);
		}
	});
});

// Shared with webmessaging.go and the event-loop implementation. This object
// is deliberately non-enumerable; it is runtime-internal rather than a Web API.
Object.defineProperty(globalThis, '__webEvents', {
	value: {
		reportException: reportException,
		unhandledRejection: notifyUnhandledRejection,
		markPromiseAsHandled: markPromiseAsHandled,
		isAbortSignal: isAbortSignal,
		dispatchEvent: dispatchEventImpl,
		dispatchSteps: dispatchSteps,
		queueSteps: queueSteps,
		// createTaskSource makes a source of the event loop's poll-phase
		// tasks, such as a MessagePort's, and queueCloseSteps queues steps
		// for its close phase (see the event loop's createSource and
		// queueCloseSteps).
		createTaskSource: function() { return globalThis.__eventLoop.createSource(); },
		queueCloseSteps: function(stepsFunction) { globalThis.__eventLoop.queueCloseSteps(stepsFunction); },
		defineEventHandlerAttribute: defineEventHandlerAttribute,
		eventTargetStates: eventTargetStates,
		newEventTargetState: newEventTargetState,
		setNodeListenerLimitHooks: function(hooks) { nodeListenerLimitHooks = hooks; },
		// setListenerHook(target, hook) makes hook(type, count, added) run
		// after a listener of target is added or removed (see
		// notifyListenerHook).
		setListenerHook: function(target, hook) { listenerHooks.set(target, hook); },
		// What Node.js's NodeEventTarget (MessagePort's on(), once(),
		// emit() and the rest) needs: addNodeStyleListener adds a listener
		// that gets setNodeEventValue's value of the events that have one;
		// listenerTypes and listenerCount count the listeners (event
		// handlers included), and removeAllListeners removes those that
		// are not event handlers.
		addNodeStyleListener: function(target, type, listener, once) {
			addEventListenerImpl(target, type, listener, { once: !!once }, true);
		},
		setNodeEventValue: function(event, value) { nodeEventValues.set(event, value); },
		setUncaughtHook: function(hook) { uncaughtHook = hook; },
		listenerTypes: function(target) {
			var types = [];
			eventTargetStateOf(target).listeners.forEach(function(list, type) {
				if (list.length !== 0) types.push(type);
			});
			return types;
		},
		listenerCount: function(target, type) {
			var list = listenersFor(eventTargetStateOf(target), webIDLString(type), false);
			return list ? list.length : 0;
		},
		removeAllListeners: function(target, type) {
			var state = eventTargetStateOf(target);
			var types = type === undefined ? Array.from(state.listeners.keys()) : [webIDLString(type)];
			for (var i = 0; i < types.length; i++) {
				var list = listenersFor(state, types[i], false);
				if (!list) continue;
				var entries = list.slice();
				for (var j = 0; j < entries.length; j++) {
					// As Node.js's NodeEventTarget, this does not tell the
					// runtime's hook: a port stays ref'd.
					if (!entries[j].eventHandler) removeListenerEntry(list, entries[j], true);
				}
			}
		},
		sequenceOf: sequenceOf,
		webIDLString: webIDLString,
		defineGlobal: defineGlobal,
		defineAccessor: defineAccessor,
		defineMethod: defineMethod,
		defineToStringTag: defineToStringTag,
		dictionaryObject: dictionaryObject,
		setLength: setLength,
		now: currentHighResolutionTime,
		timeOrigin: timeOrigin,
		cloneDOMException: cloneDOMException,
		dataCloneError: function(message) { return new DOMException(message || 'The object could not be cloned.', 'DataCloneError'); },
		invalidStateError: function(message) { return new DOMException(message || 'The object is in an invalid state.', 'InvalidStateError'); }
	},
	writable: false, enumerable: false, configurable: true
});

})();
`
}

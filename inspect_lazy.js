// SPDX-License-Identifier: MIT
// Lazy half of Ramune's inspect shims. This file is parsed only when the
// inspect module is first loaded; it reconstructs primordials and Node's
// internal modules from the startup snapshots carried in the temporary state.
(function () {
'use strict';
var state = globalThis.__ramuneInspectState;
var ctx = state.lazyContext;
var globalObject = ctx.globalObject;
var objectDefineProperty = ctx.objectDefineProperty;
var objectSetPrototypeOf = ctx.objectSetPrototypeOf;
var objectFreeze = ctx.objectFreeze;
var objectCreate = ctx.objectCreate;
var reflectGetOwnPropertyDescriptor = ctx.reflectGetOwnPropertyDescriptor;
var reflectOwnKeys = ctx.reflectOwnKeys;
var reflectGetPrototypeOf = ctx.reflectGetPrototypeOf;
var reflectApply = ctx.reflectApply;
var functionBind = ctx.functionBind;
var uncurryThis = ctx.uncurryThis;
var applyBind = ctx.applyBind;
var arrayConstructor = ctx.arrayConstructor;
var errorConstructor = ctx.errorConstructor;
var typeErrorConstructor = ctx.typeErrorConstructor;
var numberConstructor = ctx.numberConstructor;
var stringConstructor = ctx.stringConstructor;
var setConstructor = ctx.setConstructor;
var encodeURIFunction = ctx.encodeURIFunction;
var uriFunctions = ctx.uriFunctions;
var symbolIterator = ctx.symbolIterator;
var symbolFor = ctx.symbolFor;
var namespaceCaptures = ctx.namespaceCaptures;
var namespaceNames = ctx.namespaceNames;
var intrinsicNames = ctx.intrinsicNames;
var intrinsicCaptures = ctx.intrinsicCaptures;
var promiseCapture = ctx.promiseCapture;
var typedArrayCapture = ctx.typedArrayCapture;
var iteratorCaptures = ctx.iteratorCaptures;
var StringPrototypeToUpperCase = ctx.StringPrototypeToUpperCase;
var StringPrototypeSlice = ctx.StringPrototypeSlice;
var ArrayIsArray = ctx.ArrayIsArray;
var ObjectPrototypeToString = ctx.ObjectPrototypeToString;
var ObjectPrototypePropertyIsEnumerable = ctx.ObjectPrototypePropertyIsEnumerable;
var isMap = ctx.isMap;
var isSet = ctx.isSet;
var isWeakMap = ctx.isWeakMap;
var isWeakSet = ctx.isWeakSet;
var isDate = ctx.isDate;
var isRegExp = ctx.isRegExp;
var typedArrayTag = ctx.typedArrayTag;
var isDataView = ctx.isDataView;
var isArrayBuffer = ctx.isArrayBuffer;
var isSharedArrayBuffer = ctx.isSharedArrayBuffer;
var isPromise = ctx.isPromise;
var isNativeError = ctx.isNativeError;
var isNumberObject = ctx.isNumberObject;
var isStringObject = ctx.isStringObject;
var isBooleanObject = ctx.isBooleanObject;
var isBigIntObject = ctx.isBigIntObject;
var isSymbolObject = ctx.isSymbolObject;
var consoleBackend = ctx.consoleBackend;
// The trace that the engine recorded for an error object, which the walkers
// of raw traces below read: on Ekuma, V8's stack trace API
// (stacktrace_ekuma.js) formats what stack reads, as V8 does.
var stackTraceHooks = state.stackTraceHooks;
var rawErrorStack = stackTraceHooks !== undefined ? stackTraceHooks.rawStack : function(error) { return error.stack; };
var startupGlobalNames = ctx.startupGlobalNames;
var SymbolPrototypeGetDescription = ctx.SymbolPrototypeGetDescription;
var inspectPromiseHook = ctx.inspectPromiseHook;
var types = ctx.types;
var moduleObject = state.module;

var primordials;

function getNewKey(key) {
	if (typeof key === 'symbol') {
		var description = SymbolPrototypeGetDescription(key) || '';
		if (description.length < 8) return description;
		return 'Symbol' + StringPrototypeToUpperCase(description[7]) + StringPrototypeSlice(description, 8);
	}
	return key.length === 0 ? key : StringPrototypeToUpperCase(key[0]) + StringPrototypeSlice(key, 1);
}

var varargsMethods = {
	ArrayOf: true,
	ArrayPrototypePush: true,
	ArrayPrototypeUnshift: true,
	MathHypot: true,
	MathMax: true,
	MathMin: true,
	StringFromCharCode: true,
	StringFromCodePoint: true,
	StringPrototypeConcat: true,
	TypedArrayOf: true,
};

// The captured descriptors are ordinary objects. User code that runs before
// the first load could give them inherited get, set or value fields through
// Object.prototype, so only their own fields are read.
function isAccessorDescriptor(descriptor) {
	return reflectGetOwnPropertyDescriptor(descriptor, 'get') !== undefined;
}
function ownDescriptorCopy(descriptor) {
	if (isAccessorDescriptor(descriptor)) {
		return {
			__proto__: null,
			get: descriptor.get,
			set: descriptor.set,
			enumerable: descriptor.enumerable,
			configurable: descriptor.configurable,
		};
	}
	return {
		__proto__: null,
		value: descriptor.value,
		writable: descriptor.writable,
		enumerable: descriptor.enumerable,
		configurable: descriptor.configurable,
	};
}

function eachCaptured(capture, fn) {
	if (capture === undefined) return;
	var descriptors = capture.descriptors;
	var keys = reflectOwnKeys(descriptors);
	for (var i = 0; i < keys.length; i++) {
		var key = keys[i];
		fn(key, descriptors[key], capture.object);
	}
}

function buildPrimordials() {
	if (primordials !== undefined) return primordials;
	var result = objectCreate(null);

	function copyAccessor(dest, prefix, key, descriptor) {
		objectDefineProperty(dest, prefix + 'Get' + key, {
			__proto__: null,
			value: uncurryThis(descriptor.get),
			enumerable: descriptor.enumerable,
			configurable: true,
		});
		if (descriptor.set !== undefined) {
			objectDefineProperty(dest, prefix + 'Set' + key, {
				__proto__: null,
				value: uncurryThis(descriptor.set),
				enumerable: descriptor.enumerable,
				configurable: true,
			});
		}
	}

	function copyPropsRenamed(capture, dest, prefix) {
		eachCaptured(capture, function (key, descriptor) {
			var newKey = getNewKey(key);
			if (isAccessorDescriptor(descriptor)) {
				copyAccessor(dest, prefix, newKey, descriptor);
			} else {
				var name = prefix + newKey;
				objectDefineProperty(dest, name, {
					__proto__: null,
					value: descriptor.value,
					writable: descriptor.writable,
					enumerable: descriptor.enumerable,
					configurable: descriptor.configurable,
				});
				if (varargsMethods[name] === true) {
					objectDefineProperty(dest, name + 'Apply', {
						__proto__: null,
						value: applyBind(descriptor.value, capture.object),
						writable: true,
						enumerable: false,
						configurable: true,
					});
				}
			}
		});
	}

	function copyPropsRenamedBound(capture, dest, prefix) {
		eachCaptured(capture, function (key, descriptor) {
			var newKey = getNewKey(key);
			if (isAccessorDescriptor(descriptor)) {
				copyAccessor(dest, prefix, newKey, descriptor);
			} else {
				var value = descriptor.value;
				if (typeof value === 'function') value = reflectApply(functionBind, value, [capture.object]);
				var name = prefix + newKey;
				objectDefineProperty(dest, name, {
					__proto__: null,
					value: value,
					writable: descriptor.writable,
					enumerable: descriptor.enumerable,
					configurable: descriptor.configurable,
				});
				if (varargsMethods[name] === true) {
					objectDefineProperty(dest, name + 'Apply', {
						__proto__: null,
						value: applyBind(descriptor.value, capture.object),
						writable: true,
						enumerable: false,
						configurable: true,
					});
				}
			}
		});
	}

	function copyPrototype(capture, dest, prefix) {
		eachCaptured(capture, function (key, descriptor) {
			var newKey = getNewKey(key);
			if (isAccessorDescriptor(descriptor)) {
				copyAccessor(dest, prefix, newKey, descriptor);
			} else {
				var value = descriptor.value;
				if (typeof value === 'function') value = uncurryThis(value);
				var name = prefix + newKey;
				objectDefineProperty(dest, name, {
					__proto__: null,
					value: value,
					writable: descriptor.writable,
					enumerable: descriptor.enumerable,
					configurable: descriptor.configurable,
				});
				if (varargsMethods[name] === true) {
					objectDefineProperty(dest, name + 'Apply', {
						__proto__: null,
						value: applyBind(descriptor.value),
						writable: true,
						enumerable: false,
						configurable: true,
					});
				}
			}
		});
	}

	result.globalThis = globalObject;
	// Node's primordials copy the URI functions under their own names.
	for (var ui = 0; ui < uriFunctions.length; ui++) result[uriFunctions[ui].name] = uriFunctions[ui];

	for (var ni = 0; ni < namespaceNames.length; ni++) {
		copyPropsRenamed(namespaceCaptures[namespaceNames[ni]], result, namespaceNames[ni]);
	}
	for (var ii = 0; ii < intrinsicNames.length; ii++) {
		var intrinsicName = intrinsicNames[ii];
		var capture = intrinsicCaptures[intrinsicName];
		if (capture === undefined) continue;
		result[intrinsicName] = capture.original;
		copyPropsRenamed(capture.constructor, result, intrinsicName);
		copyPrototype(capture.prototype, result, intrinsicName + 'Prototype');
	}
	if (promiseCapture !== undefined) {
		result.Promise = promiseCapture.original;
		result.PromisePrototype = promiseCapture.prototype.object;
		copyPropsRenamedBound(promiseCapture.constructor, result, 'Promise');
		copyPrototype(promiseCapture.prototype, result, 'PromisePrototype');
	}
	if (typedArrayCapture !== undefined) {
		result.TypedArray = typedArrayCapture.original;
		copyPrototype(typedArrayCapture.constructor, result, 'TypedArray');
		copyPrototype(typedArrayCapture.prototype, result, 'TypedArrayPrototype');
	}
	for (var iteratorName in iteratorCaptures) {
		var iteratorCapture = iteratorCaptures[iteratorName];
		if (iteratorCapture === undefined) continue;
		result[iteratorName] = iteratorCapture.original;
		copyPrototype(iteratorCapture.own, result, iteratorName);
	}

	// Node's primordials have these whatever the engine has: the runtime's
	// Symbol.dispose and Symbol.asyncDispose, and %AsyncIteratorPrototype%.
	if (result.SymbolDispose === undefined && ctx.symbolDispose !== undefined) result.SymbolDispose = ctx.symbolDispose;
	if (result.SymbolAsyncDispose === undefined && ctx.symbolAsyncDispose !== undefined) result.SymbolAsyncDispose = ctx.symbolAsyncDispose;
	result.AsyncIteratorPrototype = ctx.asyncIteratorPrototype;

	// Ekuma v0.5.0's Object.assign dereferences a nil prototype when an
	// empty object whose prototype is null takes the properties of another
	// object whose prototype is null: storage.(*RealmPart).AssignDataProperties
	// looks each key up on the target's prototype without checking for none.
	// lib/internal/http/client.js does that for each request made from a URL
	// (ObjectAssign({ __proto__: null }, input, options)). On Ekuma the
	// primordial is ECMA-262's Object.assign, step by step, until the engine
	// is fixed.
	if (consoleBackend === 'ekuma') {
		var engineObjectAssign = result.ObjectAssign;
		var objectConstructor = result.Object;
		result.ObjectAssign = function assign(target, source) {
			// ToObject(target), with the engine's TypeError for null and
			// undefined.
			var to = engineObjectAssign(target);
			for (var i = 1; i < arguments.length; i++) {
				var nextSource = arguments[i];
				if (nextSource === undefined || nextSource === null) continue;
				var from = objectConstructor(nextSource);
				var keys = reflectOwnKeys(from);
				for (var k = 0; k < keys.length; k++) {
					var descriptor = reflectGetOwnPropertyDescriptor(from, keys[k]);
					// Set(to, key, Get(from, key), true): an assignment in
					// strict code.
					if (descriptor !== undefined && descriptor.enumerable) to[keys[k]] = from[keys[k]];
				}
			}
			return to;
		};
	}

	function createSafeIterator(factory, next) {
		class SafeIterator {
			constructor(iterable) {
				this._iterator = factory(iterable);
			}
			next() {
				return next(this._iterator);
			}
			[symbolIterator]() {
				return this;
			}
		}
		objectSetPrototypeOf(SafeIterator.prototype, null);
		objectFreeze(SafeIterator.prototype);
		objectFreeze(SafeIterator);
		return SafeIterator;
	}

	result.SafeArrayIterator = createSafeIterator(
		result.ArrayPrototypeSymbolIterator,
		result.ArrayIteratorPrototypeNext,
	);
	result.SafeStringIterator = createSafeIterator(
		result.StringPrototypeSymbolIterator,
		result.StringIteratorPrototypeNext,
	);

	function copyProps(capture, dest) {
		eachCaptured(capture, function (key, descriptor) {
			if (!reflectGetOwnPropertyDescriptor(dest, key)) {
				objectDefineProperty(dest, key, ownDescriptorCopy(descriptor));
			}
		});
	}

	function makeSafe(capture, safe, next, iteratorPrototype) {
		var unsafe = capture.original;
		if (next) {
			var dummy = new unsafe();
			eachCaptured(capture.prototype, function (key, descriptor) {
				if (!reflectGetOwnPropertyDescriptor(safe.prototype, key)) {
					if (!isAccessorDescriptor(descriptor) &&
						typeof descriptor.value === 'function' &&
						descriptor.value.length === 0) {
						var trial;
						try { trial = reflectApply(descriptor.value, dummy, []); } catch (e) { trial = undefined; }
						if (trial !== undefined && trial !== null && reflectGetPrototypeOf(trial) === iteratorPrototype) {
							var createIterator = uncurryThis(descriptor.value);
							var SafeIterator = createSafeIterator(createIterator, next);
							descriptor = {
								__proto__: null,
								value: function () { return new SafeIterator(this); },
								writable: descriptor.writable,
								enumerable: descriptor.enumerable,
								configurable: descriptor.configurable,
							};
						}
					}
					objectDefineProperty(safe.prototype, key, ownDescriptorCopy(descriptor));
				}
			});
		} else {
			copyProps(capture.prototype, safe.prototype);
		}
		copyProps(capture.constructor, safe);
		objectSetPrototypeOf(safe.prototype, null);
		objectFreeze(safe.prototype);
		objectFreeze(safe);
		return safe;
	}

	if (intrinsicCaptures.Map !== undefined) {
		var mapConstructor = intrinsicCaptures.Map.original;
		var mapIteratorPrototype = iteratorCaptures.MapIteratorPrototype && iteratorCaptures.MapIteratorPrototype.original;
		result.SafeMap = makeSafe(
			intrinsicCaptures.Map,
			class SafeMap extends mapConstructor {},
			result.MapIteratorPrototypeNext,
			mapIteratorPrototype,
		);
	}
	if (intrinsicCaptures.Set !== undefined) {
		var setConstructorLocal = intrinsicCaptures.Set.original;
		var setIteratorPrototype = iteratorCaptures.SetIteratorPrototype && iteratorCaptures.SetIteratorPrototype.original;
		result.SafeSet = makeSafe(
			intrinsicCaptures.Set,
			class SafeSet extends setConstructorLocal {},
			result.SetIteratorPrototypeNext,
			setIteratorPrototype,
		);
	}
	if (intrinsicCaptures.WeakMap !== undefined) {
		result.SafeWeakMap = makeSafe(
			intrinsicCaptures.WeakMap,
			class SafeWeakMap extends intrinsicCaptures.WeakMap.original {},
		);
	}
	if (intrinsicCaptures.WeakSet !== undefined) {
		result.SafeWeakSet = makeSafe(
			intrinsicCaptures.WeakSet,
			class SafeWeakSet extends intrinsicCaptures.WeakSet.original {},
		);
	}
	if (intrinsicCaptures.WeakRef !== undefined) {
		result.SafeWeakRef = makeSafe(
			intrinsicCaptures.WeakRef,
			class SafeWeakRef extends intrinsicCaptures.WeakRef.original {},
		);
	}
	if (intrinsicCaptures.FinalizationRegistry !== undefined) {
		result.SafeFinalizationRegistry = makeSafe(
			intrinsicCaptures.FinalizationRegistry,
			class SafeFinalizationRegistry extends intrinsicCaptures.FinalizationRegistry.original {},
		);
	}

	// lib/internal/per_context/primordials.js's uncurryThis and applyBind,
	// and its SafePromise helpers, which settle through a SafePromise so
	// that user code that changes Promise.prototype.then does not reach
	// them.
	result.uncurryThis = uncurryThis;
	result.applyBind = function applyBind(fn) {
		return reflectApply(result.FunctionPrototypeBind, result.FunctionPrototypeApply, [fn]);
	};
	if (promiseCapture !== undefined) {
		var promiseConstructor = promiseCapture.original;
		var SafePromise = makeSafe(
			promiseCapture,
			class SafePromise extends promiseConstructor {
				// eslint-disable-next-line no-useless-constructor
				constructor(executor) {
					super(executor);
				}
			},
		);
		var promiseThen = result.PromisePrototypeThen;
		var arrayMap = result.ArrayPrototypeMap;
		var SafeArrayIteratorLocal = result.SafeArrayIterator;
		var arrayToSafePromiseIterable = function (promises, mapFn) {
			return new SafeArrayIteratorLocal(arrayMap(promises, function (promise, i) {
				return new SafePromise(function (a, b) { promiseThen(mapFn == null ? promise : mapFn(promise, i), a, b); });
			}));
		};
		result.SafePromisePrototypeFinally = function (thisPromise, onFinally) {
			return new promiseConstructor(function (a, b) {
				new SafePromise(function (a, b) { promiseThen(thisPromise, a, b); }).finally(onFinally).then(a, b);
			});
		};
		result.SafePromiseAll = function (promises, mapFn) {
			return new promiseConstructor(function (a, b) {
				SafePromise.all(arrayToSafePromiseIterable(promises, mapFn)).then(a, b);
			});
		};
		result.SafePromiseAllReturnArrayLike = function (promises, mapFn) {
			return new promiseConstructor(function (resolve, reject) {
				var length = promises.length;
				var returnVal = new Array(length);
				objectSetPrototypeOf(returnVal, null);
				if (length === 0) resolve(returnVal);
				var pendingPromises = length;
				for (var i = 0; i < length; i++) {
					var promise = mapFn != null ? mapFn(promises[i], i) : promises[i];
					(function (i) {
						promiseThen(result.PromiseResolve(promise), function (val) {
							returnVal[i] = val;
							if (--pendingPromises === 0) resolve(returnVal);
						}, reject);
					})(i);
				}
			});
		};
		result.SafePromiseAllReturnVoid = function (promises, mapFn) {
			return new promiseConstructor(function (resolve, reject) {
				var pendingPromises = promises.length;
				if (pendingPromises === 0) resolve();
				var onFulfilled = function () {
					if (--pendingPromises === 0) resolve();
				};
				for (var i = 0; i < promises.length; i++) {
					var promise = mapFn != null ? mapFn(promises[i], i) : promises[i];
					promiseThen(result.PromiseResolve(promise), onFulfilled, reject);
				}
			});
		};
		result.SafePromiseAllSettled = function (promises, mapFn) {
			return new promiseConstructor(function (a, b) {
				SafePromise.allSettled(arrayToSafePromiseIterable(promises, mapFn)).then(a, b);
			});
		};
		result.SafePromiseAllSettledReturnVoid = function (promises, mapFn) {
			return new promiseConstructor(function (resolve) {
				var pendingPromises = promises.length;
				if (pendingPromises === 0) resolve();
				var onSettle = function () {
					if (--pendingPromises === 0) resolve();
				};
				for (var i = 0; i < promises.length; i++) {
					var promise = mapFn != null ? mapFn(promises[i], i) : promises[i];
					promiseThen(result.PromiseResolve(promise), onSettle, onSettle);
				}
			});
		};
		result.SafePromiseAny = function (promises, mapFn) {
			return new promiseConstructor(function (a, b) {
				SafePromise.any(arrayToSafePromiseIterable(promises, mapFn)).then(a, b);
			});
		};
		result.SafePromiseRace = function (promises, mapFn) {
			return new promiseConstructor(function (a, b) {
				SafePromise.race(arrayToSafePromiseIterable(promises, mapFn)).then(a, b);
			});
		};
	}

	if (result.ErrorCaptureStackTrace === undefined) {
		result.ErrorCaptureStackTrace = function errorCaptureStackTrace() {};
	}
	if (result.SafeArrayIterator === undefined) {
		result.SafeArrayIterator = createSafeIterator(
			result.ArrayPrototypeSymbolIterator,
			result.ArrayIteratorPrototypeNext,
		);
	}
	objectSetPrototypeOf(result, null);
	objectFreeze(result);
	primordials = result;
	return result;
}

var moduleSupport;
function buildModuleSupport() {
	if (moduleSupport !== undefined) return moduleSupport;
	var P = primordials;
	var ErrorCtor = errorConstructor;

	// A field of a descriptor in a startup snapshot, read as an own property.
	function capturedField(capture, key, field) {
		if (capture === undefined) return undefined;
		var entry = reflectGetOwnPropertyDescriptor(capture.descriptors, key);
		if (entry === undefined) return undefined;
		var fieldEntry = reflectGetOwnPropertyDescriptor(entry.value, field);
		return fieldEntry === undefined ? undefined : fieldEntry.value;
	}

	// internalBinding('util'), from src/node_util.cc.
	function internalGetConstructorName(obj) {
		if (ArrayIsArray(obj)) return 'Array';
		if (isMap(obj)) return 'Map';
		if (isSet(obj)) return 'Set';
		if (isWeakMap(obj)) return 'WeakMap';
		if (isWeakSet(obj)) return 'WeakSet';
		if (isDate(obj)) return 'Date';
		if (isRegExp(obj)) return 'RegExp';
		var tag = typedArrayTag(obj);
		if (tag !== undefined) return tag;
		if (isDataView(obj)) return 'DataView';
		if (isArrayBuffer(obj)) return 'ArrayBuffer';
		if (isSharedArrayBuffer(obj)) return 'SharedArrayBuffer';
		if (isPromise(obj)) return 'Promise';
		if (isNativeError(obj)) return 'Error';
		if (isNumberObject(obj)) return 'Number';
		if (isStringObject(obj)) return 'String';
		if (isBooleanObject(obj)) return 'Boolean';
		if (isBigIntObject(obj)) return 'BigInt';
		if (isSymbolObject(obj)) return 'Symbol';
		return 'Object';
	}

	var arrayIndexRegExp = /^(0|[1-9][0-9]*)$/;
	function isArrayIndexKey(key) {
		return typeof key === 'string' &&
			P.RegExpPrototypeExec(arrayIndexRegExp, key) !== null &&
			numberConstructor(key) < 4294967295;
	}
	// GetOwnNonIndexProperties: the own keys of obj that are not array
	// indices and that filter, V8's PropertyFilter, takes: ONLY_WRITABLE
	// (1), ONLY_ENUMERABLE (2), ONLY_CONFIGURABLE (4), SKIP_STRINGS (8),
	// SKIP_SYMBOLS (16). An accessor property counts as writable, as in V8.
	function getOwnNonIndexProperties(obj, filter) {
		var keys = reflectOwnKeys(obj);
		var out = [];
		for (var i = 0; i < keys.length; i++) {
			var key = keys[i];
			if (typeof key === 'symbol') {
				if ((filter & 16) !== 0) continue;
			} else if ((filter & 8) !== 0 || isArrayIndexKey(key)) {
				continue;
			}
			if ((filter & 7) !== 0) {
				var descriptor = reflectGetOwnPropertyDescriptor(obj, key);
				if (descriptor === undefined) continue;
				if ((filter & 1) !== 0 && P.ObjectPrototypeHasOwnProperty(descriptor, 'value') && descriptor.writable !== true) continue;
				if ((filter & 2) !== 0 && descriptor.enumerable !== true) continue;
				if ((filter & 4) !== 0 && descriptor.configurable !== true) continue;
			}
			P.ArrayPrototypePush(out, key);
		}
		return out;
	}

	function getPromiseDetails(promise) {
		if (consoleBackend !== 'ekuma' || typeof inspectPromiseHook !== 'function') return undefined;
		var info;
		try { info = inspectPromiseHook(promise); } catch (e) { return undefined; }
		if (info === undefined || info === null) return undefined;
		if (info.state === 'pending') return [0, info.result];
		if (info.state === 'fulfilled') return [1, info.result];
		if (info.state === 'rejected') return [2, info.result];
		return undefined;
	}

	// The script name of each frame of a stack trace that runs JavaScript
	// source ('' when the source has no name), in V8's CurrentStackTrace
	// order. Frames of native functions are left out, as V8 leaves them out.
	// JavaScriptCore writes a frame as `name@url:line:column`, Ekuma as
	// `    at name (url:line:column)` or `    at url:line:column`.
	var stackPositionRegExp = /:\d+:\d+$/;
	function stackScriptNames(stack) {
		var names = [];
		var lines = P.StringPrototypeSplit(stack, '\n');
		for (var i = 0; i < lines.length; i++) {
			var line = lines[i];
			var location;
			if (consoleBackend === 'ekuma') {
				var at = P.StringPrototypeIndexOf(line, '    at ');
				if (at !== 0) continue;
				location = P.StringPrototypeSlice(line, 7);
				if (P.StringPrototypeEndsWith(location, ')')) {
					location = P.StringPrototypeSlice(location, P.StringPrototypeLastIndexOf(location, '(') + 1, location.length - 1);
				}
			} else {
				var sign = P.StringPrototypeIndexOf(line, '@');
				location = sign === -1 ? line : P.StringPrototypeSlice(line, sign + 1);
				if (location === '[native code]') continue;
				if (location === '') {
					P.ArrayPrototypePush(names, '');
					continue;
				}
			}
			var position = P.RegExpPrototypeExec(stackPositionRegExp, location);
			if (position === null) continue;
			P.ArrayPrototypePush(names, P.StringPrototypeSlice(location, 0, position.index));
		}
		return names;
	}
	// IsInsideNodeModules: whether the first of the innermost framesLimit
	// frames of the caller's stack that is not Node's own, and has a script
	// name, comes from a node_modules directory.
	function isInsideNodeModules(framesLimit) {
		var limit = typeof framesLimit === 'number' && (framesLimit | 0) === framesLimit ? framesLimit : 10;
		var stack;
		var limitDescriptor = reflectGetOwnPropertyDescriptor(ErrorCtor, 'stackTraceLimit');
		var writable = limitDescriptor !== undefined && limitDescriptor.writable === true;
		var userLimit = writable ? limitDescriptor.value : undefined;
		if (writable) ErrorCtor.stackTraceLimit = limit + 1;
		try {
			stack = rawErrorStack(new ErrorCtor());
		} finally {
			if (writable) ErrorCtor.stackTraceLimit = userLimit;
		}
		if (typeof stack !== 'string') return false;
		// The first frame is this function's.
		var names = stackScriptNames(stack);
		var count = P.MathMin(names.length, limit + 1);
		for (var i = 1; i < count; i++) {
			var name = names[i];
			if (name.length === 0 || P.StringPrototypeStartsWith(name, 'node:')) continue;
			return P.StringPrototypeIncludes(name, '/node_modules/') ||
				P.StringPrototypeIncludes(name, '\\node_modules\\') ||
				P.StringPrototypeIncludes(name, '/node_modules\\') ||
				P.StringPrototypeIncludes(name, '\\node_modules/');
		}
		return false;
	}

	// The frames of a stack trace, innermost first, as {name, script, line,
	// column}: the name of the function ('' for an anonymous one or for
	// top-level code), the script's name and the position, whose line and
	// column are undefined for a frame without one: native code's, and on
	// JavaScriptCore eval code's and the runtime's own scripts', which it
	// gives no URL (script is then what the frame names, '[native code]' or
	// ''). JavaScriptCore writes a frame as name@url:line:column, Ekuma as
	// "    at name (url:line:column)", where name may be "new Name" (a
	// construction) or "Type.name" (a method called on an object of the
	// type).
	function stackFrames(stack) {
		var frames = [];
		var lines = P.StringPrototypeSplit(stack, '\n');
		for (var i = 0; i < lines.length; i++) {
			var line = lines[i];
			var name;
			var location;
			if (consoleBackend === 'ekuma') {
				if (P.StringPrototypeIndexOf(line, '    at ') !== 0) continue;
				var text = P.StringPrototypeSlice(line, 7);
				var open = P.StringPrototypeIndexOf(text, ' (');
				if (open !== -1 && P.StringPrototypeEndsWith(text, ')')) {
					name = P.StringPrototypeSlice(text, 0, open);
					location = P.StringPrototypeSlice(text, open + 2, text.length - 1);
				} else {
					name = '';
					location = text;
				}
				if (P.StringPrototypeStartsWith(name, 'new ')) {
					name = P.StringPrototypeSlice(name, 4);
				} else {
					var dot = P.StringPrototypeIndexOf(name, '.');
					if (dot !== -1) name = P.StringPrototypeSlice(name, dot + 1);
				}
				if (name === '<anonymous>') name = '';
			} else {
				if (line.length === 0) continue;
				var sign = P.StringPrototypeIndexOf(line, '@');
				name = sign === -1 ? '' : P.StringPrototypeSlice(line, 0, sign);
				location = sign === -1 ? line : P.StringPrototypeSlice(line, sign + 1);
				if (name === 'global code' || name === 'module code' || name === 'eval code') name = '';
			}
			var frame = { __proto__: null, name: name, script: location, line: undefined, column: undefined };
			var position = P.RegExpPrototypeExec(stackPositionRegExp, location);
			if (position !== null) {
				var numbers = P.StringPrototypeSplit(P.StringPrototypeSlice(location, position.index + 1), ':');
				frame.script = P.StringPrototypeSlice(location, 0, position.index);
				frame.line = numberConstructor(numbers[0]);
				frame.column = numberConstructor(numbers[1]);
			}
			P.ArrayPrototypePush(frames, frame);
		}
		return frames;
	}
	// The frames of a stack trace that run JavaScript source at a position.
	function stackCallFrames(stack) {
		var all = stackFrames(stack);
		var frames = [];
		for (var i = 0; i < all.length; i++) {
			if (all[i].line !== undefined) P.ArrayPrototypePush(frames, all[i]);
		}
		return frames;
	}
	// The name of the script of this function in stack traces, or undefined
	// when its frames have no position (JavaScriptCore gives the runtime's
	// scripts no URL).
	var supportScriptName = null;
	function moduleSupportScriptName() {
		if (supportScriptName === null) {
			var frames = stackCallFrames(rawErrorStack(new ErrorCtor()));
			supportScriptName = frames.length > 0 && frames[0].name === 'moduleSupportScriptName' ? frames[0].script : undefined;
		}
		return supportScriptName;
	}
	// The ids of the scripts that call sites name, in the order they were
	// first seen: V8 numbers its scripts as it compiles them.
	var callSiteScriptIds = new P.SafeMap();
	// GetCallSites: the innermost frames frames of the stack of the caller of
	// lib/util.js's getCallSites, which calls this. Ekuma's stack traces
	// hold at most 16 frames.
	function getCallSites(frames) {
		var limitDescriptor = reflectGetOwnPropertyDescriptor(ErrorCtor, 'stackTraceLimit');
		var settable = limitDescriptor !== undefined && limitDescriptor.writable === true;
		var limit = frames + 8;
		for (;;) {
			var stack;
			if (settable) ErrorCtor.stackTraceLimit = limit;
			try {
				stack = rawErrorStack(new ErrorCtor());
			} finally {
				if (settable) ErrorCtor.stackTraceLimit = limitDescriptor.value;
			}
			if (typeof stack !== 'string') return [];
			var callSites = stackCallSites(stack, frames);
			// JavaScriptCore counts the frames of native functions and of the
			// runtime's own code against the limit: a stack that reached it
			// may hold more of the caller's frames.
			if (!settable || callSites.length === frames || P.StringPrototypeSplit(stack, '\n').length < limit) return callSites;
			limit *= 2;
		}
	}
	// The call sites of the first frames frames of stack that follow this
	// script's and lib/util.js's getCallSites, which calls the binding in a
	// tail position: both engines run strict-mode tail calls in place of the
	// caller's frame, so util's may be missing.
	function stackCallSites(stack, frames) {
		var parsed = stackCallFrames(stack);
		var ownScript = moduleSupportScriptName();
		var start = 0;
		while (start < parsed.length && (parsed[start].script === 'node:util' ||
			(ownScript !== undefined && parsed[start].script === ownScript))) {
			start++;
		}
		var callSites = [];
		for (var i = start; i < parsed.length && callSites.length < frames; i++) {
			var frame = parsed[i];
			var scriptId = callSiteScriptIds.get(frame.script);
			if (scriptId === undefined) {
				scriptId = '' + (callSiteScriptIds.size + 1);
				callSiteScriptIds.set(frame.script, scriptId);
			}
			P.ArrayPrototypePush(callSites, {
				__proto__: null,
				functionName: frame.name,
				scriptId: scriptId,
				scriptName: frame.script,
				lineNumber: frame.line,
				columnNumber: frame.column,
				column: frame.column,
			});
		}
		return callSites;
	}

	// GetErrorSourcePositions (src/node_errors.cc): where the stack trace of
	// error starts, as V8's Exception::CreateMessage takes it, as
	// {sourceLine, scriptResourceName, lineNumber, startColumn}: the line of
	// source, the script's name, the line number and the 0-based column.
	// lib/internal/assert/utils.js asks it where an assert function was
	// called: Error.captureStackTrace left the frames of the function and
	// of its callees out of error's stack trace, so the first frame is the
	// call's. V8's column of a call is that of the property name of a.b(),
	// of the callee of f(), and of the '(' after other callees, a[k] or (f).
	// Ramune: V8 has the source of every script; the runtime has that of the
	// modules its loader compiles (scriptSource, which nodecompat.go provides
	// as 'internal/ramune/script_source'), so sourceLine is undefined for a
	// call elsewhere (eval code, new Function). Ekuma has no
	// Error.captureStackTrace, so error has no stack trace there: the frame
	// is the first that follows this binding's, those of Node's modules and
	// those of native code. Both engines run strict-mode tail calls in place
	// of the caller's frame, so the call of a function that returns
	// assert.ok(...) has no frame and the position is its caller's call.
	function getErrorSourcePositions(error) {
		var frame;
		var stackDescriptor = reflectGetOwnPropertyDescriptor(error, 'stack');
		if (stackDescriptor !== undefined && typeof stackDescriptor.value === 'string') {
			frame = stackFrames(stackDescriptor.value)[0];
		} else if (consoleBackend === 'ekuma') {
			frame = callerFrame();
		}
		var positions = { __proto__: null, sourceLine: undefined, scriptResourceName: undefined, lineNumber: undefined, startColumn: undefined };
		if (frame === undefined || frame.line === undefined) return positions;
		positions.scriptResourceName = frame.script;
		positions.lineNumber = frame.line;
		positions.startColumn = frame.column - 1;
		var sources = runtimePart('internal/ramune/script_source');
		var text = sources === undefined ? undefined : sources.scriptSource(frame.script);
		if (typeof text !== 'string') return positions;
		var sourceLine = sourceLineAt(text, frame.line);
		if (sourceLine === undefined) return positions;
		positions.sourceLine = sourceLine;
		positions.startColumn = consoleBackend === 'ekuma' ?
			ekumaCallColumn(sourceLine, positions.startColumn) :
			callColumn(sourceLine, positions.startColumn);
		return positions;
	}
	// The frame of the caller of the function of Node's modules that called
	// this binding: the first that follows this script's frames, those of
	// Node's modules (node:*) and those of native code.
	function callerFrame() {
		var frames = stackFrames(rawErrorStack(new ErrorCtor()));
		var ownScript = moduleSupportScriptName();
		var i = 0;
		while (i < frames.length && frames[i].script === ownScript) i++;
		while (i < frames.length && (frames[i].line === undefined || P.StringPrototypeStartsWith(frames[i].script, 'node:'))) i++;
		return frames[i];
	}
	// Error.captureStackTrace(object, constructorOpt) as V8 writes it, for a
	// function constructorOpt that is on the stack (console.trace of
	// internal/console/constructor): object.stack is object's
	// Error.prototype.toString line, then a line for each frame that follows
	// constructorOpt's, `    at name (location)` or `    at location`.
	// Ekuma's is V8's (stacktrace_ekuma.js). JavaScriptCore's
	// Error.captureStackTrace finds the frames, and its `name@location`
	// lines are rewritten as console.trace of console_runtime.js rewrites
	// them.
	function captureStackTrace(object, constructorOpt) {
		if (consoleBackend === 'ekuma') {
			P.ErrorCaptureStackTrace(object, constructorOpt);
			return;
		}
		var lines = [];
		var i;
		var line;
		var holder = { __proto__: null };
		P.ErrorCaptureStackTrace(holder, constructorOpt);
		var stackDescriptor = reflectGetOwnPropertyDescriptor(holder, 'stack');
		var frames = stackDescriptor !== undefined && typeof stackDescriptor.value === 'string' ? P.StringPrototypeSplit(stackDescriptor.value, '\n') : [];
		for (i = 0; i < frames.length; i++) {
			line = frames[i];
			if (line === '' || line === '@' || line === 'global code' || line === 'global code@') continue;
			var sign = P.StringPrototypeIndexOf(line, '@');
			if (sign === -1) {
				P.ArrayPrototypePush(lines, '    at ' + line);
				continue;
			}
			var functionName = P.StringPrototypeSlice(line, 0, sign);
			var location = P.StringPrototypeSlice(line, sign + 1) || '<unknown>';
			P.ArrayPrototypePush(lines, '    at ' + (functionName ? functionName + ' (' + location + ')' : location));
		}
		var text = P.ErrorPrototypeToString(object);
		for (i = 0; i < lines.length; i++) text += '\n' + lines[i];
		P.ObjectDefineProperty(object, 'stack', { __proto__: null, value: text, writable: true, enumerable: false, configurable: true });
	}
	// The line lineNumber (from 1) of the source text, without its line
	// terminator, or undefined if text has fewer lines.
	var lineTerminatorRegExp = /\r\n?|[\n\u2028\u2029]/g;
	function sourceLineAt(text, lineNumber) {
		var start = 0;
		lineTerminatorRegExp.lastIndex = 0;
		for (var line = 1; line < lineNumber; line++) {
			var terminator = P.RegExpPrototypeExec(lineTerminatorRegExp, text);
			if (terminator === null) return undefined;
			start = terminator.index + terminator[0].length;
		}
		var end = P.RegExpPrototypeExec(lineTerminatorRegExp, text);
		return P.StringPrototypeSlice(text, start, end === null ? text.length : end.index);
	}
	// V8's column of a call in line that Ekuma puts at column: Ekuma's is
	// V8's but for a parenthesized callee, (0, f)(), where it is the
	// callee's ')' (V8 never puts a call there): V8's is the '(' after it.
	function ekumaCallColumn(line, column) {
		if (P.StringPrototypeCharCodeAt(line, column) !== 0x29) return column;
		var next = column + 1;
		while (next < line.length && (P.StringPrototypeCharCodeAt(line, next) === 0x20 || P.StringPrototypeCharCodeAt(line, next) === 0x09)) next++;
		return P.StringPrototypeCharCodeAt(line, next) === 0x28 ? next : column;
	}
	// V8's column of a call in line that JavaScriptCore puts where its callee
	// ends, at end: the start of the identifier the callee ends with (the
	// property name of a.b(), the callee of f()), or end, after other
	// callees.
	function callColumn(line, end) {
		var acorn = requireInternal('internal/deps/acorn/acorn/dist/acorn');
		var start = end;
		while (start > 0) {
			var code = P.StringPrototypeCharCodeAt(line, start - 1);
			var width = 1;
			if (code >= 0xDC00 && code <= 0xDFFF && start > 1) {
				var high = P.StringPrototypeCharCodeAt(line, start - 2);
				if (high >= 0xD800 && high <= 0xDBFF) {
					code = (high - 0xD800) * 0x400 + (code - 0xDC00) + 0x10000;
					width = 2;
				}
			}
			if (!acorn.isIdentifierChar(code, true)) break;
			start -= width;
		}
		return start;
	}

	// DefineLazyProperties (src/node_util.cc): target gets, for each key, a
	// property whose value is the named export of the module source (an id),
	// or the exports of the module source[key], required when the property
	// is first read. Ramune: V8 makes these lazy data properties, which
	// JavaScript cannot make; they are accessors, as Node's own JavaScript
	// defineLazyProperties made them before v24 (lib/internal/util.js), that
	// turn into data properties when first read or written. Written through
	// an object that inherits it, the property is defined on that object, as
	// a data property's [[Set]] defines it.
	function defineLazyProperties(target, source, keys, enumerable) {
		var isEnumerable = enumerable === undefined || enumerable === true;
		var descriptors = { __proto__: null };
		for (var i = 0; i < keys.length; i++) {
			var key = keys[i];
			if (typeof source === 'string') {
				descriptors[key] = lazyPropertyDescriptor(target, key, source, false, isEnumerable);
			} else {
				descriptors[key] = lazyPropertyDescriptor(target, key, source[key], true, isEnumerable);
			}
		}
		P.ObjectDefineProperties(target, descriptors);
	}
	function lazyPropertyDescriptor(target, key, id, wholeModule, enumerable) {
		function set(value) {
			if (this === target) {
				P.ObjectDefineProperty(target, key, { __proto__: null, value: value, writable: true });
			} else if ((typeof this === 'object' && this !== null) || typeof this === 'function') {
				P.ObjectDefineProperty(this, key, { __proto__: null, value: value, writable: true, enumerable: true, configurable: true });
			}
		}
		P.ObjectDefineProperty(set, 'name', { __proto__: null, value: 'set ' + key });
		function get() {
			var exports = requireInternal(id);
			var value = wholeModule ? exports : exports[key];
			P.ObjectDefineProperty(target, key, { __proto__: null, value: value, writable: true });
			return value;
		}
		P.ObjectDefineProperty(get, 'name', { __proto__: null, value: 'get ' + key });
		return { __proto__: null, configurable: true, enumerable: enumerable, get: get, set: set };
	}

	var utilBinding = {
		__proto__: null,
		constants: {
			__proto__: null,
			ALL_PROPERTIES: 0,
			ONLY_WRITABLE: 1,
			ONLY_ENUMERABLE: 2,
			ONLY_CONFIGURABLE: 4,
			SKIP_STRINGS: 8,
			SKIP_SYMBOLS: 16,
			kPending: 0,
			kFulfilled: 1,
			kRejected: 2,
		},
		privateSymbols: {
			__proto__: null,
			arrow_message_private_symbol: P.Symbol('arrow_message_private_symbol'),
			decorated_private_symbol: P.Symbol('decorated_private_symbol'),
		},
		getOwnNonIndexProperties: getOwnNonIndexProperties,
		getPromiseDetails: getPromiseDetails,
		getProxyDetails: function getProxyDetails() { return undefined; },
		previewEntries: function previewEntries() {
			throw new ErrorCtor('previewEntries is not available in Ramune');
		},
		getConstructorName: internalGetConstructorName,
		getExternalValue: function getExternalValue() {
			throw new ErrorCtor('getExternalValue is not available in Ramune');
		},
		isInsideNodeModules: isInsideNodeModules,
		defineLazyProperties: defineLazyProperties,
		// SharedArrayBuffer.prototype.growable's getter, which webidl.js
		// calls on a SharedArrayBuffer, as Node's binding has it.
		getSharedArrayBufferGrowable: state.sharedArrayBufferGrowable,
		// The global SharedArrayBuffer at startup: the engine's, or the one
		// NodeCompat installs on JavaScriptCore, which the snapshot of the
		// intrinsics predates.
		constructSharedArrayBuffer: function constructSharedArrayBuffer(size) { return new state.sharedArrayBuffer(size); },
		// uv_guess_handle's type of fd, as Node numbers it ('UNKNOWN' where
		// the runtime has no read handles).
		guessHandleType: function guessHandleType(fd) {
			return typeof state.stdioNative === 'function' ? state.stdioNative('guess', fd) : 5;
		},
		sleep: function sleep() {},
		getCallSites: getCallSites,
		// ParseEnv (src/node_dotenv.cc).
		parseEnv: function parseEnv(content) {
			return requireInternal('binding:dotenv').parseEnv(content);
		},
		// MarkPromiseAsHandled: the runtime never reports the promise's
		// rejection (webevents.go).
		markPromiseAsHandled: function markPromiseAsHandled(promise) {
			if (typeof state.markPromiseAsHandled === 'function') state.markPromiseAsHandled(promise);
		},
	};
	// internalBinding('timers'), for what its JavaScript users read of it:
	// uv_now, the event loop's clock in whole milliseconds.
	var timersBinding = {
		__proto__: null,
		getLibuvNow: function getLibuvNow() { return P.MathFloor(state.loopTimers.now()); },
	};

	var messagingBinding = { __proto__: null, DOMException: state.domException };
	// internalBinding('errors'). triggerUncaughtException reaches the runtime's
	// uncaught-exception path; diagnostics_channel calls it only for an
	// exception, never for a promise rejection.
	var errorsBinding = {
		__proto__: null,
		triggerUncaughtException: function triggerUncaughtException(error, fromPromise) {
			ramuneBinding.reportException(error);
		},
		getErrorSourcePositions: getErrorSourcePositions,
		exitCodes: { __proto__: null, kNoFailure: 0 },
		// V8's PrepareStackTraceCallback, which formats each stack: on Ekuma
		// the stack trace API's (stacktrace_ekuma.js); JavaScriptCore formats
		// its stacks itself.
		setPrepareStackTraceCallback: function setPrepareStackTraceCallback(callback) {
			if (stackTraceHooks !== undefined) stackTraceHooks.setPrepareStackTraceCallback(callback);
		},
	};
	// internalBinding('constants'), made on first use: os and fs are the
	// objects of os.constants and fs.constants (nodeConstants in
	// inspect_shims.js); crypto has OpenSSL 3.5.9's constants, what official Node
	// v26.14.0 builds use.
	var constantsBinding;
	function getConstantsBinding() {
		if (constantsBinding !== undefined) return constantsBinding;
		var shared = state.nodeConstants();
		constantsBinding = {
			__proto__: null,
			os: shared.os,
			fs: shared.fs,
			crypto: {
			__proto__: null,
			"OPENSSL_VERSION_NUMBER": 810549392,
			"SSL_OP_ALL": 2147485760,
			"SSL_OP_ALLOW_NO_DHE_KEX": 1024,
			"SSL_OP_ALLOW_UNSAFE_LEGACY_RENEGOTIATION": 262144,
			"SSL_OP_CIPHER_SERVER_PREFERENCE": 4194304,
			"SSL_OP_CISCO_ANYCONNECT": 32768,
			"SSL_OP_COOKIE_EXCHANGE": 8192,
			"SSL_OP_CRYPTOPRO_TLSEXT_BUG": 2147483648,
			"SSL_OP_DONT_INSERT_EMPTY_FRAGMENTS": 2048,
			"SSL_OP_LEGACY_SERVER_CONNECT": 4,
			"SSL_OP_NO_COMPRESSION": 131072,
			"SSL_OP_NO_ENCRYPT_THEN_MAC": 524288,
			"SSL_OP_NO_QUERY_MTU": 4096,
			"SSL_OP_NO_RENEGOTIATION": 1073741824,
			"SSL_OP_NO_SESSION_RESUMPTION_ON_RENEGOTIATION": 65536,
			"SSL_OP_NO_SSLv2": 0,
			"SSL_OP_NO_SSLv3": 33554432,
			"SSL_OP_NO_TICKET": 16384,
			"SSL_OP_NO_TLSv1": 67108864,
			"SSL_OP_NO_TLSv1_1": 268435456,
			"SSL_OP_NO_TLSv1_2": 134217728,
			"SSL_OP_NO_TLSv1_3": 536870912,
			"SSL_OP_PRIORITIZE_CHACHA": 2097152,
			"SSL_OP_TLS_ROLLBACK_BUG": 8388608,
			"DH_CHECK_P_NOT_SAFE_PRIME": 2,
			"DH_CHECK_P_NOT_PRIME": 1,
			"DH_UNABLE_TO_CHECK_GENERATOR": 4,
			"DH_NOT_SUITABLE_GENERATOR": 8,
			"RSA_PKCS1_PADDING": 1,
			"RSA_SSLV23_PADDING": 2,
			"RSA_NO_PADDING": 3,
			"RSA_PKCS1_OAEP_PADDING": 4,
			"RSA_X931_PADDING": 5,
			"RSA_PKCS1_PSS_PADDING": 6,
			"RSA_PSS_SALTLEN_DIGEST": -1,
			"RSA_PSS_SALTLEN_MAX_SIGN": -2,
			"RSA_PSS_SALTLEN_AUTO": -2,
			"defaultCoreCipherList": "TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256:TLS_AES_128_GCM_SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-AES256-GCM-SHA384:DHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-SHA256:DHE-RSA-AES128-SHA256:ECDHE-RSA-AES256-SHA384:DHE-RSA-AES256-SHA384:ECDHE-RSA-AES256-SHA256:DHE-RSA-AES256-SHA256:HIGH:!aNULL:!eNULL:!EXPORT:!DES:!RC4:!MD5:!PSK:!SRP:!CAMELLIA",
			"TLS1_VERSION": 769,
			"TLS1_1_VERSION": 770,
			"TLS1_2_VERSION": 771,
			"TLS1_3_VERSION": 772,
			"POINT_CONVERSION_COMPRESSED": 2,
			"POINT_CONVERSION_UNCOMPRESSED": 4,
			"POINT_CONVERSION_HYBRID": 6,
			"defaultCipherList": "TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256:TLS_AES_128_GCM_SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-AES256-GCM-SHA384:DHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-SHA256:DHE-RSA-AES128-SHA256:ECDHE-RSA-AES256-SHA384:DHE-RSA-AES256-SHA384:ECDHE-RSA-AES256-SHA256:DHE-RSA-AES256-SHA256:HIGH:!aNULL:!eNULL:!EXPORT:!DES:!RC4:!MD5:!PSK:!SRP:!CAMELLIA"
		},
		};
		// NODE_DEFINE_CONSTANT's properties are read-only and not
		// configurable.
		P.ObjectKeys(constantsBinding.crypto).forEach(function(key) {
			if (key === 'defaultCipherList') return;
			var d = P.ObjectGetOwnPropertyDescriptor(constantsBinding.crypto, key);
			P.ObjectDefineProperty(constantsBinding.crypto, key, {
				__proto__: null, value: d.value, writable: false, enumerable: true, configurable: false,
			});
		});
		// zlib's constants are its binding's (DefineZlibConstants).
		P.ObjectDefineProperty(constantsBinding, 'zlib', {
			__proto__: null,
			get: function zlib() { return requireInternal('binding:zlib').constants; },
			enumerable: true,
			configurable: false,
		});
		// The formats of GetFormatOfExtensionlessFile (src/node_constants.h).
		constantsBinding.internal = { __proto__: null, EXTENSIONLESS_FORMAT_JAVASCRIPT: 0, EXTENSIONLESS_FORMAT_WASM: 1 };
		return constantsBinding;
	}
	var configBinding = {
		__proto__: null,
		hasIntl: false,
		// The engine's default locale. JavaScriptCore's Intl uses the
		// process's locale environment as ICU's default; Ekuma has no Intl,
		// where the answer is en-US.
		getDefaultLocale: function getDefaultLocale() {
			if (state.intlDateTimeFormat === undefined) return 'en-US';
			try {
				return new state.intlDateTimeFormat().resolvedOptions().locale || 'en-US';
			} catch (e) {
				return 'en-US';
			}
		},
	};

	var nodeNatives;
	var nodeNativesLoaded = false;
	var ramuneBinding = {
		__proto__: null,
		backend: consoleBackend,
		startupGlobalNames: startupGlobalNames,
		userAgent: state.userAgent,
		// The byteLength accessor of the global SharedArrayBuffer at
		// startup, uncurried (nodebinding/buffer.js).
		sharedArrayBufferByteLength: state.sharedArrayBufferByteLength,
		// The global atob and btoa, which the buffer module exports.
		atob: state.atob,
		btoa: state.btoa,
		// The functions whose replacement nodebinding/string_bytes.js detects.
		intrinsics: {
			__proto__: null,
			charCodeAt: capturedField(intrinsicCaptures.String && intrinsicCaptures.String.prototype, 'charCodeAt', 'value'),
			typedArrayLength: capturedField(typedArrayCapture && typedArrayCapture.prototype, 'length', 'get'),
		},
		// Go versions of the loops of nodebinding/string_bytes.js, on the
		// backends that have them (nodenatives_ekuma.go).
		nodeNatives: function() {
			if (!nodeNativesLoaded) {
				nodeNatives = typeof state.nodeNatives === 'function' ? state.nodeNatives() : undefined;
				nodeNativesLoaded = true;
			}
			return nodeNatives;
		},
		// The Go natives of nodebinding/zlib.js, and the task queue where the
		// completions of its asynchronous writes run.
		zlib: state.zlibNatives,
		// The Go native of nodebinding/crypto.js, cryptoNode(op, ...), and the
		// slots of Ramune's existing WebCrypto CryptoKeys.
		cryptoNode: state.cryptoNodeNative,
		cryptoKeySlots: state.cryptoKeySlots,
		// The Go native of nodebinding/fs.js and fs_dir.js, fs(op, ...), and
		// the event loop's internal timers (StatWatcher's).
		fs: state.fsNative,
		dns: state.dnsNative,
		net: state.netNative,
		httpParser: state.httpParserNative,
		loopTimers: state.loopTimers,
		// The Go native of nodebinding/signal_wrap.js, signal(op, ...).
		signal: state.signalNative,
		// The Go native of nodebinding/locks.js, locks(op, ...).
		locks: state.locksNative,
		// The Go natives of nodebinding/os.js, process_methods.js and credentials.js.
		os: state.osNative,
		// V8's Error.captureStackTrace, for console.trace of
		// internal/console/constructor.
		captureStackTrace: captureStackTrace,
		processMethods: state.processMethodsNative,
		ownsProcessState: state.processMethodsNative !== undefined && state.processMethodsNative('ownsProcessState'),
		reallyExit: function reallyExit(code) { state.reallyExitNative(code); },
		kill: function kill(pid, sig) { return state.signalNative('kill', pid, sig); },
		cwd: function cwd() { return state.cwdNative(); },
		chdir: function chdir(directory) { return state.chdirNative(directory); },
		umask: function umask(mask) { return state.umaskNative(mask); },
		// The WHATWG URL constructor at startup, for nodebinding/url.js, and
		// the Go native of the url and encoding_binding bindings,
		// nodeURL(op, ...) (goNodeURL in url_node.go).
		webURL: state.webGlobals.URL,
		webCrypto: state.webGlobals.crypto,
		nodeURL: state.nodeURL,
		// The platform's constants and libuv's errors (nodeConstants in
		// inspect_shims.js), for binding:uv.
		nodeConstants: state.nodeConstants,
		queueTask: state.queueTask,
		// queueClose(fn) queues the callback of a handle closed for the
		// event loop's close phase, where libuv runs uv_close's callbacks.
		queueClose: state.queueClose,
		// queueCloseSteps(stepsFunction) queues steps for the close phase that
		// pause after each callback (uv__stream_destroy's, then uv_close's).
		queueCloseSteps: state.queueCloseSteps,
		// queueSteps(stepsFunction) queues a task of the poll phase whose steps
		// pause after each callback, as libuv runs several callbacks for one
		// event of a handle.
		queueSteps: state.queueSteps,
		// The marks of markAsUntransferable(), which the runtime's structured
		// serialization keeps and checks: mark(object) and isMarked(object).
		transferMarks: state.transferMarks,
		// The runtime's uncaught-exception path, captured before user code runs.
		reportException: state.reportException,
		// The engine's longest string, in code units: JavaScriptCore's
		// String::MaxLength, or what the backend's natives report.
		stringMaxLength: function() {
			var natives = ramuneBinding.nodeNatives();
			return natives !== undefined ? natives.kStringMaxLength : 2147483647;
		},
	};

	// The bindings implemented as modules of nodebinding/.
	var bindingModules = {
		__proto__: null,
		buffer: 'binding:buffer',
		string_decoder: 'binding:string_decoder',
		icu: 'binding:icu',
		zlib: 'binding:zlib',
		cares_wrap: 'binding:cares_wrap',
		crypto: 'binding:crypto',
		uv: 'binding:uv',
		fs: 'binding:fs',
		fs_dir: 'binding:fs_dir',
		fs_event_wrap: 'binding:fs_event_wrap',
		signal_wrap: 'binding:signal_wrap',
		locks: 'binding:locks',
		diagnostics_channel: 'binding:diagnostics_channel',
		url: 'binding:url',
		encoding_binding: 'binding:encoding_binding',
		os: 'binding:os',
		credentials: 'binding:credentials',
		process_methods: 'binding:process_methods',
		dotenv: 'binding:dotenv',
		stream_wrap: 'binding:stream_wrap',
		tcp_wrap: 'binding:tcp_wrap',
		pipe_wrap: 'binding:pipe_wrap',
		block_list: 'binding:block_list',
		http_parser: 'binding:http_parser',
	};
	function internalBinding(name) {
		if (bindingModules[name] !== undefined) return requireInternal(bindingModules[name]);
		if (name === 'util') return utilBinding;
		if (name === 'types') return types;
		if (name === 'constants') return getConstantsBinding();
		if (name === 'config') return configBinding;
		if (name === 'ramune') return ramuneBinding;
		if (name === 'errors') return errorsBinding;
		if (name === 'symbols') return asyncHooksSymbols;
		if (name === 'messaging') return messagingBinding;
		if (name === 'trace_events') return traceEventsBinding;
		if (name === 'async_context_frame') return asyncContextFrameBinding;
		if (name === 'url_pattern') return urlPatternBinding;
		if (name === 'contextify') return contextifyBinding;
		if (name === 'timers') return timersBinding;
		throw new ErrorCtor('Unknown internal binding: ' + name);
	}

	function encodeFilePath(path) {
		var encoded = encodeURIFunction(path);
		encoded = encoded.replace(/%/g, '%25').replace(/\?/g, '%3F').replace(/#/g, '%23').replace(/\n/g, '%0A').replace(/\r/g, '%0D').replace(/\t/g, '%09');
		return encoded;
	}
	// The parts of the shim of the internal module id that the runtime
	// implements, which it provides under that id (provideNodeModule in
	// nodecompat.go), or undefined.
	var runtimeParts = { __proto__: null };
	function runtimePart(id) {
		if (runtimeParts[id] === undefined) {
			var load = state.publicModules[id];
			if (load === undefined) return undefined;
			runtimeParts[id] = load();
		}
		return runtimeParts[id];
	}
	// Node's internal/url. URL and URLSearchParams are the web platform's
	// constructors as they were at startup; the domain and path conversions
	// are lib/internal/url.js's functions in the runtime (nodecompat.go),
	// which its module loader uses too.
	function internalURLPart(name, args) {
		var parts = runtimePart('internal/url');
		if (parts === undefined || typeof parts[name] !== 'function') {
			throw new ErrorCtor('internal/url.' + name + ' needs the runtime\'s internal/url');
		}
		return reflectApply(parts[name], parts, args);
	}
	var internalURL = {
		__proto__: null,
		get URL() { return web.URL; },
		get URLSearchParams() { return web.URLSearchParams; },
		get URLPattern() { return web.URLPattern; },
		URLParse: function URLParse(input, base) { return web.URL.parse(input, base); },
		// Node's isURL: whether self is a URL object (and not a legacy
		// url.parse() result, which has auth and path).
		isURL: function isURL(self) {
			return Boolean(self?.href && self.protocol && self.auth === undefined && self.path === undefined);
		},
		domainToASCII: function domainToASCII(domain) { return internalURLPart('domainToASCII', arguments); },
		domainToUnicode: function domainToUnicode(domain) { return internalURLPart('domainToUnicode', arguments); },
		urlToHttpOptions: function urlToHttpOptions(url) { return internalURLPart('urlToHttpOptions', arguments); },
		pathToFileURL: function pathToFileURL(path, options) { return internalURLPart('pathToFileURL', arguments); },
		fileURLToPath: function fileURLToPath(path, options) { return internalURLPart('fileURLToPath', arguments); },
		fileURLToPathBuffer: function fileURLToPathBuffer(path, options) { return internalURLPart('fileURLToPathBuffer', arguments); },
		// lib/internal/url.js's protocol tables, which lib/url.js reads.
		unsafeProtocol: new P.SafeSet(['javascript', 'javascript:']),
		hostlessProtocol: new P.SafeSet(['javascript', 'javascript:']),
		slashedProtocol: new P.SafeSet([
			'http', 'http:', 'https', 'https:', 'ftp', 'ftp:', 'gopher', 'gopher:',
			'file', 'file:', 'ws', 'ws:', 'wss', 'wss:',
		]),
		isURLInstance: function isURLInstance(value) {
			return typeof web.URL === 'function' && value instanceof web.URL;
		},
		// Node's toPathIfFileURL: the path of a file URL, or the value.
		toPathIfFileURL: function toPathIfFileURL(fileURLOrPath) {
			if (!internalURL.isURL(fileURLOrPath)) return fileURLOrPath;
			return internalURL.fileURLToPath(fileURLOrPath);
		},
	};
	// internalBinding('url_pattern') is the web platform's constructor.
	var urlPatternBinding = {
		__proto__: null,
		get URLPattern() { return web.URLPattern; },
	};
	// internalBinding('contextify'), which get_format destructures:
	// containsModuleSyntax, which it calls only for the source of a module,
	// is not there, as Ramune's module resolution never gives it a source.
	var contextifyBinding = { __proto__: null };

	// The module formats and conditions of Node's module resolution.
	// Ramune cannot load addons, so its conditions are Node's with
	// --no-addons, without node-addons; require(esm) is on, as by default
	// (module-sync). Node keeps the CommonJS ones (getCjsConditions) in
	// internal/modules/helpers, which the runtime provides (nodecompat.go),
	// and which takes them from here.
	var defaultConditions = P.ObjectFreeze(['node', 'import', 'module-sync']);
	var defaultConditionsSet;
	var cjsConditionsArray = P.ObjectFreeze(['require', 'node', 'module-sync']);
	var cjsConditions;
	var esmUtilsModule = {
		__proto__: null,
		getDefaultConditions: function getDefaultConditions() { return defaultConditions; },
		// Node's getConditionsSet (lib/internal/modules/esm/utils.js).
		getConditionsSet: function getConditionsSet(conditions) {
			if (conditions !== undefined && conditions !== defaultConditions) {
				if (!P.ArrayIsArray(conditions)) {
					var ERR_INVALID_ARG_VALUE = requireInternal('internal/errors').codes.ERR_INVALID_ARG_VALUE;
					throw new ERR_INVALID_ARG_VALUE('conditions', conditions, 'expected an array');
				}
				return new P.SafeSet(conditions);
			}
			if (defaultConditionsSet === undefined) defaultConditionsSet = new P.SafeSet(defaultConditions);
			return defaultConditionsSet;
		},
		getCjsConditions: function getCjsConditions() {
			if (cjsConditions === undefined) cjsConditions = new P.SafeSet(cjsConditionsArray);
			return cjsConditions;
		},
		getCjsConditionsArray: function getCjsConditionsArray() { return cjsConditionsArray; },
	};
	// Ramune has no package maps (--experimental-package-map).
	var packageMapModule = {
		__proto__: null,
		hasPackageMap: function hasPackageMap() { return false; },
		packageMapResolve: function packageMapResolve() { return undefined; },
	};
	var realmModule = {
		__proto__: null,
		// The ids of the modules Node builds in, of those the runtime has.
		BuiltinModule: {
			__proto__: null,
			exists: function exists(id) {
				return id === 'util' || (embedded[id] === true && P.StringPrototypeStartsWith(id, 'binding:') === false);
			},
			// Whether require takes the builtin module id without the node:
			// scheme, as the runtime knows its builtin modules
			// (nodecompat.go).
			canBeRequiredWithoutScheme: function canBeRequiredWithoutScheme(id) {
				var parts = runtimePart('internal/bootstrap/realm');
				return parts !== undefined && parts.canBeRequiredWithoutScheme(id);
			},
		},
	};
	// The values Node's options take when no flag sets them, for the options
	// the modules read. Ramune has no async context frames (its
	// AsyncLocalStorage does not use them) and no --experimental-stream-iter.
	var optionDefaults = {
		__proto__: null,
		'--async-context-frame': false,
		'--diagnostic-dir': '',
		'--enable-source-maps': false,
		'--eval': '',
		'--experimental-addon-modules': true,
		'--experimental-detect-module': true,
		'--experimental-import-text': false,
		'--input-type': '',
		'--insecure-http-parser': false,
		'--max-http-header-size': 16384,
		'--preserve-symlinks': false,
		'--preserve-symlinks-main': false,
		'--strip-types': true,
		'--experimental-print-required-tla': false,
		'--experimental-stream-iter': false,
		'--network-family-autoselection': true,
		'--network-family-autoselection-attempt-timeout': 500,
		'--no-deprecation': false,
		'--force-fips': false,
		'--pending-deprecation': false,
		'--secure-heap': 0,
		'--secure-heap-min': 2,
		'--tls-cipher-list': "TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256:TLS_AES_128_GCM_SHA256:ECDHE-RSA-AES128-GCM-SHA256:ECDHE-ECDSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384:ECDHE-ECDSA-AES256-GCM-SHA384:DHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES128-SHA256:DHE-RSA-AES128-SHA256:ECDHE-RSA-AES256-SHA384:DHE-RSA-AES256-SHA384:ECDHE-RSA-AES256-SHA256:DHE-RSA-AES256-SHA256:HIGH:!aNULL:!eNULL:!EXPORT:!DES:!RC4:!MD5:!PSK:!SRP:!CAMELLIA",
		'--redirect-warnings': '',
		'--use-env-proxy': false,
		'--zero-fill-buffers': false,
	};
	var optionsModule = {
		__proto__: null,
		getOptionValue: function getOptionValue(name) {
			if (name === '--disable-warning') return [];
			return optionDefaults[name];
		},
	};
	var startupSnapshotModule = {
		__proto__: null,
		namespace: { __proto__: null, isBuildingSnapshot: function isBuildingSnapshot() { return false; }, addDeserializeCallback: function addDeserializeCallback() {}, addSerializeCallback: function addSerializeCallback() {} },
	};
	// Blob and File are the web platform's implementations, captured before
	// user code ran, in place of Node's internal/blob and internal/file.
	var blobModule = {
		__proto__: null,
		Blob: state.webBlob,
		resolveObjectURL: state.webResolveObjectURL,
		isBlob: function isBlob(object) { return state.isBlob !== undefined && state.isBlob(object); },
		// fs.openAsBlob's Blob of a file. Node's stats the file and reads
		// it when the Blob is read, failing with NotReadableError if it
		// changed since; the web platform's Blob holds its bytes, so this
		// one is the file's contents when it is made, after the same stat.
		createBlobFromFilePath: function createBlobFromFilePath(path, options) {
			var fs = requireInternal('fs');
			fs.statSync(path);
			var type = options === undefined || options === null ? undefined : options.type;
			return state.createBlob(fs.readFileSync(path), type === undefined ? '' : type);
		},
	};
	var fileModule = { __proto__: null, File: state.webFile };
	// Node's permission model, which Ramune does not have: its own
	// permissions are checked where node_file.cc checks the model's
	// (nodebinding/fs_req.js), so Node's modules see the model disabled.
	var permissionModule = P.ObjectFreeze({
		__proto__: null,
		isEnabled: function isEnabled() { return false; },
		isAuditMode: function isAuditMode() { return false; },
		has: function has(scope, reference) {
			requireInternal('internal/validators').validateString(scope, 'scope');
			return true;
		},
		drop: function drop(scope, reference) {
			requireInternal('internal/validators').validateString(scope, 'scope');
		},
		availableFlags: function availableFlags() {
			return ['--allow-fs-read', '--allow-fs-write', '--allow-fs-vfs', '--allow-addons', '--allow-child-process',
				'--allow-net', '--allow-inspector', '--allow-wasi', '--allow-worker', '--allow-openssl-store'];
		},
	});
	// Node's internal/watchdog. Its SigintWatchdog (util.setTraceSigInt)
	// prints the stack of the JavaScript a SIGINT interrupts, which Ramune
	// cannot read while the JavaScript runs.
	class SigintWatchdog {
		start() {
			var ERR_FEATURE_UNAVAILABLE_ON_PLATFORM = requireInternal('internal/errors').codes.ERR_FEATURE_UNAVAILABLE_ON_PLATFORM;
			throw new ERR_FEATURE_UNAVAILABLE_ON_PLATFORM('util.setTraceSigInt');
		}
		stop() {}
	}
	var watchdogModule = { __proto__: null, SigintWatchdog: SigintWatchdog };
	// Node's internal/source_map/source_map_cache, of a runtime without
	// source maps (--enable-source-maps, module.findSourceMap).
	var sourceMapCacheModule = {
		__proto__: null,
		getSourceMapsSupport: function getSourceMapsSupport() {
			return { __proto__: null, enabled: false, nodeModules: false, generatedCode: false };
		},
		findSourceMap: function findSourceMap() { return undefined; },
		getSourceLine: function getSourceLine() { return undefined; },
	};
	// What util.types and Node's comparisons (util.isDeepStrictEqual,
	// assert) read of internal/crypto/keys: the brand check and the slots of
	// a CryptoKey (webcrypto.go), whose key handles are equal when their
	// material is (the raw bytes of a secret key, the PKCS #8 or
	// SubjectPublicKeyInfo encoding of an asymmetric one). The runtime has no
	// KeyObject.
	var cryptoKeyUsages = ['encrypt', 'decrypt', 'sign', 'verify', 'deriveKey', 'deriveBits', 'wrapKey', 'unwrapKey',
		'encapsulateKey', 'encapsulateBits', 'decapsulateKey', 'decapsulateBits'];
	function cryptoKeySlots(key) { return state.cryptoKeySlots(key); }
	var cryptoKeysModule = {
		__proto__: null,
		isCryptoKey: function isCryptoKey(value) {
			return typeof state.cryptoKeySlots === 'function' && state.cryptoKeySlots(value) !== undefined;
		},
		isKeyObject: function isKeyObject() { return false; },
		getCryptoKeyHandle: function getCryptoKeyHandle(key) {
			var material = cryptoKeySlots(key).material;
			return { __proto__: null, equals: function equals(other) { return other !== undefined && other.material === material; }, material: material };
		},
		getCryptoKeyType: function getCryptoKeyType(key) { return cryptoKeySlots(key).type; },
		getCryptoKeyExtractable: function getCryptoKeyExtractable(key) { return cryptoKeySlots(key).extractable; },
		getCryptoKeyAlgorithm: function getCryptoKeyAlgorithm(key) { return key.algorithm; },
		getCryptoKeyUsagesMask: function getCryptoKeyUsagesMask(key) {
			var usages = cryptoKeySlots(key).usages;
			var mask = 0;
			for (var i = 0; i < usages.length; i++) mask |= 1 << P.ArrayPrototypeIndexOf(cryptoKeyUsages, usages[i]);
			return mask;
		},
		getCryptoKeySecondaryHandle: function getCryptoKeySecondaryHandle() { return undefined; },
		getCryptoKeySeedData: function getCryptoKeySeedData() { return undefined; },
	};

	// Node's internal/worker/js_transferable. Ramune's structured
	// serialization (webmessaging.go) does not take Node's transfer
	// protocol, so marking an object transferable does nothing.
	var jsTransferableModule = {
		__proto__: null,
		markTransferMode: function markTransferMode(obj, cloneable, transferable) {},
		kClone: P.Symbol('messaging_clone_symbol'),
		kDeserialize: P.Symbol('messaging_deserialize_symbol'),
		kTransfer: P.Symbol('messaging_transfer_symbol'),
		kTransferList: P.Symbol('messaging_transfer_list_symbol'),
	};

	// The web platform's classes and functions as they were at startup, in
	// place of Node's own implementations of them.
	var web = state.webGlobals;
	// Node's internal/abort_controller over the web platform's
	// AbortController and AbortSignal, with Node's transferableAbortSignal,
	// transferableAbortController and aborted. Ramune's EventTarget holds
	// its listeners strongly and has no listener that resists
	// stopImmediatePropagation, so the listener of aborted is neither weak
	// (kWeakHandler) nor resistant (kResistStopPropagation).
	function isAbortSignal(value) {
		return typeof state.isAbortSignal === 'function' && state.isAbortSignal(value) === true;
	}
	var abortControllerModule = {
		__proto__: null,
		AbortController: web.AbortController,
		AbortSignal: web.AbortSignal,
		transferableAbortSignal: function transferableAbortSignal(signal) {
			if (!isAbortSignal(signal)) {
				var ERR_INVALID_ARG_TYPE = requireInternal('internal/errors').codes.ERR_INVALID_ARG_TYPE;
				throw new ERR_INVALID_ARG_TYPE('signal', 'AbortSignal', signal);
			}
			jsTransferableModule.markTransferMode(signal, false, true);
			return signal;
		},
		transferableAbortController: function transferableAbortController() {
			var controller = new web.AbortController();
			jsTransferableModule.markTransferMode(controller.signal, false, true);
			return controller;
		},
		aborted: async function aborted(signal, resource) {
			// converters.AbortSignal (internal/webidl.js).
			if (!isAbortSignal(signal)) {
				var error = new typeErrorConstructor('signal is not of type AbortSignal.');
				P.ObjectDefineProperty(error, 'code', { __proto__: null, value: 'ERR_INVALID_ARG_TYPE', writable: true, enumerable: true, configurable: true });
				throw error;
			}
			var validators = requireInternal('internal/validators');
			validators.validateObject(resource, 'resource', validators.kValidateObjectAllowObjects);
			if (signal.aborted) return P.PromiseResolve();
			var abortPromise = P.PromiseWithResolvers();
			signal.addEventListener('abort', abortPromise.resolve, { __proto__: null, once: true });
			return abortPromise.promise;
		},
	};
	var encodingModule = { __proto__: null, TextEncoder: web.TextEncoder, TextDecoder: web.TextDecoder };
	var taskQueuesModule = { __proto__: null, queueMicrotask: web.queueMicrotask };
	// Ramune installs no async hooks. owner_symbol is the symbol of
	// internalBinding('symbols') that names the object a handle belongs to.
	var asyncIDCounter = 0;
	var asyncHooksSymbols = {
		__proto__: null,
		owner_symbol: P.Symbol('owner_symbol'),
		async_id_symbol: P.Symbol('async_id_symbol'),
		trigger_async_id_symbol: P.Symbol('trigger_async_id_symbol'),
		resource_symbol: P.Symbol('resource_symbol'),
		// HandleWrap's property of a close callback (handle_wrap.cc).
		handle_onclose: P.Symbol('handle_onclose'),
	};
	var internalAsyncHooksModule = {
		__proto__: null,
		enabledHooksExist: function enabledHooksExist() { return false; },
		initHooksExist: function initHooksExist() { return false; },
		newAsyncId: function newAsyncId() { return ++asyncIDCounter; },
		getDefaultTriggerAsyncId: function getDefaultTriggerAsyncId() { return 0; },
		emitInit: function emitInit() {},
		emitBefore: function emitBefore() {},
		emitAfter: function emitAfter() {},
		emitDestroy: function emitDestroy() {},
		// Without async ids, a scope of a default trigger id is the call.
		defaultTriggerAsyncIdScope: function defaultTriggerAsyncIdScope(triggerAsyncId, block) {
			var args = [];
			for (var i = 2; i < arguments.length; i++) args[args.length] = arguments[i];
			return reflectApply(block, null, args);
		},
		// The async id object keeps under async_id_symbol, which it gets the
		// first time.
		getOrSetAsyncId: function getOrSetAsyncId(object) {
			if (P.ObjectPrototypeHasOwnProperty(object, asyncHooksSymbols.async_id_symbol)) {
				return object[asyncHooksSymbols.async_id_symbol];
			}
			return object[asyncHooksSymbols.async_id_symbol] = ++asyncIDCounter;
		},
		symbols: asyncHooksSymbols,
	};
	var streamWebModule = {
		__proto__: null,
		ReadableStream: web.ReadableStream,
		ReadableStreamDefaultReader: web.ReadableStreamDefaultReader,
		ReadableStreamBYOBReader: web.ReadableStreamBYOBReader,
		ReadableStreamBYOBRequest: web.ReadableStreamBYOBRequest,
		ReadableByteStreamController: web.ReadableByteStreamController,
		ReadableStreamDefaultController: web.ReadableStreamDefaultController,
		TransformStream: web.TransformStream,
		TransformStreamDefaultController: web.TransformStreamDefaultController,
		WritableStream: web.WritableStream,
		WritableStreamDefaultWriter: web.WritableStreamDefaultWriter,
		WritableStreamDefaultController: web.WritableStreamDefaultController,
		ByteLengthQueuingStrategy: web.ByteLengthQueuingStrategy,
		CountQueuingStrategy: web.CountQueuingStrategy,
		TextEncoderStream: web.TextEncoderStream,
		TextDecoderStream: web.TextDecoderStream,
		CompressionStream: web.CompressionStream,
		DecompressionStream: web.DecompressionStream,
	};

	// internal/event_target over the web platform's EventTarget. Node's
	// modules use its brand check, the options flags kWeakHandler and
	// kResistStopPropagation (which Ramune's EventTarget does not honor: a
	// listener is held strongly, and stopImmediatePropagation() skips it),
	// and, to list an EventTarget's listeners in getEventListeners() and
	// listenerCount(), the kEvents view: a map from type to Node's list of
	// listener records ({ size, next } heads, { listener, next } records).
	function eventTargetModule() {
		var targetStates = state.eventTargetStates;
		var kEvents = P.Symbol('kEvents');
		var eventTargetPrototype = web.EventTarget !== undefined ? web.EventTarget.prototype : undefined;
		function isEventTarget(object) {
			return targetStates !== undefined && object !== null && (typeof object === 'object' || typeof object === 'function') && P.WeakMapPrototypeHas(targetStates, object);
		}
		// Node's EventTarget lists an event handler attribute (onabort) as
		// the function makeEventHandler wraps it in, whose handler property
		// is the attribute's value.
		function eventHandlerWrapper(entry) {
			var wrapper = entry.nodeEventHandler;
			if (wrapper === undefined) {
				wrapper = function eventHandler() {
					if (typeof wrapper.handler !== 'function') return;
					return P.ReflectApply(wrapper.handler, this, arguments);
				};
				entry.nodeEventHandler = wrapper;
			}
			wrapper.handler = entry.callback;
			return wrapper;
		}
		function listenerList(entries) {
			var head = { __proto__: null, size: 0, next: undefined };
			var tail = head;
			for (var i = 0; i < entries.length; i++) {
				var entry = entries[i];
				if (entry.removed) continue;
				var listener = entry.eventHandler ? eventHandlerWrapper(entry) : entry.callback;
				tail = tail.next = { __proto__: null, listener: listener, next: undefined };
				head.size++;
			}
			return head.size === 0 ? undefined : head;
		}
		if (eventTargetPrototype !== undefined && targetStates !== undefined) {
			P.ObjectDefineProperty(eventTargetPrototype, kEvents, {
				__proto__: null,
				configurable: true,
				enumerable: false,
				get: function() {
					var targetState = isEventTarget(this) ? P.WeakMapPrototypeGet(targetStates, this) : undefined;
					if (targetState === undefined) return undefined;
					return {
						__proto__: null,
						get: function get(type) {
							var entries = P.MapPrototypeGet(targetState.listeners, type);
							return entries === undefined ? undefined : listenerList(entries);
						},
					};
				},
			});
		}
		return {
			__proto__: null,
			isEventTarget: isEventTarget,
			kEvents: kEvents,
			kWeakHandler: P.Symbol('kWeak'),
			kResistStopPropagation: P.Symbol('kResistStopPropagation'),
			Event: web.Event,
			EventTarget: web.EventTarget,
			kTarget: P.Symbol('kTarget'),
			kIsBeingDispatched: P.Symbol('kIsBeingDispatched'),
			kTrustEvent: P.Symbol('kTrustEvent'),
		};
	}

	var traceEventsBinding = {
		__proto__: null,
		getCategoryEnabledBuffer: function getCategoryEnabledBuffer() { return undefined; },
		isTraceCategoryEnabled: function isTraceCategoryEnabled() { return false; },
		trace: function trace() {},
		usePerfetto: false,
	};
	// Read only when --async-context-frame is on, which it is not.
	var asyncContextFrameBinding = {
		__proto__: null,
		getContinuationPreservedEmbedderData: function getContinuationPreservedEmbedderData() { return undefined; },
		setContinuationPreservedEmbedderData: function setContinuationPreservedEmbedderData() {},
	};

	var clusterShimModule = {
		__proto__: null,
		isPrimary: true,
		isMaster: true,
		isWorker: false,
		workers: {},
		settings: {},
		SCHED_NONE: 1,
		SCHED_RR: 2,
		schedulingPolicy: 2,
		setupPrimary: function setupPrimary() {},
	};

	function internalTimersModule() {
		var kTimeout = P.Symbol('timeout');
		function getTimerDuration(msecs, name) {
			requireInternal('internal/validators').validateNumber(msecs, name);
			if (msecs < 0 || !P.NumberIsFinite(msecs)) {
				throw new (requireInternal('internal/errors').codes.ERR_OUT_OF_RANGE)(name, 'a non-negative finite number', msecs);
			}
			// Ensure that msecs fits into signed int32
			if (msecs > 2147483647) {
				state.process.emitWarning(msecs + ' does not fit into a 32-bit signed integer.' +
					'\nTimer duration was truncated to 2147483647.', 'TimeoutOverflowWarning');
				return 2147483647;
			}
			return msecs;
		}
		function makeUnrefTimeout(callback, after, arg) {
			var setTimeoutPublic = requireInternal('timers').setTimeout;
			var timer = setTimeoutPublic(callback, after, arg);
			if (timer !== null && (typeof timer === 'object' || typeof timer === 'function') && typeof timer.unref === 'function') timer.unref();
			return timer;
		}
		function reuseOrCreateUnrefTimeout(timer, callback, after, arg) {
			// The runtime's Timeout objects cannot yet be re-enrolled after
			// they fire; allocate the object Node's reuse path avoids.
			return makeUnrefTimeout(callback, after, arg);
		}
		return {
			__proto__: null,
			TIMEOUT_MAX: 2147483647,
			kTimeout: kTimeout,
			getTimerDuration: getTimerDuration,
			reuseOrCreateUnrefTimeout: reuseOrCreateUnrefTimeout,
			setUnrefTimeout: function setUnrefTimeout(callback, after) { return makeUnrefTimeout(callback, after); },
		};
	}

	var embedded = {
		__proto__: null,
		'buffer': true,
		'crypto': true,
		'string_decoder': true,
		'internal/buffer': true,
		'internal/errors': true,
		'internal/validators': true,
		'internal/util': true,
		'internal/webidl': true,
		'internal/navigator': true,
		'internal/locks': true,
		'internal/util/types': true,
		'internal/util/inspect': true,
		'internal/util/colors': true,
		'internal/assert': true,
		'internal/process/warning': true,
		'internal/process/signal': true,
		'internal/constants': true,
		'internal/fixed_queue': true,
		'internal/trace_events': true,
		'internal/async_context_frame': true,
		'internal/util/debuglog': true,
		'internal/cli_table': true,
		'internal/console/constructor': true,
		'internal/modules/esm/resolve': true,
		'internal/modules/esm/get_format': true,
		'events': true,
		'internal/events/abort_listener': true,
		'internal/events/symbols': true,
		'stream': true,
		'stream/promises': true,
		'stream/consumers': true,
		'internal/streams/add-abort-signal': true,
		'internal/streams/compose': true,
		'internal/streams/destroy': true,
		'internal/streams/duplex': true,
		'internal/streams/duplexify': true,
		'internal/streams/duplexpair': true,
		'internal/streams/end-of-stream': true,
		'internal/streams/from': true,
		'internal/streams/lazy_transform': true,
		'internal/streams/legacy': true,
		'internal/streams/operators': true,
		'internal/streams/passthrough': true,
		'internal/streams/pipeline': true,
		'internal/streams/readable': true,
		'internal/streams/state': true,
		'internal/streams/transform': true,
		'internal/streams/utils': true,
		'internal/streams/writable': true,
		'util/types': true,
		'readline': true,
		'readline/promises': true,
		'internal/readline/callbacks': true,
		'internal/readline/emitKeypressEvents': true,
		'internal/readline/interface': true,
		'internal/readline/promises': true,
		'internal/readline/utils': true,
		'internal/repl/history': true,
		'zlib': true,
		'dns': true,
		'dns/promises': true,
		'internal/dns/utils': true,
		'internal/dns/callback_resolver': true,
		'internal/dns/promises': true,
		'binding:cares_wrap': true,
		'binding:string_bytes': true,
		'binding:buffer': true,
		'binding:string_decoder': true,
		'binding:icu': true,
		'binding:zlib': true,
		'binding:crypto': true,
		'binding:uv': true,
		'binding:fs': true,
		'binding:fs_req': true,
		'binding:fs_dir': true,
		'binding:fs_event_wrap': true,
		'binding:signal_wrap': true,
		'binding:locks': true,
		'binding:diagnostics_channel': true,
		'binding:url': true,
		'binding:encoding_binding': true,
		'binding:os': true,
		'binding:credentials': true,
		'binding:process_methods': true,
		'binding:dotenv': true,
		'binding:stream_base': true,
		'binding:stream_wrap': true,
		'binding:tcp_wrap': true,
		'binding:pipe_wrap': true,
		'binding:block_list': true,
		'binding:http_parser': true,
		'http': true,
		'_http_agent': true,
		'_http_client': true,
		'_http_common': true,
		'_http_incoming': true,
		'_http_outgoing': true,
		'_http_server': true,
		'internal/http': true,
		'internal/http/agent': true,
		'internal/http/client': true,
		'internal/http/common': true,
		'internal/http/incoming': true,
		'internal/http/outgoing': true,
		'internal/http/server': true,
		'internal/freelist': true,
		'net': true,
		'internal/net': true,
		'internal/stream_base_commons': true,
		'internal/blocklist': true,
		'internal/socketaddress': true,
		'os': true,
		'internal/process/per_thread': true,
		'internal/process/worker_thread_only': true,
		'internal/bootstrap/switches/does_own_process_state': true,
		'internal/bootstrap/switches/does_not_own_process_state': true,
		'internal/process/finalization': true,
		'diagnostics_channel': true,
		'punycode': true,
		'fs': true,
		'fs/promises': true,
		'path': true,
		'path/posix': true,
		'path/win32': true,
		'internal/fs/utils': true,
		'internal/fs/promises': true,
		'internal/fs/streams': true,
		'internal/fs/dir': true,
		'internal/fs/read/context': true,
		'internal/fs/rimraf': true,
		'internal/fs/cp/cp': true,
		'internal/fs/cp/cp-sync': true,
		'internal/fs/glob': true,
		'internal/fs/watchers': true,
		'internal/fs/recursive_watch': true,
		'internal/fs/sync_write_stream': true,
		'internal/deps/minimatch/index': true,
		'internal/streams/fast-utf8-stream': true,
		'util': true,
		'internal/util/comparisons': true,
		'internal/util/parse_args/parse_args': true,
		'internal/util/parse_args/utils': true,
		'internal/mime': true,
		'internal/data_url': true,
		'internal/util/diff': true,
		'internal/assert/myers_diff': true,
		'internal/util/debounce': true,
		'internal/util/throttle': true,
		'internal/util/trace_sigint': true,
		'internal/tty': true,
		'querystring': true,
		'internal/querystring': true,
		'url': true,
		'binding:dotenv': true,
		'assert': true,
		'assert/strict': true,
		'internal/assert/assertion_error': true,
		'internal/assert/utils': true,
		'internal/errors/error_source': true,
		'internal/deps/acorn/acorn/dist/acorn': true,
		'internal/crypto/argon2': true,
		'internal/crypto/certificate': true,
		'internal/crypto/cipher': true,
		'internal/crypto/diffiehellman': true,
		'internal/crypto/hash': true,
		'internal/crypto/hashnames': true,
		'internal/crypto/hkdf': true,
		'internal/crypto/kem': true,
		'internal/crypto/keygen': true,
		'internal/crypto/keys': true,
		'internal/crypto/pbkdf2': true,
		'internal/crypto/provider_mac': true,
		'internal/crypto/random': true,
		'internal/crypto/scrypt': true,
		'internal/crypto/sig': true,
		'internal/crypto/util': true,
		'internal/crypto/x509': true,
	};
	var shims = {
		__proto__: null,
		'internal/bootstrap/realm': realmModule,
		'internal/url': internalURL,
		'internal/options': optionsModule,
		'internal/v8/startup_snapshot': startupSnapshotModule,
		'internal/blob': blobModule,
		'internal/file': fileModule,
		// The global console as it was before user code ran, the object
		// Node's internal/console/global exports.
		'internal/console/global': state.console,
		'internal/abort_controller': abortControllerModule,
		'internal/encoding': encodingModule,
		'internal/process/task_queues': taskQueuesModule,
		'internal/async_hooks': internalAsyncHooksModule,
		'stream/web': streamWebModule,
		'internal/process/permission': permissionModule,
		'cluster': clusterShimModule,
		'internal/worker/js_transferable': jsTransferableModule,
		'internal/webstreams/readablestream': {
			__proto__: null,
			ReadableStream: web.ReadableStream,
			readableStreamCancel: function readableStreamCancel(stream, reason) {
				return state.readableStreamCancel(stream, reason);
			},
		},
		'internal/modules/esm/utils': esmUtilsModule,
		'internal/modules/package_map': packageMapModule,
		'internal/timers': internalTimersModule(),
		'internal/watchdog': watchdogModule,
		'internal/source_map/source_map_cache': sourceMapCacheModule,
	};
	// The parts of undici that lib/http.js reads: the WebSocket client and
	// its events, which are the runtime's (websocketclient.go). Ramune's
	// fetch has no dispatchers, so http.setGlobalProxyFromEnv with a proxy
	// throws.
	shims['internal/deps/undici/undici'] = {
		__proto__: null,
		WebSocket: web.WebSocket,
		CloseEvent: web.CloseEvent,
		MessageEvent: web.MessageEvent,
	};
	shims['internal/perf/observe'] = {
		__proto__: null,
		hasObserver: function hasObserver() { return false; },
		startPerf: function startPerf() {},
		stopPerf: function stopPerf() {},
	};
	function isIPv4String(s) {
		if (typeof s !== 'string') return false;
		var p = s.split('.');
		if (p.length !== 4) return false;
		for (var i = 0; i < 4; i++) {
			if (!/^(0|[1-9]\d{0,2})$/.test(p[i]) || +p[i] > 255) return false;
		}
		return true;
	}
	function isIPv6String(s) {
		if (typeof s !== 'string' || s.length === 0 || s.length > 45) return false;
		if (!/^[0-9A-Fa-f:.]+$/.test(s)) return false;
		if ((s.match(/::/g) || []).length > 1 || s.indexOf(':::') >= 0) return false;
		var sides = s.split('::');
		if (sides.length > 2) return false;
		function half(x) {
			if (x === '') return [];
			var h = x.split(':');
			for (var i = 0; i < h.length; i++) {
				if (h[i].indexOf('.') >= 0) { if (i !== h.length - 1 || !isIPv4String(h[i])) return null; }
				else if (!/^[0-9A-Fa-f]{1,4}$/.test(h[i])) return null;
			}
			return h;
		}
		var a = half(sides[0]);
		if (a === null) return false;
		if (sides.length === 1) return a.length === 8 || (a.length === 7 && a[6].indexOf('.') >= 0);
		var b = half(sides[1]);
		if (b === null) return false;
		var n = a.length + b.length;
		if (b.length && b[b.length - 1].indexOf('.') >= 0) n++;
		return n < 8;
	}
	// The shims built when first required.
	var shimFactories = {
		__proto__: null,
		'internal/event_target': eventTargetModule,
		'internal/ramune/process_methods_binding': function() { return internalBinding('process_methods'); },
		'internal/ramune/credentials_binding': function() { return internalBinding('credentials'); },
		'internal/worker': function() {
			const load = state.publicModules['internal/worker'];
			if (load !== undefined) return load();
			const owns = state.processMethodsNative !== undefined && state.processMethodsNative('ownsProcessState');
			return { __proto__: null, isMainThread: owns, ownsProcessState: owns, threadId: 0 };
		},
		'internal/bootstrap/switches/worker_thread_only': function() { return { ownsProcessState: state.processMethodsNative !== undefined && state.processMethodsNative('ownsProcessState') }; },
	};
	// Node's EventTarget keeps its maximum number of listeners per event
	// type in properties named by symbols of the events module, whose
	// getMaxListeners and setMaxListeners use them. Ramune's EventTarget
	// keeps the maximum in its state.
	function defineListenerLimitProperties(EventEmitter) {
		var targetStates = state.eventTargetStates;
		var eventTargetPrototype = web.EventTarget !== undefined ? web.EventTarget.prototype : undefined;
		if (eventTargetPrototype === undefined || targetStates === undefined) return;
		function define(key, field) {
			P.ObjectDefineProperty(eventTargetPrototype, key, {
				__proto__: null,
				configurable: true,
				enumerable: false,
				get: function() {
					var targetState = P.WeakMapPrototypeGet(targetStates, this);
					return targetState === undefined ? undefined : targetState[field];
				},
				set: function(value) {
					var targetState = P.WeakMapPrototypeGet(targetStates, this);
					if (targetState !== undefined) {
						targetState[field] = value;
						return;
					}
					P.ObjectDefineProperty(this, key, { __proto__: null, value: value, writable: true, enumerable: true, configurable: true });
				},
			});
		}
		define(EventEmitter.kMaxEventTargetListeners, 'maxListeners');
		define(EventEmitter.kMaxEventTargetListenersWarned, 'maxListenersWarned');
	}

	// What a module needs once it has loaded, as Node's bootstrap does it.
	var bootstrapSteps = {
		__proto__: null,
		'events': defineListenerLimitProperties,
		// Node calls initializeDebugEnv with NODE_DEBUG at startup; the env
		// of the runtime's process reads the process's environment.
		'internal/util/debuglog': function(exports) { exports.initializeDebugEnv(state.process.env.NODE_DEBUG); },
		// Node's pre-execution adds the extensions of its flags.
		'internal/modules/esm/get_format': function(exports) { exports.initializeExtensionFormatMap(); },
		// setupPrepareStackTrace of Node's bootstrap: Node's callback formats
		// stacks (a Node error's first line has its code). Node also makes
		// Error.prepareStackTrace its default there, which a lazy graph
		// cannot do before the module loads.
		'internal/errors': function(exports) { internalBinding('errors').setPrepareStackTraceCallback(exports.prepareStackTraceCallback); },
	};
	function runLoadHooks(id, exports) {
		var step = bootstrapSteps[id];
		if (step !== undefined) step(exports);
		var hooks = state.loadHooks[id];
		if (hooks === undefined) return;
		for (var i = 0; i < hooks.length; i++) hooks[i](exports);
	}
	function normalizeId(id) { return typeof id === 'string' && id.indexOf('node:') === 0 ? id.slice(5) : id; }
	function requireInternal(id) {
		id = normalizeId(id);
		var cached = P.ReflectGetOwnPropertyDescriptor(state.modules, id);
		if (cached !== undefined) return cached.value.exports;
		if (embedded[id] === true) {
			var moduleObject = { exports: {} };
			P.ObjectDefineProperty(state.modules, id, { __proto__: null, value: moduleObject, writable: true, enumerable: false, configurable: true });
			var wrapper = state.compileNodeModule(id);
			try {
				// Bootstrap switches are process setup code, so unlike the other
				// internal modules they receive the process object itself: their
				// assignments are how Node attaches process.chdir, process.umask
				// and the credential setters.
				var moduleProcess = id === 'internal/bootstrap/switches/does_own_process_state' ||
					id === 'internal/bootstrap/switches/does_not_own_process_state' ? state.realProcess : state.process;
				reflectApply(wrapper, moduleObject.exports, [moduleObject.exports, requireInternal, moduleObject, moduleProcess, internalBinding, primordials]);
				runLoadHooks(id, moduleObject.exports);
			} catch (e) {
				delete state.modules[id];
				throw e;
			}
			return moduleObject.exports;
		}
		var shim = shims[id];
		if (shim === undefined && shimFactories[id] !== undefined) shim = shimFactories[id]();
		if (shim === undefined && state.publicModules[id] !== undefined) shim = state.publicModules[id]();
		if (shim !== undefined) {
			P.ObjectDefineProperty(state.modules, id, { __proto__: null, value: { exports: shim }, writable: true, enumerable: false, configurable: true });
			return shim;
		}
		throw new ErrorCtor('Unknown internal module: ' + id);
	}

	moduleSupport = {
		__proto__: null,
		internalBinding: internalBinding,
		requireInternal: requireInternal,
	};
	return moduleSupport;
}

var builtPrimordials = buildPrimordials();
var support = buildModuleSupport();
state.primordials = builtPrimordials;
state.loader = {
	__proto__: null,
	requireInternal: support.requireInternal,
	internalBinding: support.internalBinding,
	primordials: builtPrimordials,
};
})();

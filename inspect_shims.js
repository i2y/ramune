// SPDX-License-Identifier: MIT
// Internal-module and primordials shims for Node.js's util.inspect port.
// Copyright Node.js contributors. All rights reserved.

(function () {
'use strict';

// Capture the intrinsics before any user code runs. Unlike Node's eager
// primordials object, only their own-property descriptors and the raw values
// below are captured at startup. The full primordials object is reconstructed
// from these snapshots the first time inspection is needed, so builtins that
// user code patches in between cannot affect inspection.
var globalObject = globalThis;
var consoleBackend = globalObject.__go_console_backend;
var inspectPromiseHook = globalObject.__go_inspect_promise;
var loadNodeInspectGo = globalObject.__go_load_node_inspect;
delete globalObject.__go_console_backend;
delete globalObject.__go_inspect_promise;
delete globalObject.__go_load_node_inspect;

var objectGetOwnPropertyDescriptors = Object.getOwnPropertyDescriptors;
var objectDefineProperty = Object.defineProperty;
var objectSetPrototypeOf = Object.setPrototypeOf;
var objectFreeze = Object.freeze;
var objectCreate = Object.create;
var objectGetOwnPropertyNames = Object.getOwnPropertyNames;
var reflectGetOwnPropertyDescriptor = Reflect.getOwnPropertyDescriptor;
var reflectOwnKeys = Reflect.ownKeys;
var reflectGetPrototypeOf = Reflect.getPrototypeOf;
var reflectApply = Reflect.apply;
var functionPrototype = Function.prototype;
var functionBind = functionPrototype.bind;
var functionCall = functionPrototype.call;
var functionApply = functionPrototype.apply;
var arrayConstructor = Array;
var errorConstructor = Error;
var typeErrorConstructor = TypeError;
var numberConstructor = Number;
var stringConstructor = String;
var setConstructor = Set;
var encodeURIFunction = encodeURI;
var symbolIterator = Symbol.iterator;
var symbolToStringTag = Symbol.toStringTag;
var symbolHasInstance = Symbol.hasInstance;
var symbolFor = Symbol.for;

// These two helper factories are the only bound functions built eagerly.
// They are themselves made with the captured bind/apply intrinsics, not by
// looking up Function.prototype methods again at load time.
var uncurryThis = reflectApply(functionBind, functionBind, [functionCall]);
var applyBind = reflectApply(functionBind, functionBind, [functionApply]);

function captureOwn(object) {
	if ((typeof object !== 'object' && typeof object !== 'function') || object === null) return undefined;
	return {
		object: object,
		descriptors: objectGetOwnPropertyDescriptors(object),
	};
}

// Node's inspect module builds its set of built-in constructor names from the
// global's own property names in Node's startup snapshot, before user code
// and before Node's own web globals. Take them at the same point here, before
// Ramune's other globals are installed.
var startupGlobalNames = objectGetOwnPropertyNames(globalObject);

var namespaceCaptures = objectCreate(null);
var namespaceNames = ['JSON', 'Math', 'Reflect'];
for (var ni = 0; ni < namespaceNames.length; ni++) {
	namespaceCaptures[namespaceNames[ni]] = captureOwn(globalObject[namespaceNames[ni]]);
}

var intrinsicNames = [
	'AggregateError', 'Array', 'ArrayBuffer', 'BigInt', 'Boolean', 'DataView',
	'Date', 'Error', 'Function', 'Map', 'Number', 'Object', 'RangeError',
	'RegExp', 'Set', 'SharedArrayBuffer', 'String', 'Symbol', 'TypeError',
	'Uint8Array', 'WeakMap', 'WeakSet',
];
var intrinsicCaptures = objectCreate(null);
for (var ii = 0; ii < intrinsicNames.length; ii++) {
	var intrinsicName = intrinsicNames[ii];
	var original = globalObject[intrinsicName];
	if (typeof original !== 'function') continue;
	intrinsicCaptures[intrinsicName] = {
		original: original,
		constructor: captureOwn(original),
		prototype: captureOwn(original.prototype),
	};
}

var promiseCapture;
if (typeof Promise === 'function') {
	promiseCapture = {
		original: Promise,
		constructor: captureOwn(Promise),
		prototype: captureOwn(Promise.prototype),
	};
}

var typedArrayCapture;
if (typeof Uint8Array === 'function') {
	var typedArrayOriginal = reflectGetPrototypeOf(Uint8Array);
	typedArrayCapture = {
		original: typedArrayOriginal,
		constructor: captureOwn(typedArrayOriginal),
		prototype: captureOwn(typedArrayOriginal.prototype),
	};
}

function ownDescriptor(capture, key) {
	if (capture === undefined) return undefined;
	// capture.descriptors[key] is already the source object's descriptor. Test
	// own-ness first: the descriptors container itself inherits Object.prototype.
	if (!reflectGetOwnPropertyDescriptor(capture.descriptors, key)) return undefined;
	return capture.descriptors[key];
}
function ownData(capture, key) {
	var descriptor = ownDescriptor(capture, key);
	return descriptor === undefined ? undefined : descriptor.value;
}
function constructorCapture(name) {
	var capture = intrinsicCaptures[name];
	return capture === undefined ? undefined : capture.constructor;
}
function prototypeCapture(name) {
	var capture = intrinsicCaptures[name];
	return capture === undefined ? undefined : capture.prototype;
}
function constructorData(name, key) {
	return ownData(constructorCapture(name), key);
}
function prototypeData(name, key) {
	return ownData(prototypeCapture(name), key);
}
function namespaceData(name, key) {
	return ownData(namespaceCaptures[name], key);
}
function prototypeGetter(name, key) {
	var descriptor = ownDescriptor(prototypeCapture(name), key);
	return descriptor === undefined ? undefined : descriptor.get;
}
function uncurriedPrototype(name, key) {
	var fn = prototypeData(name, key);
	return typeof fn === 'function' ? uncurryThis(fn) : undefined;
}
function uncurriedPrototypeGetter(name, key) {
	var fn = prototypeGetter(name, key);
	return typeof fn === 'function' ? uncurryThis(fn) : undefined;
}

function iteratorPrototypeOf(method, receiver) {
	if (typeof method !== 'function') return undefined;
	var iterator = reflectApply(method, receiver, []);
	if (iterator === undefined || iterator === null) return undefined;
	return reflectGetPrototypeOf(iterator);
}
function captureIteratorPrototype(method, receiver) {
	var proto = iteratorPrototypeOf(method, receiver);
	if (proto === undefined || proto === null) return undefined;
	return { original: proto, own: captureOwn(proto) };
}

var iteratorCaptures = objectCreate(null);
iteratorCaptures.ArrayIteratorPrototype = captureIteratorPrototype(prototypeData('Array', symbolIterator), []);
if (intrinsicCaptures.Map !== undefined) {
	iteratorCaptures.MapIteratorPrototype = captureIteratorPrototype(prototypeData('Map', symbolIterator), new intrinsicCaptures.Map.original());
}
if (intrinsicCaptures.Set !== undefined) {
	iteratorCaptures.SetIteratorPrototype = captureIteratorPrototype(prototypeData('Set', symbolIterator), new intrinsicCaptures.Set.original());
}
iteratorCaptures.StringIteratorPrototype = captureIteratorPrototype(prototypeData('String', symbolIterator), '');

function lazyUncurry(fn) {
	var cached;
	return function () {
		if (cached === undefined) cached = uncurryThis(fn);
		return reflectApply(cached, undefined, arguments);
	};
}

// The small intrinsic set used by util.types and by console output that does
// not need the inspect module. Everything else is reconstructed lazily. The
// method wrappers are memoized rather than binding every method at startup.
var ArrayIsArray = constructorData('Array', 'isArray');
var ArrayPrototypeJoin = lazyUncurry(prototypeData('Array', 'join'));
var ArrayPrototypeSlice = lazyUncurry(prototypeData('Array', 'slice'));
var ArrayPrototypePush = lazyUncurry(prototypeData('Array', 'push'));
var ArrayPrototypeIncludes = lazyUncurry(prototypeData('Array', 'includes'));
var ArrayPrototypeIndexOf = lazyUncurry(prototypeData('Array', 'indexOf'));
var ArrayPrototypeSplice = lazyUncurry(prototypeData('Array', 'splice'));
var ErrorPrototypeToString = lazyUncurry(prototypeData('Error', 'toString'));
var FunctionPrototypeSymbolHasInstance = lazyUncurry(prototypeData('Function', symbolHasInstance));
var JSONStringify = namespaceData('JSON', 'stringify');
var ObjectPrototypeToString = lazyUncurry(prototypeData('Object', 'toString'));
var ObjectPrototypePropertyIsEnumerable = lazyUncurry(prototypeData('Object', 'propertyIsEnumerable'));
var RegExpPrototypeExec = lazyUncurry(prototypeData('RegExp', 'exec'));
var RegExpPrototypeGetSource = lazyUncurry(prototypeGetter('RegExp', 'source'));
var RegExpPrototypeSymbolReplace = lazyUncurry(prototypeData('RegExp', Symbol.replace));
var StringPrototypeEndsWith = lazyUncurry(prototypeData('String', 'endsWith'));
var StringPrototypeIncludes = lazyUncurry(prototypeData('String', 'includes'));
var StringPrototypeIndexOf = lazyUncurry(prototypeData('String', 'indexOf'));
var StringPrototypeSlice = lazyUncurry(prototypeData('String', 'slice'));
var StringPrototypeToLowerCase = lazyUncurry(prototypeData('String', 'toLowerCase'));
var StringPrototypeToUpperCase = lazyUncurry(prototypeData('String', 'toUpperCase'));
var TypedArrayPrototypeGetSymbolToStringTag;
if (typedArrayCapture !== undefined) {
	var typedArrayTagDescriptor = ownDescriptor(typedArrayCapture.prototype, symbolToStringTag);
	if (typedArrayTagDescriptor !== undefined && typeof typedArrayTagDescriptor.get === 'function') {
		TypedArrayPrototypeGetSymbolToStringTag = lazyUncurry(typedArrayTagDescriptor.get);
	}
}

function tryBrand(fn, value) {
	try {
		fn(value);
		return true;
	} catch (e) {
		return false;
	}
}

var weakBrandKey = {};
var mapPrototypeGetSize = lazyUncurry(prototypeGetter('Map', 'size'));
var setPrototypeGetSize = lazyUncurry(prototypeGetter('Set', 'size'));
function isMap(value) {
	return tryBrand(mapPrototypeGetSize, value);
}
function isSet(value) {
	return tryBrand(setPrototypeGetSize, value);
}
var weakMapPrototypeHas = lazyUncurry(prototypeData('WeakMap', 'has'));
var weakSetPrototypeHas = lazyUncurry(prototypeData('WeakSet', 'has'));
function isWeakMap(value) {
	return tryBrand(function (v) { weakMapPrototypeHas(v, weakBrandKey); }, value);
}
function isWeakSet(value) {
	return tryBrand(function (v) { weakSetPrototypeHas(v, weakBrandKey); }, value);
}
var datePrototypeGetTime = lazyUncurry(prototypeData('Date', 'getTime'));
function isDate(value) {
	return tryBrand(datePrototypeGetTime, value);
}
function isRegExp(value) {
	return tryBrand(RegExpPrototypeGetSource, value);
}
function typedArrayTag(value) {
	if (TypedArrayPrototypeGetSymbolToStringTag === undefined) return undefined;
	try {
		return TypedArrayPrototypeGetSymbolToStringTag(value);
	} catch (e) {
		return undefined;
	}
}
function isTypedArray(value) {
	return typedArrayTag(value) !== undefined;
}
function typedArrayKind(name) {
	return function (value) { return typedArrayTag(value) === name; };
}
var dataViewPrototypeGetBuffer = lazyUncurry(prototypeGetter('DataView', 'buffer'));
function isDataView(value) {
	return tryBrand(dataViewPrototypeGetBuffer, value);
}
var arrayBufferPrototypeGetByteLength = lazyUncurry(prototypeGetter('ArrayBuffer', 'byteLength'));
function isArrayBuffer(value) {
	return tryBrand(arrayBufferPrototypeGetByteLength, value);
}
var sharedArrayBufferGetByteLength;
if (intrinsicCaptures.SharedArrayBuffer !== undefined) {
	sharedArrayBufferGetByteLength = lazyUncurry(prototypeGetter('SharedArrayBuffer', 'byteLength'));
}
function isSharedArrayBuffer(value) {
	if (sharedArrayBufferGetByteLength !== undefined && tryBrand(sharedArrayBufferGetByteLength, value)) {
		return true;
	}
	// Ramune's SharedArrayBuffer is a polyfill installed after the console. Its
	// instances carry their identifier and length as own data properties. Read
	// the property descriptors (never the values through user-visible getters)
	// so this stays side-effect free and independent of mutable prototypes.
	if ((typeof value !== 'object' && typeof value !== 'function') || value === null) return false;
	var idDescriptor = reflectGetOwnPropertyDescriptor(value, '_sabId');
	var lengthDescriptor = reflectGetOwnPropertyDescriptor(value, 'byteLength');
	return idDescriptor !== undefined && lengthDescriptor !== undefined &&
		typeof idDescriptor.value === 'number' && typeof lengthDescriptor.value === 'number';
}
function isAnyArrayBuffer(value) {
	return isArrayBuffer(value) || isSharedArrayBuffer(value);
}
var arrayBufferIsView = constructorData('ArrayBuffer', 'isView');
function isArrayBufferView(value) {
	return arrayBufferIsView(value);
}
function objectBoxBrand(fn, value) {
	return typeof value === 'object' && value !== null && tryBrand(fn, value);
}
var numberPrototypeValueOf = lazyUncurry(prototypeData('Number', 'valueOf'));
var stringPrototypeValueOf = lazyUncurry(prototypeData('String', 'valueOf'));
var booleanPrototypeValueOf = lazyUncurry(prototypeData('Boolean', 'valueOf'));
var bigIntPrototypeValueOf = lazyUncurry(prototypeData('BigInt', 'valueOf'));
var symbolPrototypeValueOf = lazyUncurry(prototypeData('Symbol', 'valueOf'));
function isNumberObject(value) {
	return objectBoxBrand(numberPrototypeValueOf, value);
}
function isStringObject(value) {
	return objectBoxBrand(stringPrototypeValueOf, value);
}
function isBooleanObject(value) {
	return objectBoxBrand(booleanPrototypeValueOf, value);
}
function isBigIntObject(value) {
	return objectBoxBrand(bigIntPrototypeValueOf, value);
}
function isSymbolObject(value) {
	return objectBoxBrand(symbolPrototypeValueOf, value);
}
function isBoxedPrimitive(value) {
	return isNumberObject(value) || isStringObject(value) || isBooleanObject(value) ||
		isBigIntObject(value) || isSymbolObject(value);
}
function isArgumentsObject(value) {
	if (ObjectPrototypeToString(value) !== '[object Arguments]') return false;
	var tag;
	try { tag = value[symbolToStringTag]; } catch (e) { return true; }
	return typeof tag !== 'string';
}
var errorIsError = constructorData('Error', 'isError');
function isNativeError(value) {
	if (errorIsError !== undefined) return errorIsError(value);
	return ObjectPrototypeToString(value) === '[object Error]';
}
// An intrinsic object's Symbol.toStringTag comes from its prototype chain;
// an own property of that name is user data. Reading the inherited tag keeps
// these checks realm-independent without trusting a tag set on the value.
function inheritedTag(value) {
	if ((typeof value !== 'object' && typeof value !== 'function') || value === null) return undefined;
	try {
		var proto = reflectGetPrototypeOf(value);
		return proto === null ? undefined : proto[symbolToStringTag];
	} catch (e) {
		return undefined;
	}
}
function inheritedTagIs(value, tag) {
	return inheritedTag(value) === tag;
}
// Neither engine exposes a function's kind, and a bound function inherits its
// target's prototype, so the inherited tag alone would call it an async or
// generator function. Function.prototype.toString tells them apart: bound and
// built-in functions must print as NativeFunction text, and the source text
// of an ECMAScript function can never end in `[native code] }`.
var FunctionPrototypeToString = lazyUncurry(prototypeData('Function', 'toString'));
var nativeFunctionTextRegExp = /\[\s*native\s+code\s*\]\s*\}\s*$/;
function hasSourceText(value) {
	var text;
	try {
		text = FunctionPrototypeToString(value);
	} catch (e) {
		return false;
	}
	return RegExpPrototypeExec(nativeFunctionTextRegExp, text) === null;
}
function functionKindIs(value, tags) {
	if (typeof value !== 'function') return false;
	var tag = inheritedTag(value);
	return typeof tag === 'string' && ArrayPrototypeIncludes(tags, tag) && hasSourceText(value);
}
var asyncFunctionTags = ['AsyncFunction', 'AsyncGeneratorFunction'];
var generatorFunctionTags = ['GeneratorFunction', 'AsyncGeneratorFunction'];
var asyncGeneratorFunctionTags = ['AsyncGeneratorFunction'];
function isAsyncFunction(value) {
	return functionKindIs(value, asyncFunctionTags);
}
function isGeneratorFunction(value) {
	return functionKindIs(value, generatorFunctionTags);
}
function isAsyncGeneratorFunction(value) {
	return functionKindIs(value, asyncGeneratorFunctionTags);
}
function isGeneratorObject(value) {
	var tag = inheritedTag(value);
	return tag === 'Generator' || tag === 'AsyncGenerator';
}
function isMapIterator(value) {
	return inheritedTagIs(value, 'Map Iterator');
}
function isSetIterator(value) {
	return inheritedTagIs(value, 'Set Iterator');
}
function isPromise(value) {
	if (consoleBackend === 'ekuma') {
		if (typeof inspectPromiseHook !== 'function') return false;
		try {
			var details = inspectPromiseHook(value);
			return details !== undefined && details !== null;
		} catch (e) { return false; }
	}
	return inheritedTagIs(value, 'Promise');
}
function isProxy(value) { return false; }
function isExternal(value) { return false; }
function isModuleNamespaceObject(value) { return false; }
function classGetterBrand(value, className, property) {
	var klass = globalObject[className];
	if (typeof klass !== 'function' || klass.prototype === undefined || klass.prototype === null) return false;
	var descriptor = reflectGetOwnPropertyDescriptor(klass.prototype, property);
	if (descriptor === undefined || typeof descriptor.get !== 'function') return false;
	try {
		reflectApply(descriptor.get, value, []);
		return true;
	} catch (e) {
		return false;
	}
}
function isKeyObject(value) {
	return classGetterBrand(value, 'KeyObject', 'type');
}
function isCryptoKey(value) {
	return classGetterBrand(value, 'CryptoKey', 'type');
}

var types = {
	isAnyArrayBuffer: isAnyArrayBuffer,
	isArgumentsObject: isArgumentsObject,
	isArrayBuffer: isArrayBuffer,
	isArrayBufferView: isArrayBufferView,
	isAsyncFunction: isAsyncFunction,
	isBigInt64Array: typedArrayKind('BigInt64Array'),
	isBigIntObject: isBigIntObject,
	isBigUint64Array: typedArrayKind('BigUint64Array'),
	isBooleanObject: isBooleanObject,
	isBoxedPrimitive: isBoxedPrimitive,
	isCryptoKey: isCryptoKey,
	isDataView: isDataView,
	isDate: isDate,
	isExternal: isExternal,
	isFloat16Array: typedArrayKind('Float16Array'),
	isFloat32Array: typedArrayKind('Float32Array'),
	isFloat64Array: typedArrayKind('Float64Array'),
	isGeneratorFunction: isGeneratorFunction,
	isGeneratorObject: isGeneratorObject,
	isInt16Array: typedArrayKind('Int16Array'),
	isInt32Array: typedArrayKind('Int32Array'),
	isInt8Array: typedArrayKind('Int8Array'),
	isKeyObject: isKeyObject,
	isMap: isMap,
	isMapIterator: isMapIterator,
	isModuleNamespaceObject: isModuleNamespaceObject,
	isNativeError: isNativeError,
	isNumberObject: isNumberObject,
	isPromise: isPromise,
	isProxy: isProxy,
	isRegExp: isRegExp,
	isSet: isSet,
	isSetIterator: isSetIterator,
	isSharedArrayBuffer: isSharedArrayBuffer,
	isStringObject: isStringObject,
	isSymbolObject: isSymbolObject,
	isTypedArray: isTypedArray,
	isUint16Array: typedArrayKind('Uint16Array'),
	isUint32Array: typedArrayKind('Uint32Array'),
	isUint8Array: typedArrayKind('Uint8Array'),
	isUint8ClampedArray: typedArrayKind('Uint8ClampedArray'),
	isWeakMap: isWeakMap,
	isWeakSet: isWeakSet,
};

var moduleObject;
var loadedExports;
var inspectModuleLoaded = false;
var inspectModuleLoading = false;

var utilBridge;


function makeLazyContext() {
	return {
		globalObject: globalObject,
		objectDefineProperty: objectDefineProperty,
		objectSetPrototypeOf: objectSetPrototypeOf,
		objectFreeze: objectFreeze,
		objectCreate: objectCreate,
		reflectGetOwnPropertyDescriptor: reflectGetOwnPropertyDescriptor,
		reflectOwnKeys: reflectOwnKeys,
		reflectGetPrototypeOf: reflectGetPrototypeOf,
		reflectApply: reflectApply,
		functionBind: functionBind,
		uncurryThis: uncurryThis,
		applyBind: applyBind,
		arrayConstructor: arrayConstructor,
		errorConstructor: errorConstructor,
		typeErrorConstructor: typeErrorConstructor,
		numberConstructor: numberConstructor,
		stringConstructor: stringConstructor,
		setConstructor: setConstructor,
		encodeURIFunction: encodeURIFunction,
		symbolIterator: symbolIterator,
		symbolFor: symbolFor,
		namespaceCaptures: namespaceCaptures,
		namespaceNames: namespaceNames,
		intrinsicNames: intrinsicNames,
		intrinsicCaptures: intrinsicCaptures,
		promiseCapture: promiseCapture,
		typedArrayCapture: typedArrayCapture,
		iteratorCaptures: iteratorCaptures,
		StringPrototypeToUpperCase: StringPrototypeToUpperCase,
		StringPrototypeSlice: StringPrototypeSlice,
		ArrayIsArray: ArrayIsArray,
		ObjectPrototypeToString: ObjectPrototypeToString,
		ObjectPrototypePropertyIsEnumerable: ObjectPrototypePropertyIsEnumerable,
		isMap: isMap,
		isSet: isSet,
		isWeakMap: isWeakMap,
		isWeakSet: isWeakSet,
		isDate: isDate,
		isRegExp: isRegExp,
		typedArrayTag: typedArrayTag,
		isDataView: isDataView,
		isArrayBuffer: isArrayBuffer,
		isSharedArrayBuffer: isSharedArrayBuffer,
		isPromise: isPromise,
		isNativeError: isNativeError,
		isNumberObject: isNumberObject,
		isStringObject: isStringObject,
		isBooleanObject: isBooleanObject,
		isBigIntObject: isBigIntObject,
		isSymbolObject: isSymbolObject,
		consoleBackend: consoleBackend,
		startupGlobalNames: startupGlobalNames,
		SymbolPrototypeGetDescription: uncurriedPrototypeGetter('Symbol', 'description'),
		inspectPromiseHook: inspectPromiseHook,
		types: types,
	};
}

function finishInspectLoad(exported) {
	loadedExports = exported;
	inspectModuleLoaded = true;
	utilBridge.inspect = exported.inspect;
	utilBridge.format = exported.format;
	utilBridge.formatWithOptions = exported.formatWithOptions;
	utilBridge.stripVTControlCharacters = exported.stripVTControlCharacters;
	return exported;
}

function ensureInspectModule() {
	if (inspectModuleLoaded) return loadedExports;
	if (inspectModuleLoading) throw new errorConstructor('recursive util.inspect module load');
	if (typeof loadNodeInspectGo !== 'function') throw new errorConstructor('util.inspect loader is not available');
	inspectModuleLoading = true;
	var finished = false;
	try {
		moduleObject = { exports: {} };
		var exportsObject = moduleObject.exports;
		var processShim = {
			__proto__: null,
			cwd: function cwd() {
				var processObject = globalObject.process;
				if (processObject && typeof processObject.cwd === 'function') return processObject.cwd();
				throw new errorConstructor('process.cwd() is not available');
			},
		};
		var inspectState = {
			__proto__: null,
			exports: exportsObject,
			require: undefined,
			module: moduleObject,
			process: processShim,
			internalBinding: undefined,
			primordials: undefined,
			lazyContext: makeLazyContext(),
		};
		objectDefineProperty(globalObject, '__ramuneInspectState', {
			__proto__: null,
			value: inspectState,
			writable: true,
			enumerable: false,
			configurable: true,
		});
		objectDefineProperty(globalObject, '__ramuneInspectFinish', {
			__proto__: null,
			value: function finishInspectInstall() {
				var exported = moduleObject.exports;
				finished = true;
				delete globalObject.__ramuneInspectState;
				delete globalObject.__ramuneInspectFinish;
				return finishInspectLoad(exported);
			},
			writable: false,
			enumerable: false,
			configurable: true,
		});
		try {
			loadNodeInspectGo();
		} finally {
			delete globalObject.__ramuneInspectState;
			delete globalObject.__ramuneInspectFinish;
		}
		if (!finished) throw new errorConstructor('util.inspect module did not finish installing');
		if (!inspectModuleLoaded) throw new errorConstructor('util.inspect module did not export its API');
		return loadedExports;
	} finally {
		inspectModuleLoading = false;
		if (!inspectModuleLoaded) {
			loadedExports = undefined;
			moduleObject = undefined;
		}
	}
}

utilBridge = {
	__proto__: null,
	types: types,
	load: ensureInspectModule,
	isLoaded: function isLoaded() { return inspectModuleLoaded; },
};
objectDefineProperty(globalObject, '__ramuneUtil', {
	__proto__: null,
	value: utilBridge,
	writable: false,
	enumerable: false,
	configurable: true,
});
})();

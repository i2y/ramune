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
var compileNodeModuleGo = globalObject.__go_compile_node_module;
var nodeNativesGo = globalObject.__go_node_natives;
var nodeConstantsGo = globalObject.__go_node_constants;
var consolePlatform = globalObject.__go_console_platform;
delete globalObject.__go_console_backend;
delete globalObject.__go_inspect_promise;
delete globalObject.__go_load_node_inspect;
delete globalObject.__go_compile_node_module;
delete globalObject.__go_node_natives;
delete globalObject.__go_node_constants;
delete globalObject.__go_console_platform;

var objectGetOwnPropertyDescriptors = Object.getOwnPropertyDescriptors;
var objectDefineProperty = Object.defineProperty;
var objectSetPrototypeOf = Object.setPrototypeOf;
var objectFreeze = Object.freeze;
var objectCreate = Object.create;
var objectGetOwnPropertyNames = Object.getOwnPropertyNames;
var jsonParse = JSON.parse;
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
// The URI functions, which Node's primordials copy.
var uriFunctions = [decodeURI, decodeURIComponent, encodeURI, encodeURIComponent];
var symbolIterator = Symbol.iterator;
var symbolToStringTag = Symbol.toStringTag;
var symbolHasInstance = Symbol.hasInstance;
var symbolFor = Symbol.for;
var promiseConstructor = Promise;
var promiseResolve = Promise.resolve;
var promiseThen = Promise.prototype.then;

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
var namespaceNames = ['Atomics', 'JSON', 'Math', 'Reflect'];
for (var ni = 0; ni < namespaceNames.length; ni++) {
	namespaceCaptures[namespaceNames[ni]] = captureOwn(globalObject[namespaceNames[ni]]);
}

var intrinsicNames = [
	'AggregateError', 'Array', 'ArrayBuffer', 'BigInt', 'BigInt64Array',
	'BigUint64Array', 'Boolean', 'DataView', 'Date', 'Error', 'EvalError',
	'FinalizationRegistry', 'Float16Array', 'Float32Array', 'Float64Array',
	'Function', 'Int8Array', 'Int16Array', 'Int32Array', 'Iterator', 'Map',
	'Number', 'Object', 'RangeError', 'ReferenceError', 'RegExp', 'Set',
	'SharedArrayBuffer', 'String', 'Symbol', 'SyntaxError', 'TypeError',
	'URIError', 'Uint8Array', 'Uint8ClampedArray', 'Uint16Array', 'Uint32Array',
	'WeakMap', 'WeakRef', 'WeakSet',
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
// %AsyncIteratorPrototype%, which Node's primordials have as
// AsyncIteratorPrototype (lib/internal/per_context/primordials.js).
var asyncIteratorPrototype = reflectGetPrototypeOf(reflectGetPrototypeOf(async function* () {}).prototype);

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
	return tryBrand(arrayBufferPrototypeGetByteLength, value) && !isEmulatedSharedArrayBuffer(value);
}
var sharedArrayBufferGetByteLength;
if (intrinsicCaptures.SharedArrayBuffer !== undefined) {
	sharedArrayBufferGetByteLength = lazyUncurry(prototypeGetter('SharedArrayBuffer', 'byteLength'));
}
// The SharedArrayBuffer that NodeCompat installs on JavaScriptCore
// (sharedbuf_jsc.go) is an ArrayBuffer to the engine, whose prototype is
// SharedArrayBuffer.prototype. captureStartupGlobals takes the check that
// tells one apart, which neither throws nor runs user code.
var startupIsEmulatedSharedArrayBuffer;
function isEmulatedSharedArrayBuffer(value) {
	return startupIsEmulatedSharedArrayBuffer !== undefined && startupIsEmulatedSharedArrayBuffer(value);
}
function isSharedArrayBuffer(value) {
	if (sharedArrayBufferGetByteLength !== undefined && tryBrand(sharedArrayBufferGetByteLength, value)) {
		return true;
	}
	return isEmulatedSharedArrayBuffer(value);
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
// The module namespace objects of Ramune's import() (nodecompat.go), which
// marks each with markModuleNamespace.
var moduleNamespaces = new WeakSet();
var weakSetHas = uncurryThis(WeakSet.prototype.has);
var weakSetAdd = uncurryThis(WeakSet.prototype.add);
function isModuleNamespaceObject(value) { return weakSetHas(moduleNamespaces, value); }
function markModuleNamespace(value) { weakSetAdd(moduleNamespaces, value); }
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
		uriFunctions: uriFunctions,
		symbolIterator: symbolIterator,
		symbolFor: symbolFor,
		namespaceCaptures: namespaceCaptures,
		namespaceNames: namespaceNames,
		intrinsicNames: intrinsicNames,
		intrinsicCaptures: intrinsicCaptures,
		promiseCapture: promiseCapture,
		typedArrayCapture: typedArrayCapture,
		iteratorCaptures: iteratorCaptures,
		asyncIteratorPrototype: asyncIteratorPrototype,
		symbolDispose: startupSymbolDispose,
		symbolAsyncDispose: startupSymbolAsyncDispose,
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
		consolePlatform: consolePlatform,
	};
}

var nodeLoaderReady = false;
var nodeLoaderLoading = false;
var nodeRequireInternal;
var nodeModuleCache;
var nodePrimordials;

function ensureNodeLoader() {
	if (nodeLoaderReady) return;
	if (nodeLoaderLoading) throw new errorConstructor('recursive Node module loader initialization');
	if (typeof loadNodeInspectGo !== 'function') throw new errorConstructor('Node module loader is not available');
	nodeLoaderLoading = true;
	var ready = false;
	try {
		var state = {
			__proto__: null,
			process: makeNodeProcess(),
			get realProcess() { return startupProcess; },
			lazyContext: makeLazyContext(),
			compileNodeModule: compileNodeModuleGo,
			nodeNatives: nodeNativesGo,
			modules: objectCreate(null),
			sharedArrayBuffer: startupSharedArrayBuffer,
			sharedArrayBufferByteLength: startupSharedArrayBufferByteLength,
			sharedArrayBufferGrowable: startupSharedArrayBufferGrowable,
			webBlob: startupBlob,
			webFile: startupFile,
			webResolveObjectURL: startupResolveObjectURL,
			domException: startupDOMException,
			atob: startupAtob,
			btoa: startupBtoa,
			console: startupConsole,
			isBlob: startupIsBlob,
			createBlob: startupCreateBlob,
			readableStreamCancel: startupReadableStreamCancel,
			zlibNatives: startupZlibNatives,
			fsNative: startupFsNative,
			dnsNative: startupDNSNative,
			netNative: startupNetNative,
			httpParserNative: startupHTTPParserNative,
			stackTraceHooks: startupStackTraceHooks,
			stdioNative: startupStdioNative,
			nodeURL: startupNodeURL,
			signalNative: startupSignalNative,
			locksNative: startupLocksNative,
			osNative: startupOsNative,
			processMethodsNative: startupProcessMethodsNative,
			userAgent: startupUserAgent,
			cwdNative: startupCwdNative,
			chdirNative: startupChdirNative,
			umaskNative: startupUmaskNative,
			reallyExitNative: startupReallyExitNative,
			loopTimers: startupLoopTimers,
			nodeConstants: nodeConstants,
			queueTask: startupQueueTask,
			queueClose: startupQueueClose,
			queueCloseSteps: startupQueueCloseSteps,
			queueSteps: startupQueueSteps,
			transferMarks: startupTransferMarks,
			webGlobals: startupWebGlobals,
			eventTargetStates: startupEventTargetStates,
			reportException: startupReportException,
			markPromiseAsHandled: startupMarkPromiseAsHandled,
			cryptoKeySlots: startupCryptoKeySlots,
			keyObjectToCryptoKey: startupKeyObjectToCryptoKey,
			cryptoNodeNative: startupCryptoNodeNative,
			isAbortSignal: startupIsAbortSignal,
			intlDateTimeFormat: startupIntlDateTimeFormat,
			loadHooks: nodeModuleLoadHooks,
			publicModules: nodePublicModules,
			loader: undefined,
		};
		objectDefineProperty(globalObject, '__ramuneInspectState', {
			__proto__: null,
			value: state,
			writable: true,
			enumerable: false,
			configurable: true,
		});
		try {
			loadNodeInspectGo();
		} finally {
			delete globalObject.__ramuneInspectState;
		}
		if (state.loader === undefined || state.loader === null) throw new errorConstructor('Node module loader did not initialize');
		nodeRequireInternal = state.loader.requireInternal;
		nodeModuleCache = state.modules;
		nodePrimordials = state.loader.primordials;
		ready = true;
	} finally {
		nodeLoaderLoading = false;
		nodeLoaderReady = ready;
	}
}

// The binding modules (the ports of Node's C++ bindings, and through them
// the Go natives) take only the arguments the Node modules pass them. User
// code reaches this bridge, so it does not serve them.
function isBindingId(id) {
	return typeof id === 'string' &&
		(StringPrototypeIndexOf(id, 'binding:') === 0 || StringPrototypeIndexOf(id, 'node:binding:') === 0);
}
function requireNodeModule(id) {
	if (isBindingId(id)) throw new errorConstructor('Unknown internal module: ' + id);
	ensureNodeLoader();
	return nodeRequireInternal(id);
}
function nodeModuleIsLoaded(id) {
	return nodeLoaderReady && nodeModuleCache !== undefined && reflectGetOwnPropertyDescriptor(nodeModuleCache, id) !== undefined;
}
function loadInspectModule() {
	return requireNodeModule('internal/util/inspect');
}

// The globals that later install steps define, which the Node modules use
// as Node's internals use theirs: SharedArrayBuffer, Blob, File, blob URLs,
// DOMException, atob, btoa and process. captureStartupGlobals runs once,
// after the last install step and before any user code
// (captureStartupGlobalsLocked in nodelib.go).
var startupBlob;
var startupFile;
var startupResolveObjectURL;
// The global SharedArrayBuffer and its byteLength accessor, uncurried: the
// engine's, or the one NodeCompat installs on JavaScriptCore.
var startupSharedArrayBuffer;
var startupSharedArrayBufferByteLength;
// The growable getter of the global SharedArrayBuffer's prototype at
// startup, as it is (internalBinding('util').getSharedArrayBufferGrowable).
var startupSharedArrayBufferGrowable;
var startupDOMException;
var startupAtob;
var startupBtoa;
var startupProcess;
var startupProcessVersions;
var startupProcessPlatform;
var startupProcessArch;
var startupProcessVersion;
var startupUserAgent;
var startupConsole;
var startupIsBlob;
// The File API's "create a Blob" over bytes and the Streams Standard's
// ReadableStreamCancel, which Node's internal/blob and
// internal/webstreams/readablestream export.
var startupCreateBlob;
var startupReadableStreamCancel;
// The Go natives of nodebinding/zlib.js (zlib_node.go), registered by the
// Node.js compatibility layer, and the event loop's task queue, where the
// completions of asynchronous compression writes run.
var startupZlibNatives;
var startupQueueTask;
var startupQueueClose;
// The event loop's queueCloseSteps: steps of the close phase that pause
// after each callback, for the microtasks between them.
var startupQueueCloseSteps;
// The event loop's queueSteps: a task of the poll phase whose steps pause
// after each callback, for the microtasks between them.
var startupQueueSteps;
// The Go native of nodebinding/fs.js (fs_node.go), and the event loop's
// internal timers, which nodebinding/fs.js's StatWatcher polls with as
// libuv's uv_fs_poll does: schedule, cancel, setKeepAlive and now.
var startupFsNative;
var startupDNSNative;
// The Go native of the stream, TCP and pipe bindings (net_node_unix.go).
var startupNetNative;
// The Go native of the http_parser binding (http_parser_node.go).
var startupHTTPParserNative;
// The hooks of V8's stack trace API on Ekuma (stacktrace_ekuma.js).
var startupStackTraceHooks;
var startupStdioNative;
// The Go native of the url and encoding_binding bindings (url_node.go).
var startupNodeURL;
// The Go native of nodebinding/signal_wrap.js (signal_node.go).
var startupSignalNative;
var startupLocksNative;
var startupOsNative;
var startupProcessMethodsNative;
var startupCwdNative;
var startupChdirNative;
var startupUmaskNative;
var startupReallyExitNative;
var startupLoopTimers;
// The marks of markAsUntransferable(), which the structured serialization of
// the web platform layer (webmessaging.go) keeps and checks.
var startupTransferMarks;
var zlibNativeNames = [
	'new', 'initZlib', 'initBrotli', 'initZstd', 'setParam', 'writeSync', 'write',
	'params', 'reset', 'close', 'onWrite', 'crc32', 'crc32c', 'versionNum',
];
// Symbol.dispose and Symbol.asyncDispose as the install steps leave them:
// the Node.js compatibility layer defines them where the engine does not.
var startupSymbolDispose;
var startupSymbolAsyncDispose;
// The web platform's globals that Ramune's versions of Node's internal
// modules export (internal/abort_controller, internal/encoding,
// internal/event_target, internal/process/task_queues and stream/web).
var startupWebGlobalNames = [
	'AbortController', 'AbortSignal', 'Event', 'EventTarget', 'queueMicrotask',
	'TextEncoder', 'TextDecoder',
	'ReadableStream', 'ReadableStreamDefaultReader', 'ReadableStreamBYOBReader',
	'ReadableStreamBYOBRequest', 'ReadableByteStreamController', 'ReadableStreamDefaultController',
	'TransformStream', 'TransformStreamDefaultController', 'WritableStream',
	'WritableStreamDefaultWriter', 'WritableStreamDefaultController',
	'ByteLengthQueuingStrategy', 'CountQueuingStrategy', 'TextEncoderStream',
	'TextDecoderStream', 'CompressionStream', 'DecompressionStream', 'URL',
	'URLSearchParams', 'URLPattern', 'WebSocket', 'CloseEvent', 'MessageEvent', 'crypto',
];
var startupWebGlobals = objectCreate(null);
var startupEventTargetStates;
// The runtime's uncaught-exception path (webevents.go), captured before user
// code runs for internalBinding('errors').
var startupReportException;
// The runtime's mark of a promise whose rejection is never reported
// (webevents.go), for internalBinding('util').markPromiseAsHandled.
var startupMarkPromiseAsHandled;
// The internal slots of a CryptoKey (webcrypto.go), for internal/crypto/keys.
var startupCryptoKeySlots;
// keyObject.toCryptoKey's import steps (webcrypto.go), for nodebinding/crypto.js.
var startupKeyObjectToCryptoKey;
var startupCryptoNodeNative;
// The brand check of AbortSignal (webevents.go), for internal/abort_controller.
var startupIsAbortSignal;
// The engine's Intl.DateTimeFormat at startup, whose default locale is the
// process locale on JavaScriptCore. Ekuma has no Intl.
var startupIntlDateTimeFormat;
// The functions the install steps register to run after a Node module
// first loads (whenNodeModuleLoads), and the modules, or parts of modules,
// the runtime implements itself that Node's modules require
// (provideNodeModule): public ones such as async_hooks, and internal ones
// such as the package.json reader of the module loaders.
var nodeModuleLoadHooks = objectCreate(null);
var nodePublicModules = objectCreate(null);
function whenNodeModuleLoads(id, hook) {
	var hooks = nodeModuleLoadHooks[id];
	if (hooks === undefined) hooks = nodeModuleLoadHooks[id] = [];
	hooks[hooks.length] = hook;
}
function provideNodeModule(id, load) {
	nodePublicModules[id] = load;
}
// The platform's constants of Node's internalBinding('constants') and
// internalBinding('uv'), from internal/nodeconst's tables.
// nodeFsConstants() is fs.constants, which the runtime's fs defines as it is
// installed; nodeConstants() makes the rest on first use: os (os.constants),
// fs, and uv, libuv's errors as [code, name, message].
// node_constants.cc's objects have a null prototype and a read-only, not
// deletable property for each constant (NODE_DEFINE_CONSTANT).
function constantsObject(list) {
	var object = objectCreate(null);
	for (var i = 0; i < list.length; i++) {
		objectDefineProperty(object, list[i][0], {
			__proto__: null, value: list[i][1], writable: false, enumerable: true, configurable: false,
		});
	}
	return object;
}
var nodeFsConstantsMade;
function nodeFsConstants() {
	if (nodeFsConstantsMade === undefined) nodeFsConstantsMade = constantsObject(jsonParse(nodeConstantsGo('fs')));
	return nodeFsConstantsMade;
}
var nodeConstantsMade;
function nodeConstants() {
	if (nodeConstantsMade !== undefined) return nodeConstantsMade;
	var tables = jsonParse(nodeConstantsGo('os'));
	var os = constantsObject(tables.os);
	os.dlopen = constantsObject(tables.dlopen);
	os.errno = constantsObject(tables.errno);
	os.signals = constantsObject(tables.signals);
	os.priority = constantsObject(tables.priority);
	var uv = jsonParse(nodeConstantsGo('uv'));
	for (var i = 0; i < uv.length; i++) objectFreeze(uv[i]);
	nodeConstantsMade = objectCreate(null);
	nodeConstantsMade.os = os;
	nodeConstantsMade.fs = nodeFsConstants();
	nodeConstantsMade.uv = objectFreeze(uv);
	return nodeConstantsMade;
}
function captureStartupGlobals() {
	if (typeof utilBridge.nodeURL === 'function') startupNodeURL = utilBridge.nodeURL;
	if (typeof utilBridge.userAgent === 'string') startupUserAgent = utilBridge.userAgent;
	delete utilBridge.captureStartupGlobals;
	// What the install steps registered is final once user code may run.
	delete utilBridge.whenNodeModuleLoads;
	delete utilBridge.provideNodeModule;
	delete utilBridge.setConsoleSinks;
	objectFreeze(utilBridge);
	for (var wi = 0; wi < startupWebGlobalNames.length; wi++) {
		var webName = startupWebGlobalNames[wi];
		var webValue = globalObject[webName];
		if (typeof webValue === 'function') startupWebGlobals[webName] = webValue;
	}
	// crypto is the singleton object of Ramune's WebCrypto implementation,
	// not a constructor.
	if (globalObject.crypto !== null && typeof globalObject.crypto === 'object') startupWebGlobals.crypto = globalObject.crypto;
	var symbolConstructor = globalObject.Symbol;
	if (typeof symbolConstructor === 'function') {
		if (typeof symbolConstructor.dispose === 'symbol') startupSymbolDispose = symbolConstructor.dispose;
		if (typeof symbolConstructor.asyncDispose === 'symbol') startupSymbolAsyncDispose = symbolConstructor.asyncDispose;
	}
	var webEvents = globalObject.__webEvents;
	if (webEvents !== null && typeof webEvents === 'object' && webEvents.eventTargetStates !== undefined) startupEventTargetStates = webEvents.eventTargetStates;
	if (webEvents !== null && typeof webEvents === 'object' && typeof webEvents.reportException === 'function') startupReportException = webEvents.reportException;
	if (webEvents !== null && typeof webEvents === 'object' && typeof webEvents.markPromiseAsHandled === 'function') startupMarkPromiseAsHandled = webEvents.markPromiseAsHandled;
	if (webEvents !== null && typeof webEvents === 'object' && typeof webEvents.isAbortSignal === 'function') startupIsAbortSignal = webEvents.isAbortSignal;
	var sharedArrayBufferConstructor = globalObject.SharedArrayBuffer;
	if (typeof sharedArrayBufferConstructor === 'function') {
		var sharedArrayBufferByteLength = reflectGetOwnPropertyDescriptor(sharedArrayBufferConstructor.prototype, 'byteLength');
		if (sharedArrayBufferByteLength !== undefined && typeof sharedArrayBufferByteLength.get === 'function') {
			startupSharedArrayBuffer = sharedArrayBufferConstructor;
			startupSharedArrayBufferByteLength = uncurryThis(sharedArrayBufferByteLength.get);
		}
		var sharedArrayBufferGrowable = reflectGetOwnPropertyDescriptor(sharedArrayBufferConstructor.prototype, 'growable');
		if (sharedArrayBufferGrowable !== undefined && typeof sharedArrayBufferGrowable.get === 'function') {
			startupSharedArrayBufferGrowable = sharedArrayBufferGrowable.get;
		}
	}
	if (typeof globalObject.Blob === 'function') startupBlob = globalObject.Blob;
	if (typeof globalObject.File === 'function') startupFile = globalObject.File;
	if (typeof globalObject.DOMException === 'function') startupDOMException = globalObject.DOMException;
	if (globalObject.Intl !== null && typeof globalObject.Intl === 'object' && typeof globalObject.Intl.DateTimeFormat === 'function') {
		startupIntlDateTimeFormat = globalObject.Intl.DateTimeFormat;
	}
	if (typeof globalObject.atob === 'function') startupAtob = globalObject.atob;
	if (typeof globalObject.btoa === 'function') startupBtoa = globalObject.btoa;
	if (globalObject.console !== null && typeof globalObject.console === 'object') startupConsole = globalObject.console;
	var webInternal = globalObject.__ramuneWebInternal;
	if (webInternal && typeof webInternal.isBlob === 'function') startupIsBlob = webInternal.isBlob;
	if (webInternal && webInternal.sharedMemory && webInternal.sharedMemory.emulated === true) {
		startupIsEmulatedSharedArrayBuffer = webInternal.sharedMemory.is;
	}
	if (webInternal && typeof webInternal.createBlob === 'function') startupCreateBlob = webInternal.createBlob;
	if (webInternal && webInternal.streams && typeof webInternal.streams.cancel === 'function') startupReadableStreamCancel = webInternal.streams.cancel;
	if (webInternal && typeof webInternal.cryptoKeySlots === 'function') startupCryptoKeySlots = webInternal.cryptoKeySlots;
	if (webInternal && typeof webInternal.keyObjectToCryptoKey === 'function') startupKeyObjectToCryptoKey = webInternal.keyObjectToCryptoKey;
	if (webInternal && typeof webInternal.markAsUntransferable === 'function') {
		startupTransferMarks = objectCreate(null);
		startupTransferMarks.mark = webInternal.markAsUntransferable;
		startupTransferMarks.isMarked = webInternal.isMarkedAsUntransferable;
	}
	if (typeof globalObject.__go_zlib_new === 'function') {
		startupZlibNatives = objectCreate(null);
		for (var zi = 0; zi < zlibNativeNames.length; zi++) {
			var zlibName = '__go_zlib_' + zlibNativeNames[zi];
			startupZlibNatives[zlibNativeNames[zi]] = globalObject[zlibName];
			delete globalObject[zlibName];
		}
	}
	if (typeof globalObject.__go_fs === 'function') {
		startupFsNative = globalObject.__go_fs;
		delete globalObject.__go_fs;
	}
	if (typeof globalObject.__go_dns === 'function') {
		startupDNSNative = globalObject.__go_dns;
		delete globalObject.__go_dns;
	}
	if (typeof globalObject.__go_node_net === 'function') {
		startupNetNative = globalObject.__go_node_net;
		delete globalObject.__go_node_net;
	}
	if (typeof globalObject.__go_http_parser === 'function') {
		startupHTTPParserNative = globalObject.__go_http_parser;
		delete globalObject.__go_http_parser;
	}
	if (globalObject.__ramuneStackTrace !== undefined) {
		startupStackTraceHooks = globalObject.__ramuneStackTrace;
		delete globalObject.__ramuneStackTrace;
	}
	if (typeof globalObject.__go_crypto_node === 'function') {
		startupCryptoNodeNative = globalObject.__go_crypto_node;
		delete globalObject.__go_crypto_node;
	}
	// The native of the read handles (stdio_read.go), whose guess(fd) is
	// uv_guess_handle.
	if (typeof globalObject.__go_stdio === 'function') {
		startupStdioNative = globalObject.__go_stdio;
		delete globalObject.__go_stdio;
	}
	if (typeof globalObject.__go_signal === 'function') {
		startupSignalNative = globalObject.__go_signal;
		delete globalObject.__go_signal;
	}
	if (typeof globalObject.__go_locks === 'function') {
		startupLocksNative = globalObject.__go_locks;
		delete globalObject.__go_locks;
	}
	if (typeof globalObject.__go_os === 'function') {
		startupOsNative = globalObject.__go_os;
		delete globalObject.__go_os;
	}
	if (typeof globalObject.__go_process_methods === 'function') {
		startupProcessMethodsNative = globalObject.__go_process_methods;
		delete globalObject.__go_process_methods;
	}
	if (typeof globalObject.__go_cwd === 'function') startupCwdNative = globalObject.__go_cwd;
	if (typeof globalObject.__go_chdir === 'function') startupChdirNative = globalObject.__go_chdir;
	if (typeof globalObject.__go_umask === 'function') startupUmaskNative = globalObject.__go_umask;
	if (typeof globalObject.__go_process_exit === 'function') startupReallyExitNative = globalObject.__go_process_exit;
	var eventLoop = globalObject.__eventLoop;
	if (eventLoop !== null && typeof eventLoop === 'object' && typeof eventLoop.queueTask === 'function') startupQueueTask = eventLoop.queueTask;
	if (eventLoop !== null && typeof eventLoop === 'object' && typeof eventLoop.queueClose === 'function') startupQueueClose = eventLoop.queueClose;
	if (eventLoop !== null && typeof eventLoop === 'object' && typeof eventLoop.queueCloseSteps === 'function') startupQueueCloseSteps = eventLoop.queueCloseSteps;
	if (eventLoop !== null && typeof eventLoop === 'object' && typeof eventLoop.queueSteps === 'function') startupQueueSteps = eventLoop.queueSteps;
	if (eventLoop !== null && typeof eventLoop === 'object' && typeof eventLoop.cancelScheduled === 'function') {
		startupLoopTimers = objectCreate(null);
		startupLoopTimers.schedule = eventLoop.schedule;
		startupLoopTimers.cancel = eventLoop.cancelScheduled;
		startupLoopTimers.setKeepAlive = eventLoop.setScheduledKeepAlive;
		startupLoopTimers.now = eventLoop.now;
	}
	if (webInternal && typeof webInternal.resolveBlobURL === 'function' && typeof webInternal.parseURL === 'function') {
		var parseURL = webInternal.parseURL;
		var resolveBlobURL = webInternal.resolveBlobURL;
		// Node's resolveObjectURL (lib/internal/blob.js) over the runtime's
		// blob URL store.
		startupResolveObjectURL = function resolveObjectURL(url) {
			url = `${url}`;
			try {
				var record = parseURL(url, null);
				if (record === null || record === undefined || record.scheme !== 'blob') return undefined;
				var entry = resolveBlobURL(record);
				return entry === null ? undefined : entry.object;
			} catch (e) {
				return undefined;
			}
		};
	}
	var processObject = globalObject.process;
	if (processObject !== null && typeof processObject === 'object') {
		startupProcess = processObject;
		var versions = processObject.versions;
		startupProcessVersions = objectCreate(null);
		if (versions !== null && typeof versions === 'object') {
			var versionKeys = reflectOwnKeys(versions);
			for (var vi = 0; vi < versionKeys.length; vi++) {
				var versionKey = versionKeys[vi];
				if (typeof versionKey === 'string') startupProcessVersions[versionKey] = versions[versionKey];
			}
		}
		if (typeof processObject.platform === 'string') startupProcessPlatform = processObject.platform;
		if (typeof processObject.arch === 'string') startupProcessArch = processObject.arch;
		if (typeof processObject.version === 'string') startupProcessVersion = processObject.version;
	}
}

// process.nextTick for runtimes without the Node.js compatibility layer.
function fallbackNextTick(callback, ...args) {
	reflectApply(promiseThen, reflectApply(promiseResolve, promiseConstructor, []), [function() { reflectApply(callback, undefined, args); }]);
}

// The process object the Node modules see. Node passes its internals the
// process object itself; here the runtime's process supplies the values it
// has, read when the modules ask for them, as Node's internals read theirs.
function makeNodeProcess() {
	var real = startupProcess;
	return {
		__proto__: null,
		platform: startupProcessPlatform || consolePlatform || 'linux',
		arch: startupProcessArch || 'x64',
		version: startupProcessVersion || 'v20.0.0',
		versions: startupProcessVersions || objectCreate(null),
		get env() {
			var env = real === undefined ? undefined : real.env;
			return env !== null && typeof env === 'object' ? env : objectCreate(null);
		},
		// Readable's pipe() leaves process.stdout and process.stderr open
		// when the source ends.
		get stdout() {
			return real === undefined ? undefined : real.stdout;
		},
		get stderr() {
			return real === undefined ? undefined : real.stderr;
		},
		get noDeprecation() {
			return real === undefined ? false : real.noDeprecation;
		},
		get throwDeprecation() {
			return real === undefined ? false : real.throwDeprecation;
		},
		get traceDeprecation() {
			return real === undefined ? false : real.traceDeprecation;
		},
		get traceProcessWarnings() {
			return real === undefined ? false : real.traceProcessWarnings;
		},
		get pid() {
			return real === undefined ? 0 : real.pid;
		},
		// process.argv as it is when read: util.parseArgs reads a script's
		// arguments from it, and a script may replace it.
		get argv() {
			var argv = real === undefined ? undefined : real.argv;
			return argv !== null && typeof argv === 'object' ? argv : [];
		},
		get release() {
			var release = real === undefined ? undefined : real.release;
			return release !== null && typeof release === 'object' ? release : { __proto__: null, name: 'node' };
		},
		get features() {
			var features = real === undefined ? undefined : real.features;
			return features !== null && typeof features === 'object' ? features : objectCreate(null);
		},
		cwd: function cwd() {
			if (real !== undefined && typeof real.cwd === 'function') return real.cwd();
			return '/';
		},
		// The runtime's own function, as in Node, where the modules'
		// process.emitWarning is the one user code sees: createWarningObject
		// in internal/process/warning cuts the stack at it.
		get emitWarning() {
			var emitWarning = real === undefined ? undefined : real.emitWarning;
			return typeof emitWarning === 'function' ? emitWarning : function emitWarning() {};
		},
		// The runtime's process.nextTick as it is when called, as Node's
		// internals call their process's. The streams call it on every write
		// and read, so the function itself is returned, not a wrapper.
		get nextTick() {
			var nextTick = real === undefined ? undefined : real.nextTick;
			return typeof nextTick === 'function' ? nextTick : fallbackNextTick;
		},
		// The runtime's process.hrtime as it is when called, which the
		// timers of internal/util/debuglog read (console.time of a Console).
		get hrtime() {
			return real === undefined ? undefined : real.hrtime;
		},
		emit: function emit(...args) {
			if (real !== undefined && typeof real.emit === 'function') return reflectApply(real.emit, real, args);
			return false;
		},
		on: function on(...args) {
			if (real !== undefined && typeof real.on === 'function') reflectApply(real.on, real, args);
			return this;
		},
		removeListener: function removeListener(...args) {
			if (real !== undefined && typeof real.removeListener === 'function') reflectApply(real.removeListener, real, args);
			return this;
		},
		listenerCount: function listenerCount(...args) {
			if (real !== undefined && typeof real.listenerCount === 'function') return reflectApply(real.listenerCount, real, args);
			return 0;
		},
	};
}

utilBridge = {
	__proto__: null,
	types: types,
	load: loadInspectModule,
	isLoaded: function isLoaded() { return nodeModuleIsLoaded('internal/util/inspect'); },
	requireNode: requireNodeModule,
	isNodeLoaded: nodeModuleIsLoaded,
	isLoaderLoaded: function isLoaderLoaded() { return nodeLoaderReady; },
	captureStartupGlobals: captureStartupGlobals,
	markModuleNamespace: markModuleNamespace,
	whenNodeModuleLoads: whenNodeModuleLoads,
	provideNodeModule: provideNodeModule,
	nodeFsConstants: nodeFsConstants,
	nodeConstants: nodeConstants,
	primordialKeys: function primordialKeys() { ensureNodeLoader(); var keys = reflectOwnKeys(nodePrimordials); var out = []; for (var i = 0; i < keys.length; i++) if (typeof keys[i] === 'string') out[out.length] = keys[i]; return out; },
};
objectDefineProperty(globalObject, '__ramuneUtil', {
	__proto__: null,
	value: utilBridge,
	writable: false,
	enumerable: false,
	configurable: true,
});
})();

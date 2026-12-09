// SPDX-License-Identifier: MIT
// V8's stack trace API on Ekuma (https://v8.dev/docs/stack-trace-api):
// Error.captureStackTrace, Error.stackTraceLimit and Error.prepareStackTrace,
// which Node.js, Bun and Deno have and which libraries call (pg, mysql2 and
// depd among them). The script is a function that installs the API in the
// realm it was evaluated in; the runtime calls it for the realm of the
// Runtime and for each vm context.
//
// Ekuma records up to 16 calls for each error object it makes and formats
// them, after the name and message the error had when it was made, the
// first time Error.prototype.stack reads them. V8 records
// Error.stackTraceLimit calls (10 by default) and formats them the first
// time stack is read: Node's prepareStackTraceCallback (registered through
// setPrepareStackTraceCallback, as Node's bootstrap does) or, without one,
// Error.prepareStackTrace when it is a function, receives the error and an
// array of CallSite objects; otherwise the error's Error.prototype.toString
// line comes first, then a line for each call. Here the error's own stack
// accessor (Error.captureStackTrace) or Error.prototype.stack does that
// with the calls of Ekuma's trace, so a stack reads as V8's would, except:
// - an error made by the engine has the trace of when it was made, at most
//   16 calls, which the limit of when the stack is first read shortens;
// - Error.captureStackTrace leaves out the calls up to the innermost of
//   constructorOpt when constructorOpt is a constructor (Ekuma's
//   Reflect.construct leaves them out); for another function it matches
//   the names of the calls, as Ekuma's trace has no functions;
// - a CallSite knows only what a line of the trace says: getThis and
//   getFunction are undefined, getEvalOrigin, getEnclosingLineNumber,
//   getEnclosingColumnNumber and getPosition have no value, and isAsync is
//   false.
(function installStackTraceAPI(exposeHooks) {
'use strict';

var global = globalThis;
var ErrorCtor = global.Error;
var ErrorPrototype = ErrorCtor.prototype;
var TypeErrorCtor = global.TypeError;
var objectCreate = Object.create;
var objectDefineProperty = Object.defineProperty;
var objectGetOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
var objectGetPrototypeOf = Object.getPrototypeOf;
var objectIsExtensible = Object.isExtensible;
var objectHasOwnProperty = Object.prototype.hasOwnProperty;
var reflectApply = Reflect.apply;
var reflectConstruct = Reflect.construct;
var errorIsError = ErrorCtor.isError;
var errorToString = ErrorPrototype.toString;
var WeakMapCtor = WeakMap;
var weakMapGet = WeakMap.prototype.get;
var weakMapSet = WeakMap.prototype.set;
var weakMapHas = WeakMap.prototype.has;
var stringSplit = String.prototype.split;
var stringSlice = String.prototype.slice;
var stringIndexOf = String.prototype.indexOf;
var stringLastIndexOf = String.prototype.lastIndexOf;
var stringStartsWith = String.prototype.startsWith;
var stringEndsWith = String.prototype.endsWith;
var regExpExec = RegExp.prototype.exec;
var nativeStack = objectGetOwnPropertyDescriptor(ErrorPrototype, 'stack');
var nativeStackGetter = nativeStack.get;

function isObject(value) {
	return (typeof value === 'object' && value !== null) || typeof value === 'function';
}
function hasOwn(object, key) {
	return reflectApply(objectHasOwnProperty, object, [key]);
}
function setFunctionName(fn, name) {
	objectDefineProperty(fn, 'name', { __proto__: null, value: name, writable: false, enumerable: false, configurable: true });
	return fn;
}

// The trace Ekuma recorded for the error object error, as its stack getter
// formats it (undefined for an object that is not an error).
// positionMapper, which the runtime sets (setPositionMapper), maps the
// frames of a trace in the scripts it compiled (modules, TypeScript, the
// wrappers around them) back to their sources' lines and columns, which
// V8's frames show (sourcemap_runtime.go).
var positionMapper;
function rawStack(error) {
	var trace = reflectApply(nativeStackGetter, error, []);
	if (positionMapper !== undefined && typeof trace === 'string') trace = positionMapper(trace);
	return trace;
}

// The beginning of the script names of the runtime's stand-ins for native
// code (this script's name up to its last slash, node:internal/ramune/: this
// one, Object.assign's, the lazy graph of Node's internals and the Workers
// dispatcher), whose frames traces leave out as V8's leave out its
// built-ins. The first frame of the trace
// is this anonymous function's, `    at <script>:<line>:<column>`.
var ownLocation = (function () {
	var lines = reflectApply(stringSplit, rawStack(new ErrorCtor()), ['\n']);
	var location = lines.length > 1 ? reflectApply(stringSlice, lines[1], [7]) : '';
	var position = reflectApply(regExpExec, /:\d+:\d+$/, [location]);
	if (position === null) return undefined;
	var name = reflectApply(stringSlice, location, [0, position.index]);
	var slash = reflectApply(stringLastIndexOf, name, ['/']);
	return slash === -1 ? name + ':' : reflectApply(stringSlice, name, [0, slash + 1]);
})();
function isOwnFrame(text) {
	if (ownLocation === undefined) return false;
	return reflectApply(stringStartsWith, text, [ownLocation]) ||
		reflectApply(stringIndexOf, text, [' (' + ownLocation]) !== -1;
}

// The texts of the calls of a trace that Ekuma formatted: the lines at its
// end that begin with "    at ", without that, and without this script's.
function traceCalls(trace, keepOwn) {
	var calls = [];
	if (typeof trace !== 'string') return calls;
	var lines = reflectApply(stringSplit, trace, ['\n']);
	var first = lines.length;
	while (first > 1 && reflectApply(stringStartsWith, lines[first - 1], ['    at '])) first--;
	for (var i = first; i < lines.length; i++) {
		var text = reflectApply(stringSlice, lines[i], [7]);
		if (keepOwn || !isOwnFrame(text)) calls[calls.length] = text;
	}
	return calls;
}

// V8's GetStackTraceLimit: the number of calls a trace records, or -1 when
// Error.stackTraceLimit is not a number and no trace is recorded. The value
// is read as a data property, without running a getter.
function stackTraceLimit() {
	var value;
	for (var object = ErrorCtor; object !== null; object = objectGetPrototypeOf(object)) {
		var descriptor = objectGetOwnPropertyDescriptor(object, 'stackTraceLimit');
		if (descriptor === undefined) continue;
		if (hasOwn(descriptor, 'value')) value = descriptor.value;
		break;
	}
	if (typeof value !== 'number') return -1;
	// FastD2IChecked, then no less than 0.
	if (!(value >= -2147483648)) return 0;
	if (!(value <= 2147483647)) return 2147483647;
	value = value | 0;
	return value < 0 ? 0 : value;
}

// CallSite objects, which Error.prepareStackTrace and Node's
// prepareStackTraceCallback receive. Each knows what its line of the trace
// says.
var positionRegExp = /:(\d+):(\d+)$/;
var callSiteData = new WeakMapCtor();
function CallSite() {
	throw new TypeErrorCtor('Illegal constructor');
}
var CallSitePrototype = CallSite.prototype;
function parseCall(text) {
	var callee = null;
	var location = text;
	var open = reflectApply(stringIndexOf, text, [' (']);
	if (open !== -1 && reflectApply(stringEndsWith, text, [')'])) {
		callee = reflectApply(stringSlice, text, [0, open]);
		location = reflectApply(stringSlice, text, [open + 2, text.length - 1]);
	} else if (text !== '<anonymous>' && reflectApply(regExpExec, positionRegExp, [text]) === null) {
		// The call of a function of a script without a name.
		callee = text;
		location = null;
	}
	var call = {
		__proto__: null,
		text: text,
		functionName: null,
		typeName: null,
		methodName: null,
		fileName: null,
		lineNumber: null,
		columnNumber: null,
		isConstructor: false,
		isToplevel: true,
		isEval: false,
	};
	if (callee !== null) {
		if (reflectApply(stringStartsWith, callee, ['new '])) {
			call.functionName = reflectApply(stringSlice, callee, [4]);
			call.typeName = call.functionName;
			call.isConstructor = true;
			call.isToplevel = false;
		} else {
			var dot = reflectApply(stringIndexOf, callee, ['.']);
			if (dot !== -1) {
				call.typeName = reflectApply(stringSlice, callee, [0, dot]);
				call.functionName = reflectApply(stringSlice, callee, [dot + 1]);
				call.methodName = call.functionName;
				call.isToplevel = false;
			} else {
				call.functionName = callee;
			}
		}
		if (call.functionName === '<anonymous>') {
			call.functionName = null;
			call.methodName = null;
		}
	}
	if (location !== null && location !== '<anonymous>') {
		var position = reflectApply(regExpExec, positionRegExp, [location]);
		if (position !== null) {
			call.fileName = reflectApply(stringSlice, location, [0, position.index]);
			call.lineNumber = +position[1];
			call.columnNumber = +position[2];
		} else {
			call.fileName = location;
		}
	}
	// Eval code, and the code of a function that new Function made, which
	// V8 counts as eval code: V8 gives such calls no file name.
	if ((call.functionName === 'eval' && call.typeName === null && !call.isConstructor) ||
		(call.fileName === '<anonymous>' && call.lineNumber !== null)) {
		call.isEval = true;
		call.fileName = undefined;
	}
	return call;
}
function callOf(site) {
	var call = reflectApply(weakMapGet, callSiteData, [site]);
	if (call === undefined) throw new TypeErrorCtor('CallSite method called on an object that is not a CallSite');
	return call;
}
var callSiteMethods = [
	function getColumnNumber() { return callOf(this).columnNumber; },
	function getEnclosingColumnNumber() { callOf(this); return null; },
	function getEnclosingLineNumber() { callOf(this); return null; },
	function getEvalOrigin() { callOf(this); return undefined; },
	function getFileName() { return callOf(this).fileName; },
	function getFunction() { callOf(this); return undefined; },
	function getFunctionName() { return callOf(this).functionName; },
	function getLineNumber() { return callOf(this).lineNumber; },
	function getMethodName() { return callOf(this).methodName; },
	function getPosition() { callOf(this); return null; },
	function getPromiseIndex() { callOf(this); return null; },
	function getScriptNameOrSourceURL() { return callOf(this).fileName; },
	function getScriptHash() { callOf(this); return ''; },
	function getThis() { callOf(this); return undefined; },
	function getTypeName() { return callOf(this).typeName; },
	function isAsync() { callOf(this); return false; },
	function isConstructor() { return callOf(this).isConstructor; },
	function isEval() { return callOf(this).isEval; },
	function isNative() { callOf(this); return false; },
	function isPromiseAll() { callOf(this); return false; },
	function isToplevel() { return callOf(this).isToplevel; },
	function toString() { return callOf(this).text; },
];
for (var m = 0; m < callSiteMethods.length; m++) {
	objectDefineProperty(CallSitePrototype, callSiteMethods[m].name, {
		__proto__: null,
		value: callSiteMethods[m],
		writable: false,
		enumerable: false,
		configurable: false,
	});
}
function callSites(calls) {
	var sites = [];
	for (var i = 0; i < calls.length; i++) {
		var site = objectCreate(CallSitePrototype);
		reflectApply(weakMapSet, callSiteData, [site, parseCall(calls[i])]);
		sites[i] = site;
	}
	return sites;
}

// Formatting, as V8's ErrorUtils::FormatStackTrace: while a stack is being
// formatted, another is formatted without the callback or
// Error.prepareStackTrace.
var prepareStackTraceCallback;
var formatting = false;
function errorString(error) {
	try {
		return reflectApply(errorToString, error, []);
	} catch (exception) {
		try {
			return '<error: ' + reflectApply(errorToString, exception, []) + '>';
		} catch (again) {
			return '<error>';
		}
	}
}
function formatStack(error, calls) {
	if (!formatting) {
		if (prepareStackTraceCallback !== undefined) {
			formatting = true;
			try {
				return prepareStackTraceCallback(global, error, callSites(calls));
			} finally {
				formatting = false;
			}
		}
		var prepare = ErrorCtor.prepareStackTrace;
		if (typeof prepare === 'function') {
			formatting = true;
			try {
				return reflectApply(prepare, ErrorCtor, [error, callSites(calls)]);
			} finally {
				formatting = false;
			}
		}
	}
	var text = errorString(error);
	for (var i = 0; i < calls.length; i++) text += '\n    at ' + calls[i];
	return text;
}

// The stack of each object that Error.captureStackTrace was called on:
// the calls until it is first read, then the value it read as (or that was
// assigned to it).
var captured = new WeakMapCtor();
// The stack of each error object of the engine, once read or assigned.
var formattedErrors = new WeakMapCtor();

// The object whose stack a read of object's reads (V8's
// GetErrorStackProperty): the first of object and its prototypes that
// Error.captureStackTrace was called on or that is an error object.
function stackHolder(object) {
	for (var holder = object; holder !== null; holder = objectGetPrototypeOf(holder)) {
		if (reflectApply(weakMapHas, captured, [holder]) || errorIsError(holder)) return holder;
	}
	return null;
}
function readStack(object) {
	var holder = stackHolder(object);
	if (holder === null) return undefined;
	var record = reflectApply(weakMapGet, captured, [holder]);
	if (record !== undefined) {
		if (!record.formatted) {
			var value = formatStack(holder, record.calls);
			record.formatted = true;
			record.value = value;
			record.calls = undefined;
		}
		return record.value;
	}
	var formatted = reflectApply(weakMapGet, formattedErrors, [holder]);
	if (formatted !== undefined) return formatted.value;
	var limit = stackTraceLimit();
	var stack;
	if (limit >= 0) {
		var calls = traceCalls(rawStack(holder), false);
		if (calls.length > limit) calls.length = limit;
		stack = formatStack(holder, calls);
	}
	reflectApply(weakMapSet, formattedErrors, [holder, { __proto__: null, value: stack }]);
	return stack;
}
// Assigns value to the stack of the holder of object's, and reports
// whether there was one.
function writeStack(object, value) {
	var holder = stackHolder(object);
	if (holder === null) return false;
	var record = reflectApply(weakMapGet, captured, [holder]);
	if (record !== undefined) {
		record.formatted = true;
		record.value = value;
		record.calls = undefined;
	} else {
		reflectApply(weakMapSet, formattedErrors, [holder, { __proto__: null, value: value }]);
	}
	return true;
}

// The accessors that Error.captureStackTrace gives an object, which all such
// objects share, as V8's.
var capturedAccessor = {
	__proto__: null,
	get: setFunctionName(function () { return isObject(this) ? readStack(this) : undefined; }, ''),
	set: setFunctionName(function (value) { if (isObject(this)) writeStack(this, value); }, ''),
	enumerable: false,
	configurable: true,
};

function captureStackTrace(error, constructorOpt) {
	if (!isObject(error)) throw new TypeErrorCtor('invalid_argument');
	if (!objectIsExtensible(error)) throw new TypeErrorCtor('Cannot define property stack, object is not extensible');
	objectDefineProperty(error, 'stack', capturedAccessor);
	var record = { __proto__: null, calls: undefined, formatted: false, value: undefined };
	var limit = stackTraceLimit();
	if (limit < 0) {
		record.formatted = true;
	} else {
		var calls;
		var trace;
		if (typeof constructorOpt === 'function') {
			// Ekuma's error constructor leaves out the calls up to the
			// innermost call of new.target, when it is running.
			try {
				trace = rawStack(reflectConstruct(ErrorCtor, [], constructorOpt));
			} catch (notConstructor) {
				trace = undefined;
			}
		}
		if (trace !== undefined) {
			calls = traceCalls(trace, true);
			var first = 0;
			while (first < calls.length && reflectApply(stringEndsWith, calls[first], ['(<anonymous>)'])) first++;
			if (first < calls.length && isOwnFrame(calls[first])) {
				// constructorOpt is not running.
				calls = [];
			} else {
				calls = traceCalls(trace, false);
			}
		} else {
			calls = traceCalls(rawStack(new ErrorCtor()), false);
			if (typeof constructorOpt === 'function') {
				var nameDescriptor = objectGetOwnPropertyDescriptor(constructorOpt, 'name');
				var name = nameDescriptor !== undefined && hasOwn(nameDescriptor, 'value') ? nameDescriptor.value : undefined;
				var after = calls.length;
				if (typeof name === 'string' && name !== '') {
					for (var i = 0; i < calls.length; i++) {
						var call = parseCall(calls[i]);
						if (call.functionName === name) {
							after = i + 1;
							break;
						}
					}
				}
				var rest = [];
				for (var j = after; j < calls.length; j++) rest[rest.length] = calls[j];
				calls = rest;
			}
		}
		if (calls.length > limit) calls.length = limit;
		record.calls = calls;
	}
	reflectApply(weakMapSet, captured, [error, record]);
}

objectDefineProperty(ErrorCtor, 'captureStackTrace', {
	__proto__: null,
	value: captureStackTrace,
	writable: true,
	enumerable: false,
	configurable: true,
});
if (objectGetOwnPropertyDescriptor(ErrorCtor, 'stackTraceLimit') === undefined) {
	objectDefineProperty(ErrorCtor, 'stackTraceLimit', {
		__proto__: null,
		value: 10,
		writable: true,
		enumerable: true,
		configurable: true,
	});
}

// Error.prototype.stack, Ekuma's accessor, reads and assigns as V8's own
// stack accessor of an error object does.
function getStack() {
	if (!isObject(this)) throw new TypeErrorCtor('Error.prototype.stack getter called on non-object');
	return readStack(this);
}
function setStack(value) {
	if (!isObject(this)) throw new TypeErrorCtor('Error.prototype.stack setter called on non-object');
	// V8's error objects have the accessors of Error.captureStackTrace as
	// their own stack property, so the stack stays theirs whatever their
	// prototype becomes. Ekuma's have none: an error that one is assigned to
	// gets them.
	if (errorIsError(this) && !reflectApply(weakMapHas, captured, [this]) &&
		objectGetOwnPropertyDescriptor(this, 'stack') === undefined && objectIsExtensible(this)) {
		objectDefineProperty(this, 'stack', capturedAccessor);
	}
	if (writeStack(this, value)) return;
	// Neither this nor its prototypes have a stack: V8 has no
	// Error.prototype.stack, so the assignment makes a property of this.
	if (this === ErrorPrototype) throw new TypeErrorCtor("cannot assign to read only property 'stack'");
	objectDefineProperty(this, 'stack', { __proto__: null, value: value, writable: true, enumerable: true, configurable: true });
}
objectDefineProperty(ErrorPrototype, 'stack', {
	__proto__: null,
	get: setFunctionName(getStack, 'get stack'),
	set: setFunctionName(setStack, 'set stack'),
	enumerable: false,
	configurable: true,
});

if (exposeHooks) {
	// For the runtime's own JavaScript, which takes them when it starts
	// (inspect_shims.js, console_runtime.js, nodecompat.go): Ekuma's trace
	// of an error, Node's prepareStackTraceCallback
	// (internalBinding('errors')), and the mapper of transformed scripts'
	// positions.
	objectDefineProperty(global, '__ramuneStackTrace', {
		__proto__: null,
		value: {
			__proto__: null,
			rawStack: rawStack,
			setPrepareStackTraceCallback: function setPrepareStackTraceCallback(callback) {
				prepareStackTraceCallback = typeof callback === 'function' ? callback : undefined;
			},
			setPositionMapper: function setPositionMapper(mapper) {
				positionMapper = typeof mapper === 'function' ? mapper : undefined;
			},
		},
		writable: true,
		enumerable: false,
		configurable: true,
	});
}
})

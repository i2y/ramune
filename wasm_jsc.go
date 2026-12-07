//go:build !ekuma

package ramune

// installWebAssemblyTasks replaces JavaScriptCore's WebAssembly.compile and
// WebAssembly.instantiate. JavaScriptCore settles their promises from its run
// loop, which the thread Ramune runs the engine on does not run, so they never
// settle. The replacements follow the JS API's algorithms with the synchronous
// Module and Instance constructors, in tasks of Ramune's event loop, which
// keeps running while one is queued. It runs after installEventLoop.
func (r *Runtime) installWebAssemblyTasks() error {
	return r.execLocked(wasmTasksJSSource)
}

const wasmTasksJSSource = `(function() {
'use strict';
if (typeof WebAssembly !== 'object' || WebAssembly === null) return;
// https://webassembly.github.io/spec/js-api/#webassembly-namespace
var Module = WebAssembly.Module;
var Instance = WebAssembly.Instance;
var moduleImports = Module.imports;
var queueTask = globalThis.__eventLoop.queueTask;
var PromiseConstructor = Promise;
var promiseThen = Promise.prototype.then;
var call = Function.prototype.call.bind(Function.prototype.call);
var objectCreate = Object.create;
var defineProperty = Object.defineProperty;
var isView = ArrayBuffer.isView;
var Uint8ArrayConstructor = Uint8Array;
var uint8ArraySlice = Uint8Array.prototype.slice;
function getter(object, name) {
	return Object.getOwnPropertyDescriptor(object, name).get;
}
var arrayBufferByteLength = getter(ArrayBuffer.prototype, 'byteLength');
var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
var typedArrayBuffer = getter(typedArrayPrototype, 'buffer');
var typedArrayByteOffset = getter(typedArrayPrototype, 'byteOffset');
var typedArrayByteLength = getter(typedArrayPrototype, 'byteLength');
var dataViewBuffer = getter(DataView.prototype, 'buffer');
var dataViewByteOffset = getter(DataView.prototype, 'byteOffset');
var dataViewByteLength = getter(DataView.prototype, 'byteLength');

function isObject(value) {
	return (typeof value === 'object' && value !== null) || typeof value === 'function';
}
function rejected(error) {
	return new PromiseConstructor(function(resolve, reject) { reject(error); });
}
// The byteLength getter is the ArrayBuffer brand check. NodeCompat's
// SharedArrayBuffers (sharedbuf_jsc.go) pass it, as they pass the checks of
// the engine's own WebAssembly.Module and validate, and as V8 takes views on
// SharedArrayBuffers.
function isArrayBuffer(value) {
	try {
		call(arrayBufferByteLength, value);
		return true;
	} catch (e) {
		return false;
	}
}
function isDetached(buffer) {
	try {
		new Uint8ArrayConstructor(buffer, 0, 0);
		return false;
	} catch (e) {
		return true;
	}
}
// https://webidl.spec.whatwg.org/#dfn-get-buffer-source-copy
function copyBufferSource(source) {
	var buffer, offset, length;
	if (isArrayBuffer(source)) {
		buffer = source;
		if (isDetached(buffer)) return new Uint8ArrayConstructor(0);
		offset = 0;
		length = call(arrayBufferByteLength, buffer);
	} else if (isView(source)) {
		var typedArray = true;
		try { buffer = call(typedArrayBuffer, source); } catch (e) { typedArray = false; }
		if (!typedArray) buffer = call(dataViewBuffer, source);
		if (!isArrayBuffer(buffer)) throw new TypeError('Argument 1 must be a BufferSource');
		if (isDetached(buffer)) return new Uint8ArrayConstructor(0);
		offset = call(typedArray ? typedArrayByteOffset : dataViewByteOffset, source);
		length = call(typedArray ? typedArrayByteLength : dataViewByteLength, source);
	} else {
		throw new TypeError('Argument 1 must be a BufferSource');
	}
	return call(uint8ArraySlice, new Uint8ArrayConstructor(buffer, offset, length));
}
// The Module.imports brand check.
function isModule(value) {
	try {
		call(moduleImports, Module, value);
		return true;
	} catch (e) {
		return false;
	}
}

// https://webassembly.github.io/spec/js-api/#asynchronously-compile-a-webassembly-module
function asyncCompile(bytes) {
	return new PromiseConstructor(function(resolve, reject) {
		queueTask(function() {
			var module;
			try { module = new Module(bytes); } catch (e) { reject(e); return; }
			resolve(module);
		});
	});
}

// Read the imports makes its Gets when instantiation starts, and the
// constructor makes them again when the task runs. The object this returns
// answers the constructor's Gets with the values read now, each import its
// own, so no getter of the script's runs twice or late.
// https://webassembly.github.io/spec/js-api/#read-the-imports
function readImports(module, importObject) {
	var imports = call(moduleImports, Module, module);
	if (imports.length !== 0 && importObject === undefined) throw new TypeError('imports argument must be present and must be an object');
	var replay = objectCreate(null);
	var queues = objectCreate(null);
	for (var i = 0; i < imports.length; i++) {
		var moduleName = imports[i].module, componentName = imports[i].name;
		var o = importObject[moduleName];
		if (!isObject(o)) throw new TypeError('import object field "' + moduleName + '" is not an Object');
		var v = o[componentName];
		var namespace = replay[moduleName];
		if (namespace === undefined) namespace = replay[moduleName] = objectCreate(null);
		var key = moduleName + '\u0000' + componentName;
		var queue = queues[key];
		if (queue === undefined) {
			queue = queues[key] = [];
			defineProperty(namespace, componentName, {
				get: (function(values) {
					return function() { return values.length > 1 ? values.shift() : values[0]; };
				})(queue),
				enumerable: true, configurable: true
			});
		}
		queue.push(v);
	}
	return replay;
}

// https://webassembly.github.io/spec/js-api/#asynchronously-instantiate-a-webassembly-module
function asyncInstantiate(module, importObject) {
	var imports;
	try { imports = readImports(module, importObject); } catch (e) { return rejected(e); }
	return new PromiseConstructor(function(resolve, reject) {
		queueTask(function() {
			var instance;
			try { instance = new Instance(module, imports); } catch (e) { reject(e); return; }
			resolve(instance);
		});
	});
}

// https://webassembly.github.io/spec/js-api/#instantiate-a-promise-of-a-module
function instantiatePromiseOfModule(promiseOfModule, importObject) {
	return call(promiseThen, promiseOfModule, function(module) {
		return call(promiseThen, asyncInstantiate(module, importObject), function(instance) {
			return { module: module, instance: instance };
		});
	});
}

// Method definitions, so that like the operations they replace they are no
// constructors. instantiate takes importObject from arguments so that its
// length is 1, as the operation's is.
var operations = {
	compile(bytes) {
		var stableBytes;
		try { stableBytes = copyBufferSource(bytes); } catch (e) { return rejected(e); }
		return asyncCompile(stableBytes);
	},
	instantiate(source) {
		var importObject = arguments[1];
		if (importObject !== undefined && !isObject(importObject)) {
			return rejected(new TypeError('Argument 2 must be an object'));
		}
		if (isModule(source)) return asyncInstantiate(source, importObject);
		var stableBytes;
		try { stableBytes = copyBufferSource(source); } catch (e) { return rejected(e); }
		return instantiatePromiseOfModule(asyncCompile(stableBytes), importObject);
	}
};
['compile', 'instantiate'].forEach(function(name) {
	defineProperty(WebAssembly, name, { value: operations[name], writable: true, enumerable: true, configurable: true });
});
})();`

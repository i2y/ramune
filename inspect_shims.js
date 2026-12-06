// SPDX-License-Identifier: MIT
// Internal-module and primordials shims for Node.js's util.inspect port.
// Copyright Node.js contributors. All rights reserved.

(function () {
'use strict';

// Capture the intrinsics before any user code runs. The helper shape follows
// Node's internal/per_context/primordials.js, reduced to the intrinsics used
// by util.inspect and these shims.
var globalObject = globalThis;
var reflectDefineProperty = Reflect.defineProperty;
var reflectGetOwnPropertyDescriptor = Reflect.getOwnPropertyDescriptor;
var reflectOwnKeys = Reflect.ownKeys;
var reflectGetPrototypeOf = Reflect.getPrototypeOf;
var reflectApply = Reflect.apply;
var reflectConstruct = Reflect.construct;
var functionPrototype = Function.prototype;
var functionBind = functionPrototype.bind;
var functionCall = functionPrototype.call;
var functionApply = functionPrototype.apply;
var uncurryThis = functionBind.bind(functionCall);
var applyBind = functionBind.bind(functionApply);
var objectDefineProperty = Object.defineProperty;
var objectSetPrototypeOf = Object.setPrototypeOf;
var objectFreeze = Object.freeze;
var objectCreate = Object.create;
var primordials = objectCreate(null);

function getNewKey(key) {
  if (typeof key === 'symbol') {
    var description = key.description || '';
    if (description.length < 8) return description;
    return 'Symbol' + description[7].toUpperCase() + description.slice(8);
  }
  return key.length === 0 ? key : key[0].toUpperCase() + key.slice(1);
}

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

function copyPropsRenamed(src, dest, prefix) {
  var keys = reflectOwnKeys(src);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    var newKey = getNewKey(key);
    var descriptor = reflectGetOwnPropertyDescriptor(src, key);
    if (descriptor === undefined) continue;
    if ('get' in descriptor) {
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
          value: applyBind(descriptor.value, src),
          writable: true,
          enumerable: false,
          configurable: true,
        });
      }
    }
  }
}

function copyPropsRenamedBound(src, dest, prefix) {
  var keys = reflectOwnKeys(src);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    var newKey = getNewKey(key);
    var descriptor = reflectGetOwnPropertyDescriptor(src, key);
    if (descriptor === undefined) continue;
    if ('get' in descriptor) {
      copyAccessor(dest, prefix, newKey, descriptor);
    } else {
      var value = descriptor.value;
      if (typeof value === 'function') value = functionBind.call(value, src);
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
          value: applyBind(descriptor.value, src),
          writable: true,
          enumerable: false,
          configurable: true,
        });
      }
    }
  }
}

function copyPrototype(src, dest, prefix) {
  var keys = reflectOwnKeys(src);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    var newKey = getNewKey(key);
    var descriptor = reflectGetOwnPropertyDescriptor(src, key);
    if (descriptor === undefined) continue;
    if ('get' in descriptor) {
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
  }
}

primordials.globalThis = globalObject;

var namespaces = ['JSON', 'Math', 'Reflect'];
for (var ni = 0; ni < namespaces.length; ni++) {
  copyPropsRenamed(globalObject[namespaces[ni]], primordials, namespaces[ni]);
}

var intrinsicNames = [
  'AggregateError', 'Array', 'ArrayBuffer', 'BigInt', 'Boolean', 'DataView',
  'Date', 'Error', 'Function', 'Map', 'Number', 'Object', 'RangeError',
  'RegExp', 'Set', 'SharedArrayBuffer', 'String', 'Symbol', 'TypeError',
  'Uint8Array', 'WeakMap', 'WeakSet',
];
for (var ii = 0; ii < intrinsicNames.length; ii++) {
  var intrinsicName = intrinsicNames[ii];
  var original = globalObject[intrinsicName];
  if (typeof original !== 'function') continue;
  primordials[intrinsicName] = original;
  copyPropsRenamed(original, primordials, intrinsicName);
  copyPrototype(original.prototype, primordials, intrinsicName + 'Prototype');
}

if (typeof Promise === 'function') {
  primordials.Promise = Promise;
  copyPropsRenamedBound(Promise, primordials, 'Promise');
  copyPrototype(Promise.prototype, primordials, 'PromisePrototype');
}

if (typeof Uint8Array === 'function') {
  var typedArrayOriginal = reflectGetPrototypeOf(Uint8Array);
  primordials.TypedArray = typedArrayOriginal;
  copyPrototype(typedArrayOriginal, primordials, 'TypedArray');
  copyPrototype(typedArrayOriginal.prototype, primordials, 'TypedArrayPrototype');
}

// Iterator prototypes needed for makeSafe's safe iterators.
function installIteratorPrototype(name, iterator) {
  if (iterator === undefined || iterator === null) return;
  var proto = reflectGetPrototypeOf(iterator);
  if (proto === undefined || proto === null) return;
  primordials[name] = proto;
  copyPrototype(proto, primordials, name);
}
installIteratorPrototype('ArrayIteratorPrototype', primordials.ArrayPrototypeSymbolIterator ? primordials.ArrayPrototypeSymbolIterator([]) : undefined);
installIteratorPrototype('MapIteratorPrototype', typeof Map === 'function' ? new Map()[Symbol.iterator]() : undefined);
installIteratorPrototype('SetIteratorPrototype', typeof Set === 'function' ? new Set()[Symbol.iterator]() : undefined);
installIteratorPrototype('StringIteratorPrototype', primordials.StringPrototypeSymbolIterator ? primordials.StringPrototypeSymbolIterator('') : undefined);

function createSafeIterator(factory, next) {
  class SafeIterator {
    constructor(iterable) {
      this._iterator = factory(iterable);
    }
    next() {
      return next(this._iterator);
    }
    [Symbol.iterator]() {
      return this;
    }
  }
  objectSetPrototypeOf(SafeIterator.prototype, null);
  objectFreeze(SafeIterator.prototype);
  objectFreeze(SafeIterator);
  return SafeIterator;
}

primordials.SafeStringIterator = createSafeIterator(
  primordials.StringPrototypeSymbolIterator,
  primordials.StringIteratorPrototypeNext,
);

function copyProps(src, dest) {
  var keys = reflectOwnKeys(src);
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    if (!reflectGetOwnPropertyDescriptor(dest, key)) {
      objectDefineProperty(dest, key, reflectGetOwnPropertyDescriptor(src, key));
    }
  }
}

function makeSafe(unsafe, safe, next) {
  if (next) {
    var dummy = new unsafe();
    var keys = reflectOwnKeys(unsafe.prototype);
    for (var i = 0; i < keys.length; i++) {
      var key = keys[i];
      if (!reflectGetOwnPropertyDescriptor(safe.prototype, key)) {
        var descriptor = reflectGetOwnPropertyDescriptor(unsafe.prototype, key);
        if (descriptor !== undefined &&
            typeof descriptor.value === 'function' &&
            descriptor.value.length === 0) {
          var trial;
          try { trial = functionCall.call(descriptor.value, dummy); } catch (e) { trial = undefined; }
          if (trial !== undefined && trial !== null && trial.next === next) {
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
        if (descriptor !== undefined) objectDefineProperty(safe.prototype, key, descriptor);
      }
    }
  } else {
    copyProps(unsafe.prototype, safe.prototype);
  }
  copyProps(unsafe, safe);
  objectSetPrototypeOf(safe.prototype, null);
  objectFreeze(safe.prototype);
  objectFreeze(safe);
  return safe;
}

primordials.SafeMap = makeSafe(
  Map,
  class SafeMap extends Map {},
  primordials.MapIteratorPrototypeNext,
);
primordials.SafeSet = makeSafe(
  Set,
  class SafeSet extends Set {},
  primordials.SetIteratorPrototypeNext,
);

objectSetPrototypeOf(primordials, null);
objectFreeze(primordials);

// The console hooks install this marker immediately before the shims. Capture
// it here; inspect_node.js reads and deletes the global marker once at module
// installation time.
var consoleBackend = globalObject.__go_console_backend;
var inspectPromiseHook = globalObject.__go_inspect_promise;

var ArrayIsArray = primordials.ArrayIsArray;
var ArrayPrototypeJoin = primordials.ArrayPrototypeJoin;
var ArrayPrototypeSlice = primordials.ArrayPrototypeSlice;
var ArrayPrototypePush = primordials.ArrayPrototypePush;
var ArrayPrototypeIncludes = primordials.ArrayPrototypeIncludes;
var ArrayPrototypeIndexOf = primordials.ArrayPrototypeIndexOf;
var ArrayPrototypeSplice = primordials.ArrayPrototypeSplice;
var ErrorPrototypeToString = primordials.ErrorPrototypeToString;
var FunctionPrototypeSymbolHasInstance = primordials.FunctionPrototypeSymbolHasInstance;
var JSONStringify = primordials.JSONStringify;
var ObjectPrototypeToString = primordials.ObjectPrototypeToString;
var ObjectPrototypePropertyIsEnumerable = primordials.ObjectPrototypePropertyIsEnumerable;
var RegExpPrototypeExec = primordials.RegExpPrototypeExec;
var RegExpPrototypeGetSource = primordials.RegExpPrototypeGetSource;
var RegExpPrototypeSymbolReplace = primordials.RegExpPrototypeSymbolReplace;
var StringPrototypeEndsWith = primordials.StringPrototypeEndsWith;
var StringPrototypeIncludes = primordials.StringPrototypeIncludes;
var StringPrototypeIndexOf = primordials.StringPrototypeIndexOf;
var StringPrototypeSlice = primordials.StringPrototypeSlice;
var StringPrototypeToLowerCase = primordials.StringPrototypeToLowerCase;
var StringPrototypeToUpperCase = primordials.StringPrototypeToUpperCase;
var SymbolIterator = primordials.SymbolIterator;
var SymbolToStringTag = primordials.SymbolToStringTag;
var TypedArrayPrototypeGetSymbolToStringTag = primordials.TypedArrayPrototypeGetSymbolToStringTag;

function tryBrand(fn, value) {
  try {
    fn(value);
    return true;
  } catch (e) {
    return false;
  }
}

var weakBrandKey = {};
function isMap(value) {
  return tryBrand(primordials.MapPrototypeGetSize, value);
}
function isSet(value) {
  return tryBrand(primordials.SetPrototypeGetSize, value);
}
function isWeakMap(value) {
  return tryBrand(function (v) { primordials.WeakMapPrototypeHas(v, weakBrandKey); }, value);
}
function isWeakSet(value) {
  return tryBrand(function (v) { primordials.WeakSetPrototypeHas(v, weakBrandKey); }, value);
}
function isDate(value) {
  return tryBrand(primordials.DatePrototypeGetTime, value);
}
function isRegExp(value) {
  return tryBrand(primordials.RegExpPrototypeGetSource, value);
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
function isDataView(value) {
  return tryBrand(primordials.DataViewPrototypeGetBuffer, value);
}
function isArrayBuffer(value) {
  return tryBrand(primordials.ArrayBufferPrototypeGetByteLength, value);
}
var sharedArrayBufferGetByteLength;
if (typeof SharedArrayBuffer === 'function') {
  var sharedByteLengthDescriptor = reflectGetOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength');
  if (sharedByteLengthDescriptor && sharedByteLengthDescriptor.get) {
    sharedArrayBufferGetByteLength = uncurryThis(sharedByteLengthDescriptor.get);
  }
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
function isArrayBufferView(value) {
  return primordials.ArrayBufferIsView(value);
}
function objectBoxBrand(fn, value) {
  return typeof value === 'object' && value !== null && tryBrand(fn, value);
}
function isNumberObject(value) {
  return objectBoxBrand(primordials.NumberPrototypeValueOf, value);
}
function isStringObject(value) {
  return objectBoxBrand(primordials.StringPrototypeValueOf, value);
}
function isBooleanObject(value) {
  return objectBoxBrand(primordials.BooleanPrototypeValueOf, value);
}
function isBigIntObject(value) {
  return objectBoxBrand(primordials.BigIntPrototypeValueOf, value);
}
function isSymbolObject(value) {
  return objectBoxBrand(primordials.SymbolPrototypeValueOf, value);
}
function isBoxedPrimitive(value) {
  return isNumberObject(value) || isStringObject(value) || isBooleanObject(value) ||
    isBigIntObject(value) || isSymbolObject(value);
}
function isArgumentsObject(value) {
  if (ObjectPrototypeToString(value) !== '[object Arguments]') return false;
  var tag;
  try { tag = value[SymbolToStringTag]; } catch (e) { return true; }
  return typeof tag !== 'string';
}
var errorIsError = primordials.ErrorIsError;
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
    return proto === null ? undefined : proto[SymbolToStringTag];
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
var FunctionPrototypeToString = primordials.FunctionPrototypeToString;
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
    RegExpPrototypeExec(arrayIndexRegExp, key) !== null &&
    Number(key) < 4294967295;
}
function getOwnNonIndexProperties(obj, filter) {
  var keys = reflectOwnKeys(obj);
  var out = [];
  for (var i = 0; i < keys.length; i++) {
    var key = keys[i];
    if (isArrayIndexKey(key)) continue;
    if (filter === 2 && !ObjectPrototypePropertyIsEnumerable(obj, key)) continue;
    ArrayPrototypePush(out, key);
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

var utilBinding = {
  __proto__: null,
  constants: {
    __proto__: null,
    ALL_PROPERTIES: 0,
    ONLY_ENUMERABLE: 2,
    kPending: 0,
    kFulfilled: 1,
    kRejected: 2,
  },
  getOwnNonIndexProperties: getOwnNonIndexProperties,
  getPromiseDetails: getPromiseDetails,
  getProxyDetails: function getProxyDetails() { return undefined; },
  previewEntries: function previewEntries() {
    throw new Error('previewEntries is not available in Ramune');
  },
  getConstructorName: internalGetConstructorName,
  getExternalValue: function getExternalValue() {
    throw new Error('getExternalValue is not available in Ramune');
  },
};
var configBinding = { __proto__: null, hasIntl: false };

function internalBinding(name) {
  if (name === 'util') return utilBinding;
  if (name === 'config') return configBinding;
  throw new Error('Unknown internal binding: ' + name);
}

var colorRegExp = /\u001b\[\d\d?m/g;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
function removeColors(str) {
  return RegExpPrototypeSymbolReplace(colorRegExp, str, '');
}
function utilIsError(e) {
  return isNativeError(e) || FunctionPrototypeSymbolHasInstance(Error, e);
}
function join(output, separator) {
  var str = '';
  if (output.length !== 0) {
    var lastIndex = output.length - 1;
    for (var i = 0; i < lastIndex; i++) {
      str += output[i];
      str += separator;
    }
    str += output[lastIndex];
  }
  return str;
}
var internalUtil = {
  __proto__: null,
  customInspectSymbol: customInspectSymbol,
  isError: utilIsError,
  join: join,
  removeColors: removeColors,
};

var maxStackErrorName;
var maxStackErrorMessage;
function isStackOverflowError(err) {
  if (maxStackErrorMessage === undefined) {
    try {
      function overflowStack() { overflowStack(); }
      overflowStack();
    } catch (overflow) {
      maxStackErrorMessage = overflow.message;
      maxStackErrorName = overflow.name;
    }
  }
  return err && err.name === maxStackErrorName && err.message === maxStackErrorMessage;
}
var internalErrors = {
  __proto__: null,
  isStackOverflowError: isStackOverflowError,
};

function internalAssertionError(message) {
  var suffix = 'This is caused by either a bug in Node.js or incorrect usage of Node.js internals.\n' +
    'Please open an issue with this stack trace at https://github.com/nodejs/node/issues\n';
  var err = new Error(message === undefined ? suffix : message + '\n' + suffix);
  err.code = 'ERR_INTERNAL_ASSERTION';
  return err;
}
function assert(value, message) {
  if (!value) throw internalAssertionError(message);
}
assert.fail = function fail(message) {
  throw internalAssertionError(message);
};

function lazyInspect(value, options) {
  var inspect = moduleObject.exports && moduleObject.exports.inspect;
  if (typeof inspect === 'function') return inspect(value, options);
  return ObjectPrototypeToString(value);
}
function determineSpecificType(value) {
  if (value === null) return 'null';
  if (value === undefined) return 'undefined';
  var type = typeof value;
  if (type === 'bigint') return 'type bigint (' + value + 'n)';
  if (type === 'number') {
    if (value === 0) return 1 / value === -Infinity ? 'type number (-0)' : 'type number (0)';
    if (value !== value) return 'type number (NaN)';
    if (value === Infinity) return 'type number (Infinity)';
    if (value === -Infinity) return 'type number (-Infinity)';
    return 'type number (' + value + ')';
  }
  if (type === 'boolean') return value ? 'type boolean (true)' : 'type boolean (false)';
  if (type === 'symbol') return 'type symbol (' + String(value) + ')';
  if (type === 'function') return 'function ' + value.name;
  if (type === 'object') {
    var constructor = value.constructor;
    var name = constructor === undefined || constructor === null ? undefined : constructor.name;
    if (typeof name === 'string' && name !== '') return 'an instance of ' + name;
    return '' + lazyInspect(value, { depth: -1 });
  }
  if (type === 'string') {
    if (value.length > 28) value = StringPrototypeSlice(value, 0, 25) + '...';
    if (StringPrototypeIndexOf(value, "'") === -1) return "type string ('" + value + "')";
    return 'type string (' + JSONStringify(value) + ')';
  }
  var inspected = lazyInspect(value, { colors: false });
  if (inspected.length > 28) inspected = StringPrototypeSlice(inspected, 0, 25) + '...';
  return 'type ' + type + ' (' + inspected + ')';
}
function formatList(array, type) {
  if (type === undefined) type = 'and';
  switch (array.length) {
    case 0: return '';
    case 1: return '' + array[0];
    case 2: return array[0] + ' ' + type + ' ' + array[1];
    case 3: return array[0] + ', ' + array[1] + ', ' + type + ' ' + array[2];
    default:
      return ArrayPrototypeJoin(ArrayPrototypeSlice(array, 0, -1), ', ') + ', ' + type + ' ' + array[array.length - 1];
  }
}
var invalidArgTypes = ['string', 'function', 'number', 'object', 'Function', 'Object', 'boolean', 'bigint', 'symbol'];
var classRegExp = /^[A-Z][a-zA-Z0-9]*$/;
function invalidArgTypeMessage(name, expected, actual) {
  if (!ArrayIsArray(expected)) expected = [expected];
  var msg = 'The ';
  if (StringPrototypeEndsWith(name, ' argument')) msg += name + ' ';
  else {
    var type = StringPrototypeIncludes(name, '.') ? 'property' : 'argument';
    msg += '"' + name + '" ' + type + ' ';
  }
  msg += 'must be ';
  var expectedTypes = [];
  var instances = [];
  var other = [];
  for (var i = 0; i < expected.length; i++) {
    var value = expected[i];
    if (ArrayPrototypeIncludes(invalidArgTypes, value)) ArrayPrototypePush(expectedTypes, StringPrototypeToLowerCase(value));
    else if (RegExpPrototypeExec(classRegExp, value) !== null) ArrayPrototypePush(instances, value);
    else ArrayPrototypePush(other, value);
  }
  if (instances.length > 0) {
    var pos = ArrayPrototypeIndexOf(expectedTypes, 'object');
    if (pos !== -1) {
      ArrayPrototypeSplice(expectedTypes, pos, 1);
      ArrayPrototypePush(instances, 'Object');
    }
  }
  if (expectedTypes.length > 0) {
    msg += (expectedTypes.length > 1 ? 'one of type ' : 'of type ') + formatList(expectedTypes, 'or');
    if (instances.length > 0 || other.length > 0) msg += ' or ';
  }
  if (instances.length > 0) {
    msg += 'an instance of ' + formatList(instances, 'or');
    if (other.length > 0) msg += ' or ';
  }
  if (other.length > 0) {
    if (other.length > 1) msg += 'one of ' + formatList(other, 'or');
    else {
      if (StringPrototypeToLowerCase(other[0]) !== other[0]) msg += 'an ';
      msg += other[0];
    }
  }
  msg += '. Received ' + determineSpecificType(actual);
  return msg;
}
function makeInvalidArgType(name, expected, actual) {
  var err = new TypeError(invalidArgTypeMessage(name, expected, actual));
  err.code = 'ERR_INVALID_ARG_TYPE';
  return err;
}
var kValidateObjectAllowNullable = 1 << 0;
var kValidateObjectAllowArray = 1 << 1;
var kValidateObjectAllowFunction = 1 << 2;
function validateObject(value, name, options) {
  if (options === undefined) options = 0;
  if (options === 0) {
    if (value === null || ArrayIsArray(value) || typeof value !== 'object') {
      throw makeInvalidArgType(name, 'Object', value);
    }
    return;
  }
  if ((kValidateObjectAllowNullable & options) === 0 && value === null) {
    throw makeInvalidArgType(name, 'Object', value);
  }
  if ((kValidateObjectAllowArray & options) === 0 && ArrayIsArray(value)) {
    throw makeInvalidArgType(name, 'Object', value);
  }
  var throwOnFunction = (kValidateObjectAllowFunction & options) === 0;
  var typeofValue = typeof value;
  if (typeofValue !== 'object' && (throwOnFunction || typeofValue !== 'function')) {
    throw makeInvalidArgType(name, 'Object', value);
  }
}
function validateString(value, name) {
  if (typeof value !== 'string') throw makeInvalidArgType(name, 'string', value);
}
var internalValidators = {
  __proto__: null,
  validateObject: validateObject,
  validateString: validateString,
  kValidateObjectAllowArray: kValidateObjectAllowArray,
};

var hexTable = new Array(256);
for (var hexI = 0; hexI < 256; hexI++) hexTable[hexI] = (hexI < 16 ? '0' : '') + hexI.toString(16);
function hexSlice(buf, start, end) {
  var len = buf.length;
  if (!start || start < 0) start = 0;
  if (!end || end < 0 || end > len) end = len;
  var out = '';
  for (var i = start; i < end; i++) out += hexTable[buf[i]];
  return out;
}
var internalBuffer = { __proto__: null, hexSlice: hexSlice };

var encodeURIFunction = encodeURI;
function encodeFilePath(path) {
  var encoded = encodeURIFunction(path);
  encoded = RegExpPrototypeSymbolReplace(/%/g, encoded, '%25');
  encoded = RegExpPrototypeSymbolReplace(/\?/g, encoded, '%3F');
  encoded = RegExpPrototypeSymbolReplace(/#/g, encoded, '%23');
  encoded = RegExpPrototypeSymbolReplace(/\n/g, encoded, '%0A');
  encoded = RegExpPrototypeSymbolReplace(/\r/g, encoded, '%0D');
  encoded = RegExpPrototypeSymbolReplace(/\t/g, encoded, '%09');
  return encoded;
}
function pathToFileURL(path) {
  var resolved = String(path);
  if (resolved[0] !== '/') resolved = '/' + resolved;
  return { href: 'file://' + encodeFilePath(resolved) };
}
function isURLInstance(value) {
  var urlConstructor = globalObject.URL;
  return typeof urlConstructor === 'function' && value instanceof urlConstructor;
}
var internalURL = {
  __proto__: null,
  pathToFileURL: pathToFileURL,
  isURLInstance: isURLInstance,
};

var builtinModuleNames = new Set([
 "_http_agent",
 "_http_client",
 "_http_common",
 "_http_incoming",
 "_http_outgoing",
 "_http_server",
 "_tls_common",
 "_tls_wrap",
 "assert",
 "assert/strict",
 "async_hooks",
 "buffer",
 "child_process",
 "cluster",
 "console",
 "constants",
 "crypto",
 "dgram",
 "diagnostics_channel",
 "dns",
 "dns/promises",
 "domain",
 "events",
 "fs",
 "fs/promises",
 "http",
 "http2",
 "https",
 "inspector",
 "inspector/promises",
 "module",
 "net",
 "os",
 "path",
 "path/posix",
 "path/win32",
 "perf_hooks",
 "process",
 "punycode",
 "querystring",
 "readline",
 "readline/promises",
 "repl",
 "stream",
 "stream/consumers",
 "stream/promises",
 "stream/web",
 "string_decoder",
 "sys",
 "timers",
 "timers/promises",
 "tls",
 "trace_events",
 "tty",
 "url",
 "util",
 "util/types",
 "v8",
 "vm",
 "wasi",
 "worker_threads",
 "zlib",
 "internal/abort_controller",
 "internal/assert",
 "internal/assert/assertion_error",
 "internal/assert/myers_diff",
 "internal/assert/utils",
 "internal/async_context_frame",
 "internal/async_hooks",
 "internal/async_local_storage/async_context_frame",
 "internal/async_local_storage/async_hooks",
 "internal/async_local_storage/run_scope",
 "internal/bench_runner/benchmark",
 "internal/bench_runner/benchmarks_stream",
 "internal/bench_runner/cli",
 "internal/bench_runner/harness",
 "internal/bench_runner/reporter/json",
 "internal/bench_runner/reporter/spec",
 "internal/bench_runner/runner",
 "internal/blob",
 "internal/blocklist",
 "internal/bootstrap/node",
 "internal/bootstrap/shadow_realm",
 "internal/bootstrap/switches/does_not_own_process_state",
 "internal/bootstrap/switches/does_own_process_state",
 "internal/bootstrap/switches/is_main_thread",
 "internal/bootstrap/switches/is_not_main_thread",
 "internal/bootstrap/web/exposed-wildcard",
 "internal/bootstrap/web/exposed-window-or-worker",
 "internal/buffer",
 "internal/child_process",
 "internal/child_process/serialization",
 "internal/cli_table",
 "internal/cluster/child",
 "internal/cluster/primary",
 "internal/cluster/round_robin_handle",
 "internal/cluster/shared_handle",
 "internal/cluster/utils",
 "internal/cluster/worker",
 "internal/console/constructor",
 "internal/console/global",
 "internal/constants",
 "internal/crypto/aes",
 "internal/crypto/argon2",
 "internal/crypto/certificate",
 "internal/crypto/cfrg",
 "internal/crypto/chacha20_poly1305",
 "internal/crypto/cipher",
 "internal/crypto/diffiehellman",
 "internal/crypto/ec",
 "internal/crypto/hash",
 "internal/crypto/hashnames",
 "internal/crypto/hkdf",
 "internal/crypto/kem",
 "internal/crypto/kem_hybrids",
 "internal/crypto/keygen",
 "internal/crypto/keys",
 "internal/crypto/mac",
 "internal/crypto/ml_dsa",
 "internal/crypto/ml_kem",
 "internal/crypto/pbkdf2",
 "internal/crypto/provider_mac",
 "internal/crypto/random",
 "internal/crypto/rsa",
 "internal/crypto/scrypt",
 "internal/crypto/sig",
 "internal/crypto/util",
 "internal/crypto/webcrypto",
 "internal/crypto/webcrypto_util",
 "internal/crypto/webidl",
 "internal/crypto/x509",
 "internal/data_url",
 "internal/debugger/inspect",
 "internal/debugger/inspect_client",
 "internal/debugger/inspect_helpers",
 "internal/debugger/inspect_probe",
 "internal/debugger/inspect_repl",
 "internal/deps/acorn/acorn-walk/dist/walk",
 "internal/deps/acorn/acorn/dist/acorn",
 "internal/deps/amaro/dist/internal",
 "internal/deps/minimatch/index",
 "internal/deps/undici/undici",
 "internal/deps/v8/tools/arguments",
 "internal/deps/v8/tools/codemap",
 "internal/deps/v8/tools/consarray",
 "internal/deps/v8/tools/csvparser",
 "internal/deps/v8/tools/logreader",
 "internal/deps/v8/tools/profile",
 "internal/deps/v8/tools/profile_view",
 "internal/deps/v8/tools/sourcemap",
 "internal/deps/v8/tools/splaytree",
 "internal/deps/v8/tools/tickprocessor",
 "internal/deps/v8/tools/tickprocessor-driver",
 "internal/dgram",
 "internal/dns/callback_resolver",
 "internal/dns/promises",
 "internal/dns/utils",
 "internal/dtls/dtls",
 "internal/dtls/state",
 "internal/dtls/stats",
 "internal/dtls/symbols",
 "internal/encoding",
 "internal/encoding/single-byte",
 "internal/encoding/util",
 "internal/error_serdes",
 "internal/errors",
 "internal/errors/error_source",
 "internal/event_target",
 "internal/events/abort_listener",
 "internal/events/symbols",
 "internal/ffi-shared-buffer",
 "internal/ffi/fast-api",
 "internal/ffi/vfs",
 "internal/file",
 "internal/fixed_queue",
 "internal/freelist",
 "internal/freeze_intrinsics",
 "internal/fs/cp/cp",
 "internal/fs/cp/cp-sync",
 "internal/fs/dir",
 "internal/fs/glob",
 "internal/fs/promises",
 "internal/fs/read/context",
 "internal/fs/recursive_watch",
 "internal/fs/rimraf",
 "internal/fs/streams",
 "internal/fs/sync_write_stream",
 "internal/fs/utils",
 "internal/fs/watchers",
 "internal/heap_utils",
 "internal/histogram",
 "internal/http",
 "internal/http/agent",
 "internal/http/client",
 "internal/http/common",
 "internal/http/incoming",
 "internal/http/outgoing",
 "internal/http/server",
 "internal/http2/compat",
 "internal/http2/core",
 "internal/http2/util",
 "internal/inspector/network",
 "internal/inspector/network_http",
 "internal/inspector/network_http2",
 "internal/inspector/network_resources",
 "internal/inspector/network_undici",
 "internal/inspector/webstorage",
 "internal/inspector_async_hook",
 "internal/inspector_network_tracking",
 "internal/js_stream_socket",
 "internal/legacy/processbinding",
 "internal/linkedlist",
 "internal/locks",
 "internal/main/bench_runner",
 "internal/main/check_syntax",
 "internal/main/embedding",
 "internal/main/eval_stdin",
 "internal/main/eval_string",
 "internal/main/inspect",
 "internal/main/mksnapshot",
 "internal/main/print_help",
 "internal/main/prof_process",
 "internal/main/repl",
 "internal/main/run_main_module",
 "internal/main/test_runner",
 "internal/main/watch_mode",
 "internal/main/worker_thread",
 "internal/mime",
 "internal/modules/cjs/loader",
 "internal/modules/customization_hooks",
 "internal/modules/esm/assert",
 "internal/modules/esm/create_dynamic_module",
 "internal/modules/esm/get_format",
 "internal/modules/esm/hooks",
 "internal/modules/esm/load",
 "internal/modules/esm/loader",
 "internal/modules/esm/module_job",
 "internal/modules/esm/module_map",
 "internal/modules/esm/resolve",
 "internal/modules/esm/shared_constants",
 "internal/modules/esm/translators",
 "internal/modules/esm/utils",
 "internal/modules/esm/worker",
 "internal/modules/helpers",
 "internal/modules/package_json_reader",
 "internal/modules/package_map",
 "internal/modules/run_main",
 "internal/modules/typescript",
 "internal/navigator",
 "internal/net",
 "internal/options",
 "internal/per_context/domexception",
 "internal/per_context/messageport",
 "internal/per_context/primordials",
 "internal/perf/event_loop_delay",
 "internal/perf/event_loop_utilization",
 "internal/perf/nodetiming",
 "internal/perf/observe",
 "internal/perf/performance",
 "internal/perf/performance_entry",
 "internal/perf/resource_timing",
 "internal/perf/timerify",
 "internal/perf/usertiming",
 "internal/perf/utils",
 "internal/priority_queue",
 "internal/process/execution",
 "internal/process/finalization",
 "internal/process/per_thread",
 "internal/process/permission",
 "internal/process/pre_execution",
 "internal/process/promises",
 "internal/process/report",
 "internal/process/signal",
 "internal/process/task_queues",
 "internal/process/warning",
 "internal/process/worker_thread_only",
 "internal/promise_hooks",
 "internal/querystring",
 "internal/quic/diagnostics",
 "internal/quic/quic",
 "internal/quic/state",
 "internal/quic/stats",
 "internal/quic/symbols",
 "internal/readline/callbacks",
 "internal/readline/emitKeypressEvents",
 "internal/readline/interface",
 "internal/readline/promises",
 "internal/readline/utils",
 "internal/repl",
 "internal/repl/await",
 "internal/repl/completion",
 "internal/repl/highlight",
 "internal/repl/history",
 "internal/repl/utils",
 "internal/socket_list",
 "internal/socketaddress",
 "internal/source_map/prepare_stack_trace",
 "internal/source_map/source_map",
 "internal/source_map/source_map_cache",
 "internal/source_map/source_map_cache_map",
 "internal/stream_base_commons",
 "internal/streams/add-abort-signal",
 "internal/streams/compose",
 "internal/streams/destroy",
 "internal/streams/duplex",
 "internal/streams/duplexify",
 "internal/streams/duplexpair",
 "internal/streams/end-of-stream",
 "internal/streams/fast-utf8-stream",
 "internal/streams/from",
 "internal/streams/iter/broadcast",
 "internal/streams/iter/classic",
 "internal/streams/iter/consumers",
 "internal/streams/iter/duplex",
 "internal/streams/iter/from",
 "internal/streams/iter/pull",
 "internal/streams/iter/push",
 "internal/streams/iter/ringbuffer",
 "internal/streams/iter/share",
 "internal/streams/iter/transform",
 "internal/streams/iter/types",
 "internal/streams/iter/utils",
 "internal/streams/iter/webidl",
 "internal/streams/lazy_transform",
 "internal/streams/legacy",
 "internal/streams/operators",
 "internal/streams/passthrough",
 "internal/streams/pipeline",
 "internal/streams/readable",
 "internal/streams/state",
 "internal/streams/transform",
 "internal/streams/utils",
 "internal/streams/writable",
 "internal/test/binding",
 "internal/test/transfer",
 "internal/test_runner/assert",
 "internal/test_runner/coverage",
 "internal/test_runner/harness",
 "internal/test_runner/mock/loader",
 "internal/test_runner/mock/mock",
 "internal/test_runner/mock/mock_timers",
 "internal/test_runner/reporter/dot",
 "internal/test_runner/reporter/junit",
 "internal/test_runner/reporter/lcov",
 "internal/test_runner/reporter/rerun",
 "internal/test_runner/reporter/spec",
 "internal/test_runner/reporter/tap",
 "internal/test_runner/reporter/utils",
 "internal/test_runner/reporter/v8-serializer",
 "internal/test_runner/runner",
 "internal/test_runner/snapshot",
 "internal/test_runner/tag_filter",
 "internal/test_runner/test",
 "internal/test_runner/tests_stream",
 "internal/test_runner/utils",
 "internal/timers",
 "internal/tls/common",
 "internal/tls/secure-context",
 "internal/tls/wrap",
 "internal/trace_events",
 "internal/trace_events_async_hooks",
 "internal/tty",
 "internal/url",
 "internal/util",
 "internal/util/colors",
 "internal/util/comparisons",
 "internal/util/debounce",
 "internal/util/debuglog",
 "internal/util/diff",
 "internal/util/inspect",
 "internal/util/inspector",
 "internal/util/parse_args/parse_args",
 "internal/util/parse_args/utils",
 "internal/util/throttle",
 "internal/util/trace_sigint",
 "internal/util/types",
 "internal/v8/cpu_profiler",
 "internal/v8/heap_profile",
 "internal/v8/startup_snapshot",
 "internal/v8_prof_polyfill",
 "internal/validators",
 "internal/vfs/dir",
 "internal/vfs/errors",
 "internal/vfs/fd",
 "internal/vfs/file_handle",
 "internal/vfs/file_system",
 "internal/vfs/provider",
 "internal/vfs/provider_registry",
 "internal/vfs/providers/composable",
 "internal/vfs/providers/memory",
 "internal/vfs/providers/real",
 "internal/vfs/providers/sea",
 "internal/vfs/providers/ziparchive",
 "internal/vfs/root",
 "internal/vfs/router",
 "internal/vfs/sea",
 "internal/vfs/setup",
 "internal/vfs/stats",
 "internal/vfs/streams",
 "internal/vfs/watcher",
 "internal/vm",
 "internal/vm/module",
 "internal/wasm_web_api",
 "internal/watch_mode/files_watcher",
 "internal/watchdog",
 "internal/webidl",
 "internal/webstorage",
 "internal/webstreams/adapters",
 "internal/webstreams/compression",
 "internal/webstreams/encoding",
 "internal/webstreams/queuingstrategies",
 "internal/webstreams/readablestream",
 "internal/webstreams/transfer",
 "internal/webstreams/transformstream",
 "internal/webstreams/util",
 "internal/webstreams/writablestream",
 "internal/webworker",
 "internal/worker",
 "internal/worker/clone_dom_exception",
 "internal/worker/io",
 "internal/worker/js_transferable",
 "internal/worker/messaging",
 "internal/zip",
 "internal/zip/archive",
 "internal/zip/binary",
 "internal/zip/buffer",
 "internal/zip/compression",
 "internal/zip/constants",
 "internal/zip/content-size",
 "internal/zip/dos",
 "internal/zip/entry",
 "internal/zip/extra-fields",
 "internal/zip/file",
 "internal/zip/fs-util",
 "internal/zip/header-builders",
 "internal/zip/headers",
 "node:ffi",
 "node:sea",
 "node:sqlite",
 "node:test",
 "node:test/reporters"
]);
var realmModule = {
  __proto__: null,
  BuiltinModule: {
    __proto__: null,
    exists: function exists(id) { return builtinModuleNames.has(id); },
  },
};

function requireInternal(id) {
  if (id === 'internal/util') return internalUtil;
  if (id === 'internal/errors') return internalErrors;
  if (id === 'internal/util/types') return types;
  if (id === 'internal/assert') return assert;
  if (id === 'internal/bootstrap/realm') return realmModule;
  if (id === 'internal/validators') return internalValidators;
  if (id === 'internal/buffer') return internalBuffer;
  if (id === 'internal/url') return internalURL;
  throw new Error('Unknown internal module: ' + id);
}

var processShim = {
  __proto__: null,
  cwd: function cwd() {
    var processObject = globalObject.process;
    if (processObject && typeof processObject.cwd === 'function') return processObject.cwd();
    throw new Error('process.cwd() is not available');
  },
};

var moduleObject = { exports: {} };
var exportsObject = moduleObject.exports;
var inspectState = {
  __proto__: null,
  exports: exportsObject,
  require: requireInternal,
  module: moduleObject,
  process: processShim,
  internalBinding: internalBinding,
  primordials: primordials,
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
    objectDefineProperty(globalObject, '__ramuneNodeInspect', {
      __proto__: null,
      value: {
        __proto__: null,
        inspect: exported.inspect,
        format: exported.format,
        formatWithOptions: exported.formatWithOptions,
        stripVTControlCharacters: exported.stripVTControlCharacters,
        types: types,
      },
      writable: false,
      enumerable: false,
      configurable: false,
    });
    delete globalObject.__ramuneInspectState;
    delete globalObject.__ramuneInspectFinish;
    return exported;
  },
  writable: false,
  enumerable: false,
  configurable: true,
});
})();

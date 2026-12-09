// SPDX-License-Identifier: MIT
// Object.assign on Ekuma. Ekuma v0.5.0's Object.assign crashes the process
// (a nil pointer dereference in Go, which no script can catch) when an empty
// ordinary object whose prototype is null takes the properties of an
// ordinary object whose prototype is null too: the fast path of
// storage.(*RealmPart).AssignDataProperties looks each key up on the
// target's prototype without checking that there is one. Node's own modules
// do that (ObjectAssign({ __proto__: null }, ...)), and so does code that
// copies a dictionary made with Object.create(null), such as an object that
// querystring.parse returns, into another.
//
// Until the engine is fixed, Object.assign is this function. With a target
// whose prototype is null it runs ECMA-262's steps (Object.assign,
// 20.1.2.1) here; with any other target it calls the engine's. It is a bound
// function renamed assign, so Function.prototype.toString gives the form of
// a built-in function, and its length is 2, as the built-in's is. What it
// cannot hide: it reads the target's prototype first, which a Proxy target
// sees as a call of its getPrototypeOf trap (Ekuma gives an embedder no
// way to tell a Proxy from another object).
(function installObjectAssign() {
'use strict';

var ObjectCtor = Object;
var engineAssign = ObjectCtor.assign;
var objectGetPrototypeOf = ObjectCtor.getPrototypeOf;
var objectDefineProperty = ObjectCtor.defineProperty;
var reflectApply = Reflect.apply;
var reflectOwnKeys = Reflect.ownKeys;
var reflectGetOwnPropertyDescriptor = Reflect.getOwnPropertyDescriptor;
var functionBind = Function.prototype.bind;

var assign = {
	assign(target, source) {
		// ToObject(target), with the engine's TypeError for undefined and
		// null.
		var to = target;
		if (typeof to !== 'object' && typeof to !== 'function' || to === null) to = engineAssign(target);
		if (objectGetPrototypeOf(to) !== null) {
			if (arguments.length === 2) return engineAssign(to, source);
			arguments[0] = to;
			return reflectApply(engineAssign, undefined, arguments);
		}
		for (var i = 1; i < arguments.length; i++) {
			var nextSource = arguments[i];
			if (nextSource === undefined || nextSource === null) continue;
			var from = ObjectCtor(nextSource);
			var keys = reflectOwnKeys(from);
			for (var k = 0; k < keys.length; k++) {
				var descriptor = reflectGetOwnPropertyDescriptor(from, keys[k]);
				// Set(to, key, Get(from, key), true): an assignment in strict
				// code.
				if (descriptor !== undefined && descriptor.enumerable) to[keys[k]] = from[keys[k]];
			}
		}
		return to;
	},
}.assign;

var builtin = reflectApply(functionBind, assign, [undefined]);
objectDefineProperty(builtin, 'name', { __proto__: null, value: 'assign' });
objectDefineProperty(ObjectCtor, 'assign', { __proto__: null, value: builtin, writable: true, enumerable: false, configurable: true });
})

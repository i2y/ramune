// The test API of ramune test, as Jest's and bun:test's: describe, test and
// it, the hooks, expect and jest.fn. A test file's top-level code registers
// its tests and hooks; __ramuneTest.run() then runs them in order, awaiting
// each hook and test, and resolves to the results as JSON.
(function () {
	'use strict';

	var slice = Array.prototype.slice;
	var hasOwn = Object.prototype.hasOwnProperty;
	var toStr = Object.prototype.toString;

	var defaultTimeout = 5000;
	var collecting = true;
	var results = [];
	var running = '';
	var assertionCount = 0;
	var expectedAssertions = -1;
	var wantAssertions = false;

	function newBlock(name, parent, mode) {
		return {
			kind: 'describe', name: name, parent: parent, mode: mode, children: [],
			beforeAll: [], afterAll: [], beforeEach: [], afterEach: []
		};
	}
	var root = newBlock('', null, '');
	var current = root;

	function whileCollecting(what) {
		if (!collecting) {
			throw new Error(what + ' must be called at the top level of a test file or inside describe, not while tests run');
		}
	}

	// --- registration ---

	function hook(kind) {
		return function (fn, timeout) {
			whileCollecting(kind);
			if (typeof fn !== 'function') throw new TypeError(kind + ' expects a function');
			current[kind].push({ fn: fn, timeout: timeoutOf(timeout) });
		};
	}

	function timeoutOf(opts) {
		if (typeof opts === 'number') return opts;
		if (opts && typeof opts.timeout === 'number') return opts.timeout;
		return undefined;
	}

	function defineDescribe(mode) {
		return function (name, fn) {
			whileCollecting('describe');
			var block = newBlock(String(name), current, mode);
			current.children.push(block);
			if (typeof fn === 'function') {
				var saved = current;
				current = block;
				try {
					fn();
				} finally {
					current = saved;
				}
			}
		};
	}

	function defineTest(mode) {
		return function (name, fn, opts) {
			whileCollecting('test');
			current.children.push({
				kind: 'test', name: String(name), fn: fn, timeout: timeoutOf(opts), mode: mode, parent: current
			});
		};
	}

	// each(table)(name, fn): one test or describe per row. A row that is an
	// array gives fn its elements as arguments; any other row is the one
	// argument. The name takes printf-style placeholders (%s %d %i %f %j %o
	// %p %# %%) or, for an object row, $key and $key.path.
	function defineEach(register) {
		return function (table) {
			if (!Array.isArray(table)) {
				throw new TypeError('each expects an array of cases (tagged template tables are not supported)');
			}
			return function (name, fn, opts) {
				table.forEach(function (row, index) {
					var args = Array.isArray(row) ? row : [row];
					var body = typeof fn !== 'function' ? fn : fn.length > args.length
						? function (done) { return fn.apply(this, args.concat([done])); }
						: function () { return fn.apply(this, args); };
					register(eachName(String(name), args, index), body, opts);
				});
			};
		};
	}

	function eachName(name, args, index) {
		var row = args[0];
		if (args.length === 1 && row !== null && typeof row === 'object' && !Array.isArray(row) && name.indexOf('$') !== -1) {
			return name.replace(/\$([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)/g, function (whole, path) {
				var keys = path.split('.');
				if (!(keys[0] in row)) return whole;
				var v = row;
				for (var i = 0; i < keys.length && v !== null && v !== undefined; i++) v = v[keys[i]];
				return format(v);
			});
		}
		var next = 0;
		return name.replace(/%([sdifjoOp#%])/g, function (whole, c) {
			if (c === '%') return '%';
			if (c === '#') return String(index);
			if (next >= args.length) return whole;
			var v = args[next++];
			switch (c) {
				case 's': return typeof v === 'string' ? v : format(v);
				case 'd': case 'f': return String(Number(v));
				case 'i': return String(Math.trunc(Number(v)));
				case 'j': return JSON.stringify(v);
				default: return format(v);
			}
		});
	}

	var describe = defineDescribe('');
	describe.only = defineDescribe('only');
	describe.skip = defineDescribe('skip');
	describe.todo = defineDescribe('todo');
	describe.each = defineEach(describe);
	describe.if = function (condition) { return condition ? describe : describe.skip; };
	describe.skipIf = function (condition) { return condition ? describe.skip : describe; };

	var test = defineTest('');
	test.only = defineTest('only');
	test.skip = defineTest('skip');
	test.todo = defineTest('todo');
	test.each = defineEach(test);
	test.only.each = defineEach(test.only);
	test.skip.each = defineEach(test.skip);
	test.if = function (condition) { return condition ? test : test.skip; };
	test.skipIf = function (condition) { return condition ? test.skip : test; };
	test.todoIf = function (condition) { return condition ? test.todo : test; };

	// --- running ---

	function flagsOf(node, parent) {
		return {
			skip: parent.skip || node.mode === 'skip',
			todo: parent.todo || node.mode === 'todo',
			only: parent.only || node.mode === 'only'
		};
	}

	// hasOnly reports whether the file has a test or describe marked only
	// that is not inside a skipped describe: then only those run.
	function hasOnly(block, flags) {
		for (var i = 0; i < block.children.length; i++) {
			var child = block.children[i];
			var f = flagsOf(child, flags);
			if (f.skip) continue;
			if (child.mode === 'only') return true;
			if (child.kind === 'describe' && hasOnly(child, f)) return true;
		}
		return false;
	}

	function willRun(node, flags, focused) {
		if (node.kind === 'test') return !flags.skip && !flags.todo && (!focused || flags.only);
		for (var i = 0; i < node.children.length; i++) {
			if (willRun(node.children[i], flagsOf(node.children[i], flags), focused)) return true;
		}
		return false;
	}

	function fullName(node, last) {
		var parts = last === undefined ? [] : [last];
		for (var n = node; n && n.parent; n = n.parent) parts.unshift(n.name);
		return parts.join(' > ');
	}

	function describeError(e) {
		if (e instanceof Error) return String(e);
		if (e !== null && typeof e === 'object' && typeof e.message === 'string') {
			return (typeof e.name === 'string' ? e.name : 'Error') + ': ' + e.message;
		}
		return 'thrown: ' + format(e);
	}

	// call runs a test or hook function: it may return a Promise, or take a
	// done callback, which it calls with nothing to pass or an error to fail.
	// A timeout of 0 or less, or Infinity, waits for as long as it takes.
	function call(fn, timeout, what) {
		var ms = timeout === undefined ? defaultTimeout : timeout;
		return new Promise(function (resolve, reject) {
			var finished = false;
			var timer = null;
			function finish(ok, err) {
				if (finished) return;
				finished = true;
				if (timer !== null) clearTimeout(timer);
				if (ok) resolve(); else reject(err);
			}
			if (ms > 0 && ms < Infinity) {
				timer = setTimeout(function () {
					finish(false, new Error(what + ' timed out after ' + ms + 'ms'));
				}, ms);
			}
			try {
				var result;
				if (fn.length > 0) {
					result = fn(function done(err) {
						if (err === undefined || err === null) finish(true); else finish(false, err);
					});
					if (result && typeof result.then === 'function') {
						result.then(null, function (e) { finish(false, e); });
					}
				} else {
					result = fn();
					if (result && typeof result.then === 'function') {
						result.then(function () { finish(true); }, function (e) { finish(false, e); });
					} else {
						finish(true);
					}
				}
			} catch (e) {
				finish(false, e);
			}
		});
	}

	async function runHooks(hooks, what, name) {
		for (var i = 0; i < hooks.length; i++) {
			running = name;
			await call(hooks[i].fn, hooks[i].timeout, what);
		}
	}

	async function runTest(t, flags, focused, setupError) {
		var name = fullName(t.parent, t.name);
		if (flags.todo) return void results.push({ name: name, pass: true, ms: 0, todo: true });
		if (flags.skip || (focused && !flags.only)) return void results.push({ name: name, pass: true, ms: 0, skipped: true });
		if (setupError) {
			return void results.push({ name: name, pass: false, ms: 0, error: 'beforeAll hook failed: ' + describeError(setupError.error) });
		}
		var blocks = [];
		for (var b = t.parent; b; b = b.parent) blocks.unshift(b);
		var failed = false;
		var error;
		var start = Date.now();
		assertionCount = 0;
		expectedAssertions = -1;
		wantAssertions = false;
		try {
			for (var i = 0; i < blocks.length; i++) await runHooks(blocks[i].beforeEach, 'beforeEach hook', name);
			if (typeof t.fn !== 'function') throw new TypeError('test "' + t.name + '" has no function to run');
			running = name;
			await call(t.fn, t.timeout, 'test');
			if (expectedAssertions >= 0 && assertionCount !== expectedAssertions) {
				throw new Error('Expected ' + expectedAssertions + ' assertions but ' + assertionCount + ' ran');
			}
			if (wantAssertions && assertionCount === 0) throw new Error('Expected at least one assertion but none ran');
		} catch (e) {
			failed = true;
			error = e;
		}
		for (var j = blocks.length - 1; j >= 0; j--) {
			for (var k = 0; k < blocks[j].afterEach.length; k++) {
				try {
					await runHooks([blocks[j].afterEach[k]], 'afterEach hook', name);
				} catch (e) {
					if (!failed) {
						failed = true;
						error = e;
					}
				}
			}
		}
		var ms = Date.now() - start;
		if (failed) results.push({ name: name, pass: false, ms: ms, error: describeError(error) });
		else results.push({ name: name, pass: true, ms: ms });
	}

	async function runBlock(block, flags, focused, setupError) {
		var active = willRun(block, flags, focused);
		if (active && !setupError) {
			try {
				await runHooks(block.beforeAll, 'beforeAll hook', fullName(block, 'beforeAll'));
			} catch (e) {
				setupError = { error: e };
			}
		}
		for (var i = 0; i < block.children.length; i++) {
			var child = block.children[i];
			var f = flagsOf(child, flags);
			if (child.kind === 'describe') await runBlock(child, f, focused, setupError);
			else await runTest(child, f, focused, setupError);
		}
		if (active) {
			for (var k = 0; k < block.afterAll.length; k++) {
				try {
					await runHooks([block.afterAll[k]], 'afterAll hook', fullName(block, 'afterAll'));
				} catch (e) {
					results.push({ name: fullName(block, 'afterAll'), pass: false, ms: 0, error: describeError(e) });
				}
			}
		}
	}

	// --- expect ---

	function format(v) {
		if (v === undefined) return 'undefined';
		if (typeof v === 'number') return Object.is(v, -0) ? '-0' : String(v);
		if (typeof v === 'bigint') return v + 'n';
		if (typeof v === 'symbol') return v.toString();
		if (typeof v === 'function') return '[Function ' + (v.name || 'anonymous') + ']';
		if (v instanceof Error) return String(v);
		if (v instanceof Map) return 'Map ' + format(Array.from(v));
		if (v instanceof Set) return 'Set ' + format(Array.from(v));
		if (v !== null && typeof v === 'object' && typeof v.asymmetricMatch === 'function' && typeof v.toString === 'function') {
			return v.toString();
		}
		try {
			var s = JSON.stringify(v);
			return s === undefined ? String(v) : s;
		} catch (e) {
			return toStr.call(v);
		}
	}

	function ownKeys(o, strict) {
		var keys = Object.keys(o);
		var symbols = Object.getOwnPropertySymbols(o);
		for (var i = 0; i < symbols.length; i++) {
			if (Object.prototype.propertyIsEnumerable.call(o, symbols[i])) keys.push(symbols[i]);
		}
		return strict ? keys : keys.filter(function (k) { return o[k] !== undefined; });
	}

	function isAsymmetric(v) {
		return v !== null && typeof v === 'object' && typeof v.asymmetricMatch === 'function';
	}

	// equals is Jest's equality: toEqual (strict false) ignores properties
	// whose value is undefined, holes in arrays and the classes of objects;
	// toStrictEqual (strict true) does not.
	function equals(a, b, strict, seen) {
		if (isAsymmetric(b)) return b.asymmetricMatch(a);
		if (isAsymmetric(a)) return a.asymmetricMatch(b);
		if (Object.is(a, b)) return true;
		if (a === null || b === null || typeof a !== 'object' || typeof b !== 'object') return false;
		var type = toStr.call(a);
		if (type !== toStr.call(b)) return false;
		if (strict && Object.getPrototypeOf(a) !== Object.getPrototypeOf(b)) return false;
		switch (type) {
			case '[object Date]':
				return Object.is(a.getTime(), b.getTime());
			case '[object RegExp]':
				return a.source === b.source && a.flags === b.flags;
			case '[object Number]': case '[object String]': case '[object Boolean]': case '[object BigInt]': case '[object Symbol]':
				return Object.is(a.valueOf(), b.valueOf());
		}
		if (a instanceof Error && (a.name !== b.name || a.message !== b.message)) return false;
		seen = seen || [];
		for (var s = 0; s < seen.length; s++) {
			if (seen[s][0] === a) return seen[s][1] === b;
		}
		seen.push([a, b]);
		try {
			if (a instanceof ArrayBuffer) return bytesEqual(new Uint8Array(a), new Uint8Array(b));
			if (a instanceof DataView) {
				return bytesEqual(new Uint8Array(a.buffer, a.byteOffset, a.byteLength), new Uint8Array(b.buffer, b.byteOffset, b.byteLength));
			}
			if (ArrayBuffer.isView(a)) {
				if (a.length !== b.length) return false;
				for (var t = 0; t < a.length; t++) if (!Object.is(a[t], b[t])) return false;
				return true;
			}
			if (a instanceof Map) return a.size === b.size && mapsEqual(a, b, strict, seen);
			if (a instanceof Set) return a.size === b.size && setsEqual(a, b, strict, seen);
			if (Array.isArray(a)) {
				if (a.length !== b.length) return false;
				for (var i = 0; i < a.length; i++) {
					if (strict && (i in a) !== (i in b)) return false;
					if (!equals(a[i], b[i], strict, seen)) return false;
				}
				return true;
			}
			var ka = ownKeys(a, strict);
			var kb = ownKeys(b, strict);
			if (ka.length !== kb.length) return false;
			for (var k = 0; k < ka.length; k++) {
				if (kb.indexOf(ka[k]) === -1 || !equals(a[ka[k]], b[ka[k]], strict, seen)) return false;
			}
			return true;
		} finally {
			seen.pop();
		}
	}

	function bytesEqual(x, y) {
		if (x.length !== y.length) return false;
		for (var i = 0; i < x.length; i++) if (x[i] !== y[i]) return false;
		return true;
	}

	function mapsEqual(a, b, strict, seen) {
		var ok = true;
		a.forEach(function (value, key) {
			if (!ok) return;
			if (b.has(key)) {
				ok = equals(value, b.get(key), strict, seen);
				return;
			}
			var found = false;
			b.forEach(function (value2, key2) {
				if (!found && !a.has(key2) && equals(key, key2, strict, seen) && equals(value, value2, strict, seen)) found = true;
			});
			ok = found;
		});
		return ok;
	}

	function setsEqual(a, b, strict, seen) {
		var ok = true;
		a.forEach(function (value) {
			if (!ok || b.has(value)) return;
			var found = false;
			b.forEach(function (value2) {
				if (!found && !a.has(value2) && equals(value, value2, strict, seen)) found = true;
			});
			ok = found;
		});
		return ok;
	}

	// matchObject is toMatchObject: every property of expected is in actual
	// and matches; arrays match element by element.
	function matchObject(actual, expected) {
		if (isAsymmetric(expected)) return expected.asymmetricMatch(actual);
		if (Array.isArray(expected)) {
			if (!Array.isArray(actual) || actual.length !== expected.length) return false;
			for (var i = 0; i < expected.length; i++) if (!matchObject(actual[i], expected[i])) return false;
			return true;
		}
		if (expected !== null && typeof expected === 'object' && toStr.call(expected) === '[object Object]') {
			if (actual === null || (typeof actual !== 'object' && typeof actual !== 'function')) return false;
			var keys = ownKeys(expected, true);
			for (var k = 0; k < keys.length; k++) {
				if (!(keys[k] in actual) || !matchObject(actual[keys[k]], expected[keys[k]])) return false;
			}
			return true;
		}
		return equals(actual, expected, false);
	}

	function isMock(fn) {
		return typeof fn === 'function' && fn._isMockFn === true;
	}

	function needMock(actual) {
		if (!isMock(actual)) throw new Error('Expected a mock function (jest.fn, mock or spyOn) but got ' + format(actual));
	}

	function callsWith(calls, expected) {
		return calls.some(function (args) { return equals(args, expected, false); });
	}

	function thrownMessage(e) {
		return e !== null && typeof e === 'object' && 'message' in e ? String(e.message) : String(e);
	}

	// Each matcher returns [pass, message when it should pass, message when
	// it should not]; expect(value).name and expect(value).not.name use it.
	var matchers = {
		toBe: function (actual, expected) {
			return [Object.is(actual, expected), 'Expected ' + format(expected) + ' but got ' + format(actual), 'Expected not ' + format(expected)];
		},
		toEqual: function (actual, expected) {
			return [equals(actual, expected, false), 'Expected ' + format(expected) + ' but got ' + format(actual), 'Expected not equal to ' + format(expected)];
		},
		toStrictEqual: function (actual, expected) {
			return [equals(actual, expected, true), 'Expected strictly ' + format(expected) + ' but got ' + format(actual), 'Expected not strictly equal to ' + format(expected)];
		},
		toMatchObject: function (actual, expected) {
			return [matchObject(actual, expected), 'Expected ' + format(actual) + ' to match ' + format(expected), 'Expected ' + format(actual) + ' not to match ' + format(expected)];
		},
		toBeTruthy: function (actual) {
			return [!!actual, 'Expected truthy but got ' + format(actual), 'Expected falsy but got ' + format(actual)];
		},
		toBeFalsy: function (actual) {
			return [!actual, 'Expected falsy but got ' + format(actual), 'Expected truthy but got ' + format(actual)];
		},
		toBeNull: function (actual) {
			return [actual === null, 'Expected null but got ' + format(actual), 'Expected not null'];
		},
		toBeUndefined: function (actual) {
			return [actual === undefined, 'Expected undefined but got ' + format(actual), 'Expected not undefined'];
		},
		toBeDefined: function (actual) {
			return [actual !== undefined, 'Expected defined but got undefined', 'Expected undefined but got ' + format(actual)];
		},
		toBeNaN: function (actual) {
			return [Number.isNaN(actual), 'Expected NaN but got ' + format(actual), 'Expected not NaN'];
		},
		toBeGreaterThan: function (actual, n) {
			return [actual > n, 'Expected ' + format(actual) + ' > ' + format(n), 'Expected ' + format(actual) + ' not > ' + format(n)];
		},
		toBeGreaterThanOrEqual: function (actual, n) {
			return [actual >= n, 'Expected ' + format(actual) + ' >= ' + format(n), 'Expected ' + format(actual) + ' not >= ' + format(n)];
		},
		toBeLessThan: function (actual, n) {
			return [actual < n, 'Expected ' + format(actual) + ' < ' + format(n), 'Expected ' + format(actual) + ' not < ' + format(n)];
		},
		toBeLessThanOrEqual: function (actual, n) {
			return [actual <= n, 'Expected ' + format(actual) + ' <= ' + format(n), 'Expected ' + format(actual) + ' not <= ' + format(n)];
		},
		toBeCloseTo: function (actual, n, digits) {
			digits = digits === undefined ? 2 : digits;
			var pass = (actual === Infinity && n === Infinity) || (actual === -Infinity && n === -Infinity) ||
				Math.abs(actual - n) < Math.pow(10, -digits) / 2;
			return [pass, 'Expected ' + format(actual) + ' to be close to ' + format(n), 'Expected ' + format(actual) + ' not to be close to ' + format(n)];
		},
		toContain: function (actual, item) {
			var pass;
			if (typeof actual === 'string') pass = actual.indexOf(item) !== -1;
			else if (actual instanceof Set) pass = actual.has(item);
			else if (actual !== null && actual !== undefined && typeof actual[Symbol.iterator] === 'function') {
				pass = Array.from(actual).indexOf(item) !== -1;
			} else throw new Error('toContain expects a string or an iterable but got ' + format(actual));
			return [pass, 'Expected ' + format(actual) + ' to contain ' + format(item), 'Expected ' + format(actual) + ' not to contain ' + format(item)];
		},
		toContainEqual: function (actual, item) {
			var pass = Array.from(actual).some(function (v) { return equals(v, item, false); });
			return [pass, 'Expected ' + format(actual) + ' to contain an item equal to ' + format(item), 'Expected ' + format(actual) + ' not to contain an item equal to ' + format(item)];
		},
		toHaveLength: function (actual, n) {
			var len = actual === null || actual === undefined ? undefined : actual.length;
			return [len === n, 'Expected length ' + n + ' but got ' + format(len), 'Expected length not ' + n];
		},
		toHaveProperty: function (actual, path, value) {
			var keys = Array.isArray(path) ? path : String(path).split('.');
			var v = actual;
			var has = true;
			for (var i = 0; i < keys.length; i++) {
				if (v === null || v === undefined || !(keys[i] in Object(v))) {
					has = false;
					break;
				}
				v = v[keys[i]];
			}
			var pass = has && (arguments.length < 3 || equals(v, value, false));
			var what = keys.join('.') + (arguments.length < 3 ? '' : ' = ' + format(value));
			return [pass, 'Expected property ' + what + (has ? ' but got ' + format(v) : ''), 'Expected no property ' + what];
		},
		toMatch: function (actual, pattern) {
			var pass = typeof pattern === 'string' ? String(actual).indexOf(pattern) !== -1 : pattern.test(String(actual));
			return [pass, 'Expected ' + format(actual) + ' to match ' + String(pattern), 'Expected ' + format(actual) + ' not to match ' + String(pattern)];
		},
		toBeInstanceOf: function (actual, cls) {
			return [actual instanceof cls, 'Expected instance of ' + cls.name, 'Expected not an instance of ' + cls.name];
		},
		toBeTypeOf: function (actual, type) {
			return [typeof actual === type, 'Expected type ' + type + ' but got ' + typeof actual, 'Expected type not ' + type];
		},
		toThrow: function (actual, expected) {
			if (typeof actual !== 'function') throw new Error('toThrow expects a function but got ' + format(actual));
			var threw = false;
			var err;
			try {
				actual();
			} catch (e) {
				threw = true;
				err = e;
			}
			if (!threw) return [false, 'Expected function to throw', ''];
			var msg = thrownMessage(err);
			if (expected === undefined) return [true, '', 'Expected function not to throw but it threw ' + describeError(err)];
			var pass;
			if (typeof expected === 'string') pass = msg.indexOf(expected) !== -1;
			else if (expected instanceof RegExp) pass = expected.test(msg);
			else if (typeof expected === 'function') pass = err instanceof expected;
			else if (expected !== null && typeof expected === 'object') pass = msg === String(expected.message);
			else pass = false;
			var want = typeof expected === 'function' ? 'an instance of ' + expected.name : format(typeof expected === 'object' && !(expected instanceof RegExp) ? expected.message : expected);
			return [pass, 'Expected error matching ' + want + ' but got "' + msg + '"', 'Expected function not to throw an error matching ' + want];
		},
		toHaveBeenCalled: function (actual) {
			needMock(actual);
			var n = actual.mock.calls.length;
			return [n > 0, 'Expected function to have been called', 'Expected function not to have been called but it was called ' + n + ' times'];
		},
		toHaveBeenCalledTimes: function (actual, n) {
			needMock(actual);
			return [actual.mock.calls.length === n, 'Expected ' + n + ' calls but got ' + actual.mock.calls.length, 'Expected not ' + n + ' calls'];
		},
		toHaveBeenCalledWith: function (actual) {
			needMock(actual);
			var expected = slice.call(arguments, 1);
			return [callsWith(actual.mock.calls, expected), 'Expected to have been called with ' + format(expected), 'Expected not to have been called with ' + format(expected)];
		},
		toHaveBeenLastCalledWith: function (actual) {
			needMock(actual);
			var expected = slice.call(arguments, 1);
			var calls = actual.mock.calls;
			var pass = calls.length > 0 && equals(calls[calls.length - 1], expected, false);
			return [pass, 'Expected last call with ' + format(expected), 'Expected last call not with ' + format(expected)];
		},
		toHaveBeenNthCalledWith: function (actual, nth) {
			needMock(actual);
			var expected = slice.call(arguments, 2);
			var calls = actual.mock.calls;
			var pass = nth >= 1 && calls.length >= nth && equals(calls[nth - 1], expected, false);
			return [pass, 'Expected call ' + nth + ' with ' + format(expected), 'Expected call ' + nth + ' not with ' + format(expected)];
		},
		toHaveReturned: function (actual) {
			needMock(actual);
			var pass = actual.mock.results.some(function (r) { return r.type === 'return'; });
			return [pass, 'Expected function to have returned', 'Expected function not to have returned'];
		},
		toHaveReturnedTimes: function (actual, n) {
			needMock(actual);
			var count = actual.mock.results.filter(function (r) { return r.type === 'return'; }).length;
			return [count === n, 'Expected ' + n + ' returns but got ' + count, 'Expected not ' + n + ' returns'];
		},
		toHaveReturnedWith: function (actual, value) {
			needMock(actual);
			var pass = actual.mock.results.some(function (r) { return r.type === 'return' && equals(r.value, value, false); });
			return [pass, 'Expected to have returned with ' + format(value), 'Expected not to have returned with ' + format(value)];
		}
	};
	matchers.toThrowError = matchers.toThrow;
	matchers.toBeCalled = matchers.toHaveBeenCalled;
	matchers.toBeCalledTimes = matchers.toHaveBeenCalledTimes;
	matchers.toBeCalledWith = matchers.toHaveBeenCalledWith;
	matchers.lastCalledWith = matchers.toHaveBeenLastCalledWith;
	matchers.nthCalledWith = matchers.toHaveBeenNthCalledWith;
	matchers.toReturn = matchers.toHaveReturned;
	matchers.toReturnTimes = matchers.toHaveReturnedTimes;
	matchers.toReturnWith = matchers.toHaveReturnedWith;
	var matcherNames = Object.keys(matchers);

	function check(outcome, negate) {
		assertionCount++;
		if (outcome[0] === negate) throw new Error(negate ? outcome[2] : outcome[1]);
	}

	function expect(actual) {
		var api = { not: {} };
		matcherNames.forEach(function (name) {
			api[name] = function () { check(matchers[name].apply(null, [actual].concat(slice.call(arguments))), false); };
			api.not[name] = function () { check(matchers[name].apply(null, [actual].concat(slice.call(arguments))), true); };
		});
		Object.defineProperty(api, 'resolves', { get: function () { return settled(actual, false); } });
		Object.defineProperty(api, 'rejects', { get: function () { return settled(actual, true); } });
		return api;
	}

	// settled gives expect(promise).resolves and .rejects: matchers that wait
	// for the Promise (or the Promise a function returns) and check its value
	// or its rejection reason.
	function settled(actual, wantReject) {
		function wait() {
			var p = typeof actual === 'function' ? actual() : actual;
			if (!p || typeof p.then !== 'function') {
				return Promise.reject(new Error('Expected a Promise but got ' + format(p)));
			}
			return Promise.resolve(p).then(function (value) {
				if (wantReject) throw new Error('Expected the Promise to reject but it resolved to ' + format(value));
				return value;
			}, function (reason) {
				if (!wantReject) throw new Error('Expected the Promise to resolve but it rejected with ' + describeError(reason));
				return reason;
			});
		}
		var api = { not: {} };
		matcherNames.forEach(function (name) {
			function run(negate, args) {
				return wait().then(function (value) {
					var subject = wantReject && matchers[name] === matchers.toThrow ? function () { throw value; } : value;
					check(matchers[name].apply(null, [subject].concat(args)), negate);
				});
			}
			api[name] = function () { return run(false, slice.call(arguments)); };
			api.not[name] = function () { return run(true, slice.call(arguments)); };
		});
		return api;
	}

	function asymmetric(name, sample, match) {
		return { asymmetricMatch: match, toString: function () { return name + '(' + format(sample) + ')'; } };
	}
	expect.anything = function () {
		return asymmetric('Anything', '', function (v) { return v !== null && v !== undefined; });
	};
	expect.any = function (cls) {
		return asymmetric('Any', cls && cls.name, function (v) {
			if (cls === String) return typeof v === 'string' || v instanceof String;
			if (cls === Number) return typeof v === 'number' || v instanceof Number;
			if (cls === Boolean) return typeof v === 'boolean' || v instanceof Boolean;
			if (cls === BigInt) return typeof v === 'bigint';
			if (cls === Symbol) return typeof v === 'symbol';
			if (cls === Function) return typeof v === 'function';
			if (cls === Object) return v !== null && typeof v === 'object';
			return v instanceof cls;
		});
	};
	expect.objectContaining = function (sample) {
		return asymmetric('ObjectContaining', sample, function (v) {
			if (v === null || typeof v !== 'object') return false;
			return ownKeys(sample, true).every(function (k) { return k in v && equals(v[k], sample[k], false); });
		});
	};
	expect.arrayContaining = function (sample) {
		return asymmetric('ArrayContaining', sample, function (v) {
			return Array.isArray(v) && sample.every(function (s) { return v.some(function (x) { return equals(x, s, false); }); });
		});
	};
	expect.stringContaining = function (sample) {
		return asymmetric('StringContaining', sample, function (v) { return typeof v === 'string' && v.indexOf(sample) !== -1; });
	};
	expect.stringMatching = function (pattern) {
		var re = typeof pattern === 'string' ? new RegExp(pattern) : pattern;
		return asymmetric('StringMatching', String(re), function (v) { return typeof v === 'string' && re.test(v); });
	};
	expect.assertions = function (n) { expectedAssertions = n; };
	expect.hasAssertions = function () { wantAssertions = true; };

	// --- jest.fn and jest.spyOn ---

	var allMocks = [];
	function fn(impl) {
		function mockFn() {
			var args = slice.call(arguments);
			mockFn.mock.calls.push(args);
			mockFn.mock.lastCall = args;
			mockFn.mock.instances.push(this);
			var result = { type: 'incomplete', value: undefined };
			mockFn.mock.results.push(result);
			try {
				var f = mockFn._onceQueue.length > 0 ? mockFn._onceQueue.shift() : mockFn._impl;
				var value = f ? (new.target ? Reflect.construct(f, args, new.target) : f.apply(this, args)) : undefined;
				result.type = 'return';
				result.value = value;
				return value;
			} catch (e) {
				result.type = 'throw';
				result.value = e;
				throw e;
			}
		}
		mockFn._isMockFn = true;
		mockFn._impl = impl || null;
		mockFn._onceQueue = [];
		mockFn.mock = { calls: [], results: [], instances: [], lastCall: undefined };
		mockFn.mockClear = function () {
			mockFn.mock.calls = [];
			mockFn.mock.results = [];
			mockFn.mock.instances = [];
			mockFn.mock.lastCall = undefined;
			return mockFn;
		};
		mockFn.mockReset = function () {
			mockFn.mockClear();
			mockFn._impl = null;
			mockFn._onceQueue = [];
			return mockFn;
		};
		mockFn.mockRestore = function () { return mockFn.mockReset(); };
		mockFn.mockImplementation = function (f) { mockFn._impl = f; return mockFn; };
		mockFn.mockImplementationOnce = function (f) { mockFn._onceQueue.push(f); return mockFn; };
		mockFn.mockReturnValue = function (v) { mockFn._impl = function () { return v; }; return mockFn; };
		mockFn.mockReturnValueOnce = function (v) { return mockFn.mockImplementationOnce(function () { return v; }); };
		mockFn.mockReturnThis = function () { mockFn._impl = function () { return this; }; return mockFn; };
		mockFn.mockResolvedValue = function (v) { mockFn._impl = function () { return Promise.resolve(v); }; return mockFn; };
		mockFn.mockResolvedValueOnce = function (v) { return mockFn.mockImplementationOnce(function () { return Promise.resolve(v); }); };
		mockFn.mockRejectedValue = function (v) { mockFn._impl = function () { return Promise.reject(v); }; return mockFn; };
		mockFn.mockRejectedValueOnce = function (v) { return mockFn.mockImplementationOnce(function () { return Promise.reject(v); }); };
		allMocks.push(mockFn);
		return mockFn;
	}

	function spyOn(obj, method) {
		var original = obj[method];
		if (typeof original !== 'function') throw new TypeError('spyOn: ' + String(method) + ' is not a function');
		var spy = fn(function () { return original.apply(this, arguments); });
		spy.mockRestore = function () {
			obj[method] = original;
			return spy.mockReset();
		};
		obj[method] = spy;
		return spy;
	}

	var jest = {
		fn: fn,
		spyOn: spyOn,
		mock: function () {},
		unmock: function () {},
		clearAllMocks: function () { allMocks.forEach(function (m) { m.mockClear(); }); },
		resetAllMocks: function () { allMocks.forEach(function (m) { m.mockReset(); }); },
		restoreAllMocks: function () { allMocks.forEach(function (m) { m.mockRestore(); }); },
		setTimeout: function (ms) { defaultTimeout = ms; },
		isMockFunction: isMock
	};

	// --- globals and the bun:test module ---

	var api = {
		describe: describe,
		test: test,
		it: test,
		expect: expect,
		beforeAll: hook('beforeAll'),
		afterAll: hook('afterAll'),
		beforeEach: hook('beforeEach'),
		afterEach: hook('afterEach'),
		jest: jest
	};
	Object.keys(api).forEach(function (name) { globalThis[name] = api[name]; });

	var ramuneUtil = globalThis.__ramuneUtil;
	if (ramuneUtil && typeof ramuneUtil.setBuiltinModule === 'function') {
		ramuneUtil.setBuiltinModule('bun:test', Object.assign({}, api, {
			mock: fn,
			spyOn: spyOn,
			setDefaultTimeout: function (ms) { defaultTimeout = ms; }
		}));
	}

	Object.defineProperty(globalThis, '__ramuneTest', {
		configurable: true,
		value: {
			setDefaultTimeout: function (ms) { defaultTimeout = ms; },
			run: async function () {
				collecting = false;
				var top = { skip: false, todo: false, only: false };
				await runBlock(root, top, hasOnly(root, top), null);
				running = '';
				return JSON.stringify(results);
			},
			// partial gives the results so far and what was running when
			// the run stopped before it finished.
			partial: function () {
				return JSON.stringify({ results: results, running: running });
			}
		}
	});
})();

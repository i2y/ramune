package ramune

func (r *Runtime) installWebURL() error {
	if err := r.registerFuncLocked("__go_whatwg_url_parse", goWebURLParse); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_whatwg_url_set", goWebURLSet); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_whatwg_url_form_parse", goWebURLFormParse); err != nil {
		return err
	}
	return r.execLocked(webURLJSSource())
}

func webURLJSSource() string {
	return `
(function() {
'use strict';
var useSymbols = typeof Symbol === 'function' && typeof Symbol.iterator === 'symbol';
var RECORD = useSymbols ? Symbol('ramune.url.record') : '__ramuneURLRecord';
var PARAMS = useSymbols ? Symbol('ramune.url.params') : '__ramuneURLParams';
var LIST = useSymbols ? Symbol('ramune.urlsp.list') : '__ramuneURLSPList';
var OWNER = useSymbols ? Symbol('ramune.urlsp.owner') : '__ramuneURLSPOwner';
// A list whose pairs are still the query string held here, parsed when the
// list is first read: most URLs never have their searchParams read.
var PENDING = useSymbols ? Symbol('ramune.urlsp.pending') : '__ramuneURLSPPending';
var goParse = __go_whatwg_url_parse, goSet = __go_whatwg_url_set, goFormParse = __go_whatwg_url_form_parse;
var stringToWellFormed = String.prototype.toWellFormed;

function typeError(message) { return new TypeError(message); }
function webidlString(value) {
	if (typeof value === 'symbol') throw typeError('Cannot convert a Symbol value to a string');
	return String(value);
}
function usv(value) {
	var s = webidlString(value), out = '', i, code, next;
	if (typeof stringToWellFormed === 'function') return stringToWellFormed.call(s);
	for (i = 0; i < s.length; i++) {
		code = s.charCodeAt(i);
		if (code >= 0xD800 && code <= 0xDBFF) {
			next = i + 1 < s.length ? s.charCodeAt(i + 1) : 0;
			if (next >= 0xDC00 && next <= 0xDFFF) {
				out += s.charAt(i) + s.charAt(i + 1);
				i++;
			} else out += '\uFFFD';
		} else if (code >= 0xDC00 && code <= 0xDFFF) out += '\uFFFD';
		else out += s.charAt(i);
	}
	return out;
}
function hide(obj, name, value) {
	Object.defineProperty(obj, name, { value: value, writable: true, configurable: true });
}
function setFunctionName(fn, name) {
	Object.defineProperty(fn, 'name', { value: name, configurable: true });
}
// A WebIDL operation: enumerable, writable and configurable, named after the
// operation, with length = the number of required arguments, and a TypeError
// when it is called with fewer arguments than that.
function hideMethod(obj, name, fn, length) {
	var method = fn;
	if (length > 0) {
		method = function() {
			if (arguments.length < length) {
				throw typeError(name + ' requires at least ' + length + ' argument' + (length > 1 ? 's' : '') + ', but only ' + arguments.length + ' present');
			}
			return fn.apply(this, arguments);
		};
	}
	setFunctionName(method, name);
	Object.defineProperty(method, 'length', { value: length || 0, configurable: true });
	Object.defineProperty(obj, name, { value: method, writable: true, enumerable: true, configurable: true });
}
// A WebIDL attribute: enumerable and configurable, with "get <name>" and
// "set <name>" accessor functions.
function hideAccessor(obj, name, get, set) {
	setFunctionName(get, 'get ' + name);
	var d = { get: get, enumerable: true, configurable: true };
	if (set) {
		var setter = function(value) {
			if (arguments.length < 1) throw typeError('set ' + name + ' requires 1 argument');
			return set.call(this, value);
		};
		setFunctionName(setter, 'set ' + name);
		d.set = setter;
	}
	Object.defineProperty(obj, name, d);
}
function formEncode(value) {
	return encodeURIComponent(value).replace(/[!'()~]/g, function(c) {
		return '%' + c.charCodeAt(0).toString(16).toUpperCase();
	}).replace(/%20/g, '+');
}
function spBrand(self) {
	if (!self || typeof self !== 'object' || !self[LIST]) throw typeError('Illegal invocation');
	if (self[LIST][PENDING] !== undefined) parsePending(self[LIST]);
	return self;
}
function fillList(list, pairs) {
	var i;
	list[PENDING] = undefined;
	list.length = 0;
	if (!pairs) return;
	for (i = 0; i < pairs.length; i++) {
		if (pairs[i] && pairs[i].length >= 2) list.push([String(pairs[i][0]), String(pairs[i][1])]);
	}
}
function setPairs(params, pairs) { fillList(params[LIST], pairs); }
function parsePending(list) {
	var query = list[PENDING];
	fillList(list, query === null || query === '' ? null : goFormParse(query));
}
// The list of a URL's query object is the URL's query, parsed.
function deferPairs(params, query) {
	var list = params[LIST];
	list.length = 0;
	list[PENDING] = query;
}
// A URL record comes from Go as one string: fields joined by U+0001, which no
// field contains (see webURL.encode in weburl.go). path is the opaque path,
// or "/" before each segment.
var RECORD_SEPARATOR = String.fromCharCode(1);
function decodeRecord(encoded) {
	var f = encoded.split(RECORD_SEPARATOR), flags = f[0];
	return {
		scheme: f[1], username: f[2], password: f[3],
		host: flags.indexOf('h') >= 0 ? f[4] : null,
		port: flags.indexOf('p') >= 0 ? Number(f[5]) : null,
		opaque: flags.indexOf('o') >= 0, path: f[6],
		query: flags.indexOf('q') >= 0 ? f[7] : null,
		fragment: flags.indexOf('f') >= 0 ? f[8] : null,
		href: f[9], origin: f[10], pathname: f[11]
	};
}
function encodeRecord(rec) {
	var flags = (rec.host !== null ? 'h' : '') + (rec.port !== null ? 'p' : '') + (rec.opaque ? 'o' : '') +
		(rec.query !== null ? 'q' : '') + (rec.fragment !== null ? 'f' : '');
	return [flags, rec.scheme, rec.username, rec.password, rec.host === null ? '' : rec.host,
		rec.port === null ? '' : String(rec.port), rec.path, rec.query === null ? '' : rec.query,
		rec.fragment === null ? '' : rec.fragment, rec.href, rec.origin, rec.pathname].join(RECORD_SEPARATOR);
}
function serializeRecord(rec) {
	var out = rec.scheme + ':';
	var hasHost = rec.host !== null && rec.host !== undefined;
	if (hasHost) {
		out += '//';
		if (rec.username || rec.password) {
			out += rec.username;
			if (rec.password) out += ':' + rec.password;
			out += '@';
		}
		out += rec.host;
		if (rec.port !== null && rec.port !== undefined) out += ':' + rec.port;
	}
	if (rec.opaque) out += rec.path;
	else {
		var path = rec.path;
		// Two segments or more, the first one empty: "/." keeps that
		// segment from reparsing as a host.
		if (!hasHost && path.length > 1 && path.charAt(1) === '/') path = '/.' + path;
		if (hasHost && path === '' && /^(ftp|file|http|https|ws|wss)$/.test(rec.scheme)) path = '/';
		out += path;
	}
	if (rec.query !== null && rec.query !== undefined) out += '?' + rec.query;
	if (rec.fragment !== null && rec.fragment !== undefined) out += '#' + rec.fragment;
	return out;
}
function updateOwner(params) {
	var owner = params[OWNER];
	if (!owner) return;
	var rec = owner[RECORD], serialized = params.toString();
	if (serialized === '') rec.query = null;
	else rec.query = serialized;
	rec.href = serializeRecord(rec);
}
function afterMutation(params) { updateOwner(params); }

function URLSearchParams(init) {
	if (!(this instanceof URLSearchParams)) throw typeError('Constructor URLSearchParams requires new');
	hide(this, LIST, []);
	hide(this, OWNER, null);
	var list = this[LIST], self = this;
	function addPair(name, value) { list.push([usv(name), usv(value)]); }
	function pairValues(pair) {
		if (!pair || (typeof pair !== 'object' && typeof pair !== 'function') || typeof Symbol === 'undefined') throw typeError('Each query pair must be an iterable [name, value] tuple');
		var method = pair[Symbol.iterator];
		if (typeof method !== 'function') throw typeError('Each query pair must be an iterable [name, value] tuple');
		var iterator = method.call(pair), values = [], step;
		while (true) {
			step = iterator.next();
			if (!step || typeof step !== 'object') throw typeError('Invalid iterator result');
			if (step.done) break;
			values.push(step.value);
			if (values.length > 2) throw typeError('Each query pair must contain exactly two items');
		}
		if (values.length !== 2) throw typeError('Each query pair must contain exactly two items');
		return values;
	}
	if (init !== undefined) {
		if ((typeof init === 'object' && init !== null) || typeof init === 'function') {
			var iteratorMethod = typeof Symbol === 'undefined' ? undefined : init[Symbol.iterator];
			if (iteratorMethod !== undefined && iteratorMethod !== null) {
				if (typeof iteratorMethod !== 'function') throw typeError('Symbol.iterator is not callable');
				var iterator = iteratorMethod.call(init);
				while (true) {
					var next = iterator.next();
					if (!next || typeof next !== 'object') throw typeError('Invalid iterator result');
					if (next.done) break;
					var pair = pairValues(next.value);
					addPair(pair[0], pair[1]);
				}
			} else {
				var converted = {}, keys = Object.keys(init), i, key;
				for (i = 0; i < keys.length; i++) {
					key = usv(keys[i]);
					converted[key] = usv(init[keys[i]]);
				}
				var convertedKeys = Object.keys(converted);
				for (i = 0; i < convertedKeys.length; i++) list.push([convertedKeys[i], converted[convertedKeys[i]]]);
			}
		} else {
			var input = usv(init);
			if (input.charAt(0) === '?') input = input.slice(1);
			setPairs(this, goFormParse(input));
		}
	}
}

hideMethod(URLSearchParams.prototype, 'append', function(name, value) {
	var self = spBrand(this);
	self[LIST].push([usv(name), usv(value)]);
	afterMutation(self);
}, 2);
hideMethod(URLSearchParams.prototype, 'delete', function(name, value) {
	var self = spBrand(this), n = usv(name), list = self[LIST], hasValue = value !== undefined, v;
	if (hasValue) v = usv(value);
	for (var i = 0; i < list.length;) {
		if (list[i][0] === n && (!hasValue || list[i][1] === v)) list.splice(i, 1);
		else i++;
	}
	afterMutation(self);
}, 1);
hideMethod(URLSearchParams.prototype, 'get', function(name) {
	var self = spBrand(this), n = usv(name), list = self[LIST];
	for (var i = 0; i < list.length; i++) if (list[i][0] === n) return list[i][1];
	return null;
}, 1);
hideMethod(URLSearchParams.prototype, 'getAll', function(name) {
	var self = spBrand(this), n = usv(name), list = self[LIST], out = [];
	for (var i = 0; i < list.length; i++) if (list[i][0] === n) out.push(list[i][1]);
	return out;
}, 1);
hideMethod(URLSearchParams.prototype, 'has', function(name, value) {
	var self = spBrand(this), n = usv(name), list = self[LIST], hasValue = value !== undefined, v;
	if (hasValue) v = usv(value);
	for (var i = 0; i < list.length; i++) if (list[i][0] === n && (!hasValue || list[i][1] === v)) return true;
	return false;
}, 1);
hideMethod(URLSearchParams.prototype, 'set', function(name, value) {
	var self = spBrand(this), n = usv(name), v = usv(value), list = self[LIST], found = false;
	for (var i = 0; i < list.length;) {
		if (list[i][0] === n) {
			if (!found) { list[i][1] = v; found = true; i++; }
			else list.splice(i, 1);
		} else i++;
	}
	if (!found) list.push([n, v]);
	afterMutation(self);
}, 2);
hideMethod(URLSearchParams.prototype, 'sort', function() {
	var self = spBrand(this), list = self[LIST], decorated = [], i;
	for (i = 0; i < list.length; i++) decorated.push({ pair: list[i], index: i });
	decorated.sort(function(a, b) {
		var x = a.pair[0], y = b.pair[0];
		if (x < y) return -1;
		if (x > y) return 1;
		return a.index - b.index;
	});
	list.length = 0;
	for (i = 0; i < decorated.length; i++) list.push(decorated[i].pair);
	afterMutation(self);
}, 0);
hideMethod(URLSearchParams.prototype, 'forEach', function(callback, thisArg) {
	var self = spBrand(this);
	if (typeof callback !== 'function') throw typeError('callback is not a function');
	for (var i = 0; i < self[LIST].length; i++) {
		var pair = self[LIST][i];
		callback.call(thisArg, pair[1], pair[0], self);
	}
}, 1);
hideMethod(URLSearchParams.prototype, 'toString', function() {
	var self = spBrand(this), list = self[LIST], out = [];
	for (var i = 0; i < list.length; i++) out.push(formEncode(list[i][0]) + '=' + formEncode(list[i][1]));
	return out.join('&');
}, 0);
// WebIDL's default iterator objects of a pair iterator: they inherit from
// the URLSearchParams Iterator prototype object, whose next() reads the
// target's list as it is at each step.
var spIteratorStates = new WeakMap();
var spIteratorPrototype = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())));
Object.defineProperty(spIteratorPrototype, 'next', {
	value: {
		next: function() {
			var state = spIteratorStates.get(Object(this));
			if (state === undefined) throw typeError('Illegal invocation');
			var list = spBrand(state.target)[LIST];
			if (state.index >= list.length) return { value: undefined, done: true };
			var pair = list[state.index++];
			var value = state.kind === 'keys' ? pair[0] : state.kind === 'values' ? pair[1] : [pair[0], pair[1]];
			return { value: value, done: false };
		}
	}.next,
	writable: true, enumerable: true, configurable: true
});
Object.defineProperty(spIteratorPrototype, Symbol.toStringTag, {
	value: 'URLSearchParams Iterator', writable: false, enumerable: false, configurable: true
});
function makeSPIterator(target, kind) {
	var it = Object.create(spIteratorPrototype);
	spIteratorStates.set(it, { target: target, kind: kind, index: 0 });
	return it;
}
hideMethod(URLSearchParams.prototype, 'entries', function() { return makeSPIterator(spBrand(this), 'entries'); }, 0);
hideMethod(URLSearchParams.prototype, 'keys', function() { return makeSPIterator(spBrand(this), 'keys'); }, 0);
hideMethod(URLSearchParams.prototype, 'values', function() { return makeSPIterator(spBrand(this), 'values'); }, 0);
if (typeof Symbol === 'function' && Symbol.iterator) {
	Object.defineProperty(URLSearchParams.prototype, Symbol.iterator, {
		value: URLSearchParams.prototype.entries, writable: true, configurable: true
	});
}
hideAccessor(URLSearchParams.prototype, 'size', function() { return spBrand(this)[LIST].length; });

function urlBrand(self) {
	if (!self || typeof self !== 'object' || !self[RECORD]) throw typeError('Illegal invocation');
	return self;
}
function installRecord(self, rec) {
	self[RECORD] = rec;
	var params = self[PARAMS];
	if (params) deferPairs(params, rec.query);
}
function makeURL(input, base, hasBase) {
	var encoded = goParse(input, base, hasBase);
	if (!encoded) throw typeError('Invalid URL');
	return decodeRecord(encoded);
}
function URL(url, base) {
	if (!(this instanceof URL)) throw typeError('Constructor URL requires new');
	var input = usv(url), hasBase = base !== undefined, baseInput = hasBase ? usv(base) : '';
	var rec = makeURL(input, baseInput, hasBase);
	hide(this, RECORD, rec);
	var params = new URLSearchParams();
	hide(params, OWNER, this);
	deferPairs(params, rec.query);
	hide(this, PARAMS, params);
}
function mutate(self, property, value) {
	var rec = urlBrand(self)[RECORD];
	var next = goSet(encodeRecord(rec), property, usv(value));
	if (next) installRecord(self, decodeRecord(next));
}

hideAccessor(URL.prototype, 'href', function() {
	return urlBrand(this)[RECORD].href;
}, function(value) {
	var self = urlBrand(this);
	var rec = makeURL(usv(value), '', false);
	installRecord(self, rec);
});
hideAccessor(URL.prototype, 'origin', function() { return urlBrand(this)[RECORD].origin; });
hideAccessor(URL.prototype, 'protocol', function() { return urlBrand(this)[RECORD].scheme + ':'; }, function(value) { mutate(this, 'protocol', value); });
hideAccessor(URL.prototype, 'username', function() { return urlBrand(this)[RECORD].username; }, function(value) { mutate(this, 'username', value); });
hideAccessor(URL.prototype, 'password', function() { return urlBrand(this)[RECORD].password; }, function(value) { mutate(this, 'password', value); });
hideAccessor(URL.prototype, 'host', function() {
	var rec = urlBrand(this)[RECORD];
	if (rec.host === null || rec.host === undefined) return '';
	return rec.host + ((rec.port !== null && rec.port !== undefined) ? ':' + rec.port : '');
}, function(value) { mutate(this, 'host', value); });
hideAccessor(URL.prototype, 'hostname', function() {
	var rec = urlBrand(this)[RECORD];
	return rec.host === null || rec.host === undefined ? '' : rec.host;
}, function(value) { mutate(this, 'hostname', value); });
hideAccessor(URL.prototype, 'port', function() {
	var rec = urlBrand(this)[RECORD];
	return rec.port === null || rec.port === undefined ? '' : String(rec.port);
}, function(value) { mutate(this, 'port', value); });
hideAccessor(URL.prototype, 'pathname', function() { return urlBrand(this)[RECORD].pathname; }, function(value) { mutate(this, 'pathname', value); });
hideAccessor(URL.prototype, 'search', function() {
	var rec = urlBrand(this)[RECORD];
	return rec.query === null || rec.query === undefined || rec.query === '' ? '' : '?' + rec.query;
}, function(value) { mutate(this, 'search', value); });
hideAccessor(URL.prototype, 'hash', function() {
	var rec = urlBrand(this)[RECORD];
	return rec.fragment === null || rec.fragment === undefined || rec.fragment === '' ? '' : '#' + rec.fragment;
}, function(value) { mutate(this, 'hash', value); });
hideAccessor(URL.prototype, 'searchParams', function() { return urlBrand(this)[PARAMS]; });
hideMethod(URL.prototype, 'toString', function() { return urlBrand(this)[RECORD].href; }, 0);
hideMethod(URL.prototype, 'toJSON', function() { return urlBrand(this)[RECORD].href; }, 0);

function urlParseStatic(url, base) {
	try { return new URL(url, base); } catch (e) { return null; }
}
hideMethod(URL, 'parse', urlParseStatic, 1);

// The polyfills installed later (fetch's Request and Response) parse URLs
// through this: the URL record for the USV strings input and base (or no
// base when it is null or undefined), or null for failure. It makes no URL
// or URLSearchParams object.
var webInternal = globalThis.__ramuneWebInternal;
if (!webInternal) {
	webInternal = {};
	Object.defineProperty(globalThis, '__ramuneWebInternal', {
		value: webInternal, writable: false, enumerable: false, configurable: true
	});
}
webInternal.parseURL = function(input, base) {
	var encoded = base === null || base === undefined ? goParse(input, '', false) : goParse(input, base, true);
	return encoded ? decodeRecord(encoded) : null;
};
// The URL record of the creation URL of the environment scripts run in, or
// null. A Runtime is no document or worker, so it has one only when the
// embedder gives the global a location, as the WPT shell does: fetch()
// resolves relative URLs against it, and the environment's origin is its
// origin. https://html.spec.whatwg.org/#concept-environment-creation-url
webInternal.creationURL = function() {
	var href;
	try {
		if (typeof location === 'undefined' || !location || !location.href) return null;
		href = String(location.href);
	} catch (e) {
		return null;
	}
	return webInternal.parseURL(href, null);
};
// The serialization of the environment's origin: that of its creation URL,
// or "null", which serializes an opaque origin, without one.
webInternal.environmentOrigin = function() {
	var url = webInternal.creationURL();
	return url === null ? 'null' : url.origin;
};
hideMethod(URL, 'canParse', function(url, base) {
	try { new URL(url, base); return true; } catch (e) { return false; }
}, 1);

function finishConstructor(ctor, name, length) {
	try { Object.defineProperty(ctor, 'name', { value: name, configurable: true }); } catch (e) {}
	Object.defineProperty(ctor, 'length', { value: length, configurable: true });
	Object.defineProperty(ctor, 'prototype', { writable: false });
	Object.defineProperty(ctor.prototype, 'constructor', { value: ctor, writable: true, configurable: true });
	if (typeof Symbol === 'function' && Symbol.toStringTag) {
		Object.defineProperty(ctor.prototype, Symbol.toStringTag, { value: name, configurable: true });
	}
	Object.defineProperty(globalThis, name, { value: ctor, writable: true, configurable: true });
}
finishConstructor(URLSearchParams, 'URLSearchParams', 0);
finishConstructor(URL, 'URL', 1);
})();
`
}

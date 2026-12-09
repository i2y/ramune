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
// nodeErrorOr(code, args, fallback) is the error Node's own JavaScript
// throws, new codes[code](...args) of its internal/errors, once NodeCompat
// gives it (webInternal.nodeError, nodecompat.go); without NodeCompat it is
// fallback, the error of the web platform's API.
function nodeErrorOr(code, args, fallback) {
	var internal = globalThis.__ramuneWebInternal;
	var make = internal === undefined ? undefined : internal.nodeError;
	return typeof make === 'function' ? make(code, args) : fallback;
}
// missingArguments(name, length, count, names) is the error of an operation
// called with count arguments where it requires length: Node's
// ERR_MISSING_ARGS for names, or the web platform's TypeError.
function missingArguments(name, length, count, names) {
	return nodeErrorOr('ERR_MISSING_ARGS', names, typeError(name + ' requires at least ' + length + ' argument' + (length > 1 ? 's' : '') + ', but only ' + count + ' present'));
}
// invalidURL(input, base) is what node_url.cc's ThrowInvalidURL throws
// where a URL does not parse: a TypeError with Node's code, the input, and
// the base when there is one.
function invalidURL(input, base) {
	var error = typeError('Invalid URL');
	error.code = 'ERR_INVALID_URL';
	error.input = input;
	if (base !== undefined) error.base = base;
	return error;
}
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
// when it is called with fewer arguments than that (missingArguments, for
// the arguments argNames names, as Node's ERR_MISSING_ARGS names them). An
// operation of an interface takes a brand check, which comes first.
function hideMethod(obj, name, fn, length, argNames, brand) {
	var method = fn;
	if (length > 0) {
		method = function() {
			if (brand !== undefined) brand(this);
			if (arguments.length < length) throw missingArguments(name, length, arguments.length, argNames);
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
	if (!self || typeof self !== 'object' || !self[LIST]) throw nodeErrorOr('ERR_INVALID_THIS', ['URLSearchParams'], typeError('Illegal invocation'));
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
	function invalidTuple(message) {
		return nodeErrorOr('ERR_INVALID_TUPLE', ['Each query pair', '[name, value]'], typeError(message));
	}
	function pairValues(pair) {
		if (!pair || (typeof pair !== 'object' && typeof pair !== 'function') || typeof Symbol === 'undefined') throw invalidTuple('Each query pair must be an iterable [name, value] tuple');
		var method = pair[Symbol.iterator];
		if (typeof method !== 'function') throw invalidTuple('Each query pair must be an iterable [name, value] tuple');
		var iterator = method.call(pair), values = [], step;
		while (true) {
			step = iterator.next();
			if (!step || typeof step !== 'object') throw typeError('Invalid iterator result');
			if (step.done) break;
			values.push(step.value);
			if (values.length > 2) throw invalidTuple('Each query pair must contain exactly two items');
		}
		if (values.length !== 2) throw invalidTuple('Each query pair must contain exactly two items');
		return values;
	}
	if (init !== undefined) {
		if ((typeof init === 'object' && init !== null) || typeof init === 'function') {
			var iteratorMethod = typeof Symbol === 'undefined' ? undefined : init[Symbol.iterator];
			if (iteratorMethod !== undefined && iteratorMethod !== null) {
				if (typeof iteratorMethod !== 'function') throw nodeErrorOr('ERR_ARG_NOT_ITERABLE', ['Query pairs'], typeError('Symbol.iterator is not callable'));
				var iterator = iteratorMethod.call(init);
				while (true) {
					var next = iterator.next();
					if (!next || typeof next !== 'object') throw typeError('Invalid iterator result');
					if (next.done) break;
					var pair = pairValues(next.value);
					addPair(pair[0], pair[1]);
				}
			} else {
				// record<USVString, USVString>: the own enumerable keys,
				// symbols too, whose conversion to a string throws. Keys
				// that convert to the same string keep the first one's
				// place and the last one's value; a key named __proto__ is
				// a key like any other.
				var converted = Object.create(null), keys = Reflect.ownKeys(init), i, key, desc;
				for (i = 0; i < keys.length; i++) {
					desc = Reflect.getOwnPropertyDescriptor(init, keys[i]);
					if (desc === undefined || !desc.enumerable) continue;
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
}, 2, ['name', 'value'], spBrand);
hideMethod(URLSearchParams.prototype, 'delete', function(name, value) {
	var self = spBrand(this), n = usv(name), list = self[LIST], hasValue = value !== undefined, v;
	if (hasValue) v = usv(value);
	for (var i = 0; i < list.length;) {
		if (list[i][0] === n && (!hasValue || list[i][1] === v)) list.splice(i, 1);
		else i++;
	}
	afterMutation(self);
}, 1, ['name'], spBrand);
hideMethod(URLSearchParams.prototype, 'get', function(name) {
	var self = spBrand(this), n = usv(name), list = self[LIST];
	for (var i = 0; i < list.length; i++) if (list[i][0] === n) return list[i][1];
	return null;
}, 1, ['name'], spBrand);
hideMethod(URLSearchParams.prototype, 'getAll', function(name) {
	var self = spBrand(this), n = usv(name), list = self[LIST], out = [];
	for (var i = 0; i < list.length; i++) if (list[i][0] === n) out.push(list[i][1]);
	return out;
}, 1, ['name'], spBrand);
hideMethod(URLSearchParams.prototype, 'has', function(name, value) {
	var self = spBrand(this), n = usv(name), list = self[LIST], hasValue = value !== undefined, v;
	if (hasValue) v = usv(value);
	for (var i = 0; i < list.length; i++) if (list[i][0] === n && (!hasValue || list[i][1] === v)) return true;
	return false;
}, 1, ['name'], spBrand);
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
}, 2, ['name', 'value'], spBrand);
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
// Node's forEach counts no arguments: it validates the callback.
function urlSearchParamsForEach(callback, thisArg) {
	var self = spBrand(this);
	if (typeof callback !== 'function') {
		throw nodeErrorOr('ERR_INVALID_ARG_TYPE', ['callback', 'Function', callback],
			arguments.length < 1 ? missingArguments('forEach', 1, 0, ['callback']) : typeError('callback is not a function'));
	}
	for (var i = 0; i < self[LIST].length; i++) {
		var pair = self[LIST][i];
		callback.call(thisArg, pair[1], pair[0], self);
	}
}
hideMethod(URLSearchParams.prototype, 'forEach', urlSearchParamsForEach, 0);
Object.defineProperty(urlSearchParamsForEach, 'length', { value: 1, configurable: true });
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
// parseURLArguments(url, base) is the URL record of the constructor's
// arguments, converted as Web IDL converts them, or null where they are not
// a URL; it throws invalidURL's error for that with throwing.
function parseURLArguments(url, base, throwing) {
	var input = usv(url), hasBase = base !== undefined, baseInput = hasBase ? usv(base) : '';
	var encoded = goParse(input, baseInput, hasBase);
	if (!encoded) {
		if (throwing) throw invalidURL(input, hasBase ? baseInput : undefined);
		return null;
	}
	return decodeRecord(encoded);
}
function initURL(self, rec) {
	hide(self, RECORD, rec);
	var params = new URLSearchParams();
	hide(params, OWNER, self);
	deferPairs(params, rec.query);
	hide(self, PARAMS, params);
	return self;
}
function URL(url, base) {
	if (!(this instanceof URL)) throw typeError('Constructor URL requires new');
	if (arguments.length === 0) throw missingArguments('URL', 1, 0, ['url']);
	initURL(this, parseURLArguments(url, base, true));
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
	// Node's href setter throws its ERR_INVALID_URL with the string it was
	// given, before the conversion to a USV string.
	var input = webidlString(value);
	var encoded = goParse(usv(input), '', false);
	if (!encoded) throw nodeErrorOr('ERR_INVALID_URL', [input], invalidURL(input));
	installRecord(self, decodeRecord(encoded));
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

// URL.parse and URL.canParse convert their arguments as the constructor
// does, which throws for a Symbol; only a failure to parse is null or false.
var URLPrototype = URL.prototype;
function urlParseStatic(url, base) {
	var rec = parseURLArguments(url, base, false);
	return rec === null ? null : initURL(Object.create(URLPrototype), rec);
}
hideMethod(URL, 'parse', urlParseStatic, 1, ['url']);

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
// The platform objects installed later (webfile.go) throw Node's errors as
// this file does.
webInternal.nodeErrorOr = nodeErrorOr;
webInternal.parseURL = function(input, base) {
	var encoded = base === null || base === undefined ? goParse(input, '', false) : goParse(input, base, true);
	return encoded ? decodeRecord(encoded) : null;
};
// installLocation (location.go) adds creationURL and environmentOrigin.
hideMethod(URL, 'canParse', function(url, base) {
	return parseURLArguments(url, base, false) !== null;
}, 1, ['url']);

// Node's util.inspect of URLs, search parameters and their iterators
// (lib/internal/url.js); the inspect module loads on first use. Node's URL
// also shows its URLContext with showHidden, which Ramune does not have.
var ramuneUtil = globalThis.__ramuneUtil;
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
function nodeInspect(value, options) {
	return ramuneUtil.load().inspect(value, options);
}
// The inspect.custom method of methods, as a class method of proto.
function defineInspect(proto, methods) {
	Object.defineProperty(proto, customInspectSymbol, {
		value: methods[customInspectSymbol], writable: true, enumerable: false, configurable: true
	});
}
defineInspect(spIteratorPrototype, {
	[customInspectSymbol](recurseTimes, ctx) {
		var state = spIteratorStates.get(Object(this));
		if (state === undefined)
			throw nodeErrorOr('ERR_INVALID_THIS', ['URLSearchParamsIterator'], typeError('Illegal invocation'));

		if (typeof recurseTimes === 'number' && recurseTimes < 0)
			return ctx.stylize('[Object]', 'special');

		var innerOpts = { ...ctx };
		if (recurseTimes !== null) {
			innerOpts.depth = recurseTimes - 1;
		}
		// The pairs from the iterator's place on: Node's list is flat, with
		// an index twice this one.
		var list = spBrand(state.target)[LIST];
		var output = [];
		for (var i = state.index; i < list.length; i++) {
			if (state.kind === 'keys') output.push(list[i][0]);
			else output.push(state.kind === 'values' ? list[i][1] : [list[i][0], list[i][1]]);
		}
		var hasBreak = nodeInspect(output, innerOpts).includes('\n');
		var outputStrs = output.map(function(p) { return nodeInspect(p, innerOpts); });
		var outputStr;
		if (hasBreak) {
			outputStr = '\n  ' + outputStrs.join(',\n  ');
		} else {
			outputStr = ' ' + outputStrs.join(', ');
		}
		return this[Symbol.toStringTag] + ' {' + outputStr + ' }';
	}
});
defineInspect(URLSearchParams.prototype, {
	[customInspectSymbol](recurseTimes, ctx) {
		var list = spBrand(this)[LIST];

		if (typeof recurseTimes === 'number' && recurseTimes < 0)
			return ctx.stylize('[Object]', 'special');

		var separator = ', ';
		var innerOpts = { ...ctx };
		if (recurseTimes !== null) {
			innerOpts.depth = recurseTimes - 1;
		}
		var innerInspect = function(v) { return nodeInspect(v, innerOpts); };

		var output = [];
		for (var i = 0; i < list.length; i++)
			output.push(innerInspect(list[i][0]) + ' => ' + innerInspect(list[i][1]));

		var removeColors = ramuneUtil.requireNode('internal/util').removeColors;
		var length = -separator.length;
		for (var j = 0; j < output.length; j++) {
			length += removeColors(output[j]).length + separator.length;
		}
		if (length > ctx.breakLength) {
			return this.constructor.name + ' {\n' +
			'  ' + output.join(',\n  ') + ' }';
		} else if (output.length) {
			return this.constructor.name + ' { ' +
			output.join(separator) + ' }';
		}
		return this.constructor.name + ' {}';
	}
});
defineInspect(URL.prototype, {
	[customInspectSymbol](depth, opts) {
		if (typeof depth === 'number' && depth < 0)
			return this;

		var constructor = ramuneUtil.requireNode('internal/util').getConstructorOf(this) || URL;
		var obj = { __proto__: { constructor: constructor } };

		obj.href = this.href;
		obj.origin = this.origin;
		obj.protocol = this.protocol;
		obj.username = this.username;
		obj.password = this.password;
		obj.host = this.host;
		obj.hostname = this.hostname;
		obj.port = this.port;
		obj.pathname = this.pathname;
		obj.search = this.search;
		obj.searchParams = this.searchParams;
		obj.hash = this.hash;

		return constructor.name + ' ' + nodeInspect(obj, opts);
	}
});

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

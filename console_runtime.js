// SPDX-License-Identifier: MIT
// Console Standard implementation. Inspection and util.format are provided by
// Ramune's port of Node.js v26.14.0 lib/internal/util/inspect.js, loaded on
// first use through the bridge installed by inspect_shims.js.

(function() {
'use strict';

var utilBridge = globalThis.__ramuneUtil;
// Ekuma's trace of an error, which console.trace reads as the engine
// recorded it (V8's stack trace API, stacktrace_ekuma.js, formats stack
// reads); JavaScriptCore's is the stack property.
var stackTraceHooks = globalThis.__ramuneStackTrace;
var rawErrorStack = stackTraceHooks !== undefined ? stackTraceHooks.rawStack : function(error) { return error.stack; };
var loadUtilModule = utilBridge.load;
var inspectTypes = utilBridge.types;

// Capture the intrinsics and host bridges used for the console's own
// bookkeeping before user code can patch or replace them.
var reflectApply = Reflect.apply;
var functionBind = Function.prototype.bind;
var functionCall = Function.prototype.call;
var uncurryThis = reflectApply(functionBind, functionBind, [functionCall]);
var arrayCtor = Array;
var arrayJoinRaw = arrayCtor.prototype.join;
var arrayPushRaw = arrayCtor.prototype.push;
var arrayPopRaw = arrayCtor.prototype.pop;
var arraySliceRaw = arrayCtor.prototype.slice;
var arrayIndexOfRaw = arrayCtor.prototype.indexOf;
var arrayConcatRaw = arrayCtor.prototype.concat;
var arrayUnshiftRaw = arrayCtor.prototype.unshift;
var stringCtor = String;
var numberCtor = Number;
var stringCharAtRaw = String.prototype.charAt;
var stringSplitRaw = String.prototype.split;
var stringIndexOfRaw = String.prototype.indexOf;
var stringSliceRaw = String.prototype.slice;
var numberToFixedRaw = Number.prototype.toFixed;
var regExpExecRaw = RegExp.prototype.exec;
var objectKeys = Object.keys;
var objectGetOwnPropertyNames = Object.getOwnPropertyNames;
var objectDefineProperty = Object.defineProperty;
var objectCreate = Object.create;
var objectSetPrototypeOf = Object.setPrototypeOf;
var objectPrototype = Object.prototype;
var parseIntFn = parseInt;
var parseFloatFn = parseFloat;
var mathFloor = Math.floor;
var mathMax = Math.max;
var mapCtor = Map;
var mapGetRaw = Map.prototype.get;
var mapSetRaw = Map.prototype.set;
var mapHasRaw = Map.prototype.has;
var mapDeleteRaw = Map.prototype.delete;
var mapForEachRaw = Map.prototype.forEach;
var setForEachRaw = Set.prototype.forEach;
var dateNow = Date.now;
var errorCtor = Error;
var symbolToStringTag = Symbol.toStringTag;

// Uncurried once at install from the raw values captured above, so patching
// builtins later cannot change them. Binding these costs a few microseconds;
// the inspect module is what loads on first use.
var stringIndexOf = uncurryThis(stringIndexOfRaw);
var arrayJoin = uncurryThis(arrayJoinRaw);
var arrayPush = uncurryThis(arrayPushRaw);
var arrayPop = uncurryThis(arrayPopRaw);
var arraySlice = uncurryThis(arraySliceRaw);
var arrayIndexOf = uncurryThis(arrayIndexOfRaw);
var arrayConcat = uncurryThis(arrayConcatRaw);
var arrayUnshift = uncurryThis(arrayUnshiftRaw);
var stringCharAt = uncurryThis(stringCharAtRaw);
var stringSplit = uncurryThis(stringSplitRaw);
var stringSlice = uncurryThis(stringSliceRaw);
var numberToFixed = uncurryThis(numberToFixedRaw);
var regExpExec = uncurryThis(regExpExecRaw);
var mapGet = uncurryThis(mapGetRaw);
var mapSet = uncurryThis(mapSetRaw);
var mapHas = uncurryThis(mapHasRaw);
var mapDelete = uncurryThis(mapDeleteRaw);
var mapForEach = uncurryThis(mapForEachRaw);
var setForEach = uncurryThis(setForEachRaw);
var goStdoutRaw = globalThis.__go_stdout_raw;
var goStderrRaw = globalThis.__go_stderr_raw;
var goStdioTTY = globalThis.__go_stdio_tty;
var goConsoleShouldColor = globalThis.__go_console_should_color;
var goConsoleNow = globalThis.__go_console_now;

// With Node.js compatibility, the sinks of Node's global console, which
// nodecompat.go sets through utilBridge.setConsoleSinks before user code
// runs: nodeWrite(stream, text) writes text through process.stdout or
// process.stderr and returns true, or returns false for the console to
// write it itself; nodePublish(name, args) publishes the arguments of a call
// to the diagnostics channel console.<name>; nodeClear() clears a terminal
// through process.stdout.
var nodeWrite = null;
var nodePublish = null;
var nodeClear = null;
var nodeShouldColorize = null;
var nodeFormattingWarning = null;
objectDefineProperty(utilBridge, 'setConsoleSinks', {
	value: function setConsoleSinks(write, publish, clear, shouldColorize, formattingWarning) {
		nodeWrite = write;
		nodePublish = publish;
		nodeClear = clear;
		nodeShouldColorize = shouldColorize;
		nodeFormattingWarning = formattingWarning;
	},
	writable: false,
	enumerable: false,
	configurable: true
});
// The arguments Node's console publishes for a call: those of log, info,
// debug, warn and error, and those of the calls of this.log, this.warn and
// this.error that its other methods make (lib/internal/console/constructor.js).
function publish(name, args) {
	if (nodePublish !== null) nodePublish(name, args);
}

var inspectFn;
function inspect(value, options) {
	if (inspectFn === undefined) inspectFn = loadUtilModule().inspect;
	return inspectFn(value, options);
}

function spaces(n) { return arrayJoin(arrayCtor(n + 1), ' '); }

// Console Standard Formatter. Unlike util.format, the standard has no %j
// conversion. https://console.spec.whatwg.org/#formatter
function consoleFormat(args, stream) {
	var colorStream = stream === 'stderr' ? 'stderr' : 'stdout';
	// Colors are decided once per call, as Node's console decides its inspect
	// options for each write, but only when a value is inspected: not for
	// output made only of strings and numeric conversions. Besides keeping
	// process.env unread there, this keeps Node's color modules out of plain
	// string output.
	var useColors;
	function inspectColored(value, options) {
		if (useColors === undefined) useColors = consoleColors(colorStream);
		options.colors = useColors;
		return inspect(value, options);
	}
	if (!args.length) return '';
	if (args.length === 1 || typeof args[0] !== 'string') {
		var plain = '';
		for (var p = 0; p < args.length; p++) {
			if (p) plain += ' ';
			plain += typeof args[p] === 'string' ? args[p] : inspectColored(args[p], {});
		}
		return plain;
	}
	var first = args[0], output = '', argIndex = 1;
	for (var i = 0; i < first.length; i++) {
		var ch = stringCharAt(first, i);
		if (ch !== '%' || i + 1 >= first.length) { output += ch; continue; }
		var spec = stringCharAt(first, ++i);
		if (argIndex >= args.length) { output += '%' + spec; continue; }
		var arg = args[argIndex];
		if (spec === 's') {
			try { output += stringCtor(arg); }
			catch (e) { output += inspectColored(arg, {}); }
			argIndex++;
		}
		else if (spec === 'd' || spec === 'i') { output += typeof arg === 'symbol' ? 'NaN' : stringCtor(parseIntFn(arg, 10)); argIndex++; }
		else if (spec === 'f') { output += typeof arg === 'symbol' ? 'NaN' : stringCtor(parseFloatFn(arg)); argIndex++; }
		else if (spec === 'o') { output += inspectColored(arg, { showHidden: true, showProxy: true, depth: 4 }); argIndex++; }
		else if (spec === 'O') { output += inspectColored(arg, {}); argIndex++; }
		else if (spec === 'c') { argIndex++; }
		else if (spec === '%') { output += '%'; }
		else output += '%' + spec;
	}
	// The formatted first argument is the first of the printed elements even
	// when it is empty, so a space precedes every remaining one.
	for (; argIndex < args.length; argIndex++) {
		output += ' ';
		output += typeof args[argIndex] === 'string' ? args[argIndex] : inspectColored(args[argIndex], {});
	}
	return output;
}
function consoleInspectOptions(stderrStream) {
	return { colors: consoleColors(stderrStream ? 'stderr' : 'stdout') };
}
function consoleColors(which) {
	// NodeCompat decides through Node's internal/util/colors on the stream the
	// console writes to. A bare runtime uses the same rules translated in
	// internal/nodecolor over the Go process's environment.
	if (nodeShouldColorize !== null) return !!nodeShouldColorize(which);
	return typeof goConsoleShouldColor === 'function' && !!goConsoleShouldColor(which === 'stderr' ? 2 : 1);
}
// Node's log, info, debug, warn and error format with options except for a
// single string. That distinction decides where FORCE_COLOR's warning can
// appear; formatting itself may still take the runtime's fast path.
function formatsWithOptions(args) {
	return !(args.length === 1 && typeof args[0] === 'string');
}
function noteFormattingWithOptions(stream, args) {
	if (nodeFormattingWarning !== null && formatsWithOptions(args)) nodeFormattingWarning(stream);
}
function writeLine(stream, text) {
	if (nodeWrite !== null && nodeWrite(stream, text + '\n')) return;
	if (stream === 'stderr') goStderrRaw(text + '\n');
	else goStdoutRaw(text + '\n');
}

var consoleObject = globalThis.console;
if (consoleObject !== undefined) {
	// JavaScriptCore's console. Its methods are replaced below, and those the
	// runtime does not define (record, screenshot, takeHeapSnapshot, ...) go,
	// so that the console is the same on both engines.
	var engineKeys = objectGetOwnPropertyNames(consoleObject);
	for (var ki = 0; ki < engineKeys.length; ki++) delete consoleObject[engineKeys[ki]];
} else {
	// Web IDL namespace object creation.
	// https://console.spec.whatwg.org/#console-namespace
	consoleObject = {};
	objectSetPrototypeOf(consoleObject, objectCreate(objectPrototype));
	objectDefineProperty(globalThis, 'console', {
		value: consoleObject,
		writable: true,
		enumerable: false,
		configurable: true
	});
	objectDefineProperty(consoleObject, symbolToStringTag, {
		value: 'console',
		writable: false,
		enumerable: false,
		configurable: true
	});
}

var groupStack = [];
var countMap = new mapCtor();
var timerTable = new mapCtor();
function indentation() { return spaces(groupStack.length * 2); }
function printer(stream, args, newline) {
	// Console Standard Printer. Group indentation is prepended to every line.
	// https://console.spec.whatwg.org/#printer
	var text = consoleFormat(args, stream);
	var prefix = indentation();
	if (prefix) text = prefix + arrayJoin(stringSplit(text, '\n'), '\n' + prefix);
	if (newline === false && stringCharAt(text, text.length - 1) === '\n') text = stringSlice(text, 0, -1);
	writeLine(stream, text);
}
function logger(stream, args) {
	// Console Standard Logger and Formatter entry point.
	// https://console.spec.whatwg.org/#logger
	printer(stream, args, true);
}
function labelOf(value) {
	// Web IDL DOMString conversion with the default label "default".
	// https://console.spec.whatwg.org/#counting
	if (value === undefined) return 'default';
	if (typeof value === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	return stringCtor(value);
}
function warning(message) {
	writeLine('stderr', 'Warning: ' + message);
}
function formatDuration(ms) {
	// Port of Node's formatTime in internal/util/debuglog.
	var hours = 0, minutes = 0, seconds = 0;
	if (ms >= 1000) {
		if (ms >= 60000) {
			if (ms >= 3600000) {
				hours = mathFloor(ms / 3600000);
				ms = ms % 3600000;
			}
			minutes = mathFloor(ms / 60000);
			ms = ms % 60000;
		}
		seconds = ms / 1000;
	}
	function pad(value) { return value < 10 ? '0' + value : stringCtor(value); }
	if (hours !== 0 || minutes !== 0) {
		var parts = stringSplit(numberToFixed(seconds, 3), '.');
		var sec = parts[0], fraction = parts[1];
		var prefix = hours !== 0 ? hours + ':' + pad(minutes) : stringCtor(minutes);
		return prefix + ':' + pad(sec) + '.' + fraction + ' (' + (hours !== 0 ? 'h:m' : '') + 'm:ss.mmm)';
	}
	if (seconds !== 0) return numberToFixed(seconds, 3) + 's';
	return stringCtor(numberCtor(numberToFixed(ms, 3))) + 'ms';
}
function now() {
	return typeof goConsoleNow === 'function' ? goConsoleNow() : dateNow();
}
function regexpTest(re, string) {
	return regExpExec(re, string) !== null;
}
function normalizeTrace(stack) {
	// The frames of the caller of console.trace and of its callers, as V8
	// writes them. stack is that of an Error made in traceOp, whose own frame
	// is the first: Ekuma writes V8's lines after an "Error" line, and
	// JavaScriptCore writes "name@location" lines. Frames without a location
	// (global code@, @) run the runtime's own scripts.
	if (typeof stack !== 'string') return '';
	var lines = stringSplit(stack, '\n');
	var out = [];
	var ownFrame = true;
	for (var i = 0; i < lines.length; i++) {
		var line = lines[i];
		if (!line || (i === 0 && regexpTest(/^Error/, line))) continue;
		if (ownFrame) {
			ownFrame = false;
			continue;
		}
		if (regexpTest(/^\s+at\s/, line)) {
			arrayPush(out, line);
			continue;
		}
		if (regexpTest(/^(global code)?@?$/, line)) continue;
		var at = stringIndexOf(line, '@');
		if (at === -1) {
			arrayPush(out, '    at ' + line);
			continue;
		}
		var fn = stringSlice(line, 0, at), loc = stringSlice(line, at + 1) || '<unknown>';
		arrayPush(out, '    at ' + (fn ? fn + ' (' + loc + ')' : loc));
	}
	return arrayJoin(out, '\n');
}
function makeTable(data, properties) {
	// Node.js-compatible tabular rendering used by console.table().
	// https://console.spec.whatwg.org/#table
	if (typeof data !== 'object' || data === null) return consoleFormat([data]);
	var rows = [];
	var columnNames = [];
	var hasValues = false;
	function addColumn(name) {
		if (arrayIndexOf(columnNames, name) === -1 && (!properties || arrayIndexOf(properties, name) !== -1)) arrayPush(columnNames, name);
	}
	function inspectCell(v) { return inspect(v, { depth: 1, colors: consoleColors('stdout') }); }
	var indexName = '(index)';
	if (inspectTypes.isMap(data) || inspectTypes.isSet(data)) {
		indexName = '(iteration index)';
		var n = 0;
		var isMapTable = inspectTypes.isMap(data);
		if (isMapTable) {
			mapForEach(data, function(value, key) {
				var row = { '(index)': stringCtor(n++) };
				row.Key = inspectCell(key);
				row.Values = inspectCell(value);
				arrayPush(rows, row);
			});
		} else {
			setForEach(data, function(value) {
				var row = { '(index)': stringCtor(n++) };
				row.Values = inspectCell(value);
				arrayPush(rows, row);
			});
		}
		columnNames = isMapTable ? ['Key', 'Values'] : ['Values'];
		hasValues = true;
	} else {
		var keys = objectKeys(data);
		for (var ri = 0; ri < keys.length; ri++) {
			var key = keys[ri], item = data[key];
			var row = { '(index)': key };
			if (item !== null && (typeof item === 'object' || typeof item === 'function')) {
				var itemKeys = objectKeys(item);
				for (var ik = 0; ik < itemKeys.length; ik++) addColumn(itemKeys[ik]);
			} else hasValues = true;
			arrayPush(rows, { key: key, row: row, item: item });
		}
		if (properties) columnNames = [];
		for (var ri2 = 0; ri2 < rows.length; ri2++) {
			var rec = rows[ri2], item2 = rec.item;
			if (item2 !== null && (typeof item2 === 'object' || typeof item2 === 'function')) {
				var ks = properties || objectKeys(item2);
				for (var pk = 0; pk < ks.length; pk++) {
					var cn = ks[pk];
					if (properties && arrayIndexOf(columnNames, cn) === -1) arrayPush(columnNames, cn);
					if (!properties && arrayIndexOf(columnNames, cn) === -1) arrayPush(columnNames, cn);
					if (item2[cn] !== undefined) rec.row[cn] = inspectCell(item2[cn]);
				}
			} else rec.row.Values = inspectCell(item2);
		}
		if (hasValues && properties === undefined) arrayPush(columnNames, 'Values');
		var rowObjects = arrayCtor(rows.length);
		for (var rm = 0; rm < rows.length; rm++) rowObjects[rm] = rows[rm].row;
		rows = rowObjects;
	}
	var widths = { '(index)': indexName.length };
	for (var ci = 0; ci < columnNames.length; ci++) widths[columnNames[ci]] = columnNames[ci].length;
	for (var wi = 0; wi < rows.length; wi++) {
		var r = rows[wi];
		widths['(index)'] = mathMax(widths['(index)'], visibleLength(stringCtor(r['(index)'] || '')));
		for (var cj = 0; cj < columnNames.length; cj++) {
			var cn2 = columnNames[cj];
			widths[cn2] = mathMax(widths[cn2], visibleLength(stringCtor(r[cn2] || '')));
		}
	}
	// Escape sequences style a cell but do not occupy its columns.
	function visibleLength(text) {
		var length = 0;
		for (var i = 0; i < text.length; i++) {
			if (stringCharAt(text, i) === '\u001b' && stringCharAt(text, i + 1) === '[') {
				var end = i + 2;
				while (end < text.length && stringCharAt(text, end) !== 'm') end++;
				if (end < text.length) {
					i = end;
					continue;
				}
			}
			length++;
		}
		return length;
	}
	function cell(text, width) { return text + spaces(width - visibleLength(text)); }
	function border(left, mid, right) {
		var cols = [widths['(index)'] + 2];
		for (var bi = 0; bi < columnNames.length; bi++) arrayPush(cols, widths[columnNames[bi]] + 2);
		var line = left;
		for (var bj = 0; bj < cols.length; bj++) {
			line += arrayJoin(arrayCtor(cols[bj] + 1), '─');
			line += bj === cols.length - 1 ? right : mid;
		}
		return line;
	}
	function rowLine(values) {
		var line = '│ ' + cell(values[0], widths['(index)']) + ' ';
		for (var vi = 0; vi < columnNames.length; vi++) line += '│ ' + cell(values[vi + 1], widths[columnNames[vi]]) + ' ';
		return line + '│';
	}
	var header = [indexName];
	for (var hi = 0; hi < columnNames.length; hi++) arrayPush(header, columnNames[hi]);
	var lines = [border('┌', '┬', '┐'), rowLine(header), border('├', '┼', '┤')];
	for (var li = 0; li < rows.length; li++) {
		var rr = rows[li], vals = [stringCtor(rr['(index)'] || '')];
		for (var li2 = 0; li2 < columnNames.length; li2++) arrayPush(vals, stringCtor(rr[columnNames[li2]] || ''));
		arrayPush(lines, rowLine(vals));
	}
	arrayPush(lines, border('└', '┴', '┘'));
	return arrayJoin(lines, '\n');
}

function defineOperation(name, fn) {
	// Web IDL namespace operation attributes.
	// https://console.spec.whatwg.org/#console-namespace
	objectDefineProperty(consoleObject, name, {
		value: fn,
		writable: true,
		enumerable: true,
		configurable: true
	});
}

var assertOp = (...args) => {
	// Console Standard assert.
	// https://console.spec.whatwg.org/#assert
	var condition = !!args[0];
	if (condition) return;
	var data = arraySlice(args, 1);
	if (!data.length) data = ['Assertion failed'];
	else if (typeof data[0] === 'string') data[0] = 'Assertion failed: ' + data[0];
	else arrayUnshift(data, 'Assertion failed');
	publish('warn', data);
	noteFormattingWithOptions('stderr', data);
	printer('stderr', data, true);
};
var clearOp = () => {
	// Console Standard clear. https://console.spec.whatwg.org/#clear
	if (nodeClear !== null) nodeClear();
	else if (typeof goStdioTTY === 'function' && goStdioTTY(1) >= 0) goStdoutRaw('\u001b[1;1H\u001b[0J');
	groupStack.length = 0;
};
var countOp = (...args) => {
	var label = labelOf(args[0]);
	// Console Standard counting. https://console.spec.whatwg.org/#counting
	var count = (mapGet(countMap, label) || 0) + 1;
	mapSet(countMap, label, count);
	var line = [label + ': ' + count];
	publish('log', line);
	printer('stdout', line, true);
};
var countResetOp = (...args) => {
	var label = labelOf(args[0]);
	if (!mapHas(countMap, label)) warning("Count for '" + label + "' does not exist");
	mapDelete(countMap, label);
};
function primitiveConsoleText(value) {
	if (value === undefined) return 'undefined';
	if (value === null) return 'null';
	var type = typeof value;
	if (type === 'string') return value;
	if (type === 'number') return value === 0 && 1 / value < 0 ? '-0' : stringCtor(value);
	if (type === 'bigint') return stringCtor(value) + 'n';
	if (type === 'boolean' || type === 'symbol') return stringCtor(value);
	return null;
}
function fastLog(stream, args) {
	// Fast path for output with no group indentation whose arguments are all
	// primitives, printed without colors (strings print the same with them),
	// unless the first one is a format string.
	// It prints what Logger and Formatter print without loading the inspection
	// module: without colors, inspect() of a primitive is primitiveConsoleText.
	if (groupStack.length !== 0) return false;
	var count = args.length;
	if (count > 1 && typeof args[0] === 'string' && stringIndexOf(args[0], '%') !== -1) return false;
	var text = '';
	var colors;
	for (var i = 0; i < count; i++) {
		var part = primitiveConsoleText(args[i]);
		if (part === null) return false;
		// Colors change the text of the primitives other than strings only,
		// so output of strings does not ask whether there are colors.
		if (typeof args[i] !== 'string') {
			if (colors === undefined) colors = consoleColors(stream);
			if (colors) return false;
		}
		text = i === 0 ? part : text + ' ' + part;
	}
	writeLine(stream, text);
	return true;
}
var debugOp = (...args) => { publish('debug', args); noteFormattingWithOptions('stdout', args); if (!fastLog('stdout', args)) logger('stdout', args); };
var dirOp = (...args) => {
	var item = args[0], options = args[1];
	var opts = { customInspect: false, colors: consoleColors('stdout'), ...options };
	// Printed as the Printer prints, indented by the group stack.
	printer('stdout', [inspect(item, opts)], true);
};
var dirxmlOp = (...args) => { publish('log', args); noteFormattingWithOptions('stdout', args); logger('stdout', args); };
var errorOp = (...args) => { publish('error', args); noteFormattingWithOptions('stderr', args); if (!fastLog('stderr', args)) logger('stderr', args); };
var groupOp = (...args) => {
	// Console Standard grouping. https://console.spec.whatwg.org/#grouping
	if (args.length) {
		publish('log', args);
		noteFormattingWithOptions('stdout', args);
		printer('stdout', args, true);
	}
	arrayPush(groupStack, consoleFormat(args));
};
var groupCollapsedOp = (...args) => {
	if (args.length) {
		publish('log', args);
		noteFormattingWithOptions('stdout', args);
		printer('stdout', args, true);
	}
	arrayPush(groupStack, consoleFormat(args));
};
var groupEndOp = () => { arrayPop(groupStack); };
var infoOp = (...args) => { publish('info', args); noteFormattingWithOptions('stdout', args); if (!fastLog('stdout', args)) logger('stdout', args); };
var logOp = (...args) => { publish('log', args); noteFormattingWithOptions('stdout', args); if (!fastLog('stdout', args)) logger('stdout', args); };
var tableOp = (...args) => {
	var data = args[0];
	var text = makeTable(data, args[1]);
	// Node's table logs data that is not an object, and the table otherwise.
	publish('log', [data === null || typeof data !== 'object' ? data : text]);
	// Printed as the Printer prints, indented by the group stack.
	printer('stdout', [text], true);
};
var timeOp = (...args) => {
	var label = labelOf(args[0]);
	// Console Standard timing. https://console.spec.whatwg.org/#timing
	if (mapHas(timerTable, label)) warning("Label '" + label + "' already exists for console.time()");
	else mapSet(timerTable, label, now());
};
var timeLogOp = (...args) => {
	var label = labelOf(args[0]);
	var data = arraySlice(args, 1);
	if (!mapHas(timerTable, label)) {
		warning("No such label '" + label + "' for console.timeLog()");
		return;
	}
	var elapsed = formatDuration(now() - mapGet(timerTable, label));
	publish('log', arrayConcat(['%s: %s', label, elapsed], data));
	noteFormattingWithOptions('stdout', arrayConcat(['%s: %s', label, elapsed], data));
	printer('stdout', arrayConcat([label + ': ' + elapsed], data), true);
};
var timeEndOp = (...args) => {
	var label = labelOf(args[0]);
	if (!mapHas(timerTable, label)) {
		warning("No such label '" + label + "' for console.timeEnd()");
		return;
	}
	var start = mapGet(timerTable, label);
	mapDelete(timerTable, label);
	var elapsed = formatDuration(now() - start);
	publish('log', ['%s: %s', label, elapsed]);
	noteFormattingWithOptions('stdout', ['%s: %s', label, elapsed]);
	printer('stdout', [label + ': ' + elapsed], true);
};
var traceOp = (...args) => {
	noteFormattingWithOptions('stderr', args);
	var message = args.length ? consoleFormat(args, 'stderr') : 'Trace';
	if (args.length) message = 'Trace: ' + message;
	var e;
	try { throw new errorCtor(''); } catch (err) { e = err; }
	var stack = normalizeTrace(e && rawErrorStack(e));
	var line = [message + (stack ? '\n' + stack : '')];
	publish('error', line);
	printer('stderr', line, true);
};
var warnOp = (...args) => { publish('warn', args); noteFormattingWithOptions('stderr', args); if (!fastLog('stderr', args)) logger('stderr', args); };
// The profile, profileEnd and timeStamp that browsers and Node.js have
// besides the standard's operations report to a profiler, which the runtime
// does not have. As V8's do, they convert their first argument to a string.
function labelToString(args) {
	if (args.length === 0) return;
	if (typeof args[0] === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	stringCtor(args[0]);
}
var profileOp = (...args) => { labelToString(args); };
var profileEndOp = (...args) => { labelToString(args); };
var timeStampOp = (...args) => { labelToString(args); };

// In the order of Node.js's console.
var operations = {
	log: logOp,
	info: infoOp,
	debug: debugOp,
	warn: warnOp,
	error: errorOp,
	dir: dirOp,
	time: timeOp,
	timeEnd: timeEndOp,
	timeLog: timeLogOp,
	trace: traceOp,
	assert: assertOp,
	clear: clearOp,
	count: countOp,
	countReset: countResetOp,
	group: groupOp,
	groupEnd: groupEndOp,
	table: tableOp,
	dirxml: dirxmlOp,
	groupCollapsed: groupCollapsedOp,
	profile: profileOp,
	profileEnd: profileEndOp,
	timeStamp: timeStampOp
};
var opNames = objectKeys(operations);
for (var oi = 0; oi < opNames.length; oi++) {
	var opName = opNames[oi];
	var op = operations[opName];
	try { objectDefineProperty(op, 'name', { value: opName, configurable: true }); } catch (e) {}
	defineOperation(opName, op);
}
})();

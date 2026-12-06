// SPDX-License-Identifier: MIT
// Console Standard implementation. Inspection and util.format are provided by
// Ramune's port of Node.js v26.14.0 lib/internal/util/inspect.js.

(function() {
'use strict';

var nodeInspectBridge = globalThis.__ramuneNodeInspect;
var inspect = nodeInspectBridge.inspect;
var format = nodeInspectBridge.format;
var formatWithOptions = nodeInspectBridge.formatWithOptions;
var stripVTControlCharacters = nodeInspectBridge.stripVTControlCharacters;
var inspectTypes = nodeInspectBridge.types;

function spaces(n) { return new Array(n + 1).join(' '); }

// Console Standard Formatter. Unlike util.format, the standard has no %j
// conversion. https://console.spec.whatwg.org/#formatter
function consoleFormat(args, stream) {
  var useColors = consoleColors(stream === 'stderr' ? 'stderr' : 'stdout');
  if (!args.length) return '';
  if (args.length === 1 || typeof args[0] !== 'string') {
    var plain = '';
    for (var p = 0; p < args.length; p++) {
      if (p) plain += ' ';
      plain += typeof args[p] === 'string' ? args[p] : inspect(args[p], { colors: useColors });
    }
    return plain;
  }
  var first = args[0], output = '', argIndex = 1;
  for (var i = 0; i < first.length; i++) {
    var ch = first.charAt(i);
    if (ch !== '%' || i + 1 >= first.length) { output += ch; continue; }
    var spec = first.charAt(++i);
    if (argIndex >= args.length) { output += '%' + spec; continue; }
    var arg = args[argIndex];
    if (spec === 's') {
      try { output += String(arg); }
      catch (e) { output += inspect(arg, { colors: useColors }); }
      argIndex++;
    }
    else if (spec === 'd' || spec === 'i') { output += typeof arg === 'symbol' ? 'NaN' : String(parseInt(arg, 10)); argIndex++; }
    else if (spec === 'f') { output += typeof arg === 'symbol' ? 'NaN' : String(parseFloat(arg)); argIndex++; }
    else if (spec === 'o') { output += inspect(arg, { showHidden: true, showProxy: true, depth: 4, colors: useColors }); argIndex++; }
    else if (spec === 'O') { output += inspect(arg, { colors: useColors }); argIndex++; }
    else if (spec === 'c') { argIndex++; }
    else if (spec === '%') { output += '%'; }
    else output += '%' + spec;
  }
  for (; argIndex < args.length; argIndex++) {
    if (output) output += ' ';
    output += typeof args[argIndex] === 'string' ? args[argIndex] : inspect(args[argIndex], { colors: useColors });
  }
  return output;
}
function consoleInspectOptions(stderrStream) {
  return { colors: consoleColors(stderrStream ? 'stderr' : 'stdout') };
}
var cachedStreamTTY = {};
function streamIsTTY(which) {
  if (cachedStreamTTY[which] !== undefined) return cachedStreamTTY[which];
  var tty = false;
  try { tty = !!globalThis.__go_tty_isatty(which === 'stderr' ? 2 : 1); } catch (e) {}
  cachedStreamTTY[which] = tty;
  return tty;
}
function consoleColors(which) {
  var p = globalThis.process;
  var tty = streamIsTTY(which);
  if (!p || !p.env) return tty;
  var env = p.env;
  if (env.NODE_DISABLE_COLORS || env.NO_COLOR) return false;
  if (env.FORCE_COLOR !== undefined && env.FORCE_COLOR !== '0' && env.FORCE_COLOR !== 'false') return true;
  if (env.FORCE_COLOR === '0' || env.FORCE_COLOR === 'false') return false;
  return tty;
}
function writeLine(stream, text) {
  if (stream === 'stderr') __go_stderr_raw(text + '\n');
  else __go_stdout_raw(text + '\n');
}

var consoleObject = globalThis.console;
if (consoleObject === undefined) {
  // Web IDL namespace object creation.
  // https://console.spec.whatwg.org/#console-namespace
  consoleObject = {};
  Object.setPrototypeOf(consoleObject, Object.create(Object.prototype));
  Object.defineProperty(globalThis, 'console', {
    value: consoleObject,
    writable: true,
    enumerable: false,
    configurable: true
  });
  Object.defineProperty(consoleObject, Symbol.toStringTag, {
    value: 'console',
    writable: false,
    enumerable: false,
    configurable: true
  });
}

var groupStack = [];
var countMap = new Map();
var timerTable = new Map();
function indentation() { return spaces(groupStack.length * 2); }
function printer(stream, args, newline) {
  // Console Standard Printer. Group indentation is prepended to every line.
  // https://console.spec.whatwg.org/#printer
  var text = consoleFormat(args, stream);
  var prefix = indentation();
  if (prefix) text = prefix + text.split('\n').join('\n' + prefix);
  if (newline === false) writeLine(stream, text.replace(/\n$/, ''));
  else writeLine(stream, text);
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
  return String(value);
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
        hours = Math.floor(ms / 3600000);
        ms = ms % 3600000;
      }
      minutes = Math.floor(ms / 60000);
      ms = ms % 60000;
    }
    seconds = ms / 1000;
  }
  function pad(value) { return value < 10 ? '0' + value : String(value); }
  if (hours !== 0 || minutes !== 0) {
    var parts = seconds.toFixed(3).split('.');
    var sec = parts[0], fraction = parts[1];
    var prefix = hours !== 0 ? hours + ':' + pad(minutes) : String(minutes);
    return prefix + ':' + pad(sec) + '.' + fraction + ' (' + (hours !== 0 ? 'h:m' : '') + 'm:ss.mmm)';
  }
  if (seconds !== 0) return seconds.toFixed(3) + 's';
  return String(Number(ms.toFixed(3))) + 'ms';
}
function now() {
  return typeof globalThis.__go_console_now === 'function' ? globalThis.__go_console_now() : Date.now();
}
function normalizeTrace(stack) {
  if (typeof stack !== 'string') return '';
  var lines = stack.split('\n');
  var out = [];
  for (var i = 0; i < lines.length; i++) {
    var line = lines[i];
    if (!line) continue;
    if (/^(trace|console\.trace|global code)?@?$/.test(line)) continue;
    if (/^\s*at (?:console\.)?trace(?:Op)?\b/.test(line)) continue;
    if (/^(?:trace|traceOp)@/.test(line)) continue;
    if (/^\s+at\s/.test(line)) out.push(line);
    else {
      var at = line.indexOf('@');
      if (at !== -1) {
        var fn = line.slice(0, at), loc = line.slice(at + 1) || '<unknown>';
        if (!/^(?:console\.)?trace(?:Op)?$/.test(fn)) out.push('    at ' + (fn ? fn + ' (' + loc + ')' : loc));
      } else if (i !== 0 || !/^Error/.test(line)) out.push('    at ' + line);
    }
  }
  return out.join('\n');
}
function makeTable(data, properties) {
  // Node.js-compatible tabular rendering used by console.table().
  // https://console.spec.whatwg.org/#table
  if (typeof data !== 'object' || data === null) return consoleFormat([data]);
  var rows = [];
  var columnNames = [];
  var hasValues = false;
  function addColumn(name) {
    if (columnNames.indexOf(name) === -1 && (!properties || properties.indexOf(name) !== -1)) columnNames.push(name);
  }
  function inspectCell(v) { return inspect(v, { depth: 1 }); }
  var indexName = '(index)';
  if (data instanceof Map || data instanceof Set) {
    indexName = '(iteration index)';
    var n = 0;
    data.forEach(function(value, key) {
      var row = { '(index)': String(n++) };
      if (data instanceof Map) {
        row.Key = inspectCell(key);
        row.Values = inspectCell(value);
      } else row.Values = inspectCell(value);
      rows.push(row);
    });
    columnNames = data instanceof Map ? ['Key', 'Values'] : ['Values'];
    hasValues = true;
  } else {
    var keys = Object.keys(data);
    for (var ri = 0; ri < keys.length; ri++) {
      var key = keys[ri], item = data[key];
      var row = { '(index)': key };
      if (item !== null && (typeof item === 'object' || typeof item === 'function')) {
        var itemKeys = Object.keys(item);
        for (var ik = 0; ik < itemKeys.length; ik++) addColumn(itemKeys[ik]);
      } else hasValues = true;
      rows.push({ key: key, row: row, item: item });
    }
    if (properties) columnNames = [];
    for (var ri2 = 0; ri2 < rows.length; ri2++) {
      var rec = rows[ri2], item2 = rec.item;
      if (item2 !== null && (typeof item2 === 'object' || typeof item2 === 'function')) {
        var ks = properties || Object.keys(item2);
        for (var pk = 0; pk < ks.length; pk++) {
          var cn = ks[pk];
          if (properties && columnNames.indexOf(cn) === -1) columnNames.push(cn);
          if (!properties && columnNames.indexOf(cn) === -1) columnNames.push(cn);
          if (item2[cn] !== undefined) rec.row[cn] = inspectCell(item2[cn]);
        }
      } else rec.row.Values = inspectCell(item2);
    }
    if (hasValues && properties === undefined) columnNames.push('Values');
    rows = rows.map(function(rec) { return rec.row; });
  }
  var widths = { '(index)': indexName.length };
  for (var ci = 0; ci < columnNames.length; ci++) widths[columnNames[ci]] = columnNames[ci].length;
  for (var wi = 0; wi < rows.length; wi++) {
    var r = rows[wi];
    widths['(index)'] = Math.max(widths['(index)'], String(r['(index)'] || '').length);
    for (var cj = 0; cj < columnNames.length; cj++) {
      var cn2 = columnNames[cj];
      widths[cn2] = Math.max(widths[cn2], String(r[cn2] || '').length);
    }
  }
  function cell(text, width) { return text + spaces(width - text.length); }
  function border(left, mid, right) {
    var cols = [widths['(index)'] + 2];
    for (var bi = 0; bi < columnNames.length; bi++) cols.push(widths[columnNames[bi]] + 2);
    var line = left;
    for (var bj = 0; bj < cols.length; bj++) {
      line += new Array(cols[bj] + 1).join('─');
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
  for (var hi = 0; hi < columnNames.length; hi++) header.push(columnNames[hi]);
  var lines = [border('┌', '┬', '┐'), rowLine(header), border('├', '┼', '┤')];
  for (var li = 0; li < rows.length; li++) {
    var rr = rows[li], vals = [String(rr['(index)'] || '')];
    for (var li2 = 0; li2 < columnNames.length; li2++) vals.push(String(rr[columnNames[li2]] || ''));
    lines.push(rowLine(vals));
  }
  lines.push(border('└', '┴', '┘'));
  return lines.join('\n');
}

function defineOperation(name, fn) {
  // Web IDL namespace operation attributes.
  // https://console.spec.whatwg.org/#console-namespace
  Object.defineProperty(consoleObject, name, {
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
  var data = args.slice(1);
  if (!data.length) data = ['Assertion failed'];
  else if (typeof data[0] === 'string') data[0] = 'Assertion failed: ' + data[0];
  else data.unshift('Assertion failed');
  printer('stderr', data, true);
};
var clearOp = () => {
  // Console Standard clear. https://console.spec.whatwg.org/#clear
  if (typeof __go_tty_isatty === 'function' && __go_tty_isatty(1)) __go_stdout_raw('\u001b[1;1H\u001b[0J');
  groupStack.length = 0;
};
var countOp = (...args) => {
  var label = labelOf(args[0]);
  // Console Standard counting. https://console.spec.whatwg.org/#counting
  var count = (countMap.get(label) || 0) + 1;
  countMap.set(label, count);
  printer('stdout', [label + ': ' + count], true);
};
var countResetOp = (...args) => {
  var label = labelOf(args[0]);
  if (!countMap.has(label)) warning("Count for '" + label + "' does not exist");
  countMap.delete(label);
};
function primitiveConsoleText(value) {
  if (value === undefined) return 'undefined';
  if (value === null) return 'null';
  var type = typeof value;
  if (type === 'string') return value;
  if (type === 'number') return value === 0 && 1 / value < 0 ? '-0' : String(value);
  if (type === 'bigint') return String(value) + 'n';
  if (type === 'boolean' || type === 'symbol') return String(value);
  return null;
}
function fastStdoutLog(args) {
  // Fast path for the common no-group, no-substitution primitive output.
  // It is observably identical to Logger/Formatter but avoids allocating the
  // inspection context for every write.
  if (groupStack.length !== 0 || consoleColors('stdout')) return false;
  var text = null;
  if (args.length === 1 && typeof args[0] === 'string') {
    text = args[0];
  } else if (args.length === 2 && typeof args[0] === 'string' && args[0].indexOf('%') === -1) {
    var second = primitiveConsoleText(args[1]);
    if (second !== null) text = args[0] + ' ' + second;
  }
  if (text === null) return false;
  __go_stdout_raw(text + '\n');
  return true;
}
var debugOp = (...args) => { if (!fastStdoutLog(args)) logger('stdout', args); };
var dirOp = (...args) => {
  var item = args[0], options = args[1];
  var opts = { customInspect: false, colors: consoleColors('stdout'), ...options };
  writeLine('stdout', inspect(item, opts));
};
var dirxmlOp = (...args) => logger('stdout', args);
var errorOp = (...args) => logger('stderr', args);
var groupOp = (...args) => {
  // Console Standard grouping. https://console.spec.whatwg.org/#grouping
  if (args.length) printer('stdout', args, true);
  groupStack.push(consoleFormat(args));
};
var groupCollapsedOp = (...args) => {
  if (args.length) printer('stdout', args, true);
  groupStack.push(consoleFormat(args));
};
var groupEndOp = () => { groupStack.pop(); };
var infoOp = (...args) => { if (!fastStdoutLog(args)) logger('stdout', args); };
var logOp = (...args) => { if (!fastStdoutLog(args)) logger('stdout', args); };
var tableOp = (...args) => {
  writeLine('stdout', makeTable(args[0], args[1]));
};
var timeOp = (...args) => {
  var label = labelOf(args[0]);
  // Console Standard timing. https://console.spec.whatwg.org/#timing
  if (timerTable.has(label)) warning("Label '" + label + "' already exists for console.time()");
  else timerTable.set(label, now());
};
var timeLogOp = (...args) => {
  var label = labelOf(args[0]);
  var data = args.slice(1);
  if (!timerTable.has(label)) {
    warning("No such label '" + label + "' for console.timeLog()");
    return;
  }
  var elapsed = formatDuration(now() - timerTable.get(label));
  printer('stdout', [label + ': ' + elapsed].concat(data), true);
};
var timeEndOp = (...args) => {
  var label = labelOf(args[0]);
  if (!timerTable.has(label)) {
    warning("No such label '" + label + "' for console.timeEnd()");
    return;
  }
  var start = timerTable.get(label);
  timerTable.delete(label);
  printer('stdout', [label + ': ' + formatDuration(now() - start)], true);
};
var traceOp = (...args) => {
  var message = args.length ? consoleFormat(args) : 'Trace';
  if (args.length) message = 'Trace: ' + message;
  var e;
  try { throw new Error(''); } catch (err) { e = err; }
  var stack = normalizeTrace(e && e.stack);
  printer('stderr', [message + (stack ? '\n' + stack : '')], true);
};
var warnOp = (...args) => logger('stderr', args);

var operations = {
  assert: assertOp,
  clear: clearOp,
  count: countOp,
  countReset: countResetOp,
  debug: debugOp,
  dir: dirOp,
  dirxml: dirxmlOp,
  error: errorOp,
  group: groupOp,
  groupCollapsed: groupCollapsedOp,
  groupEnd: groupEndOp,
  info: infoOp,
  log: logOp,
  table: tableOp,
  time: timeOp,
  timeEnd: timeEndOp,
  timeLog: timeLogOp,
  trace: traceOp,
  warn: warnOp
};
var opNames = Object.keys(operations);
for (var oi = 0; oi < opNames.length; oi++) {
  var opName = opNames[oi];
  var op = operations[opName];
  try { Object.defineProperty(op, 'name', { value: opName, configurable: true }); } catch (e) {}
  defineOperation(opName, op);
}

Object.defineProperty(globalThis, '__ramuneUtil', {
  value: {
    inspect: inspect,
    format: format,
    formatWithOptions: formatWithOptions,
    stripVTControlCharacters: stripVTControlCharacters,
    types: inspectTypes,
    defaultOptions: inspect.defaultOptions,
    colors: inspect.colors,
    styles: inspect.styles,
    custom: inspect.custom
  },
  writable: false,
  enumerable: false,
  configurable: true
});
})();

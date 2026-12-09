// Node's console module: the Console class of lib/internal/console/constructor.js
// and the V8 methods of the global console. Consoles write to streams that
// collect their output; the global console's own output is not compared here.
'use strict';
const { Writable } = require('stream');
const util = require('util');
const diagnosticsChannel = require('diagnostics_channel');
const tty = require('tty');

function sinks(lines) {
  const sink = (name) => new Writable({ write(chunk, encoding, callback) { lines.push(name + ':' + chunk.toString()); callback(); } });
  return { stdout: sink('out'), stderr: sink('err') };
}
// A Console that collects its output in lines, without colors unless asked.
function capture(options) {
  const lines = [];
  const { Console } = require('console');
  const c = new Console({ ...sinks(lines), colorMode: false, ...options });
  return { c, lines };
}

// The variables Node's getColorDepth reads. A probe clears them all first:
// the process running the corpus may itself be a CI worker with CI set.
const colorEnvNames = [
  'FORCE_COLOR', 'NO_COLOR', 'NODE_DISABLE_COLORS', 'TERM', 'COLORTERM', 'TMUX',
  'TF_BUILD', 'AGENT_NAME', 'CI', 'CI_NAME', 'APPVEYOR', 'BUILDKITE', 'CIRCLECI',
  'DRONE', 'GITEA_ACTIONS', 'GITHUB_ACTIONS', 'GITLAB_CI', 'TRAVIS',
  'TEAMCITY_VERSION', 'TERM_PROGRAM', 'TERM_PROGRAM_VERSION',
];
function clearColorEnv() {
  const saved = [];
  for (const name of colorEnvNames) {
    saved.push([name, process.env[name]]);
    delete process.env[name];
  }
  return saved;
}
function restoreColorEnv(saved) {
  for (const [name, value] of saved) {
    delete process.env[name];
    if (value !== undefined) process.env[name] = value;
  }
}
function applyColorEnv(vars) {
  for (const name of Object.keys(vars)) {
    if (vars[name] === undefined) delete process.env[name];
    else process.env[name] = vars[name];
  }
}
function withColorEnv(vars, run) {
  const saved = clearColorEnv();
  try {
    applyColorEnv(vars);
    return run();
  } finally {
    restoreColorEnv(saved);
  }
}
async function withColorEnvAsync(vars, run) {
  const saved = clearColorEnv();
  try {
    applyColorEnv(vars);
    return await run();
  } finally {
    restoreColorEnv(saved);
  }
}
// A stream with the terminal facts tty.WriteStream exposes. colorMode: 'auto'
// asks its getColorDepth(), as the global console asks process.stdout's.
function fakeTTY(lines, name) {
  const stream = new Writable({ write(chunk, encoding, callback) { lines.push(name + ':' + chunk.toString()); callback(); } });
  stream.isTTY = true;
  stream.getColorDepth = tty.WriteStream.prototype.getColorDepth;
  stream.hasColors = tty.WriteStream.prototype.hasColors;
  return stream;
}
function fakeColorConsole(lines) {
  const { Console } = require('console');
  return new Console({ stdout: fakeTTY(lines, 'out'), stderr: fakeTTY(lines, 'err'), colorMode: 'auto' });
}
function colorProbe(vars) {
  return withColorEnv(vars, () => {
    const lines = [];
    const c = fakeColorConsole(lines);
    c.log({ a: 1 });
    c.error([2]);
    return lines;
  });
}
function coloredProbe(vars) {
  return colorProbe(vars).map((line) => line.includes('\u001b'));
}
function colorDepth(vars) {
  return withColorEnv(vars, () => fakeTTY([], 'out').getColorDepth());
}

function errorOf(f) {
  try { f(); return 'no error'; } catch (e) { return [e.name, e.code === undefined ? null : e.code, e.message]; }
}
function errorName(f) {
  try { f(); return 'no error'; } catch (e) { return e.name; }
}
function attributes(object, key) {
  const d = Object.getOwnPropertyDescriptor(object, key);
  return d === undefined ? null : Object.keys(d).map((k) => k + '=' + (typeof d[k] === 'function' ? 'function' : String(d[k])));
}
// Records each toString and valueOf call of the arguments it makes.
function tracker() {
  const calls = [];
  const make = (n) => ({ toString() { calls.push(n + '.toString'); return 'v' + n; }, valueOf() { calls.push(n + '.valueOf'); return 7; } });
  return { calls, args: [0, 1, 2, 3, 4, 5].map(make) };
}
// Durations vary between runs.
function maskTimes(lines) {
  return lines.map((line) => line.replace(/\d+(\.\d+)?(ms|s)\b/g, 'N$2'));
}
// Runs run with what process.stdout and process.stderr are written, without
// colors, collected in the returned lines.
function withCapturedStdio(run) {
  const captured = [];
  const writes = [process.stdout.write, process.stderr.write];
  const forceColor = process.env.FORCE_COLOR;
  delete process.env.FORCE_COLOR;
  process.stdout.write = function(chunk) { captured.push('out:' + chunk); return true; };
  process.stderr.write = function(chunk) { captured.push('err:' + chunk); return true; };
  try {
    run();
  } finally {
    process.stdout.write = writes[0];
    process.stderr.write = writes[1];
    if (forceColor !== undefined) process.env.FORCE_COLOR = forceColor;
  }
  return captured;
}
function nextWarning(run) {
  return new Promise((resolve) => {
    process.once('warning', (warning) => resolve([warning.name, warning.message]));
    run();
  });
}

module.exports = [
  // 0: console.Console before it is first used.
  () => attributes(console, 'Console'),
  // 1: the global console's properties, in order.
  () => Object.keys(console),
  // 2: V8's methods of the global console.
  () => ['profile', 'profileEnd', 'timeStamp', 'context', 'createTask'].map((k) => [k, console[k].length, console[k].name, typeof console[k].prototype, errorName(() => new console[k]()), attributes(console, k)]),
  // 3: they convert their first argument with ToString and return undefined.
  () => ['profile', 'profileEnd', 'timeStamp', 'context'].map((k) => {
    const { calls, args } = tracker();
    const result = console[k](...args);
    return [k, calls, k === 'context' ? typeof result : result, errorName(() => console[k](Symbol('s')))];
  }),
  // 4: console.Console once used, and require('console').
  () => {
    const { Console } = console;
    return [attributes(console, 'Console'), require('console') === console, require('console').Console === Console,
      console instanceof Console, Console[Symbol.hasInstance]({}), attributes(Console, Symbol.hasInstance),
      Console[Symbol.hasInstance].name, Console[Symbol.hasInstance].length, Console.name, Console.length,
      errorName(() => null instanceof Console)];
  },
  // 5: Console.prototype.
  () => [Reflect.ownKeys(console.Console.prototype).map(String), Object.keys(console.Console.prototype),
    console.Console.prototype.dirxml === console.Console.prototype.log,
    console.Console.prototype.groupCollapsed === console.Console.prototype.group],
  // 6: an instance's own properties.
  () => {
    const { c } = capture();
    return [Reflect.ownKeys(c).map(String), Object.getPrototypeOf(c) === console.Console.prototype,
      Object.prototype.toString.call(c), c.log.name, c.log === console.Console.prototype.log, typeof c._times, c._ignoreErrors];
  },
  // 7: log, info, debug, warn and error, with format strings.
  () => {
    const { c, lines } = capture();
    c.log('hello %s %d %i %f %j %o %O %c %%', 'w', 4.5, 4.5, '1.5', { j: 1 }, [1], { a: { b: { c: {} } } }, 'css');
    c.info({ a: 1, b: 'x' });
    c.debug(new Map([[1, 2]]));
    c.warn('warn', 1n, Symbol('s'));
    c.error(new Set([1]), null, undefined, -0);
    c.log();
    c.log('%s', { toString() { return 'custom'; } });
    c.log('a\nb');
    c.log(new Error('boom').message, [undefined, , 3]);
    return lines;
  },
  // 8: dir.
  () => {
    const { c, lines } = capture();
    c.dir({ a: { b: { c: { d: 1 } } } }, { depth: 0 });
    c.dir({ [util.inspect.custom]() { return 'custom'; }, x: 1 });
    c.dir('str');
    c.dir({ a: 1 }, { colors: true });
    return lines;
  },
  // 9: count and countReset.
  async () => {
    const { c, lines } = capture();
    c.count(); c.count(); c.count('x'); c.count(undefined); c.countReset(); c.count(); c.count({ toString() { return 'obj'; } });
    const warning = await nextWarning(() => c.countReset('missing'));
    return [lines, warning];
  },
  // 10: groups.
  () => {
    const { c, lines } = capture();
    c.group('G1', { a: 1 }); c.log('in1\nline2'); c.groupCollapsed(); c.log('in2'); c.groupEnd(); c.groupEnd(); c.groupEnd(); c.log('out');
    const four = capture({ groupIndentation: 4 });
    four.c.group(); four.c.warn('x'); four.c.group(); four.c.error('y\nz'); four.c.groupEnd(); four.c.groupEnd(); four.c.log('w');
    const none = capture({ groupIndentation: 0 });
    none.c.group(); none.c.log('flat');
    return [lines, four.lines, none.lines];
  },
  // 11: table.
  () => {
    const { c, lines } = capture();
    c.table([{ a: 1, b: 2 }, { a: 3, c: 4 }]);
    c.table([1, 'two', { x: 1 }]);
    c.table({ r1: { a: 1 }, r2: { b: 2 } }, ['a']);
    c.table([{ a: 1, b: 2 }], []);
    c.table(new Map([['k', { v: 1 }], [{ o: 1 }, [1, 2]]]));
    c.table(new Set(['s1', 's2']));
    c.table(5);
    c.table(null);
    c.table('str');
    c.table(new Uint8Array([1, 2]));
    c.table([{ a: { x: 1, y: 2, z: 3 } }, { a: [1, 2, 3, 4, 5] }]);
    c.table([[1, 2], [3, 4]]);
    c.table({});
    c.table([]);
    c.table([{ 'long key': 'value with width', '\u{1F600}': '日本' }]);
    return lines;
  },
  // 12: table's properties argument must be an array.
  () => errorOf(() => capture().c.table([], 'x')),
  // 13: table of Map and Set iterators.
  () => {
    const { c, lines } = capture();
    const map = new Map([['k', 1]]);
    const entries = map.entries();
    c.table(entries);
    c.table(map.keys());
    c.table(new Set([1, 2]).values());
    return [lines, entries.next().value];
  },
  // 14: assert.
  () => {
    const { c, lines } = capture();
    c.assert(false, 'msg %s', 'x'); c.assert(false); c.assert(0, { o: 1 }); c.assert(true, 'no'); c.assert('', 'empty');
    return lines;
  },
  // 15: time, timeLog and timeEnd.
  async () => {
    const { c, lines } = capture();
    c.time('t'); c.timeLog('t', 'extra', { e: 1 }); c.timeEnd('t'); c.time(); c.timeEnd();
    const warnings = [];
    warnings.push(await nextWarning(() => c.timeEnd('missing')));
    warnings.push(await nextWarning(() => c.timeLog('missing')));
    c.time('twice');
    warnings.push(await nextWarning(() => c.time('twice')));
    return [maskTimes(lines), warnings];
  },
  // 16: trace writes Trace, the message, and the frames from its caller.
  () => {
    const { c, lines } = capture();
    function callerFunction() { c.trace('tr %s', 'here'); }
    callerFunction();
    c.trace();
    const first = lines[0].split('\n');
    return [first[0], /^ {4}at callerFunction \(/.test(first[1]), lines[0].startsWith('err:'), lines[1].split('\n')[0]];
  },
  // 17: clear does nothing when stdout is not a terminal.
  () => {
    const { c, lines } = capture();
    c.clear();
    return lines;
  },
  // 18: colorMode and inspectOptions.
  () => {
    const colored = capture({ colorMode: true });
    colored.c.log({ a: 1, s: 'str' }, 'plain', 5);
    colored.c.warn([null]);
    const saved = process.env.FORCE_COLOR;
    delete process.env.FORCE_COLOR;
    const auto = capture({ colorMode: 'auto' });
    auto.c.log({ a: 1 });
    if (saved !== undefined) process.env.FORCE_COLOR = saved;
    const options = capture({ colorMode: undefined, inspectOptions: { depth: 0, breakLength: 20 } });
    options.c.log({ a: { b: 1 } }, ['aaaaaaaaaa', 'bbbbbbbbbbb']);
    const lines = [];
    const streams = sinks(lines);
    const perStream = new (require('console').Console)({ ...streams, inspectOptions: new Map([[streams.stdout, { depth: 0 }], [streams.stderr, { compact: false }]]) });
    perStream.log({ a: { b: 1 } });
    perStream.error({ a: 1 });
    return [colored.lines, auto.lines, options.lines, lines];
  },
  // 19: the constructor's errors.
  () => {
    const { Console } = require('console');
    const out = process.stdout;
    return [
      errorOf(() => new Console()),
      errorOf(() => new Console({})),
      errorOf(() => new Console({ stdout: {} })),
      errorOf(() => new Console({ stdout: out, stderr: {} })),
      errorOf(() => new Console(out, 5)),
      errorOf(() => new Console({ stdout: out, colorMode: 'x' })),
      errorOf(() => new Console({ stdout: out, groupIndentation: 1001 })),
      errorOf(() => new Console({ stdout: out, groupIndentation: -1 })),
      errorOf(() => new Console({ stdout: out, groupIndentation: 1.5 })),
      errorOf(() => new Console({ stdout: out, groupIndentation: 'x' })),
      errorOf(() => new Console({ stdout: out, inspectOptions: 'x' })),
      errorOf(() => new Console({ stdout: out, colorMode: true, inspectOptions: { colors: true } })),
      errorOf(() => new Console({ stdout: out, colorMode: 'auto', inspectOptions: { colors: false } })),
      errorOf(() => new Console({ stdout: out, inspectOptions: { colors: true } })),
    ];
  },
  // 20: positional arguments, a call without new, subclasses and detached methods.
  () => {
    const { Console } = require('console');
    const lines = [];
    const streams = sinks(lines);
    const positional = new Console(streams.stdout, streams.stderr, false);
    positional.log('p'); positional.error('e');
    const called = Console(streams.stdout);
    called.warn('w');
    class Mine extends Console {
      log(...args) { super.log('[mine]', ...args); }
    }
    const mine = new Mine(streams.stdout);
    mine.log('a');
    const { log, info } = mine;
    log('detached');
    info('info');
    return [lines, positional._ignoreErrors, called instanceof Console, mine instanceof Mine, mine instanceof Console, Object.keys(mine).includes('log')];
  },
  // 21: errors of the stream's write.
  () => {
    const { Console } = require('console');
    const throwing = new Writable({ write() {} });
    throwing.write = () => { throw new Error('write failed'); };
    const ignoring = new Console(throwing);
    const strict = new Console({ stdout: throwing, ignoreErrors: false });
    return [errorOf(() => ignoring.log('x')), errorOf(() => strict.log('x')), throwing.listenerCount('error')];
  },
  // 22: a stream that is not an event emitter.
  () => {
    const { Console } = require('console');
    const lines = [];
    const plain = { write(text) { lines.push(text); return true; } };
    const ignoring = new Console(plain);
    const strict = new Console({ stdout: plain, ignoreErrors: false });
    // The first is the engine's TypeError for a call of undefined.
    return [errorName(() => ignoring.log('x')), errorOf(() => strict.log('y')), lines];
  },
  // 23: diagnostics channels of a Console's methods.
  () => {
    const { c } = capture();
    const seen = [];
    const handlers = {};
    for (const name of ['log', 'info', 'debug', 'warn', 'error']) {
      handlers[name] = (message) => seen.push([name, message]);
      diagnosticsChannel.subscribe('console.' + name, handlers[name]);
    }
    c.log('l', 1); c.info('i'); c.debug('d'); c.warn('w'); c.error('e'); c.dir('dir'); c.table([1]);
    for (const name of Object.keys(handlers)) diagnosticsChannel.unsubscribe('console.' + name, handlers[name]);
    return seen;
  },
  // 24: console.context.
  () => {
    const context = console.context('name');
    const proto = Object.getPrototypeOf(context);
    return [Object.keys(context).map((k) => [k, context[k].name, context[k].length, typeof context[k].prototype, errorName(() => new context[k]())]),
      Reflect.ownKeys(proto).length, Object.getPrototypeOf(proto) === Object.prototype, Object.prototype.toString.call(context),
      attributes(context, 'log'), console.context() === console.context(), console.context().log === console.context().log,
      Object.keys(console.context()).length, context.log('x'), context.count()];
  },
  // 25: the arguments V8's methods of a context convert.
  () => {
    const context = console.context();
    const out = {};
    for (const k of Object.keys(context)) {
      const { calls, args } = tracker();
      try { context[k](...args); } catch (e) { calls.push('throw ' + e.name); }
      out[k] = calls;
    }
    for (const [k, prefix] of [['log', []], ['warn', []], ['assert', [false]], ['assert', [true]], ['group', []]]) {
      const { calls, args } = tracker();
      context[k](...prefix, '%s %d %i %f %o %O %c %_ %x %% %s', ...args);
      out['format ' + k + ' ' + prefix.length] = calls;
    }
    const nested = [];
    context.log('%s %s', { toString() { nested.push('outer'); return '%d'; } }, { toString() { nested.push('second'); return '1'; } }, { toString() { nested.push('third'); return '2'; } });
    out.nested = nested;
    out.symbols = [errorName(() => context.log('%d %i %f %s', Symbol('a'), Symbol('b'), Symbol('c'), Symbol('d'))), errorName(() => context.count(Symbol('x'))), errorName(() => context.count(undefined))];
    const notString = tracker();
    context.log(5, ...notString.args);
    context.log('%s');
    out.notFormat = notString.calls;
    return out;
  },
  // 26: console.createTask.
  () => {
    const task = console.createTask('name');
    const other = console.createTask('other');
    const runDescriptor = Object.getOwnPropertyDescriptor(task, 'run');
    let receiver = 'unset';
    let argumentCount = -1;
    const result = task.run(function() { 'use strict'; receiver = this; argumentCount = arguments.length; return 42; });
    return [Reflect.ownKeys(task), Object.getPrototypeOf(task) === Object.prototype, attributes(task, 'run'), runDescriptor.value.name, runDescriptor.value.length,
      typeof task.run.prototype, task.run === other.run, result, receiver, argumentCount,
      task.run.call(other, () => 'other'),
      errorOf(() => task.run.call({}, () => 1)), errorOf(() => new task.run(() => 1)), errorOf(() => task.run(5)), errorOf(() => task.run()),
      errorOf(() => task.run(() => { throw new RangeError('inner'); })),
      errorOf(() => console.createTask()), errorOf(() => console.createTask('')), errorOf(() => console.createTask(5)),
      errorOf(() => console.createTask({ toString() { return 'x'; } })), errorOf(() => console.createTask(Symbol('s'))),
      typeof console.createTask.call(undefined, 'q')];
  },
  // 27: the global console's streams.
  () => {
    const out = Object.getOwnPropertyDescriptor(console, '_stdout');
    return [attributes(console, '_stdout'), attributes(console, '_stderr'), out.get.name, out.set.name,
      console._stdout === process.stdout, console._stderr === process.stderr];
  },
  // 28: the global console writes through process.stdout and process.stderr.
  () => withCapturedStdio(() => {
    console.log('log', 1, { a: 1 });
    console.info('info'); console.debug('debug'); console.dirxml('dirxml');
    console.dir({ d: 1 });
    console.count('stdio'); console.count('stdio');
    console.group('group'); console.log('inner\nlines'); console.groupEnd();
    console.table([{ t: 1 }]);
    console.warn('warn'); console.error('error', 2); console.assert(false, 'assert %s', 'x');
  }),
  // 29: the diagnostics channels of the global console.
  () => {
    const seen = [];
    const handlers = {};
    const firstLine = (value) => typeof value === 'string' ? value.split('\n')[0].replace(/\d+(\.\d+)?(ms|s)\b/, 'N$2') : value;
    for (const name of ['log', 'info', 'debug', 'warn', 'error']) {
      handlers[name] = (args) => seen.push([name, args.map(firstLine)]);
      diagnosticsChannel.subscribe('console.' + name, handlers[name]);
    }
    const output = withCapturedStdio(() => {
      console.log('l', 1); console.info('i'); console.debug('d'); console.warn('w'); console.error('e');
      console.dirxml('x'); console.dir('dir'); console.count('channel'); console.countReset('channel');
      console.group('g'); console.group(); console.groupEnd(); console.groupEnd();
      console.table([1]); console.table('t');
      console.assert(false, 'a %s', 'b'); console.assert(false); console.assert(false, { o: 1 }); console.assert(true, 'no');
      console.trace('tr');
      console.time('tm'); console.timeLog('tm', 'more'); console.timeEnd('tm');
    });
    for (const name of Object.keys(handlers)) diagnosticsChannel.unsubscribe('console.' + name, handlers[name]);
    return [seen, output.length];
  },
  // 30: console._stdout and console._stderr set to other streams.
  () => {
    const lines = [];
    const sink = new Writable({ write(chunk, encoding, callback) { lines.push(chunk.toString()); callback(); } });
    const saved = [console._stdout, console._stderr];
    console._stdout = sink;
    console._stderr = sink;
    try {
      console.log('to sink'); console.info('info'); console.error('error');
    } finally {
      console._stdout = saved[0];
      console._stderr = saved[1];
    }
    return [lines, console._stdout === process.stdout, console._stderr === process.stderr];
  },
  // 31: what the global console reads when it writes.
  () => {
    const keys = ['_stdoutErrorHandler', '_stderrErrorHandler', '_ignoreErrors'];
    const shapes = [keys.map((k) => attributes(console, k)), console._stdoutErrorHandler.length, console._stdoutErrorHandler.name,
      console._stdoutErrorHandler === console._stderrErrorHandler, console._ignoreErrors];
    const calls = [];
    const handler = () => {};
    const sink = new (require('events'))();
    sink.write = function(chunk, callback) { calls.push([String(chunk), callback === handler ? 'handler' : typeof callback]); return true; };
    const saved = [console._stdout, console._stdoutErrorHandler, console._ignoreErrors];
    console._stdout = sink;
    try {
      console.log('default');
      console._stdoutErrorHandler = handler;
      console.log('handler');
      console._ignoreErrors = false;
      console.log('errors not ignored');
    } finally {
      console._stdout = saved[0];
      console._stdoutErrorHandler = saved[1];
      console._ignoreErrors = saved[2];
    }
    return [shapes, calls, sink.listenerCount('error')];
  },
  // 32: console.clear writes to a terminal unless TERM is dumb.
  () => {
    const calls = [];
    const sink = new (require('events'))();
    sink.write = function(chunk) { calls.push(String(chunk)); return true; };
    const saved = console._stdout;
    const term = process.env.TERM;
    console._stdout = sink;
    try {
      console.clear();
      sink.isTTY = true;
      delete process.env.TERM;
      console.clear();
      process.env.TERM = 'dumb';
      console.clear();
      process.env.TERM = 'xterm';
      console.clear();
    } finally {
      console._stdout = saved;
      if (term === undefined) delete process.env.TERM;
      else process.env.TERM = term;
    }
    return calls;
  },
  // 33: the global console's non-enumerable string keys.
  () => Reflect.ownKeys(console).filter((k) => typeof k === 'string' && !Object.getOwnPropertyDescriptor(console, k).enumerable),
  // 34: FORCE_COLOR decides before the terminal variables, and only Node's
  // documented values enable colors.
  () => {
    const values = [
      ['unset', undefined], ['empty', ''], ['1', '1'], ['true', 'true'], ['2', '2'], ['3', '3'],
      ['0', '0'], ['false', 'false'], ['yes', 'yes'], ['4', '4'],
    ];
    return values.map(([name, force]) => [name, colorProbe({ TERM: 'dumb', FORCE_COLOR: force })]);
  },
  // 35: NO_COLOR and NODE_DISABLE_COLORS disable a color terminal when they
  // are not empty (Node v26.14.0's internal/tty.js tests the empty string).
  () => [
    ['no-color-empty', colorProbe({ TERM: 'xterm', NO_COLOR: '' })],
    ['no-color-0', colorProbe({ TERM: 'xterm', NO_COLOR: '0' })],
    ['node-disable-empty', colorProbe({ TERM: 'xterm', NODE_DISABLE_COLORS: '' })],
    ['node-disable-0', colorProbe({ TERM: 'xterm', NODE_DISABLE_COLORS: '0' })],
  ],
  // 36: on a terminal, the environment decides whether there are colors.
  () => [
    ['unset', coloredProbe({})],
    ['term-dumb', coloredProbe({ TERM: 'dumb' })],
    ['term-xterm', coloredProbe({ TERM: 'xterm' })],
    ['term-xterm-256color', coloredProbe({ TERM: 'xterm-256color' })],
    ['term-unknown', coloredProbe({ TERM: 'unknown' })],
    ['colorterm-truecolor', coloredProbe({ COLORTERM: 'truecolor' })],
    ['colorterm-yes', coloredProbe({ COLORTERM: 'yes' })],
    ['tmux', coloredProbe({ TMUX: '/tmp/tmux-1000/default,1,0' })],
    ['ci', coloredProbe({ CI: 'true' })],
    ['ci-github', coloredProbe({ CI: 'true', GITHUB_ACTIONS: 'true' })],
    ['teamcity', coloredProbe({ TEAMCITY_VERSION: '2020.2' })],
    ['term-program', coloredProbe({ TERM_PROGRAM: 'Apple_Terminal' })],
  ],
  // 37: the environment is read for every call.
  () => withColorEnv({ TERM: 'xterm' }, () => {
    const lines = [];
    const c = fakeColorConsole(lines);
    c.log({ n: 1 });
    process.env.TERM = 'dumb';
    c.log({ n: 2 });
    delete process.env.TERM;
    c.log({ n: 3 });
    process.env.FORCE_COLOR = '1';
    c.log({ n: 4 });
    process.env.FORCE_COLOR = 'yes';
    c.log({ n: 5 });
    process.env.FORCE_COLOR = '2';
    c.log({ n: 6 });
    return lines;
  }),
  // 38: stdout and stderr each decide through their own stream.
  () => withColorEnv({ TERM: 'xterm' }, () => {
    const lines = [];
    const plain = sinks(lines);
    const { Console } = require('console');
    const first = new Console({ stdout: fakeTTY(lines, 'ttyout'), stderr: plain.stderr, colorMode: 'auto' });
    first.log({ a: 1 });
    first.error({ b: 2 });
    const second = new Console({ stdout: plain.stdout, stderr: fakeTTY(lines, 'ttyerr'), colorMode: 'auto' });
    second.log({ c: 3 });
    second.error({ d: 4 });
    return lines;
  }),
  // 39: getColorDepth's levels, through the same tty.WriteStream method a
  // terminal stream exposes.
  () => [
    ['unset', colorDepth({})],
    ['term-xterm', colorDepth({ TERM: 'xterm' })],
    ['term-xterm-256color', colorDepth({ TERM: 'xterm-256color' })],
    ['colorterm-truecolor', colorDepth({ COLORTERM: 'truecolor' })],
    ['tmux', colorDepth({ TMUX: '1' })],
    ['ci', colorDepth({ CI: 'true' })],
    ['ci-github', colorDepth({ CI: 'true', GITHUB_ACTIONS: 'true' })],
    ['force-2', colorDepth({ FORCE_COLOR: '2' })],
    ['force-invalid', colorDepth({ FORCE_COLOR: 'yes' })],
    ['teamcity-old', colorDepth({ TEAMCITY_VERSION: '9.0.1' })],
  ],
  // 40: FORCE_COLOR's warning for a deactivated NO_COLOR or
  // NODE_DISABLE_COLORS comes from the first call that formats with options,
  // even when the arguments are all strings, and only once. This case is last:
  // Node warns once per process.
  async () => withColorEnvAsync({ FORCE_COLOR: '1', NO_COLOR: '1', NODE_DISABLE_COLORS: '1', TERM: 'xterm' }, async () => {
    const lines = [];
    const c = fakeColorConsole(lines);
    const warnings = [];
    const record = (warning) => warnings.push([warning.name, warning.message]);
    process.on('warning', record);
    try {
      c.log('single');
      c.count('unformatted');
      c.log('two', 'strings');
      await new Promise((resolve) => setImmediate(resolve));
      c.log(1);
      await new Promise((resolve) => setImmediate(resolve));
    } finally {
      process.removeListener('warning', record);
    }
    return [lines, warnings];
  }),

];
// Node on win32 takes the color depth from the Windows build (16 million
// colors from build 14931 on) once FORCE_COLOR, NO_COLOR,
// NODE_DISABLE_COLORS and TERM=dumb have not decided it: there TERM,
// COLORTERM, TMUX, CI and the like decide nothing.
if (process.platform === 'win32') {
  const reason = 'Node on win32 takes the color depth from the Windows build, not from TERM, COLORTERM, TMUX or CI';
  for (const index of [36, 37, 39]) module.exports[index] = () => ({ corpusSkip: reason });
}

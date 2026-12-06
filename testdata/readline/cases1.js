// Differential cases for Node.js's readline modules, run by testdata/buffer/run.js.
// Interfaces are driven by PassThrough streams, so every byte and every event is
// deterministic; output streams are recorded with their escape sequences.
'use strict';
const readline = require('readline');
const readlinePromises = require('readline/promises');
const events = require('events');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { PassThrough } = require('stream');

process.env.TERM = 'xterm';

const cases = [];
function add(fn) { cases.push(fn); }

function errorInfo(e) {
  return {
    name: e && e.name,
    code: e && e.code === undefined ? null : e.code,
    message: e && String(e.message),
  };
}
function attempt(fn) {
  try {
    return { value: fn() };
  } catch (e) {
    return { error: errorInfo(e) };
  }
}
async function settle(promise) {
  try {
    return { value: await promise };
  } catch (e) {
    return { error: errorInfo(e) };
  }
}
function recordOutput(output) {
  output.setEncoding('utf8');
  let text = '';
  output.on('data', (chunk) => { text += chunk; });
  return () => text;
}
function interfaceState(rl) {
  return {
    terminal: rl.terminal,
    closed: rl.closed === true,
    line: rl.line,
    cursor: rl.cursor === undefined ? null : rl.cursor,
    prompt: rl.getPrompt(),
    history: rl.history && rl.history.slice(),
    crlfDelay: rl.crlfDelay,
    tabSize: rl.tabSize,
  };
}
function makeInterface(options = {}, listeners = {}) {
  const input = new PassThrough();
  const output = new PassThrough();
  output.columns = options.columns === undefined ? 80 : options.columns;
  const getOutput = recordOutput(output);
  const createOptions = Object.assign({}, options);
  delete createOptions.columns;
  createOptions.input = input;
  createOptions.output = output;
  const rl = readline.createInterface(createOptions);
  const lines = [];
  const log = [];
  const historyEvents = [];
  rl.on('line', (line) => {
    lines.push(line);
    log.push(['line', line]);
  });
  rl.on('pause', () => log.push(['pause']));
  rl.on('resume', () => log.push(['resume']));
  if (listeners.history) rl.on('history', (history) => historyEvents.push(history.slice()));
  if (listeners.sigint) rl.on('SIGINT', () => log.push(['SIGINT']));
  rl.on('close', () => log.push(['close']));
  return { input, output, rl, lines, log, historyEvents, getOutput };
}
async function runInterface(chunks, options = {}, listeners = {}) {
  const setup = makeInterface(options, listeners);
  const closed = events.once(setup.rl, 'close');
  for (const chunk of chunks) setup.input.write(chunk);
  setup.input.end();
  await closed;
  return {
    lines: setup.lines,
    output: setup.getOutput(),
    log: setup.log,
    historyEvents: setup.historyEvents,
    state: interfaceState(setup.rl),
    cursorPos: setup.rl.terminal ? setup.rl.getCursorPos() : null,
  };
}
async function runTerminal(chunks, options = {}, listeners = {}) {
  return runInterface(chunks, Object.assign({ terminal: true, prompt: '' }, options), listeners);
}
function tryCreate(create) {
  try {
    const rl = create();
    const result = { created: true, state: interfaceState(rl) };
    rl.close();
    return result;
  } catch (e) {
    return { error: errorInfo(e) };
  }
}
function tryCreateOptions(extra) {
  return tryCreate(() => {
    const input = new PassThrough();
    const output = new PassThrough();
    return readline.createInterface(Object.assign({ input, output }, extra));
  });
}

const KEY = {
  up: '\x1b[A',
  down: '\x1b[B',
  right: '\x1b[C',
  left: '\x1b[D',
  home: '\x1b[H',
  end: '\x1b[F',
  delete: '\x1b[3~',
};

// The modules' surface.
add(() => ({
  scenario: 'module-keys',
  readline: Object.keys(readline),
  promises: Object.keys(readlinePromises),
  interfacePrototype: Object.keys(readline.Interface.prototype),
  promisesInterfacePrototype: Object.keys(readlinePromises.Interface.prototype),
  readlineProtoChain: Object.getPrototypeOf(readline.Interface.prototype) === Object.getPrototypeOf(readline.promises.Interface.prototype),
}));


// require()'s node: forms and import() serve the same graph modules.
add(async () => {
  const importedReadline = await import('readline');
  const importedNodeReadline = await import('node:readline');
  const importedPromises = await import('readline/promises');
  return {
    scenario: 'module-require-and-import-forms',
    nodeRequireSame: require('node:readline') === readline,
    nodePromisesRequireSame: require('node:readline/promises') === readlinePromises,
    importDefaultSame: importedReadline.default === readline,
    importNamedSame: importedReadline.createInterface === readline.createInterface,
    importKeys: Object.keys(importedReadline),
    nodeImportSame: importedNodeReadline.default === readline,
    promisesImportDefault: importedPromises.default === readlinePromises,
    promisesImportKeys: Object.keys(importedPromises),
  };
});
// Positional arguments: input, output, completer, terminal.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const getOutput = recordOutput(output);
  const completerCalls = [];
  const completer = (line) => {
    completerCalls.push(line);
    return [['positional'], line];
  };
  const rl = readline.createInterface(input, output, completer, false);
  const lines = [];
  rl.on('line', (line) => lines.push(line));
  const closed = events.once(rl, 'close');
  input.end('positional\nlast');
  await closed;
  return {
    scenario: 'create-positional',
    lines,
    output: getOutput(),
    completerCalls,
    state: interfaceState(rl),
    instanceofInterface: rl instanceof readline.Interface,
  };
});

// Basic object arguments in non-terminal mode, including prompt and write.
add(async () => {
  const result = await runInterface(['first\nsecond'], {
    terminal: false,
    prompt: 'in> ',
    crlfDelay: 200,
    tabSize: 4,
  });
  result.scenario = 'create-object-nonterminal';
  return result;
});

// Validation and normalization of constructor options.
add(() => ({
  scenario: 'create-validation-errors',
  completer: tryCreateOptions({ completer: 1 }),
  tabSizeZero: tryCreateOptions({ tabSize: 0 }),
  tabSizeFraction: tryCreateOptions({ tabSize: 1.5 }),
  escapeNaN: tryCreateOptions({ escapeCodeTimeout: NaN }),
  escapeInfinite: tryCreateOptions({ escapeCodeTimeout: Infinity }),
  historyString: tryCreateOptions({ history: 'not an array' }),
  historySizeNegative: tryCreateOptions({ historySize: -1 }),
  signalObject: tryCreateOptions({ signal: {} }),
}));
add(() => ({
  scenario: 'create-input-type-errors',
  missing: tryCreate(() => readline.createInterface()),
  nullInput: tryCreate(() => readline.createInterface(null)),
  emptyObject: tryCreate(() => readline.createInterface({})),
}));
add(() => ({
  scenario: 'create-crlfDelay-values',
  values: [undefined, 0, 1, 99, 100, 101, NaN, -10].map((crlfDelay) => {
    const made = tryCreateOptions({ crlfDelay });
    return [crlfDelay, made.created === true ? made.state.crlfDelay : made];
  }),
}));

// Line splitting in non-terminal mode.
add(async () => {
  const result = await runInterface(['one\ntwo\n\nthree'], { terminal: false });
  result.scenario = 'lines-newlines-empty-final';
  return result;
});
add(async () => {
  const result = await runInterface(['a\rb\rc'], { terminal: false });
  result.scenario = 'lines-carriage-return';
  return result;
});
add(async () => {
  const result = await runInterface(['a\r\nb\r\n'], { terminal: false });
  result.scenario = 'lines-crlf-same-chunk';
  return result;
});
add(async () => {
  const result = await runInterface(['a\r', '\nb\r', '\nlast\r', '\n'], { terminal: false });
  result.scenario = 'lines-crlf-split-chunks';
  return result;
});
add(async () => {
  const result = await runInterface(['a\r', 'x\n'], { terminal: false });
  result.scenario = 'lines-cr-then-other';
  return result;
});
add(async () => {
  const result = await runInterface(['one\u2028two\u2029three\n'], { terminal: false });
  result.scenario = 'lines-unicode-separators';
  return result;
});
add(async () => {
  const encoded = Buffer.from('é漢字💩 end\n', 'utf8');
  const cuts = [0, 1, 3, 4, 7, 9, 10, encoded.length];
  const chunks = [];
  for (let i = 0; i + 1 < cuts.length; i++) chunks.push(encoded.subarray(cuts[i], cuts[i + 1]));
  const result = await runInterface(chunks, { terminal: false });
  result.scenario = 'lines-multibyte-split-chunks';
  result.chunkLengths = chunks.map((chunk) => chunk.length);
  return result;
});
add(async () => {
  const result = await runInterface([
    Buffer.from('buffer-one\n'),
    'string-two\n',
    Buffer.from('buffer-three'),
    '-tail',
  ], { terminal: false });
  result.scenario = 'lines-buffer-and-string-chunks';
  return result;
});

// question(), prompt() and write() in non-terminal mode.
add(async () => {
  const setup = makeInterface({ terminal: false, prompt: '> ' });
  const answers = [];
  const closed = events.once(setup.rl, 'close');
  setup.rl.question('Name? ', (answer) => answers.push(answer));
  setup.input.end('Alice\n');
  await closed;
  return {
    scenario: 'question-callback',
    answers,
    output: setup.getOutput(),
    state: interfaceState(setup.rl),
    log: setup.log,
  };
});
add(async () => {
  const setup = makeInterface({ terminal: false, prompt: '> ' });
  const answers = [];
  const ac = new AbortController();
  const closed = events.once(setup.rl, 'close');
  setup.rl.question('Token? ', { signal: ac.signal }, (answer) => answers.push(answer));
  ac.abort();
  setup.rl.close();
  await closed;
  return {
    scenario: 'question-callback-abort',
    answers,
    output: setup.getOutput(),
    state: interfaceState(setup.rl),
  };
});
add(async () => {
  const setup = makeInterface({ terminal: false, prompt: '> ' });
  const answers = [];
  const ac = new AbortController();
  ac.abort();
  const closed = events.once(setup.rl, 'close');
  setup.rl.question('Never? ', { signal: ac.signal }, (answer) => answers.push(answer));
  setup.rl.close();
  await closed;
  return {
    scenario: 'question-callback-aborted',
    answers,
    output: setup.getOutput(),
    state: interfaceState(setup.rl),
  };
});
add(async () => {
  const setup = makeInterface({ terminal: false, prompt: '> ' });
  const before = setup.rl.getPrompt();
  setup.rl.setPrompt('custom% ');
  const afterSet = setup.rl.getPrompt();
  setup.rl.prompt();
  setup.rl.prompt(true);
  const closed = events.once(setup.rl, 'close');
  setup.input.end('\n');
  await closed;
  return {
    scenario: 'prompt-set-get',
    before,
    afterSet,
    output: setup.getOutput(),
    lines: setup.lines,
    log: setup.log,
  };
});
add(async () => {
  const setup = makeInterface({ terminal: false });
  const closed = events.once(setup.rl, 'close');
  setup.rl.write('written-one\nwritten-two');
  setup.input.end('\n');
  await closed;
  return {
    scenario: 'write-nonterminal-strings',
    lines: setup.lines,
    output: setup.getOutput(),
    log: setup.log,
  };
});


// In terminal mode write() also accepts key objects; ctrl-u edits the line.
add(async () => {
  const setup = makeInterface({ terminal: true, prompt: '' });
  setup.output.columns = 80;
  setup.rl.write('abc');
  setup.rl.write(null, { ctrl: true, name: 'u' });
  setup.rl.write('x');
  setup.rl.write(null, { name: 'enter' });
  const closed = events.once(setup.rl, 'close');
  setup.input.end();
  await closed;
  return {
    scenario: 'write-terminal-key-objects',
    lines: setup.lines,
    output: setup.getOutput(),
    log: setup.log,
    state: interfaceState(setup.rl),
  };
});
// pause/resume return values and the event order around close.
add(async () => {
  const setup = makeInterface({ terminal: false });
  const firstPause = setup.rl.pause();
  const secondPause = setup.rl.pause();
  const firstResume = setup.rl.resume();
  const secondResume = setup.rl.resume();
  const closed = events.once(setup.rl, 'close');
  setup.input.end('x\n');
  await closed;
  return {
    scenario: 'pause-resume-events',
    same: [
      firstPause === setup.rl,
      secondPause === undefined,
      firstResume === setup.rl,
      secondResume === undefined,
    ],
    lines: setup.lines,
    log: setup.log,
    state: interfaceState(setup.rl),
  };
});

// A manually closed interface emits pause before close, and most later uses throw.
add(() => {
  const setup = makeInterface({ terminal: false });
  const before = setup.rl.closed === true;
  setup.rl.close();
  const after = setup.rl.closed === true;
  setup.rl.close();
  return {
    scenario: 'close-and-use-after-close',
    before,
    after,
    log: setup.log,
    errors: {
      pause: attempt(() => setup.rl.pause()),
      resume: attempt(() => setup.rl.resume()),
      write: attempt(() => setup.rl.write('x')),
      question: attempt(() => setup.rl.question('x?', () => {})),
    },
    stillReadable: {
      line: setup.rl.line,
      prompt: setup.rl.getPrompt(),
      closed: setup.rl.closed,
    },
  };
});

// Cursor state in terminal mode when input ends with an unfinished line.
add(async () => {
  const result = await runTerminal(['ab', KEY.left], { prompt: '>> ', columns: 10 });
  result.scenario = 'line-cursor-getCursorPos';
  return result;
});

// Terminal line editing: arrows, home/end, ctrl-a/e and ctrl-b/f.
add(async () => {
  const result = await runTerminal(['abc', KEY.left, 'X', KEY.right, 'Y\r']);
  result.scenario = 'terminal-left-right';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc', KEY.home, 'X', KEY.end, 'Y\r']);
  result.scenario = 'terminal-home-end';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc\x01X\x05Y\x02Z\x06Q\r']);
  result.scenario = 'terminal-ctrl-a-e-b-f';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc\x08\x7f', KEY.left, KEY.delete, '\r']);
  result.scenario = 'terminal-backspace-delete';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc', KEY.left, '\x15\r']);
  result.scenario = 'terminal-ctrl-u';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc\x01\x0b\r']);
  result.scenario = 'terminal-ctrl-k';
  return result;
});
add(async () => {
  const result = await runTerminal(['hello world\x17\r']);
  result.scenario = 'terminal-ctrl-w';
  return result;
});
add(async () => {
  const result = await runTerminal(['one two\x1bbX\x1bfY\x1bd\r']);
  result.scenario = 'terminal-meta-b-f-d';
  return result;
});

// ctrl-c with a SIGINT listener keeps the interface open; without one it closes it.
add(async () => {
  const result = await runTerminal(['abc\x03\r'], {}, { sigint: true });
  result.scenario = 'terminal-ctrl-c-sigint-listener';
  return result;
});
add(async () => {
  const result = await runTerminal(['abc\x03ignored\r']);
  result.scenario = 'terminal-ctrl-c-close';
  return result;
});
add(async () => {
  const result = await runTerminal(['\x04']);
  result.scenario = 'terminal-ctrl-d-empty-close';
  return result;
});


// tabSize controls the display position of a literal tab in terminal mode.
add(async () => {
  async function once(tabSize) {
    const result = await runTerminal(['	'], { tabSize, columns: 10, prompt: '>' });
    return {
      tabSize,
      lines: result.lines,
      cursorPos: result.cursorPos,
      output: result.output,
    };
  }
  return {
    scenario: 'terminal-tabSize-display-position',
    cases: [await once(2), await once(4), await once(8)],
  };
});
// History navigation with the up and down keys.
add(async () => {
  const result = await runTerminal([
    KEY.up, KEY.up, KEY.down, '\r',
  ], { history: ['one', 'two'] });
  result.scenario = 'terminal-history-up-down';
  return result;
});

// historySize and the history event.
add(async () => {
  const result = await runTerminal(['one\r', 'two\r', 'three\r'], {
    history: [], historySize: 2,
  }, { history: true });
  result.scenario = 'terminal-history-size-event';
  return result;
});

// removeHistoryDuplicates changes how a repeated entry is stored.
add(async () => {
  async function once(removeHistoryDuplicates) {
    const result = await runTerminal(['y\r'], {
      history: ['x', 'y'], removeHistoryDuplicates,
    }, { history: true });
    return {
      removeHistoryDuplicates,
      lines: result.lines,
      history: result.state.history,
      historyEvents: result.historyEvents,
      output: result.output,
    };
  }
  return {
    scenario: 'terminal-history-remove-duplicates',
    cases: [await once(false), await once(true)],
  };
});

// The history accessors are live and sized by the manager.
add(async () => {
  const setup = makeInterface({ terminal: true, prompt: '', history: ['a', 'b'], historySize: 3 });
  setup.output.columns = 80;
  const before = {
    history: setup.rl.history.slice(),
    historySize: setup.rl.historySize,
    historyIndex: setup.rl.historyIndex,
  };
  setup.rl.history = ['newest', 'older'];
  const afterSet = {
    history: setup.rl.history.slice(),
    historyIndex: setup.rl.historyIndex,
    isFlushing: setup.rl.isFlushing,
  };
  const closed = events.once(setup.rl, 'close');
  setup.input.end('\r');
  await closed;
  return {
    scenario: 'history-accessors',
    before,
    afterSet,
    final: setup.rl.history.slice(),
    output: setup.getOutput(),
  };
});

// Tab completion: the synchronous form completes a common prefix.
add(async () => {
  const calls = [];
  const completer = (line) => {
    calls.push(line);
    return [['hello', 'help'], line];
  };
  const result = await runTerminal(['he', '\t', '\r'], { completer });
  result.scenario = 'terminal-tab-sync-completer';
  result.completerCalls = calls;
  return result;
});

// Tab completion: the callback form lists completions on a second TAB.
add(async () => {
  const calls = [];
  const completer = (line, callback) => {
    calls.push(line);
    callback(null, [['hello', 'help'], line]);
  };
  const result = await runTerminal(['he', '\t', '\t', '\r'], { completer });
  result.scenario = 'terminal-tab-callback-completer-list';
  result.completerCalls = calls;
  return result;
});

// The constructor's signal option closes the interface on abort.
add(async () => {
  async function once(preaborted) {
    const ac = new AbortController();
    if (preaborted) ac.abort();
    const input = new PassThrough();
    const output = new PassThrough();
    const getOutput = recordOutput(output);
    const rl = readline.createInterface({ input, output, terminal: false, signal: ac.signal });
    const closed = events.once(rl, 'close');
    if (!preaborted) ac.abort();
    await closed;
    return { preaborted, closed: rl.closed, output: getOutput() };
  }
  return {
    scenario: 'create-signal-abort',
    cases: [await once(false), await once(true)],
  };
});

// The async iterator buffers lines once the iterator object exists.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readline.createInterface({ input, output, terminal: false });
  rl[Symbol.asyncIterator]();
  input.end('alpha\nbeta\n');
  const closed = events.once(rl, 'close');
  await closed;
  const lines = [];
  for await (const line of rl) lines.push(line);
  return { scenario: 'async-iterator-buffered-before-loop', lines, closed: rl.closed };
});

// Breaking out of the iteration finishes the iterator, not the interface.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readline.createInterface({ input, output, terminal: false });
  rl[Symbol.asyncIterator]();
  input.write('one\ntwo\nthree\n');
  const lines = [];
  for await (const line of rl) {
    lines.push(line);
    break;
  }
  const closed = events.once(rl, 'close');
  input.end();
  await closed;
  return { scenario: 'async-iterator-break', lines, closed: rl.closed };
});

// An input larger than the event iterator's high water mark.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readline.createInterface({ input, output, terminal: false });
  const collect = (async () => {
    let count = 0;
    let first;
    let last;
    let chars = 0;
    for await (const line of rl) {
      if (count === 0) first = line;
      last = line;
      chars += line.length;
      count++;
    }
    return { count, first, last, chars };
  })();
  let text = '';
  for (let i = 0; i < 1500; i++) text += 'x' + i + '\n';
  input.end(text);
  const collected = await collect;
  return Object.assign({ scenario: 'async-iterator-large-input', closed: rl.closed }, collected);
});

// events.once(rl, 'close') observes the close event directly.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readline.createInterface({ input, output, terminal: false });
  const lines = [];
  rl.on('line', (line) => lines.push(line));
  const closed = events.once(rl, 'close');
  input.end('x\n');
  const closeArgs = await closed;
  return {
    scenario: 'events-once-close',
    lines,
    closeArgsLength: closeArgs.length,
    closed: rl.closed,
  };
});

// Cursor control functions write the exact CSI sequences and return write()'s value.
async function invokeCursor(fn, args, useStream = true) {
  const stream = new PassThrough();
  const getOutput = recordOutput(stream);
  let resolveCallback;
  const callbackDone = new Promise((resolve) => { resolveCallback = resolve; });
  const callbackInfo = { calls: 0, argc: null, first: undefined };
  const returnValue = fn(useStream ? stream : null, ...args, (...callbackArgs) => {
    callbackInfo.calls++;
    callbackInfo.argc = callbackArgs.length;
    callbackInfo.first = callbackArgs.length === 0 ? undefined : callbackArgs[0];
    resolveCallback();
  });
  await callbackDone;
  return {
    returnValue,
    callbackCalls: callbackInfo.calls,
    callbackArgc: callbackInfo.argc,
    callbackFirst: callbackInfo.first,
    output: useStream ? getOutput() : '',
  };
}
add(async () => ({
  scenario: 'cursorTo-callbacks-output',
  columnOnly: await invokeCursor(readline.cursorTo, [0]),
  both: await invokeCursor(readline.cursorTo, [2, 3]),
  nullStream: await invokeCursor(readline.cursorTo, [1, 2], false),
}));
add(async () => ({
  scenario: 'moveCursor-callbacks-output',
  right: await invokeCursor(readline.moveCursor, [2, 0]),
  leftDown: await invokeCursor(readline.moveCursor, [-3, 1]),
  up: await invokeCursor(readline.moveCursor, [0, -2]),
  still: await invokeCursor(readline.moveCursor, [0, 0]),
  nullStream: await invokeCursor(readline.moveCursor, [1, 1], false),
}));
add(async () => ({
  scenario: 'clearLine-clearScreenDown-output',
  clearLeft: await invokeCursor(readline.clearLine, [-1]),
  clearAll: await invokeCursor(readline.clearLine, [0]),
  clearRight: await invokeCursor(readline.clearLine, [1]),
  clearDown: await invokeCursor(readline.clearScreenDown, []),
  clearLineNull: await invokeCursor(readline.clearLine, [0], false),
  clearDownNull: await invokeCursor(readline.clearScreenDown, [], false),
}));
add(() => {
  const stream = new PassThrough();
  return {
    scenario: 'cursor-validation-errors',
    cursorNaN: attempt(() => readline.cursorTo(stream, NaN)),
    cursorYNaN: attempt(() => readline.cursorTo(stream, 1, NaN)),
    cursorMissingX: attempt(() => readline.cursorTo(stream, undefined, 2)),
    cursorBadCallback: attempt(() => readline.cursorTo(stream, 1, 2, 'not a function')),
    moveBadCallback: attempt(() => readline.moveCursor(stream, 1, 1, 'not a function')),
    clearLineBadCallback: attempt(() => readline.clearLine(stream, 0, 'not a function')),
    clearDownBadCallback: attempt(() => readline.clearScreenDown(stream, 'not a function')),
  };
});

// emitKeypressEvents over a PassThrough.
function keyEventInfo(s, key) {
  return {
    s: s === undefined ? null : s,
    sequence: key.sequence,
    name: key.name === undefined ? null : key.name,
    ctrl: key.ctrl,
    meta: key.meta,
    shift: key.shift,
    code: key.code === undefined ? null : key.code,
  };
}
async function collectKeys(chunks) {
  const input = new PassThrough();
  readline.emitKeypressEvents(input);
  const seen = [];
  input.on('keypress', (s, key) => seen.push(keyEventInfo(s, key)));
  const ended = events.once(input, 'end');
  for (const chunk of chunks) input.write(chunk);
  input.end();
  await ended;
  return seen;
}
add(async () => ({
  scenario: 'keypress-printable',
  keys: await collectKeys(['aA1é .']),
}));
add(async () => ({
  scenario: 'keypress-navigation',
  keys: await collectKeys([KEY.up + KEY.down + KEY.right + KEY.left + KEY.home + KEY.end + KEY.delete]),
}));
add(async () => ({
  scenario: 'keypress-function-keys',
  keys: await collectKeys(['\x1bOP\x1bOQ\x1b[15~\x1b[24~']),
}));
add(async () => ({
  scenario: 'keypress-modifiers',
  keys: await collectKeys(['\x1b[1;5H\x1b[Z\x1b[3^\x1bb']),
}));
add(async () => ({
  scenario: 'keypress-escape-split-chunks',
  keys: await collectKeys(['\x1b', '[', '1', ';', '5', 'H']),
}));
add(async () => ({
  scenario: 'keypress-paste-brackets',
  keys: await collectKeys(['\x1b[200~abc\x1b[201~']),
}));
add(async () => {
  const encoded = Buffer.from('éx', 'utf8');
  return {
    scenario: 'keypress-multibyte-split',
    keys: await collectKeys([encoded.subarray(0, 1), encoded.subarray(1, 2), encoded.subarray(2)]),
  };
});

// readline/promises Interface.question().
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const getOutput = recordOutput(output);
  const rl = readlinePromises.createInterface({ input, output, terminal: false, prompt: '> ' });
  const closed = events.once(rl, 'close');
  const question = rl.question('Answer? ');
  input.end('yes\n');
  const answer = await question;
  await closed;
  return {
    scenario: 'promises-question-resolve',
    answer,
    output: getOutput(),
    closed: rl.closed,
    prompt: rl.getPrompt(),
  };
});
add(async () => {
  async function once(preaborted) {
    const input = new PassThrough();
    const output = new PassThrough();
    const getOutput = recordOutput(output);
    const rl = readlinePromises.createInterface({ input, output, terminal: false, prompt: '> ' });
    const closed = events.once(rl, 'close');
    const ac = new AbortController();
    if (preaborted) ac.abort();
    const question = rl.question('Abort? ', { signal: ac.signal });
    if (!preaborted) ac.abort();
    const result = await settle(question);
    rl.close();
    await closed;
    return { preaborted, result, output: getOutput(), closed: rl.closed };
  }
  return {
    scenario: 'promises-question-abort',
    cases: [await once(false), await once(true)],
  };
});
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readlinePromises.createInterface({ input, output, terminal: false });
  const closed = events.once(rl, 'close');
  rl.close();
  await closed;
  return {
    scenario: 'promises-question-after-close',
    result: await settle(rl.question('Closed? ')),
  };
});

// readline/promises createInterface and its class relations.
add(async () => {
  const input = new PassThrough();
  const output = new PassThrough();
  const rl = readlinePromises.createInterface({ input, output, terminal: false });
  const lines = [];
  rl.on('line', (line) => lines.push(line));
  const closed = events.once(rl, 'close');
  input.end('promise-api\n');
  await closed;
  return {
    scenario: 'promises-createInterface',
    lines,
    instance: rl instanceof readlinePromises.Interface,
    plainInstance: rl instanceof readline.Interface,
    sameAsPlainCreate: readlinePromises.createInterface === readline.createInterface,
  };
});

// Readline queues operations until commit(), and rollback() drops them.
add(async () => {
  const output = new PassThrough();
  const getOutput = recordOutput(output);
  const rl = new readlinePromises.Readline(output);
  const chain = [];
  chain.push(rl.cursorTo(1) === rl);
  chain.push(rl.moveCursor(2, 1) === rl);
  chain.push(rl.clearLine(0) === rl);
  chain.push(rl.clearScreenDown() === rl);
  const beforeRollback = getOutput();
  chain.push(rl.rollback() === rl);
  rl.cursorTo(2, 3);
  rl.moveCursor(-1, 2);
  rl.clearLine(-1);
  rl.clearScreenDown();
  const afterRollbackBeforeCommit = getOutput();
  const commitValue = await rl.commit();
  return {
    scenario: 'promises-readline-commit-rollback',
    chain,
    beforeRollback,
    afterRollbackBeforeCommit,
    commitValue,
    output: getOutput(),
  };
});

// autoCommit writes every operation on a following tick.
add(async () => {
  const output = new PassThrough();
  const getOutput = recordOutput(output);
  const rl = new readlinePromises.Readline(output, { autoCommit: true });
  const same = [
    rl.cursorTo(0) === rl,
    rl.moveCursor(1, 1) === rl,
    rl.clearLine(1) === rl,
    rl.clearScreenDown() === rl,
  ];
  const immediate = getOutput();
  await new Promise((resolve) => process.nextTick(resolve));
  return {
    scenario: 'promises-readline-autoCommit',
    same,
    immediate,
    output: getOutput(),
  };
});
add(() => ({
  scenario: 'promises-readline-validation-errors',
  constructorObject: attempt(() => new readlinePromises.Readline({})),
  autoCommit: attempt(() => new readlinePromises.Readline(new PassThrough(), { autoCommit: 1 })),
  cursorFraction: attempt(() => new readlinePromises.Readline(new PassThrough()).cursorTo(1.5)),
  cursorMissing: attempt(() => new readlinePromises.Readline(new PassThrough()).cursorTo(undefined)),
  moveFraction: attempt(() => new readlinePromises.Readline(new PassThrough()).moveCursor(1.5, 0)),
  clearDirection: attempt(() => new readlinePromises.Readline(new PassThrough()).clearLine(2)),
  clearMissing: attempt(() => new readlinePromises.Readline(new PassThrough()).clearLine(undefined)),
}));

// FileHandle.readLines() and createInterface over fs.createReadStream().
async function withTempLinesFile(content, fn) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-readline-'));
  try {
    const file = path.join(dir, 'lines.txt');
    fs.writeFileSync(file, content);
    return await fn(file);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}
add(async () => withTempLinesFile('alpha\nbeta\r\ngamma', async (file) => {
  const handle = await fs.promises.open(file, 'r');
  const lines = [];
  try {
    for await (const line of handle.readLines()) lines.push(line);
  } finally {
    await handle.close();
  }
  return { scenario: 'fs-filehandle-readLines', lines };
}));
add(async () => withTempLinesFile('one\ntwo\nthree-no-newline', async (file) => {
  const lines = [];
  const rl = readline.createInterface({ input: fs.createReadStream(file) });
  for await (const line of rl) lines.push(line);
  return { scenario: 'fs-createReadStream-interface', lines, closed: rl.closed };
}));


// Without a terminal option, output.isTTY decides the mode.
add(async () => {
  async function once(isTTY) {
    const input = new PassThrough();
    const output = new PassThrough();
    output.columns = 80;
    output.isTTY = isTTY;
    const getOutput = recordOutput(output);
    const rl = readline.createInterface({ input, output });
    const lines = [];
    rl.on('line', (line) => lines.push(line));
    const closed = events.once(rl, 'close');
    input.write('x');
    input.write('\r');
    input.end();
    await closed;
    return { isTTY, terminal: rl.terminal, lines, output: getOutput() };
  }
  return {
    scenario: 'create-terminal-default-output-isTTY',
    cases: [await once(false), await once(true)],
  };
});

// question() in terminal mode writes and repaints its prompt.
add(async () => {
  const setup = makeInterface({ terminal: true, prompt: '> ' });
  const answers = [];
  setup.rl.question('Name? ', (answer) => answers.push(answer));
  const closed = events.once(setup.rl, 'close');
  setup.input.write('A');
  setup.input.write('\r');
  setup.input.end();
  await closed;
  return {
    scenario: 'question-terminal-callback',
    answers,
    lines: setup.lines,
    output: setup.getOutput(),
    state: interfaceState(setup.rl),
  };
});

// Installing keypress decoding twice on one stream does not duplicate events.
add(async () => {
  const input = new PassThrough();
  readline.emitKeypressEvents(input);
  readline.emitKeypressEvents(input);
  const seen = [];
  input.on('keypress', (s, key) => seen.push(keyEventInfo(s, key)));
  const ended = events.once(input, 'end');
  input.end('a');
  await ended;
  return { scenario: 'keypress-install-twice', seen };
});

module.exports = cases;

// Differential cases for process's signal events and process.kill
// (lib/internal/process/signal.js over internalBinding('signal_wrap'), and
// lib/internal/process/per_thread.js's kill over process._kill), and for the
// signals of child processes (ChildProcess's kill, exit and close), run by
// testdata/buffer/run.js. A case sends this process a signal only while it
// listens for that signal: one nothing listens for ends Node's process.
'use strict';

const os = require('os');
const { spawn } = require('child_process');

const cases = [];
function add(fn) { cases.push(fn); }

function errorInfo(error) {
  return {
    name: error && error.name,
    code: error && error.code !== undefined ? error.code : null,
    message: String(error && error.message),
  };
}

// The error, without the message an engine writes (V8's, JavaScriptCore's
// and Ekuma's TypeErrors word theirs differently).
function errorName(error) {
  return { name: error && error.name, code: error && error.code !== undefined ? error.code : null };
}

// An ErrnoException as Node makes it.
function errnoInfo(error) {
  return {
    name: error.name, code: error.code, errno: error.errno, syscall: error.syscall,
    message: error.message, keys: Object.keys(error),
  };
}

function attempt(fn, describe = errorInfo) {
  try {
    return { value: fn() };
  } catch (error) {
    return { error: describe(error) };
  }
}

// A pid no process has: above Linux's largest pid_max (2^22) and macOS's
// largest pid.
const NO_PID = 1073741823;
const { SIGUSR2 } = os.constants.signals;

// The arguments and receiver of the next SIGUSR2 event, from a listener that
// stays until then.
function nextSignal() {
  return new Promise((resolve) => {
    process.once('SIGUSR2', function onSignal(...args) {
      resolve([args[0], args[1] === SIGUSR2, args.length, this === process]);
    });
  });
}

// A child process, the events it gets, and what kill returns: the record
// once the child closed.
function child(script, act) {
  return new Promise((resolve) => {
    const proc = spawn('/bin/sh', ['-c', script]);
    const record = { pid: typeof proc.pid === 'number' && proc.pid > 1 && proc.pid !== process.pid };
    proc.on('exit', (code, signal) => {
      record.exit = [code, signal, proc.exitCode, proc.signalCode, proc.killed];
    });
    proc.on('close', (code, signal) => {
      record.close = [code, signal];
      resolve(record);
    });
    if (act !== undefined) setTimeout(() => act(proc, record), 100);
  });
}

// 0: the functions.
add(() => [typeof process.kill, process.kill.name, process.kill.length,
  typeof process._kill, process._kill.name, process._kill.length]);
// 1: process's own listeners of newListener and removeListener.
add(() => [process.listeners('newListener').map((f) => f.name), process.listeners('removeListener').map((f) => f.name)]);

// 2-3: kill's pid.
add(() => ['x', NaN, 1.5, {}, null, undefined, '12x', 2 ** 31, -0.5, 1e100].map((pid) => attempt(() => process.kill(pid, 0))));
add(() => [attempt(() => process.kill(Symbol('pid'), 0), errorName), attempt(() => process.kill(1n, 0), errorName),
  attempt(() => process.kill([], 0)), attempt(() => process.kill('0', 0)), attempt(() => process.kill(process.pid, 0)),
  attempt(() => process.kill(String(process.pid), 0))]);
// 4-6: kill's signal: a name of os.constants.signals, a number, or SIGTERM
// for a falsy one.
add(() => [undefined, null, '', 0, false, 'SIGTERM', 'SIGKILL', 'SIGUSR2'].map((sig) => attempt(() => process.kill(NO_PID, sig), errnoInfo)));
add(() => ['SIGFOO', 'sigterm', 'SIG', {}, 15.5, '15', 'constructor', '__proto__', 'toString', Symbol.iterator.description]
  .map((sig) => attempt(() => process.kill(NO_PID, sig))));
add(() => [-1, 1000, 2 ** 31 - 1].map((sig) => attempt(() => process.kill(process.pid, sig), errnoInfo)));
// 7: kill's errors.
add(() => [attempt(() => process.kill(NO_PID, 0), errnoInfo), attempt(() => process.kill(-NO_PID, 0), errnoInfo)]);
// 8: process._kill: the error of uv_kill, or 0. Missing arguments are 0.
add(() => [process._kill(), process._kill(NO_PID), process._kill(NO_PID, 0), process._kill(process.pid, 0),
  process._kill(NO_PID, 'x'), process._kill('x', 0), attempt(() => process._kill(Symbol('pid'), 0), errorName)]);

// 9-10: signals no handle can watch: the listener is not added.
add(() => ['SIGKILL', 'SIGSTOP'].map((type) => [attempt(() => process.on(type, () => {}), errnoInfo), process.listenerCount(type)]));
add(() => {
  const listener = () => {};
  return ['SIGKILL', 'SIGSTOP'].map((type) => [attempt(() => process.once(type, listener), errnoInfo),
    attempt(() => process.prependListener(type, listener), errnoInfo), process.listenerCount(type)]);
});
// 11: names that are not signals.
add(() => ['SIGNOTREAL', 'sigint', 'SIG', 'Sigint'].map((type) => {
  const listener = () => {};
  process.on(type, listener);
  const count = process.listenerCount(type);
  process.removeListener(type, listener);
  return [count, process.listenerCount(type)];
}));

// 12-13: a signal this process sends itself reaches its listeners, by name
// or number, with the signal's name and number.
add(async () => {
  const got = nextSignal();
  const sent = process.kill(process.pid, 'SIGUSR2');
  return [sent, await got, process.listenerCount('SIGUSR2')];
});
add(async () => {
  const got = nextSignal();
  const sent = process.kill(process.pid, SIGUSR2);
  return [sent, await got, process.listenerCount('SIGUSR2')];
});
// 14: several listeners, in order; once listeners go after their call.
add(async () => {
  const calls = [];
  let wake;
  const second = function second(name) {
    calls.push('second:' + name);
    wake();
  };
  process.once('SIGUSR2', function first(name) { calls.push('first:' + name); });
  process.on('SIGUSR2', second);
  await new Promise((resolve) => { wake = resolve; process.kill(process.pid, 'SIGUSR2'); });
  const countAfterFirst = process.listenerCount('SIGUSR2');
  await new Promise((resolve) => { wake = resolve; process.kill(process.pid, 'SIGUSR2'); });
  process.removeListener('SIGUSR2', second);
  return [calls, countAfterFirst, process.listenerCount('SIGUSR2')];
});
// 15: listeners added with prependListener and addListener, and a watch
// started again after its last listener went.
add(async () => {
  const calls = [];
  let wake;
  const later = function later() { calls.push('later'); wake(); };
  const earlier = function earlier() { calls.push('earlier'); };
  process.addListener('SIGUSR2', later);
  process.prependListener('SIGUSR2', earlier);
  await new Promise((resolve) => { wake = resolve; process.kill(process.pid, 'SIGUSR2'); });
  process.removeAllListeners('SIGUSR2');
  const countAfterRemoval = process.listenerCount('SIGUSR2');
  process.on('SIGUSR2', later);
  await new Promise((resolve) => { wake = resolve; process.kill(process.pid, 'SIGUSR2'); });
  process.off('SIGUSR2', later);
  return [calls, countAfterRemoval, process.listenerCount('SIGUSR2')];
});
// 16: emit calls the listeners with the arguments given.
add(() => {
  const calls = [];
  const listener = (...args) => calls.push(args);
  process.on('SIGUSR2', listener);
  const emitted = process.emit('SIGUSR2', 'manual', 1);
  process.off('SIGUSR2', listener);
  return [emitted, calls, process.emit('SIGUSR2')];
});
// 17: an exception a listener throws goes where an uncaught exception goes.
add(async () => {
  const caught = [];
  const onUncaught = (error) => caught.push(error.message);
  process.on('uncaughtException', onUncaught);
  const got = nextSignal();
  process.on('SIGUSR2', function thrower() { throw new Error('from listener'); });
  process.kill(process.pid, 'SIGUSR2');
  const result = await got;
  await new Promise((resolve) => setTimeout(resolve, 20));
  process.removeAllListeners('SIGUSR2');
  process.off('uncaughtException', onUncaught);
  return [result, caught];
});

// 18-23: child processes: kill sends the signal, which exit and close report.
// The shell execs sleep, so that the child is sleep with every shell: dash
// forks it, and the sleep a killed dash leaves holds the pipes open, which
// delays close, and dash waits for it before it ends by SIGINT.
add(() => child('exec sleep 5', (proc, record) => { record.kill = proc.kill(); }));
add(() => child('exec sleep 5', (proc, record) => { record.kill = proc.kill('SIGKILL'); }));
add(() => child('exec sleep 5', (proc, record) => { record.kill = proc.kill(os.constants.signals.SIGINT); }));
add(() => child('trap "exit 7" TERM; sleep 5 >/dev/null 2>&1 & wait', (proc, record) => { record.kill = proc.kill('SIGTERM'); }));
add(() => child('exit 3'));
add(() => child('exec sleep 5', (proc, record) => {
  record.kill = [proc.kill(0), proc.killed, proc.kill('sigusr1'.toUpperCase())];
}));
// 24: kill's errors, and kill after the exit.
add(() => new Promise((resolve) => {
  const proc = spawn('/bin/sh', ['-c', 'exit 0']);
  const errors = ['SIGFOO', 1000, -1, '', {}].map((sig) => attempt(() => proc.kill(sig)));
  proc.on('exit', () => resolve([errors, proc.kill('SIGTERM'), proc.killed, proc.kill(0)]));
}));

module.exports = cases;

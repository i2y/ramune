'use strict';
// child_process.exec and execFile differential cases. One case per entry; a
// case returns a value or a promise of one, which ../buffer/run.js
// serializes. Commands use only /bin/sh and POSIX tools present on macOS and
// Linux. No process id or machine-dependent path is part of a result.
const cp = require('child_process');
const util = require('util');
const fs = require('fs');
const os = require('os');
const path = require('path');

const cases = [];
function add(fn) { cases.push(fn); }

function nullable(value) {
  return value === undefined ? null : value;
}

function errorInfo(error) {
  if (error == null) return null;
  return {
    name: error.name,
    code: nullable(error.code),
    message: String(error.message),
    killed: nullable(error.killed),
    signal: nullable(error.signal),
    cmd: nullable(error.cmd),
    timedOut: nullable(error.timedOut),
    cause: error.cause === undefined ? null : String(error.cause),
    errno: nullable(error.errno),
    syscall: nullable(error.syscall),
    path: nullable(error.path),
    spawnargs: nullable(error.spawnargs),
  };
}

function execResult(command, options) {
  return new Promise((resolve) => {
    cp.exec(command, options || {}, (error, stdout, stderr) => {
      resolve({ error: errorInfo(error), stdout, stderr });
    });
  });
}

function execFileResult(file, args, options) {
  return new Promise((resolve) => {
    cp.execFile(file, args, options || {}, (error, stdout, stderr) => {
      resolve({ error: errorInfo(error), stdout, stderr });
    });
  });
}

function validationError(fn) {
  try {
    fn();
    return { returned: true };
  } catch (error) {
    return { name: error.name, code: error.code, message: error.message };
  }
}

function promisified(kind, command, options) {
  return (async () => {
    const promise = util.promisify(cp[kind])(command, options || {});
    const child = [typeof promise.child, typeof promise.child.kill, typeof promise.child.pid];
    try {
      const value = await promise;
      return { child, settled: 'fulfilled', value, error: null, errorStdout: null, errorStderr: null };
    } catch (error) {
      return {
        child,
        settled: 'rejected',
        value: null,
        error: errorInfo(error),
        errorStdout: error.stdout,
        errorStderr: error.stderr,
      };
    }
  })();
}

// 0: exec success: stdout and stderr of a command that exits zero.
add(() => execResult('printf out; printf err >&2'));

// 1: exec of a command that exits nonzero: err.code and the message.
add(() => execResult('printf out; printf err >&2; exit 7'));

// 2: a signal that ends the shell: err.signal, and err.code is null.
add(() => execResult('kill -TERM $$'));

// 3: timeout with the default SIGTERM.
add(() => execResult('sleep 5', { timeout: 100 }));

// 4: timeout with a custom killSignal.
add(() => execResult('sleep 5', { timeout: 100, killSignal: 'SIGKILL' }));

// 5: maxBuffer exceeded on stdout, truncated at maxBuffer.
add(() => execResult('printf 1234567890', { maxBuffer: 5 }));

// 6: maxBuffer exceeded on stderr, truncated at maxBuffer.
add(() => execResult('printf 1234567890 >&2', { maxBuffer: 5 }));

// 7: encoding 'buffer' makes stdout and stderr Buffers.
add(() => execResult('printf "\\377"', { encoding: 'buffer' }));

// 8: encoding 'latin1' makes strings of that encoding.
add(() => execResult('printf "\\377"', { encoding: 'latin1' }));

// 9: an unknown encoding makes Buffers.
add(() => execResult('printf "\\377"', { encoding: 'unknown-encoding' }));

// 10: cwd and env options. The directory is one this case makes, and its
// machine-dependent path is masked.
add(() => {
  const made = fs.mkdtempSync(path.join(os.tmpdir(), 'rmn-cp-'));
  const dir = fs.realpathSync(made);
  return new Promise((resolve) => {
    cp.exec('printf %s "$RMN_CP_X"; printf "|"; pwd', {
      cwd: dir,
      env: { RMN_CP_X: 'option' },
    }, (error, stdout, stderr) => {
      fs.rmSync(dir, { recursive: true, force: true });
      resolve({
        error: errorInfo(error),
        stdout: typeof stdout === 'string' ? stdout.split(dir).join('<cwd>') : stdout,
        stderr,
      });
    });
  });
});

// 11: execFile runs the file directly, with stdout and stderr.
add(() => execFileResult('/bin/sh', ['-c', 'printf out; printf err >&2']));

// 12: shell: true makes execFile run its file as a shell command. Passing
// the options object as the second argument is execFile's argument
// normalization.
add(() => new Promise((resolve) => {
  cp.execFile('printf out; printf err >&2', { shell: true }, (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  });
}));

// 13: execFile of a file that does not exist: the spawn error's fields.
add(() => new Promise((resolve) => {
  const child = cp.execFile('ramune-cp-missing-4f871f2d', ['x'], (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  });
  child.on('error', () => {});
}));

// 14: argument validation errors.
add(() => [
  validationError(() => cp.execFile('/bin/sh', [], 5)),
  validationError(() => cp.execFile('/bin/sh', [], { timeout: -1 })),
  validationError(() => cp.execFile('/bin/sh', [], { timeout: 1.5 })),
  validationError(() => cp.execFile('/bin/sh', [], { maxBuffer: 'x' })),
  validationError(() => cp.execFile('/bin/sh', [], { maxBuffer: -1 })),
  validationError(() => cp.execFile('/bin/sh', 'x')),
  validationError(() => cp.exec(5)),
  validationError(() => cp.execFile('/bin/sh', [], { killSignal: true })),
  validationError(() => cp.execFile('/bin/sh', [], {}, 'callback')),
]);

// 15: an AbortSignal aborted before the run.
add(() => new Promise((resolve) => {
  const controller = new AbortController();
  controller.abort('stop-before');
  cp.exec('sleep 5', { signal: controller.signal }, (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  });
}));

// 16: an AbortSignal aborted during the run.
add(() => new Promise((resolve) => {
  const controller = new AbortController();
  cp.exec('sleep 5', { signal: controller.signal }, (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  });
  setTimeout(() => controller.abort('stop-during'), 50);
}));

// 17: util.promisify(exec) success.
add(() => promisified('exec', 'printf out; printf err >&2'));

// 18: util.promisify(exec) failure: the rejection has stdout and stderr.
add(() => promisified('exec', 'printf out; printf err >&2; exit 7'));

// 19: util.promisify(execFile) success.
add(() => (async () => {
  const promise = util.promisify(cp.execFile)('/bin/sh', ['-c', 'printf out; printf err >&2']);
  const child = [typeof promise.child, typeof promise.child.kill, typeof promise.child.pid];
  try {
    const value = await promise;
    return { child, settled: 'fulfilled', value, error: null, errorStdout: null, errorStderr: null };
  } catch (error) {
    return {
      child,
      settled: 'rejected',
      value: null,
      error: errorInfo(error),
      errorStdout: error.stdout,
      errorStderr: error.stderr,
    };
  }
})());

// 20: util.promisify(execFile) failure: the rejection has stdout and stderr.
add(() => (async () => {
  const promise = util.promisify(cp.execFile)('/bin/sh', ['-c', 'printf out; printf err >&2; exit 7']);
  const child = [typeof promise.child, typeof promise.child.kill, typeof promise.child.pid];
  try {
    const value = await promise;
    return { child, settled: 'fulfilled', value, error: null, errorStdout: null, errorStderr: null };
  } catch (error) {
    return {
      child,
      settled: 'rejected',
      value: null,
      error: errorInfo(error),
      errorStdout: error.stdout,
      errorStderr: error.stderr,
    };
  }
})());

// 21: the order of the callback and the ChildProcess's exit and close
// events for a successful command. execFile's close listener calls the
// callback before the listener registered here.
add(() => new Promise((resolve) => {
  const order = [];
  const child = cp.exec('printf out', () => { order.push('callback'); });
  child.on('exit', (code, signal) => { order.push(['exit', code, signal]); });
  child.on('close', (code, signal) => {
    order.push(['close', code, signal]);
    resolve(order);
  });
}));

// 22: the order for a spawn error. execFile's error listener calls the
// callback before the listener registered here; there is no exit event.
add(() => new Promise((resolve) => {
  const order = [];
  const child = cp.execFile('ramune-cp-missing-4f871f2d', [], () => { order.push('callback'); });
  child.on('error', () => { order.push('error'); });
  child.on('exit', (code, signal) => { order.push(['exit', code, signal]); });
  child.on('close', (code, signal) => {
    order.push(['close', code, signal]);
    resolve(order);
  });
}));

// 23: callbacks given without an options object, exec's and execFile's.
add(() => Promise.all([
  new Promise((resolve) => cp.exec('printf exec', (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  })),
  new Promise((resolve) => cp.execFile('/bin/sh', ['-c', 'printf file'], (error, stdout, stderr) => {
    resolve({ error: errorInfo(error), stdout, stderr });
  })),
]));

module.exports = cases;

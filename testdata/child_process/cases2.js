'use strict';
// child_process stdio, spawnSync, execSync and execFileSync differential
// cases. Commands use only POSIX tools present on macOS and Linux. Raw
// errno values are not part of a result: their numbers differ between the
// two platforms, while libuv's error names do not.
const cp = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const cases = [];
function add(fn) { cases.push(fn); }

function makeTempDir() {
  return fs.mkdtempSync(path.join(os.tmpdir(), 'rmn-cp-stdio-'));
}

function nullable(value) {
  return value === undefined ? null : value;
}

function errorInfo(error) {
  if (error == null) return error;
  return {
    name: error.name,
    code: nullable(error.code),
    message: String(error.message),
    syscall: nullable(error.syscall),
    path: nullable(error.path),
    spawnargs: nullable(error.spawnargs),
    status: nullable(error.status),
    signal: nullable(error.signal),
    selfError: error.error === error,
  };
}

function validationError(fn) {
  try {
    fn();
    return { returned: true };
  } catch (error) {
    return { name: error.name, code: nullable(error.code), message: String(error.message) };
  }
}

function streamShape(stream) {
  if (stream === null) return null;
  if (typeof stream === 'object' && typeof stream.on === 'function') return 'stream';
  return typeof stream;
}

function spawnAsyncInfo(file, args, options) {
  return new Promise((resolve) => {
    let child;
    try {
      child = cp.spawn(file, args, options);
    } catch (error) {
      resolve({ thrown: errorInfo(error) });
      return;
    }
    const events = [];
    const stdoutChunks = [];
    const stderrChunks = [];
    let spawnError;
    if (child.stdout) child.stdout.on('data', (chunk) => stdoutChunks.push(chunk));
    if (child.stderr) child.stderr.on('data', (chunk) => stderrChunks.push(chunk));
    child.on('error', (error) => {
      spawnError = errorInfo(error);
      events.push(['error', error.code]);
    });
    child.on('exit', (code, signal) => events.push(['exit', code, signal]));
    child.on('close', (code, signal) => {
      events.push(['close', code, signal]);
      resolve({
        events,
        error: spawnError === undefined ? null : spawnError,
        exitCode: child.exitCode,
        signalCode: child.signalCode,
        closeCode: code,
        closeSignal: signal,
        stdout: child.stdout ? Buffer.concat(stdoutChunks) : null,
        stderr: child.stderr ? Buffer.concat(stderrChunks) : null,
        stdinNull: child.stdin === null,
        stdoutNull: child.stdout === null,
        stderrNull: child.stderr === null,
        stdioLength: child.stdio.length,
        stdioShapes: child.stdio.map(streamShape),
      });
    });
  });
}

function outputShape(value) {
  if (value === null) return null;
  if (Buffer.isBuffer(value)) return 'buffer';
  return typeof value;
}

function syncInfo(ret) {
  return {
    status: ret.status,
    signal: ret.signal,
    error: errorInfo(ret.error),
    errorUndefined: ret.error === undefined,
    pidType: typeof ret.pid,
    stdout: ret.stdout,
    stderr: ret.stderr,
    output: ret.output,
    outputShape: ret.output === null ? null : ret.output.map(outputShape),
  };
}

function thrownInfo(fn) {
  try {
    return { thrown: false, value: fn() };
  } catch (error) {
    return {
      thrown: true,
      error: errorInfo(error),
      stdout: error.stdout,
      stderr: error.stderr,
      output: error.output,
      pidType: typeof error.pid,
    };
  }
}

// 0: stdio validation errors of spawn and spawnSync. The one kind of IPC
// error Node itself defines for a synchronous fork is part of the case;
// asynchronous IPC is Ramune's documented unsupported kind.
add(() => [
  validationError(() => cp.spawn('/bin/true', [], { stdio: 'bogus' })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: 600 })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: ['bogus'] })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: [{}] })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: [{ type: 'pipe' }] })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: ['x'] })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: [Buffer.from([1, 2, 255])] })),
  validationError(() => cp.spawn('/bin/true', [], { stdio: [new Uint8Array([1, 2])] })),
  validationError(() => cp.spawnSync('/bin/true', [], { stdio: 'bogus' })),
  validationError(() => cp.spawnSync('/bin/true', [], { stdio: ['ipc'] })),
  validationError(() => cp.spawnSync('cat', [], { input: 1234 })),
]);

// 1: asynchronous 'ignore': no streams, and the child's first three
// descriptors are character devices (the null device). The child writes
// what it sees to a file open as its descriptor 3.
add(() => {
  const dir = makeTempDir();
  const file = path.join(dir, 'seen');
  const fd = fs.openSync(file, 'w');
  const command = 'if [ -c /dev/stdin ]; then printf inchar >&3; else printf innot >&3; fi;' +
    'if [ -c /dev/stdout ]; then printf "|outchar" >&3; else printf "|outnot" >&3; fi;' +
    'if [ -c /dev/stderr ]; then printf "|errchar" >&3; else printf "|errnot" >&3; fi';
  const pending = spawnAsyncInfo('/bin/sh', ['-c', command], {
    stdio: ['ignore', 'ignore', 'ignore', fd],
  });
  // The child has a duplicate: the parent may close its own descriptor at
  // once, as it can after uv_spawn.
  fs.closeSync(fd);
  return pending.then((result) => {
    result.seen = fs.readFileSync(file, 'utf8');
    fs.rmSync(dir, { recursive: true, force: true });
    return result;
  });
});

// 2: a one-entry stdio array defaults the missing first three entries to
// pipes.
add(() => spawnAsyncInfo('/bin/sh', ['-c', 'printf out; printf err >&2'], { stdio: ['pipe'] }));

// 3: an array mixing ignore, a pipe and a descriptor number past index 2:
// descriptor 3 is the open file, and the parent's stdout stream is the
// only stdio stream.
add(() => {
  const dir = makeTempDir();
  const file = path.join(dir, 'out');
  const fd = fs.openSync(file, 'w');
  const pending = spawnAsyncInfo('/bin/sh', ['-c', 'printf stdoutout; printf fileout >&3; printf err >&2'], {
    stdio: ['ignore', 'pipe', 'ignore', fd],
  });
  fs.closeSync(fd);
  return pending.then((result) => {
    result.file = fs.readFileSync(file, 'utf8');
    fs.rmSync(dir, { recursive: true, force: true });
    return result;
  });
});

// 4: a descriptor number at index 1 replaces the stdout pipe.
add(() => {
  const dir = makeTempDir();
  const file = path.join(dir, 'out');
  const fd = fs.openSync(file, 'w');
  const pending = spawnAsyncInfo('/bin/sh', ['-c', 'printf fileout'], {
    stdio: ['ignore', { fd: fd }, 'ignore'],
  });
  fs.closeSync(fd);
  return pending.then((result) => {
    result.file = fs.readFileSync(file, 'utf8');
    fs.rmSync(dir, { recursive: true, force: true });
    return result;
  });
});

// 5: asynchronous 'overlapped' is a pipe on Unix.
add(() => spawnAsyncInfo('/bin/sh', ['-c', 'printf out'], { stdio: 'overlapped' }));

// 6: spawnSync success: output[0] is null, stdout and stderr are Buffers.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out; printf err >&2'])));

// 7: spawnSync of a command that exits nonzero has no error.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out; printf err >&2; exit 7'])));

// 8: a signal that ends the shell: status is null and signal is its name.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'kill -TERM $$'])));

// 9: timeout with the default SIGTERM.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'sleep 5'], { timeout: 100 })));

// 10: timeout with a custom killSignal.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'sleep 5'], { timeout: 100, killSignal: 'SIGKILL' })));

// 11: maxBuffer is the total over every output pipe. The output already
// read can be larger than maxBuffer; the later output is absent.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf 123456; sleep 1; printf 789'], { maxBuffer: 5, timeout: 3000 })));

// 12: input as a string goes to stdin.
add(() => syncInfo(cp.spawnSync('cat', [], { input: 'hello input' })));

// 13: input as a Buffer goes to stdin, byte for byte.
add(() => syncInfo(cp.spawnSync('cat', [], { input: Buffer.from([0, 255, 65, 10]) })));

// 14: encoding utf8 makes every piped output a string.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out; printf err >&2'], { encoding: 'utf8' })));

// 15: encoding latin1 decodes output bytes.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf "\\377"'], { encoding: 'latin1' })));

// 16: a file that cannot be run: error, path, spawnargs, no output array.
add(() => syncInfo(cp.spawnSync('ramune-cp-missing-4f871f2d', ['x'])));

// 17: 'ignore' gives a null output entry for every descriptor.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out; printf err >&2'], { stdio: 'ignore' })));

// 18: a pipe past index 2 is output[3] in the synchronous functions.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf one; printf two >&2; printf three >&3'], {
  stdio: ['pipe', 'pipe', 'pipe', 'pipe'],
})));

// 19: maxBuffer Infinity disables the limit.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out'], { maxBuffer: Infinity })));

// 20: shell: true runs the file as a shell command.
add(() => syncInfo(cp.spawnSync('printf shellout', { shell: true })));

// 21: execSync success returns stdout as a Buffer.
add(() => thrownInfo(() => cp.execSync('printf out')));

// 22: execSync encoding makes the return value a string.
add(() => thrownInfo(() => cp.execSync('printf out', { encoding: 'utf8' })));

// 23: execSync failure with stdio 'pipe': the thrown error carries status,
// signal, output, pid, stdout and stderr, and its message ends in stderr.
add(() => thrownInfo(() => cp.execSync('printf out; printf err >&2; exit 7', { stdio: 'pipe' })));

// 24: execSync input.
add(() => thrownInfo(() => cp.execSync('cat', { input: 'exec input' })));

// 25: execSync with stdio 'ignore' returns null.
add(() => thrownInfo(() => cp.execSync('printf out', { stdio: 'ignore' })));

// 26: execFileSync success.
add(() => thrownInfo(() => cp.execFileSync('/bin/sh', ['-c', 'printf out'])));

// 27: execFileSync failure with stdio 'pipe'.
add(() => thrownInfo(() => cp.execFileSync('/bin/sh', ['-c', 'printf out; printf err >&2; exit 7'], { stdio: 'pipe' })));

// 28: execFileSync of a file that does not exist throws the spawn error,
// with ret's fields assigned to it.
add(() => thrownInfo(() => cp.execFileSync('ramune-cp-missing-4f871f2d', ['x'])));

// 29: maxBuffer 0 is no limit, as SyncProcessRunner's zero max_buffer_ is.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf 123456789'], { maxBuffer: 0 })));

// 30: spawnSync with ignore, a pipe and a descriptor number past index 2:
// the child writes the open file as descriptor 3 while stdout stays piped.
add(() => {
  const dir = makeTempDir();
  const file = path.join(dir, 'syncout');
  const fd = fs.openSync(file, 'w');
  const ret = cp.spawnSync('/bin/sh', ['-c', 'printf stdoutout; printf fileout >&3; printf err >&2'], {
    stdio: ['ignore', 'pipe', 'ignore', fd],
  });
  fs.closeSync(fd);
  const result = { sync: syncInfo(ret), file: fs.readFileSync(file, 'utf8') };
  fs.rmSync(dir, { recursive: true, force: true });
  return result;
});


// 31: a direct input entry of a synchronous fork is not a stdio entry in
// Node's getValidStdio either: it is skipped. The later entries move down
// but keep the readable/writable flags of their original indexes, so these
// two entries are both child-writable and output has length two.
add(() => syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf z0 >&0 2>/dev/null; printf z1 >&1'], {
  stdio: [Buffer.from('x')],
  timeout: 1000,
})));

// 32: when the skipped input entry is at index 1, the first pipe keeps its
// normal stdin direction and closes with no input; the output array is still
// shortened by the skipped entry.
add(() => syncInfo(cp.spawnSync('cat', [], {
  stdio: ['pipe', Buffer.from('zz')],
  timeout: 1000,
})));

// 33: a bad descriptor number is EBADF: asynchronous spawn throws it
// synchronously, while spawnSync returns it on the result.
add(() => [
  validationError(() => cp.spawn('/bin/sh', ['-c', 'true'], { stdio: ['ignore', 999999, 'ignore'] })),
  syncInfo(cp.spawnSync('/bin/sh', ['-c', 'true'], { stdio: ['ignore', 999999, 'ignore'] })),
]);

// 34: a stream with a numeric fd supplies the descriptor of an
// asynchronous spawn.
add(() => new Promise((resolve) => {
  const dir = makeTempDir();
  const file = path.join(dir, 'streamout');
  const stream = fs.createWriteStream(file);
  stream.on('open', () => {
    const pending = spawnAsyncInfo('/bin/sh', ['-c', 'printf asyncstream'], {
      stdio: ['ignore', stream, 'ignore'],
    });
    stream.end();
    pending.then((result) => {
      result.file = fs.readFileSync(file, 'utf8');
      fs.rmSync(dir, { recursive: true, force: true });
      resolve(result);
    });
  });
}));

// 35: the same stream form supplies the descriptor of spawnSync.
add(() => new Promise((resolve) => {
  const dir = makeTempDir();
  const file = path.join(dir, 'streamout');
  const stream = fs.createWriteStream(file);
  stream.on('open', () => {
    const ret = cp.spawnSync('/bin/sh', ['-c', 'printf syncstream'], {
      stdio: ['ignore', stream, 'ignore'],
    });
    stream.end();
    const result = { sync: syncInfo(ret), file: fs.readFileSync(file, 'utf8') };
    fs.rmSync(dir, { recursive: true, force: true });
    resolve(result);
  });
}));

// 36: an ignored entry past index 2 leaves the child's descriptor closed,
// in spawnSync and in spawn; libuv opens the null device only as 0, 1 and 2.
add(() => {
  const command = 'if [ -e /dev/fd/3 ]; then printf open; else printf closed; fi';
  const sync = syncInfo(cp.spawnSync('/bin/sh', ['-c', command], { stdio: ['pipe', 'pipe', 'pipe', 'ignore'] }));
  return spawnAsyncInfo('/bin/sh', ['-c', command], { stdio: ['ignore', 'pipe', 'ignore', 'ignore'] })
    .then((async) => ({ sync, async }));
});

// 37: the null device of an ignored descriptor 1 or 2 is open for reading
// and writing (cat reads it). The child reports through a file open as its
// descriptor 3.
add(() => {
  const dir = makeTempDir();
  const file = path.join(dir, 'modes');
  const fd = fs.openSync(file, 'w');
  const command = 'if cat <&1 >/dev/null 2>/dev/null; then printf "1r" >&3; else printf "1-" >&3; fi;' +
    'if cat <&2 >/dev/null 2>/dev/null; then printf " 2r" >&3; else printf " 2-" >&3; fi';
  const ret = cp.spawnSync('/bin/sh', ['-c', command], { stdio: ['ignore', 'ignore', 'ignore', fd] });
  fs.closeSync(fd);
  const result = { sync: syncInfo(ret), modes: fs.readFileSync(file, 'utf8') };
  fs.rmSync(dir, { recursive: true, force: true });
  return result;
});

// 38: the descriptor -1 is EINVAL; a lower negative one is the null
// device, as libuv takes a stdio entry with no descriptor.
add(() => [
  validationError(() => cp.spawn('/bin/sh', ['-c', 'true'], { stdio: ['ignore', { fd: -1 }, 'ignore'] })),
  syncInfo(cp.spawnSync('/bin/sh', ['-c', 'true'], { stdio: ['ignore', { fd: -1 }, 'ignore'] })),
  syncInfo(cp.spawnSync('/bin/sh', ['-c', 'printf out; printf err >&2'], { stdio: ['ignore', { fd: -2 }, 'pipe'] })),
]);

module.exports = cases;

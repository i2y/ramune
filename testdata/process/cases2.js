'use strict';
// process object differential cases. Host-dependent values are comparisons
// with independent sources, and temporary paths are masked.
const fs = require('fs');
const os = require('os');
const path = require('path');
const cp = require('child_process');

function errInfo(fn) {
  try { return ['returned', fn()]; } catch (e) { return [e.name, e.code || null, String(e.message)]; }
}
function command(name, args) {
  // The tools live in the sbin directories too (macOS's sysctl), which the
  // PATH of a reference run under env -i lacks: name them all here so that
  // node and Ramune find the same tools wherever they run.
  const env = { PATH: '/usr/bin:/bin:/usr/sbin:/sbin' };
  try { return String(cp.execFileSync(name, args || [], { env, stdio: ['ignore', 'pipe', 'ignore'] })).trim(); } catch (_) { return null; }
}
function descriptorEntries(object, name) {
  return Object.getOwnPropertyNames(object).map((key) => {
    const d = Object.getOwnPropertyDescriptor(object, key);
    return [key, 'value' in d ? 'value' : 'getter', d.writable === true, d.enumerable, d.configurable];
  });
}

module.exports = [
  // 0: hrtime, hrtime.bigint and uptime shapes and monotonicity.
  () => {
    const h = process.hrtime();
    const b1 = process.hrtime.bigint();
    const d = process.hrtime(h);
    const b2 = process.hrtime.bigint();
    return [Array.isArray(h), h.length, h.every(Number.isInteger), h[1] >= 0 && h[1] < 1e9,
      typeof b1 === 'bigint', b2 >= b1, Array.isArray(d), d[0] >= 0, d[1] >= 0 && d[1] < 1e9,
      typeof process.uptime(), process.uptime() >= 0];
  },
  // 1: hrtime argument validation and Node's NaN element behavior.
  () => [errInfo(() => process.hrtime({})), errInfo(() => process.hrtime([1])), errInfo(() => process.hrtime('time')),
    Number.isNaN(process.hrtime([1, 'x'])[1])],
  // 2: cpuUsage, threadCpuUsage and resourceUsage shapes, validation and monotonic differences.
  () => {
    const c = process.cpuUsage();
    const c2 = process.cpuUsage(c);
    const t = process.threadCpuUsage();
    const r = process.resourceUsage();
    return [Object.keys(c), c.user >= 0, c.system >= 0, c2.user >= 0, c2.system >= 0,
      Object.keys(t), t.user >= 0, t.system >= 0,
      Object.keys(r), r.userCPUTime >= 0, r.systemCPUTime >= 0, r.maxRSS >= 0, r.involuntaryContextSwitches >= 0,
      errInfo(() => process.cpuUsage(null)).map((x, i) => i === 1 && typeof x === 'object' ? 'object' : x),
      errInfo(() => process.cpuUsage({})), errInfo(() => process.cpuUsage({ user: -1, system: 0 }))];
  },
  // 3: memoryUsage has real positive rss and nonnegative heap fields.
  () => {
    const m = process.memoryUsage();
    return [Object.keys(m), m.rss > 0, m.heapTotal >= 0, m.heapUsed >= 0, m.external >= 0, m.arrayBuffers >= 0,
      process.memoryUsage.rss() > 0, process.memoryUsage.rss() <= m.rss + 1024 * 1024];
  },
  // 4: process metadata, ppid against ps, and small fixed members.
  () => {
    // ps(1) on macOS; /proc on Linux, where minimal systems have no ps.
    let ps = null;
    if (process.platform === 'linux') {
      try {
        const stat = fs.readFileSync('/proc/' + process.pid + '/stat', 'utf8');
        ps = stat.slice(stat.lastIndexOf(')') + 2).split(' ')[1];
      } catch (_) {}
    } else {
      ps = command('ps', ['-o', 'ppid=', '-p', String(process.pid)]);
    }
    return [process.platform === 'win32' ? Number.isInteger(process.ppid) && process.ppid >= 0 : (ps === null ? 'external-unavailable' : String(process.ppid) === ps), typeof process.title, process.title.length > 0,
      typeof process.argv0, process.argv0.length > 0, process.debugPort, process.domain,
      Array.isArray(process._preload_modules), process._preload_modules.length];
  },
  // 5: title round trip, truncation remains bounded, and debugPort validation.
  () => {
    const old = process.title;
    const long = 'x'.repeat(8192);
    process.title = 'ramune-corpus-title';
    const changed = process.title;
    process.title = long;
    const truncated = process.title;
    process.title = old;
    return [changed, process.platform === 'win32' ? truncated.length <= long.length : truncated.length < long.length, truncated.length > 0,
      errInfo(() => { process.debugPort = 1; }), process.debugPort];
  },
  // 6: POSIX credential getters.
  () => process.platform === 'win32' ? ['win32', process.getuid === undefined] :
    ['posix', String(process.getuid()) === command('id', ['-u']), String(process.geteuid()) === command('id', ['-u']),
      String(process.getgid()) === command('id', ['-g']), Array.isArray(process.getgroups()), process.getgroups().every(Number.isInteger)],
  // 7: credential lookup and validation errors, including uid_not_found and unknown groups.
  () => process.platform === 'win32' ? ['win32'] : [
    errInfo(() => process.setuid('nonexistent-user-xyz')), errInfo(() => process.setgid('nonexistent-group-xyz')),
    errInfo(() => process.setuid(4294967295)), errInfo(() => process.setgroups(['nonexistent-group-xyz'])),
    errInfo(() => process.setuid(-1)), errInfo(() => process.initgroups('nonexistent-user-xyz', 'nonexistent-group-xyz'))],
  // 8: credential system failure as a non-root user; root, for whom setuid
  // succeeds, skips the case.
  () => {
    if (process.platform === 'win32') return ['win32'];
    if (process.geteuid() === 0) return { corpusSkip: 'setuid succeeds for root' };
    const target = process.geteuid() + 1;
    return [errInfo(() => process.setuid(target)), process.geteuid() !== target];
  },
  // 9: _debugProcess argument and system errors.
  () => process.platform === 'win32' ? ['win32'] : [errInfo(() => process._debugProcess()), errInfo(() => process._debugProcess(99999999))],
  // 10: execve validation and failure with valid argv/env objects.
  () => [errInfo(() => process.execve()), errInfo(() => process.execve(1, [], {})),
    errInfo(() => process.execve('/definitely/missing/ramune-execve', ['/definitely/missing/ramune-execve'], { RAMUNE_EXECVE_TEST: '1' }))],
  // 11: loadEnvFile in a temporary directory: success, no overwrite of an existing variable, and ENOENT.
  () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ramune-process-corpus-'));
    const file = path.join(dir, '.env');
    const missing = path.join(dir, 'missing.env');
    const mask = (x) => x.map((v) => typeof v === 'string' ? (process.platform === 'win32' ? v.replaceAll(dir, '<tmp>').replace(/(<tmp>)([^\s'"]*)/g, (m, base, rest) => base + rest.replace(/\\/g, '/')) : v.replaceAll(dir, '<tmp>')) : v);
    try {
      fs.writeFileSync(file, 'RAMUNE_CORPUS_ENV=load-env-ok\nRAMUNE_CORPUS_KEEP=file\n');
      delete process.env.RAMUNE_CORPUS_ENV;
      process.env.RAMUNE_CORPUS_KEEP = 'already-set';
      process.loadEnvFile(file);
      const loaded = process.env.RAMUNE_CORPUS_ENV;
      const kept = process.env.RAMUNE_CORPUS_KEEP;
      delete process.env.RAMUNE_CORPUS_ENV;
      delete process.env.RAMUNE_CORPUS_KEEP;
      return [loaded, kept, mask(errInfo(() => process.loadEnvFile(missing)))];
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  },
  // 12: feature property kinds and descriptors (values are separate because Ramune intentionally differs).
  () => [Object.getOwnPropertyNames(process.features), descriptorEntries(process.features, 'features'),
    Object.getOwnPropertyDescriptor(process, 'features').writable, Object.getOwnPropertyDescriptor(process, 'features').configurable],
  // 13: release property kinds and value (pinned: Ramune reports v20.0.0 because process.version does).
  () => [descriptorEntries(process.release, 'release'), Object.getOwnPropertyDescriptor(process, 'release')],
  // 14: config key order, freezing and property kind, whose facts do not depend on the host.
  () => [Object.keys(process.config), Object.isFrozen(process.config),
    Object.isFrozen(process.config.variables), Object.isFrozen(process.config.target_defaults),
    Object.getOwnPropertyDescriptor(process, 'config').writable],
  // 15: config variable keys (pinned: Ramune reports its own small build fact set).
  () => Object.keys(process.config.variables),
  // 16: builtins, finalization and small members.
  () => [process.getBuiltinModule('os') === require('os'), process.getBuiltinModule('node:os') === require('os'),
    process.getBuiltinModule('no-such-module-xyz'), typeof process.finalization, typeof process.finalization.register,
    typeof process.openStdin, typeof process._debugEnd, typeof process._startProfilerIdleNotifier,
    typeof process._stopProfilerIdleNotifier, errInfo(() => process.dlopen()), errInfo(() => process._linkedBinding('missing'))],
  // 15: ref and unref call the handle's methods, with the symbol taking precedence.
  () => {
    const calls = [];
    const handle = {
      ref() { calls.push('ref'); },
      unref() { calls.push('unref'); },
      [Symbol.for('nodejs.ref')]() { calls.push('symref'); },
      [Symbol.for('nodejs.unref')]() { calls.push('symunref'); },
    };
    process.ref(handle);
    process.unref(handle);
    process.ref(null);
    process.unref(undefined);
    return calls;
  },
  // 17: availableMemory and constrainedMemory invariants.
  () => [typeof process.availableMemory(), process.availableMemory() >= 0, typeof process.constrainedMemory(), process.constrainedMemory() >= 0,
    process.constrainedMemory() === 0 || process.availableMemory() <= process.constrainedMemory()],
  // 18: feature values (pinned: Ramune's true values intentionally differ from this Node build).
  () => Object.getOwnPropertyNames(process.features).map((name) => process.features[name]),
];
// POSIX credentials, process debugging and execve either do not exist or
// fail before argument validation on Windows. Their POSIX results cannot be
// represented in the fixture.
if (process.platform === 'win32') {
  const reasons = {
    6: 'Node on win32 has no POSIX credential getters',
    7: 'Node on win32 has no POSIX credential setters',
    8: 'Node on win32 has no POSIX setuid semantics',
    9: 'Node on win32 has no POSIX process debugging operation',
    10: 'Node on win32 throws ERR_FEATURE_UNAVAILABLE_ON_PLATFORM for process.execve before these POSIX validations',
  };
  for (const [index, reason] of Object.entries(reasons)) module.exports[index] = () => ({ corpusSkip: reason });
}

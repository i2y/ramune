'use strict';
// require('os') differential cases. Values that depend on the host are
// compared with an independent source inside the case, so the fixture is
// machine independent.
const os = require('os');
const fs = require('fs');
const cp = require('child_process');

function errInfo(fn) {
  try { return ['returned', fn()]; } catch (e) {
    return [e.name, e.code || null, String(e.message).replace(/pid \d+/g, 'pid <pid>')];
  }
}
function command(name, args) {
  // The tools live in the sbin directories too (macOS's sysctl), which the
  // PATH of a reference run under env -i lacks: name them all here so that
  // node and Ramune find the same tools wherever they run.
  const env = { PATH: '/usr/bin:/bin:/usr/sbin:/sbin' };
  try { return String(cp.execFileSync(name, args || [], { env, stdio: ['ignore', 'pipe', 'ignore'] })).trim(); } catch (_) { return null; }
}
function posix() { return process.platform !== 'win32'; }
function userDatabase() {
  if (!posix()) return null;
  if (process.platform === 'darwin') {
    const name = command('id', ['-un']);
    if (name === null) return null;
    const home = command('dscl', ['.', '-read', '/Users/' + name, 'NFSHomeDirectory']);
    const shell = command('dscl', ['.', '-read', '/Users/' + name, 'UserShell']);
    if (home === null || shell === null) return null;
    return {
      name,
      home: (home.match(/^NFSHomeDirectory:\s*(.*)$/m) || [])[1] || '',
      shell: (shell.match(/^UserShell:\s*(.*)$/m) || [])[1] || '',
    };
  }
  const entry = command('getent', ['passwd', String(Number(command('id', ['-u'])))]);
  if (entry === null || entry === '') return null;
  const fields = entry.split(':');
  return { name: fields[0], home: fields[5], shell: fields[6] };
}

module.exports = [
  // 0: hostname and uname values against the system tools.
  () => {
    const unameS = command('uname', ['-s']);
    const unameR = command('uname', ['-r']);
    const unameV = command('uname', ['-v']);
    const unameM = command('uname', ['-m']);
    const host = command('hostname');
    return [os.hostname() === host, os.type() === unameS, os.release() === unameR, os.version() === unameV, os.machine() === unameM];
  },
  // 1: total memory against hw.memsize or /proc/meminfo, and free memory invariants.
  () => {
    let expected = null;
    if (process.platform === 'darwin') {
      const v = command('sysctl', ['-n', 'hw.memsize']);
      if (v !== null && /^\d+$/.test(v)) expected = Number(v);
    } else if (posix()) {
      try {
        const m = fs.readFileSync('/proc/meminfo', 'utf8').match(/^MemTotal:\s+(\d+) kB/m);
        if (m) expected = Number(m[1]) * 1024;
      } catch (_) {}
    }
    return [expected === null ? 'external-unavailable' : os.totalmem() === expected,
      Number.isInteger(os.totalmem()), os.totalmem() > 0,
      Number.isInteger(os.freemem()), os.freemem() >= 0, os.freemem() <= os.totalmem()];
  },
  // 2: CPU count, independent model source, shapes and monotonic cumulative times.
  () => {
    const first = os.cpus();
    const second = os.cpus();
    let model = null;
    if (process.platform === 'darwin') {
      model = command('sysctl', ['-n', 'machdep.cpu.brand_string']) || command('sysctl', ['-n', 'hw.model']);
    } else if (posix()) {
      if (process.arch === 'arm64') {
        // libuv names an arm64 core from its table of "CPU part" codes, or
        // calls it "unknown": the model is never the code itself.
        model = first.length > 0 && first[0].model.length > 0 && !/^0x[0-9a-f]+$/i.test(first[0].model) ? first[0].model : '';
      } else {
        try {
          const text = fs.readFileSync('/proc/cpuinfo', 'utf8');
          // libuv's marker for each architecture (x86's cpu family line comes
          // before its model name, so the marker must be the right one).
          const marker = { ppc: 'cpu', ppc64: 'cpu', mips: 'cpu model', mipsel: 'cpu model', loong64: 'cpu family' }[process.arch] || 'model name';
          const m = text.match(new RegExp('^' + marker + '\\s*:\\s*(.+)$', 'm')) ||
            (process.arch === 'arm' ? text.match(/^Processor\s*:\s*(.+)$/m) : null);
          if (m) model = m[1];
        } catch (_) {}
      }
    }
    const configured = command('getconf', ['_NPROCESSORS_ONLN']);
    const shape = first.every((c) => typeof c.model === 'string' && c.model.length > 0 &&
      Number.isFinite(c.speed) && c.speed >= 0 &&
      ['user', 'nice', 'sys', 'idle', 'irq'].every((k) => Number.isFinite(c.times[k]) && c.times[k] >= 0));
    const monotonic = first.length === second.length && first.every((c, i) =>
      ['user', 'nice', 'sys', 'idle', 'irq'].every((k) => second[i].times[k] >= c.times[k]));
    return [first.length > 0, configured === null ? 'external-unavailable' : first.length <= Number(configured),
      model === null ? 'model-external-unavailable' : first[0].model === model,
      shape, monotonic, os.availableParallelism() >= 1, os.availableParallelism() <= first.length];
  },
  // 3: interfaces have valid values, the loopback entry and names visible to ifconfig or ip.
  () => {
    const nets = os.networkInterfaces();
    const names = Object.keys(nets);
    const loop = nets[process.platform === 'darwin' ? 'lo0' : 'lo'] || [];
    const entries = [];
    for (const name of names) for (const n of nets[name]) entries.push(n);
    let external = 'external-unavailable';
    if (process.platform === 'darwin') {
      const text = command('/sbin/ifconfig');
      if (text !== null) external = names.every((name) => new RegExp('(^|\\n)' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ':').test(text));
    } else if (posix()) {
      // Every interface has a directory in /sys/class/net, which minimal
      // systems without ip(8) have too.
      try {
        const seen = new Set(fs.readdirSync('/sys/class/net'));
        external = names.every((name) => seen.has(name) || seen.has(name.split(':')[0]));
      } catch (_) {}
    }
    return [entries.length > 0,
      entries.every((n) => typeof n.address === 'string' && typeof n.netmask === 'string' &&
        (n.family === 'IPv4' || n.family === 'IPv6') && /^([0-9a-f]{2}:){5}[0-9a-f]{2}$/.test(n.mac) &&
        typeof n.internal === 'boolean' && typeof n.cidr === 'string' && n.cidr.includes('/') &&
        (n.scopeid === undefined || Number.isInteger(n.scopeid))),
      loop.some((n) => n.address === '127.0.0.1' && n.cidr === '127.0.0.1/8' && n.internal === true), external];
  },
  // 4: userInfo against id and the user database.
  () => {
    const u = os.userInfo();
    const db = userDatabase();
    return [String(u.uid) === command('id', ['-u']), String(u.gid) === command('id', ['-g']), u.username === command('id', ['-un']),
      db === null ? 'database-unavailable' : [u.homedir === db.home, u.shell === db.shell]];
  },
  // 5: homedir's HOME rules: set empty means empty, set means its value, unset means passwd.
  () => {
    const old = process.env.HOME;
    const had = Object.prototype.hasOwnProperty.call(process.env, 'HOME');
    try {
      process.env.HOME = '';
      const empty = os.homedir();
      process.env.HOME = '/ramune-home-comparison';
      const set = os.homedir();
      delete process.env.HOME;
      const unset = os.homedir();
      return [empty === '', set === '/ramune-home-comparison', unset === os.userInfo().homedir];
    } finally {
      if (had) process.env.HOME = old; else delete process.env.HOME;
    }
  },
  // 6: userInfo encodings compared with independent Buffer conversions.
  () => {
    const plain = os.userInfo();
    const hex = os.userInfo({ encoding: 'hex' });
    const latin1 = os.userInfo({ encoding: 'latin1' });
    const upper = os.userInfo({ encoding: 'BUFFER' });
    const unknown = os.userInfo({ encoding: 'not-an-encoding' });
    const numeric = os.userInfo({ encoding: 1 });
    return [hex.username === Buffer.from(plain.username, 'utf8').toString('hex'),
      hex.homedir === Buffer.from(plain.homedir, 'utf8').toString('hex'),
      typeof latin1.username === 'string', Buffer.isBuffer(upper.username), Buffer.isBuffer(upper.homedir),
      upper.username.toString('utf8') === plain.username, upper.homedir.toString('utf8') === plain.homedir,
      unknown.username === plain.username, numeric.username === plain.username];
  },
  // 7: uptime against the boot time source where available; both sides report a sandbox EPERM alike.
  () => {
    let expected = null;
    if (process.platform === 'linux') {
      try { expected = Number(fs.readFileSync('/proc/uptime', 'utf8').split(/\s+/)[0]); } catch (_) {}
    } else if (process.platform === 'darwin') {
      const boot = command('sysctl', ['-n', 'kern.boottime']);
      if (boot !== null) {
        const sec = Number((boot.match(/sec\s*=\s*(\d+)/) || [])[1] || boot);
        if (Number.isFinite(sec)) expected = Math.floor(Date.now() / 1000) - sec;
      }
    }
    try {
      const up = os.uptime();
      return ['returned', up >= 0, expected === null ? 'external-unavailable' : Math.abs(up - expected) <= 5];
    } catch (e) { return ['error', e.code, expected === null ? 'external-unavailable' : 'unexpected']; }
  },
  // 8: load averages within tolerance of the system source.
  () => {
    let expected = null;
    if (process.platform === 'linux') {
      try { expected = fs.readFileSync('/proc/loadavg', 'utf8').split(/\s+/).slice(0, 3).map(Number); } catch (_) {}
    } else if (process.platform === 'darwin') {
      const text = command('sysctl', ['-n', 'vm.loadavg']);
      if (text !== null) {
        const values = text.match(/[0-9]+(?:\.[0-9]+)?/g);
        if (values && values.length >= 3) expected = values.slice(0, 3).map(Number);
      }
    }
    const load = os.loadavg();
    return [load.length, load.every((x) => Number.isFinite(x) && x >= 0),
      expected === null ? 'external-unavailable' : load.every((x, i) => Math.abs(x - expected[i]) < 1.5)];
  },
  // 9: priorities: the current process is readable and argument/system errors are Node's.
  () => [typeof os.getPriority(), errInfo(() => os.getPriority('x')), errInfo(() => os.getPriority(99999999)),
    errInfo(() => os.setPriority(0, 99)), errInfo(() => os.setPriority('x', 0)), errInfo(() => os.setPriority(0, 'x'))],
  // 10: constants, endianness, tmpdir and devNull shapes.
  () => [os.endianness() === 'LE' || os.endianness() === 'BE', typeof os.constants.signals.SIGINT,
    typeof os.constants.errno.ENOENT, os.constants.priority.PRIORITY_LOW, typeof os.tmpdir(), os.devNull === (process.platform === 'win32' ? '\\\\.\\nul' : '/dev/null'),
    os.EOL === '\n' || os.EOL === '\r\n'],
  // 11: os function property shapes, including the Symbol.toPrimitive methods of lib/os.js.
  () => [typeof os.hostname[Symbol.toPrimitive], typeof os.cpus[Symbol.toPrimitive], typeof os.networkInterfaces[Symbol.toPrimitive],
    os.hostname[Symbol.toPrimitive]('string') === os.hostname(), typeof os.EOL, Object.isFrozen(os.constants) === false],
];
// The independent sources of these cases are POSIX interfaces and system
// tools. They do not exist on Windows, so the comparison cannot run there.
if (process.platform === 'win32') {
  const reasons = {
    0: 'Windows has no POSIX uname or hostname tool for this comparison',
    1: 'Windows has no sysctl or /proc memory source for this comparison',
    2: 'Windows has no sysctl, /proc or getconf CPU source for this comparison',
    3: 'Windows has neither ifconfig nor /sys/class/net for this interface comparison',
    7: 'Windows has no sysctl or /proc uptime source for this comparison',
    8: 'Windows has no sysctl or /proc load-average source for this comparison',
  };
  for (const [index, reason] of Object.entries(reasons)) module.exports[index] = () => ({ corpusSkip: reason });
  // libuv's uv_os_get_passwd on win32 gives the uid and gid -1, no shell,
  // the name GetUserNameW gives (the USERNAME variable) and the profile
  // directory of the process's token (USERPROFILE's). uv_os_homedir reads
  // USERPROFILE, refusing one shorter than three characters with ENOENT.
  // These answers compare as the Unix cases' do.
  module.exports[4] = () => {
    const u = os.userInfo();
    return [u.uid === -1, u.gid === -1, u.username === process.env.USERNAME,
      [u.homedir === process.env.USERPROFILE, u.shell === null]];
  };
  module.exports[5] = () => {
    const old = process.env.USERPROFILE;
    const had = Object.prototype.hasOwnProperty.call(process.env, 'USERPROFILE');
    try {
      process.env.USERPROFILE = '';
      let refused;
      try {
        os.homedir();
        refused = false;
      } catch (e) {
        refused = e.code === 'ERR_SYSTEM_ERROR' && e.info !== undefined && e.info.code === 'ENOENT';
      }
      process.env.USERPROFILE = 'C:\\ramune-home-comparison';
      const set = os.homedir();
      delete process.env.USERPROFILE;
      const unset = os.homedir();
      return [refused, set === 'C:\\ramune-home-comparison', unset === os.userInfo().homedir];
    } finally {
      if (had) process.env.USERPROFILE = old; else delete process.env.USERPROFILE;
    }
  };
}

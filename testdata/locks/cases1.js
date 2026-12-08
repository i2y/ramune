'use strict';
// Web Locks and navigator differential cases. One case per entry; a case
// returns a value or a promise of one, which ../buffer/run.js serializes.
// clientId contains the process id and thread id, so only its shape is
// checked here and the ids in snapshots are masked.

const os = require('os');
const dc = require('diagnostics_channel');
const { Worker } = require('worker_threads');

function errInfo(e) {
  return e === null || typeof e !== 'object' ? ['thrown', typeof e] :
    [e.name, e.code === undefined ? null : e.code, e.message];
}
async function rejection(promise) {
  try {
    await promise;
    return ['resolved'];
  } catch (e) {
    return errInfo(e);
  }
}
function delay(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}
function maskClientId(id) {
  return typeof id === 'string' ? id.replace(/^node-\d+-\d+$/, 'node-PID-TID') : id;
}
function maskInfo(info) {
  return [info.name, info.mode, maskClientId(info.clientId)];
}
function maskQuery(query) {
  return {
    held: query.held.map(maskInfo),
    pending: query.pending.map(maskInfo),
  };
}
function clientIdShape(id) {
  return typeof id === 'string' && /^node-\d+-\d+$/.test(id);
}
function descriptorShape(object, key) {
  const d = Object.getOwnPropertyDescriptor(object, key);
  if (d === undefined) return undefined;
  return [
    typeof d.value,
    typeof d.get,
    typeof d.set,
    'writable' in d ? d.writable : null,
    d.enumerable,
    d.configurable,
  ];
}
function workerOnce(worker, name) {
  return new Promise((resolve) => worker.once(name, resolve));
}

module.exports = [
  // 0: navigator's own-property shape and constructor, as Node defines them.
  () => {
    let construct;
    try {
      new Navigator();
      construct = ['constructed'];
    } catch (e) {
      construct = errInfo(e);
    }
    return [
      descriptorShape(globalThis, 'navigator'),
      descriptorShape(globalThis, 'Navigator'),
      construct,
      Object.getPrototypeOf(navigator) === Navigator.prototype,
      descriptorShape(Navigator, 'prototype'),
      descriptorShape(Navigator.prototype, 'constructor'),
      Object.keys(Navigator.prototype),
    ];
  },

  // 1: navigator's values. hardwareConcurrency is compared with os's answer
  // because the number itself is machine-specific; the locale is compared
  // with the engine's because the process's locale is environment-specific;
  // the platform with the one Node's getNavigatorPlatform
  // (lib/internal/navigator.js) gives for process.platform and process.arch,
  // because it is the machine's.
  () => {
    const engineLocale = typeof Intl === 'object' && Intl !== null ?
      new Intl.DateTimeFormat().resolvedOptions().locale || 'en-US' : 'en-US';
    const platform = { darwin: 'MacIntel', win32: 'Win32' }[process.platform] ||
      (process.platform === 'linux' ? 'Linux ' + ({ ia32: 'i686', x64: 'x86_64' }[process.arch] || process.arch) : null);
    return [
      navigator.userAgent,
      navigator.platform === platform,
      navigator.hardwareConcurrency === os.availableParallelism(),
      navigator.hardwareConcurrency > 0,
      navigator.language === engineLocale,
      Array.isArray(navigator.languages),
      Object.isFrozen(navigator.languages),
      navigator.languages[0] === navigator.language,
      Object.prototype.toString.call(navigator.locks),
    ];
  },

  // 2: Ramune deliberately exposes the spec's LockManager and Lock interface
  // objects; Node does not. This case is pinned.
  () => [
    descriptorShape(globalThis, 'LockManager'),
    descriptorShape(globalThis, 'Lock'),
    typeof LockManager === 'function' && [
      LockManager.name,
      LockManager.length,
      descriptorShape(LockManager, 'prototype'),
      descriptorShape(LockManager.prototype, 'constructor'),
      descriptorShape(LockManager.prototype, Symbol.toStringTag),
    ],
    typeof Lock === 'function' && [
      Lock.name,
      Lock.length,
      descriptorShape(Lock, 'prototype'),
      descriptorShape(Lock.prototype, 'constructor'),
      descriptorShape(Lock.prototype, Symbol.toStringTag),
    ],
    navigator.locks instanceof LockManager,
  ],

  // 3: a held exclusive lock queues the next one; release order is the
  // callback promise first and the next callback after it.
  async () => {
    const out = [];
    let release;
    const first = navigator.locks.request('case3', () => {
      out.push('first callback');
      return new Promise((resolve) => { release = resolve; });
    });
    const second = navigator.locks.request('case3', () => {
      out.push('second callback');
      return 'second result';
    });
    first.then((value) => out.push('first promise ' + value));
    second.then((value) => out.push('second promise ' + value));
    const snapshot = maskQuery(await navigator.locks.query());
    release('first result');
    await Promise.all([first, second]);
    out.push(JSON.stringify(snapshot));
    return out;
  },

  // 4: shared locks coexist and an exclusive lock waits for both.
  async () => {
    const out = [];
    const releases = [];
    for (let i = 0; i < 2; i++) {
      navigator.locks.request('case4', { mode: 'shared' }, () => {
        out.push('shared ' + i);
        return new Promise((resolve) => releases.push(resolve));
      });
    }
    const exclusive = navigator.locks.request('case4', () => {
      out.push('exclusive');
      return 'done';
    });
    await delay(0);
    out.push('before release');
    releases.forEach((resolve) => resolve());
    await exclusive;
    return out;
  },

  // 5: ifAvailable, granted and missed.
  async () => {
    const out = [];
    const available = await navigator.locks.request('case5', { ifAvailable: true }, (lock) => {
      out.push(lock === null ? 'missed available' : 'granted available');
      return lock && lock.mode;
    });
    let release;
    const held = navigator.locks.request('case5', () => new Promise((resolve) => { release = resolve; }));
    const missed = await navigator.locks.request('case5', { ifAvailable: true }, (lock) => {
      out.push(lock === null ? 'missed held' : 'granted held');
      return 42;
    });
    release();
    await held;
    out.push(available, missed);
    return out;
  },

  // 6: steal wakes the stolen holder with AbortError and grants the steal.
  async () => {
    const out = [];
    let release;
    const held = navigator.locks.request('case6', () => new Promise((resolve) => { release = resolve; }));
    held.then(
      () => out.push('held resolved'),
      (error) => out.push('held ' + error.name + ': ' + error.message));
    const stolen = await navigator.locks.request('case6', { steal: true }, (lock) => {
      out.push('steal callback ' + lock.mode);
      return 'stolen result';
    });
    release('late');
    await delay(0);
    out.push(stolen, JSON.stringify(maskQuery(await navigator.locks.query())));
    return out;
  },

  // 7: signals aborted before request, with the default and custom reasons.
  async () => {
    const a = new AbortController();
    a.abort();
    const b = new AbortController();
    b.abort('custom reason');
    return [
      await rejection(navigator.locks.request('case7a', { signal: a.signal }, () => 'unreached')),
      await rejection(navigator.locks.request('case7b', { signal: b.signal }, () => 'unreached')),
    ];
  },

  // 8: a signal aborts a request while it waits.
  async () => {
    let release;
    const held = navigator.locks.request('case8', () => new Promise((resolve) => { release = resolve; }));
    const controller = new AbortController();
    let callbackRan = false;
    const waiting = navigator.locks.request('case8', { signal: controller.signal }, () => {
      callbackRan = true;
    });
    const before = maskQuery(await navigator.locks.query()).pending.length;
    controller.abort();
    const error = await rejection(waiting);
    release();
    await held;
    return [before, error, callbackRan];
  },

  // 9: argument conversion and validation errors.
  async () => [
    await rejection(navigator.locks.request()),
    await rejection(navigator.locks.request('case9')),
    await rejection(navigator.locks.request('case9', { mode: 'foo' }, () => {})),
    await rejection(navigator.locks.request('case9', { mode: null }, () => {})),
    await rejection(navigator.locks.request('case9', null)),
    await rejection(navigator.locks.request('case9', 123)),
    await rejection(navigator.locks.request('case9', 3, () => {})),
    await rejection(navigator.locks.request('case9', { signal: {} }, () => {})),
  ],

  // 10: the option combinations that are NotSupportedError.
  async () => {
    const controller = new AbortController();
    return [
      await rejection(navigator.locks.request('-case10', () => {})),
      await rejection(navigator.locks.request('case10', { steal: true, ifAvailable: true }, () => {})),
      await rejection(navigator.locks.request('case10', { steal: true, mode: 'shared' }, () => {})),
      await rejection(navigator.locks.request('case10', { steal: true, signal: controller.signal }, () => {})),
      await rejection(navigator.locks.request('case10', { ifAvailable: true, signal: controller.signal }, () => {})),
    ];
  },

  // 11: diagnostics_channel's locks events.
  async () => {
    const events = [];
    const channels = ['start', 'grant', 'miss', 'end'].map((part) => {
      const name = 'locks.request.' + part;
      const channel = dc.channel(name);
      const listener = (message) => {
        events.push([
          part,
          message.name,
          message.mode,
          message.ifAvailable === undefined ? null : message.ifAvailable,
          message.steal === undefined ? null : message.steal,
          message.error === undefined ? null : errInfo(message.error),
        ]);
      };
      channel.subscribe(listener);
      return [channel, listener];
    });
    await navigator.locks.request('case11a', (lock) => lock.mode);
    let release;
    const held = navigator.locks.request('case11b', () => new Promise((resolve) => { release = resolve; }));
    await navigator.locks.request('case11b', { ifAvailable: true }, () => 'missed');
    release();
    await held;
    channels.forEach(([channel, listener]) => channel.unsubscribe(listener));
    return events;
  },

  // 12: query snapshots have Node's dictionary shape and insertion order.
  async () => {
    let release;
    const held = navigator.locks.request('case12', () => new Promise((resolve) => { release = resolve; }));
    navigator.locks.request('case12', { mode: 'shared' }, () => {});
    const query = await navigator.locks.query();
    const result = [
      Object.getPrototypeOf(query) === Object.prototype,
      Object.keys(query),
      query.held.map((info) => [Object.getPrototypeOf(info) === Object.prototype, Object.keys(info)]),
      maskQuery(query),
      query.held.every((info) => clientIdShape(info.clientId)),
    ];
    release();
    await held;
    return result;
  },

  // 13: a Lock's interface shape and attributes. Its prototype is the
  // brand Node exposes even where the Lock interface object is not global.
  () => navigator.locks.request('case13', (lock) => {
    const proto = Object.getPrototypeOf(lock);
    return [
      Object.prototype.toString.call(lock),
      proto.constructor.name,
      lock.name,
      lock.mode,
      Object.keys(lock),
      Object.getOwnPropertyDescriptor(proto, 'name').enumerable,
      Object.getOwnPropertyDescriptor(proto, 'mode').enumerable,
    ];
  }),

  // 14: a synchronous abort wins even when the request is grantable.
  async () => {
    const controller = new AbortController();
    let ran = false;
    const promise = navigator.locks.request('case14', { signal: controller.signal }, () => { ran = true; });
    controller.abort();
    const error = await rejection(promise);
    const second = await navigator.locks.request('case14', () => 'second');
    return [error, ran, second];
  },

  // 15: exclusive and shared queue order, including shared requests behind
  // an exclusive one.
  async () => {
    const out = [];
    let releaseFirst;
    navigator.locks.request('case15', () => {
      out.push('first');
      return new Promise((resolve) => { releaseFirst = resolve; });
    });
    navigator.locks.request('case15', () => { out.push('exclusive'); return 'x'; });
    navigator.locks.request('case15', { mode: 'shared' }, () => { out.push('shared1'); return 's1'; });
    navigator.locks.request('case15', { mode: 'shared' }, () => { out.push('shared2'); return 's2'; });
    await delay(0);
    releaseFirst();
    await delay(20);
    return out;
  },

  // 16: callback errors reject the returned promise unchanged, thenables
  // included.
  async () => {
    const plain = { marker: 'plain' };
    const thenable = { then: () => ['then called'] };
    return [
      await rejection(navigator.locks.request('case16a', () => { throw plain; })),
      await rejection(navigator.locks.request('case16b', async () => { throw thenable; })),
    ];
  },

  // 17: query() from a worker sees its own locks, with the worker's
  // clientId, and worker_threads.locks is navigator.locks there.
  async () => {
    const source = `
      const { parentPort } = require('worker_threads');
      navigator.locks.request('case17', async (lock) => {
        const query = await navigator.locks.query();
        parentPort.postMessage([
          query.held.map((info) => [info.name, info.mode, info.clientId]),
          require('worker_threads').locks === navigator.locks,
          lock.name,
        ]);
      });
      parentPort.on('message', () => parentPort.close());
    `;
    const worker = new Worker(source, { eval: true });
    const message = await workerOnce(worker, 'message');
    worker.postMessage('close');
    const code = await workerOnce(worker, 'exit');
    return [
      message[0].map((info) => [info[0], info[1], maskClientId(info[2])]),
      message[0].every((info) => clientIdShape(info[2])),
      message[1],
      message[2],
      code,
    ];
  },

  // 18: a worker's held lock blocks the main thread, and the worker's exit
  // releases it. Node releases the state but never wakes the main thread's
  // queue; Ramune deliberately wakes it, so this case is pinned.
  async () => {
    const source = `
      const { parentPort } = require('worker_threads');
      navigator.locks.request('case18', () => new Promise(() => {}));
      parentPort.postMessage('held');
      parentPort.on('message', () => parentPort.close());
    `;
    const worker = new Worker(source, { eval: true });
    await workerOnce(worker, 'message');
    let ran = false;
    const main = navigator.locks.request('case18', () => {
      ran = true;
      return 'main granted';
    });
    await delay(20);
    const before = ran;
    worker.postMessage('close');
    const code = await workerOnce(worker, 'exit');
    await delay(100);
    let settled = false;
    main.then(() => { settled = true; }, () => { settled = true; });
    await delay(0);
    return [before, ran, settled, code];
  },

  // 19: two independent names do not block one another, and an embedded NUL
  // is part of a name.
  async () => {
    const out = [];
    let release;
    navigator.locks.request('case19\u0000a', () => new Promise((resolve) => { release = resolve; }));
    await navigator.locks.request('case19b', () => {
      out.push('other');
    });
    await navigator.locks.request('case19\u0000a', { ifAvailable: true }, (lock) => {
      out.push(lock === null ? 'nul miss' : 'nul grant');
    });
    release();
    await delay(0);
    return out;
  },

  // 20: a callback that throws releases its lock, as the Web Locks standard's
  // request steps do (the callback's result is then a rejected promise, after
  // which the lock is released). Node's binding rejects the request but keeps
  // the lock held, so a later request of the name never gets it: this case is
  // pinned.
  async () => {
    const thrown = await rejection(navigator.locks.request('case20', () => {
      throw new RangeError('case20');
    }));
    const after = await navigator.locks.request('case20', { ifAvailable: true },
      (lock) => (lock === null ? 'still held' : 'released'));
    const snapshot = await navigator.locks.query();
    return [thrown, after, snapshot.held.filter((lock) => lock.name === 'case20').length];
  },
];

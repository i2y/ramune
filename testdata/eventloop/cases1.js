'use strict';
// Event loop order differential cases: the phases of libuv's loop, which
// Node.js runs on (timers, poll, check, close), the order of the poll
// phase's sources, and the close callbacks. One case per entry; a case
// returns a promise of its log, which ../buffer/run.js serializes. Each
// case first moves to a known phase: an fs callback runs in the poll
// phase, an immediate in the check phase, a timer in the timers phase. A
// busy wait makes a timer due, or lets the thread pool finish a request,
// before the loop goes on.
const fs = require('fs');
const net = require('net');
const { MessageChannel } = require('worker_threads');

function busy(ms) {
  const until = Date.now() + ms;
  while (Date.now() < until);
}
// scenario(n, setup) resolves with the log once it has n entries.
function scenario(n, setup) {
  return new Promise((resolve) => {
    const log = [];
    let done = false;
    const push = (x) => {
      log.push(x);
      if (!done && log.length === n) {
        done = true;
        resolve(log);
      }
    };
    setup(push);
  });
}
const inPoll = (fn) => fs.stat(__filename, () => fn());
const inCheck = (fn) => setImmediate(fn);
const inTimers = (fn) => setTimeout(fn, 1);
// The thread pool finishes a request in this long.
const IO_WAIT = 50;

module.exports = [
  // 0: in the poll phase, an immediate runs before a timer, due or not.
  () => scenario(2, (p) => inPoll(() => {
    setTimeout(() => p('timeout'), 0);
    setImmediate(() => p('immediate'));
    busy(5);
  })),

  // 1: in the check phase, a timer due runs before the next immediate.
  () => scenario(2, (p) => inCheck(() => {
    setTimeout(() => p('timeout'), 0);
    setImmediate(() => p('immediate'));
    busy(5);
  })),

  // 2: a timer set in the timers phase waits for the next one.
  () => scenario(2, (p) => inTimers(() => {
    setTimeout(() => p('timeout'), 0);
    setImmediate(() => p('immediate'));
    busy(5);
  })),

  // 3: a request done by the poll phase runs before the immediates.
  () => scenario(2, (p) => inTimers(() => {
    fs.stat(__filename, () => p('stat'));
    setImmediate(() => p('immediate'));
    busy(IO_WAIT);
  })),

  // 4: from the check phase: timers, then the poll phase, then the check.
  () => scenario(3, (p) => inCheck(() => {
    fs.stat(__filename, () => p('stat'));
    setTimeout(() => p('timeout'), 0);
    setImmediate(() => p('immediate'));
    busy(IO_WAIT);
  })),

  // 5: a request made in the poll phase completes in a later one.
  () => scenario(3, (p) => inPoll(() => {
    fs.stat(__filename, () => p('stat2'));
    setImmediate(() => p('immediate'));
    setTimeout(() => p('timeout'), 0);
    busy(IO_WAIT);
  })),

  // 6: immediates queued by an immediate run in the next iteration, after
  // its timers and its poll phase.
  () => scenario(5, (p) => inPoll(() => {
    setImmediate(() => {
      p('i1');
      setImmediate(() => p('i3'));
      setTimeout(() => p('t'), 0);
      busy(3);
    });
    setImmediate(() => p('i2'));
    fs.stat(__filename, () => p('stat'));
    busy(IO_WAIT);
  })),

  // 7: an interval and the immediates its callback sets.
  () => scenario(4, (p) => inPoll(() => {
    let n = 0;
    const interval = setInterval(() => {
      p('interval' + n);
      if (++n === 2) clearInterval(interval);
      setImmediate(() => p('immediate' + n));
    }, 1);
    busy(3);
  })),

  // 8: timers due together run earliest first, those set for the same time
  // in the order they were set.
  () => scenario(4, (p) => inCheck(() => {
    setTimeout(() => p('t5'), 5);
    setTimeout(() => p('t1'), 1);
    setTimeout(() => p('t1b'), 1);
    setTimeout(() => p('t0'), 0);
    busy(10);
  })),

  // 9: a message posted in the timers phase comes in the poll phase.
  () => scenario(2, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', () => { p('message'); port2.close(); });
    inTimers(() => {
      port1.postMessage(1);
      setImmediate(() => p('immediate'));
    });
  }),

  // 10: a message posted in the poll phase, to a port made after the thread
  // pool's handle, comes in the same pass.
  () => scenario(2, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', () => { p('message'); port2.close(); });
    inPoll(() => {
      port1.postMessage(1);
      setImmediate(() => p('immediate'));
    });
  }),

  // 11: a message posted in the check phase comes after the timers due.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', () => { p('message'); port2.close(); });
    inCheck(() => {
      port1.postMessage(1);
      setTimeout(() => p('timeout'), 0);
      setImmediate(() => p('immediate'));
      busy(5);
    });
  }),

  // 12: a port made later than the one whose message posts to it gets the
  // message in the same pass.
  () => scenario(3, (p) => {
    const a = new MessageChannel();
    const b = new MessageChannel();
    a.port2.on('message', () => {
      p('a');
      b.port1.postMessage(1);
      setImmediate(() => p('immediate'));
      a.port2.close();
    });
    b.port2.on('message', () => { p('b'); b.port2.close(); });
    inTimers(() => a.port1.postMessage(1));
  }),

  // 13: a port made earlier gets it in the next pass.
  () => scenario(3, (p) => {
    const b = new MessageChannel();
    const a = new MessageChannel();
    a.port2.on('message', () => {
      p('a');
      b.port1.postMessage(1);
      setImmediate(() => p('immediate'));
      a.port2.close();
    });
    b.port2.on('message', () => { p('b'); b.port2.close(); });
    inTimers(() => a.port1.postMessage(1));
  }),

  // 14: a port gets the messages posted to it while it delivers.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', (m) => {
      p('message' + m);
      if (m === 1) {
        port1.postMessage(2);
        setImmediate(() => p('immediate'));
      } else {
        port2.close();
      }
    });
    inTimers(() => port1.postMessage(1));
  }),

  // 15: a port closed fires close in the close phase, its entangled port in
  // the close phase of the next iteration.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port1.on('close', () => p('close1'));
    port2.on('close', () => p('close2'));
    inTimers(() => {
      port1.close();
      setImmediate(() => p('immediate'));
    });
  }),

  // 16: the same, closed in the poll phase.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port1.on('close', () => p('close1'));
    port2.on('close', () => p('close2'));
    inPoll(() => {
      port1.close();
      setImmediate(() => p('immediate'));
    });
  }),

  // 17: closed in the check phase: the close phase comes before the timers.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port1.on('close', () => p('close1'));
    port2.on('close', () => p('close2'));
    inCheck(() => {
      port1.close();
      setTimeout(() => p('timeout'), 0);
      busy(5);
    });
  }),

  // 18: the messages queued for a port come before its close.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', () => p('message'));
    port2.on('close', () => p('close2'));
    port1.on('close', () => p('close1'));
    inTimers(() => {
      port1.postMessage(1);
      port1.close();
    });
  }),

  // 19: the close phase runs the handles closed last first; the ports
  // entangled with them close in the order they were made.
  () => scenario(7, (p) => {
    const channels = [['a', new MessageChannel()], ['b', new MessageChannel()], ['c', new MessageChannel()]];
    for (const [name, channel] of channels) {
      channel.port1.on('close', () => p(name + '1'));
      channel.port2.on('close', () => p(name + '2'));
    }
    inTimers(() => {
      channels[0][1].port1.close();
      channels[1][1].port2.close();
      channels[2][1].port1.close();
      setImmediate(() => p('immediate'));
    });
  }),

  // 20: both ports closed at once each fire close once.
  () => scenario(3, (p) => {
    const { port1, port2 } = new MessageChannel();
    port1.on('close', () => p('close1'));
    port2.on('close', () => p('close2'));
    inTimers(() => {
      port1.close();
      port2.close();
      setImmediate(() => p('immediate'));
    });
  }).then((log) => new Promise((resolve) => setTimeout(() => resolve(log), 20))),

  // 21: a server's close callback, which Node.js calls in a tick.
  () => scenario(2, (p) => {
    const server = net.createServer();
    server.listen(0, '127.0.0.1', () => inTimers(() => {
      server.close(() => p('close'));
      setImmediate(() => p('immediate'));
    }));
  }),

  // 22: the ticks a callback queued run before its microtasks.
  () => scenario(4, (p) => inTimers(() => {
    Promise.resolve().then(() => p('promise'));
    queueMicrotask(() => p('microtask'));
    process.nextTick(() => p('tick'));
    setImmediate(() => p('immediate'));
  })),

  // 23: the ticks a microtask queued run once all the microtasks have.
  () => scenario(4, (p) => inTimers(() => {
    Promise.resolve().then(() => {
      process.nextTick(() => p('tick'));
      Promise.resolve().then(() => p('promise2'));
      p('promise1');
    });
    setImmediate(() => p('immediate'));
  })),

  // 24: ticks and microtasks run between two immediates.
  () => scenario(4, (p) => inCheck(() => {
    setImmediate(() => {
      Promise.resolve().then(() => p('promise'));
      process.nextTick(() => p('tick'));
      p('i1');
    });
    setImmediate(() => p('i2'));
  })),

  // 25: and between two timers.
  () => scenario(4, (p) => inCheck(() => {
    setTimeout(() => {
      Promise.resolve().then(() => p('promise'));
      process.nextTick(() => p('tick'));
      p('t1');
    }, 1);
    setTimeout(() => p('t2'), 1);
    busy(5);
  })),

  // 26: a tick a tick queued runs before the microtasks.
  () => scenario(4, (p) => inTimers(() => {
    process.nextTick(() => {
      p('tick1');
      process.nextTick(() => p('tick3'));
      Promise.resolve().then(() => p('promise'));
    });
    process.nextTick(() => p('tick2'));
  })),

  // 27: a tick's this and arguments.
  () => scenario(5, (p) => inTimers(() => {
    process.nextTick(function (a, b) { p([typeof this, a, b, arguments.length]); }, 1, 2);
    process.nextTick(function () { p([typeof this, arguments.length]); });
    process.nextTick((...args) => p(['arrow', args.length]), undefined);
    queueMicrotask(() => p('microtask'));
    process.nextTick(() => {
      Promise.resolve().then(() => p('promise from a tick'));
    });
  })),

  // 28: in the poll phase, a message's ticks run before its microtasks.
  () => scenario(5, (p) => {
    const { port1, port2 } = new MessageChannel();
    port2.on('message', (m) => {
      Promise.resolve().then(() => p('promise' + m));
      process.nextTick(() => p('tick' + m));
      if (m === 2) port2.close();
    });
    inPoll(() => {
      port1.postMessage(1);
      port1.postMessage(2);
      setImmediate(() => p('immediate'));
    });
  }),

  // 29: and an fs callback's.
  () => scenario(3, (p) => inPoll(() => {
    Promise.resolve().then(() => p('promise'));
    process.nextTick(() => p('tick'));
    setImmediate(() => p('immediate'));
  })),
];

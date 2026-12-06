'use strict';
// A worker for cases1.js: echoes each message with its type, and stops when
// told to.
const { parentPort, workerData, threadId, isMainThread } = require('worker_threads');
parentPort.postMessage({ ready: true, workerData, isMainThread, hasThreadId: threadId > 0, argv: process.argv.slice(2) });
parentPort.on('message', (m) => {
  if (m === 'stop') {
    parentPort.close();
    return;
  }
  parentPort.postMessage({ echo: m, type: Object.prototype.toString.call(m) });
});

'use strict';
// A file worker is the main module of its thread; its event loop ends with
// beforeExit and exit, as a process's does.
const { parentPort } = require('worker_threads');
parentPort.postMessage([require.main === module, module.id, process.mainModule === module, this === module.exports, module.loaded, typeof module.paths]);
let n = 0;
process.on('beforeExit', (code) => {
  parentPort.postMessage(['beforeExit', code, n]);
  if (n++ === 0) setTimeout(() => {}, 1);
});
process.on('exit', (code) => parentPort.postMessage(['exit', code]));
process.exitCode = 3;

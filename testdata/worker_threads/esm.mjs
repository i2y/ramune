// A worker for cases1.js that is an ES module.
import { parentPort, workerData } from 'node:worker_threads';
const value = await Promise.resolve(workerData * 2);
parentPort.postMessage({ esm: true, value });

// A worker for cases1.js written in TypeScript.
import { parentPort } from 'node:worker_threads';
const greet = (name: string): string => `hello ${name}`;
parentPort!.postMessage(greet('ts'));

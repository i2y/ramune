// A module with top-level await.
import log from './log.cjs';
log.push('tla start');
await Promise.resolve();
log.push('tla end');
export const value = 42;

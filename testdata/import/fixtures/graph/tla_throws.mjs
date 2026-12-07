// A module with top-level await that fails.
import log from './log.cjs';
log.push('tla_throws');
await Promise.resolve();
throw new RangeError('tla failed');

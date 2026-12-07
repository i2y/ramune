// A module with top-level await that require reaches through required.mjs.
import log from './log.cjs';
log.push('required_tla');
await Promise.resolve();

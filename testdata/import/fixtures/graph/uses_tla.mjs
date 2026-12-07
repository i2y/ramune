// A module whose first request has top-level await, the second not: the second evaluates
// while the first waits, and this one after both.
import { value } from './tla.mjs';
import { value as other } from './sync.mjs';
import log from './log.cjs';
log.push('uses_tla');
export const sum = value + 1;
export { other };

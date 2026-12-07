// A cycle of two modules: b evaluates first, before a has evaluated.
import log from './log.cjs';
import { b } from './cycle_b.mjs';
log.push('cycle_a sees ' + b);
export const a = 'a';

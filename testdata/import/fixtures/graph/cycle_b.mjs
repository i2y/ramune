import log from './log.cjs';
import * as ns from './cycle_a.mjs';
log.push('cycle_b');
export const b = 'b';
export function readA() { return ns.a; }

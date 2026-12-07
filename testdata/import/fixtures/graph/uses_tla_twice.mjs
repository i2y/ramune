// A module that requests a module that waits for the module with top-level await.
import log from './log.cjs';
import { sum } from './uses_tla.mjs';
log.push('uses_tla_twice');
export { sum };

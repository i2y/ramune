// A module without top-level await.
import log from './log.cjs';
log.push('sync');
export const value = 'sync';

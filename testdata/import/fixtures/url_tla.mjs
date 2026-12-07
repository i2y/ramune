// An ES module with top-level await that counts its evaluations (cases1.js).
export const count = await Promise.resolve().then(() => (globalThis.__urlAwaitCount = (globalThis.__urlAwaitCount || 0) + 1));
export const url = import.meta.url.slice(import.meta.url.lastIndexOf('/') + 1);

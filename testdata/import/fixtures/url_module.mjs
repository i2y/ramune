// An ES module that counts its evaluations, for the cases of modules per URL (cases1.js).
globalThis.__urlModuleCount = (globalThis.__urlModuleCount || 0) + 1;
export const count = globalThis.__urlModuleCount;
export const url = import.meta.url.slice(import.meta.url.lastIndexOf('/') + 1);
export const filenameHasSuffix = !import.meta.filename.endsWith('url_module.mjs');

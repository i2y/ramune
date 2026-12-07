// A CommonJS module that counts its evaluations, for the cases of modules per URL (cases1.js).
globalThis.__urlCommonJSCount = (globalThis.__urlCommonJSCount || 0) + 1;
module.exports = { count: globalThis.__urlCommonJSCount };

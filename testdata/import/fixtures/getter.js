const impl = { ok: 'ok', get bad() { throw new Error('getter'); } };
Object.defineProperty(exports, 'ok', { enumerable: true, get: function () { return impl.ok; } });
Object.defineProperty(exports, 'bad', { enumerable: true, get: function () { return impl.bad; } });

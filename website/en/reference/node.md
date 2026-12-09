# Node.js compatibility

Ramune runs a large part of the Node.js core module surface, so JavaScript written for Node.js can often run without being rewritten. Here, "compatible" means that the named module has the same API shape and, where the notes say so, the same behavior as Node.js. It does not mean complete parity: read the coverage note for each module, and do not expect native addons to load.

## What compatibility means

The compatibility layer has two kinds of implementation. Where possible, Ramune runs Node.js's own `lib/*.js` files over Go ports of the lower-level pieces those files expect, such as Node's internal bindings and libuv. Elsewhere, Ramune implements the same API and checks behavior against Node.js with differential corpora.

This is why the notes matter. "95%" is not a promise that every edge case is present, and a module marked "basic" intentionally exposes only the small surface named in the table. N-API and `.node` binary addons are outside this compatibility layer; see [Requirements and limitations](limitations.md).

## Module coverage

| Module | Coverage | Notes |
|--------|----------|-------|
| `path` | 100% | Node's own `lib/path.js`: `posix`, `win32`, `matchesGlob`. |
| `zlib` | 90% | Node's own `lib/zlib.js` over a Go translation of zlib 1.4; Brotli without custom dictionaries; no zstd, no ZIP API. |
| `fs` | 95% | Node's own `lib/fs.js` and `fs/promises` over a Go translation of libuv's file system on macOS and Linux; `fs.watch` over kqueue or inotify; `openAsBlob` reads the file at once; Windows has a smaller implementation. |
| `os` | 95% | Node's own `lib/os.js` over translations of libuv 1.52.1: memory, CPUs, interfaces, load average, user database, priorities and parallelism on macOS and Linux; on Windows, `userInfo()`, `networkInterfaces()` and priorities as Node's; `os.constants` as Node's. |
| `child_process` | 90% | `exec`, `execFile`, `spawnSync`, `execSync` and `execFileSync` are Node's; `options.stdio` is Node's: pipe, ignore, inherit, descriptor numbers and streams with a descriptor, but no `'ipc'` (no fork), and `spawn` has no pipe past the first three; the environment, `options.env` or `process.env`, and the lookup of a command in its `PATH` are Node's; `kill` sends a signal, and `exit` and `close` report the one that ended the process. |
| `events` | 95% | Node's own `lib/events.js`. |
| `crypto` | 90% | Node's own `lib/crypto.js` and `internal/crypto` over Go: hashes, HMAC, randomness, KDFs, symmetric ciphers and AEAD, `KeyObject`s, key generation, signatures, RSA encryption, Diffie-Hellman and ECDH, and KEM encapsulation (`crypto.encapsulate`, `crypto.decapsulate`), with asynchronous jobs on a libuv-style thread pool; `crypto.subtle` is Ramune's own WebCrypto, which also makes the keys of `keyObject.toCryptoKey()` (none of ML-KEM-512, which it does not have). No X.509 certificates or `parsePKCS12`, and none of the algorithms Go does not implement: Ed448, X448, ML-KEM-512, SLH-DSA, secp256k1, brainpool curves. |
| `url` | 95% | Node's own `lib/url.js` over Ramune's WHATWG URL. |
| `stream` | 95% | Node's own `lib/stream.js` and internal streams. |
| `Buffer` | 99% | Node's own `lib/buffer.js` and `string_decoder`. |
| `http` / `https` | `http` 95%, `https` 80% | `http` is Node's own `lib/http.js`, `_http_*` and `internal/http` over a port of `node_http_parser.cc` and a Go translation of llhttp 9.4.4, on Node's net, macOS and Linux: `Server`, `ServerResponse` and `ClientRequest`, keep-alive agents, pipelining, upgrade and CONNECT, 1xx responses, trailers, header and request timeouts; Windows keeps the earlier implementation. `https` covers `request`, `get` and `createServer` over Go's `net/http`. |
| `assert` | 95% | Node's own `lib/assert.js` and `assert/strict`; the message of a failed `assert.ok` shows the source of the call in the modules the loader compiles, after the CommonJS compile for ES modules and TypeScript; not in eval code. |
| `http2` | 75% | `connect`, `createServer`, trailers, multiplexing. |
| `dns` | 95% | Node's own `lib/dns.js` and `dns/promises` over ports of `cares_wrap` and c-ares 1.34.9's query engine: `lookup` and `lookupService` through the system's `getaddrinfo`/`getnameinfo`, `Resolver`, `setServers`/`getServers`, every resolve type with TTLs, TCP fallback, cancellation. |
| `net` / `tls` | `net` 90%, `tls` 70% | `net` is Node's own `lib/net.js` over ports of `stream_wrap`, `tcp_wrap` and `pipe_wrap` and a Go translation of libuv 1.52.1's Unix streams, macOS and Linux: backpressure, half-open sockets, unix domain sockets, `onread` user buffers, `autoSelectFamily`, `BlockList` and `SocketAddress`; no IPC pipes; Windows keeps the earlier implementation. `tls` covers `connect` and `createServer`. |
| `readline` | 95% | Node's own `lib/readline.js` and `readline/promises`. |
| `worker_threads` | 90% | Node's `Worker` and `MessagePort` API, `env` option and `SHARE_ENV`, structured clone, `SharedArrayBuffer`, `Atomics.waitAsync`, `worker_threads.locks`; `terminate()` stops busy workers; no resource limits. |
| `querystring` | 100% | Node's own `lib/querystring.js`. |
| `vm` | 70% | |
| `perf_hooks` | basic | |
| `timers` | 95% | `Timeout` and `Immediate` objects: `ref`/`unref`, `hasRef`, `refresh`, `close`, `Symbol.dispose`; the event loop runs in libuv's phases, as Node's: timers, I/O, immediates, close callbacks. |
| `timers/promises` | 95% | `setTimeout`, `setImmediate`, `setInterval` async iterator, scheduler, `AbortSignal`. |
| `util` | 95% | Node's own `lib/util.js`: `inspect`, `isDeepStrictEqual`, `parseArgs`, `MIMEType`, `parseEnv`, `styleText`, `diff`, `debounce`, `throttle`, `getCallSites`; no `setTraceSigInt`. |
| `process` | 92% | Node's per-thread process methods: `hrtime`, `cpuUsage`, `threadCpuUsage`, `resourceUsage`, `memoryUsage` over the engines' heap statistics (JavaScriptCore counts its heap's objects for them: about 20 ms per million objects, while `memoryUsage.rss()` stays cheap), `execve`, `loadEnvFile`, abort by `SIGABRT`, `debugProcess`, `ppid`, `title`, credentials and worker-only unavailable operations; stdin as Node makes it, signal events and `process.kill`, exit events, `env`, `cwd`, `chdir` and `umask` as Node's, monotonic `hrtime`; no report, inspector or addons. |
| `dgram` | 70% | UDP. |
| `async_hooks` | basic | `AsyncLocalStorage`. |
| `tty` | 85% | `isatty`; `ReadStream` with `setRawMode`, in libuv's raw and io modes, restored when the stream closes or the program ends; `WriteStream` with Node's `getColorDepth()` and `hasColors()`. |
| `module` | | Node's `Module` class and CommonJS loader: `require` and `import()` load through `Module._load`, `_resolveFilename`, `_extensions`, `wrap` and `_compile`, which scripts can replace (as pirates, module-alias and require-in-the-middle do); `builtinModules`, `createRequire`, `findPackageJSON`, `require.main`; resolution as Node's loaders do it (exports, imports, conditions, patterns, symbolic links); ESM-to-CJS for `require`; `import()` names a CommonJS module's exports as Node's lexer (merve, translated to Go) finds them; no `registerHooks` or source map API. |
| `diagnostics_channel` | 95% | Node's own `lib/diagnostics_channel.js`; no native channels. |
| `punycode` | 100% | Node's own `lib/punycode.js`. |
| `console` | 95% | Node's own `Console` class; the global console formats as the Console Standard says, and writes through `process.stdout`, publishes to diagnostics channels and decides on colors as Node's; `console.table` of a Map or Set iterator does not list its entries. |

## Use stream classes

Stream classes (`Readable`, `Writable`, `Duplex`, `Transform`, `PassThrough`) are ES6 classes that support `class extends`:

```js
const { Transform } = require('stream');

class Upper extends Transform {
  _transform(chunk, encoding, cb) {
    this.push(String(chunk).toUpperCase());
    cb();
  }
}
```

Key features: `Symbol.asyncIterator` (`for await...of`), backpressure-aware `pipe()`, `cork()`/`uncork()`, `unshift()`, `unpipe()`, `objectMode`, `readableFlowing`/`readableEnded`/`writableEnded`/`writableFinished` properties, `stream.pipeline()`, `stream.finished()`.

`http.IncomingMessage` extends `Readable`, so request bodies support `pipe()`, `read()`, and `for await...of`.

## Use HTTP/2

```js
const http2 = require('http2');

// Client
const session = http2.connect('http://localhost:8080');
session.on('connect', () => {
  const req = session.request({ ':method': 'POST', ':path': '/api' });
  req.on('response', (headers) => { /* ... */ });
  req.on('data', (chunk) => { /* ... */ });
  req.on('trailers', (trailers) => { /* grpc-status, grpc-message */ });
  req.end(body);
});

// Server (cleartext h2c)
const server = http2.createServer((stream, headers) => {
  stream.respond({ ':status': 200, 'content-type': 'text/plain' });
  stream.end('hello');
});
server.listen(3000);
```

HTTP/2 support covers `http2.connect()`, `createServer()`, `createSecureServer()`, stream multiplexing, trailers (for gRPC), and `http2.constants`.

## Load files with `require()` and ESM support

`require()` loads files from the filesystem with automatic ESM-to-CJS conversion:

```js
const { hello } = require('./lib.mjs');     // ESM -> CJS transform
const data = require('./config.json');      // JSON parsing
const utils = require('./utils.ts');        // TypeScript stripping
const pkg = require('some-package');        // node_modules resolution
```

ESM detection uses the `.mjs` extension, `package.json` `"type": "module"`, `import`/`export` keywords, or `import.meta`; `.cjs` and `.cts` files are CommonJS. TypeScript ESM files (`.ts` with `import`/`export`) are processed in a single tsgo emit pass that strips types and converts ESM to CommonJS in one shot. Modules are cached by resolved absolute path, except that, as in Node, an ES module imported by a URL with a query or a fragment (``import(`./mod.mjs?t=${Date.now()}`)``) is a module of its own. Each CommonJS module has its own `require`, which resolves relative paths from the module's directory.

As in Node.js, an ES module has no `require`, `module`, `exports`, `__filename` or `__dirname`: `typeof require` is `"undefined"`, and calling `require()` throws a `ReferenceError`. A module may declare variables of these names itself. Use `import.meta.filename` and `import.meta.dirname`, or `module.createRequire(import.meta.url)` for a `require`.

Modules resolve as in Node.js: `require` and `require.resolve` follow Node's CommonJS loader (`"main"`, `"exports"` and `"imports"` with their conditions and patterns, self-references, symbolic links resolved to real paths, `NODE_PATH` and the global folders, `require.resolve`'s `paths` option), and `import()` runs Node's own ESM resolver. Ramune cannot load addons: as with Node's `--no-addons`, the `node-addons` condition is off and a `.node` file fails with `ERR_DLOPEN_DISABLED`. Where Node's ESM resolution finds no file, `import()` and static imports also try what `require` tries: extensions and directory indexes.

`import()` works in CommonJS modules and scripts too. The namespace of a CommonJS module has the named exports Node gives it: the names Node's lexer finds in the module's source (`exports.x = ...`, `Object.defineProperty(exports, ...)`, `module.exports = { ... }`, and the re-exports TypeScript, Babel and esbuild emit), with Ramune running a Go translation of the same lexer.

An ES module's `import.meta` is the object Node gives it: `url`, `filename`, `dirname`, `main` (true for the program's entry) and `resolve()`. `import()` and static imports also load the modules of `data:` URLs (JavaScript and JSON), as Node's loader does.

The program's ES module entry and the ES modules that `import()` and `require` load link as Node links them: the modules they import, at any depth, are resolved, their import attributes checked (a JSON module needs `with { type: 'json' }`) and their sources parsed before any of them runs. Then each module runs after the modules it imports, in order, and a module with top-level await holds up only the modules that import it. `require` does not take an ES module with top-level await anywhere in its graph (`ERR_REQUIRE_ASYNC_MODULE`).

## Next steps

- [Web platform APIs](web.md) for `fetch`, streams, workers and the other shared web APIs.
- [Ramune and Bun APIs](bun.md) for `Ramune.*`, the `Bun.*` alias and `bun:sqlite`.
- [Requirements and limitations](limitations.md) for unsupported addons, platform limits and backend differences.
- [CLI commands](cli.md) for running programs that use these modules.

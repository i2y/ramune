# Web platform APIs

Ramune implements the WinterTC Minimum Common Web API (ECMA-429), the shared API surface used across non-browser JavaScript runtimes. You can use `fetch`, streams, encoding, events, timers, cryptography, workers-oriented message APIs and more with the same surface on both Ramune backends.

```js
const response = await fetch("https://example.com/");
console.log(response.status);
console.log(await response.text());
```

## API coverage

Ramune implements the [WinterTC Minimum Common Web API](https://min-common-api.proposal.wintertc.org/) (ECMA-429), the standard API surface shared across non-browser JS runtimes (Deno, Cloudflare Workers, Bun, Node.js). The implementation is Go-side, so the Web API surface is consistent across both backends (JSC and Ekuma), and the APIs below behave identically on both. `WebAssembly` is JavaScriptCore's own on JSC and runs on wazero's interpreter on Ekuma.

| API | Status |
|-----|--------|
| `fetch` / `Headers` / `Request` / `Response` | Supported (Go net/http backend; a response body is a byte stream the network fills as the script reads it; removes gzip, deflate and brotli content codings, not zstd; refuses the Fetch Standard's bad ports, as `WebSocket` does; network errors are Node's `TypeError('fetch failed')` with undici's causes, a request follows at most 20 redirects, and undici's timeouts apply: 10 s to connect, 300 s for the response's head and between body data) |
| `ReadableStream` / `WritableStream` / `TransformStream` | Supported (pipeTo, pipeThrough, tee, BYOB, async iterator) |
| `ReadableStreamBYOBReader` / `ReadableByteStreamController` | Supported |
| `CompressionStream` / `DecompressionStream` | Supported (gzip, deflate, deflate-raw, brotli) |
| `TextEncoder` / `TextDecoder` | Supported (UTF-8 encoding; decoding in every Encoding Standard encoding) |
| `TextEncoderStream` / `TextDecoderStream` | Supported |
| `crypto.subtle` | Supported (digest, sign/verify, encrypt/decrypt, importKey/exportKey, deriveBits/deriveKey, wrapKey/unwrapKey), with the [Modern Algorithms](https://wicg.github.io/webcrypto-modern-algos/) draft's encapsulate/decapsulate, getPublicKey and algorithms: ML-KEM-512, ML-KEM-768 and ML-KEM-1024, ML-DSA, the hybrid KEMs, AES-OCB, ChaCha20-Poly1305, SHA-3, cSHAKE, TurboSHAKE, KangarooTwelve, KMAC and Argon2. Not Ed448 or X448, which Go does not implement, nor `SubtleCrypto.supports()` |
| `crypto.getRandomValues` / `randomUUID` | Supported |
| `Blob` / `File` / `FormData` | Supported (stream, textStream, bytes, slice, MIME normalization) |
| `URL.createObjectURL` / `revokeObjectURL` | Supported (`blob:` URLs, fetched with `Range` support) |
| `FileReader` / `ProgressEvent` | Supported |
| `AbortController` / `AbortSignal` | Supported (timeout, abort, any) |
| `EventTarget` / `Event` / `CustomEvent` | Supported (addEventListener, once, signal, handleEvent) |
| `ErrorEvent` / `PromiseRejectionEvent` / `MessageEvent` | Supported |
| `MessageChannel` / `MessagePort` | Supported |
| `BroadcastChannel` | Supported (between the channels of one runtime) |
| `DOMException` | Supported (all legacy error codes) |
| `URL` / `URLSearchParams` / `URLPattern` | Supported |
| `location` / `WorkerLocation` | Supported with `WithLocation(url)` or `--location <url>`, which give the runtime a URL and an origin (see below) |
| `WebSocket` / `CloseEvent` | Supported (WHATWG client; server-side via Ramune.serve) |
| `connect` (WinterTC Sockets API) | Supported with Node.js compatibility, from `ramune:sockets` or `cloudflare:sockets` (the same module) through `require`, `import()` and static imports: TCP as byte streams; `secureTransport` `"off"`, `"on"` or `"starttls"` with `startTls()`, which upgrades the connection to TLS; `sni`, `alpn` and `allowHalfOpen`; `opened` resolves with the actual remote and local addresses and the negotiated ALPN protocol |
| `Performance` / `performance.now` | Supported (mark, measure, getEntries, PerformanceObserver, timeOrigin, resource timing of `fetch()` with Server-Timing) |
| `SharedArrayBuffer` / `Atomics` | Supported (shared with worker threads; `Atomics.wait`, `notify` and `waitAsync`; growable only on Ekuma) |
| `structuredClone` | Supported (HTML structured serialization; transfers ArrayBuffers and MessagePorts) |
| `atob` / `btoa` | Supported |
| `setTimeout` / `setInterval` / `queueMicrotask` | Supported |
| `navigator` | Supported (`userAgent`; with Node.js compatibility, Node's `Navigator`: `hardwareConcurrency`, `language`, `languages`, `platform`, `locks`) |
| `navigator.locks` / `LockManager` / `Lock` | Supported with Node.js compatibility (Node's Web Locks implementation; shared with the worker threads of one Runtime tree, isolated between independent Runtimes) |
| `reportError` / `onerror` / `onunhandledrejection` | Supported |
| `CountQueuingStrategy` / `ByteLengthQueuingStrategy` | Supported |
| `WebAssembly` | Supported (compile, instantiate, validate, streaming; no shared memories on Ekuma) |
| `console` | Supported (all 19 Console Standard operations, with Node.js-compatible inspection and formatting) |

## Give the runtime a location and an origin

A runtime has no URL of its own: its origin is opaque (it serializes as `"null"`), and `fetch()` and `Request` throw a `TypeError` for a relative URL. `ramune.WithLocation(url)` in Go, or `--location <url>` for `ramune run` and `ramune repl`, gives it one, as Deno's `--location` does. The URL must be an absolute `http` or `https` URL.

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithLocation("https://example.com/app/"))
rt.Eval(`location.origin`)              // "https://example.com"
rt.Eval(`new Request("api/items").url`) // "https://example.com/app/api/items"
```

- `globalThis.location` is a read-only `WorkerLocation`, as in a web worker.
- `fetch()`, `Request`, `Response.redirect()` and `new WebSocket()` resolve relative URLs against it.
- Its origin is the origin of `URL.createObjectURL()`'s `blob:` URLs and of `BroadcastChannel` messages.

## Check WPT conformance

Ramune's Web API implementations are validated against the [Web Platform Tests](https://github.com/web-platform-tests/wpt) (WPT) suite:

```bash
make test-wpt   # run WPT conformance tests
```

The runner loads each `.any.js` test of the categories below (`.https` and idlharness tests included) in a runtime with WinterTC and Node.js APIs, and counts every subtest: one that fails to load, or never finishes, counts as failed. **The table's numbers are for Ekuma, the default backend.** For JavaScriptCore, the total is 59100 passed of 62736 subtests (94.2%). Ekuma fails the compression, scripting and WebAssembly tests that need a shared WebAssembly memory, more WebAssembly tests (JS string builtins, JS promise integration, exception handling's `Tag` and `Exception`, resizable buffers, and imports with an empty module name, which wazero rejects), and the one that needs an immutable global prototype, all of which JavaScriptCore passes, and passes seven subtests that JavaScriptCore fails. Three tests of WebAssembly's garbage collection proposal run no assertions on Ekuma and are not counted.

Most of the remaining failures fall into a few groups:

- WebCrypto algorithms that Go does not implement, Ed448 and X448 (1836 WebCryptoAPI subtests), and `SubtleCrypto.supports()` of the Modern Algorithms draft (351), which Ramune does not have yet.
- `.tentative` tests of drafts: half of the WebAssembly failures (ESM integration, type reflection, shared memory, exception handling), and WebSocketStream (66 websockets subtests).
- Blob and File types parsed as MIME types (mimesniff), which the File API has not adopted ([w3c/FileAPI#43](https://github.com/w3c/FileAPI/issues/43)).
- Forbidden request headers, which a server runtime does not restrict (most of fetch/api/headers), and the HTTP cache, which `fetch()` does not keep (most of fetch/api/request).
- `XMLHttpRequest`, workers, and `SharedArrayBuffer` made from shared `WebAssembly.Memory`, which neither engine supports here.
- URLPattern features newer than the bundled urlpattern-polyfill.
- Node.js behavior that Ramune keeps with the Node.js APIs: `setTimeout` and `setInterval` return Node's `Timeout` objects rather than numbers, as in Node.js and Bun (one webidl subtest); a 0 ms timeout waits 1 ms, as in Node.js (one timers subtest); and a `MessagePort` fires `close` when it or its entangled port closes, as worker_threads ports do (two webmessaging subtests).
- Domain names with code points that Unicode 18 assigned (seven url subtests): Go's IDNA tables are Unicode 17's.

| Category | Passed | Subtests | Pass rate |
|----------|-------:|---------:|----------:|
| encoding | 11899 | 12165 | 97.8% |
| url | 5071 | 5078 | 99.9% |
| urlpattern | 761 | 815 | 93.4% |
| dom/abort | 35 | 35 | 100% |
| dom/events | 41 | 41 | 100% |
| dom (idlharness) | 220 | 220 | 100% |
| web-locks | 114 | 119 | 95.8% |
| compression | 322 | 339 | 95.0% |
| streams | 1410 | 1422 | 99.2% |
| webmessaging | 64 | 70 | 91.4% |
| FileAPI | 575 | 607 | 94.7% |
| hr-time | 35 | 38 | 92.1% |
| performance-timeline | 100 | 101 | 99.0% |
| resource-timing | 82 | 92 | 89.1% |
| user-timing | 117 | 117 | 100% |
| html/webappapis/atob | 380 | 380 | 100% |
| html/webappapis/timers | 12 | 13 | 92.3% |
| html/webappapis/microtask-queuing | 6 | 6 | 100% |
| html/webappapis/structured-clone | 133 | 136 | 97.8% |
| html/webappapis/scripting | 5 | 9 | 55.6% |
| html/webappapis/system-state-and-capabilities | 7 | 12 | 58.3% |
| html/infrastructure/safe-passing-of-structured-data | 133 | 136 | 97.8% |
| fetch/api/headers | 182 | 293 | 62.1% |
| fetch/api/request | 297 | 429 | 69.2% |
| fetch/api/response | 229 | 231 | 99.1% |
| fetch/api/body | 37 | 37 | 100% |
| fetch/api (idlharness) | 153 | 154 | 99.4% |
| fetch/data-urls | 154 | 154 | 100% |
| fetch/range | 41 | 44 | 93.2% |
| xhr/formdata | 40 | 40 | 100% |
| mimesniff/mime-types | 1297 | 1904 | 68.1% |
| console | 51 | 51 | 100% |
| webidl | 302 | 311 | 97.1% |
| wasm/jsapi | 1018 | 1172 | 86.9% |
| wasm/webapi | 282 | 288 | 97.9% |
| WebCryptoAPI | 33135 | 35327 | 93.8% |
| websockets | 233 | 308 | 75.6% |
| **Total** | **58973** | **62694** | **94.1%** |

WPT checkout is required (`test/wpt/`). See `make test-wpt` output for setup instructions.

## Next steps

- [Node.js compatibility](node.md) for Node core modules and file-based `require()`.
- [Ramune and Bun APIs](bun.md) for server, file, password, build and SQLite helpers.
- [Requirements and limitations](limitations.md) for WebAssembly and engine-specific limits.
- [CLI commands](cli.md#ramune-run) for the `--location` flag.

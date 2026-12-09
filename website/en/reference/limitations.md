# Requirements and limitations

This page is the compatibility boundary: what you need to run Ramune, which backends run where, and the places where behavior is intentionally limited today. Check it before choosing a backend or deploying a server that uses workers, native modules or WebAssembly.

## Requirements

| | Ekuma backend (default) | JSC backend (`-tags jsc`) |
|---|---|---|
| **Go** | 1.27.1+ | 1.27.1+ |
| **Platforms** | macOS, Linux, Windows | macOS, Linux |
| **System deps** | None | macOS: none. Linux: `apt install libjavascriptcoregtk-4.1-dev` |

The Go requirement follows `go.mod`, whose directive is `go 1.27.1`: use Go 1.27.1 or later, in the Go 1.27 series or newer.

All tools are built in: no external dependencies are needed for `check`, `fmt`, `lint`, or TypeScript transpilation. Ramune's own package installs fetch npm packages directly from the npm registry, so they do not need the npm or bun CLI. The separate `ramune x` command is an exception: it uses `bun` when present and otherwise `npm` to install the package it runs.

## Known limitations

### N-API and native addons

N-API and native addons are not supported. Packages that require `.node` native binaries (for example `bcrypt`, `sharp` or `better-sqlite3`) will not work. Use pure JavaScript alternatives instead.

### HTTP self-fetch

`Ramune.serve()` handlers cannot fetch their own server. Doing so deadlocks because the server and the fetch would need the same JavaScript context.

### Windows backend

There is no JSC backend on Windows. Windows builds run on Ekuma, the default backend.

System errors carry the codes libuv gives them on Windows, as in Node.js there: a missing file is `ENOENT` with the `errno` -4058. `os.userInfo()` has a `uid` and `gid` of -1 and a `shell` of `null`, as in Node.js on Windows.

### Multi-worker scaling on JSC

Scaling flattens around 3-4 workers on macOS because of JSC JIT contention and purego FFI overhead. Linux (`libjavascriptcoregtk`) may differ.

### Ekuma backend

Ekuma has no JIT, so CPU-bound JavaScript is slower than on JSC (see [Performance](performance.md#ekuma-backend-no-jit-pure-go)). It also has these limits:

- `WebAssembly` runs on wazero's interpreter, tens of times slower than on JSC.
- WebAssembly has neither shared memories nor `Memory.prototype.toResizableBuffer()`, which need buffers that share the module's memory and Ekuma cannot make.
- `ResourceLimits` enforces `MaxExecutionTime` only; memory, stack and GC limits are ignored.
- V8's stack trace API (`Error.captureStackTrace`, `Error.stackTraceLimit`, `Error.prepareStackTrace` with CallSite objects) works over Ekuma's traces, which hold at most 16 calls.
- `captureStackTrace` matches a `constructorOpt` that is not a constructor by its name, and a CallSite has no `getThis`, `getFunction` or eval origin.

### Worker termination on JavaScriptCore before 2.52

Ramune stops a worker through JavaScriptCore's execution time limit, which counts one script execution at a time. WebKitGTK and WPE before 2.52 (Ubuntu 22.04's `libjavascriptcoregtk-4.0` 2.50, for one) run each microtask as an execution of its own.

As a result, `worker.terminate()` does not stop a worker that loops in microtasks only, such as a recursive `queueMicrotask` or Promise chain, until a single microtask runs for 20 ms of CPU time. `Runtime.Close()` waits for that worker. A loop inside one function stops as it does elsewhere.

### Native module instance lifecycle

Struct instances returned to JavaScript are not automatically freed when the JavaScript object is garbage collected. Instances are cleaned up when `Runtime.Close()` is called. For long-running servers creating many short-lived struct instances, this may cause increased memory usage.

## Next steps

- [Choose a backend](../backends.md) for platform and dependency trade-offs.
- [Performance](performance.md) for measured backend differences.
- [Node.js compatibility](node.md) for the module coverage that native addons would otherwise affect.
- [CLI commands](cli.md) for the tools covered by the requirements above.

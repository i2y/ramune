---
name: ramune
description: Use Ramune, a JS/TS runtime and embeddable JS engine for Go, powered by Ekuma (the default, a pure-Go engine; no Cgo, Windows included) or JavaScriptCore with its JIT (`-tags jsc`). Use this skill when the user wants to run JS/TS or Node.js programs with the `ramune` CLI, self-host Cloudflare Workers-style handlers with `ramune serve`, compile JS/TS to a standalone binary, auto-extract typed functions into native Go with `ramune compile --hybrid`, embed a JS engine in a Go program, expose Go functions, structs or modules to JS, transpile TypeScript to Go, or check what Node.js and Web APIs Ramune supports. Triggers on "ramune", "run javascript", "run typescript", "JS runtime", "embed JS in Go", "JavaScriptCore", "Ekuma", "transpile typescript to go", "native module", "--hybrid", "soundness-gated", "AOT native compilation", "self-host workers", "ramune serve".
---

# ramune

Ramune is a JavaScript/TypeScript runtime and an embeddable JS engine for Go. It runs Node.js programs (much of Node v26's own `lib/` runs over Go ports of its native parts), serves Workers-style `export default { fetch }` modules, and compiles JS/TS into one binary, optionally moving typed functions to native Go (`--hybrid`). Two backends with the same API, neither needing Cgo:

- **Ekuma** (the default): a pure-Go ES2026 bytecode interpreter without a JIT. Builds for every Go target, Windows included, and needs nothing on the host. `Intl` is built in (`-tags nointl` leaves it out, about 9 MB less); `WebAssembly` runs on wazero's interpreter.
- **JavaScriptCore** (`-tags jsc`): JIT, macOS and Linux (`libjavascriptcoregtk-4.1` on Linux). Much faster on CPU-bound code.

TypeScript 7 (tsgo) transpiles, type-checks and formats; rslint lints; esbuild bundles. All are built in.

## Install

```bash
# Prebuilt Ekuma binaries (ramune + ramune-toolchain): https://github.com/i2y/ramune/releases
go install github.com/i2y/ramune/cmd/ramune@latest
go install github.com/i2y/ramune/cmd/ramune-toolchain@latest  # check / fmt / lint / compile / transpile / typegen
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest && ramune setup-jit  # JavaScriptCore; setup-jit signs it for the JIT on macOS
```

## CLI

```bash
ramune run app.ts                     # JS or TS; ES modules and CommonJS load as Node loads them
ramune run -p lodash -p dayjs app.ts  # with npm packages
ramune run                            # package.json's entry point; `ramune run dev` runs scripts.dev
ramune run -w server.ts               # restart on file changes
ramune run --check app.ts             # type-check, then run
ramune eval "const x: number = 42; x"
ramune repl
```

A program runs as Node runs a main script: `process.argv`, exit codes, `beforeExit` and `exit`, and an uncaught exception ends it with Node's report. `.env` and `.env.local` load automatically (`--env-file` names another file). The REPL and `eval` run code as sloppy script unless it says `"use strict"`, as Node does.

Permissions (everything is allowed by default):

```bash
ramune run --sandbox --allow-read=./data --allow-net=api.example.com app.ts
ramune run --docker app.ts            # in a Docker container (--docker-image, --docker-memory, --docker-no-network)
```

Flags: `--allow-read`, `--allow-write`, `--allow-net`, `--allow-env`, `--allow-run`. A path is checked before the system call resolves it again, so code that swaps symbolic links in between can reach other files: run hostile code with `--docker`.

### Workers-style handlers (`ramune serve`)

```ts
// worker.ts
export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    const id = new URL(request.url).searchParams.get("id");
    const user = await env.DB.prepare("SELECT id, name FROM users WHERE id = ?").bind(id).first();
    ctx.waitUntil(fetch("https://example.com/audit", { method: "POST" }));
    return Response.json(user);
  },
  cron: "0 * * * *",
  async scheduled(event: ScheduledEvent, env: Env, ctx: ExecutionContext) {
    console.log("fired by", event.cron);
  },
} satisfies WorkersHandler;
```

```bash
ramune serve worker.ts                          # listens on :3000
ramune serve --port 8080 --workers 4 worker.ts  # 4 runtimes, round-robined
ramune serve -p hono worker.ts                  # npm dependency; Hono's `export default app` works
ramune serve --sqlite :memory: worker.ts        # env.DB/env.KV not persisted (default .ramune/data.db)
ramune serve --error-stacks worker.ts           # 500 bodies carry the error's stack (development)
ramune compile worker.ts -o myworker            # one binary that serves it on $PORT, else 3000
```

- `env.DB` is a D1-style subset: `prepare`, `bind`, `all`, `first`, `raw`, `run`, `exec`; no `batch`. Rows keep the SELECT's column order. `env.KV` has `get`, `put`, `delete`, `list`. Both are one local SQLite file by default, not Cloudflare's distributed storage.
- `env.SECRETS` reads the `RAMUNE_SECRET_*` environment variables. `ctx.waitUntil` keeps work running after the response is sent (30 s by default, `--wait-until-timeout`).
- The module is strict code, as an ES module is.
- An exception that `fetch` does not catch answers a plain `500 Internal Server Error`; the error and its stack go to standard error, after `workers: fetch handler threw:`.
- An optional `ramune.toml` next to the entry has `[dependencies]`, `[permissions]`, `[[kv_namespaces]]` (named KV bindings) and `[secrets] prefix`.
- Typings: `workers/workers.d.ts` in the repository (`Env`, D1 and KV types, `ExecutionContext`, `ScheduledEvent`, `WorkersHandler`).
- Durable Objects, Queues, R2 and other Cloudflare bindings are not built in. Add them from Go (see `WithExtraEnvJS` below).

### Test

```bash
ramune test                   # *.test.ts, *.spec.js, ...
ramune test --timeout 10000   # default timeout of each test and hook, in ms (default 5000)
```

The API is Jest's and Bun's: `describe` / `test` / `it` (with `.only`, `.skip`, `.todo`, `.each`), `beforeAll` / `beforeEach` / `afterEach` / `afterAll`, `expect` matchers (`toBe`, `toEqual`, `toStrictEqual`, `toThrow`, `toMatchObject`, `toHaveBeenCalledWith`, ...), `jest.fn()` and `jest.spyOn()`.

### Type-check, format, lint

These need `ramune-toolchain` next to `ramune` or on `PATH`.

```bash
ramune check src/             # tsgo, TypeScript 7.0
ramune fmt .                  # ramune fmt --check . in CI
ramune lint .                 # ramune lint --fix .; ramune lint --init writes a config
```

`ramune lint` reads rslint's flat config, `rslint.config.{ts,js,mjs,mts}`; `@rslint/core` (`defineConfig`, `globalIgnores`, `globals`, presets such as `js` and `ts`) is built in, so nothing needs installing.

### Compile to a binary

```bash
ramune compile app.ts -o myapp              # program + runtime in one executable
ramune compile app.ts -o myapp --minify
ramune compile app.ts -o myapp --tags jsc   # JavaScriptCore; the target machine needs JSC
```

The binary runs the program as `ramune run` does (ES module entries, top-level `await`, `process.argv`, the exit code). An Ekuma binary is static and runs on `FROM scratch` and alpine. A binary you distribute must ship Ekuma's Unicode notices (`scripts/ekuma-notices.sh` in the repository prints them).

### Native extension modules (`--native`, experimental)

```bash
ramune compile app.js --native math.ts -o myapp
ramune compile app.js --native math.ts --native geometry.ts -o myapp
```

Each file is transpiled to Go as a whole; its exports become `require('native:<name>')` (for `math.ts`, `native:math`). Supports structs with live properties, typed arrays, errors and class-like instances. Generic functions cannot be exports; complex code may need hand fixes.

### Automatic native extraction (`--hybrid`)

```bash
ramune compile app.ts --hybrid -o myapp                  # extract provably equivalent functions to Go
ramune compile app.ts --hybrid --hybrid-report -o myapp  # per-function report on stderr
```

The picker walks every user TS file reachable from the entry and extracts each top-level function or pure class whose signature and body are statically provable to behave as they do in JavaScript. Everything else keeps running as JS, so adding `--hybrid` never changes behavior; at worst nothing is extracted.

- **Accepts:** primitive and `T[]` parameters (also `| null`, `| undefined`, `?`); primitive, `T[]` and `Promise<primitive>` results; pure classes, `static` methods included; arithmetic, `switch`, loops, template literals, `await` on extractable calls; `Math.*`, `Number.*`, string and array method safelists (`map`, `filter`, `find`, `findIndex`, `reduce`, `some`, `every`, `push`, `charCodeAt`, ...); named-interface struct parameters; `Map<string, primitive>` and `Set<primitive>` that the function creates and uses itself; module-scope `const`s.
- **Rejects:** inline object-literal parameters, object results, `Map`/`Set` parameters and results, `Date`, `RegExp`, `try`/`catch`/`throw`, generics, generators, closures capturing more than parameters and locals, class inheritance, `#private`, decorators, getters and setters. The report gives a reason code and a hint for each rejection.
- **Soundness is proven, speed is not.** Each call crosses a JS↔Go bridge, so tiny bodies and large array arguments can be slower than plain JS (`examples/hybrid/` shows a 170× regression on JSC). Recursive and loop-heavy kernels with primitive arguments win most, especially on Ekuma, which has no JIT (`fib` runs 8×-17× faster). Measure.
- `--native` transpiles a whole file (a wider surface, but it may need fixes); `--hybrid` is automatic and per function.
- `ramune compile --target wasm-wasi -o app.wasm app.ts` builds the extracted Go with TinyGo into a WASI module with no JS runtime.

### Transpile TypeScript to Go (experimental)

```bash
ramune transpile main.ts -o out/                          # one file
ramune transpile main.ts utils.ts -o out/ --module myapp  # several files
ramune transpile main.ts --compile -o myapp               # transpile and build
```

Covers classes, interfaces, generics, async/await, enums, discriminated unions, destructuring and more. The output may need manual fixes for complex code.

`ramune typegen go:fmt go:net/http -o go.d.ts` writes TypeScript declarations for Go packages.

## Go library

```go
import "github.com/i2y/ramune"

rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
if err != nil {
    log.Fatal(err)
}
defer rt.Close()

val, _ := rt.Eval(`1 + 2`)
defer val.Close()
f, _ := val.Float64() // 3

rt.Exec(`globalThis.config = { debug: true }`) // run code, no result
```

`ramune.New()` alone gives ECMAScript, `console`, timers and `WebAssembly`. `WithWinterTC()` adds the Web APIs below; `NodeCompat()` adds them too, with `require`, `process`, `Buffer`, the `node:` modules and `Ramune.*`; `WithFetch()` adds only `fetch` and `WebSocket`. Other options: `WithStdout`/`WithStderr` (capture console output), `WithPermissions(ramune.SandboxPermissions())` (deny I/O), `WithResourceLimits(ramune.ResourceLimits{MaxExecutionTime: 5 * time.Second})` (Ekuma only; counted from `New`), `Dependencies("lodash@4")` (npm packages), `WithLocation(url)`.

### Call Go from JavaScript

```go
rt.RegisterFunc("greet", func(args []any) (any, error) {
    return fmt.Sprintf("Hello, %s!", args[0]), nil
})

ramune.Register(rt, "add", func(a, b float64) float64 { return a + b }) // typed, via generics

rt.RegisterFunc("forEach", func(args []any) (any, error) {
    fn := args[1].(*ramune.JSFunc) // a JS function argument
    defer fn.Close()
    for _, item := range args[0].([]any) {
        fn.Call(item)
    }
    return nil, nil
})
```

Arguments arrive as Go values: numbers as `float64`, strings, booleans, `nil` for `null` and `undefined`, functions as `*JSFunc`, ArrayBuffers and typed arrays as a `[]byte` copy, other objects as `map[string]any` or `[]any`. A returned `error` is thrown in JavaScript. Inside a callback, `Value` methods (`Attr`, `Call`, `SetAttr`, ...) are safe to use.

```go
type User struct {
    Name string `js:"name"`
    Age  int    `js:"age"`
}
func (u *User) Greet() string { return "Hello, " + u.Name }

rt.Bind("user", &User{Name: "Alice", Age: 30}) // JS: user.name, user.greet()
```

### Modules from typed Go functions

```go
mod := ramune.NativeModuleFromFuncs("native:math", map[string]any{
    "add":       func(a, b float64) float64 { return a + b },
    "fibonacci": mymath.Fibonacci,
})
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(mod))
rt.Eval(`require('native:math').add(3, 4)`) // 7
```

Struct parameters (from JS objects), struct-pointer results with live properties and methods, typed slices and maps, errors and panics are handled. Struct instances are freed only when the Runtime closes.

### Promises and the event loop

```go
val, err := rt.EvalAsync(`fetch("https://example.com").then(r => r.status)`) // runs the loop until it settles
rt.Exec(`Ramune.serve({ port: 3000, fetch: (req) => new Response("Hello!") })`)
rt.RunEventLoop() // serve until the loop has nothing left
```

### Workers handlers in a Go server

```go
import "github.com/i2y/ramune/workers"

src, _ := os.ReadFile("worker.ts")
handler, err := workers.Register(rt, "worker.ts", string(src),
    workers.WithSQLite(".ramune/data.db"),  // or WithKVBackend / WithDBBackend
    workers.WithWaitUntilTimeout(30*time.Second),
)
http.ListenAndServe(":3000", handler) // an http.Handler for net/http, chi, Echo, ...
```

- `KVBackend` and `DBBackend` are Go interfaces: back `env.KV` and `env.DB` with Redis, Postgres or anything else. A `DBBackend` that also implements `QueryRows` (`DBRowsBackend`) keeps rows in column order and supports `raw()`; with `Query` alone, a row's keys come sorted and `raw()` throws.
- `WithExtraEnvJS` adds bindings: register a Go callback with `rt.RegisterFunc`, then set `globalThis.__extraEnvBindings = function(env) { env.EMAIL = { send: (o) => __env_email_send(o) }; }`.
- `WithErrorStacks()` is `--error-stacks`. `workers.Prepare` transpiles a module once, and `workers.AttachPrepared` attaches it to each Runtime of a pool.

### Several runtimes in parallel

```go
pool, _ := ramune.NewPool(4, ramune.NodeCompat()) // 4 JS VMs on separate OS threads
defer pool.Close()
pool.Eval("Math.PI * 2")                  // round-robin
pool.Broadcast("globalThis.config = {}")  // on every VM
```

`worker_threads` works too.

### Reading results

```go
f, _ := val.Float64()   // numbers
s, _ := val.GoString()  // strings
b, _ := val.Bool()      // booleans
m, _ := val.ToMap()     // objects -> map[string]any
a, _ := val.ToSlice()   // arrays -> []any
p, _ := val.Bytes()     // ArrayBuffer / typed array -> []byte
```

## Errors and stack traces

On Ekuma, `error.stack` reads as V8's: frames show positions in the source file, TypeScript included, as Node's do; the runtime's own frames are named `node:internal/ramune`, as Node's frames of its internal modules are `node:internal/...`; a Workers handler's stack ends with the handler's frames; code passed to `Eval` or `Exec` is `<eval>`. V8's stack trace API works there (`Error.captureStackTrace`, `Error.stackTraceLimit`, `Error.prepareStackTrace` with CallSite objects), over traces of at most 16 calls.

On JavaScriptCore, `error.stack` has JavaScriptCore's `fn@file:line:col` lines, at the transpiled JavaScript's positions, and the runtime's frames have no file name; `console` and `util.inspect` show the frames in V8's shape. It has `Error.captureStackTrace` and `Error.stackTraceLimit`, but not `Error.prepareStackTrace`.

## Node.js compatibility

Node's own modules (from Node v26) run over Go ports of their native parts: `path`, `fs` and `fs/promises`, `events`, `stream`, `buffer`, `string_decoder`, `url`, `querystring`, `punycode`, `util`, `assert`, `readline`, `os`, `crypto`, `zlib` (no zstd), `dns`, `net`, `http`, `diagnostics_channel`, `console`, `module` (CommonJS and ES module resolution as Node's loaders do it). Also `child_process` (no `fork`), `worker_threads` (with `SharedArrayBuffer` and `Atomics`), `timers` and `timers/promises`, `process`, `tty`, `https`, `http2`, `tls`, `dgram`, `vm`, `perf_hooks`. `fs`, `net` and `http` are Node's own on macOS and Linux; Windows has smaller implementations.

Missing or partial: native addons (`.node` files), `crypto` X.509 certificates and `parsePKCS12`, `node:inspector`, `process.report`. `async_hooks`' `AsyncLocalStorage` is basic: a store does not follow concurrent async flows, so do not rely on it for per-request context.

## Web APIs

The WinterTC Minimum Common API (`WithWinterTC()` or `NodeCompat()`), the same on both backends: `fetch` (undici's errors and timeouts), `Request`/`Response`/`Headers`, Web Streams, `CompressionStream`, `crypto.subtle`, `Blob`/`File`/`FormData`, `URL`/`URLPattern`, `TextEncoder`/`TextDecoder`, `AbortController`, `EventTarget`, `MessageChannel`, `BroadcastChannel`, `structuredClone`, `WebSocket` (client; servers through `Ramune.serve`), `performance`, `WebAssembly`. With `NodeCompat()`, also `connect` from `cloudflare:sockets` and `navigator.locks`.

`Ramune.serve`, `Ramune.file`, `Ramune.write`, `Ramune.build` (esbuild), `Ramune.password` and `bun:sqlite` follow Bun's APIs; `Bun.*` is an alias of `Ramune.*`. `Ramune.tui` builds terminal UIs in TSX on Bubble Tea (the CLI has it; embedders call `tui.Install(rt)` from `github.com/i2y/ramune/tui`).

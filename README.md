<p align="center">
  <img src="ramune.png" alt="Ramune" width="800">
</p>

# Ramune

> **A JS/TS runtime with soundness-gated AOT native compilation.** Embed it in Go, or self-host Cloudflare Workers-style handlers on your own infrastructure.

📖 **Documentation:** [i2y.github.io/ramune/docs](https://i2y.github.io/ramune/docs/) ([日本語](https://i2y.github.io/ramune/docs/ja/)) · **Home:** [i2y.github.io/ramune](https://i2y.github.io/ramune/)

Ramune solves four concrete problems:

- **"I'm building a Go service and I want my users to write custom logic in JS/TS."** Until now the options were [`goja`](https://github.com/dop251/goja) (ES2017-ish, reflection-based) or [`otto`](https://github.com/robertkrimen/otto) (an order of magnitude slower). Ramune is a drop-in with the same `import`-once ergonomics, choosing between JIT-accelerated JavaScriptCore and [Ekuma](https://github.com/hajimehoshi/ekuma), a pure-Go engine that implements nearly all of ES2026, behind one API.
- **"I want my customers to upload JS code that my SaaS runs on their behalf."** Ramune is a self-ownable substrate for this shape: `WithPermissions(SandboxPermissions())` denies I/O by default, `WithResourceLimits` caps a runtime's execution time on the Ekuma backend, and `DBBackend` / `KVBackend` / `WithExtraEnvJS` define what `env.*` each tenant can reach. Direct comparables — Cloudflare Workers for Platforms, Deno Subhosting — are managed SaaS. Ramune runs in your process, on your hardware, with your `env` design.
- **"I like the Cloudflare Workers model but I don't want vendor lock-in — or I need to run air-gapped."** Handlers written in the Cloudflare Workers shape — `export default { fetch, scheduled }` — run on your VM, bare metal, or `FROM scratch` container. `env.KV` / `env.DB` are Go interfaces; swap for Redis / Postgres / DynamoDB / anything. (Shape only — Durable Objects, R2, and other Cloudflare-runtime-specific bindings are not implemented.)
- **"I just want a fast JS/TS runtime."** Use Bun or Deno — that's not our main battlefield. Ramune ships `run` / `test` / `repl` / `check` / `fmt` / `lint` / `compile` and is competitive in single-process benchmarks (Node-equivalent HTTP, 1.3× faster than Node on CPU-fib on our M4 Max), but raw CLI speed is not where Ramune's value lives. Use it here if (1)-(3) are your primary reason and you want one less binary to install.

```go
// Embed in Go — user JS calls existing Go services
rt, _ := ramune.New()
defer rt.Close()
rt.RegisterFunc("queryDB", func(args []any) (any, error) {
    return myDB.Query(args[0].(string))
})
rt.Eval(`queryDB("SELECT 1")`)
```

```ts
// Workers-style handler, self-hosted
export default {
  async fetch(request, env, ctx) {
    const user = await env.DB.prepare("SELECT * FROM users WHERE id = ?")
      .bind(request.headers.get("x-user-id")).first();
    return Response.json(user);
  },
};
```

```bash
ramune serve worker.ts                 # dev / production serve
ramune compile worker.ts -o myworker   # bundle handler + runtime into one Go binary
```

## Who Ramune is for

Five use cases, five audiences. Jump to the section that matches your motivation.

**1. Embed a JS engine in a Go program.** Competitors: `goja`, `otto`. Ramune's default backend, Ekuma, is pure Go with no cgo and no shared library: it runs modern JavaScript (nearly all of ES2026) as is, builds for every Go target, Windows included, and is about 5× faster than goja on our CPU and JSON benchmarks. The JSC backend (`-tags jsc`) adds a JIT for CPU-bound code. Same API on both — swap at build time to trade platform reach for throughput. Call any Go library from JS via `RegisterFunc`; expose typed Go functions as `require()`-able modules via `NativeModuleFromFuncs`. → see [Embed in Go](#embed-in-go)

**2. Build a platform where customers run JS on your service.** The self-ownable counterpart to Cloudflare Workers for Platforms / Deno Subhosting. Multi-tenant isolation via `RuntimePool` (N independent JS VMs per process, round-robined at HTTP layer), an in-process sandbox from `SandboxPermissions()` + permission-gated Go bridges + `WithResourceLimits` (execution-time caps on the Ekuma backend), per-tenant `env.*` via pluggable `KVBackend` / `DBBackend`. Your customers write code in the Workers fetch-handler shape. You own the data plane. → see [In-process Sandbox for Untrusted JS](#in-process-sandbox-for-untrusted-js-ekuma--permissions)

**3. Self-host Cloudflare Workers-style handlers.** You have `export default { fetch, scheduled }` handlers and want them running on your VM, bare metal, or `FROM scratch` Docker. `ramune serve worker.ts` or `ramune compile worker.ts -o myworker` — single binary, no Wrangler, no Dockerfile, no Node. Default surface covers `fetch` / `env.KV` / `env.DB` / `env.SECRETS` / `ctx.waitUntil` / `scheduled` / cron / WinterCG; see the [Workers serve](#workers-style-modules-ramune-serve) section for the full scope (what ships, what's user-supplied, what's still partial).

**4. Run JS/TS from the command line.** Not our main battlefield — Bun and Deno are faster for pure CLI use. But Ramune ships `ramune run` / `test` / `check` / `fmt` / `lint` / `repl` / `compile` with tsgo + rslint + esbuild built in, and is competitive (Node-equivalent HTTP, 1.3× faster than Node on CPU-fib). → see [Quick Start](#quick-start)

**5. You don't know Go.** Each [release](https://github.com/i2y/ramune/releases) has prebuilt binaries for macOS, Linux and Windows, so you need no Go toolchain and no `go install`. The downloaded binaries self-host Workers handlers (#3), run / test / type-check / fmt / lint / REPL TS/JS (#4), and `ramune compile` to a single binary. Only the embed-in-Go API (#1) and custom build tags still want the Go toolchain. → see [Prebuilt binaries](#prebuilt-binaries)

## Key capabilities

- **Design your own `env`.** `env.KV` / `env.DB` are Go interfaces (`KVBackend`, `DBBackend`) — plug Redis, Postgres, DynamoDB, in-memory, anything. Invent new bindings (`env.QUEUE` / `env.EMAIL` / `env.AI` / `env.R2` …) by registering a Go callback plus a tiny JS facade via `WithExtraEnvJS`. Walkthrough and runnable example: [`workers/BINDINGS.md`](workers/BINDINGS.md), [`examples/workers/custom-binding/`](examples/workers/custom-binding/).
- **Auto-compile typed hot paths to native Go.** `ramune compile --hybrid` walks every user TS file in the app and extracts any function or pure class whose signature and body are provably semantics-equivalent to Go — the rest stays on the JS floor. No hand-fixes, no silent failures; functions that don't qualify just keep running as JS. Biggest wins land on Ekuma, which has no JIT: the recursive `fib` kernel in the examples runs 8×-17× faster than JS-only. On JSC+JIT the gains are narrower, and on both backends they are pattern-dependent (recursion / control-flow wins; tight integer-modulo loops and array-arg marshalling can regress). See [`examples/hybrid/`](examples/hybrid/), [`examples/hybrid-hono/`](examples/hybrid-hono/), and the [`--hybrid` section below](#automatic-native-extraction---hybrid).
- **Single-binary deploy.** `ramune compile worker.ts -o myworker` bundles handler + runtime into one Go executable. No Kubernetes, no Wrangler, no Dockerfile required — `scp ./myworker prod:` and run. A binary on Ekuma, the default, is fully self-contained; one on JSC (`--tags jsc`) resolves the system JSC at run time (see next bullet).
- **No Cgo at build; honest about runtime.** `go build` cross-compiles to any `GOOS`/`GOARCH` without a C toolchain. Ekuma, the default backend, is pure Go with zero runtime dependencies and runs on `FROM scratch` Docker. The JSC backend (`-tags jsc`) loads JavaScriptCore dynamically via [`purego`](https://github.com/ebitengine/purego) — zero install on macOS, `libjavascriptcoregtk-4.1` on Linux.

Two backends: **Ekuma** (the default; pure Go, cross-platform incl. Windows) via [github.com/hajimehoshi/ekuma](https://github.com/hajimehoshi/ekuma) and **JavaScriptCore** (`-tags jsc`; JIT, macOS/Linux) via [purego](https://github.com/ebitengine/purego) — no Cgo required for either. Type checker, formatter, and TypeScript→JavaScript transpiler ([typescript-go](https://github.com/microsoft/typescript-go), TypeScript 7.0), linter ([rslint](https://github.com/web-infra-dev/rslint)), bundler ([esbuild](https://github.com/evanw/esbuild)), and all Node.js polyfills are built in with zero external tool dependencies.

```bash
ramune serve worker.ts        # Serve Workers-style module
ramune run server.ts          # Run TypeScript (classic)
ramune test                   # Run tests
ramune check app.ts           # Type-check
ramune fmt .                  # Format
ramune lint .                 # Lint
ramune compile app.ts -o app  # Compile to standalone binary
ramune transpile main.ts -o out  # Transpile TS to Go source
ramune typegen go:fmt go:net/http -o go.d.ts  # Generate .d.ts for Go packages
ramune skills install         # Install Agent Skills for AI agents
```

Two backends, same API:

| | Ekuma (default) | JSC (`-tags jsc`) |
|---|---|---|
| **Engine** | [Ekuma](https://github.com/hajimehoshi/ekuma), a bytecode interpreter written in Go | Apple JavaScriptCore via [purego](https://github.com/ebitengine/purego) |
| **JIT** | No | Yes |
| **Platforms** | macOS, Linux, **Windows** (every Go target) | macOS, Linux |
| **System deps** | None | macOS: none. Linux: libjavascriptcoregtk |
| **Spec coverage** | Nearly all of ES2026, with `Intl` | ES2023 |
| **WebAssembly** | [wazero](https://github.com/tetratelabs/wazero)'s interpreter, without shared memories | JavaScriptCore's, with JIT |
| **Best for** | Embedding, portability, time-limited untrusted code | Performance, HTTP servers |

Both are pure Go at build time: `go build` needs no C toolchain. Runtime deps differ: Ekuma has none; JSC resolves the system JavaScriptCore (zero install on macOS, `libjavascriptcoregtk-4.1` on Linux). The `ekuma` tag that earlier releases needed still builds Ekuma.

**For AI coding agents:** `ramune skills install` adds an [Agent Skill](https://agentskills.io/) that teaches Claude Code, GitHub Copilot, and similar tools how to use Ramune's APIs and CLI.

## Install

### Prebuilt binaries

No Go toolchain required. Each [release](https://github.com/i2y/ramune/releases) has an archive for macOS arm64, Linux x64/arm64 and Windows x64/arm64, holding `ramune`, `ramune-toolchain` (for `check` / `fmt` / `lint` / `compile` / `transpile` / `typegen`; keep it next to `ramune` or on `PATH`) and `THIRD_PARTY_NOTICES`.

```bash
# macOS (Apple silicon); on Linux use linux-x64 or linux-arm64
VERSION=0.29.4
curl -fsSL "https://github.com/i2y/ramune/releases/download/v$VERSION/ramune-$VERSION-darwin-arm64.tar.gz" | tar -xz
sudo mv ramune ramune-toolchain /usr/local/bin/
```

On Windows, extract `ramune-<version>-win32-x64.zip` (or `win32-arm64`) and add the folder to `PATH`.

All of them run on Ekuma: zero host dependencies and `FROM scratch` compatibility, at the cost of JSC-level CPU throughput. For JavaScriptCore and its JIT, use `go install -tags jsc` (see below).

### Via `go install`

Use `go install` for JavaScriptCore and its JIT, non-default build tags, a smaller binary, or to embed the Go API directly.

```bash
go install github.com/i2y/ramune/cmd/ramune@latest
go install github.com/i2y/ramune/cmd/ramune-toolchain@latest  # for check / fmt / lint / compile / transpile / typegen
```

This builds the default backend, [Ekuma](https://github.com/hajimehoshi/ekuma), a JavaScript engine written in pure Go: a bytecode interpreter that implements nearly all of ES2026. No shared libraries and no cgo, so it builds for every Go target — **Windows**, macOS, Linux. On Linux the CLI links libc dynamically, for its WebView and for host name and user lookups through glibc; build with `-tags nowebview,netgo,osusergo` for a static binary that runs in `FROM scratch` containers (`ramune compile` output is static by default). Trade-offs: no JIT, so CPU-bound code is slower than JSC (see [Performance](#performance)), and `WebAssembly` runs on wazero's interpreter, tens of times slower than on JSC; `ResourceLimits` caps execution time but not memory. Ekuma embeds Unicode data, so a binary you distribute must include the Unicode license notice, a Windows binary also the CLDR time zone notice, and a binary with `Intl` (every build but `-tags nointl`) the notices of its locale data; `scripts/ekuma-notices.sh` prints them (see also the License section of [Ekuma's README](https://github.com/hajimehoshi/ekuma#license)).

#### JavaScriptCore (`-tags jsc`)

JavaScriptCore is built into macOS — no extra dependencies.

```bash
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
ramune setup-jit   # enable JIT (~10x faster, recommended)
```

On Linux, install the JavaScriptCore library first:

```bash
sudo apt install libjavascriptcoregtk-4.1-dev   # JSC runtime (required)
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
```

Multi-runtime (RuntimePool, worker_threads) works out of the box, without cgo. Windows has no JavaScriptCore.

#### Smaller binary

```bash
go install -tags nosqlite -ldflags="-s -w" github.com/i2y/ramune/cmd/ramune@latest
```

The main `ramune` binary above is ~100MB (~90MB with `-tags jsc`) and holds the runtime; `ramune-toolchain` (~150MB) is a separate development-only binary for `check` / `fmt` / `lint` / `compile` / `transpile` / `typegen`. If you only need `ramune run` / `serve` / `eval` / `repl` / `test`, you can skip installing `ramune-toolchain` entirely.

`-tags nosqlite` excludes bun:sqlite. `-ldflags="-s -w"` strips debug info. Together they bring `ramune` to ~70MB (~60MB with `-tags jsc`).

## Quick Start

### Run JavaScript/TypeScript

```bash
ramune run app.ts
ramune run -p lodash -p dayjs app.ts   # with npm packages
ramune run                              # reads package.json
ramune run -w server.ts                 # watch mode
ramune run --workers 4 server.ts        # multi-worker HTTP server
ramune run --env-file .env.prod app.ts  # load env file
ramune run --location https://example.com/app/ app.ts  # a location and an origin
ramune run dev                          # run package.json script
```

### Evaluate Expressions

```bash
ramune eval "1 + 2"
ramune eval "require('crypto').randomUUID()"
ramune eval "const x: number = 42; x"   # TypeScript works
```

### REPL

```bash
ramune repl
```

Packages from `package.json` are automatically available:

```bash
ramune add lodash
ramune repl
> lodash.chunk([1,2,3,4,5,6], 2)
[[1,2],[3,4],[5,6]]
```

Features: history, tab completion, TypeScript, colors, multiline.

### Test Runner

```bash
ramune test
```

Finds `*.test.ts`, `*.spec.js`, etc. Jest/Bun-compatible API:

```ts
describe("math", () => {
  test("addition", () => {
    expect(1 + 2).toBe(3);
  });
});
```

Mocking is supported via `jest.fn()` and `jest.spyOn()`:

```ts
test("mock", () => {
  const fn = jest.fn().mockReturnValue(42);
  expect(fn()).toBe(42);
  expect(fn).toHaveBeenCalledTimes(1);
});
```

### Compile to Standalone Binary

```bash
ramune compile server.ts -o myserver --http --minify
./myserver    # self-contained binary with embedded JS
```

The compiled binary embeds the bundled JS via `go:embed` and runs on Ekuma, or on JavaScriptCore with `--tags jsc`; on macOS a JavaScriptCore binary is codesigned with the JIT entitlement. It runs the program as `ramune run` does: an ES module entry runs as an ES module, so top-level `await` works, `process.argv` holds the binary's arguments, and the binary exits with the program's exit code.

Options: `--minify` (esbuild minification). Output binary is ~100MB, or ~88MB with `--tags jsc` (linter/formatter/checker are not included — only the runtime).

> **Note:** A binary compiled with `--tags jsc` loads JavaScriptCore dynamically at runtime, so the target machine must have JSC available (macOS: built-in, Linux: `libjavascriptcoregtk`). A binary on Ekuma needs nothing on the target machine; ship Ekuma's Unicode notices with it.

**Fully static / glibc-free output.** `ramune compile` defaults to `-tags nowebview`, which keeps `glaze` / `purego` out of the embed surface, and for Linux also to `netgo,osusergo`: host name lookups follow glibc's rules (`/etc/hosts`, then DNS, in `/etc/nsswitch.conf`'s order) and users come from `/etc/passwd` and `/etc/group` in pure Go, so the generated binary has no ELF interpreter and no `libc` NEEDED entries. On Ekuma, the default, the result runs unmodified on `alpine` (musl) and `FROM scratch` containers. Pass `--tags webview` to opt back in when you need the WebView surface; the toolchain merges it back and drops `nowebview` automatically.

### Native Extension Modules (Experimental)

> **Note:** This workflow uses the built-in TypeScript-to-Go transpiler under the hood and inherits its experimental status. Simple typed functions (primitives, structs, typed slices) work reliably; generics, decorators, and deep class inheritance may produce Go code that needs manual fixes.

Compile performance-critical TypeScript functions to native Go code and call them from JavaScript at full compiled speed:

```bash
ramune compile app.js --native math.ts -o myapp
```

The `--native` flag transpiles TypeScript to Go, making exported functions available via `require('native:modulename')`:

```ts
// math.ts — transpiled to Go
export function fibonacci(n: number): number {
  if (n <= 1) return n;
  return fibonacci(n - 1) + fibonacci(n - 2);
}
```

```js
// app.js — runs in JS, calls native Go code
const { fibonacci } = require('native:math');
console.log(fibonacci(35)); // runs as compiled Go, not interpreted JS
```

Multiple native files and inter-file imports are supported:

```bash
ramune compile app.js --native math.ts --native geometry.ts -o myapp
```

Native functions support rich type interop — structs, typed arrays, and class-like instances with live properties:

```ts
// counter.ts
export class Counter {
  count: number = 0;
  name: string;
  constructor(name: string) { this.name = name; }
  increment(): number { return ++this.count; }
}
export function newCounter(name: string): Counter {
  return new Counter(name);
}
```

```js
const { newCounter } = require('native:counter');
const c = newCounter("hits");
c.increment();
c.increment();
console.log(c.count); // 2 — live property, reads Go struct field
c.count = 100;        // setter, writes Go struct field
c.increment();
console.log(c.count); // 101
```

### Automatic Native Extraction (`--hybrid`)

An alternative to `--native` that walks your app automatically: top-level functions and pure classes whose signature and body fall inside a statically-verified subset get compiled to Go; everything else stays on the JS floor. Rejected functions are not silently skipped — each is reported with a reason code and an actionable hint when `--hybrid-report` is set.

Multi-file projects are supported transparently — the picker walks every user TS file reachable from the entry's import graph (excluding `.d.ts` and `node_modules`), so functions declared in a separate `kernel.ts` or `lib/math.ts` are eligible for extraction, and cross-file calls between them are accepted.

```bash
ramune compile app.ts --hybrid -o myapp                  # auto-extract typed hot paths
ramune compile app.ts --hybrid --hybrid-report -o myapp  # print per-function report to stderr
```

The picker is soundness-gated: it accepts a function only when every signature type and every body AST node is statically provable to behave identically in Go. The extracted Go never needs hand-fixes, and rejected functions keep running on the JS floor unchanged — so adding `--hybrid` to an existing `ramune compile` never breaks correctness; at worst nothing gets extracted.

Soundness is proven, speed is not. Each extracted call pays a fixed JS↔Go bridge cost, so extraction can *regress* when the body does trivial per-call work, marshals a large array on every invocation, or hammers a method in a tight loop — `examples/hybrid/` shows one case where `sumSquares(xs)` over a 1000-element array is ~170× slower than plain JS on JSC + JIT (106 µs vs 0.62 µs per call), because marshalling the array costs far more than the loop itself. Rule of thumb: extract recursive or loop-heavy kernels with primitive arguments; leave frequently-called tight methods and array/object-arg APIs on the JS floor. The picker doesn't see these costs — it only proves semantic equivalence — so use `--hybrid-report` to pick targets and then measure.

Accepts: primitive and `T[]` params, primitive params with `| null`, `| undefined` or `?`, primitive / `T[]` / `Promise<primitive>` results; pure classes (primitive fields set by field initializers or the constructor, `this`-method bodies, `static` methods including cross-file calls); arithmetic, comparison, `%`, switch, `for` / `while` / `for-of`, template literals, `await`-on-extractable; `xs[i]` inside `for (let i = 0; i < xs.length; i++)` when the body changes neither `i` nor `xs`; `Math.*`, `Number.*`, `String.fromCharCode` / `String.fromCodePoint`, string and array method safelists (`map`, `filter`, `forEach`, `some`, `every`, `find`, `findIndex`, `reduce`, `push`, `charAt`, `charCodeAt`, ...); named-interface struct params (including nested struct fields and literal union types like `"a" | "b"`); same-file `*JSFunc` callback params; module-scope `const` declarations extracted alongside the functions that reference them; `Map<string, primitive>` and `Set<primitive>` that the function makes and uses itself (`.has` / `.get` / `.set` / `.add` / `.delete` / `.size` / `.clear`); array spread (`[a, ...rest]`). The extracted Go keeps JavaScript's semantics (UTF-16 strings, numbers printed as JavaScript prints them), and the shim runs the original JavaScript instead for a call whose arguments do not fit the TypeScript signature, that passes a string with a lone surrogate, or whose native version fails. One difference remains: a field of an extracted class holds only its declared type, so assigning a value of another type throws a `TypeError` where JavaScript would store it.

Rejects: inline object literal params, object results, `Map` / `Set` params and results, `Date` / `RegExp`, `try` / `catch` / `throw`, generics, generators, closure capture beyond params/locals, parameter mutation, class inheritance / `#private` / decorators / getters-setters, string literals with lone surrogates, calls to functions that stay on the JS floor, and more. Full reason-code list in the extraction report; each rejection ships an actionable hint suggesting how to rewrite for extraction (e.g., "hoist the body into a top-level `function` and pass it by name", "define non-generic specialisations for the concrete types you call this with").

**vs `--native`:**

- `--hybrid` (this section): soundness-gated auto-extraction. Narrower per-function surface but no manual-fix failure mode. Good for "most of my code is plain TS but I have a few typed hot loops."
- `--native file.ts` (previous section, experimental): transpile the whole designated file. Wider per-function surface (generics, inheritance) but may need hand-fixes for complex patterns. Good for "I have a specific module that's all math/data processing and I want all of it in Go."

Runnable examples with bench numbers:

- [`examples/hybrid/`](examples/hybrid/) — minimal single-file bench (fib / primes / array-marshal) comparing JS-only vs hybrid on JSC and Ekuma; shows both the wins and the bridge-cost pitfalls.
- [`examples/hybrid-hono/`](examples/hybrid-hono/) — Hono web app with extractable route handlers; `wrk` bench across both backends.
- [`examples/hybrid-multifile/`](examples/hybrid-multifile/) — kernels split across `lib/math.ts` / `lib/format.ts` imported by the entry, demonstrating cross-file extraction.

Hybrid's biggest wins show up on Ekuma, the default backend, since it has no JIT: `fib(30)` runs 15.6× faster than JS-only in [`examples/hybrid/`](examples/hybrid/), though `%`-heavy loops and array arguments regress on Ekuma too.

On JSC + JIT (`--tags jsc`), the hybrid binary is the **fastest single-process JS/TS runtime on the box** for compute-bound TS — Bun included. Apple M4 Max, `bench/run.sh` Fib(40):

| Binary | Total (ms) | Startup (ms) | Compute (ms) |
|---|---|---|---|
| `./fib_hybrid` (`compile --tags jsc --hybrid`) | **243** | 16 | **227** |
| `./fib_jsc` (`compile --tags jsc`, JS) | 358 | 16 | 342 |
| `bun run fib.js` | 364 | 6 | 357 |
| `node fib.js` | 535 | 17 | 519 |

Compute-only, hybrid AOT is 1.5× faster than JSC and 2.3× faster than V8 (Node) on the same source. Bun's startup advantage (Zig launcher) doesn't help once compute dominates.

### TinyGo standalone WASM (`--target wasm-wasi`)

```bash
ramune compile --target wasm-wasi -o app.wasm app.ts
```

Compiles picker-extracted Go (`--hybrid-backend tinygo` is implied) via TinyGo to a WASI reactor module — no JS runtime, no ramune host bundled. The artifact is a single `.wasm` (~110-320 KB) callable from any wasm host (wazero, wasmtime, browser-via-wasi-shim) after `_initialize`.

Numerics-only function signatures (`float64`/`int*`/`bool` params and return) get explicit `//go:wasmexport` wrappers; functions with `string` / `[]T` / `*T` / `jsbridge.Func` params are compiled into the artifact but not exposed via the WASI export ABI (a CLI warning lists which were skipped). Requires [`tinygo`](https://tinygo.org/getting-started/install/) on `PATH`.

Verified: `add(2.5, 3.25) = 5.75`, `fib(10) = 55` callable from a Go host via `wazero.Runtime.InstantiateWithConfig` + `mod.ExportedFunction("add").Call(ctx, ...)`.

### Transpile TypeScript to Go (Experimental)

> **Note:** The TypeScript-to-Go transpiler is experimental and under active development. Generated code may require manual adjustments for complex codebases.

Transpile TypeScript source code directly to Go:

```bash
ramune transpile main.ts -o out/                     # single file
ramune transpile main.ts utils.ts -o out/ --module myapp  # multi-file project
ramune transpile main.ts --compile -o myapp           # transpile + build binary
```

The transpiler converts TypeScript types, classes, interfaces, generics, async/await, and more to idiomatic Go.

### Type Checking

```bash
ramune check app.ts              # check files
ramune check src/                # check directory
ramune run --check app.ts        # check then run
```

Uses [typescript-go](https://github.com/microsoft/typescript-go) — the Go-native compiler that ships as [TypeScript 7.0](https://devblogs.microsoft.com/typescript/announcing-typescript-7-0/) (`tsgo`) — built into Ramune, pinned at `typescript/v7.0.2`. No external tools required.

### Format & Lint

```bash
ramune fmt .                     # format all JS/TS files
ramune fmt --check .             # check formatting (CI)
ramune lint .                    # lint all JS/TS files
ramune lint --fix .              # lint with auto-fix
```

The formatter uses typescript-go's built-in formatter. The linter uses [rslint](https://github.com/web-infra-dev/rslint) (Go-based, 20-40x faster than ESLint). Both are built into Ramune — no external tools required.

`ramune lint` reads rslint's flat config, `rslint.config.ts` (or `.js`, `.mjs`, `.mts`), as the `rslint` CLI does, and evaluates it in Ramune's own runtime. `@rslint/core` (`defineConfig`, `globalIgnores`, `globals` and the presets such as `js`, `ts` and `reactPlugin`) is built in, matching the bundled rslint, so nothing needs to be installed; add `@rslint/core` as a dev dependency only if your editor or `ramune check` should type-check the config. Without a config, the recommended JavaScript and TypeScript presets apply.

```ts
// rslint.config.ts
import { defineConfig, js, ts } from '@rslint/core';

export default defineConfig([
  js.configs.recommended,
  ts.configs.recommended,
  { rules: { 'no-console': 'warn' } },
]);
```

`ramune lint --init` writes a starter config like this one (JavaScript-only when there is no `tsconfig.json`), or converts an existing `rslint.json`, which is no longer read. As in rslint, only errors fail the run. ESLint plugins (object-form `plugins`) are not supported.

> **Note:** TypeScript transpilation (`ramune run app.ts`) uses [typescript-go](https://github.com/microsoft/typescript-go), TypeScript 7.0 — the same compiler that backs `ramune check` and `ramune fmt`. Bundling (`ramune build`, `Ramune.build`) uses [esbuild](https://esbuild.github.io/). Both are built into Ramune.

### Package Manager

```bash
ramune init                      # create package.json
ramune add lodash dayjs          # add dependencies (-D: devDependencies)
ramune remove lodash             # remove
ramune install                   # install all, in npm's layout, with ramune.lock
ramune x cowsay hello            # run a package's command, like npx
```

### Build (esbuild)

```bash
ramune build app.ts --outdir=dist --bundle --minify
```

### Permissions (Sandbox)

```bash
ramune run app.ts                              # default: all allowed
ramune run --sandbox app.ts                    # deny all
ramune run --sandbox --allow-read=/tmp app.ts  # selective access
```

Flags: `--allow-read`, `--allow-write`, `--allow-net`, `--allow-env`, `--allow-run`. They are exceptions to `--sandbox`: without it, `ramune run` stops with an error. A script of `package.json` runs in a shell, so `--sandbox` takes a file, not the name of one.

Ramune checks a path against the allowed ones and then the system call resolves it again, so a script that swaps a symbolic link in between (from a worker thread or with asynchronous fs calls) can reach a file outside them. Run code that may be hostile with `--docker`.

### Docker Sandbox

Run scripts in isolated Docker containers:

```bash
ramune run --docker app.ts                          # run in default ubuntu:24.04
ramune run --docker --docker-image node:22 app.ts   # custom image
ramune run --docker --docker-memory 512 app.ts      # 512MB memory limit
ramune run --docker --docker-no-network app.ts      # no network access
ramune run --docker --docker-network mynet app.ts   # specific Docker network
```

The host binary is automatically mounted into the container. On macOS/Windows, a Linux binary is cross-compiled and cached. Go functions registered via `SandboxRuntime.RegisterFunc` are available inside the container (they are compiled into the binary).

### Environment Variables

`.env` and `.env.local` files are automatically loaded (like Bun/Deno). Use `--env-file` to specify a custom file:

```bash
ramune run --env-file .env.production app.ts
```

### Package.json Scripts

Run scripts defined in `package.json`:

```bash
ramune run dev     # runs "scripts.dev" from package.json
ramune run build   # runs "scripts.build"
```

### Workers-style Modules (`ramune serve`)

The flagship command. Serve a Cloudflare Workers-style ES-module
handler — export a default object with `fetch(request, env, ctx)` and
the CLI wires it up.

**Scope.** Three categories so you know what's on the critical path:

- **Ships today:** `fetch`, `env.KV`, `env.SECRETS`, `ctx.waitUntil`, `scheduled`, cron, WinterCG basics, plus `env.DB` (D1-style API subset: `prepare` / `bind` / `all` / `first` / `raw` / `run` / `exec`).
- **Partial / API shape only:** `env.DB` `.batch` not yet implemented, `.all()` meta fields not populated. "D1-style" and "Workers-KV-like" describe the handler-side API shape only — the defaults are a single-node local SQLite file, not Cloudflare's edge-replicated D1 or globally eventually-consistent Workers KV. Swap in Postgres / Planetscale / Redis / DynamoDB via `DBBackend` / `KVBackend` when you need distributed scaling.
- **User-supplied `env.*` bindings (not core):** Durable Objects, Queues, R2, AI Gateway, Service Bindings, Hyperdrive. Implement them as Go callbacks + tiny JS facades — walkthrough in [`workers/BINDINGS.md`](workers/BINDINGS.md). The core stays small so you aren't blocked waiting on us to ship a Cloudflare-equivalent.

```ts
// worker.ts
export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    const url = new URL(request.url);
    return Response.json({ hello: url.searchParams.get("name") ?? "world" });
  },
} satisfies WorkersHandler;
```

```bash
ramune serve worker.ts                    # listens on :3000
ramune serve --port 8080 worker.ts        # custom port
ramune serve --workers 4 worker.ts        # N runtimes, round-robined
ramune serve --sqlite :memory:  worker.ts # non-persistent env.DB/env.KV
ramune serve --error-stacks worker.ts     # 500 bodies show the error's stack (development)
```

An exception in `fetch` answers `500 Internal Server Error` and goes to
standard error with its stack; `--error-stacks` (`workers.WithErrorStacks()`
from Go) puts the stack in the response's body instead, for development.
A streamed body that fails after its status went out ends the response
before its end.

`ctx.waitUntil(promise)` keeps the executor alive after the response
goes out. `env.SECRETS` reads `RAMUNE_SECRET_*` env vars. `env.DB`
(D1-style API subset, see scope above) and `env.KV`
(Workers-KV-like API) are backed by a single-node local SQLite file at
`.ramune/data.db` by default — this matches the D1/Workers-KV handler
surface, not their distributed storage profile. For production
horizontal scaling, implement `DBBackend` / `KVBackend` against your
actual database (Postgres, Redis, etc.) and bind via `WithDBBackend` /
`WithKVBackend`. Works with Hono directly (`export default app`).

An optional `ramune.toml` next to the entry declares dependencies,
permissions, and named KV bindings:

```toml
[dependencies]
hono = "*"

[permissions]
net = "granted"
read = "denied"

[[kv_namespaces]]
binding = "SESSIONS"
namespace = "sessions"
```

See [`examples/workers/`](examples/workers/) for hello, SSE, Hono, and
a full HTML guestbook. Type declarations live in
[`workers/workers.d.ts`](workers/workers.d.ts). For non-SQLite
backends (Redis, Postgres, …) and user-defined bindings
(`env.QUEUE`, `env.EMAIL`, …), see the embed API below and the
[custom binding guide](workers/BINDINGS.md).

## Terminal UI (`Ramune.tui`)

A built-in TUI module backed by the Charm stack ([Bubbletea](https://github.com/charmbracelet/bubbletea) + [Lipgloss](https://github.com/charmbracelet/lipgloss) + [bubbles](https://github.com/charmbracelet/bubbles) + [glamour](https://github.com/charmbracelet/glamour)), authored in TSX. You write Elm-style `init` / `update` / `view`; Ramune drives a Bubbletea program on the Go side and routes key/tick/async events back into the JS update.

```tsx
/** @jsx Ramune.tui.h */
const { Box, Text } = Ramune.tui;
const init = () => ({ count: 0 });
const update = (m, msg) =>
  msg.type === "key" && msg.key === " " ? { ...m, count: m.count + 1 }
  : msg.type === "key" && msg.key === "q" ? Ramune.tui.Cmd.quit(m)
  : m;
const view = (m) =>
  <Box border="rounded" padding={[1, 2]}>
    <Text bold fg="12">Hello, Ramune.tui</Text>
    <Text fg="245">space to increment, q to quit · count: {m.count}</Text>
  </Box>;
Ramune.tui.run({ init, update, view });
```

**Components.** `Box` / `Stack` / `Row` (block layout via lipgloss `JoinVertical` / `JoinHorizontal` with `align` / `valign` / `gap`), `List`, `Input`, `Textarea`, `Table`, `Form` (huh-style), `Markdown` (glamour-rendered), `Spinner`, `Progress`, `Viewport`, `Tabs`, `Help`, `Filepicker`, `Paginator`, `Stopwatch`, `Timer`. Runnable showcases in [`examples/tui-*/`](examples/) (clock, counter, todo, pomodoro, survey, themes, ssh, issues).

**Cmd dispatch.** `Cmd.every(ms, msg)` for tick-driven async re-render, `Cmd.quit`, `Cmd.cancelEvery`.

**Chord keymap.** `Ramune.tui.keymap(bindings)` matches keys and multi-key sequences like `g g` or `d d`; its `helpEntries()` feed `<Help>`.

**Over SSH.** `Ramune.tui.serveSSH({ addr, hostKeyPath, init, update, view })` serves the same Bubbletea program via [wish](https://github.com/charmbracelet/wish); every connection gets its own isolated session.

**Headless harness.** `Ramune.tui.test(program)` drives keys and returns frame snapshots; golden-test `view()` without a real TTY.

**Subpackage opt-in (embedders).** TUI lives in `github.com/i2y/ramune/tui`, a separate Go package. The CLI binary always imports it, so `ramune run` users get `Ramune.tui.*` out of the box; Go embedders who `import "github.com/i2y/ramune"` directly stay lean (no Bubbletea / Lipgloss / glamour / wish in `go.mod`, no SSH server in the binary, ~7 MB smaller, ~6 ms faster startup). To enable TUI in an embedded runtime: `import "github.com/i2y/ramune/tui"` and call `tui.Install(rt)` after `ramune.New`.

## Embed in Go

Ramune is also a Go library. Embed JavaScript in your Go application and expose any Go library to JS — database drivers, image processing, gRPC clients, ML inference, etc.

```go
package main

import (
    "fmt"
    "log"

    "github.com/i2y/ramune"
)

func main() {
    rt, err := ramune.New()
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    val, _ := rt.Eval("1 + 2")
    defer val.Close()
    fmt.Println(val.Float64()) // 3
}
```

### Call Go from JavaScript

```go
rt.RegisterFunc("greet", func(args []any) (any, error) {
    return fmt.Sprintf("Hello, %s!", args[0]), nil
})

val, _ := rt.Eval(`greet("World")`) // "Hello, World!"
```

Arguments arrive as Go values: numbers as `float64`, strings, booleans, `nil` for `null` and `undefined`, functions as `*JSFunc`, ArrayBuffers, typed arrays and DataViews as a `[]byte` copy of their bytes, and other objects as `map[string]any` or `[]any`.

Go functions registered via `RegisterFunc` can safely access `Value` methods (Attr, Call, SetAttr, etc.) — no deadlock. For typed callbacks, use `Register` with generics:

```go
ramune.Register(rt, "add", func(a, b float64) float64 {
    return a + b
})
```

### Receive JS Functions in Go

JS functions passed to Go callbacks are wrapped as `*JSFunc`, callable from Go:

```go
rt.RegisterFunc("forEach", func(args []any) (any, error) {
    items := args[0].([]any)
    fn := args[1].(*ramune.JSFunc)
    defer fn.Close()
    for _, item := range items {
        fn.Call(item)
    }
    return nil, nil
})
```

```js
forEach(["a", "b", "c"], function(item) { console.log(item); });
// → a, b, c
```

### Struct Binding

Expose Go structs to JavaScript:

```go
type User struct {
    Name string `js:"name"`
    Age  int    `js:"age"`
}
func (u *User) Greet() string { return "Hello, " + u.Name }

rt.Bind("user", &User{Name: "Alice", Age: 30})
// JS: user.name → "Alice", user.greet() → "Hello, Alice"
```

### Plugin System

Register custom modules available via `require()`:

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(ramune.Module{
    Name: "mydb",
    Exports: map[string]ramune.GoFunc{
        "query": func(args []any) (any, error) {
            return db.Query(args[0].(string))
        },
    },
}))
// JS: const db = require('mydb'); db.query("SELECT 1")
```

### Native Module (Go Library API)

`NativeModuleFromFuncs` creates a `require()`-able module from typed Go functions — no manual argument parsing needed:

```go
mod := ramune.NativeModuleFromFuncs("native:math", map[string]any{
    "add":       func(a, b float64) float64 { return a + b },
    "isPrime":   func(n float64) bool { /* ... */ },
    "fibonacci": mymath.Fibonacci,  // any typed Go function
})

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(mod))
rt.Eval(`require('native:math').add(3, 4)`) // 7
```

Supports struct parameters, struct returns with live properties, typed slices, error handling, and panic recovery:

```go
type Point struct {
    X float64 `json:"x"`
    Y float64 `json:"y"`
}

mod := ramune.NativeModuleFromFuncs("native:geo", map[string]any{
    "distance": func(a, b Point) float64 {
        dx, dy := a.X-b.X, a.Y-b.Y
        return math.Sqrt(dx*dx + dy*dy)
    },
})
// JS: require('native:geo').distance({x:0, y:0}, {x:3, y:4}) → 5
```

When a function returns a struct pointer, the JS object has live getter/setter properties and callable methods — mutations in JS are reflected in Go and vice versa.

### Use npm Packages

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.Dependencies("lodash@4"),
)
val, _ := rt.Eval(`lodash.chunk([1,2,3,4,5,6], 2)`)
```

Subpath imports are supported (e.g., `"react-dom/server"`). Use `PreloadJS` to inject polyfills that bundled packages may require:

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.PreloadJS(`globalThis.MessageChannel = class { constructor() { this.port1 = {}; this.port2 = {}; } };`),
    ramune.Dependencies("react@18", "react-dom@18", "react-dom/server"),
)
```

### Async / Promises

```go
val, _ := rt.EvalAsync(`
    new Promise(resolve => setTimeout(() => resolve(42), 100))
`)
```

### HTTP Server

```go
rt, _ := ramune.New(ramune.NodeCompat())

rt.Exec(`
    Ramune.serve({
        port: 3000,
        fetch(req) {
            return new Response("Hello!");
        }
    })
`)
rt.RunEventLoop()
```

Works with [Hono](https://hono.dev/) and other frameworks. Async handlers with `setTimeout`/`await` are supported:

```js
app.get('/slow', async (c) => {
    await new Promise(r => setTimeout(r, 100));
    return c.json({ ok: true });
});
```

### Workers-style Modules (`ramune/workers`)

The Go embed API for Workers-style handlers — returns an `http.Handler`
that slots into any Go HTTP server (`net/http`, chi, Echo, gRPC
gateway, …):

```go
import "github.com/i2y/ramune/workers"

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
defer rt.Close()

src, _ := os.ReadFile("worker.ts")
handler, err := workers.Register(rt, "worker.ts", string(src),
    workers.WithSQLite(".ramune/data.db"),
    workers.WithWaitUntilTimeout(30*time.Second),
)
http.ListenAndServe(":3000", handler)
```

`ctx.waitUntil(promise)` is honoured — the HTTP response ships
immediately while the executor drains pending promises. For multi-VM
setups, `workers.Prepare` runs tsgo's TS→JS emit once and
`workers.AttachPrepared` binds to each Runtime.

**Swap env.KV / env.DB for anything.** The built-in SQLite path is
built on `KVBackend` / `DBBackend` Go interfaces; implement them with
Redis, Postgres, DynamoDB, or an in-memory map:

```go
// type KVBackend interface { Get/Put/Delete/List ... }
// type DBBackend interface { Query/Exec ... }
// type DBRowsBackend interface { DBBackend; QueryRows ... } // optional
workers.Register(rt, "w.ts", src,
    workers.WithKVBackend(myRedisKV),
    workers.WithDBBackend(myPostgres),
)
```

A `DBBackend` that also has `QueryRows` (`DBRowsBackend`, as the SQLite
one does) returns each read's columns in order, so env.DB's rows keep
the order of the SELECT, as D1's do, and `raw()` works. With `Query`
alone a row's keys come sorted, and `raw()` throws.

**Invent your own bindings.** Anything a CF Workers binding does —
`env.QUEUE.send`, `env.EMAIL.send`, `env.R2.put`, `env.AI.run`,
`env.DURABLE.get` — is a few lines of Go. Register a callback with
`RegisterFunc`, inject a small JS facade via `WithExtraEnvJS`, and
handler code uses `env.FOO` naturally:

```go
rt.RegisterFunc("__env_email_send", func(args []any) (any, error) {
    // wire up SMTP / SendGrid / SES here
    return nil, myMailer.Send(opts)
})

handler, _ := workers.Register(rt, "w.ts", src,
    workers.WithExtraEnvJS(`
        globalThis.__extraEnvBindings = function(env) {
            env.EMAIL = { send: opts => __env_email_send(opts) };
        };
    `),
)
```

Full walkthrough with TypeScript types and the composition pattern
for stacking multiple bindings:
[`workers/BINDINGS.md`](workers/BINDINGS.md). Runnable example:
[`examples/workers/custom-binding/`](examples/workers/custom-binding/).

`workers.LoadRamuneTOML` parses the same `ramune.toml` schema the CLI
uses. The CLI-side wrapper is `ramune serve` (above).

### Multi-core Parallelism

Unlike Bun/Node (single-threaded), Ramune runs multiple JS VMs in parallel on separate OS threads:

```go
pool, _ := ramune.NewPool(4, ramune.NodeCompat())
defer pool.Close()

pool.Eval("Math.PI * 2")                        // round-robin to one VM
pool.Broadcast("globalThis.config = {debug: true}")  // run on every VM

// Multi-worker HTTP server
pool.ListenAndServe(":3000", `
    globalThis.__poolHandle = function(req) {
        return { status: 200, body: "Hello from worker!" };
    };
`)
```

Worker threads are also supported:

```js
const { Worker } = require('worker_threads');
const w = new Worker('./worker.js', { workerData: { n: 42 } });
w.on('message', msg => console.log(msg));
```

### Ramune APIs & Bun Compatibility

Ramune provides its own API namespace. `Bun.*` is available as an alias for backward compatibility with existing Bun code, though compatibility is partial and will be improved over time.

| API | Status |
|-----|--------|
| `Ramune.serve({port, fetch, websocket})` | Supported (Go net/http backend, see [Performance](#performance)) |
| `Ramune.file(path)` | Supported (text, json, exists, size) |
| `Ramune.write(path, data)` | Supported |
| `Ramune.password.hash/verify` | Supported (bcrypt) |
| `Ramune.sleep(ms)` | Supported |
| `Ramune.randomUUIDv7(encoding?, timestamp?)` | Supported (Bun's counter, encodings and errors) |
| `Ramune.plugin({setup})` | Supported (onLoad filters, virtual modules) |
| `Request` / `Response` | Polyfilled with ReadableStream body |
| `Ramune.build({entrypoints, outdir, ...})` | Supported (esbuild backend, minify, splitting, sourcemap) |
| `bun:sqlite` | Supported (transactions, WAL, prepared stmt cache, pure Go) |
| `Bun.*` | Alias for `Ramune.*` (partial Bun compatibility) |

### WebView (Desktop)

Open native desktop webview windows from JavaScript (macOS, Linux and Windows, via [glaze](https://github.com/crgimenes/glaze) + purego):

```go
// Windows must run on the main thread, so keep main on it.
func init() { runtime.LockOSThread() }

func main() {
    ramune.InitWebViewMain()
    rt, _ := ramune.New(ramune.NodeCompat())
    done := make(chan struct{})
    go func() {
        defer close(done)
        rt.Exec(`
            var wv = new Ramune.WebView({ title: "My App", width: 800, height: 600 });
            wv.navigate("https://example.com");
            // or: wv.setHtml("<h1>Hello</h1>");
        `)
        rt.RunEventLoop()
    }()
    ramune.DrainWebViewMain(done) // runs the window until done closes
}
```

API: `navigate(url)`, `setHtml(html)`, `eval(js)`, `setTitle(title)`, `setSize(w, h)`, `init(js)`, `destroy()`, `onclose(fn)`.

### WebView (Headless / Bun.WebView)

Headless browser automation via Chrome DevTools Protocol, compatible with [Bun.WebView](https://bun.sh/docs/api/webview):

```js
const wv = new Bun.WebView();
await wv.navigate("https://example.com");
console.log(await wv.evaluate("document.title")); // "Example Domain"
const screenshot = await wv.screenshot(); // PNG buffer
await wv.click(100, 200);
await wv.type("hello");
wv.close();
```

Requires Chrome or Chromium installed (set `CHROME_PATH` to override detection).

API: `navigate(url)`, `evaluate(expr)`, `screenshot(opts)`, `click(x, y)`, `type(text)`, `press(key)`, `scroll(dx, dy)`, `resize(w, h)`, `back()`, `forward()`, `reload()`, `cdp(method, params)`, `close()`.
Properties: `url`, `title` (follows the page's title as it changes) and `loading`.

### Console Output

`console` implements the Console Standard on both backends: all 19 operations (`log`, `info`, `debug`, `error`, `warn`, `assert`, `clear`, `count`, `countReset`, `dir`, `dirxml`, `group`, `groupCollapsed`, `groupEnd`, `table`, `time`, `timeLog`, `timeEnd` and `trace`) are available whether or not Node.js compatibility is enabled, with the `profile`, `profileEnd` and `timeStamp` that browsers and Node.js also have (they report to a profiler, which Ramune does not have, so they do nothing). With Node.js compatibility, the console also has Node's `Console` class (`new console.Console({ stdout, stderr })`, from Node's own lib/internal/console/constructor.js) and V8's `context` and `createTask`, in the order of Node's console, and like Node's it writes through `process.stdout` and `process.stderr` (or the streams `console._stdout` and `console._stderr` are set to), so replacing `process.stdout.write` captures its output, and publishes its calls to the `console.log`, `console.info`, `console.debug`, `console.warn` and `console.error` diagnostics channels. Objects are inspected with the same Node.js-compatible inspector as `util.inspect`, but a format string follows the Console Standard rather than `util.format`, so `console.log('%d', 42.5)` prints `42` and `console.log('%s', { a: 1 })` prints `[object Object]` where `util.format` gives `42.5` and `{ a: 1 }`. Inspected values are colored as Node.js colors them: when the output they go to (standard output, or standard error for `error`, `warn`, `trace` and `assert`) is a terminal with more than two colors, or when `FORCE_COLOR` asks for colors; without `FORCE_COLOR`, a non-empty `NO_COLOR` or `NODE_DISABLE_COLORS`, or `TERM=dumb`, turns colors off. A writer given to `WithStdout` or `WithStderr` counts as a terminal only when it is an `*os.File` on one, so output you capture has no colors unless `FORCE_COLOR` asks for them. `log` and the other stdout operations go to `os.Stdout` by default; `error`, `warn`, `trace` and `assert` go to `os.Stderr`. Use `WithStdout`/`WithStderr` to redirect:

```go
var buf bytes.Buffer
rt, _ := ramune.New(ramune.WithStdout(&buf))
rt.Exec(`console.log("captured")`)
fmt.Println(buf.String()) // "captured\n"
```

The remaining engine-dependent inspection differences are:

- JavaScriptCore does not expose a Promise's state through its public API, so a Promise inspects as `Promise { <unknown> }` there. Ekuma exposes the state and prints the fulfilled or rejected value.
- Neither backend exposes Proxy internals, so proxies inspect as their observable target and `util.types.isProxy` is always false.
- Map/Set iterator entries cannot be previewed. Iterators print `<items unknown>`, and inspection does not advance them.
- WeakMap/WeakSet entries cannot be previewed, including with `showHidden`; they print `<items unknown>`.
- Replacing an instance's prototype with null loses the original class constructor name, so Node's `[A: null prototype]` becomes `[Object: null prototype]`.
- Error stack frame text comes from the host engine and is not byte-identical to V8, although JavaScriptCore's native frame shape is converted to V8's shape before inspection.

The web platform's objects (`URL`, `URLSearchParams`, `Headers`, `Request`, `Response`, `FormData`, `Blob`, `File`, `AbortController`, `AbortSignal`, `Event`, `EventTarget`, `TextEncoder`, `TextDecoder`, the Web Streams, `TextEncoderStream`, `TextDecoderStream`, `CompressionStream`, `DecompressionStream`, `BroadcastChannel`, `CryptoKey`, and the performance entries and observers) print as in Node.js, through the same `util.inspect.custom` methods as Node's and undici's. Four differences remain: `Headers` show their names in lowercase, where Node.js keeps the case of each name's first header; a `PerformanceMark` or `PerformanceMeasure` shows the standard's `toJSON()` result, with `navigationId` and without `detail`; an `AbortSignal` or `Blob` nested deeper than `depth` prints as `AbortSignal {}` or `Blob {}` rather than `[AbortSignal]` or `[Blob]`; and an HMAC `CryptoKey`'s `algorithm` lists `hash` before `length`, and `Blob.prototype` lists `size` before `type`, in the standards' orders.

### GC Configuration

Ramune provides tunable GC settings for high-throughput HTTP servers:

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithGC(ramune.GCConfig{
    GCInterval: 2000,   // JSC: a full GC every N requests (default 0: none)
    GCPercent:  100,    // Go GC target % (GOGC)
}))
```

Ekuma's objects live on the Go heap, so Go's collector, which `GCPercent` tunes, collects them. JavaScriptCore collects as scripts allocate, and a Runtime that has been idle for a while (a second or more) collects too; `GCInterval` adds a full collection every N requests, trading CPU for a smaller JavaScript heap. For most use cases (CLI, scripting, SDK), defaults work fine.

### Permissions (Library API)

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(&ramune.Permissions{
        Read:      ramune.PermGranted,
        ReadPaths: []string{"/tmp", "/var/data"},
        Write:     ramune.PermDenied,
        Net:       ramune.PermDenied,
    }),
)
```

### In-process Sandbox for Untrusted JS (Ekuma + permissions)

For platforms that let customers upload JS code (persona 2 above), Ekuma (the default backend) + `SandboxPermissions()` + `WithResourceLimits` gives you a **layered sandbox in one process**, no Docker required:

```go
rt, err := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(ramune.SandboxPermissions()),   // deny all I/O by default
    ramune.WithResourceLimits(ramune.ResourceLimits{
        MaxExecutionTime: 5 * time.Second,                 // stop runaway scripts
    }),
)
```

This stacks three layers:

1. **No ambient I/O.** Ekuma is a JavaScript engine written in Go with no file, network or process APIs of its own. Scripts, and the WebAssembly modules they instantiate on wazero's interpreter (which generates no machine code), reach the host only through the Go functions Ramune registers.
2. **Permission-gated Go bridges.** Each of those functions (`fs.readFile`, `fetch`, `child_process.spawn`, etc.) checks `perms.CheckRead` / `CheckWrite` / `CheckNet` / `CheckRun` / `CheckEnv` on the Go side before doing anything. This gate is shared by both backends.
3. **Execution-time caps.** `ResourceLimits.MaxExecutionTime` stops the running script, WebAssembly included, at its next loop iteration or call once the runtime's time is up (counted from `New`), and the call returns an error wrapping `context.DeadlineExceeded`. For per-call deadlines, `EvalWithContext` stops the script when its context ends. A runtime whose script was stopped is over: later calls fail with `ErrAlreadyClosed`, so close it and make a new one. Deep recursion throws a catchable `RangeError` instead of crashing the process.

For comparison:
- **JSC** honors permissions (layer 2) and suits trusted-by-default scenarios, but it ignores `ResourceLimits`, and `EvalWithContext` cannot stop a script that is already running. JSC has a JIT with RWX pages that's generally well-audited but a larger attack surface.
- **Docker Sandbox** (`SandboxRuntime`, below) is an outer OS-level layer on top of all of this — use it when you need kernel-level isolation (namespaces, cgroups, seccomp), a memory cap, or when you're about to run a binary you don't control.

Known gaps:
- No memory cap. `MaxMemoryBytes`, `MaxStackBytes` and `GCThresholdBytes` are ignored, so a script can allocate until the process runs out of memory. Run hostile code in its own process under OS limits (cgroups, the Docker Sandbox) when that matters.
- Ekuma runs in your process and shares its Go heap: there is no memory boundary between the engine and your program, unlike a WebAssembly sandbox.
- Paths are checked, then opened: a script that swaps a symbolic link between Ramune's check and the system call that follows (from a worker thread or with asynchronous fs calls) can reach a file outside the allowed paths. Run hostile code in the Docker Sandbox, whose container is the boundary.
- Multi-tenant fairness across workers in a `RuntimePool` is best-effort — one tenant can starve others if they burn CPU, since workers aren't preempted.

### Docker Sandbox (Library API)

Execute untrusted JS in Docker containers with Go function passthrough:

```go
rt := ramune.NewSandboxRuntime(ramune.NodeCompat())

// Go functions are available inside the container
rt.RegisterFunc("multiply", func(args []any) (any, error) {
    return args[0].(float64) * args[1].(float64), nil
})

// Must be called first — handles re-exec as sandbox worker
if ramune.HandleSandboxWorker(rt) {
    return
}

result, err := rt.SandboxRun("script.js", ramune.SandboxConfig{
    Image:     "ubuntu:24.04",
    MemoryMB:  512,
    NoNetwork: true,
    Timeout:   30 * time.Second,
})
fmt.Println(result.Stdout)
```

`SandboxEval` evaluates code strings instead of files. `SandboxAvailable()` checks if Docker is reachable.

### Docker API (dockerode)

Access Docker from JavaScript via the `DockerModule()` option:

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.DockerModule())
```

```js
const Docker = require('dockerode');
const docker = new Docker();
await docker.ping();

const container = await docker.createContainer({ Image: 'alpine:latest', Cmd: ['echo', 'hello'] });
await container.start();
const { StatusCode } = await container.wait();
```

Supports: `ping`, `pull`, `createContainer`, `start/stop/remove/wait/inspect/logs`, `createNetwork/removeNetwork`.

## Performance

**TL;DR.** Ramune's primary competition is `goja` / `otto` (Go-embedded JS runtimes) and "no tool at all" (self-hosting Workers-style handlers). Ekuma, the default, is a pure-Go build that is still about 5× faster than goja and scales 3.1× across 6 workers; pick JSC (`-tags jsc`) for raw single-worker throughput (JIT, 66× faster than goja on CPU-bound code). Both share the same Ramune API.

### vs Go-embedded JS runtimes (primary comparison)

Absolute ms per workload, lower is better. Apple M4 Max. Reproduce with `make bench-go` (JSC); for the Ekuma column, `go test -run '^$' -bench '_Ramune$' -benchtime 3s ./bench/`.

| Test | Ramune (JSC+JIT) | Ramune (Ekuma) | goja | otto |
|------|-----------------|----------------|------|------|
| Fibonacci(35) | **30 ms** | 388 ms | 2,010 ms | 23,829 ms |
| JSON 10K objects | **0.72 ms** | 2.05 ms | 9.9 ms | 21.8 ms |

JSC with JIT is the fastest Go-embedded JS runtime by 1-2 orders of magnitude on CPU-heavy code. Ekuma, a bytecode interpreter written in Go, is 5.2× faster than goja on Fibonacci(35) and 4.8× on JSON. otto is an order of magnitude slower across the board.

### Multi-Runtime Pool (Ramune's differentiator)

Ramune runs N JS VMs in parallel on separate OS threads within one process. Bun and Node are single-threaded; their equivalents (`cluster`, `worker_threads`) require separate processes or message passing.

Apple M4 Max, `bench/pool/pool_bench.go` (JSON generate/filter/map handler, 200 objects per request, `wrk -t4 -c100 -d10s`), median of 3 runs per backend. Reproduce with `go build [-tags jsc] -o pool bench/pool/pool_bench.go && ./pool 6`.

#### JSC (`-tags jsc`)

| Workers | req/s | Scaling |
|---------|-------|---------|
| 1 | 44,273 | 1.0x |
| 2 | 52,624 | 1.19x |
| 3 | 56,309 | 1.27x |
| 4 | 57,674 | 1.30x |
| 5 | 58,709 | 1.33x |
| 6 | 59,420 | 1.34x |

JSC wins on absolute throughput thanks to the JIT. Multi-worker scaling is shallow but monotonic — the single-worker JIT throughput is already close to saturating what the handler can generate, so additional workers add modest headroom (~34% over 1-worker at 6 workers). For latency-sensitive workloads, 1-3 workers is usually optimal; past 3 workers the curve is close to flat.

#### Ekuma (default)

| Workers | req/s | Scaling |
|---------|-------|---------|
| 1 | 14,833 | 1.0x |
| 2 | 25,873 | 1.74x |
| 3 | 33,762 | 2.28x |
| 4 | 39,336 | 2.65x |
| 5 | 43,336 | 2.92x |
| 6 | 46,062 | 3.11x |

Monotonic out to 6 workers and still climbing. At 1 worker Ekuma serves a third of JSC's throughput; at 6 workers, 78%.

**Backend selection by shape.** JSC wins on absolute throughput at every worker count (~44k single-worker, ~59k at 6 workers). Ekuma scales better (3.11× at 6 workers) and closes most of the gap as workers are added, with no system library and no cgo.

### vs Bun / Node.js (single-process, secondary)

Not Ramune's primary framing — Ramune's value lives in embedding and multi-core scaling, not raw CLI speed. But for readers evaluating CLI use anyway, here are the numbers on Apple M4 Max with JSC+JIT (`-tags jsc`); run `make bench` for numbers on your machine.

| Workload | Ramune vs Node.js | Ramune vs Bun |
|---|---|---|
| Hello World startup | ~1.1x faster | ~2.3x slower |
| Fibonacci(35) CPU | ~1.3x faster | ~1.2x slower |
| JSON 10K objects | ~1.2x faster | ~2x slower |
| Crypto SHA256 x1000 | comparable | ~2x slower |
| File I/O x100 | comparable | ~1.7x slower |
| HTTP req/s (single) | ~equal | ~1.2x slower |

Ramune is Node-equivalent on HTTP and faster on CPU-fib. Bun is faster on most axes but the gap has narrowed from ~1.7× to ~1.2× on single-process HTTP. If raw single-process throughput is all you need, Bun is still the right answer. If you need Go embedding, multi-core scaling in one process, or self-hosted Workers, those aren't offered by Bun or Node and that's where Ramune's value lives.

#### Ekuma backend (no JIT, pure Go)

| Workload (Apple M4 Max) | Ekuma | Ratio vs JSC |
|---|---|---|
| Fibonacci(35) | 388 ms | ~13x slower |
| JSON 10K objects | 2.05 ms | ~2.8x slower |

Ekuma is a bytecode interpreter, so CPU-bound JS is materially slower than JSC's JIT; JSON-heavy work narrows the gap. Best for zero-dependency deployments (`FROM scratch` Docker, Windows-native) and for multi-worker servers, where it scales better than JSC.

### JIT Setup

On macOS, JavaScriptCore's JIT requires a code signing entitlement, so a `ramune` built with `-tags jsc` needs signing:

```bash
# After go install -tags jsc:
ramune setup-jit

# Or when building from source (./ramune-jsc):
make build-cli-jsc
```

Linux does not need JIT setup, and Ekuma has no JIT.


## Node.js Compatibility

| Module | Coverage | | Module | Coverage |
|--------|----------|-|--------|----------|
| path | 100% (Node's own lib/path.js: posix, win32, matchesGlob) | | zlib | 90% (Node's own lib/zlib.js over a Go translation of zlib 1.4; Brotli without custom dictionaries; no zstd, no ZIP API) |
| fs | 95% (Node's own lib/fs.js and fs/promises over a Go translation of libuv's file system on macOS and Linux; fs.watch over kqueue or inotify; openAsBlob reads the file at once; Windows has a smaller implementation) | | os | 95% (Node's own lib/os.js over translations of libuv 1.52.1: memory, CPUs, interfaces, load average, user database, priorities and parallelism on macOS and Linux; on Windows, userInfo, networkInterfaces and priorities as Node's; os.constants as Node's) |
| child_process | 90% (exec, execFile, spawnSync, execSync and execFileSync are Node's; options.stdio is Node's: pipe, ignore, inherit, descriptor numbers and streams with a descriptor, but no 'ipc' (no fork), and spawn has no pipe past the first three; the environment, options.env or process.env, and the lookup of a command in its PATH are Node's; kill sends a signal, and exit and close report the one that ended the process) | | events | 95% (Node's own lib/events.js) |
| crypto | 90% (Node's own lib/crypto.js and internal/crypto: hashes, HMAC, randomness, KDFs, symmetric ciphers/AEAD, KeyObjects, key generation, signatures, RSA encryption, DH/ECDH, KEM encapsulation and async jobs on the libuv-style pool; WebCrypto is Ramune's own implementation; missing: X.509 certificates, parsePKCS12, and algorithms Go does not implement (Ed448, X448, SLH-DSA, secp256k1, brainpool curves)) | | url | 95% (Node's own lib/url.js over Ramune's WHATWG URL) |
| stream | 95% (Node's own lib/stream.js and internal streams) | | Buffer | 99% (Node's own lib/buffer.js and string_decoder) |
| http/https | http 95% (Node's own lib/http.js, _http_* and internal/http over a port of node_http_parser.cc and a Go translation of llhttp 9.4.4, on Node's net, macOS and Linux: Server, ServerResponse and ClientRequest, keep-alive agents, pipelining, upgrade and CONNECT, 1xx responses, trailers, header and request timeouts; Windows keeps the earlier implementation); https 80% (request, get and createServer over Go's net/http) | | assert | 95% (Node's own lib/assert.js and assert/strict; the message of a failed assert.ok shows the source of the call in the modules the loader compiles, after the CommonJS compile for ES modules and TypeScript; not in eval code) |
| http2 | 75% (connect, createServer, trailers, multiplexing) | | dns | 95% (Node's own lib/dns.js and dns/promises over ports of cares_wrap and c-ares 1.34.9's query engine: lookup and lookupService through the system's getaddrinfo/getnameinfo, Resolver, setServers/getServers, every resolve type with TTLs, TCP fallback, cancellation) |
| net/tls | net 90% (Node's own lib/net.js over ports of stream_wrap, tcp_wrap and pipe_wrap and a Go translation of libuv 1.52.1's Unix streams, macOS and Linux: backpressure, half-open sockets, unix domain sockets, onread user buffers, autoSelectFamily, BlockList and SocketAddress; no IPC pipes; Windows keeps the earlier implementation); tls 70% (connect, createServer) | | readline | 95% (Node's own lib/readline.js and readline/promises) |
| worker_threads | 90% (Node's Worker and MessagePort API, env option and SHARE_ENV, structured clone, SharedArrayBuffer, Atomics.waitAsync, worker_threads.locks; terminate() stops busy workers; no resource limits) | | querystring | 100% (Node's own lib/querystring.js) |
| vm | 70% | | perf_hooks | basic |
| timers | 95% (Timeout and Immediate objects: ref/unref, hasRef, refresh, close, Symbol.dispose; the event loop runs in libuv's phases, as Node's: timers, I/O, immediates, close callbacks) | | timers/promises | 95% (setTimeout, setImmediate, setInterval async iterator, scheduler, AbortSignal) |
| util | 95% (Node's own lib/util.js: inspect, isDeepStrictEqual, parseArgs, MIMEType, parseEnv, styleText, diff, debounce, throttle, getCallSites; no setTraceSigInt) | | process | 92% (Node's per-thread process methods: hrtime, cpuUsage, threadCpuUsage, resourceUsage, memoryUsage over the engines' heap statistics (JavaScriptCore counts its heap's objects for them: about 20 ms per million objects, while memoryUsage.rss() stays cheap), execve, loadEnvFile, abort by SIGABRT, debugProcess, ppid, title, credentials and worker-only unavailable operations; stdin as Node makes it, signal events and process.kill, exit events, env, cwd, chdir and umask as Node's, monotonic hrtime; no report, inspector or addons) |
| dgram | 70% (UDP) | | async_hooks | basic (AsyncLocalStorage) |
| tty | 85% (isatty; ReadStream with setRawMode, in libuv's raw and io modes, restored when the stream closes or the program ends; WriteStream with Node's getColorDepth and hasColors) | | module | Node's Module class and CommonJS loader: require and import() load through Module._load, _resolveFilename, _extensions, wrap and _compile, which scripts can replace (as pirates, module-alias and require-in-the-middle do); builtinModules, createRequire, findPackageJSON, require.main; resolution as Node's loaders do it (exports, imports, conditions, patterns, symbolic links); ESM-to-CJS for require; import() names a CommonJS module's exports as Node's lexer (merve, translated to Go) finds them; no registerHooks or source map API |
| diagnostics_channel | 95% (Node's own lib/diagnostics_channel.js; no native channels) | | punycode | 100% (Node's own lib/punycode.js) |
| console | 95% (Node's own Console class; the global console formats as the Console Standard says, and writes through process.stdout, publishes to diagnostics channels and decides on colors as Node's; console.table of a Map or Set iterator does not list its entries) | | | |

### Stream Classes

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

### HTTP/2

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

Supports `http2.connect()`, `createServer()`, `createSecureServer()`, stream multiplexing, trailers (for gRPC), and `http2.constants`.

## Web Platform APIs

Ramune implements the [WinterTC Minimum Common Web API](https://min-common-api.proposal.wintertc.org/) (ECMA-429), the standard API surface shared across non-browser JS runtimes (Deno, Cloudflare Workers, Bun, Node.js). The implementation is Go-side, so the Web API surface is consistent across both backends (JSC and Ekuma), and the APIs below behave identically on both. `WebAssembly` is JavaScriptCore's own on JSC and runs on wazero's interpreter on Ekuma.

| API | Status |
|-----|--------|
| `fetch` / `Headers` / `Request` / `Response` | Supported (Go net/http backend; a response body is a byte stream the network fills as the script reads it; removes gzip, deflate and brotli content codings, not zstd; refuses the Fetch Standard's bad ports, as `WebSocket` does; network errors are Node's `TypeError('fetch failed')` with undici's causes, a request follows at most 20 redirects, and undici's timeouts apply: 10 s to connect, 300 s for the response's head and between body data) |
| `ReadableStream` / `WritableStream` / `TransformStream` | Supported (pipeTo, pipeThrough, tee, BYOB, async iterator) |
| `ReadableStreamBYOBReader` / `ReadableByteStreamController` | Supported |
| `CompressionStream` / `DecompressionStream` | Supported (gzip, deflate, deflate-raw, brotli) |
| `TextEncoder` / `TextDecoder` | Supported (UTF-8 encoding; decoding in every Encoding Standard encoding) |
| `TextEncoderStream` / `TextDecoderStream` | Supported |
| `crypto.subtle` | Supported (digest, sign/verify, encrypt/decrypt, importKey/exportKey, deriveBits/deriveKey, wrapKey/unwrapKey), with the [Modern Algorithms](https://wicg.github.io/webcrypto-modern-algos/) draft's encapsulate/decapsulate, getPublicKey, `SubtleCrypto.supports()` and algorithms: ML-KEM-512, ML-KEM-768 and ML-KEM-1024, ML-DSA, the hybrid KEMs, AES-OCB, ChaCha20-Poly1305, SHA-3 (also as the hash of HMAC, RSA, ECDSA, HKDF and PBKDF2), cSHAKE, TurboSHAKE, KangarooTwelve, KMAC and Argon2. Not Ed448 or X448, which Go does not implement |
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
| `connect` (WinterTC Sockets API) | Supported under `NodeCompat()`, exported by `ramune:sockets` and `cloudflare:sockets`, which are the same module object, through require, import() and static imports (TCP as byte streams; `secureTransport` off/on/starttls, `startTls()` upgrading a plaintext socket to a TLS one over the same connection; `allowHalfOpen`; `opened`'s SocketInfo carries the connection's actual remote and local endpoints and the negotiated ALPN) |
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

### Location and origin

A runtime has no URL of its own: its origin is opaque (it serializes as `"null"`), and `fetch()` and `Request` throw a `TypeError` for a relative URL. `ramune.WithLocation(url)` in Go, or `--location <url>` for `ramune run` and `ramune repl`, gives it one, as Deno's `--location` does. The URL must be an absolute `http` or `https` URL.

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithLocation("https://example.com/app/"))
rt.Eval(`location.origin`)              // "https://example.com"
rt.Eval(`new Request("api/items").url`) // "https://example.com/app/api/items"
```

- `globalThis.location` is a read-only `WorkerLocation`, as in a web worker.
- `fetch()`, `Request`, `Response.redirect()` and `new WebSocket()` resolve relative URLs against it.
- Its origin is the origin of `URL.createObjectURL()`'s `blob:` URLs and of `BroadcastChannel` messages.

### WPT Conformance

Ramune's Web API implementations are validated against the [Web Platform Tests](https://github.com/web-platform-tests/wpt) (WPT) suite:

```bash
make test-wpt   # run WPT conformance tests
```

The runner loads each `.any.js` test of the categories below (`.https` and idlharness tests included) in a runtime with WinterTC and Node.js APIs, and counts every subtest: one that fails to load, or never finishes, counts as failed. The numbers are for Ekuma, the default backend; JavaScriptCore passes 59451 of 62736 (94.8%). Ekuma fails the compression, scripting and WebAssembly tests that need a shared WebAssembly memory, more WebAssembly tests (JS string builtins, JS promise integration, exception handling's `Tag` and `Exception`, resizable buffers, and imports with an empty module name, which wazero rejects), and the one that needs an immutable global prototype, all of which JavaScriptCore passes, and passes seven subtests that JavaScriptCore fails. Three tests of WebAssembly's garbage collection proposal run no assertions on Ekuma and are not counted.

Most of the remaining failures fall into a few groups:

- WebCrypto algorithms that Go does not implement: Ed448 and X448 (1836 WebCryptoAPI subtests).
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
| WebCryptoAPI | 33486 | 35327 | 94.8% |
| websockets | 233 | 308 | 75.6% |
| **Total** | **59324** | **62694** | **94.6%** |

WPT checkout is required (`test/wpt/`). See `make test-wpt` output for setup instructions.

### File-based `require()` with ESM Support

`require()` loads files from the filesystem with automatic ESM-to-CJS conversion:

```js
const { hello } = require('./lib.mjs');     // ESM -> CJS transform
const data = require('./config.json');       // JSON parsing
const utils = require('./utils.ts');         // TypeScript stripping
const pkg = require('some-package');         // node_modules resolution
```

ESM detection: `.mjs` extension, `package.json` `"type": "module"`, `import`/`export` keywords, or `import.meta`; `.cjs` and `.cts` files are CommonJS. TypeScript ESM files (`.ts` with `import`/`export`) are processed in a single tsgo emit pass that strips types and converts ESM to CommonJS in one shot. Modules are cached by resolved absolute path, except that, as in Node, an ES module imported by a URL with a query or a fragment (``import(`./mod.mjs?t=${Date.now()}`)``) is a module of its own. Each CommonJS module has its own `require`, which resolves relative paths from the module's directory.

As in Node.js, an ES module has no `require`, `module`, `exports`, `__filename` or `__dirname`: `typeof require` is `"undefined"`, and calling `require()` throws a `ReferenceError`. A module may declare variables of these names itself. Use `import.meta.filename` and `import.meta.dirname`, or `module.createRequire(import.meta.url)` for a `require`.

Modules resolve as in Node.js: `require` and `require.resolve` follow Node's CommonJS loader (`"main"`, `"exports"` and `"imports"` with their conditions and patterns, self-references, symbolic links resolved to real paths, `NODE_PATH` and the global folders, `require.resolve`'s `paths` option), and `import()` runs Node's own ESM resolver. Ramune cannot load addons: as with Node's `--no-addons`, the `node-addons` condition is off and a `.node` file fails with `ERR_DLOPEN_DISABLED`. Where Node's ESM resolution finds no file, `import()` and static imports also try what `require` tries: extensions and directory indexes.

`import()` works in CommonJS modules and scripts too. The namespace of a CommonJS module has the named exports Node gives it: the names Node's lexer finds in the module's source (`exports.x = ...`, `Object.defineProperty(exports, ...)`, `module.exports = { ... }`, and the re-exports TypeScript, Babel and esbuild emit), with Ramune running a Go translation of the same lexer.

An ES module's `import.meta` is the object Node gives it: `url`, `filename`, `dirname`, `main` (true for the program's entry) and `resolve()`. `import()` and static imports also load the modules of `data:` URLs (JavaScript and JSON), as Node's loader does.

The program's ES module entry and the ES modules that `import()` and `require` load link as Node links them: the modules they import, at any depth, are resolved, their import attributes checked (a JSON module needs `with { type: 'json' }`) and their sources parsed before any of them runs. Then each module runs after the modules it imports, in order, and a module with top-level await holds up only the modules that import it. `require` does not take an ES module with top-level await anywhere in its graph (`ERR_REQUIRE_ASYNC_MODULE`).

## TypeScript-to-Go Transpiler

Ramune ships a built-in TypeScript-to-Go transpiler that converts TS source to idiomatic Go: `number` → `float64`, classes → structs with methods, `Promise<T>` → `*promise.Promise[T]`, generics, enums, discriminated unions. A `go:` prefix lets you import any Go package from TypeScript. Two integration paths with different maturity profiles:

- `ramune compile --hybrid app.ts` — soundness-gated auto-extraction: the picker walks the app and extracts only functions / pure classes whose signature and body are statically provable to behave identically in Go; everything else stays on the JS floor. The extracted Go never needs hand-fixes. See [Automatic Native Extraction](#automatic-native-extraction---hybrid) above.
- `ramune compile --native file.ts` (experimental) — transpile a designated TS file wholesale and expose it as a `require('native:name')` module. Wider per-function surface (generics, inheritance) but may need hand-fixes for complex patterns.

## Known Limitations

- **N-API / Native addons**: Not supported. Packages that require `.node` native binaries (e.g., `bcrypt`, `sharp`, `better-sqlite3`) will not work. Use pure JS alternatives instead.
- **HTTP self-fetch**: Ramune.serve() handlers cannot fetch their own server (same JS context deadlock).
- **Windows**: no JSC backend; Windows builds run on Ekuma, the default.
- **Multi-worker scaling (JSC)**: Scaling flattens around 3-4 workers on macOS due to JSC JIT contention and purego FFI overhead. Linux (libjavascriptcoregtk) may differ.
- **Ekuma backend**: No JIT, so CPU-bound JS is slower than JSC (see [Performance](#ekuma-backend-no-jit-pure-go)). `Intl` comes from Ekuma's `intl` package, with the data of every CLDR locale; it adds about 9 MB to a binary, and `-tags nointl` leaves it out (`Intl` is then undefined). `WebAssembly` runs on wazero's interpreter, tens of times slower than on JSC, and has neither shared memories nor `Memory.prototype.toResizableBuffer()`, which need buffers that share the module's memory and Ekuma cannot make. `ResourceLimits` enforces `MaxExecutionTime` only; memory, stack and GC limits are ignored. V8's stack trace API (`Error.captureStackTrace`, `Error.stackTraceLimit`, `Error.prepareStackTrace` with CallSite objects) works over Ekuma's traces, which hold at most 16 calls; `captureStackTrace` matches a `constructorOpt` that is not a constructor by its name, and a CallSite has no `getThis`, `getFunction` or eval origin.
- **Worker termination on JavaScriptCore before 2.52**: Ramune stops a worker through JavaScriptCore's execution time limit, which counts one script execution at a time, and WebKitGTK and WPE before 2.52 (Ubuntu 22.04's `libjavascriptcoregtk-4.0` 2.50, for one) run each microtask as an execution of its own. So `worker.terminate()` does not stop a worker that loops in microtasks only, such as a recursive `queueMicrotask` or promise chain, until a single microtask runs for 20 ms of CPU time, and `Runtime.Close()` waits for that worker. A loop inside one function stops as it does elsewhere.
- **Native module instance lifecycle**: Struct instances returned to JS are not automatically freed when the JS object is garbage collected. Instances are cleaned up when `Runtime.Close()` is called. For long-running servers creating many short-lived struct instances, this may cause increased memory usage.

## Requirements

| | Ekuma backend (default) | JSC backend (`-tags jsc`) |
|---|---|---|
| **Go** | 1.27.1+ | 1.27.1+ |
| **Platforms** | macOS, Linux, Windows | macOS, Linux |
| **System deps** | None | macOS: none. Linux: `apt install libjavascriptcoregtk-4.1-dev` |

All tools are built in — no external dependencies needed for `check`, `fmt`, `lint`, or TypeScript transpilation. npm packages are fetched directly from the npm registry — no npm or bun CLI required.

## Developing Ramune

Make targets for working on Ramune itself (contributor setup):

```bash
make ci            # fmt + build + vet + test (Ekuma)
make test-jsc      # the tests on JavaScriptCore (-tags jsc)
make test-wpt      # WPT conformance tests (requires test/wpt checkout)
make build-cli     # build ./ramune (Ekuma)
make build-cli-jsc # build ./ramune-jsc (JavaScriptCore, with the JIT entitlement on macOS)
make bench         # CLI benchmarks vs Bun/Node (hyperfine + wrk), on ramune-jsc
make bench-go      # compare vs goja / otto (Go-embedded runtimes)
make sync        # sync typescript-go & rslint from submodules
```

## About the name

Named after [Ramune](https://en.wikipedia.org/wiki/Ramune), a Japanese carbonated soft drink served in a Codd-neck bottle — the one with the marble you have to press down into the neck to open. Hoping for the same "fizz" inside a Go binary.

## Related Projects

- **Chinotto** — Self-host platform built on Ramune's env framework. A single Go binary that runs `export default { fetch, scheduled }` modules with KV / SQL / blob / durable-workflow / cron bindings. Chinotto plugs concrete backends (Pebble KV, filesystem blob, Romancy durable workflows) into Ramune's `KVBackend` / `BlobBackend` / scheduled-handler interfaces and wraps the result with a daemon (HTTP router, sandbox subprocess, TOML manifest, ops CLI).
- **[Soda](https://github.com/i2y/soda)** — A drop-in Ramune-backed replacement for PocketBase's JSVM plugin. Lets PocketBase hooks be written as Workers-style `export default { fetch }` modules.
- **[Dark](https://github.com/i2y/dark)** — Go SSR web framework (Preact/React templates, htmx, Islands hydration) built on `net/http`. Uses Ramune internally for SSR, and ships as a native desktop app via WebView with Go↔JS bindings.

## License

MIT

### Third-Party Licenses

Ramune includes code from the following projects:

| Project | License | Usage | Inclusion |
|---------|---------|-------|-----------|
| [microsoft/typescript-go](https://github.com/microsoft/typescript-go) | Apache-2.0 | Type checker, formatter, and TypeScript→JavaScript transpiler (TypeScript 7.0, `typescript/v7.0.2`) | Source copy (`internal/tsgo/`) |
| [web-infra-dev/rslint](https://github.com/web-infra-dev/rslint) | MIT | Linter | Source copy (`internal/rslint/`) |
| [hajimehoshi/ekuma](https://github.com/hajimehoshi/ekuma) | 0BSD; its Unicode data is under the Unicode License v3 | Ekuma backend (the default) | Go module dependency |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) | BSD-3-Clause | Pure-Go SQLite for `bun:sqlite` and the Workers-style `env.DB` default | Go module dependency |
| [evanw/esbuild](https://github.com/evanw/esbuild) | MIT | Bundling (`ramune build`, `Ramune.build`, `ramune compile`, npm-dep cache); TS→JS emit moved to typescript-go | Go module dependency |

License texts for source-copied projects are in `internal/tsgo/LICENSE`, `internal/rslint/LICENSE`, and `internal/rslint/tsgo_pinned/LICENSE` (a separate tsgo copy pinned to rslint's version for its shim bindings).

Binaries built on Ekuma, the default backend (without `-tags jsc`), embed Unicode data and must ship its license notice; Windows builds also need the CLDR time zone notice, and builds with `Intl` (all but `-tags nointl`) the notices of its locale, collation, calendar and word break data. Binaries that link purego need its notice too. `scripts/ekuma-notices.sh <goos> [tags]` prints them from the Ekuma module in use, and the release archives carry them as `THIRD_PARTY_NOTICES`.

The Ramune logo includes the Go Gopher, originally designed by [Renée French](https://reneefrench.blogspot.com/), licensed under [Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/).

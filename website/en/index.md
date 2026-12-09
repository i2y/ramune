<div class="ramune-hero" markdown>
<div class="ramune-hero__text" markdown>
# Ramune
<p class="ramune-hero__tagline">A JS/TS runtime with soundness-gated AOT native compilation.</p>

Embed it in a Go program, self-host Workers-style handlers on your own machines, or run TypeScript from the command line. Two engines sit behind one API: pure-Go Ekuma by default, and JavaScriptCore with its JIT when you want the speed.

[Install](install.md){ .md-button .md-button--primary } [Quick start](quickstart.md){ .md-button }
</div>
<div class="ramune-hero__art"><img src="assets/gopher.png" alt="The Go gopher drinking a bottle of Ramune"></div>
</div>

## What you can do with it

<div class="grid cards" markdown>

-   :material-language-go:{ .lg .middle } __Embed in Go__

    ---

    Add a JavaScript engine to a Go program with one import. Scripts call your Go functions, and Go calls theirs. No cgo, no shared library.

    [:octicons-arrow-right-24: Embed a runtime](go/embed.md)

-   :material-shield-lock-outline:{ .lg .middle } __Run your customers' code safely__

    ---

    Deny all I/O by default, allow it path by path and host by host, and cap how long a script may run.

    [:octicons-arrow-right-24: Run untrusted code safely](go/security.md)

-   :material-server-network:{ .lg .middle } __Self-host Workers-style handlers__

    ---

    Serve `export default { fetch }` modules on your own server, with `env.KV`, `env.DB`, `env.SECRETS` and `ctx.waitUntil`.

    [:octicons-arrow-right-24: Serve Workers-style handlers](cli/serve.md) · [Web apps with Hono](apps/web.md)

-   :material-lightning-bolt:{ .lg .middle } __Compile hot functions to native Go__

    ---

    `ramune compile --hybrid` turns the typed functions it can prove equivalent into Go. Everything else keeps running as JavaScript.

    [:octicons-arrow-right-24: Hybrid AOT](aot/hybrid.md)

-   :material-console:{ .lg .middle } __One CLI for TypeScript__

    ---

    Run, test, type-check, format, lint and compile TypeScript with one tool. The TypeScript 7.0 compiler, a linter and a bundler are built in.

    [:octicons-arrow-right-24: Run scripts](cli/run.md)

-   :material-monitor-dashboard:{ .lg .middle } __Build terminal UIs and WebView apps__

    ---

    Write terminal UIs in TSX on the Charm stack, or open native WebView windows from JavaScript.

    [:octicons-arrow-right-24: Terminal UIs](apps/tui.md) · [WebView windows](apps/webview.md)

-   :fontawesome-brands-node-js:{ .lg .middle } __Node.js compatibility__

    ---

    `require`, `import`, npm packages and Node's own `lib/*.js` for modules such as `buffer`, `events`, `fs`, `http`, `net`, `stream` and `zlib`.

    [:octicons-arrow-right-24: Node.js compatibility](reference/node.md)

-   :material-cpu-64-bit:{ .lg .middle } __Use every core__

    ---

    `RuntimePool` runs several JavaScript VMs in parallel inside one process and spreads HTTP requests across them.

    [:octicons-arrow-right-24: Use every core](go/pool.md)

</div>

## See it in action

=== "Go"

    ```go title="main.go"
    rt, err := ramune.New()
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    // JavaScript can now call this Go function.
    rt.RegisterFunc("shout", func(args []any) (any, error) {
        return strings.ToUpper(args[0].(string)) + "!", nil
    })

    val, _ := rt.Eval(`shout("hello from JavaScript")`)
    fmt.Println(val.String()) // HELLO FROM JAVASCRIPT!
    ```

    Any Go library becomes reachable from JavaScript: database drivers, gRPC clients, image processing. See [Embed a runtime](go/embed.md).

=== "TypeScript"

    ```ts title="worker.ts"
    // A Workers-style handler, self-hosted
    export default {
      async fetch(request, env, ctx) {
        const user = await env.DB.prepare("SELECT * FROM users WHERE id = ?")
          .bind(request.headers.get("x-user-id")).first();
        return Response.json(user);
      },
    };
    ```

    `env.DB` is a SQLite database by default; swap it for Postgres or anything else from Go. See [Serve Workers-style handlers](cli/serve.md).

=== "CLI"

    ```bash
    ramune serve worker.ts           # serve the handler on :3000
    ramune run app.ts                # run TypeScript
    ramune test                      # run your tests
    ramune compile -o app app.ts     # one binary: your code plus the runtime
    ```

    See the [Quick start](quickstart.md).

## Who Ramune is for

**You are building a Go service and want users to script it in JavaScript or TypeScript.**
Until now the choices were [goja](https://github.com/dop251/goja) (ES2017-ish) and [otto](https://github.com/robertkrimen/otto) (an order of magnitude slower). Ramune's default engine, Ekuma, is pure Go: no cgo, no shared library, every Go target including Windows. It runs modern JavaScript (nearly all of ES2026) and is about 5× faster than goja on our CPU and JSON benchmarks. Build with `-tags jsc` to get JavaScriptCore's JIT for CPU-bound code; the API stays the same. Call any Go library from JS with `RegisterFunc`, or expose typed Go functions as `require()`-able modules with `NativeModuleFromFuncs`.
[:octicons-arrow-right-24: Embed a runtime](go/embed.md)

**You run a platform where customers upload code.**
Ramune is a substrate you own for this, in the shape of Cloudflare Workers for Platforms or Deno Subhosting, but running in your process on your hardware. `RuntimePool` gives each process several independent VMs. `SandboxPermissions()` denies I/O by default, Go bridges check permissions before they act, and `WithResourceLimits` caps execution time on Ekuma. `KVBackend` and `DBBackend` decide what `env.*` each tenant can reach.
[:octicons-arrow-right-24: Run untrusted code safely](go/security.md)

**You like the Cloudflare Workers model but want no lock-in, or need to run air-gapped.**
Your `export default { fetch }` handlers run on your VM or bare metal with `ramune serve worker.ts`: no Wrangler, no Node. `env.KV` and `env.DB` are Go interfaces, so Redis, Postgres or DynamoDB can sit behind them. Only the handler shape is shared: Durable Objects, R2 and other Cloudflare-specific bindings are not built in, though you can add your own.
[:octicons-arrow-right-24: Serve Workers-style handlers](cli/serve.md)

**You want to run JS/TS from the command line.**
Bun and Deno are faster for pure CLI use, and that is not Ramune's main battlefield. Still, Ramune ships `run`, `test`, `check`, `fmt`, `lint`, `repl` and `compile` with tsgo, rslint and esbuild built in, and holds its own: on an Apple M4 Max, its JavaScriptCore build matches Node on HTTP throughput and is 1.3× faster than Node on CPU-bound Fibonacci.
[:octicons-arrow-right-24: Quick start](quickstart.md)

**You don't know Go.**
You don't need to. Each release has prebuilt binaries for macOS, Linux and Windows. They serve Workers handlers and run, test, type-check, format and lint TypeScript, and the REPL works too. Only embedding Ramune in a Go program, custom build tags and `ramune compile` (which builds a Go program) need the Go toolchain.
[:octicons-arrow-right-24: Install a prebuilt binary](install.md#install-a-prebuilt-binary)

## Two engines, one API

Pick the engine at build time; your code and the Go API stay the same.

| | Ekuma (default) | JavaScriptCore |
|---|---|---|
| Select it with | The default build, no tag | `-tags jsc` |
| Engine | [Ekuma](https://github.com/hajimehoshi/ekuma), a bytecode interpreter written in Go | Apple's JavaScriptCore, loaded with [purego](https://github.com/ebitengine/purego) |
| JIT | No | Yes |
| Platforms | macOS, Linux, Windows (every Go target) | macOS, Linux |
| cgo at build time | Not needed | Not needed |
| System libraries | None beyond the OS's own (the `ramune` CLI on Linux: glibc) | macOS: none. Linux: `libjavascriptcoregtk-4.1` |
| Language | Nearly all of ES2026, with `Intl` | ES2023 |
| WebAssembly | [wazero](https://github.com/tetratelabs/wazero)'s interpreter, without shared memories | JavaScriptCore's, with its JIT |
| Execution time limits | `MaxExecutionTime` is honored | Ignored |
| Fibonacci(35), Apple M4 Max | 388 ms | 30 ms |
| Best for | Embedding, portability, time-limited untrusted code | Performance, HTTP servers |

On the same Apple M4 Max, Ekuma is still about 5× faster than goja, and it scales 3.1× across 6 workers in one process. [Choose a backend](backends.md) explains how to pick and switch.

## Key capabilities

- **Design your own `env`.** `env.KV` and `env.DB` are Go interfaces (`KVBackend`, `DBBackend`): plug in Redis, Postgres, DynamoDB, an in-memory map, anything. Invent new bindings such as `env.QUEUE`, `env.EMAIL`, `env.AI` or `env.R2` by registering a Go callback and a small JavaScript facade with `WithExtraEnvJS`. Walkthrough: [`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md); runnable example: [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding).
- **Compile typed hot paths to native Go.** `ramune compile --hybrid` walks every TypeScript file of your app and extracts each function or pure class whose signature and body it can prove behave the same in Go. The rest stays on the JavaScript floor. In this release a few accepted constructs still behave differently in Go, so test the compiled binary (see [Measure before you ship](aot/hybrid.md#measure-before-you-ship)). The biggest wins land on Ekuma, which has no JIT: the recursive `fib` kernel of the examples runs 8×-17× faster than JS alone. On JavaScriptCore the gains are narrower. On both, they depend on the code: recursion and control flow win, while tight integer-modulo loops and array arguments can regress. See [Hybrid AOT](aot/hybrid.md), [`examples/hybrid/`](https://github.com/i2y/ramune/tree/main/examples/hybrid) and [`examples/hybrid-hono/`](https://github.com/i2y/ramune/tree/main/examples/hybrid-hono).
- **Single-binary deploy.** `ramune compile -o app app.ts` bundles your script and the runtime into one Go executable. Copy it to the server and run it: no Kubernetes, no Wrangler, no Dockerfile required. A binary on Ekuma carries its own engine; one built with `--tags jsc` loads the system's JavaScriptCore when it starts.
- **No cgo at build time.** `go build` cross-compiles to any `GOOS`/`GOARCH` without a C toolchain. Ekuma is pure Go. The JavaScriptCore backend loads JavaScriptCore at run time through [purego](https://github.com/ebitengine/purego): nothing to install on macOS, `libjavascriptcoregtk-4.1` on Linux.
- **The tools are built in.** Type checker, formatter and TypeScript-to-JavaScript transpiler ([typescript-go](https://github.com/microsoft/typescript-go), TypeScript 7.0), linter ([rslint](https://github.com/web-infra-dev/rslint)), bundler ([esbuild](https://github.com/evanw/esbuild)) and the Node.js APIs ship inside Ramune. Nothing else to install.
- **Help for AI coding agents.** `ramune skills install` adds an [Agent Skill](https://agentskills.io/) that teaches Claude Code, GitHub Copilot and similar tools how to use Ramune's APIs and CLI.

The whole CLI at a glance:

```bash
ramune serve worker.ts                     # serve a Workers-style module
ramune run server.ts                       # run TypeScript
ramune test                                # run tests
ramune check app.ts                        # type-check
ramune fmt .                               # format
ramune lint .                              # lint
ramune compile -o app app.ts               # compile to a standalone binary
ramune transpile -o out main.ts            # transpile TypeScript to Go source
ramune typegen go:fmt go:net/http          # generate .d.ts for Go packages
ramune skills install                      # install the Agent Skill
```

!!! tip "Options of `ramune run` go before the file"
    `ramune run` (and `ramune app.ts`) reads its own options only up to the file name: the words after it go to your script, in `process.argv`. The other commands take options before or after their file names, so `ramune compile app.ts -o app` and `ramune compile -o app app.ts` are the same.

## Where to go next

| You want to | Read |
|---|---|
| Install Ramune | [Install](install.md) |
| Try it in five minutes | [Quick start](quickstart.md) |
| Decide between Ekuma and JavaScriptCore | [Choose a backend](backends.md) |
| Run TypeScript and JavaScript files | [Run scripts](cli/run.md) |
| Self-host Workers-style handlers | [Serve Workers-style handlers](cli/serve.md) |
| Build a web app with Hono | [Web apps with Hono](apps/web.md) |
| Ship one binary | [Compile to a single binary](cli/compile.md) |
| Put JavaScript inside a Go program | [Embed a runtime](go/embed.md) |
| Run code you don't trust | [Run untrusted code safely](go/security.md) and [Sandbox untrusted code](cli/sandbox.md) |
| Make hot code faster | [Hybrid AOT](aot/hybrid.md) |
| Check which Node.js APIs work | [Node.js compatibility](reference/node.md) |
| See the numbers | [Performance](reference/performance.md) |

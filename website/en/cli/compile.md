# Compile to a single binary

`ramune compile` puts your program and the Ramune runtime into one executable. Copy it to a server and run it there: the machine needs no Ramune, no Node.js and no `node_modules`.

## Compile a script

```console
$ ramune compile -o hello main.ts
compiled: hello
$ ./hello
Hello, Ramune!
```

(`main.ts` and `greet.ts` are the files of the [Quick start](../quickstart.md).)

- `-o` names the binary. Without it, the binary is named after the entry file (`main.ts` gives `main`).
- Ramune bundles the entry and everything it imports, packages from `node_modules` included, with esbuild, and embeds the bundle in a Go program with the runtime, the Node.js APIs, `fetch` and the [terminal UI](../apps/tui.md) components.
- The binary is about 100 MB. The type checker, formatter and linter stay out.
- When it starts, the binary runs your program as `ramune run` runs it: an ES module entry runs as an ES module, top-level `await` works, `process.argv` holds the binary's arguments, and the binary keeps running until no timers, servers or other work are left, then exits with the program's exit code. The program is the module of a file named after the entry in the binary's directory (`main.mjs` when `main.ts` is an ES module, `main.cjs` otherwise); that file need not exist.

!!! note "What `compile` needs"
    `ramune compile` runs in `ramune-toolchain` (part of every release archive; see [The toolchain binary](../install.md#the-toolchain-binary)) and builds the program with `go build`, so it needs Go 1.27.1 or later on your `PATH`. The first compile downloads the Ramune Go module of your toolchain's version into Go's module cache; later compiles reuse it and Go's build cache.

## Ship a server

A program that starts a server keeps running until you stop it:

```ts title="server.ts"
Ramune.serve({
  port: 3940,
  fetch(req: Request) {
    return new Response(`Hello from ${new URL(req.url).pathname}\n`);
  },
});
console.log("listening on http://localhost:3940");
```

```console
$ ramune compile -o myserver server.ts
compiled: myserver
$ ./myserver
listening on http://localhost:3940
```

```console
$ curl http://localhost:3940/hello
Hello from /hello
```

Copy `myserver` to the server (`scp ./myserver prod:`) and start it there.

A Workers-style module (`export default { fetch }`) compiles to a server that serves it as [`ramune serve`](serve.md) does: on the port in `PORT` (default 3000), with `env.KV` and `env.DB` in `.ramune/data.db` of the working directory, `env.SECRETS` from the `RAMUNE_SECRET_*` variables, the module's `cron` schedules, and the `ramune.toml` of the working directory when there is one. The module and what it imports are in the binary. ++ctrl+c++ or `SIGTERM` stops it.

## Know the limits

- **Top-level `await`** stops the compile of a Workers-style module, which bundles as CommonJS: esbuild prints `Top-level await is currently not supported with the "cjs" output format`. Wrap that code in an `async` function.
- **`.env` files** are not read by the binary. Set environment variables where it runs.

## Cross-compile for another platform

Set `GOOS` and `GOARCH` as for `go build`:

```console
$ GOOS=linux GOARCH=arm64 ramune compile -o hello-linux-arm64 main.ts
compiled: hello-linux-arm64
```

No C toolchain is needed: the default engine, Ekuma, is pure Go.

!!! note "Linux binaries are static"
    A Linux binary links no C library, so it runs on any Linux, including Alpine (musl) and `FROM scratch` images. `ramune compile` builds it with Go's DNS resolver and user database (the `netgo` and `osusergo` tags): host names resolve as glibc's `files` and `dns` sources resolve them, in the order `/etc/nsswitch.conf` gives (other sources, such as `mdns4_minimal`, `myhostname` or systemd's `resolve`, are skipped), and users and groups come from `/etc/passwd` and `/etc/group`. With `--tags webview` or `--tags jsc`, the binary links the system's C library and needs glibc.

## Run on JavaScriptCore

```bash
ramune compile --tags jsc -o app app.ts
```

The binary runs on JavaScriptCore with its JIT (about 88 MB) and loads JavaScriptCore when it starts, so the machine that runs it needs it: nothing to install on macOS, `libjavascriptcoregtk` on Linux. On macOS, `ramune compile` signs the binary with the JIT entitlement. See [Choose a backend](../backends.md).

## Options

| Option | What it does |
|---|---|
| `-o <file>` | The name of the binary. |
| `--minify` | Minifies the bundled JavaScript. |
| `--tags <tags>` | Comma-separated Go build tags: `jsc` for JavaScriptCore, `webview` to include [WebView windows](../apps/webview.md), which are left out by default. |
| `--hybrid` | Turns typed functions into native Go. See [Hybrid AOT](../aot/hybrid.md). |
| `--hybrid-report` | Prints which functions `--hybrid` turned into Go, and why the others stayed JavaScript. Implies `--hybrid`. |
| `--hybrid-backend go` or `tinygo` | Writes the extracted Go for the Ramune runtime in the binary (`go`, the default) or for TinyGo, through the `jsbridge.Func` interface (`tinygo`). See [Standalone WASM with TinyGo](../aot/wasm.md). |
| `--target wasm-wasi` | Builds a standalone `.wasm` module of the extracted functions with TinyGo instead of a binary. Implies `--hybrid --hybrid-backend tinygo`. See [Standalone WASM with TinyGo](../aot/wasm.md). |
| `--native <file.ts>` | Compiles a TypeScript file to Go and makes it a `native:` module; repeatable. See [Native extension modules](../aot/native-modules.md). |
| `--http` | Accepted for compatibility; it changes nothing. |

## Make hot code native

Three options turn TypeScript into Go code inside the binary:

=== "--hybrid"

    ```bash
    ramune compile --hybrid -o app app.ts
    ```

    Ramune walks your TypeScript, turns each function or pure class that it can prove behaves the same in Go into Go, and keeps the rest as JavaScript. Nothing needs fixing by hand. See [Hybrid AOT](../aot/hybrid.md).

=== "--native"

    ```console
    $ ramune compile --native math.ts -o myapp app.js
    native: math → 1 functions
    compiled: myapp
    ```

    `math.ts` becomes Go, and `app.js` loads it with `require("native:math")`. This path is experimental and may need hand fixes for complex code. See [Native extension modules](../aot/native-modules.md).

=== "--target wasm-wasi"

    ```bash
    ramune compile --target wasm-wasi -o app.wasm app.ts
    ```

    Builds the extracted functions into a standalone WASI module with TinyGo (`tinygo` must be on your `PATH`), with no JavaScript runtime inside. See [Standalone WASM with TinyGo](../aot/wasm.md).

## Next steps

- [Hybrid AOT](../aot/hybrid.md): native speed for typed hot paths.
- [Choose a backend](../backends.md): Ekuma or JavaScriptCore in your binary.
- [HTTP servers and Workers](../go/http.md): build your own server binary in Go.

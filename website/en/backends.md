# Choose a backend

Ramune runs your code on one of two JavaScript engines, chosen when you build: Ekuma, a pure-Go interpreter and the default, or JavaScriptCore with its JIT. Your scripts and the Go API stay the same, so you can start on one and switch later.

## Compare the two engines

| | Ekuma (default) | JavaScriptCore |
|---|---|---|
| Select it with | The default build, no tag | `-tags jsc` |
| Engine | [Ekuma](https://github.com/hajimehoshi/ekuma), a bytecode interpreter written in Go | Apple's JavaScriptCore, loaded when the program starts through [purego](https://github.com/ebitengine/purego) |
| JIT | No | Yes |
| Platforms | macOS, Linux, Windows (every Go target) | macOS, Linux |
| cgo or a C toolchain to build | Not needed | Not needed |
| Libraries on the machine that runs it | None (the `ramune` CLI on Linux: the system's glibc) | macOS: none. Linux: `libjavascriptcoregtk-4.1` |
| Language | Nearly all of ES2026, with `Intl` | ES2023, with `Intl` |
| WebAssembly | [wazero](https://github.com/tetratelabs/wazero)'s interpreter, without shared memories | JavaScriptCore's, with its JIT |
| Execution time limits | `ResourceLimits.MaxExecutionTime` stops a running script | `ResourceLimits` is ignored |
| Best for | Embedding, portability, time-limited untrusted code | Performance, HTTP servers |

Both engines get the same Node.js, Web and Bun APIs from Ramune, which implements them in Go and JavaScript on top of either engine.

## Know what each engine costs

Apple M4 Max, lower is better ([Performance](reference/performance.md) has the full tables and how to reproduce them):

| Workload | JavaScriptCore with JIT | Ekuma | goja | otto |
|---|---|---|---|---|
| Fibonacci(35) | **30 ms** | 388 ms | 2,010 ms | 23,829 ms |
| JSON 10K objects | **0.72 ms** | 2.05 ms | 9.9 ms | 21.8 ms |

Ekuma is about 13× slower than JavaScriptCore on CPU-bound code and about 2.8× slower on JSON-heavy work. It is still 5.2× faster than goja on Fibonacci(35) and 4.8× faster on JSON.

Across workers in one process the picture changes (`RuntimePool`, a JSON handler serving 200 objects per request, `wrk -t4 -c100 -d10s`, median of 3 runs):

| Workers | JavaScriptCore req/s | Ekuma req/s |
|---|---|---|
| 1 | 44,273 | 14,833 |
| 3 | 56,309 | 33,762 |
| 6 | 59,420 (1.34×) | 46,062 (3.11×) |

JavaScriptCore has the higher throughput at every worker count. Ekuma scales better: at 1 worker it serves a third of JavaScriptCore's throughput, at 6 workers 78%.

## Pick one

Stay on **Ekuma** when:

- You embed Ramune in a Go program and want a plain `go build`: no shared library to install, cross-compilation to any `GOOS`/`GOARCH`, Windows included.
- You run code you don't trust and need to stop it after a time limit (see [Run untrusted code safely](go/security.md)).
- You serve HTTP with several workers and want throughput that grows with cores.

Switch to **JavaScriptCore** when:

- Your code is CPU-bound: parsing, rendering, crypto in JavaScript, number crunching.
- You need fast WebAssembly.
- You want the most requests per second from one worker.

!!! tip "Speed up Ekuma without switching"
    `ramune compile --hybrid` turns typed hot functions into native Go. The biggest wins land on Ekuma: the recursive `fib` kernel of the examples runs 8×-17× faster than JavaScript alone. See [Hybrid AOT](aot/hybrid.md).

## Use Ekuma

There is nothing to do: every build without tags uses Ekuma.

```bash
go build ./...                                       # your program, on Ekuma
go install github.com/i2y/ramune/cmd/ramune@latest   # the CLI, on Ekuma
GOOS=windows GOARCH=arm64 go build ./...             # cross-compile, no C toolchain
```

The prebuilt binaries of every [release](install.md#install-a-prebuilt-binary) run on Ekuma too.

!!! warning "Ship the Unicode notices"
    Ekuma embeds Unicode data, and its `Intl` the data of every CLDR locale. A binary you distribute must include the Unicode license notice and the notices of the locale, collation, calendar and word break data, and a Windows binary also the CLDR time zone notice (see the License section of [Ekuma's README](https://github.com/hajimehoshi/ekuma#license)). The release archives carry them all as `THIRD_PARTY_NOTICES`; in a checkout of the repository, `scripts/ekuma-notices.sh <goos>` prints them.

## Switch to JavaScriptCore

Add `-tags jsc` to every Go command, and `--tags jsc` to `ramune compile`:

```bash
go build -tags jsc ./...
go test -tags jsc ./...
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
ramune compile --tags jsc -o app app.ts
```

=== "macOS"

    JavaScriptCore is part of macOS, so there is nothing to install. The JIT runs only in a program signed with the JIT entitlement:

    - The CLI: run `ramune setup-jit` after each `go install -tags jsc` (see [Use the JIT on macOS](install.md#use-the-jit-on-macos)).
    - `ramune compile --tags jsc` signs the binary it builds.
    - Your own program: sign it after each build with the same entitlements as [`entitlements.plist`](https://github.com/i2y/ramune/blob/main/entitlements.plist):

        ```bash
        codesign --force --sign - --entitlements entitlements.plist ./myapp
        ```

    An unsigned build still runs, without the JIT. That includes `go run` and `go test`.

=== "Linux"

    Install the JavaScriptCore library on every machine that runs the program:

    ```bash
    sudo apt install libjavascriptcoregtk-4.1-dev
    ```

    Ramune looks for `libjavascriptcoregtk` 6.0, 4.1 or 4.0 in `/usr/lib` and its `x86_64-linux-gnu` and `aarch64-linux-gnu` directories when the first runtime starts. Pass [`ramune.WithLibraryPath`](https://pkg.go.dev/github.com/i2y/ramune#WithLibraryPath) to load it from elsewhere. The JIT needs no setup.

Windows has no JavaScriptCore build.

??? info "The ekuma tag and mixed tags"
    `-tags ekuma`, which earlier releases needed, still builds Ekuma and changes nothing. `-tags jsc,ekuma` is a build error: pick one.

## Check which engine you run

```console
$ ramune version

  ┏━┓┏━┓┏┳┓╻ ╻┏┓╻┏━╸  ○
  ┣┳┛┣━┫┃┃┃┃ ┃┃┗┫┣╸ ○
  ╹┗╸╹ ╹╹ ╹┗━┛╹ ╹┗━╸ 。
  0.29.2 · JS/TS runtime for Go (Ekuma)

```

The last line names the engine: `Ekuma`, or `JavaScriptCore` for a `-tags jsc` build.

## Know the smaller differences

Most code runs the same on both. These are the differences you can notice:

| | Ekuma | JavaScriptCore |
|---|---|---|
| `Intl` | Ekuma's `intl` package, with the data of every CLDR locale; it adds about 9 MB to a binary, and `-tags nointl` leaves it out (`Intl` is then undefined) | JavaScriptCore's own |
| WebAssembly | Tens of times slower (an interpreter); no shared memories and no `Memory.prototype.toResizableBuffer()` | JavaScriptCore's own, with its JIT |
| `ResourceLimits` | Enforces `MaxExecutionTime` only; memory, stack and GC limits are ignored | Ignored |
| `EvalWithContext` | Stops a running script when the context ends | Checks the context only before the script starts |
| Growable `SharedArrayBuffer` | Supported | Not supported |
| Garbage collection | Go's collector, which `GCPercent` tunes | JavaScriptCore's own; `GCInterval` adds full collections |
| Stack traces | V8's stack trace API (`Error.captureStackTrace`, `Error.prepareStackTrace` with call sites) over traces of at most 16 calls; frames give lines and columns in your source files, TypeScript and ES modules included; the runtime's own frames are `node:internal/ramune` frames, which colored output dims as Node dims the frames of its internal modules | JavaScriptCore's; frames give positions in the JavaScript that Ramune compiled, for TypeScript the emitted code; the runtime's own frames have no file name |
| `console.log(promise)` | Shows the state or value: `Promise { 42 }`, `Promise { <pending> }` | Always `Promise { <unknown> }` |

On Linux, WebKitGTK and WPE before 2.52 (Ubuntu 22.04's `libjavascriptcoregtk-4.0`, for one) cannot stop a worker thread that loops only in microtasks. See [Limitations](reference/limitations.md).

## Next steps

- [Install](install.md): prebuilt binaries (Ekuma) and `go install -tags jsc`.
- [Performance](reference/performance.md): every benchmark and how to run it.
- [Run untrusted code safely](go/security.md): why Ekuma suits customer code.
- [Hybrid AOT](aot/hybrid.md): native speed for typed hot paths on either engine.

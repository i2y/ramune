# Console, GC and limits

Three knobs shape how an embedded runtime behaves in your process: where `console` output goes, how the garbage collector is tuned, and which resource limits apply. Most programs need none of them, and the defaults work for scripting, CLIs and SDK use.

## Capture console output

`console.log`, `console.info` and `console.debug` write to `os.Stdout`. `console.error`, `console.warn`, `console.trace` and `console.assert` write to `os.Stderr`. Redirect them with `WithStdout` and `WithStderr`:

```go
var out, errOut bytes.Buffer
rt, _ := ramune.New(ramune.WithStdout(&out), ramune.WithStderr(&errOut))
defer rt.Close()

rt.Exec(`console.log("captured"); console.error("oops")`)

fmt.Print(out.String())          // captured
fmt.Printf("%q\n", errOut.String()) // "oops\n"
```

Both options take any `io.Writer`, so you can send output to a logger, a file or a per-tenant buffer.

### What the console supports

`console` implements the Console Standard on both backends, with or without Node.js compatibility. All 19 operations are there: `log`, `info`, `debug`, `error`, `warn`, `assert`, `clear`, `count`, `countReset`, `dir`, `dirxml`, `group`, `groupCollapsed`, `groupEnd`, `table`, `time`, `timeLog`, `timeEnd` and `trace`. `profile`, `profileEnd` and `timeStamp` exist as well, as in browsers and Node.js. They report to a profiler, which Ramune does not have, so they do nothing.

Objects are printed with the same Node.js-compatible inspector as `util.inspect`. Objects of the web platform's classes, such as `URL`, `Headers`, `Request`, `Response`, `Blob`, the Web Streams and `CryptoKey`, print as in Node.js, through the same `util.inspect.custom` methods as Node's and undici's. A format string follows the Console Standard, not `util.format`, so `console.log('%d', 42.5)` prints `42`, and `console.log('%s', { a: 1 })` prints `[object Object]`. `util.format` gives `42.5` and `{ a: 1 }`.

Inspected values are colored as Node.js colors them: when the output they go to (standard output, or standard error for `error`, `warn`, `trace` and `assert`) is a terminal with more than two colors, or when `FORCE_COLOR` asks for colors. The output is a terminal when its writer is `os.Stdout` or `os.Stderr` (the defaults) on a terminal, or an `*os.File` on a terminal that you give to `WithStdout` or `WithStderr`. Any other `io.Writer`, such as a `bytes.Buffer`, is not a terminal, whatever the process's own output is, and with `NodeCompat()` `process.stdout.isTTY` and `process.stderr.isTTY` follow the same rule. `FORCE_COLOR` set to an empty string, `1` or `true` gives 16 colors, `2` gives 256 and `3` 16 million, also when the output is not a terminal; any other value turns colors off. Without `FORCE_COLOR`, a non-empty `NO_COLOR` or `NODE_DISABLE_COLORS`, or `TERM=dumb`, turns colors off, and the rest of the color depth comes from the terminal variables Node.js reads (`TERM`, `COLORTERM`, `TERM_PROGRAM`, `TMUX` and those of CI services). The console reads them from the Go process's environment, or from `process.env` with `NodeCompat()`.

With `NodeCompat()` the console also gets:

- Node's `Console` class (`new console.Console({ stdout, stderr })`).
- V8's `context` and `createTask`.
- Output through `process.stdout` and `process.stderr`, as in Node, so replacing `process.stdout.write` captures it.
- Diagnostics channels: calls publish to `console.log`, `console.info`, `console.debug`, `console.warn` and `console.error` channels.

??? info "Where inspection differs from Node.js"
    - JavaScriptCore does not expose a Promise's state, so a Promise prints as `Promise { <unknown> }` there. Ekuma prints the fulfilled or rejected value.
    - Neither backend exposes Proxy internals, so a proxy prints as its observable target, and `util.types.isProxy` is always false.
    - Map and Set iterators print `<items unknown>`, and inspecting them does not advance them.
    - WeakMap and WeakSet entries print `<items unknown>`, even with `showHidden`.
    - Replacing an instance's prototype with `null` loses the original class name, so Node's `[A: null prototype]` becomes `[Object: null prototype]`.
    - Error stack frame text comes from the host engine, so it is not byte-identical to V8's. JavaScriptCore's frames are converted to V8's shape before inspection.
    - `Headers` show their names in lowercase. Node.js keeps the case of each name's first header.
    - A `PerformanceMark` or `PerformanceMeasure` shows the standard's `toJSON()` result, which has `navigationId` and no `detail`.
    - An `AbortSignal` or a `Blob` nested deeper than `depth` prints as `AbortSignal {}` or `Blob {}`, not `[AbortSignal]` or `[Blob]`.
    - An HMAC `CryptoKey`'s `algorithm` lists `hash` before `length`, in Web IDL's order for the dictionary, and `Blob.prototype` lists `size` before `type`, in the File API's order.

## Tune the garbage collector

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithGC(ramune.GCConfig{
    GCInterval: 2000, // JavaScriptCore: a full GC every N requests (default 0: none)
    GCPercent:  100,  // Go GC target percent (GOGC)
}))
```

| Field | Meaning |
|-------|---------|
| `GCPercent` | The Go garbage collector's target percentage, the same as `GOGC`. It is applied when an HTTP server starts. The default is 100, Go's own default. |
| `GCInterval` | JavaScriptCore only: run a full collection every N requests that the runtime serves (`Ramune.serve` or a `RuntimePool`), on the runtime's own thread between requests. The default 0 adds none. Ekuma ignores it. |

`ramune.DefaultGCConfig()` returns the defaults.

Ekuma's objects live on the Go heap, so Go's collector (which `GCPercent` tunes) collects them. JavaScriptCore collects as scripts allocate, and a runtime that has been idle for a second or more collects too. `GCInterval` adds a full collection every N requests, which trades CPU for a smaller JavaScript heap. The knobs matter mainly for high-throughput HTTP servers.

## Limit resources

```go
rt, _ := ramune.New(ramune.WithResourceLimits(ramune.ResourceLimits{
    MaxExecutionTime: 5 * time.Second,
}))
```

`ResourceLimits` has four fields. Zero means unlimited.

| Field | Ekuma (default) | JavaScriptCore |
|-------|-----------------|----------------|
| `MaxExecutionTime` | Honored | Ignored |
| `MaxMemoryBytes` | Ignored | Ignored |
| `MaxStackBytes` | Ignored | Ignored |
| `GCThresholdBytes` | Ignored | Ignored |

### How `MaxExecutionTime` behaves

- The time is wall-clock time counted from `New`, not from each call. When it is up, the engine stops the running JavaScript (WebAssembly included) at its next loop iteration or call, and the call returns an "interrupted" error that wraps `context.DeadlineExceeded`.
- After that, the runtime is spent. Every later call fails at once, because the start time is fixed. Create a fresh runtime for each untrusted invocation when you want a timeout per run.
- Check for it with `errors.Is(err, context.DeadlineExceeded)`.

For a deadline on a single call, use `EvalWithContext`. It stops the script when its context ends:

```go
ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
defer cancel()

_, err := rt.EvalWithContext(ctx, `(() => { while (true) {} })()`)
// err is context.DeadlineExceeded
```

A runtime whose script was stopped is over: later calls fail with `ramune.ErrAlreadyClosed`. Close it and make a new one. A script that ends in time leaves the runtime as it was.

On JavaScriptCore, `EvalWithContext` only checks the context before it starts, so it cannot stop a script that is already running.

Deep recursion throws a catchable `RangeError` instead of crashing the process.

!!! warning "No memory cap"
    A script can allocate until the process runs out of memory. When that matters, run hostile code in its own process under OS limits (cgroups) or in the [Docker sandbox](security.md#add-docker-as-an-outer-wall).

## Next steps

- [Run untrusted code safely](security.md): combine limits with permissions.
- [Embed a runtime](embed.md): the other `New` options and the event loop.
- [Use every core](pool.md): GC settings in a pool.

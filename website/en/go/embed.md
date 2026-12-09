# Embed a runtime

Ramune is a Go library first. `ramune.New()` gives you a JavaScript runtime inside your Go program, with no Cgo and no system libraries on the default backend. Use it to script your application, run user-supplied code, or expose any Go library (database drivers, image processing, gRPC clients, ML inference) to JavaScript.

## Add Ramune to a module

```bash
go get github.com/i2y/ramune
```

The module needs Go 1.27.1 or later.

## Evaluate JavaScript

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

    val, err := rt.Eval("1 + 2")
    if err != nil {
        log.Fatal(err)
    }
    defer val.Close()

    n, _ := val.Float64()
    fmt.Println(n) // 3
}
```

`New` starts the engine. `Close` stops it (and stops any JavaScript that is still running). Every call after `Close` returns `ramune.ErrAlreadyClosed`.

### Eval, Exec and EvalAsync

| Method | Use it when | Returns |
|--------|-------------|---------|
| `Eval(code)` | You want the value of an expression. | `*Value` |
| `Exec(code)` | You only want the side effects (define functions, start a server). | `error` |
| `EvalAsync(code)` | The code returns a Promise. It runs the event loop until the Promise settles. | `*Value` |
| `EvalWithContext(ctx, code)` | You want a deadline or a cancel. Stops the running script when `ctx` ends. | `*Value` |
| `EvalAsyncWithContext(ctx, code)` | Like `EvalAsync`, but stops waiting when `ctx` ends. The script keeps running. | `*Value` |

```go
val, err := rt.EvalAsync(`
    new Promise(resolve => setTimeout(() => resolve(42), 100))
`)
```

`EvalAsync` has no timeout of its own. It fails when nothing is left in the event loop that could settle the Promise. Use `EvalAsyncWithContext` to bound it.

!!! note "An expression, not a statement list"
    `Eval` returns the value of the last expression. A bare `while (true) {}` is not an expression, so wrap statements in a function (`(() => { ... })()`) when you want a result.

## Read results

`Eval` returns a `*Value`, a handle to a JavaScript value. Read it with these methods:

```go
obj, _ := rt.Eval(`({ name: "Alice", tags: ["a", "b"], greet() { return "hi" } })`)
defer obj.Close()

name, _ := obj.Attr("name").GoString() // "Alice"
m, _ := obj.ToMap()                    // map[string]any{"name": ..., "tags": ...}
tags := obj.Attr("tags")
n, _ := tags.Len()                     // 2
second := tags.Index(1).String()       // "b"
list, _ := tags.ToSlice()              // []any{"a", "b"}
keys, _ := obj.Keys()                  // [name tags greet]
out, _ := obj.Attr("greet").Call()     // call a JS function from Go
```

| Group | Methods |
|-------|---------|
| Read a property | `Attr`, `AttrErr` (returns an error too), `Has`, `Keys`, `Index`, `Len` |
| Write a property | `SetAttr`, `Delete` |
| Call | `Call(args...)` calls the value as a function |
| Convert to Go | `Float64`, `Int64`, `Bool`, `GoString`, `String`, `ToMap`, `ToSlice`, `Bytes` |
| Check the type | `IsArray`, `IsFunction`, `IsNull`, `IsUndefined` |
| Release | `Close` (safe to call twice, and on nil) |

`Bytes` returns the contents of an ArrayBuffer, a typed array or a DataView. `ToMap` and `ToSlice` go through JSON, so they only work for JSON-serializable values.

You can also build values from Go: `rt.NewObject(map[string]any{...})`, `rt.NewArray(...)`, `rt.NewUint8Array(data)` and `rt.GlobalObject()`.

!!! tip "Always `defer v.Close()`"
    On the default backend `Close` only marks the value as released, because Go's garbage collector owns it. On the JavaScriptCore backend it releases a protected reference. Calling it on both keeps your code portable.

## Handle errors

An exception thrown by JavaScript comes back as a `*ramune.JSError`:

```go
_, err := rt.Eval(`null.x`)

var jsErr *ramune.JSError
if errors.As(err, &jsErr) {
    fmt.Println(jsErr.Message) // TypeError: cannot read properties of null (reading 'x')
    fmt.Println(jsErr.Stack)   // the JavaScript stack trace
}
```

`JSError` has three fields: `Context` (which operation failed), `Message` and `Stack`.

## Run the event loop

Timers, Promises, servers, child processes and sockets all need the event loop. `EvalAsync` runs it for you. For everything else, drive it yourself:

```go
rt.Exec(`setTimeout(() => console.log("timer fired"), 20)`)
rt.RunEventLoop() // returns when no work is left
```

| Method | What it does |
|--------|--------------|
| `RunEventLoop()` | Runs until no timer, task, I/O operation, server or worker is left. A running server (`Ramune.serve`) keeps it running until the server stops. |
| `RunEventLoopFor(d)` | Runs until no work is left or `d` has passed. |
| `RunEventLoopWithContext(ctx)` | Runs until no work is left or `ctx` is done, then returns `ctx.Err()`. |
| `Tick()` | Runs one iteration without waiting. Returns `true` if work is left. |
| `Wake()` | Tells a waiting loop to run now. Safe from any goroutine and non-blocking. |
| `OnReady(fn)` | Calls `fn` once, when the loop first finds nothing left to do. |

The loop is driven by channels, not polling: a goroutine that finishes some I/O calls `Wake()` and the loop reacts at once. To deliver your own asynchronous events (a message queue, a hardware callback), implement `TickManager` and pass it with `ramune.WithTickManager`:

```go
type TickManager interface {
    ProcessEvents(r *ramune.Runtime) // runs on the engine goroutine each tick
    HasActive() bool                 // true keeps the event loop alive
    Close()
}
```

A goroutine queues its event, then calls `rt.Wake()`. `ProcessEvents` hands the queued events to JavaScript.

## Run a file as a program

`RunFile` and `RunProgram` run a JavaScript or TypeScript file as `ramune run` runs one. The file is the main module (an ES module stays an ES module, with top-level `await`), and the event loop runs until no work is left, with `process`'s `beforeExit` and `exit` events. Both need a runtime made with `NodeCompat()`.

```go
func RunFile(rt *Runtime, path string, opts RunFileOptions) error
func RunProgram(rt *Runtime, path string, opts RunFileOptions) (exitCode int, err error)

type RunFileOptions struct {
    Argv   []string
    Source []byte
}
```

`RunFile` returns once no work is left, which a server never reaches until it stops. An exception that nothing handles is printed on the console and ends the run, and `RunFile` returns it as a `*JSError`. Read `process.exitCode` afterwards for the code the program set.

`RunProgram` runs the file as the program of your process, as the `ramune` command does, and returns its exit code: `process.exitCode`, 13 when a top-level `await` never settles, or the code of an exception that nothing handled, which is printed on the console. `err` is an error that was not printed, such as a file that cannot be read or compiled; the code is then 1. While the program runs, a signal that no script listens for ends the process as it ends Node.js, and `process.exit()` ends the process at once. When the program ends, the terminal and standard input get back the modes they had.

```go
code, err := ramune.RunProgram(rt, "app.ts", ramune.RunFileOptions{Argv: os.Args[1:]})
if err != nil {
    fmt.Fprintln(os.Stderr, err)
}
rt.Close()
os.Exit(code)
```

- `Argv` holds the program's arguments: `process.argv` is `["ramune", <the file's absolute path>, ...Argv]`. An `Argv` that starts with `"ramune"` becomes `process.argv` as it is.
- `Source`, when set, is the entry's source: the file is not read and need not exist. `path` still names the entry: it is the module's file (`__filename`, `import.meta.url` and the directory its imports resolve from), and decides whether the source is an ES module, by its extension and package scope first and then by the source's syntax. Binaries from [`ramune compile`](../cli/compile.md) run their program this way.

## Goroutine safety

Each runtime owns one dedicated goroutine, and the engine runs only there. Every method of `Runtime`, `Value` and `JSFunc` sends its work to that goroutine, so you can call them from any goroutine:

```go
var wg sync.WaitGroup
for i := 0; i < 8; i++ {
    wg.Add(1)
    go func() {
        defer wg.Done()
        rt.Exec(`n++`) // calls are queued and run one at a time
    }()
}
wg.Wait()
```

Calls from different goroutines run one at a time, never in parallel. For parallel JavaScript, use several runtimes: see [Use every core](pool.md).

Go functions that JavaScript calls (callbacks) run on the engine goroutine itself. Calling a `Value` method from inside a callback is safe: Ramune detects that you are already on the engine goroutine and runs the call directly instead of waiting for itself. See [Call between Go and JavaScript](interop.md).

## Options for `New`

`New` takes any number of options.

| Option | What it does |
|--------|--------------|
| `NodeCompat()` | Installs `require()`, `process`, `Buffer` and the Node.js built-in modules (fs, http, net, zlib, worker_threads and more). Also installs `fetch` and the web platform APIs. See [Node.js compatibility](../reference/node.md). |
| `WithFetch()` | Installs `fetch()` on Go's `net/http`, with `Request`, `Response`, `Headers` and `File`, without the rest of Node.js. |
| `WithWinterTC()` | Installs the WinterTC Minimum Common Web API (ECMA-429) without Node.js compatibility. |
| `WithLocation(href)` | Gives the runtime a `location` and an origin, as a page or a worker has. `href` must be an absolute http or https URL. |
| `WithPermissions(p)` | Denies or allows file, network, environment and process access. See [Run untrusted code safely](security.md). |
| `WithResourceLimits(l)` | Caps resources. On the default backend only `MaxExecutionTime` has an effect. See [Console, GC and limits](config.md). |
| `WithModule(m)` | Adds a Go module that JavaScript loads with `require()`. See [Modules, plugins and npm packages](modules.md). |
| `Dependencies(pkgs...)` | Installs npm packages and bundles them with esbuild. |
| `PreloadJS(code)` | JavaScript that runs before the dependency bundles, for polyfills. |
| `WithStdout(w)`, `WithStderr(w)` | Send `console` output to your own writers. See [Console, GC and limits](config.md). |
| `WithGC(cfg)` | Tunes garbage collection. See [Console, GC and limits](config.md). |
| `WithTickManager(m)` | Plugs a custom event source into the event loop. |
| `WithLibraryPath(path)` | JavaScriptCore backend only: the path of the JavaScriptCore library. The default backend ignores it. |
| `DockerModule()` | Adds `require('dockerode')`, a Docker Engine client. See [Run untrusted code safely](security.md#drive-docker-from-javascript). |

Other helpers: `ramune.RunFile` and `ramune.RunProgram` run a file the way `ramune run` does (see [Run a file as a program](#run-a-file-as-a-program)), and `ramune.ClearCache()` removes the npm bundle cache.

## Choose a backend at build time

The default build uses Ekuma, a JavaScript engine written in Go. It needs nothing but the Go toolchain and runs on every Go target, Windows included. Build with `-tags jsc` to use JavaScriptCore instead, which has a JIT and is much faster on CPU-bound code (macOS and Linux). The API is the same on both:

=== "Ekuma"

    ```bash
    go build ./...
    ```

=== "JavaScriptCore"

    ```bash
    go build -tags jsc ./...
    ```

`rt.Engine()` returns the name of the backend that is running. For the differences, see [Choose a backend](../backends.md).

## Next steps

- [Call between Go and JavaScript](interop.md): register Go functions, bind structs and pass callbacks.
- [Modules, plugins and npm packages](modules.md): give JavaScript `require()`-able Go modules and npm packages.
- [Console, GC and limits](config.md): capture output and cap execution time.
- [Go API reference](https://pkg.go.dev/github.com/i2y/ramune) on pkg.go.dev.

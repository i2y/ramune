# Use every core

Bun and Node run your JavaScript on one thread. Ramune runs many independent JavaScript runtimes in parallel inside one Go process, so a multi-core machine serves requests on all its cores without a cluster of processes or message passing. `RuntimePool` manages the runtimes for you.

## Create a pool

```go
pool, err := ramune.NewPool(4, ramune.NodeCompat())
if err != nil {
    log.Fatal(err)
}
defer pool.Close()
```

`NewPool(n, opts...)` creates `n` runtimes, each configured with the same options. Every runtime has its own engine goroutine and its own state: a global you set on one is not visible on another.

| Method | What it does |
|--------|--------------|
| `Eval(code)`, `Exec(code)` | Run on the next runtime, in round-robin order. |
| `Broadcast(code)` | Run on every runtime in parallel. Use it to set up globals and functions that every runtime needs. |
| `ListenAndServe(addr, jsHandler)` | Start an HTTP server that spreads requests over the runtimes. |
| `StopHTTP()` | Stop the server and drain requests in flight. |
| `Addr()` | The listener address, or `""` when not listening. |
| `Size()` | The number of runtimes. |
| `Close()` | Stop the server and close every runtime. |

```go
v, _ := pool.Eval("Math.PI * 2")                    // round-robin to one runtime
pool.Broadcast("globalThis.config = {debug: true}") // every runtime
```

## Serve HTTP on every core

`ListenAndServe` takes the address and a piece of JavaScript that defines `globalThis.__poolHandle`. The pool runs that code on every runtime, then sends each incoming request to the next runtime in turn:

```go
err := pool.ListenAndServe(":3000", `
    globalThis.__poolHandle = function (req) {
        return { status: 200, body: "Hello from worker!" };
    };
`)
```

The handler is synchronous. It receives a plain object and returns a plain object:

| Field | Meaning |
|-------|---------|
| `req.method`, `req.url` | The method and the request target (path and query). |
| `req.href` | The request's full URL. |
| `req.headers`, `req.body` | The headers (an object) and the body (a string). |
| result `status` | The status code (default 200). |
| result `headers` | An object of response headers, or an array of `[name, value]` pairs. |
| result `body` | A string, or any value that is not a string, which is sent as JSON with `content-type: application/json`. |

A handler can also return just a string (status 200) or `null` (status 200, empty body).

`ListenAndServe` blocks until the server stops. Run it in a goroutine if your program does other work, and call `StopHTTP()` to shut down:

```go
go func() {
    if err := pool.ListenAndServe("127.0.0.1:3000", handlerJS); err != nil && err != http.ErrServerClosed {
        log.Println(err)
    }
}()
// ... later
pool.StopHTTP()
```

For a Workers-style handler on several runtimes, use [`workers.Prepare` and `AttachPrepared`](http.md#several-runtimes-one-transpile) behind your own load balancer.

## Scaling numbers

Apple M4 Max, `bench/pool/pool_bench.go` (a JSON generate, filter and map handler, 200 objects per request, `wrk -t4 -c100 -d10s`), median of 3 runs per backend. Reproduce with `go build [-tags jsc] -o pool bench/pool/pool_bench.go && ./pool 6`.

=== "Ekuma"

    | Workers | req/s | Scaling |
    |---------|-------|---------|
    | 1 | 14,833 | 1.0x |
    | 2 | 25,873 | 1.74x |
    | 3 | 33,762 | 2.28x |
    | 4 | 39,336 | 2.65x |
    | 5 | 43,336 | 2.92x |
    | 6 | 46,062 | 3.11x |

    Monotonic out to 6 workers and still climbing. At 1 worker Ekuma serves a third of JavaScriptCore's throughput. At 6 workers it serves 78%.

=== "JavaScriptCore"

    | Workers | req/s | Scaling |
    |---------|-------|---------|
    | 1 | 44,273 | 1.0x |
    | 2 | 52,624 | 1.19x |
    | 3 | 56,309 | 1.27x |
    | 4 | 57,674 | 1.30x |
    | 5 | 58,709 | 1.33x |
    | 6 | 59,420 | 1.34x |

    JavaScriptCore wins on absolute throughput thanks to the JIT. Scaling is shallow but monotonic: the single-worker JIT throughput is already close to saturating what the handler can generate, so more workers add modest headroom (about 34% over one worker at 6 workers). For latency-sensitive workloads, 1 to 3 workers is usually optimal, and past 3 workers the curve is close to flat.

JavaScriptCore wins on absolute throughput at every worker count (about 44k with one worker, about 59k with six). Ekuma scales better (3.11x at 6 workers) and closes most of the gap as workers are added, with no system library and no Cgo. Choose the backend with `-tags jsc` at build time: see [Choose a backend](../backends.md). More numbers are in [Performance](../reference/performance.md).

!!! warning "Fairness between tenants is best effort"
    Workers are not preempted. One tenant that burns CPU on its runtime can starve the other requests queued behind it on that runtime. See [Run untrusted code safely](security.md).

## Worker threads inside JavaScript

Scripts that need parallelism of their own can use Node's `worker_threads`. Each `Worker` runs in a separate runtime on its own goroutine, and messages cross between them as structured clones:

```js
const { Worker } = require('worker_threads');
const w = new Worker('./worker.js', { workerData: { n: 42 } });
w.on('message', msg => console.log(msg));
```

```js title="worker.js"
const { parentPort, workerData } = require('worker_threads');
parentPort.postMessage(workerData.n * 2); // 84
```

`worker_threads` needs `ramune.NodeCompat()`. See [Node.js compatibility](../reference/node.md) for what the module supports.

## Next steps

- [HTTP servers and Workers](http.md): one runtime serving Workers-style modules.
- [Performance](../reference/performance.md): single-runtime benchmarks against other engines.
- [Choose a backend](../backends.md): when to pick JavaScriptCore or Ekuma.

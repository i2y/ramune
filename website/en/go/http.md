# HTTP servers and Workers

There are two ways to serve HTTP from a Go program that embeds Ramune. `Ramune.serve` lets a JavaScript script run its own server inside the runtime. The `workers` package turns a Workers-style module (`export default { fetch(req, env, ctx) }`) into a plain `http.Handler` that you mount in any Go server.

## Serve from JavaScript with `Ramune.serve`

Start the server from a script, then run the event loop. It keeps running until the server stops:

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

The handler is a standard `fetch(Request)` function that returns a `Response`. It works with [Hono](https://hono.dev/) and other frameworks, and async handlers with `setTimeout` or `await` are supported:

```js
app.get('/slow', async (c) => {
    await new Promise(r => setTimeout(r, 100));
    return c.json({ ok: true });
});
```

`Bun.serve` is an alias of `Ramune.serve`. The full option list is in [Ramune and Bun APIs](../reference/bun.md).

!!! note "One server, one thread"
    One runtime handles its requests one at a time on its engine goroutine. A handler cannot `fetch` its own server, because the same runtime would have to answer while it waits. To use several cores, see [Use every core](pool.md).

## Mount a Workers-style module in any Go server

The `workers` package returns an `http.Handler`. It slots into `net/http`, chi, Echo, a gRPC gateway or anything else that takes a handler.

Write the module:

```ts title="worker.ts"
export default {
  route: "/api/{name}",
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    const { pathname } = new URL(request.url);
    env.KV.put("last", pathname);
    return Response.json({ path: pathname });
  },
};
```

Then register it:

```go
import (
    "net/http"
    "os"
    "time"

    "github.com/i2y/ramune"
    "github.com/i2y/ramune/workers"
)

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
defer rt.Close()

src, _ := os.ReadFile("worker.ts")
handler, err := workers.Register(rt, "worker.ts", string(src),
    workers.WithSQLite(".ramune/data.db"),
    workers.WithWaitUntilTimeout(30*time.Second),
)
if err != nil {
    log.Fatal(err)
}
http.ListenAndServe(":3000", handler)
```

`Register` transpiles the TypeScript, bundles the module and evaluates it in `rt`. The module's `route` uses Go 1.22 `ServeMux` patterns (`/foo/{id}`, `/bar/{rest...}`). If the module has no `route`, the handler matches every path. `workers.IsWorkersStyle(code)` tells a Workers-style module from a plain script.

For the command line, `ramune serve` does all of this from a file and a `ramune.toml`: see [Serve Workers-style handlers](../cli/serve.md).

### Respond after the response: `ctx.waitUntil`

`ctx.waitUntil(promise)` keeps the work going after the response has been sent. The HTTP response ships at once, while the executor drains the pending promises. `WithWaitUntilTimeout` bounds the wait (the default is 30 seconds; a value of zero or less waits indefinitely).

```ts
export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    ctx.waitUntil(logAnalytics(request)); // does not delay the response
    return new Response("ok");
  },
};
```

### Stream responses and server-sent events

Return a `Response` with a `ReadableStream` body. Each chunk is written to the client as it is enqueued, so server-sent events work out of the box:

```ts
export default {
  route: "/api/sse",
  async fetch() {
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      async start(controller) {
        for (let i = 0; i < 5; i++) {
          controller.enqueue(encoder.encode(`data: tick ${i}\n\n`));
          await new Promise((r) => setTimeout(r, 300));
        }
        controller.close();
      },
    });
    return new Response(stream, {
      headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache" },
    });
  },
};
```

### Storage: `env.DB` and `env.KV`

`workers.WithSQLite(path)` installs two bindings backed by one SQLite file: `env.DB`, a D1-style SQL database, and `env.KV`, a key-value store (one table, `__ramune_kv`). Use `":memory:"` for an in-process database. Without the option, touching `env.DB` or `env.KV` throws.

```ts
env.DB.exec("CREATE TABLE IF NOT EXISTS hits (n INTEGER)");
env.DB.prepare("INSERT INTO hits (n) VALUES (?)").bind(1).run();
const rows = env.DB.prepare("SELECT COUNT(*) AS c FROM hits").all(); // { results: [...] }

env.KV.put("config", { theme: "dark" });
const cfg = env.KV.get("config", { type: "json" });
const keys = env.KV.list({ prefix: "msg:", limit: 200 }); // { keys: [{ name }] }
```

These calls are synchronous in Ramune, so you do not need `await`.

### Secrets

`env.SECRETS` holds the environment variables that start with `RAMUNE_SECRET_`, with the prefix removed:

```bash
export RAMUNE_SECRET_OPENAI_KEY=sk-...
```

```ts
const key = env.SECRETS.OPENAI_KEY;
```

Change the prefix with `workers.WithSecretsPrefix("MYAPP_SECRET_")`.

### Swap `env.KV` and `env.DB` for anything

The SQLite bindings are built on two Go interfaces. Implement them to back `env.KV` or `env.DB` with Redis, Postgres, DynamoDB or a map:

```go
type KVBackend interface {
    Get(ns, key string) (value string, ok bool, err error)
    Put(ns, key, value string) error
    Delete(ns, key string) error
    List(ns, prefix, cursor string, limit int) (keys []string, nextCursor string, err error)
}

type DBBackend interface {
    Query(sql string, params []any) (rows []map[string]any, err error)
    Exec(sql string, params []any) (changes, lastInsertID int64, err error)
}

// Optional: a DBBackend that also returns a read's columns in order.
type DBRowsBackend interface {
    DBBackend
    QueryRows(sql string, params []any) (columns []string, rows [][]any, err error)
}
```

```go
handler, _ := workers.Register(rt, "w.ts", src,
    workers.WithKVBackend(myRedisKV),
    workers.WithDBBackend(myPostgres),
)
```

A `DBBackend` that also has `QueryRows` (a `DBRowsBackend`, as the SQLite one is) gives env.DB's rows their keys in the order of the SELECT's columns, as D1 does, and makes `raw()` work. With `Query` alone a row's keys come sorted, because a Go map has no order, and `raw()` throws.

Implementations must be safe for concurrent use. Supplying a backend together with `WithSQLite` for the same binding is rejected. There is a third interface, `BlobBackend` (`WithBlobBackend`), for object-storage bindings (`env.<bucket>.get/put/delete/list`).

### Invent your own bindings

Anything a platform binding does (`env.QUEUE.send`, `env.EMAIL.send`, `env.AI.run`) is a few lines of Go. Register a callback, then add a small JavaScript facade with `WithExtraEnvJS`. Handler code then uses `env.EMAIL` like any other binding:

```go
rt.RegisterFunc("__env_email_send", func(args []any) (any, error) {
    // wire up SMTP, SendGrid or SES here
    return nil, myMailer.Send(args[0])
})

handler, _ := workers.Register(rt, "w.ts", src,
    workers.WithExtraEnvJS(`
        globalThis.__extraEnvBindings = function (env) {
            env.EMAIL = { send: (opts) => __env_email_send(opts) };
        };
    `),
)
```

The walkthrough, with TypeScript types and the pattern for stacking several bindings, is [`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md). A runnable example is [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding).

### More options

| Option | What it does |
|--------|--------------|
| `WithCrons(exprs...)` | Cron expressions that fire the module's `scheduled(event, env, ctx)` function. A `cron` field in the module's default export works too. |
| `WithFetchFunc(fn)` | Replaces `fetch` for this worker with your own function, to route outgoing requests through a proxy or a policy. |
| `WithExtraEnvJS(js)` | Extends `env`, as shown above. |
| `WithErrorStacks()` | Answers a fetch handler's uncaught exception with the error and its stack in the body of the 500 response, for development. Without it the body is `Internal Server Error`. The error goes to `console.error` either way. |

### Several runtimes, one transpile

`workers.Prepare` transpiles and bundles a module once. `workers.AttachPrepared` binds the result to each runtime, so serving one entry on N runtimes costs one esbuild run:

```go
prepared, err := workers.Prepare("worker.ts", src)
for i := 0; i < n; i++ {
    rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
    h, _ := workers.AttachPrepared(rt, prepared, workers.WithSQLite(".ramune/data.db"))
    // give h to your load balancer
}
```

### Read `ramune.toml`

`workers.LoadRamuneTOML` parses the same `ramune.toml` as the CLI (dependencies, permissions, `kv_namespaces`, secrets prefix). `workers.ApplyRamuneTOML` turns it into the pieces you pass on:

```go
cfg, _ := workers.LoadRamuneTOML("ramune.toml") // nil, nil when the file is missing
derived, _ := workers.ApplyRamuneTOML(cfg)

rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.WithFetch(),
    ramune.WithPermissions(derived.Permissions),
    ramune.Dependencies(derived.Dependencies...),
)
handler, _ := workers.Register(rt, "worker.ts", src, derived.Options...)
```

### Types for your editor

[`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts) declares `Env`, `ExecutionContext`, `ScheduledEvent`, `D1Database`, `KVNamespace` and `WorkersHandler`. Copy it into your project, or add it to `types` in `tsconfig.json`, and handlers type-check:

```ts
export default {
  async fetch(request, env, ctx) { /* ... */ },
} satisfies WorkersHandler;
```

## Next steps

- [Serve Workers-style handlers](../cli/serve.md): the same modules from the command line.
- [Use every core](pool.md): run many runtimes in parallel.
- [Run untrusted code safely](security.md): permissions for handler code.
- [`workers` package reference](https://pkg.go.dev/github.com/i2y/ramune/workers)

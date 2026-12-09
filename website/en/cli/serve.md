# Serve Workers-style handlers

`ramune serve` runs a Cloudflare Workers-style module, an ES module whose default export has a `fetch(request, env, ctx)` method, as an HTTP server on your own machine. It wires up `env.KV`, `env.DB`, `env.SECRETS` and `ctx.waitUntil` for you, with no Wrangler, no Node.js and no account.

## Serve a handler

```ts title="worker.ts"
export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    const url = new URL(request.url);
    return Response.json({ hello: url.searchParams.get("name") ?? "world" });
  },
} satisfies WorkersHandler;
```

```console
$ ramune serve worker.ts
ramune serve worker.ts on http://localhost:3000 (1 worker)
```

```console
$ curl "http://localhost:3000/?name=Ada"
{"hello":"Ada"}
```

```bash
ramune serve worker.ts                     # listen on :3000
ramune serve --port 8080 worker.ts         # another port
ramune serve --workers 4 worker.ts         # 4 runtimes, requests round-robined
ramune serve --sqlite :memory: worker.ts   # env.DB and env.KV that vanish on exit
ramune serve --error-stacks worker.ts      # 500 responses show the error and its stack
```

++ctrl+c++ (or `SIGTERM`) stops the server after the requests in flight finish, waiting at most 5 seconds.

!!! note "Run it from the directory of your entry file"
    `ramune serve` reads `ramune.toml` and `.env` from the current directory, and resolves the entry's relative imports (`import { x } from "./lib.ts"`) from the current directory too. `cd` to the entry's directory first.

??? info "Type declarations"
    `Env`, `ExecutionContext`, `ScheduledEvent` and `WorkersHandler` are declared in [`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts). Copy it into your project (or list it in `tsconfig.json`'s `types`) so your editor knows them. Ramune itself only strips the types.

## What a handler can export

```ts
export default {
  route: "/api/hello",          // optional: which paths it serves
  cron: "0 * * * *",            // optional: when scheduled() runs
  async fetch(request, env, ctx) { /* ... */ },
  async scheduled(event, env, ctx) { /* ... */ },
} satisfies WorkersHandler;
```

`route`
:   A Go [`http.ServeMux`](https://pkg.go.dev/net/http#ServeMux) pattern such as `/api/hello`, `/posts/{id}` or `/files/{rest...}`. Other paths answer `404 page not found`. Without `route`, the handler gets every path.

`fetch(request, env, ctx)`
:   Gets a standard `Request` and returns a `Response` (or a Promise of one). An exception answers `500 Internal Server Error` and goes to standard error with its stack, which on Ekuma, the default engine, ends with your handler's frames, without those of the runtime that called it. `--error-stacks` puts the error and its stack in the response's body instead, for development: the stack shows file paths and code to whoever sent the request. A streamed body that fails after its status went out ends the response before its end, so the client cannot take it for complete.

`scheduled(event, env, ctx)` and `cron`
:   Run on a schedule; see [Run code on a schedule](#run-code-on-a-schedule).

Frameworks with a Workers-style `fetch` work as they are. With [Hono](https://hono.dev), export the app: `export default app`. See [`examples/workers/hono-hello.ts`](https://github.com/i2y/ramune/blob/main/examples/workers/hono-hello.ts) and [Web apps with Hono](../apps/web.md).

## Store data in env.KV

```ts title="counter.ts"
export default {
  async fetch(request: Request, env: Env) {
    const count = Number((await env.KV.get("visits")) ?? 0) + 1;
    await env.KV.put("visits", String(count));
    await env.KV.put("user:ada", { name: "Ada" });
    const user = await env.KV.get("user:ada", { type: "json" });
    const listed = await env.KV.list({ prefix: "user:" });
    return Response.json({ count, user, listed });
  },
};
```

```console
$ curl http://localhost:3000/
{"count":1,"user":{"name":"Ada"},"listed":{"keys":[{"name":"user:ada"}],"list_complete":true}}
$ curl http://localhost:3000/
{"count":2,"user":{"name":"Ada"},"listed":{"keys":[{"name":"user:ada"}],"list_complete":true}}
```

| Method | What it does |
|---|---|
| `get(key)` | The stored string, or `null`. |
| `get(key, { type: "json" })` | The stored value parsed as JSON, or `null`. |
| `put(key, value)` | Stores a string; objects are stored as JSON. |
| `delete(key)` | Removes the key. |
| `list({ prefix, cursor, limit })` | `{ keys: [{ name }], list_complete, cursor }`, sorted by key, at most `limit` (1000 by default) at a time. Pass `cursor` back to get the next page. |
| `namespace(name)` | Another KV namespace in the same store. |

## Query SQL with env.DB

`env.DB` has the shape of Cloudflare D1's API:

```ts title="notes.ts"
export default {
  async fetch(request: Request, env: Env) {
    env.DB.exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, body TEXT)");
    const info = await env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind("hello").run();
    const { results } = await env.DB.prepare("SELECT * FROM notes").all();
    const count = await env.DB.prepare("SELECT COUNT(*) AS n FROM notes").first("n");
    return Response.json({ info, results, count });
  },
};
```

```console
$ curl http://localhost:3000/
{"info":{"meta":{"changes":1,"last_row_id":1},"success":true},"results":[{"id":1,"body":"hello"}],"count":1}
```

- `prepare(sql).bind(...values)` binds `?` placeholders in order.
- `.all()` returns `{ results, success }`, `.first()` the first row or `null` (`.first("column")` one value), `.run()` `{ success, meta: { changes, last_row_id } }`. A row's keys come in the order of the statement's columns.
- `.raw()` returns each row as the array of its values, and `.raw({ columnNames: true })` puts the array of the columns' names first.
- `exec(sql)` runs a statement without parameters.

!!! note "Differences from D1"
    - The methods return their results directly, not Promises. `await` works on them as shown, but `.then()` does not.
    - `batch()` is not implemented, and `.all()` has no `meta`.

### Where the data lives

`env.KV` and `env.DB` share one SQLite file, `.ramune/data.db` in the current directory, which `ramune serve` creates. It is a single-node local database, not Cloudflare's replicated D1 or eventually consistent Workers KV.

- `--sqlite <path>` uses another file, and `--sqlite :memory:` a database that disappears when the server stops.
- `--no-sqlite` turns `env.DB` and `env.KV` off; reading them then throws.
- For Postgres, Redis, DynamoDB or anything else, embed Ramune in Go and plug in your own `DBBackend` and `KVBackend`: see [HTTP servers and Workers](../go/http.md).

## Read secrets from env.SECRETS

`env.SECRETS` holds every environment variable whose name starts with `RAMUNE_SECRET_`, with that prefix removed:

```console
$ RAMUNE_SECRET_API_KEY=sk-test ramune serve worker.ts
```

```ts
const key = env.SECRETS.API_KEY; // "sk-test"
```

The object is read-only. `.env` files work too (see [Load environment variables from .env](run.md#load-environment-variables-from-env)). `--secrets-prefix MYAPP_` (or `prefix` under `[secrets]` in `ramune.toml`) changes the prefix.

## Keep working after the response with ctx.waitUntil

```ts title="waituntil.ts"
let lastBackgroundAt: string | null = null;

export default {
  route: "/api/waituntil",

  async fetch(_request: Request, _env: unknown, ctx: { waitUntil(p: Promise<unknown>): void }): Promise<Response> {
    ctx.waitUntil(
      new Promise<void>((resolve) => {
        setTimeout(() => {
          lastBackgroundAt = new Date().toISOString();
          console.log("[waituntil] background task finished at", lastBackgroundAt);
          resolve();
        }, 1000);
      }),
    );
    return Response.json({ queued: true, lastBackgroundAt });
  },
};
```

```console
$ curl http://localhost:3000/api/waituntil
{"queued":true,"lastBackgroundAt":null}
$ curl http://localhost:3000/api/waituntil
{"queued":true,"lastBackgroundAt":"2026-12-08T17:54:50.174Z"}
```

The response goes out at once, and the runtime keeps running the Promises you passed to `ctx.waitUntil()`, for at most 30 seconds. `--wait-until-timeout 2m` changes the limit, and `--wait-until-timeout 0` removes it. `ctx.passThroughOnException()` exists and does nothing.

## Stream a response

Return a `ReadableStream` body, for example for Server-Sent Events:

```ts title="sse.ts"
export default {
  route: "/api/sse",

  async fetch(): Promise<Response> {
    const encoder = new TextEncoder();
    const stream = new ReadableStream({
      async start(controller) {
        for (let i = 0; i < 5; i++) {
          controller.enqueue(encoder.encode(`data: tick ${i} at ${new Date().toISOString()}\n\n`));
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

```console
$ curl -N http://localhost:3000/api/sse
data: tick 0 at 2026-12-08T17:54:59.344Z

data: tick 1 at 2026-12-08T17:54:59.647Z
...
```

Each chunk reaches the client as it is enqueued.

## Run code on a schedule

```ts title="cleanup.ts"
export default {
  cron: "*/15 * * * *",
  async scheduled(event: ScheduledEvent, env: Env, ctx: ExecutionContext) {
    console.log("cleanup at", new Date(event.scheduledTime).toISOString(), event.cron);
  },
  async fetch() {
    return new Response("ok\n");
  },
} satisfies WorkersHandler;
```

`cron` takes the five standard fields (minute, hour, day of month, month, day of week, in local time) as numbers, with `*`, lists (`1,15`), ranges (`1-5`) and steps (`*/15`). `event` holds `cron` and `scheduledTime` (milliseconds since the epoch). Errors thrown by `scheduled` are logged.

Schedules run at their times, also on a server that gets no requests, and never at the same time as a request on the same runtime. With `--workers N`, each due time runs `scheduled` once, on one of the runtimes.

## Configure with ramune.toml

An optional `ramune.toml` in the current directory declares packages, permissions, extra KV bindings and the secrets prefix:

```toml title="ramune.toml"
[dependencies]
hono = "*"

[permissions]
net = "granted"
read = "denied"

[[kv_namespaces]]
binding = "SESSIONS"
namespace = "sessions"

[secrets]
prefix = "RAMUNE_SECRET_"
```

`[dependencies]`
:   npm packages to load, as with `-p`. Only the names count: Ramune loads each package's latest version whatever version you write.

`[permissions]`
:   `net`, `read`, `write`, `env` and `run`, each `"granted"` (the default) or `"denied"`, and the lists `net_hosts`, `read_paths`, `write_paths`, `env_vars` and `run_cmds`, which allow only what they list. See [Sandbox a server](sandbox.md#sandbox-a-server).

`[[kv_namespaces]]`
:   Adds `env.<binding>`, a KV store over the named namespace of the same SQLite file. With the file above, the handler can call `env.SESSIONS.put("abc", "logged-in")`.

`[secrets]`
:   `prefix` replaces `RAMUNE_SECRET_`.

`--config <path>` reads another file, and `--no-config` ignores `ramune.toml`. Packages from `-p` and from `[dependencies]` are merged.

## Options

| Option | Default | What it does |
|---|---|---|
| `--port <n>` | `3000` | The port to listen on. |
| `--workers <n>` | `1` | How many runtimes serve requests, in turn. |
| `--sqlite <path>` | `.ramune/data.db` | The SQLite file of `env.DB` and `env.KV`; `:memory:` for one in memory. |
| `--no-sqlite` | | Turns `env.DB` and `env.KV` off. |
| `--config <path>` | `ramune.toml` | The config file. |
| `--no-config` | | Ignores the config file. |
| `--secrets-prefix <p>` | `RAMUNE_SECRET_` | The prefix of `env.SECRETS` variables. |
| `--wait-until-timeout <d>` | `30s` | How long `ctx.waitUntil` work may run; `0` for no limit. |
| `--env-file <file>` | `.env`, `.env.local` | Where environment variables come from. |
| `--error-stacks` | | Answers an exception with the error and its stack in the body of the 500 response, for development. |
| `-p <package>` | | An npm package to load; repeatable. |
| `--sandbox`, `--allow-*` | | Permissions; see [Sandbox untrusted code](sandbox.md). |

## Use several cores

```bash
ramune serve --workers 4 worker.ts
```

Each worker is a separate runtime with its own copy of your module, so module-level variables are per worker. `env.KV` and `env.DB` are shared, because all workers use the same SQLite file. Requests go to the workers in turn.

## Know the scope

`ramune serve` gives you the shape of Cloudflare Workers, not Cloudflare's platform:

- **Built in:** `fetch`, `route`, `env.KV`, `env.DB` (the subset above), `env.SECRETS`, `ctx.waitUntil`, `scheduled` and `cron`, and the WinterTC web APIs (`fetch`, `Request`, `Response`, `Headers`, streams, `crypto.subtle` and more; see [Web APIs](../reference/web.md)).
- **Partial:** `env.DB` lacks `batch()` and the `meta` of `.all()`. The default stores are one local SQLite file.
- **Bring your own:** Durable Objects, Queues, R2, AI Gateway, Service Bindings and Hyperdrive are not built in. Write them as a Go callback plus a small JavaScript facade, and add bindings such as `env.QUEUE` or `env.EMAIL` the same way: see [`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md) and the runnable [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding).

More handlers (hello, SSE, Hono and an HTML guestbook) are in [`examples/workers/`](https://github.com/i2y/ramune/tree/main/examples/workers), and a walkthrough of a Hono app in [Web apps with Hono](../apps/web.md). To serve the same modules from your own Go program, see [HTTP servers and Workers](../go/http.md).

## Next steps

- [HTTP servers and Workers](../go/http.md): embed Workers-style modules in Go and plug in your own stores.
- [Sandbox untrusted code](sandbox.md): restrict what a handler can reach.
- [Use every core](../go/pool.md): how Ramune runs runtimes in parallel.

# Web apps with Hono

[Hono](https://hono.dev/) runs on Ramune unchanged. A Hono app is a `fetch(request, env, ctx)` handler, which is what [`ramune serve`](../cli/serve.md) runs, so the app's `c.env` holds Ramune's `env.DB`, `env.KV` and `env.SECRETS`. This page builds a small notes app: an HTML page with a form, and a JSON API, over a SQLite database.

## Create the project

```bash
mkdir notes && cd notes
ramune add hono
```

`ramune add` writes `package.json` and `ramune.lock`, and installs Hono into `node_modules` (see [Packages and bundles](../cli/packages.md)).

## Write the app

```ts title="app.ts"
import { Hono } from "hono";
import { html } from "hono/html";
import { logger } from "hono/logger";

type Note = { id: number; body: string };

const app = new Hono<{ Bindings: Env }>();

app.use(logger());

// Create the table once per runtime, before the first request uses it.
let ready = false;
app.use(async (c, next) => {
  if (!ready) {
    c.env.DB.exec("CREATE TABLE IF NOT EXISTS notes (id INTEGER PRIMARY KEY, body TEXT NOT NULL)");
    ready = true;
  }
  await next();
});

app.get("/", async (c) => {
  const { results } = await c.env.DB.prepare("SELECT id, body FROM notes ORDER BY id").all<Note>();
  return c.html(html`<!doctype html>
    <title>Notes</title>
    <h1>Notes</h1>
    <ul>
      ${results.map((note) => html`<li>${note.body}</li>`)}
    </ul>
    <form method="post" action="/notes">
      <input name="body" required>
      <button>Add</button>
    </form>`);
});

app.post("/notes", async (c) => {
  const form = await c.req.parseBody();
  await c.env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind(String(form.body)).run();
  return c.redirect("/");
});

app.get("/api/notes", async (c) => {
  const { results } = await c.env.DB.prepare("SELECT id, body FROM notes ORDER BY id").all<Note>();
  return c.json(results);
});

app.post("/api/notes", async (c) => {
  const { body } = await c.req.json<{ body?: string }>();
  if (!body) return c.json({ error: "body is required" }, 400);
  const { meta } = await c.env.DB.prepare("INSERT INTO notes (body) VALUES (?)").bind(body).run();
  return c.json({ id: meta.last_row_id, body }, 201);
});

export default app;
```

- `c.env.DB` is `env.DB` of `ramune serve`: SQLite with the API of Cloudflare D1, stored in `.ramune/data.db` in the current directory (see [Query SQL with env.DB](../cli/serve.md#query-sql-with-envdb)).
- The `html` tag of `hono/html` escapes the values it inserts, so a note cannot add markup to the page.
- `Env` is declared in [`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts). Copy it into the project so that your editor knows `c.env.DB`; Ramune itself only strips the types.

## Run it

```console
$ ramune serve app.ts
ramune serve app.ts on http://localhost:3000 (1 worker)
```

Open <http://localhost:3000/> in a browser and add a note, or use the JSON API:

```console
$ curl -X POST localhost:3000/api/notes -H 'content-type: application/json' -d '{"body":"Buy milk"}'
{"id":1,"body":"Buy milk"}
$ curl -X POST localhost:3000/api/notes -H 'content-type: application/json' -d '{}'
{"error":"body is required"}
$ curl localhost:3000/api/notes
[{"body":"Buy milk","id":1}]
```

Hono's `logger()` prints each request on the server's terminal:

```text
<-- POST /api/notes
--> POST /api/notes 201 2ms
```

The notes stay in `.ramune/data.db` when the server stops. `ramune serve --sqlite :memory: app.ts` keeps them in memory instead.

## Test the routes

`app.request()` hands the app a request without a server, and its third argument is the app's `env`. A stand-in for `env.DB` with the methods the app calls is enough:

```ts title="app.test.ts"
import { expect, test } from "bun:test";
import app from "./app";

// A stand-in for env.DB with the D1 methods the app calls.
function fakeDB() {
  const notes: { id: number; body: string }[] = [];
  return {
    exec() {},
    prepare() {
      let params: unknown[] = [];
      const statement = {
        bind(...values: unknown[]) {
          params = values;
          return statement;
        },
        async all() {
          return { results: notes };
        },
        async run() {
          const id = notes.length + 1;
          notes.push({ id, body: String(params[0]) });
          return { meta: { last_row_id: id } };
        },
      };
      return statement;
    },
  };
}

test("POST /api/notes adds a note that GET lists", async () => {
  const env = { DB: fakeDB() };
  const created = await app.request("/api/notes", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ body: "Buy milk" }),
  }, env);
  expect(created.status).toBe(201);
  const list = await app.request("/api/notes", {}, env);
  expect(await list.json()).toEqual([{ id: 1, body: "Buy milk" }]);
});

test("POST /api/notes without a body is a 400", async () => {
  const res = await app.request("/api/notes", { method: "POST", body: "{}" }, { DB: fakeDB() });
  expect(res.status).toBe(400);
});
```

```console
$ ramune test
 app.test.ts
<-- POST /api/notes
--> POST /api/notes 201 0ms
<-- GET /api/notes
--> GET /api/notes 200 0ms
<-- POST /api/notes
--> POST /api/notes 400 0ms
  ✓ POST /api/notes adds a note that GET lists (1ms)
  ✓ POST /api/notes without a body is a 400 (0ms)

 2 passed (173ms)
```

## Use every core

```bash
ramune serve --workers 4 app.ts
```

Each worker runs its own copy of the app, and all of them use the same database file. The `ready` flag in `app.ts` is per worker, and `CREATE TABLE IF NOT EXISTS` makes the second and later runs harmless.

The whole app is in [`examples/hono-notes/`](https://github.com/i2y/ramune/tree/main/examples/hono-notes).

## Next steps

- [Serve Workers-style handlers](../cli/serve.md): `env.KV`, secrets, `ctx.waitUntil`, schedules and `ramune.toml`.
- [HTTP servers and Workers](../go/http.md): serve the same app from your own Go program, with your own database behind `env.DB`.
- [Test](../cli/test.md): the matchers, mocks and options of `ramune test`.

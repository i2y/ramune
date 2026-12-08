# Hono で作る Web アプリ

[Hono](https://hono.dev/) は、手を加えずに Ramune で動きます。Hono のアプリは `fetch(request, env, ctx)` のハンドラで、これは [`ramune serve`](../cli/serve.md) が動かす形そのものです。そのため、アプリの `c.env` には、Ramune の `env.DB`、`env.KV`、`env.SECRETS` が入ります。このページでは、小さなメモのアプリを作ります。フォームのある HTML のページと、JSON の API を、SQLite のデータベースの上に載せたものです。

## プロジェクトを作る {#create-the-project}

```bash
mkdir notes && cd notes
ramune add hono
```

`ramune add` は `package.json` と `ramune.lock` を書き出し、Hono を `node_modules` にインストールします（「[パッケージとバンドル](../cli/packages.md)」を参照）。

## アプリを書く {#write-the-app}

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

- `c.env.DB` は、`ramune serve` の `env.DB` です。Cloudflare D1 の API を持つ SQLite で、カレントディレクトリの `.ramune/data.db` に保存されます（「[`env.DB` で SQL を実行する](../cli/serve.md#query-sql-with-envdb)」を参照）。
- `hono/html` の `html` タグは、埋め込む値をエスケープします。そのため、メモの内容がページにマークアップを加えることはありません。
- `Env` は [`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts) で宣言しています。エディタに `c.env.DB` を認識させるには、このファイルをプロジェクトにコピーしてください。Ramune 自身は型を取り除くだけです。

## 動かす {#run-it}

```console
$ ramune serve app.ts
ramune serve app.ts on http://localhost:3000 (1 worker)
```

ブラウザで <http://localhost:3000/> を開いてメモを追加するか、JSON の API を使います。

```console
$ curl -X POST localhost:3000/api/notes -H 'content-type: application/json' -d '{"body":"Buy milk"}'
{"id":1,"body":"Buy milk"}
$ curl -X POST localhost:3000/api/notes -H 'content-type: application/json' -d '{}'
{"error":"body is required"}
$ curl localhost:3000/api/notes
[{"body":"Buy milk","id":1}]
```

Hono の `logger()` は、リクエストごとに、サーバーのターミナルへ 1 行ずつ出力します。

```text
<-- POST /api/notes
--> POST /api/notes 201 2ms
```

サーバーを止めても、メモは `.ramune/data.db` に残ります。`ramune serve --sqlite :memory: app.ts` とすれば、メモリの中にだけ置きます。

## ルートをテストする {#test-the-routes}

`app.request()` は、サーバーを立てずにアプリへリクエストを渡します。3 番目の引数が、アプリの `env` です。`env.DB` の代わりには、アプリが呼ぶメソッドだけを持つオブジェクトで足ります。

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

## すべてのコアを使う {#use-every-core}

```bash
ramune serve --workers 4 app.ts
```

ワーカーはそれぞれアプリのコピーを動かし、すべてのワーカーが同じデータベースのファイルを使います。`app.ts` の `ready` フラグはワーカーごとのものですが、`CREATE TABLE IF NOT EXISTS` なので、2 回目以降の実行は何もしません。

アプリの全体は [`examples/hono-notes/`](https://github.com/i2y/ramune/tree/main/examples/hono-notes) にあります。

## 次のステップ {#next-steps}

- [Workers 形式のハンドラを動かす](../cli/serve.md)：`env.KV`、シークレット、`ctx.waitUntil`、スケジュール、`ramune.toml`。
- [HTTP サーバーと Workers](../go/http.md)：同じアプリを自分の Go のプログラムから配信する。`env.DB` の裏には自分のデータベースを置ける。
- [テストする](../cli/test.md)：`ramune test` のマッチャー、モック、オプション。

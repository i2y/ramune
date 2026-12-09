# Workers 形式のハンドラを動かす

`ramune serve` は、Cloudflare Workers 形式のモジュールを、自分のマシンの HTTP サーバーとして動かします。Workers 形式のモジュールとは、default export に `fetch(request, env, ctx)` メソッドを持つ ES モジュールのことです。`env.KV`、`env.DB`、`env.SECRETS`、`ctx.waitUntil` もあらかじめ用意されます。Wrangler も Node.js もアカウントも要りません。

## ハンドラを動かす {#serve-a-handler}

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
ramune serve worker.ts                     # :3000 で待ち受ける
ramune serve --port 8080 worker.ts         # 別のポートで待ち受ける
ramune serve --workers 4 worker.ts         # 4 つのランタイムにラウンドロビンで振り分ける
ramune serve --sqlite :memory: worker.ts   # 終了すると消える env.DB と env.KV を使う
ramune serve --error-stacks worker.ts      # 500 の応答にエラーとスタックを載せる
```

++ctrl+c++（または `SIGTERM`）を受けると、サーバーは処理中のリクエストが終わるのを待ってから止まります。待つのは最大 5 秒です。

!!! note "エントリファイルのディレクトリで実行する"
    `ramune serve` は、`ramune.toml` と `.env` をカレントディレクトリから読み込みます。エントリの相対パスの import（`import { x } from "./lib.ts"`）も、カレントディレクトリを基準に解決します。先にエントリのディレクトリへ `cd` してください。

??? info "型宣言"
    `Env`、`ExecutionContext`、`ScheduledEvent`、`WorkersHandler` は [`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts) で宣言されています。エディタがこれらの型を知るように、このファイルをプロジェクトにコピーしてください（または `tsconfig.json` の `types` に加えてください）。Ramune 自身は型を取り除くだけです。

## ハンドラがエクスポートできるもの {#what-a-handler-can-export}

```ts
export default {
  route: "/api/hello",          // 省略可。受け持つパス
  cron: "0 * * * *",            // 省略可。scheduled() を動かすタイミング
  async fetch(request, env, ctx) { /* ... */ },
  async scheduled(event, env, ctx) { /* ... */ },
} satisfies WorkersHandler;
```

`route`
:   Go の [`http.ServeMux`](https://pkg.go.dev/net/http#ServeMux)（英語）のパターンです（`/api/hello`、`/posts/{id}`、`/files/{rest...}` など）。ほかのパスには `404 page not found` と応答します。`route` がなければ、ハンドラはすべてのパスを受け取ります。

`fetch(request, env, ctx)`
:   標準の `Request` を受け取り、`Response`（またはその Promise）を返します。例外が起きると `500 Internal Server Error` で応答し、エラーとそのスタックを標準エラーに出します。標準のエンジンの Ekuma では、スタックはハンドラのフレームで終わり、ハンドラを呼び出したランタイムのフレームは含みません。`--error-stacks` を付けると、エラーとスタックを応答の本文に載せます。スタックからはファイルのパスやコードが、リクエストを送った人に見えるので、開発中だけに使ってください。ストリームで返している本文が、ステータスを送ったあとで失敗したときは、応答を途中で打ち切ります。クライアントが不完全な応答を完全なものと取り違えないためです。

`scheduled(event, env, ctx)` と `cron`
:   スケジュールに従って動きます。「[決まった時刻にコードを動かす](#run-code-on-a-schedule)」を参照してください。

Workers 形式の `fetch` を持つフレームワークは、そのまま使えます。[Hono](https://hono.dev) なら、アプリを export します（`export default app`）。[`examples/workers/hono-hello.ts`](https://github.com/i2y/ramune/blob/main/examples/workers/hono-hello.ts) と「[Hono で作る Web アプリ](../apps/web.md)」を参照してください。

## `env.KV` にデータを保存する {#store-data-in-envkv}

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

| メソッド | 動作 |
|---|---|
| `get(key)` | 保存した文字列を返す。なければ `null` |
| `get(key, { type: "json" })` | 保存した値を JSON として解析して返す。なければ `null` |
| `put(key, value)` | 文字列を保存する。オブジェクトは JSON にして保存する |
| `delete(key)` | キーを削除する |
| `list({ prefix, cursor, limit })` | `{ keys: [{ name }], list_complete, cursor }` を返す。キーの順に並び、1 回に最大 `limit` 個（既定は 1000）。次のページを得るには、受け取った `cursor` を渡す |
| `namespace(name)` | 同じストアの中の、別の KV 名前空間を返す |

## `env.DB` で SQL を実行する {#query-sql-with-envdb}

`env.DB` は、Cloudflare D1 の API と同じ形をしています。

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

- `prepare(sql).bind(...values)` は、`?` のプレースホルダに順に値をバインドします。
- `.all()` は `{ results, success }` を返します。`.first()` は最初の行か `null` を（`.first("column")` なら 1 つの値を）、`.run()` は `{ success, meta: { changes, last_row_id } }` を返します。行のキーは、文の列の順に並びます。
- `.raw()` は、各行を値の配列にして返します。`.raw({ columnNames: true })` なら、列名の配列が先頭に付きます。
- `exec(sql)` は、パラメータのない文を実行します。

!!! note "D1 との違い"
    - メソッドは、Promise ではなく結果そのものを返します。上の例のように `await` は使えますが、`.then()` は使えません。
    - `batch()` は実装されていません。`.all()` の結果には `meta` がありません。

### データの保存場所 {#where-the-data-lives}

`env.KV` と `env.DB` は、カレントディレクトリの `.ramune/data.db` という 1 つの SQLite ファイルを共有します。このファイルは `ramune serve` が作ります。1 台のマシンで動くローカルのデータベースなので、Cloudflare のレプリケーションされる D1 や、結果整合性の Workers KV とは違います。

- `--sqlite <path>` を指定すると別のファイルを、`--sqlite :memory:` を指定するとサーバーが止まると消えるデータベースを使います。
- `--no-sqlite` は `env.DB` と `env.KV` を無効にします。そのときにこれらを読むと、例外が投げられます。
- Postgres、Redis、DynamoDB などを使うなら、Ramune を Go に組み込み、自分の `DBBackend` と `KVBackend` を差し込みます。「[HTTP サーバーと Workers](../go/http.md)」を参照してください。

## `env.SECRETS` からシークレットを読む {#read-secrets-from-envsecrets}

`env.SECRETS` には、名前が `RAMUNE_SECRET_` で始まる環境変数が、接頭辞を除いた名前ですべて入ります。

```console
$ RAMUNE_SECRET_API_KEY=sk-test ramune serve worker.ts
```

```ts
const key = env.SECRETS.API_KEY; // "sk-test"
```

このオブジェクトは読み取り専用です。`.env` ファイルも使えます（「[`.env` から環境変数を読み込む](run.md#load-environment-variables-from-env)」を参照）。接頭辞は `--secrets-prefix MYAPP_`（または `ramune.toml` の `[secrets]` の `prefix`）で変えられます。

## `ctx.waitUntil` で応答の後も処理を続ける {#keep-working-after-the-response-with-ctxwaituntil}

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

応答はすぐに返ります。ランタイムは、`ctx.waitUntil()` に渡した Promise を最長 30 秒まで動かし続けます。上限は `--wait-until-timeout 2m` のように変えられ、`--wait-until-timeout 0` にすると上限がなくなります。`ctx.passThroughOnException()` もありますが、何もしません。

## 応答をストリーミングする {#stream-a-response}

本文が `ReadableStream` の応答を返します。Server-Sent Events にも使えます。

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

各チャンクは、enqueue した時点でクライアントに届きます。

## 決まった時刻にコードを動かす {#run-code-on-a-schedule}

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

`cron` には、標準の 5 つのフィールド（分、時、日、月、曜日）を数値で書きます。時刻はローカル時刻です。`*`、リスト（`1,15`）、範囲（`1-5`）、間隔（`*/15`）も使えます。`event` には `cron` と `scheduledTime`（エポックからのミリ秒）が入ります。`scheduled` が投げたエラーは、ログに出力されます。

スケジュールは、リクエストの来ないサーバーでも時刻どおりに動きます。同じランタイムでリクエストの処理と同時に動くことはありません。`--workers N` のときも、`scheduled` は時刻ごとに 1 回だけ、どれか 1 つのランタイムで動きます。

## `ramune.toml` で設定する {#configure-with-ramunetoml}

`ramune.toml` は省略できる設定ファイルです。カレントディレクトリに置くと、パッケージ、権限、追加の KV バインディング、シークレットの接頭辞を宣言できます。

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
:   `-p` と同じように読み込む npm パッケージです。意味を持つのは名前だけです。どのバージョンを書いても、Ramune は各パッケージの最新版を読み込みます。

`[permissions]`
:   `net`、`read`、`write`、`env`、`run` のそれぞれに、`"granted"`（既定）か `"denied"` を指定します。リストの `net_hosts`、`read_paths`、`write_paths`、`env_vars`、`run_cmds` は、並べたものだけを許可します。「[サーバーをサンドボックスで動かす](sandbox.md#sandbox-a-server)」を参照してください。

`[[kv_namespaces]]`
:   `env.<binding>` を追加します。同じ SQLite ファイルの中の、指定した名前空間を使う KV ストアです。上のファイルなら、ハンドラから `env.SESSIONS.put("abc", "logged-in")` を呼べます。

`[secrets]`
:   `prefix` が `RAMUNE_SECRET_` の代わりになります。

`--config <path>` で別のファイルを読み込み、`--no-config` で `ramune.toml` を無視します。`-p` のパッケージと `[dependencies]` のパッケージは、まとめて読み込まれます。

## オプション {#options}

| オプション | 既定値 | 動作 |
|---|---|---|
| `--port <n>` | `3000` | 待ち受けるポート |
| `--workers <n>` | `1` | リクエストを順番に受け持つランタイムの数 |
| `--sqlite <path>` | `.ramune/data.db` | `env.DB` と `env.KV` の SQLite ファイル。`:memory:` ならメモリ上のデータベース |
| `--no-sqlite` | | `env.DB` と `env.KV` を無効にする |
| `--config <path>` | `ramune.toml` | 設定ファイル |
| `--no-config` | | 設定ファイルを無視する |
| `--secrets-prefix <p>` | `RAMUNE_SECRET_` | `env.SECRETS` に入れる変数の接頭辞 |
| `--wait-until-timeout <d>` | `30s` | `ctx.waitUntil` の処理を続けられる時間。`0` なら無制限 |
| `--error-stacks` | | 例外が起きたとき、500 の応答の本文にエラーとスタックを載せる。開発用 |
| `--env-file <file>` | `.env`、`.env.local` | 環境変数を読み込むファイル |
| `-p <package>` | | 読み込む npm パッケージ。繰り返し指定できる |
| `--sandbox`、`--allow-*` | | 権限。「[信頼できないコードを隔離する](sandbox.md)」を参照 |

## 複数のコアを使う {#use-several-cores}

```bash
ramune serve --workers 4 worker.ts
```

各ワーカーは、モジュールのコピーを持つ別々のランタイムです。そのため、モジュールのトップレベルの変数は、ワーカーごとに別のものになります。`env.KV` と `env.DB` は共有されます。どのワーカーも同じ SQLite ファイルを使うからです。リクエストは、ワーカーに順番に振り分けられます。

## 対応している範囲 {#know-the-scope}

`ramune serve` が提供するのは Cloudflare Workers の形であって、Cloudflare のプラットフォームではありません。

- **組み込み**：`fetch`、`route`、`env.KV`、`env.DB`（上で説明した範囲）、`env.SECRETS`、`ctx.waitUntil`、`scheduled` と `cron`、WinterTC の Web API（`fetch`、`Request`、`Response`、`Headers`、ストリーム、`crypto.subtle` など。「[Web プラットフォーム API](../reference/web.md)」を参照）。
- **一部だけ**：`env.DB` には `batch()` と `.all()` の `meta` がありません。既定の保存先は、ローカルの SQLite ファイル 1 つです。
- **自分で用意するもの**：Durable Objects、Queues、R2、AI Gateway、Service Bindings、Hyperdrive は組み込まれていません。これらは Go のコールバックと JavaScript の薄いラッパーで書けます。`env.QUEUE` や `env.EMAIL` のようなバインディングも、同じ方法で追加できます。[`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md)（英語）と、動かせる例の [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding) を参照してください。

ほかのハンドラの例（hello、SSE、Hono、HTML のゲストブック）は、[`examples/workers/`](https://github.com/i2y/ramune/tree/main/examples/workers) にあります。Hono のアプリを作る手順は、「[Hono で作る Web アプリ](../apps/web.md)」で説明しています。同じモジュールを自分の Go のプログラムから提供するには、「[HTTP サーバーと Workers](../go/http.md)」を参照してください。

## 次のステップ {#next-steps}

- [HTTP サーバーと Workers](../go/http.md)：Workers 形式のモジュールを Go に組み込み、保存先を差し替える。
- [信頼できないコードを隔離する](sandbox.md)：ハンドラが触れられる範囲を制限する。
- [すべてのコアを使う](../go/pool.md)：Ramune がランタイムを並列に動かす仕組み。

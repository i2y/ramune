# HTTP サーバーと Workers

Ramune を組み込んだ Go のプログラムで HTTP を提供する方法は 2 つあります。`Ramune.serve` を使うと、JavaScript のスクリプトがランタイムの中で自分のサーバーを動かします。`workers` パッケージは、Workers 形式のモジュール（`export default { fetch(req, env, ctx) }`）を普通の `http.Handler` に変えます。このハンドラは、どんな Go のサーバーにも載せられます。

## `Ramune.serve` で JavaScript からサーバーを立てる {#serve-from-javascript-with-ramuneserve}

スクリプトからサーバーを起動し、イベントループを回します。ループは、サーバーが止まるまで回り続けます。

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

ハンドラは標準的な `fetch(Request)` 関数で、`Response` を返します。[Hono](https://hono.dev/) などのフレームワークでも使え、`setTimeout` や `await` を使う非同期のハンドラも書けます。

```js
app.get('/slow', async (c) => {
    await new Promise(r => setTimeout(r, 100));
    return c.json({ ok: true });
});
```

`Bun.serve` は `Ramune.serve` の別名です。オプションの一覧は「[Ramune と Bun の API](../reference/bun.md)」にあります。

!!! note "1 つのサーバーに 1 つのスレッド"
    1 つのランタイムは、エンジンの goroutine の上でリクエストを 1 つずつ処理します。ハンドラから自分のサーバーへは `fetch` できません。ハンドラが応答を待っている間に、同じランタイムがそのリクエストに応えなければならないからです。複数のコアを使う方法は「[すべてのコアを使う](pool.md)」を参照してください。

## 任意の Go サーバーに Workers 形式のモジュールを載せる {#mount-a-workers-style-module-in-any-go-server}

`workers` パッケージは `http.Handler` を返します。`net/http`、chi、Echo、gRPC ゲートウェイなど、ハンドラを受け取るものなら何にでも組み込めます。

まずモジュールを書きます。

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

次に登録します。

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

`Register` は TypeScript をトランスパイルし、モジュールをバンドルして、`rt` で評価します。モジュールの `route` には、Go 1.22 の `ServeMux` のパターン（`/foo/{id}`、`/bar/{rest...}`）を書きます。`route` がなければ、ハンドラはすべてのパスに応答します。Workers 形式のモジュールか普通のスクリプトかは、`workers.IsWorkersStyle(code)` で判定できます。

コマンドラインでは、`ramune serve` がファイルと `ramune.toml` からここまでの作業をすべて行います。「[Workers 形式のハンドラを動かす](../cli/serve.md)」を参照してください。

### 応答の後も処理を続ける（`ctx.waitUntil`） {#respond-after-the-response-ctxwaituntil}

`ctx.waitUntil(promise)` を使うと、応答を送った後も処理を続けられます。HTTP の応答はすぐに返り、残りの Promise は実行側が最後まで片付けます。待つ時間の上限は `WithWaitUntilTimeout` で決めます（既定は 30 秒。0 以下にすると無期限に待ちます）。

```ts
export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext) {
    ctx.waitUntil(logAnalytics(request)); // 応答は遅れない
    return new Response("ok");
  },
};
```

### ストリーミングと Server-Sent Events {#stream-responses-and-server-sent-events}

本文が `ReadableStream` の `Response` を返します。チャンクは enqueue した時点でクライアントに書き出されるので、Server-Sent Events も追加の作業なしで動きます。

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

### `env.DB` と `env.KV` でデータを保存する {#storage-envdb-and-envkv}

`workers.WithSQLite(path)` は、1 つの SQLite ファイルを使う 2 つのバインディングを用意します。D1 形式の SQL データベースである `env.DB` と、キーバリューストアの `env.KV`（テーブルは `__ramune_kv` の 1 つ）です。プロセスの中だけで使うデータベースにするなら、`":memory:"` を指定します。このオプションがないまま `env.DB` や `env.KV` に触れると、例外が投げられます。

```ts
env.DB.exec("CREATE TABLE IF NOT EXISTS hits (n INTEGER)");
env.DB.prepare("INSERT INTO hits (n) VALUES (?)").bind(1).run();
const rows = env.DB.prepare("SELECT COUNT(*) AS c FROM hits").all(); // { results: [...] }

env.KV.put("config", { theme: "dark" });
const cfg = env.KV.get("config", { type: "json" });
const keys = env.KV.list({ prefix: "msg:", limit: 200 }); // { keys: [{ name }] }
```

Ramune ではこれらの呼び出しが同期的に動くので、`await` は要りません。

### シークレットを渡す {#secrets}

`env.SECRETS` には、`RAMUNE_SECRET_` で始まる環境変数が、接頭辞を除いた名前で入ります。

```bash
export RAMUNE_SECRET_OPENAI_KEY=sk-...
```

```ts
const key = env.SECRETS.OPENAI_KEY;
```

接頭辞は `workers.WithSecretsPrefix("MYAPP_SECRET_")` で変えられます。

### `env.KV` と `env.DB` の実装を差し替える {#swap-envkv-and-envdb-for-anything}

SQLite のバインディングは、2 つの Go のインターフェースの上に作られています。これらを実装すれば、`env.KV` や `env.DB` の保存先を Redis、Postgres、DynamoDB、あるいはただのマップにできます。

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

`QueryRows` も持つ `DBBackend`（`DBRowsBackend`。SQLite のバックエンドもそうです）なら、env.DB の行のキーが D1 と同じく SELECT の列の順に並び、`raw()` も使えます。`Query` だけのバックエンドでは、Go の map に順序がないので行のキーは整列した順になり、`raw()` は例外を投げます。

実装は、複数の goroutine から同時に呼ばれても安全でなければなりません。同じバインディングに独自のバックエンドと `WithSQLite` を両方指定すると、エラーになります。オブジェクトストレージのバインディング（`env.<bucket>.get/put/delete/list`）用には、3 つめのインターフェース `BlobBackend`（`WithBlobBackend`）があります。

### 独自のバインディングを作る {#invent-your-own-bindings}

プラットフォームのバインディングがすること（`env.QUEUE.send`、`env.EMAIL.send`、`env.AI.run`）は、Go なら数行で書けます。コールバックを登録し、`WithExtraEnvJS` で JavaScript の薄いラッパーを足すだけです。あとはハンドラのコードから、ほかのバインディングと同じように `env.EMAIL` を使えます。

```go
rt.RegisterFunc("__env_email_send", func(args []any) (any, error) {
    // ここで SMTP、SendGrid、SES などにつなぐ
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

TypeScript の型と、複数のバインディングを重ねるパターンまで含めた手順は、[`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md)（英語）にあります。動かせる例は [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding) です。

### そのほかのオプション {#more-options}

| オプション | 動作 |
|------------|------|
| `WithCrons(exprs...)` | モジュールの `scheduled(event, env, ctx)` 関数を起動する cron 式。モジュールの default export に `cron` フィールドを書いてもよい |
| `WithFetchFunc(fn)` | このワーカーの `fetch` を独自の関数に置き換える。外向きのリクエストをプロキシやポリシーに通すのに使う |
| `WithExtraEnvJS(js)` | 前の節のように `env` を拡張する |
| `WithErrorStacks()` | fetch ハンドラの例外に、エラーとスタックを本文に載せた 500 で応答する。開発用。付けなければ本文は `Internal Server Error`。どちらでもエラーは `console.error` に出る |

### 1 回のトランスパイルを複数のランタイムで使う {#several-runtimes-one-transpile}

`workers.Prepare` は、モジュールのトランスパイルとバンドルを 1 回だけ行います。`workers.AttachPrepared` はその結果を各ランタイムに結び付けるので、1 つのエントリを N 個のランタイムで提供しても、esbuild は 1 回しか動きません。

```go
prepared, err := workers.Prepare("worker.ts", src)
for i := 0; i < n; i++ {
    rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
    h, _ := workers.AttachPrepared(rt, prepared, workers.WithSQLite(".ramune/data.db"))
    // h をロードバランサーに渡す
}
```

### `ramune.toml` を読み込む {#read-ramunetoml}

`workers.LoadRamuneTOML` は、CLI と同じ `ramune.toml`（依存パッケージ、権限、`kv_namespaces`、シークレットの接頭辞）を読み込みます。`workers.ApplyRamuneTOML` は、読み込んだ設定を、ほかの関数に渡せる部品に変えます。

```go
cfg, _ := workers.LoadRamuneTOML("ramune.toml") // ファイルがなければ nil, nil
derived, _ := workers.ApplyRamuneTOML(cfg)

rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.WithFetch(),
    ramune.WithPermissions(derived.Permissions),
    ramune.Dependencies(derived.Dependencies...),
)
handler, _ := workers.Register(rt, "worker.ts", src, derived.Options...)
```

### エディタで型を使う {#types-for-your-editor}

[`workers/workers.d.ts`](https://github.com/i2y/ramune/blob/main/workers/workers.d.ts) は、`Env`、`ExecutionContext`、`ScheduledEvent`、`D1Database`、`KVNamespace`、`WorkersHandler` を宣言しています。プロジェクトにコピーするか、`tsconfig.json` の `types` に加えると、ハンドラを型検査できます。

```ts
export default {
  async fetch(request, env, ctx) { /* ... */ },
} satisfies WorkersHandler;
```

## 次のステップ {#next-steps}

- [Workers 形式のハンドラを動かす](../cli/serve.md)：同じモジュールをコマンドラインで動かす。
- [すべてのコアを使う](pool.md)：多数のランタイムを並列に動かす。
- [信頼できないコードを安全に動かす](security.md)：ハンドラのコードに与える権限。
- [`workers` パッケージのリファレンス](https://pkg.go.dev/github.com/i2y/ramune/workers)（英語）

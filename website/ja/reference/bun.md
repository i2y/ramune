# Ramune と Bun の API

Ramune には独自の JavaScript API があります。名前空間は `Ramune.*` で、サーバー、ファイル、パスワード、バンドル、プラグイン、SQLite を扱えます。既存の Bun のコード向けに、`Bun.*` という別名もあります。ただし Bun との互換は部分的で、これから広げていきます。

## API の一覧 {#api-coverage}

| API | 機能 |
|-----|------|
| `Ramune.serve({port, hostname, fetch, websocket})` | Go の `net/http` の上で HTTP/WebSocket サーバーを起動する。`hostname` を指定すればそのアドレスで、指定しなければすべてのインターフェースで待ち受ける。`server.hostname` と `server.url` は Bun と同じようにアドレスを示す（`hostname` がなければ `localhost`）。非同期の `fetch` ハンドラと `setTimeout` も使える。ハンドラが例外を投げたり reject したりしても 500 を返し、サーバーは動き続ける |
| `Ramune.file(path)` | ファイルを表す。`text()`、`json()`、`exists()`、`size`、`name` を持つ |
| `Ramune.write(path, data)` | データをファイルに書き込む |
| `Ramune.password.hash` / `Ramune.password.verify` | bcrypt でパスワードをハッシュ化し、照合する |
| `Ramune.sleep(ms)` | 指定したミリ秒が経つと解決する Promise を返す |
| `Ramune.hash(data)` | FNV でデータのハッシュを計算する |
| `Ramune.randomUUIDv7(encoding?, timestamp?)` | タイムスタンプ（`Date.now()`、ミリ秒の数値、`Date`）に対するバージョン 7 の UUID を、Bun と同じ方法で作って返す。同じミリ秒の UUID はカウンタで順に増えるので、作った順に並ぶ。エンコーディングは `"hex"`（ハイフン区切りの形。既定値）、`"base64"`、`"base64url"`、`"buffer"` のほか、`Buffer` の文字列にするエンコーディングも指定できる |
| `Ramune.plugin({setup})` | `onLoad` のフィルタと仮想モジュールを使うビルドプラグインを登録する |
| `Request` / `Response` | 本文が `ReadableStream` の、Web API のポリフィル。Hono などのフレームワークはこれで動く |
| `Ramune.build({entrypoints, outdir, ...})` | esbuild でバンドルする。minify、分割（splitting）、ソースマップに対応 |
| `bun:sqlite` | Pure Go の SQLite。`Database` と `Statement`、トランザクション、WAL、プリペアドステートメントのキャッシュ |
| `Bun.*` | `Ramune.*` の別名。Bun と部分的に互換にするためのもの |

## HTTP サーバーを立てる {#serve-http}

```js
Ramune.serve({
  port: 3000,
  fetch(req) {
    return new Response("Hello from Ramune!");
  },
});
```

`Bun.*` は別名なので、同じ形のオブジェクトを `Bun.serve` に渡しても動きます。スループットの数値や、複数のワーカーでのふるまいは「[性能](performance.md)」を参照してください。

## ファイルを読み書きする {#read-and-write-files}

```js
await Ramune.write("hello.txt", "hello");

const file = Ramune.file("hello.txt");
console.log(file.exists());      // true
console.log(await file.text());  // "hello"
console.log(file.size);          // 5
```

`file.json()` はファイルを JSON として解析します。`file.name` はファイル名です。`Ramune.write` と `Ramune.file` は、手軽に使うための小さな関数です。ファイルをもっと幅広く扱う API は、「[Node.js 互換性](node.md)」にある `fs` モジュールです。

## 待つ、ハッシュを取る、バンドルする {#wait-hash-and-bundle}

```js
await Ramune.sleep(100);
console.log(Ramune.hash("data"));

await Ramune.build({
  entrypoints: ["./app.ts"],
  outdir: "./dist",
  minify: true,
});
```

`Ramune.sleep` は Promise を返すので、`async` のハンドラの中でほかの処理と組み合わせて使えます。`Ramune.build` は、`ramune build` コマンドと同じ esbuild を使います。

## SQLite を使う {#use-sqlite}

```js
import { Database } from "bun:sqlite";

const db = new Database("app.db");
db.exec("PRAGMA journal_mode = WAL");
db.exec("CREATE TABLE IF NOT EXISTS notes (body TEXT)");

db.exec("BEGIN");
const insert = db.prepare("INSERT INTO notes (body) VALUES (?)");
insert.run("hello");
db.exec("COMMIT");

const rows = db.query("SELECT body FROM notes").all();
console.log(rows);
```

このモジュールは、Pure Go の SQLite で実装しています。トランザクション、WAL モード、プリペアドステートメントにも対応しています。

## 互換性の範囲 {#compatibility-boundary}

新しいコードでは、`Ramune.*` を正式な名前空間として使ってください。`Bun.*` は、Bun 向けに書いた既存のコードを動かし始めるためにあるもので、Bun と完全に互換だという意味ではありません。この別名は互換のための補助と考えてください。Bun の API がすべてそろっているわけではありません。

## 次のステップ {#next-steps}

- [Node.js 互換性](node.md)：Node のコアモジュール。
- [Web プラットフォーム API](web.md)：`fetch`、ストリーム、`Request` と `Response`。
- [性能](performance.md)：HTTP の処理とエンジンごとの数値。
- [CLI コマンド](cli.md#ramune-serve)：Workers 形式のモジュールをコマンドラインから動かす。

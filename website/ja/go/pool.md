# すべてのコアを使う

Bun と Node は、JavaScript を 1 つのスレッドで動かします。Ramune は 1 つの Go のプロセスの中で、独立した JavaScript のランタイムを多数並列に動かします。そのため、マルチコアのマシンなら、プロセスのクラスタやメッセージパッシングなしで、すべてのコアを使ってリクエストに応えられます。ランタイムの管理は `RuntimePool` が引き受けます。

## プールを作る {#create-a-pool}

```go
pool, err := ramune.NewPool(4, ramune.NodeCompat())
if err != nil {
    log.Fatal(err)
}
defer pool.Close()
```

`NewPool(n, opts...)` は、同じオプションで設定したランタイムを `n` 個作ります。ランタイムはそれぞれ専用のエンジンの goroutine と、自分だけの状態を持ちます。あるランタイムに設定したグローバル変数は、ほかのランタイムからは見えません。

| メソッド | 動作 |
|----------|------|
| `Eval(code)`、`Exec(code)` | ラウンドロビンで選んだ次のランタイムで実行する |
| `Broadcast(code)` | すべてのランタイムで並列に実行する。どのランタイムにも必要なグローバル変数や関数の準備に使う |
| `ListenAndServe(addr, jsHandler)` | リクエストをランタイムに振り分ける HTTP サーバーを起動する |
| `StopHTTP()` | サーバーを止め、処理中のリクエストが終わるのを待つ |
| `Addr()` | 待ち受けているアドレス。待ち受けていなければ `""` |
| `Size()` | ランタイムの数 |
| `Close()` | サーバーを止め、すべてのランタイムを閉じる |

```go
v, _ := pool.Eval("Math.PI * 2")                    // ラウンドロビンで 1 つのランタイムへ
pool.Broadcast("globalThis.config = {debug: true}") // すべてのランタイムへ
```

## すべてのコアで HTTP を処理する {#serve-http-on-every-core}

`ListenAndServe` は、アドレスと、`globalThis.__poolHandle` を定義する JavaScript のコードを受け取ります。プールはそのコードをすべてのランタイムで実行し、届いたリクエストを順番に次のランタイムへ送ります。

```go
err := pool.ListenAndServe(":3000", `
    globalThis.__poolHandle = function (req) {
        return { status: 200, body: "Hello from worker!" };
    };
`)
```

ハンドラは同期的に動きます。普通のオブジェクトを受け取り、普通のオブジェクトを返します。

| フィールド | 意味 |
|------------|------|
| `req.method`、`req.url` | メソッドとリクエストターゲット（パスとクエリ） |
| `req.href` | リクエストの完全な URL |
| `req.headers`、`req.body` | ヘッダー（オブジェクト）と本文（文字列） |
| 戻り値の `status` | ステータスコード（既定は 200） |
| 戻り値の `headers` | レスポンスヘッダーのオブジェクト、または `[name, value]` の組の配列 |
| 戻り値の `body` | 文字列。文字列以外の値は JSON にして、`content-type: application/json` で送る |

ハンドラは文字列だけ（ステータス 200）や `null`（ステータス 200、本文なし）を返してもかまいません。

`ListenAndServe` は、サーバーが止まるまで戻りません。プログラムがほかの仕事もするなら goroutine の中で動かし、終えるときに `StopHTTP()` を呼びます。

```go
go func() {
    if err := pool.ListenAndServe("127.0.0.1:3000", handlerJS); err != nil && err != http.ErrServerClosed {
        log.Println(err)
    }
}()
// ... あとで
pool.StopHTTP()
```

Workers 形式のハンドラを複数のランタイムで動かすなら、[`workers.Prepare` と `AttachPrepared`](http.md#several-runtimes-one-transpile) を使い、自前のロードバランサーの後ろに置きます。

## スケーリングの実測値 {#scaling-numbers}

計測条件は Apple M4 Max、`bench/pool/pool_bench.go`（JSON を生成して filter と map をかけるハンドラ。1 リクエストあたり 200 オブジェクト、`wrk -t4 -c100 -d10s`）で、エンジンごとに 3 回測った中央値です。`go build [-tags jsc] -o pool bench/pool/pool_bench.go && ./pool 6` で再現できます。

=== "Ekuma"

    | ワーカー数 | req/s | スケーリング |
    |------------|-------|--------------|
    | 1 | 14,833 | 1.0x |
    | 2 | 25,873 | 1.74x |
    | 3 | 33,762 | 2.28x |
    | 4 | 39,336 | 2.65x |
    | 5 | 43,336 | 2.92x |
    | 6 | 46,062 | 3.11x |

    6 ワーカーまで単調に伸び、まだ頭打ちになっていません。1 ワーカーでは JavaScriptCore の 3 分の 1 のスループットですが、6 ワーカーでは 78% まで迫ります。

=== "JavaScriptCore"

    | ワーカー数 | req/s | スケーリング |
    |------------|-------|--------------|
    | 1 | 44,273 | 1.0x |
    | 2 | 52,624 | 1.19x |
    | 3 | 56,309 | 1.27x |
    | 4 | 57,674 | 1.30x |
    | 5 | 58,709 | 1.33x |
    | 6 | 59,420 | 1.34x |

    スループットの絶対値は、JIT のおかげで JavaScriptCore が上です。伸びは小さいものの、単調に増えます。1 ワーカーの時点で、JIT によるスループットはこのハンドラで出せる量の上限近くに達しています。そのため、ワーカーを足しても上積みは控えめです（6 ワーカーで 1 ワーカーより約 34% 増）。レイテンシを重視する用途では 1〜3 ワーカーがたいてい最適で、3 ワーカーを超えるとほぼ横ばいになります。

スループットの絶対値では、どのワーカー数でも JavaScriptCore が上回ります（1 ワーカーで約 44k、6 ワーカーで約 59k）。Ekuma はスケーリングで勝り（6 ワーカーで 3.11x）、システムライブラリも Cgo も使わずに、ワーカーを増やすにつれて差の大半を縮めます。エンジンはビルド時に `-tags jsc` で選びます。「[エンジンを選ぶ](../backends.md)」を参照してください。ほかの数値は「[性能](../reference/performance.md)」にあります。

!!! warning "テナント間の公平さはベストエフォート"
    ワーカーは処理の途中でほかのリクエストに順番を譲りません（プリエンプションがありません）。あるテナントのコードがランタイムで CPU を使い続けると、同じランタイムで後ろに並んだリクエストが待たされ続けます。「[信頼できないコードを安全に動かす](security.md)」を参照してください。

## JavaScript の中でワーカースレッドを使う {#worker-threads-inside-javascript}

スクリプト自身が並列処理を必要とするなら、Node の `worker_threads` を使えます。各 `Worker` は別のランタイムで、それぞれ専用の goroutine の上で動きます。メッセージは構造化複製（structured clone）でやりとりされます。

```js
const { Worker } = require('worker_threads');
const w = new Worker('./worker.js', { workerData: { n: 42 } });
w.on('message', msg => console.log(msg));
```

```js title="worker.js"
const { parentPort, workerData } = require('worker_threads');
parentPort.postMessage(workerData.n * 2); // 84
```

`worker_threads` には `ramune.NodeCompat()` が必要です。このモジュールが対応している範囲は「[Node.js 互換性](../reference/node.md)」を参照してください。

## 次のステップ {#next-steps}

- [HTTP サーバーと Workers](http.md)：1 つのランタイムで Workers 形式のモジュールを動かす。
- [性能](../reference/performance.md)：1 つのランタイムで測った、ほかのエンジンとのベンチマーク比較。
- [エンジンを選ぶ](../backends.md)：JavaScriptCore と Ekuma のどちらを選ぶか。

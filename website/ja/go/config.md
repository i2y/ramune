# コンソール、GC、制限

組み込んだランタイムのふるまいは、`console` の出力先、ガベージコレクタの調整、リソースの制限の 3 つで変えられます。たいていのプログラムはどれにも触れる必要がありません。スクリプトの実行、CLI、SDK としての利用なら、既定値のままで動きます。

## console の出力を受け取る {#capture-console-output}

`console.log`、`console.info`、`console.debug` は `os.Stdout` に書き、`console.error`、`console.warn`、`console.trace`、`console.assert` は `os.Stderr` に書きます。出力先は `WithStdout` と `WithStderr` で変えられます。

```go
var out, errOut bytes.Buffer
rt, _ := ramune.New(ramune.WithStdout(&out), ramune.WithStderr(&errOut))
defer rt.Close()

rt.Exec(`console.log("captured"); console.error("oops")`)

fmt.Print(out.String())          // captured
fmt.Printf("%q\n", errOut.String()) // "oops\n"
```

どちらのオプションも任意の `io.Writer` を受け取ります。出力をロガー、ファイル、テナントごとのバッファなどに送れます。

### console で使えるもの {#what-the-console-supports}

`console` は、Node.js 互換の有無にかかわらず、両方のエンジンで Console Standard を実装しています。19 の操作はすべてそろっています。`log`、`info`、`debug`、`error`、`warn`、`assert`、`clear`、`count`、`countReset`、`dir`、`dirxml`、`group`、`groupCollapsed`、`groupEnd`、`table`、`time`、`timeLog`、`timeEnd`、`trace` です。ブラウザや Node.js と同じく `profile`、`profileEnd`、`timeStamp` もあります。ただし、これらはプロファイラに報告するためのもので、Ramune にはプロファイラがないため何もしません。

オブジェクトは、`util.inspect` と同じ Node.js 互換のインスペクタで表示されます。`URL`、`Headers`、`Request`、`Response`、`Blob`、Web Streams、`CryptoKey` など Web プラットフォームのクラスのオブジェクトは、Node と undici のものと同じ `util.inspect.custom` メソッドを通して、Node.js と同じように表示されます。書式文字列は `util.format` ではなく Console Standard に従います。そのため `console.log('%d', 42.5)` は `42` を、`console.log('%s', { a: 1 })` は `[object Object]` を出力します。`util.format` なら `42.5` と `{ a: 1 }` になります。

インスペクタで表示する値には、Node.js と同じ条件で色が付きます。出力先（標準出力。`error`、`warn`、`trace`、`assert` では標準エラー出力）が 2 色より多く使えるターミナルのときか、`FORCE_COLOR` で色を指定したときです。出力先がターミナルになるのは、書き込み先が既定の `os.Stdout` や `os.Stderr` でそれがターミナルのときか、`WithStdout` や `WithStderr` に渡した `*os.File` がターミナルのときです。`bytes.Buffer` などそれ以外の `io.Writer` は、プロセス自身の出力がどうであれターミナルではありません。`NodeCompat()` を指定したときの `process.stdout.isTTY` と `process.stderr.isTTY` も、同じ規則に従います。`FORCE_COLOR` が空文字列、`1`、`true` なら 16 色、`2` なら 256 色、`3` なら 1600 万色で、出力先がターミナルでなくても色が付きます。それ以外の値なら色は付きません。`FORCE_COLOR` がなければ、空でない `NO_COLOR` か `NODE_DISABLE_COLORS`、または `TERM=dumb` で色が付かなくなり、それ以外の色数は Node.js が読むターミナルの変数（`TERM`、`COLORTERM`、`TERM_PROGRAM`、`TMUX`、CI サービスの変数）で決まります。console はこれらを Go のプロセスの環境変数から読みます。`NodeCompat()` を指定したときは `process.env` から読みます。

`NodeCompat()` を使うと、`console` にさらに次のものが加わります。

- Node の `Console` クラス（`new console.Console({ stdout, stderr })`）
- V8 の `context` と `createTask`
- Node と同じく、`process.stdout` と `process.stderr` を通した出力。`process.stdout.write` を置き換えれば、出力を横取りできる
- 診断チャネル。呼び出しのたびに、`console.log`、`console.info`、`console.debug`、`console.warn`、`console.error` の各チャネルに発行する

??? info "Node.js と表示が異なる点"
    - JavaScriptCore は Promise の状態を公開しないので、Promise は `Promise { <unknown> }` と表示されます。Ekuma は、履行または拒否された値を表示します。
    - どちらのエンジンも Proxy の内部を公開しません。そのため Proxy は外から観測できるターゲットとして表示され、`util.types.isProxy` は常に false を返します。
    - Map と Set のイテレータは `<items unknown>` と表示されます。表示してもイテレータは進みません。
    - WeakMap と WeakSet のエントリは、`showHidden` を付けても `<items unknown>` と表示されます。
    - インスタンスのプロトタイプを `null` に置き換えると、元のクラス名が失われます。Node の `[A: null prototype]` は `[Object: null prototype]` になります。
    - エラーのスタックフレームの文字列はホストのエンジンが作るので、V8 の出力とバイト単位では一致しません。JavaScriptCore のフレームは、表示する前に V8 の形に変換します。
    - `Headers` は名前を小文字で表示します。Node.js は、名前ごとに最初のヘッダの大文字小文字を保ちます。
    - `PerformanceMark` と `PerformanceMeasure` は、標準の `toJSON()` の結果を表示します。`navigationId` があり、`detail` はありません。
    - `depth` より深い位置の `AbortSignal` と `Blob` は、`[AbortSignal]` や `[Blob]` ではなく、`AbortSignal {}` や `Blob {}` と表示されます。
    - HMAC の `CryptoKey` の `algorithm` は、Web IDL が辞書に定める順に `hash` を `length` より先に並べます。`Blob.prototype` は、File API の順に `size` を `type` より先に並べます。

## ガベージコレクタを調整する {#tune-the-garbage-collector}

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithGC(ramune.GCConfig{
    GCInterval: 2000, // JavaScriptCore：N リクエストごとにフル GC（既定の 0 では行わない）
    GCPercent:  100,  // Go の GC の目標パーセント（GOGC）
}))
```

| フィールド | 意味 |
|------------|------|
| `GCPercent` | Go のガベージコレクタの目標パーセントで、`GOGC` と同じもの。HTTP サーバーの起動時に適用される。既定は Go 自体の既定と同じ 100 |
| `GCInterval` | JavaScriptCore 専用。ランタイムが処理したリクエスト（`Ramune.serve` または `RuntimePool`）N 件ごとに、リクエストの合間にランタイム自身のスレッドでフルコレクションを実行する。既定の 0 では何も追加しない。Ekuma は無視する |

`ramune.DefaultGCConfig()` は既定値を返します。

Ekuma のオブジェクトは Go のヒープにあるので、Go のガベージコレクタ（`GCPercent` で調整するもの）が回収します。JavaScriptCore はスクリプトのメモリ確保に合わせて回収し、1 秒以上アイドル状態だったランタイムでも回収します。`GCInterval` は N リクエストごとにフルコレクションを追加し、CPU 時間と引き換えに JavaScript のヒープを小さく保ちます。これらの設定が効いてくるのは、主にスループットの高い HTTP サーバーです。

## リソースを制限する {#limit-resources}

```go
rt, _ := ramune.New(ramune.WithResourceLimits(ramune.ResourceLimits{
    MaxExecutionTime: 5 * time.Second,
}))
```

`ResourceLimits` には 4 つのフィールドがあります。0 なら無制限です。

| フィールド | Ekuma（既定） | JavaScriptCore |
|------------|---------------|----------------|
| `MaxExecutionTime` | 有効 | 無視 |
| `MaxMemoryBytes` | 無視 | 無視 |
| `MaxStackBytes` | 無視 | 無視 |
| `GCThresholdBytes` | 無視 | 無視 |

### `MaxExecutionTime` の動き {#how-maxexecutiontime-behaves}

- 時間は、呼び出しごとではなく `New` から数えた実時間です。時間が尽きると、エンジンは実行中の JavaScript（WebAssembly を含む）を、次のループの繰り返しか関数呼び出しの時点で止めます。呼び出しは、`context.DeadlineExceeded` を包んだ "interrupted" エラーを返します。
- それ以降、そのランタイムは使えません。開始時刻が固定されているので、以後の呼び出しはどれもすぐに失敗します。実行ごとにタイムアウトを設けたいなら、信頼できないコードを実行するたびに新しいランタイムを作ってください。
- 判定には `errors.Is(err, context.DeadlineExceeded)` を使います。

1 回の呼び出しに期限を付けるには、`EvalWithContext` を使います。コンテキストが終わると、スクリプトを止めます。

```go
ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
defer cancel()

_, err := rt.EvalWithContext(ctx, `(() => { while (true) {} })()`)
// err は context.DeadlineExceeded
```

スクリプトを止めたランタイムは、もう使えません。以後の呼び出しは `ramune.ErrAlreadyClosed` で失敗します。閉じて、新しいランタイムを作ってください。スクリプトが期限内に終われば、ランタイムはそのまま使えます。

JavaScriptCore の `EvalWithContext` は、開始前にコンテキストを確かめるだけです。すでに動いているスクリプトは止められません。

深い再帰は、プロセスを落とさずに、捕捉できる `RangeError` を投げます。

!!! warning "メモリの上限はない"
    スクリプトは、プロセスのメモリが尽きるまで確保を続けられます。それが問題になるなら、悪意のあるコードは専用のプロセスで OS の制限（cgroups）の下で動かすか、[Docker サンドボックス](security.md#add-docker-as-an-outer-wall)で動かしてください。

## 次のステップ {#next-steps}

- [信頼できないコードを安全に動かす](security.md)：制限と権限を組み合わせる。
- [ランタイムを組み込む](embed.md)：`New` のほかのオプションと、イベントループ。
- [すべてのコアを使う](pool.md)：プールでの GC の設定。

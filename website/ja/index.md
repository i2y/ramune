<div class="ramune-hero" markdown>
<div class="ramune-hero__text" markdown>
# Ramune
<p class="ramune-hero__tagline">健全性が証明された型付き関数を AOT で native Go にコンパイルする JS/TS ランタイム。</p>

Go のプログラムに組み込んだり、Workers 形式のハンドラを自分のマシンで動かしたり、コマンドラインで TypeScript を実行したりできます。エンジンは 2 つあり、どちらも同じ API で使えます。既定は Pure Go の Ekuma で、速さが欲しいときは JIT を持つ JavaScriptCore を使います。

[インストール](install.md){ .md-button .md-button--primary } [クイックスタート](quickstart.md){ .md-button }
</div>
<div class="ramune-hero__art"><img src="assets/gopher.png" alt="ラムネを飲む Go Gopher"></div>
</div>

## Ramune でできること {#what-you-can-do-with-it}

<div class="grid cards" markdown>

-   :material-language-go:{ .lg .middle } __Go に組み込む__

    ---

    import を 1 つ書くだけで、Go のプログラムに JavaScript エンジンが入ります。スクリプトは Go の関数を呼べて、Go もスクリプトの関数を呼べます。cgo も共有ライブラリも要りません。

    [:octicons-arrow-right-24: ランタイムを組み込む](go/embed.md)

-   :material-shield-lock-outline:{ .lg .middle } __顧客のコードを安全に動かす__

    ---

    I/O は既定ですべて拒否され、許可はパスごと、ホストごとに出せます。スクリプトの実行時間にも上限を設けられます。

    [:octicons-arrow-right-24: 信頼できないコードを安全に動かす](go/security.md)

-   :material-server-network:{ .lg .middle } __Workers 形式のハンドラを自分のサーバーで動かす__

    ---

    `export default { fetch }` のモジュールが、`env.KV`、`env.DB`、`env.SECRETS`、`ctx.waitUntil` とともに自分のサーバーで動きます。

    [:octicons-arrow-right-24: Workers 形式のハンドラを動かす](cli/serve.md) · [Hono で作る Web アプリ](apps/web.md)

-   :material-lightning-bolt:{ .lg .middle } __ホットな関数をネイティブの Go にコンパイルする__

    ---

    `ramune compile --hybrid` は、型の付いた関数のうち、Go にしても動作が変わらないと証明できたものを Go に変換します。それ以外は JavaScript のまま動きます。

    [:octicons-arrow-right-24: ハイブリッド AOT](aot/hybrid.md)

-   :material-console:{ .lg .middle } __TypeScript の開発を 1 つの CLI で__

    ---

    TypeScript の実行、テスト、型検査、整形、リント、コンパイルを 1 つのツールでこなせます。TypeScript 7.0 のコンパイラ、リンター、バンドラーを内蔵しています。

    [:octicons-arrow-right-24: スクリプトを実行する](cli/run.md)

-   :material-monitor-dashboard:{ .lg .middle } __ターミナル UI と WebView のアプリを作る__

    ---

    Charm のスタックの上で、ターミナル UI を TSX で書けます。JavaScript からネイティブの WebView のウィンドウを開くこともできます。

    [:octicons-arrow-right-24: ターミナル UI](apps/tui.md) · [WebView のウィンドウ](apps/webview.md)

-   :fontawesome-brands-node-js:{ .lg .middle } __Node.js 互換性__

    ---

    `require`、`import`、npm パッケージが使えます。`buffer`、`events`、`fs`、`http`、`net`、`stream`、`zlib` などのモジュールは、Node 自身の `lib/*.js` で動きます。

    [:octicons-arrow-right-24: Node.js 互換性](reference/node.md)

-   :material-cpu-64-bit:{ .lg .middle } __すべてのコアを使う__

    ---

    `RuntimePool` は、1 つのプロセスの中で複数の JavaScript の VM を並列に動かし、HTTP リクエストをそれらに振り分けます。

    [:octicons-arrow-right-24: すべてのコアを使う](go/pool.md)

</div>

## コードで見る {#see-it-in-action}

=== "Go"

    ```go title="main.go"
    rt, err := ramune.New()
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    // これで JavaScript からこの Go の関数を呼べる。
    rt.RegisterFunc("shout", func(args []any) (any, error) {
        return strings.ToUpper(args[0].(string)) + "!", nil
    })

    val, _ := rt.Eval(`shout("hello from JavaScript")`)
    fmt.Println(val.String()) // HELLO FROM JAVASCRIPT!
    ```

    データベースドライバ、gRPC クライアント、画像処理など、どんな Go のライブラリも JavaScript から使えるようになります。詳しくは「[ランタイムを組み込む](go/embed.md)」で説明しています。

=== "TypeScript"

    ```ts title="worker.ts"
    // 自分のサーバーで動かす Workers 形式のハンドラ
    export default {
      async fetch(request, env, ctx) {
        const user = await env.DB.prepare("SELECT * FROM users WHERE id = ?")
          .bind(request.headers.get("x-user-id")).first();
        return Response.json(user);
      },
    };
    ```

    `env.DB` は、既定では SQLite のデータベースです。Go の側から Postgres などに差し替えられます。「[Workers 形式のハンドラを動かす](cli/serve.md)」を参照してください。

=== "CLI"

    ```bash
    ramune serve worker.ts           # ハンドラを :3000 で動かす
    ramune run app.ts                # TypeScript を実行する
    ramune test                      # テストを実行する
    ramune compile -o app app.ts     # コードとランタイムを 1 つのバイナリにする
    ```

    使い方は「[クイックスタート](quickstart.md)」にあります。

## Ramune が向いている人 {#who-ramune-is-for}

**Go のサービスを作っていて、ユーザーが JavaScript や TypeScript でスクリプトを書けるようにしたい。** これまでの選択肢は、[goja](https://github.com/dop251/goja)（ES2017 程度）と [otto](https://github.com/robertkrimen/otto)（1 桁遅い）でした。Ramune の既定のエンジン Ekuma は Pure Go です。cgo も共有ライブラリも要らず、Windows を含む Go のすべてのターゲットで動きます。モダンな JavaScript（ES2026 のほぼすべて）を実行でき、CPU と JSON を測る Ramune のベンチマークでは goja より約 5 倍速く動きます。CPU 負荷の高いコードには、`-tags jsc` を付けてビルドすれば JavaScriptCore の JIT が使えます。API は変わりません。どんな Go のライブラリも、`RegisterFunc` を通して JS から呼べます。型の付いた Go の関数を、`NativeModuleFromFuncs` で `require()` できるモジュールとして公開することもできます。 [:octicons-arrow-right-24: ランタイムを組み込む](go/embed.md)

**顧客がコードをアップロードするプラットフォームを運営している。** Ramune を使えば、そのための基盤を自分で持てます。形は Cloudflare Workers for Platforms や Deno Subhosting と同じですが、自分のプロセスの中、自分のハードウェアの上で動きます。`RuntimePool` を使うと、1 つのプロセスが互いに独立した VM を複数持てます。`SandboxPermissions()` は I/O を既定で拒否し、Go のブリッジは処理の前に権限を確かめます。Ekuma では、`WithResourceLimits` で実行時間に上限を設けられます。テナントごとにどの `env.*` を使えるかは、`KVBackend` と `DBBackend` が決めます。 [:octicons-arrow-right-24: 信頼できないコードを安全に動かす](go/security.md)

**Cloudflare Workers のモデルは好きだが、ロックインは避けたい。あるいは、外部のネットワークから切り離した環境（エアギャップ環境）で動かす必要がある。** `ramune serve worker.ts` を実行すれば、`export default { fetch }` のハンドラが自分の VM やベアメタルの上で動きます。Wrangler も Node も要りません。`env.KV` と `env.DB` は Go のインターフェースなので、裏に Redis、Postgres、DynamoDB などを置けます。共通なのはハンドラの形だけです。Durable Objects や R2 など、Cloudflare に固有のバインディングは組み込まれていません。必要なら自分で追加できます。 [:octicons-arrow-right-24: Workers 形式のハンドラを動かす](cli/serve.md)

**コマンドラインで JS/TS を動かしたい。** CLI として使うだけなら Bun や Deno のほうが速く、そこは Ramune の主戦場ではありません。それでも Ramune には `run`、`test`、`check`、`fmt`、`lint`、`repl`、`compile` がそろい、tsgo、rslint、esbuild も内蔵しています。速さでも引けを取りません。Apple M4 Max では、JavaScriptCore のビルドが HTTP のスループットで Node と並びます。CPU 負荷の高い Fibonacci では、Node より 1.3 倍速く動きます。 [:octicons-arrow-right-24: クイックスタート](quickstart.md)

**Go を知らない。** 知らなくても使えます。リリースごとに、macOS、Linux、Windows 向けのビルド済みバイナリがあります。このバイナリだけで、Workers のハンドラを動かせます。TypeScript の実行、テスト、型検査、整形、リントもでき、REPL も使えます。Go のツールチェーンが要るのは、Go のプログラムに Ramune を組み込むとき、既定以外のビルドタグを使うとき、`ramune compile`（Go のプログラムをビルドする）を使うときだけです。 [:octicons-arrow-right-24: ビルド済みのバイナリをインストールする](install.md#install-a-prebuilt-binary)

## エンジンは 2 つ、API は 1 つ {#two-engines-one-api}

エンジンはビルド時に選びます。どちらを選んでも、コードと Go の API は同じです。

| | Ekuma（既定） | JavaScriptCore |
|---|---|---|
| 選び方 | 既定のビルド（タグなし） | `-tags jsc` |
| エンジン | [Ekuma](https://github.com/hajimehoshi/ekuma)。Go で書かれたバイトコードインタプリタ | Apple の JavaScriptCore。[purego](https://github.com/ebitengine/purego) で読み込む |
| JIT | なし | あり |
| プラットフォーム | macOS、Linux、Windows（Go のすべてのターゲット） | macOS、Linux |
| ビルド時の cgo | 不要 | 不要 |
| システムのライブラリ | OS 自身のもの以外は不要（Linux の `ramune` CLI は glibc） | macOS：不要。Linux：`libjavascriptcoregtk-4.1` |
| 言語 | ES2026 のほぼすべて。`Intl` はなし | ES2023 |
| WebAssembly | [wazero](https://github.com/tetratelabs/wazero) のインタプリタ。共有メモリはなし | JavaScriptCore 自身のもの。JIT あり |
| 実行時間の制限 | `MaxExecutionTime` が効く | 無視される |
| Fibonacci(35)（Apple M4 Max） | 388 ms | 30 ms |
| 向いている用途 | 組み込み、移植性、実行時間を制限したい信頼できないコード | 性能、HTTP サーバー |

JavaScriptCore より遅いとはいえ、Ekuma は同じ Apple M4 Max で goja より約 5 倍速く動きます。1 つのプロセスで 6 ワーカーに増やすと、3.1 倍にスケールします。選び方と切り替え方は「[エンジンを選ぶ](backends.md)」で説明しています。

## 主な機能 {#key-capabilities}

- **`env` を自分で設計する。** `env.KV` と `env.DB` は Go のインターフェース（`KVBackend`、`DBBackend`）なので、Redis、Postgres、DynamoDB、メモリ上の map など、何でもつなげます。Go のコールバックと小さな JavaScript のファサードを `WithExtraEnvJS` で登録すれば、`env.QUEUE`、`env.EMAIL`、`env.AI`、`env.R2` のような新しいバインディングも作れます。手順は [`workers/BINDINGS.md`](https://github.com/i2y/ramune/blob/main/workers/BINDINGS.md)（英語）で解説しています。動かせる例は [`examples/workers/custom-binding/`](https://github.com/i2y/ramune/tree/main/examples/workers/custom-binding) にあります。
- **型の付いたホットパスをネイティブの Go にコンパイルする。** `ramune compile --hybrid` は、アプリの TypeScript のファイルをすべて調べ、シグネチャと本体が Go でも同じようにふるまうと証明できた関数や純粋なクラスを抽出します。残りは JavaScript のまま動きます。現在のリリースでは、抽出の対象として受け付ける構文の一部が、Go ではまだ違う動きをします。コンパイルしたバイナリをテストしてください（「[配布する前に測る](aot/hybrid.md#measure-before-you-ship)」を参照）。いちばん効果が大きいのは JIT のない Ekuma で、例にある再帰の `fib` 関数は、JS だけの場合より 8〜17 倍速く動きます。JavaScriptCore では効果が小さくなります。どちらのエンジンでも、効果はコードによって変わります。再帰や制御フローは速くなりますが、整数の剰余演算を回す密なループや配列の引数では、かえって遅くなることがあります。「[ハイブリッド AOT](aot/hybrid.md)」と、[`examples/hybrid/`](https://github.com/i2y/ramune/tree/main/examples/hybrid)、[`examples/hybrid-hono/`](https://github.com/i2y/ramune/tree/main/examples/hybrid-hono) を参照してください。
- **1 つのバイナリでデプロイする。** `ramune compile -o app app.ts` は、スクリプトとランタイムを 1 つの Go の実行ファイルにまとめます。サーバーにコピーして実行するだけで、Kubernetes も Wrangler も Dockerfile も要りません。Ekuma のバイナリはエンジンを自分の中に持っています。`--tags jsc` でビルドしたバイナリは、起動時にシステムの JavaScriptCore を読み込みます。
- **ビルドに cgo が要らない。** `go build` は、C のツールチェーンなしで任意の `GOOS`/`GOARCH` にクロスコンパイルできます。Ekuma は Pure Go です。JavaScriptCore エンジンは、実行時に [purego](https://github.com/ebitengine/purego) を通して JavaScriptCore を読み込みます。macOS ではインストールするものがなく、Linux では `libjavascriptcoregtk-4.1` が必要です。
- **ツールが組み込まれている。** 型検査器、フォーマッタ、TypeScript から JavaScript へのトランスパイラ（[typescript-go](https://github.com/microsoft/typescript-go)、TypeScript 7.0）、リンター（[rslint](https://github.com/web-infra-dev/rslint)）、バンドラー（[esbuild](https://github.com/evanw/esbuild)）、Node.js の API が Ramune に入っています。ほかにインストールするものはありません。
- **AI のコーディングエージェントを助ける。** `ramune skills install` は [Agent Skill](https://agentskills.io/) を追加します。この Skill が、Claude Code や GitHub Copilot などのツールに Ramune の API と CLI の使い方を教えます。

CLI 全体の早見表です。

```bash
ramune serve worker.ts                     # Workers 形式のモジュールを動かす
ramune run server.ts                       # TypeScript を実行する
ramune test                                # テストを実行する
ramune check app.ts                        # 型を検査する
ramune fmt .                               # 整形する
ramune lint .                              # リントする
ramune compile -o app app.ts               # 単体で動くバイナリにコンパイルする
ramune transpile -o out main.ts            # TypeScript を Go のソースに変換する
ramune typegen go:fmt go:net/http          # Go のパッケージの .d.ts を生成する
ramune skills install                      # Agent Skill をインストールする
```

!!! tip "`ramune run` のオプションはファイル名より前に書く"
    `ramune run`（と `ramune app.ts`）が自分のオプションとして読むのは、ファイル名の手前までです。ファイル名より後ろの語は、`process.argv` に入ってスクリプトに渡ります。ほかのコマンドは、オプションがファイル名の前でも後ろでもかまいません。`ramune compile app.ts -o app` と `ramune compile -o app app.ts` は同じ意味です。

## 次に読むページ {#where-to-go-next}

| したいこと | 読むページ |
|---|---|
| Ramune をインストールする | [インストール](install.md) |
| 5 分で試す | [クイックスタート](quickstart.md) |
| Ekuma と JavaScriptCore のどちらにするか決める | [エンジンを選ぶ](backends.md) |
| TypeScript や JavaScript のファイルを実行する | [スクリプトを実行する](cli/run.md) |
| Workers 形式のハンドラを自分のサーバーで動かす | [Workers 形式のハンドラを動かす](cli/serve.md) |
| Hono で Web アプリを作る | [Hono で作る Web アプリ](apps/web.md) |
| 1 つのバイナリで配布する | [1 つのバイナリにコンパイルする](cli/compile.md) |
| Go のプログラムの中で JavaScript を動かす | [ランタイムを組み込む](go/embed.md) |
| 信頼できないコードを動かす | [信頼できないコードを安全に動かす](go/security.md)、[信頼できないコードを隔離する](cli/sandbox.md) |
| ホットなコードを速くする | [ハイブリッド AOT](aot/hybrid.md) |
| 使える Node.js の API を確かめる | [Node.js 互換性](reference/node.md) |
| ベンチマークの数値を見る | [性能](reference/performance.md) |

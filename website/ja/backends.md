# エンジンを選ぶ

Ramune は、2 つの JavaScript エンジンのどちらかでコードを動かします。どちらにするかはビルド時に決めます。既定は Pure Go のインタプリタである Ekuma、もう 1 つは JIT を持つ JavaScriptCore です。スクリプトも Go の API も変わらないので、片方で始めて、あとから切り替えられます。

## 2 つのエンジンを比べる {#compare-the-two-engines}

| | Ekuma（既定） | JavaScriptCore |
|---|---|---|
| 選び方 | 既定のビルド（タグなし） | `-tags jsc` |
| エンジン | [Ekuma](https://github.com/hajimehoshi/ekuma)。Go で書かれたバイトコードインタプリタ | Apple の JavaScriptCore。プログラムの起動時に [purego](https://github.com/ebitengine/purego) で読み込む |
| JIT | なし | あり |
| プラットフォーム | macOS、Linux、Windows（Go のすべてのターゲット） | macOS、Linux |
| ビルドに要る cgo や C のツールチェーン | 不要 | 不要 |
| 実行するマシンに要るライブラリ | なし（Linux の `ramune` CLI は、システムの glibc） | macOS：なし。Linux：`libjavascriptcoregtk-4.1` |
| 言語 | ES2026 のほぼすべて。`Intl` あり | ES2023。`Intl` あり |
| WebAssembly | [wazero](https://github.com/tetratelabs/wazero) のインタプリタ。共有メモリはなし | JavaScriptCore 自身のもの。JIT あり |
| 実行時間の制限 | `ResourceLimits.MaxExecutionTime` で実行中のスクリプトを止める | `ResourceLimits` は無視される |
| 向いている用途 | 組み込み、移植性、実行時間を制限したい信頼できないコード | 性能、HTTP サーバー |

Node.js、Web、Bun の API は、どちらのエンジンでも同じものが使えます。Ramune がそれらを Go と JavaScript で実装し、どちらのエンジンの上にも載せているからです。

## エンジンごとの速さを知る {#know-what-each-engine-costs}

Apple M4 Max で測った値で、小さいほど速いことを表します（すべての表と再現の方法は「[性能](reference/performance.md)」にあります）。

| 負荷 | JIT ありの JavaScriptCore | Ekuma | goja | otto |
|---|---|---|---|---|
| Fibonacci(35) | **30 ms** | 388 ms | 2,010 ms | 23,829 ms |
| JSON 10K オブジェクト | **0.72 ms** | 2.05 ms | 9.9 ms | 21.8 ms |

Ekuma は JavaScriptCore より、CPU 負荷の高いコードで約 13 倍、JSON の処理が中心の仕事で約 2.8 倍遅くなります。それでも goja と比べれば、Fibonacci(35) で 5.2 倍、JSON で 4.8 倍速く動きます。

1 つのプロセスで複数のワーカーを動かすと、話が変わります（`RuntimePool`、1 リクエストあたり 200 オブジェクトを返す JSON のハンドラ、`wrk -t4 -c100 -d10s`、3 回の計測の中央値）。

| ワーカー数 | JavaScriptCore（req/s） | Ekuma（req/s） |
|---|---|---|
| 1 | 44,273 | 14,833 |
| 3 | 56,309 | 33,762 |
| 6 | 59,420（1.34×） | 46,062（3.11×） |

スループットは、どのワーカー数でも JavaScriptCore のほうが上です。スケーリングでは Ekuma が勝ります。1 ワーカーでは JavaScriptCore の 3 分の 1 ですが、6 ワーカーでは 78% に達します。

## どちらを使うか決める {#pick-one}

**Ekuma** のままでよいのは、次のような場合です。

- Ramune を Go のプログラムに組み込み、ふつうの `go build` でビルドしたいとき。インストールする共有ライブラリはなく、Windows を含む任意の `GOOS`/`GOARCH` にクロスコンパイルできます。
- 信頼できないコードを動かしていて、制限時間が来たら止める必要があるとき（「[信頼できないコードを安全に動かす](go/security.md)」を参照）。
- 複数のワーカーで HTTP を処理し、コアの数に応じてスループットを伸ばしたいとき。

**JavaScriptCore** に切り替えるのは、次のような場合です。

- コードが CPU を多く使うとき。パース、レンダリング、JavaScript で書いた暗号処理、数値計算などです。
- 速い WebAssembly が必要なとき。
- 1 つのワーカーで、毎秒のリクエスト数をできるだけ増やしたいとき。

!!! tip "切り替えずに Ekuma を速くする"
    `ramune compile --hybrid` は、型の付いたホットな関数をネイティブの Go に変換します。効果がいちばん大きいのは Ekuma で、例にある再帰の `fib` 関数は、JavaScript だけの場合より 8〜17 倍速く動きます。「[ハイブリッド AOT](aot/hybrid.md)」を参照してください。

## Ekuma を使う {#use-ekuma}

何もする必要はありません。タグを付けないビルドは、どれも Ekuma を使います。

```bash
go build ./...                                       # 自分のプログラムを Ekuma でビルドする
go install github.com/i2y/ramune/cmd/ramune@latest   # CLI を Ekuma でインストールする
GOOS=windows GOARCH=arm64 go build ./...             # クロスコンパイル。C のツールチェーンは不要
```

どの[リリース](install.md#install-a-prebuilt-binary)のビルド済みバイナリも、Ekuma で動きます。

!!! warning "Unicode のライセンス表示を同梱する"
    Ekuma は Unicode のデータを埋め込んでいて、その `Intl` は CLDR のすべてのロケールのデータを埋め込んでいます。配布するバイナリには、Unicode のライセンス表示と、ロケール、照合、暦、単語分割のデータの表示を含めなければなりません。Windows のバイナリには、さらに CLDR のタイムゾーンの表示も必要です（[Ekuma の README](https://github.com/hajimehoshi/ekuma#license)（英語）の License の節を参照）。リリースのアーカイブには、これらがすべて `THIRD_PARTY_NOTICES` として入っています。リポジトリをチェックアウトしてあれば、`scripts/ekuma-notices.sh <goos>` で出力できます。

## JavaScriptCore に切り替える {#switch-to-javascriptcore}

Go のコマンドにはすべて `-tags jsc` を、`ramune compile` には `--tags jsc` を付けます。

```bash
go build -tags jsc ./...
go test -tags jsc ./...
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
ramune compile --tags jsc -o app app.ts
```

=== "macOS"

    JavaScriptCore は macOS の一部なので、インストールするものはありません。JIT が動くのは、JIT のエンタイトルメントを付けて署名したプログラムだけです。

    - CLI：`go install -tags jsc` のたびに `ramune setup-jit` を実行します（「[macOS で JIT を使う](install.md#use-the-jit-on-macos)」を参照）。
    - `ramune compile --tags jsc` は、ビルドしたバイナリに署名します。
    - 自分のプログラム：ビルドのたびに、[`entitlements.plist`](https://github.com/i2y/ramune/blob/main/entitlements.plist) と同じエンタイトルメントで署名します。

        ```bash
        codesign --force --sign - --entitlements entitlements.plist ./myapp
        ```

    署名していないビルドも動きますが、JIT は使われません。`go run` や `go test` で動かしたものも同じです。

=== "Linux"

    プログラムを実行するすべてのマシンに、JavaScriptCore のライブラリをインストールします。

    ```bash
    sudo apt install libjavascriptcoregtk-4.1-dev
    ```

    Ramune は最初のランタイムが起動するときに、`/usr/lib` と、その下の `x86_64-linux-gnu`、`aarch64-linux-gnu` のディレクトリから、`libjavascriptcoregtk` の 6.0、4.1、4.0 を探します。ほかの場所から読み込むには、[`ramune.WithLibraryPath`](https://pkg.go.dev/github.com/i2y/ramune#WithLibraryPath) を渡します。JIT の設定は要りません。

Windows 向けの JavaScriptCore のビルドはありません。

??? info "ekuma タグとタグの併用"
    以前のリリースで必要だった `-tags ekuma` は、今も Ekuma をビルドするだけで、何も変えません。`-tags jsc,ekuma` はビルドエラーになります。どちらか一方にしてください。

## 動いているエンジンを確かめる {#check-which-engine-you-run}

```console
$ ramune version

  ┏━┓┏━┓┏┳┓╻ ╻┏┓╻┏━╸  ○
  ┣┳┛┣━┫┃┃┃┃ ┃┃┗┫┣╸ ○
  ╹┗╸╹ ╹╹ ╹┗━┛╹ ╹┗━╸ 。
  0.29.2 · JS/TS runtime for Go (Ekuma)

```

最後の行に、エンジンの名前が出ます。`Ekuma` か、`-tags jsc` のビルドなら `JavaScriptCore` です。

## 細かな違いを知る {#know-the-smaller-differences}

ほとんどのコードは、どちらのエンジンでも同じように動きます。気づく可能性のある違いは次のとおりです。

| | Ekuma | JavaScriptCore |
|---|---|---|
| `Intl` | Ekuma の `intl` パッケージ。CLDR のすべてのロケールのデータを持ち、バイナリが約 9 MB 増える。`-tags nointl` で外せる（そのときは `Intl` が未定義になる） | JavaScriptCore 自身のもの |
| WebAssembly | 数十倍遅い（インタプリタ）。共有メモリも `Memory.prototype.toResizableBuffer()` もない | JavaScriptCore 自身のもの。JIT あり |
| `ResourceLimits` | 効くのは `MaxExecutionTime` だけ。メモリ、スタック、GC の制限は無視される | 無視される |
| `EvalWithContext` | コンテキストが終わると、実行中のスクリプトを止める | スクリプトの開始前にだけコンテキストを確かめる |
| 伸長可能な `SharedArrayBuffer` | 対応 | 非対応 |
| ガベージコレクション | Go のガベージコレクタ。`GCPercent` で調整する | JavaScriptCore 自身のもの。`GCInterval` でフルコレクションを追加する |
| スタックトレース | V8 のスタックトレース API（`Error.captureStackTrace`、CallSite オブジェクトを使う `Error.prepareStackTrace`）。トレースに残る呼び出しは最大 16 個。フレームの行と列は、TypeScript や ES モジュールでも元のソースファイルのもの。ランタイム自身のフレームは `node:internal/ramune` のフレームで、色付きの出力では Node の内部モジュールのフレームと同じく灰色になる | JavaScriptCore 自身のもの。フレームの位置は Ramune がコンパイルした JavaScript のもので、TypeScript なら変換後のコードの位置。ランタイム自身のフレームにはファイル名がない |
| `console.log(promise)` | 状態か値を表示する（`Promise { 42 }`、`Promise { <pending> }`） | 常に `Promise { <unknown> }` |

Linux では、2.52 より前の WebKitGTK と WPE（たとえば Ubuntu 22.04 の `libjavascriptcoregtk-4.0`）が、マイクロタスクだけでループするワーカースレッドを止められません。「[動作要件と制限](reference/limitations.md)」を参照してください。

## 次のステップ {#next-steps}

- [インストール](install.md)：ビルド済みのバイナリ（Ekuma）と `go install -tags jsc`。
- [性能](reference/performance.md)：すべてのベンチマークと、その動かし方。
- [信頼できないコードを安全に動かす](go/security.md)：顧客のコードに Ekuma が向いている理由。
- [ハイブリッド AOT](aot/hybrid.md)：型の付いたホットパスを、どちらのエンジンでもネイティブの速さで動かす。

# 1 つのバイナリにコンパイルする

`ramune compile` は、プログラムと Ramune のランタイムを 1 つの実行ファイルにまとめます。サーバーにコピーすれば、そのまま動かせます。動かすマシンには、Ramune も Node.js も `node_modules` も要りません。

## スクリプトをコンパイルする {#compile-a-script}

```console
$ ramune compile -o hello main.ts
compiled: hello
$ ./hello
Hello, Ramune!
```

（`main.ts` と `greet.ts` は「[クイックスタート](../quickstart.md)」のファイルです。）

- `-o` でバイナリの名前を決めます。付けなければ、エントリファイルの名前になります（`main.ts` なら `main`）。
- Ramune は、エントリと、そこから import するすべてのもの（`node_modules` のパッケージも含む）を esbuild でバンドルします。そのバンドルを、ランタイム、Node.js の API、`fetch`、[ターミナル UI](../apps/tui.md) のコンポーネントと一緒に、Go のプログラムに埋め込みます。
- バイナリの大きさは約 100 MB です。型検査器、フォーマッタ、リンターは入りません。
- バイナリは起動すると、`ramune run` と同じようにプログラムを実行します。ES モジュールのエントリは ES モジュールとして動き、トップレベルの `await` も使えます。`process.argv` にはバイナリの引数が入ります。バイナリは、タイマー、サーバー、そのほかの仕事がなくなるまで動き続け、プログラムの終了コードで終了します。プログラムは、バイナリと同じディレクトリにある、エントリの名前を付けたファイルのモジュールとして動きます（`main.ts` が ES モジュールなら `main.mjs`、そうでなければ `main.cjs`）。このファイルが実際にある必要はありません。

!!! note "`compile` に必要なもの"
    `ramune compile` は `ramune-toolchain` の中で動き（どのリリースアーカイブにも入っています。「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）、`go build` でプログラムをビルドします。そのため、`PATH` に Go 1.27.1 以降が必要です。最初のコンパイルでは、ツールチェーンと同じバージョンの Ramune の Go モジュールを、Go のモジュールキャッシュにダウンロードします。2 回目からは、そのモジュールと Go のビルドキャッシュを使い回します。

## サーバーを配布する {#ship-a-server}

サーバーを起動するプログラムは、止めるまで動き続けます。

```ts title="server.ts"
Ramune.serve({
  port: 3940,
  fetch(req: Request) {
    return new Response(`Hello from ${new URL(req.url).pathname}\n`);
  },
});
console.log("listening on http://localhost:3940");
```

```console
$ ramune compile -o myserver server.ts
compiled: myserver
$ ./myserver
listening on http://localhost:3940
```

```console
$ curl http://localhost:3940/hello
Hello from /hello
```

`myserver` をサーバーにコピーし（`scp ./myserver prod:`）、そこで起動します。

Workers 形式のモジュール（`export default { fetch }`）は、[`ramune serve`](serve.md) と同じように提供するサーバーになります。待ち受けるポートは `PORT`（既定は 3000）です。`env.KV` と `env.DB` は作業ディレクトリの `.ramune/data.db` に置かれ、`env.SECRETS` は `RAMUNE_SECRET_*` の変数から作られます。モジュールの `cron` のスケジュールも動き、作業ディレクトリに `ramune.toml` があれば読みます。モジュールとその import 先は、バイナリに入っています。++ctrl+c++ か `SIGTERM` で止まります。

## 制限と注意点 {#know-the-limits}

- Workers 形式のモジュールでは、**トップレベルの `await`** があるとコンパイルが止まります。このモジュールは CommonJS としてバンドルされるからです。esbuild が `Top-level await is currently not supported with the "cjs" output format` と表示します。そのコードは `async` 関数で包んでください。
- **`.env` ファイル**は、バイナリは読みません。環境変数は、バイナリを動かす場所で設定してください。

## ほかのプラットフォーム向けにクロスコンパイルする {#cross-compile-for-another-platform}

`go build` と同じように、`GOOS` と `GOARCH` を設定します。

```console
$ GOOS=linux GOARCH=arm64 ramune compile -o hello-linux-arm64 main.ts
compiled: hello-linux-arm64
```

C のツールチェーンは要りません。既定のエンジンの Ekuma は、純粋な Go で書かれているからです。

!!! note "Linux のバイナリは静的"
    Linux のバイナリは C ライブラリをリンクしないので、Alpine（musl）や `FROM scratch` のイメージを含め、どの Linux でも動きます。`ramune compile` は、Go の DNS リゾルバとユーザーデータベース（`netgo` と `osusergo` のタグ）でビルドします。ホスト名は、glibc の `files` と `dns` のソースと同じように、`/etc/nsswitch.conf` の順に解決します（`mdns4_minimal`、`myhostname`、systemd の `resolve` のようなほかのソースは飛ばします）。ユーザーとグループは `/etc/passwd` と `/etc/group` から読みます。`--tags webview` か `--tags jsc` を付けると、システムの C ライブラリをリンクするので、glibc が必要になります。

## JavaScriptCore で動かす {#run-on-javascriptcore}

```bash
ramune compile --tags jsc -o app app.ts
```

このバイナリ（約 88 MB）は、JavaScriptCore と JIT で動きます。起動時に JavaScriptCore を読み込むので、動かすマシンに JavaScriptCore が必要です。macOS ではインストールするものはありません。Linux では `libjavascriptcoregtk` が要ります。macOS では、`ramune compile` が JIT のエンタイトルメントを付けてバイナリに署名します。「[エンジンを選ぶ](../backends.md)」を参照してください。

## オプション {#options}

| オプション | 動作 |
|---|---|
| `-o <file>` | バイナリの名前 |
| `--minify` | バンドルした JavaScript を minify する |
| `--tags <tags>` | カンマ区切りの Go のビルドタグ。JavaScriptCore を使うなら `jsc`、[WebView のウィンドウ](../apps/webview.md)を入れるなら `webview`（既定では入らない） |
| `--hybrid` | 型の付いた関数を、ネイティブの Go にする。「[ハイブリッド AOT](../aot/hybrid.md)」を参照 |
| `--hybrid-report` | `--hybrid` がどの関数を Go にしたか、ほかの関数がなぜ JavaScript のまま残ったかを表示する。`--hybrid` も有効になる |
| `--hybrid-backend go` か `tinygo` | 抽出した Go を、バイナリの中の Ramune ランタイム向け（`go`、既定）か、`jsbridge.Func` インターフェースを通す TinyGo 向け（`tinygo`）に書き出す。「[TinyGo で単体の WASM を作る](../aot/wasm.md)」を参照 |
| `--target wasm-wasi` | バイナリの代わりに、抽出した関数だけの単体の `.wasm` モジュールを TinyGo でビルドする。`--hybrid --hybrid-backend tinygo` も有効になる。「[TinyGo で単体の WASM を作る](../aot/wasm.md)」を参照 |
| `--native <file.ts>` | TypeScript のファイルを Go にコンパイルし、`native:` モジュールにする。繰り返し指定できる。「[ネイティブ拡張モジュール](../aot/native-modules.md)」を参照 |
| `--http` | 互換性のために受け付けるだけで、何も変えない |

## よく実行されるコードをネイティブコードにする {#make-hot-code-native}

次の 3 つのオプションは、TypeScript を、バイナリの中の Go のコードに変えます。

=== "--hybrid"

    ```bash
    ramune compile --hybrid -o app app.ts
    ```

    Ramune は TypeScript をたどり、Go でも同じように動くと証明できた関数や純粋なクラスを Go にして、残りは JavaScript のままにします。手で直すところはありません。「[ハイブリッド AOT](../aot/hybrid.md)」を参照してください。

=== "--native"

    ```console
    $ ramune compile --native math.ts -o myapp app.js
    native: math → 1 functions
    compiled: myapp
    ```

    `math.ts` は Go になり、`app.js` はそれを `require("native:math")` で読み込みます。この方法は実験的なもので、複雑なコードでは手で直す必要があるかもしれません。「[ネイティブ拡張モジュール](../aot/native-modules.md)」を参照してください。

=== "--target wasm-wasi"

    ```bash
    ramune compile --target wasm-wasi -o app.wasm app.ts
    ```

    抽出した関数を、TinyGo で単体の WASI モジュールにビルドします（`PATH` に `tinygo` が必要です）。このモジュールに、JavaScript のランタイムは入りません。「[TinyGo で単体の WASM を作る](../aot/wasm.md)」を参照してください。

## 次のステップ {#next-steps}

- [ハイブリッド AOT](../aot/hybrid.md)：型の付いた、よく実行されるコードをネイティブの速さで動かす。
- [エンジンを選ぶ](../backends.md)：バイナリに入れるのは Ekuma か JavaScriptCore か。
- [HTTP サーバーと Workers](../go/http.md)：自分のサーバーのバイナリを Go で作る。

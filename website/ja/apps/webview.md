# WebView のウィンドウ

Ramune では、スクリプトから 2 種類のブラウザのビューを使えます。`Ramune.WebView` は、OS に最初から入っている WebView で HTML を表示する、ネイティブのデスクトップのウィンドウを開きます。スクリプトからデスクトップアプリを作れます。`Bun.WebView` はヘッドレスの Chrome を操作します。自動操作、スクレイピング、スクリーンショットに使います。

## デスクトップのウィンドウを開く {#open-a-desktop-window}

```js title="window.js"
const wv = new Ramune.WebView({
  title: "Hello",
  width: 480,
  height: 320,
  html: "<h1>Hello from Ramune</h1>",
});
wv.onclose(() => console.log("window closed"));
```

```bash
ramune run window.js
```

ウィンドウが開いているあいだはスクリプトが動き続け、ウィンドウを閉じると終わります。

| オプション | 意味 |
|---|---|
| `title` | ウィンドウのタイトル |
| `width`、`height` | ピクセル単位の大きさ（両方を指定する） |
| `html` | 表示する HTML |
| `url` | `html` を指定しないときに読み込むページ |
| `debug` | `true` にすると、ブラウザの開発者ツールが有効になる |

| メソッド | 動作 |
|---|---|
| `navigate(url)` | ページを読み込む |
| `setHtml(html)` | ページを、この HTML で置き換える |
| `eval(js)` | ページの中で JavaScript を実行する（結果は返らない） |
| `init(js)` | ページを読み込むたびに、ページ自身のスクリプトより先に JavaScript を実行する |
| `setTitle(title)`、`setSize(width, height)` | ウィンドウを変更する |
| `destroy()` | コードからウィンドウを閉じる |
| `onclose(fn)` | ユーザーがウィンドウを閉じたときに `fn` を呼ぶ |

`destroy` 以外のメソッドは WebView を返すので、メソッドチェーンで呼べます。

!!! note "ウィンドウは一度に 1 つ"
    ウィンドウは、閉じるまでメインスレッドで動きます。次のウィンドウは、最初のウィンドウが閉じてから開いてください。

ウィンドウには、システムの WebView を使います。

=== "macOS"

    macOS に組み込まれている WKWebView です。インストールするものはありません。

=== "Linux"

    GTK 4 か GTK 3 用の WebKitGTK です。ディストリビューションのパッケージから入れます。

=== "Windows"

    Microsoft Edge WebView2 Runtime です。最新の Windows 10 と 11 には最初から入っています。

## ページとやりとりする {#talk-to-your-page}

スクリプトからページの中を操作するには `eval` を使います。逆にページからスクリプトを呼ぶには、[`Ramune.serve`](../reference/bun.md) のローカルの HTTP サーバーからアプリを配信し、ページから `fetch` で呼び出します。

```js title="app.js"
const server = Ramune.serve({
  port: 0, // 空いている任意のポート
  fetch(req) {
    const url = new URL(req.url);
    if (url.pathname === "/api/time") {
      return Response.json({ now: new Date().toISOString() });
    }
    return new Response(
      `<button onclick="fetch('/api/time').then((r) => r.json()).then((j) => document.body.append(' ' + j.now))">Time</button>`,
      { headers: { "content-type": "text/html" } },
    );
  },
});

const wv = new Ramune.WebView({
  title: "My App",
  width: 640,
  height: 480,
  url: `http://localhost:${server.port}/`,
});
wv.onclose(() => server.stop());
```

ボタンを押すたびに、ページがサーバーに時刻を問い合わせます。サーバーのハンドラは、ファイル、データベース、npm パッケージなど、スクリプトが使えるものをすべて使えます。

## Go でデスクトップアプリを作る {#build-a-desktop-app-in-go}

ウィンドウは、プロセスのメインスレッドで動かす必要があります。`ramune run` は、その準備を自動で行います。自分の Go のプログラムでは、`main` をメインスレッドに留めたまま、そのスレッドを Ramune に渡します。

```go title="main.go"
package main

import (
    "log"
    "runtime"

    "github.com/i2y/ramune"
)

// ウィンドウはメインスレッドで動かす必要があるので、main をメインスレッドに固定する。
func init() { runtime.LockOSThread() }

func main() {
    ramune.InitWebViewMain()

    rt, err := ramune.New(ramune.NodeCompat())
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    done := make(chan struct{})
    go func() {
        defer close(done)
        err := rt.Exec(`
            const wv = new Ramune.WebView({ title: "My App", width: 800, height: 600 });
            wv.setHtml("<h1>Hello from Go</h1>");
        `)
        if err != nil {
            log.Print(err)
            return
        }
        if err := rt.RunEventLoop(); err != nil {
            log.Print(err)
        }
    }()
    ramune.DrainWebViewMain(done) // done が閉じるまでウィンドウを動かす
}
```

- [`InitWebViewMain`](https://pkg.go.dev/github.com/i2y/ramune#InitWebViewMain)（英語）は、WebView のサポートを有効にします。ウィンドウを作る前に呼んでください。
- [`DrainWebViewMain`](https://pkg.go.dev/github.com/i2y/ramune#DrainWebViewMain)（英語）は、`done` が閉じるまで、メインの goroutine でウィンドウを動かします。
- `Ramune.WebView` は、Node.js 互換（`ramune.NodeCompat()`）を有効にすると使えます。

!!! note "`ramune compile` で作るバイナリ"
    `ramune compile` は、既定ではデスクトップの WebView を含めません。`--tags webview` を付けるとバイナリに `Ramune.WebView` が入ります。ただし、生成される `main` はメインスレッドの準備をしないので、ウィンドウを作ると `WebView requires InitWebViewMain() and DrainWebViewMain() on the main goroutine` が投げられます。デスクトップアプリを 1 つのバイナリとして配布するには、上のような Go の `main` を書いてください。

??? info "Go のビルドからデスクトップの WebView を除く"
    `-tags nowebview` でビルドすると、デスクトップの WebView と、それが使うライブラリの [glaze](https://github.com/crgimenes/glaze) が除かれます。ただし Linux では、バイナリは引き続きシステムの C ライブラリを動的にリンクします。ランタイムが DNS の名前解決と `os` モジュールにも使う [purego](https://github.com/ebitengine/purego) も残ります。このとき `InitWebViewMain` は何もせず、`DrainWebViewMain` は `done` を待つだけになり、`Ramune.WebView` は未定義になります。`Bun.WebView` は残ります。

## ヘッドレスブラウザを操作する {#automate-a-headless-browser}

```js title="shot.js"
const wv = new Bun.WebView({ width: 1280, height: 720 });
await wv.navigate("https://example.com");
console.log(await wv.evaluate("document.title")); // "Example Domain"
await Bun.write("page.png", await wv.screenshot());
wv.close();
```

```bash
ramune run shot.js
```

`Bun.WebView` はそれぞれ専用のヘッドレス Chrome を起動し（既定の大きさは 1280 × 720）、Chrome DevTools Protocol で通信します。メソッドはすべて Promise を返します。

| メソッド | 動作 |
|---|---|
| `navigate(url)` | ページを読み込む。ページの load イベントが発生したときに解決する（遅くとも 30 秒後には解決する） |
| `evaluate(expression)` | ページの中で式を評価し、その値で解決する（値が Promise なら、その結果を待つ）。例外が起きると、そのメッセージ（`TypeError: boom` など）で拒否する |
| `screenshot({ format, quality, fullPage })` | 画像を `Buffer` として返して解決する。既定は PNG で、`format: "jpeg"` なら `quality` も指定できる |
| `click(x, y, { button })` | ページの 1 点をクリックする |
| `type(text)` | フォーカスのある要素に文字を入力する |
| `press(key, { modifiers })` | キーを押す（押し下げてから離す） |
| `scroll(dx, dy)`、`resize(width, height)` | スクロールする。ビューポートの大きさを変える |
| `back()`、`forward()` | 履歴を戻る、進む。移動先のページが読み込まれたときに解決する。バックフォワードキャッシュから戻したページでも同じ（遅くとも 30 秒後には解決し、移動先がなければすぐに解決する） |
| `reload()` | ページを再読み込みする |
| `cdp(method, params)` | 任意の DevTools Protocol のコマンドを送り、その結果で解決する |

`close()` は Chrome を止めます。`using wv = new Bun.WebView()` と書けばブロックの終わりで閉じ（Ekuma の場合。JSC には `using` 宣言がないので、`wv[Symbol.dispose]()` か `close()` を呼びます）、`Bun.WebView.closeAll()` はすべてのビューを閉じます。Chrome は、プログラムがどのように終わっても、一緒に終わります。Chrome はそれぞれ専用の一時ディレクトリにプロファイルを置きます。macOS と Linux では、`close()` やプログラムの終了で Chrome が通常どおり終わるときに、Chrome がそのディレクトリを消します。プログラムが強制終了された（`SIGKILL`）ときも Chrome は終わりますが、ディレクトリは一時フォルダに残ります。

ビューが今どのページにいて、読み込み中かどうかは、`wv.url`、`wv.title`、`wv.loading` でわかります。`wv.title` は、ページのタイトルが変わるとそれに合わせて変わります。ページの移動を追うには、`wv.onNavigated = (url, title) => ...` と `wv.onNavigationFailed = (err) => ...` を設定します。

Ramune は、Chrome か Chromium をよくある場所から探します。macOS の `Google Chrome` と `Chromium` のアプリと、`PATH` にある `google-chrome`、`google-chrome-stable`、`chromium-browser`、`chromium` です。別のブラウザを使うには、`CHROME_PATH` にそのブラウザの実行ファイルを指定します。Windows では `chrome.exe` のパスを指定します。

`Bun.WebView` は、`ramune compile` で作ったバイナリでも動きます。

## サンドボックスで権限を与える {#grant-permissions-in-a-sandbox}

どちらのビューも、自分でスクリプトの外にアクセスします。そのため [`--sandbox`](../cli/sandbox.md) の下では権限が必要です。

```bash
# デスクトップのウィンドウは自分でファイルとネットワークを読むので、両方を全面的に許可する。
ramune run --sandbox --allow-read=true --allow-net=true window.js

# ヘッドレスのビューは Chrome を起動するので、その実行と、スクリーンショットの書き込みを許可する。
ramune run --sandbox --allow-run=true --allow-write=page.png shot.js
```

権限がないと、ビューを作るときに `PermissionDenied` エラーが投げられます。エラーには、必要なフラグの名前が入っています。

## 次のステップ {#next-steps}

- [ターミナル UI](tui.md)：代わりにターミナルのアプリを作る。
- [Ramune と Bun の API](../reference/bun.md)：`Ramune.serve`、`Bun.write` など。
- [ランタイムを組み込む](../go/embed.md)：Go の中で Ramune を動かす方法を、さらに詳しく。
- [信頼できないコードを隔離する](../cli/sandbox.md)：権限のフラグ。

# ランタイムを組み込む

Ramune は何よりもまず Go のライブラリです。`ramune.New()` を呼ぶと、Go のプログラムの中で JavaScript のランタイムが動きます。既定のエンジンなら Cgo もシステムのライブラリも要りません。アプリケーションにスクリプト機能を持たせたり、ユーザーが書いたコードを実行したりするのに使えます。データベースドライバ、画像処理、gRPC クライアント、機械学習の推論など、どんな Go のライブラリでも JavaScript に公開できます。

## Go のモジュールに Ramune を追加する {#add-ramune-to-a-module}

```bash
go get github.com/i2y/ramune
```

Go 1.27.1 以降が必要です。

## JavaScript を評価する {#evaluate-javascript}

```go
package main

import (
    "fmt"
    "log"

    "github.com/i2y/ramune"
)

func main() {
    rt, err := ramune.New()
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    val, err := rt.Eval("1 + 2")
    if err != nil {
        log.Fatal(err)
    }
    defer val.Close()

    n, _ := val.Float64()
    fmt.Println(n) // 3
}
```

`New` はエンジンを起動し、`Close` はエンジンを止めます（まだ動いている JavaScript も止まります）。`Close` の後の呼び出しは、どれも `ramune.ErrAlreadyClosed` を返します。

### `Eval`、`Exec`、`EvalAsync` の使い分け {#eval-exec-and-evalasync}

| メソッド | 使う場面 | 戻り値 |
|----------|----------|--------|
| `Eval(code)` | 式の値が欲しいとき | `*Value` |
| `Exec(code)` | 副作用だけが目的のとき（関数の定義、サーバーの起動など） | `error` |
| `EvalAsync(code)` | コードが Promise を返すとき。Promise の結果が出るまでイベントループを回す | `*Value` |
| `EvalWithContext(ctx, code)` | 期限やキャンセルを付けたいとき。`ctx` が終わると、実行中のスクリプトを止める | `*Value` |
| `EvalAsyncWithContext(ctx, code)` | `EvalAsync` と同じだが、`ctx` が終わると待つのをやめる。スクリプトは動き続ける | `*Value` |

```go
val, err := rt.EvalAsync(`
    new Promise(resolve => setTimeout(() => resolve(42), 100))
`)
```

`EvalAsync` 自体にはタイムアウトがありません。Promise の結果を出せる仕事がイベントループに何も残っていなければ、エラーを返します。待つ時間に上限を付けるには `EvalAsyncWithContext` を使います。

!!! note "Eval が返すのは式の値"
    `Eval` は最後の式の値を返します。`while (true) {}` だけを書いても式にはならないので、結果が欲しいときは文を関数で包みます（`(() => { ... })()`）。

## 結果を読み出す {#read-results}

`Eval` が返す `*Value` は、JavaScript の値を指すハンドルです。値は次のメソッドで読み出します。

```go
obj, _ := rt.Eval(`({ name: "Alice", tags: ["a", "b"], greet() { return "hi" } })`)
defer obj.Close()

name, _ := obj.Attr("name").GoString() // "Alice"
m, _ := obj.ToMap()                    // map[string]any{"name": ..., "tags": ...}
tags := obj.Attr("tags")
n, _ := tags.Len()                     // 2
second := tags.Index(1).String()       // "b"
list, _ := tags.ToSlice()              // []any{"a", "b"}
keys, _ := obj.Keys()                  // [name tags greet]
out, _ := obj.Attr("greet").Call()     // Go から JS の関数を呼ぶ
```

| 用途 | メソッド |
|------|----------|
| プロパティを読む | `Attr`、`AttrErr`（エラーも返す）、`Has`、`Keys`、`Index`、`Len` |
| プロパティを書く | `SetAttr`、`Delete` |
| 呼び出す | `Call(args...)` は値を関数として呼ぶ |
| Go の値に変換する | `Float64`、`Int64`、`Bool`、`GoString`、`String`、`ToMap`、`ToSlice`、`Bytes` |
| 型を調べる | `IsArray`、`IsFunction`、`IsNull`、`IsUndefined` |
| 解放する | `Close`（2 回呼んでも、nil に対して呼んでも安全） |

`Bytes` は ArrayBuffer、型付き配列、DataView の中身を返します。`ToMap` と `ToSlice` は JSON を経由するので、JSON にシリアライズできる値にしか使えません。

Go の側で値を作ることもできます。`rt.NewObject(map[string]any{...})`、`rt.NewArray(...)`、`rt.NewUint8Array(data)`、`rt.GlobalObject()` を使います。

!!! tip "`defer v.Close()` を必ず書く"
    既定のエンジンでは値の持ち主が Go のガベージコレクタなので、`Close` は値に解放済みの印を付けるだけです。JavaScriptCore エンジンでは、保護していた参照を解放します。どちらのエンジンでも `Close` を呼んでおけば、同じコードが両方で動きます。

## エラーを処理する {#handle-errors}

JavaScript が投げた例外は、`*ramune.JSError` として返ってきます。

```go
_, err := rt.Eval(`null.x`)

var jsErr *ramune.JSError
if errors.As(err, &jsErr) {
    fmt.Println(jsErr.Message) // TypeError: cannot read properties of null (reading 'x')
    fmt.Println(jsErr.Stack)   // JavaScript のスタックトレース
}
```

`JSError` のフィールドは `Context`（失敗した操作）、`Message`、`Stack` の 3 つです。

## イベントループを回す {#run-the-event-loop}

タイマー、Promise、サーバー、子プロセス、ソケットは、どれもイベントループがないと動きません。`EvalAsync` はループを代わりに回しますが、それ以外の場面では自分で回します。

```go
rt.Exec(`setTimeout(() => console.log("timer fired"), 20)`)
rt.RunEventLoop() // 仕事がなくなると戻る
```

| メソッド | 動作 |
|----------|------|
| `RunEventLoop()` | タイマー、タスク、I/O 操作、サーバー、ワーカーがすべてなくなるまで回る。動いているサーバー（`Ramune.serve`）があると、サーバーが止まるまで回り続ける |
| `RunEventLoopFor(d)` | 仕事がなくなるか、`d` が経過するまで回る |
| `RunEventLoopWithContext(ctx)` | 仕事がなくなるか、`ctx` が終わるまで回り、`ctx.Err()` を返す |
| `Tick()` | 待たずに 1 周だけ回す。仕事が残っていれば `true` を返す |
| `Wake()` | 待機中のループに、すぐ回るよう知らせる。どの goroutine から呼んでもよく、ブロックしない |
| `OnReady(fn)` | ループが初めて仕事のない状態になったときに、`fn` を 1 回だけ呼ぶ |

ループはポーリングせず、チャネルで動きます。I/O を終えた goroutine が `Wake()` を呼ぶと、ループはすぐに反応します。メッセージキューやハードウェアからのコールバックなど、独自の非同期イベントを届けたいときは、`TickManager` を実装して `ramune.WithTickManager` で渡します。

```go
type TickManager interface {
    ProcessEvents(r *ramune.Runtime) // tick のたびにエンジンの goroutine で呼ばれる
    HasActive() bool                 // true の間はイベントループが続く
    Close()
}
```

イベントを届ける側の goroutine は、イベントをキューに入れてから `rt.Wake()` を呼びます。キューにたまったイベントは、`ProcessEvents` が JavaScript に渡します。

## ファイルをプログラムとして実行する {#run-a-file-as-a-program}

`RunFile` と `RunProgram` は、JavaScript や TypeScript のファイルを `ramune run` と同じように実行します。ファイルはメインモジュールになり（ES モジュールは ES モジュールのまま動き、トップレベルの `await` も使えます）、イベントループは仕事がなくなるまで回ります。`process` の `beforeExit` と `exit` のイベントも発行されます。どちらも、`NodeCompat()` を指定して作ったランタイムが必要です。

```go
func RunFile(rt *Runtime, path string, opts RunFileOptions) error
func RunProgram(rt *Runtime, path string, opts RunFileOptions) (exitCode int, err error)

type RunFileOptions struct {
    Argv   []string
    Source []byte
}
```

`RunFile` は、仕事がなくなると戻ります。サーバーを動かしていれば、サーバーが止まるまで戻りません。どこでも処理されなかった例外は、コンソールに表示されて実行を終わらせ、`RunFile` はそれを `*JSError` として返します。プログラムが設定した終了コードは、戻った後に `process.exitCode` を読んで調べます。

`RunProgram` は、`ramune` コマンドと同じように、ファイルをプロセスのプログラムとして実行し、その終了コードを返します。終了コードは、`process.exitCode`、トップレベルの `await` が決着しなかったときは 13、どこでも処理されなかった例外があったときはその例外のコードです（例外はコンソールに表示されます）。`err` は、コンソールに表示されなかったエラーです。たとえば、ファイルを読めなかったときやコンパイルできなかったときで、終了コードは 1 になります。プログラムが動いている間、どのスクリプトも待ち受けていないシグナルを受け取ると、Node.js と同じようにプロセスが終わります。`process.exit()` は、その場でプロセスを終わらせます。プログラムが終わると、ターミナルと標準入力のモードは元に戻ります。

```go
code, err := ramune.RunProgram(rt, "app.ts", ramune.RunFileOptions{Argv: os.Args[1:]})
if err != nil {
    fmt.Fprintln(os.Stderr, err)
}
rt.Close()
os.Exit(code)
```

- `Argv` はプログラムの引数です。`process.argv` は `["ramune", <ファイルの絶対パス>, ...Argv]` になります。`Argv` が `"ramune"` で始まっていれば、そのまま `process.argv` になります。
- `Source` を指定すると、それがエントリのソースになり、ファイルは読みません（ファイルがなくてもかまいません）。それでも `path` はエントリを表します。`path` はモジュールのファイル（`__filename`、`import.meta.url`、import の解決の起点になるディレクトリ）になり、ソースが ES モジュールかどうかも、まず `path` の拡張子とパッケージのスコープで、次にソースの構文で決まります。[`ramune compile`](../cli/compile.md) で作ったバイナリは、この方法でプログラムを実行します。

## 複数の goroutine から使う {#goroutine-safety}

ランタイムはそれぞれ専用の goroutine を 1 つ持ち、エンジンはその goroutine の上でだけ動きます。`Runtime`、`Value`、`JSFunc` のメソッドはどれも処理をその goroutine に送るので、どの goroutine から呼んでもかまいません。

```go
var wg sync.WaitGroup
for i := 0; i < 8; i++ {
    wg.Add(1)
    go func() {
        defer wg.Done()
        rt.Exec(`n++`) // 呼び出しはキューに入り、1 つずつ実行される
    }()
}
wg.Wait()
```

別々の goroutine からの呼び出しも、並列には動かず 1 つずつ実行されます。JavaScript を並列に動かすには、ランタイムを複数使います。「[すべてのコアを使う](pool.md)」を参照してください。

JavaScript から呼ばれる Go の関数（コールバック）は、エンジンの goroutine そのものの上で動きます。コールバックの中で `Value` のメソッドを呼んでも問題ありません。すでにエンジンの goroutine にいることを Ramune が検出し、自分自身を待つ代わりに、その場で実行するからです。詳しくは「[Go と JavaScript を呼び合う](interop.md)」を参照してください。

## `New` のオプション {#options-for-new}

`New` にはオプションをいくつでも渡せます。

| オプション | 動作 |
|------------|------|
| `NodeCompat()` | `require()`、`process`、`Buffer` と、Node.js の組み込みモジュール（fs、http、net、zlib、worker_threads など）を使えるようにする。`fetch` と Web プラットフォームの API も入る。「[Node.js 互換性](../reference/node.md)」を参照 |
| `WithFetch()` | Node.js のほかの部分は入れずに、Go の `net/http` を使う `fetch()` と、`Request`、`Response`、`Headers`、`File` を入れる |
| `WithWinterTC()` | Node.js 互換なしで、WinterTC Minimum Common Web API（ECMA-429）を入れる |
| `WithLocation(href)` | ページやワーカーと同じように、ランタイムに `location` とオリジンを持たせる。`href` は http か https の絶対 URL にする |
| `WithPermissions(p)` | ファイル、ネットワーク、環境変数、プロセスへのアクセスを拒否または許可する。「[信頼できないコードを安全に動かす](security.md)」を参照 |
| `WithResourceLimits(l)` | リソースに上限を設ける。既定のエンジンで効くのは `MaxExecutionTime` だけ。「[コンソール、GC、制限](config.md)」を参照 |
| `WithModule(m)` | JavaScript が `require()` で読み込める Go のモジュールを追加する。「[モジュール、プラグイン、npm パッケージ](modules.md)」を参照 |
| `Dependencies(pkgs...)` | npm パッケージをインストールし、esbuild でバンドルする |
| `PreloadJS(code)` | 依存パッケージのバンドルより先に実行する JavaScript。ポリフィルに使う |
| `WithStdout(w)`、`WithStderr(w)` | `console` の出力を自分の Writer に送る。「[コンソール、GC、制限](config.md)」を参照 |
| `WithGC(cfg)` | ガベージコレクションを調整する。「[コンソール、GC、制限](config.md)」を参照 |
| `WithTickManager(m)` | 独自のイベントの発生源をイベントループにつなぐ |
| `WithLibraryPath(path)` | JavaScriptCore エンジン専用。JavaScriptCore のライブラリのパスを指定する。既定のエンジンは無視する |
| `DockerModule()` | Docker Engine のクライアントである `require('dockerode')` を追加する。「[信頼できないコードを安全に動かす](security.md#drive-docker-from-javascript)」を参照 |

ほかにも補助関数があります。`ramune.RunFile` と `ramune.RunProgram` は、ファイルを `ramune run` と同じように実行します（「[ファイルをプログラムとして実行する](#run-a-file-as-a-program)」を参照）。`ramune.ClearCache()` は npm のバンドルのキャッシュを消します。

## ビルド時にエンジンを選ぶ {#choose-a-backend-at-build-time}

既定のビルドは Ekuma を使います。Ekuma は Go で書かれた JavaScript エンジンで、Go のツールチェーンのほかには何も要らず、Windows を含む Go のすべてのターゲットで動きます。代わりに JavaScriptCore を使うには、`-tags jsc` を付けてビルドします。JavaScriptCore（macOS と Linux）は JIT を持ち、CPU 負荷の高いコードではずっと速く動きます。API はどちらでも同じです。

=== "Ekuma"

    ```bash
    go build ./...
    ```

=== "JavaScriptCore"

    ```bash
    go build -tags jsc ./...
    ```

`rt.Engine()` は、動いているエンジンの名前を返します。両者の違いは「[エンジンを選ぶ](../backends.md)」にまとめてあります。

## 次のステップ {#next-steps}

- [Go と JavaScript を呼び合う](interop.md)：Go の関数を登録する、構造体をバインドする、コールバックを渡す。
- [モジュール、プラグイン、npm パッケージ](modules.md)：`require()` で読み込める Go のモジュールと npm パッケージを JavaScript に渡す。
- [コンソール、GC、制限](config.md)：出力を受け取り、実行時間に上限を設ける。
- pkg.go.dev の [Go API リファレンス](https://pkg.go.dev/github.com/i2y/ramune)（英語）

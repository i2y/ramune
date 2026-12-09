# Go と JavaScript を呼び合う

Go の関数、構造体、Promise を JavaScript に公開でき、逆に JavaScript の関数を Go から呼び出せます。データベースドライバ、画像ライブラリ、gRPC クライアントをスクリプトに渡すときも、つなぎのコードを手で書く必要はありません。

## JavaScript から Go を呼ぶ {#call-go-from-javascript}

`RegisterFunc` を使うと、Go の関数が JavaScript のグローバル関数になります。

```go
rt.RegisterFunc("greet", func(args []any) (any, error) {
    return fmt.Sprintf("Hello, %s!", args[0]), nil
})

val, _ := rt.Eval(`greet("World")`) // "Hello, World!"
```

引数は Go の値として届きます（[変換表](#how-values-convert)を参照）。数値は常に `float64` です。関数がエラーを返すと、JavaScript 側ではそのメッセージを持つ `Error` が投げられ、`Eval` は `*JSError` を返します。

### `Register` で型付きの関数を登録する {#typed-functions-with-register}

`Register[F]` には、型の付いた普通の Go の関数を渡します。引数の変換は Ramune が行います。

```go
ramune.Register(rt, "add", func(a, b float64) float64 { return a + b })

ramune.Register(rt, "div", func(a, b float64) (float64, error) {
    if b == 0 {
        return 0, fmt.Errorf("division by zero")
    }
    return a / b, nil
})

type Point struct {
    X float64 `json:"x"`
    Y float64 `json:"y"`
}

ramune.Register(rt, "norm1", func(p Point) float64 { return p.X + p.Y })
ramune.Register(rt, "sum", func(xs []int) int { /* ... */ })
```

```js
add(1, 2);              // 3
norm1({ x: 1, y: 2 });  // 3
sum([1, 2, 3]);         // 6
try { div(1, 0) } catch (e) { String(e) } // "Error: division by zero"
```

引数に使える型は、`float32`、`float64`、`int`、`int8` から `int64` まで、`uint` と `uint8` から `uint64` まで、`string`、`bool`、`map[string]any`、`[]any`、`any`、`*ramune.JSFunc`、これらのスライス（`[]int`、`[]string`、`[]byte`）、構造体、構造体へのポインタ、数値の型と `string`、`bool` へのポインタ（`*float64`、`*string`、`*bool` など）です。数値などへのポインタは、`null` か `undefined` なら `nil` になります。構造体の各フィールドには、JavaScript のオブジェクトのうち、`json` タグと同じ名前のプロパティの値が入ります。タグがなければ、先頭を小文字にしたフィールド名のプロパティを使います。

戻り値として使えるのは、戻り値なし、値 1 つ、`error` 1 つ、値と `error` の組のいずれかです。関数の中で panic が起きると、JavaScript の例外になります。

### コールバックの中からエンジンを使う {#reach-the-engine-from-inside-a-callback}

JavaScript から呼ばれた Go の関数は、すでにエンジンの goroutine の上で動いています。そこから `Value` のメソッドを呼んでもかまいません（Ramune がこの状況を検出し、その場で実行します）。単にコードを評価するだけなら、`RegisterFuncWithContext` が渡す `CallbackContext` を使います。`CallbackContext` は、ディスパッチを通さずにエンジンと直接やりとりします。

```go
rt.RegisterFuncWithContext("counter", func(cc *ramune.CallbackContext, args []any) (any, error) {
    return cc.EvalFloat64(`globalThis.count = (globalThis.count || 0) + 1`)
})
```

`CallbackContext` のメソッドは `Eval`、`EvalString`、`EvalFloat64`、`EvalBool`、`Exec`、`GetProperty`、`SetProperty` です。最後の 2 つは、グローバルオブジェクトのプロパティを読み書きします。

## JavaScript の関数を Go で受け取る {#receive-javascript-functions-in-go}

JavaScript が Go のコールバックに関数を渡すと、Go 側には `*ramune.JSFunc` が届きます。これを Go から呼び出せます。

```go
rt.RegisterFunc("forEach", func(args []any) (any, error) {
    items := args[0].([]any)
    fn := args[1].(*ramune.JSFunc)
    defer fn.Close()
    for _, item := range items {
        if _, err := fn.Call(item); err != nil {
            return nil, err
        }
    }
    return nil, nil
})
```

```js
forEach(["a", "b", "c"], function (item) { console.log(item); });
// a, b, c
```

`Call` は結果を Go の値に変換して返します。どの goroutine から呼んでも安全なので、`JSFunc` を取っておき、後からイベントハンドラとして呼べます。

```go
var handler *ramune.JSFunc
rt.RegisterFunc("onEvent", func(args []any) (any, error) {
    handler = args[0].(*ramune.JSFunc)
    return nil, nil
})
rt.Exec(`onEvent((name) => "got " + name)`)

res, _ := handler.Call("ping") // "got ping"
handler.Close()
```

使い終わった `JSFunc` には `Close` を呼びます。`JSFunc` はそれを作ったランタイムに属し、別のランタイムに渡すとエラーになります。

引数で受け取っていないグローバル関数を呼ぶには、`rt.GlobalObject().Attr("name").Call(args...)` を使います。

## Go の構造体を JavaScript に渡す {#pass-go-structs-to-javascript}

`Bind` は、構造体へのポインタを JavaScript のグローバル変数として公開します。フィールドはプロパティに、メソッドは関数になり、どちらも Go の構造体とつながったままです。

```go
type User struct {
    Name string `js:"name"`
    Age  int    `js:"age"`
}

func (u *User) Greet() string    { return "Hello, " + u.Name }
func (u *User) SetAge(n float64) { u.Age = int(n) }

rt.Bind("user", &User{Name: "Alice", Age: 30})
```

```js
user.name;        // "Alice"
user.greet();     // "Hello, Alice"
user.setAge(31);  // Go の構造体が変わる
user.name = "Bob" // 代入でも変わる
```

- プロパティを読むと、その時点の Go のフィールドを読みます。プロパティに書くと、Go のフィールドに書き込みます。
- プロパティ名は `js` タグの名前です。タグがなければ、先頭を小文字にしたフィールド名になります（`Name` なら `name`）。
- ポインタレシーバのメソッドは、camelCase の関数になります（`SetAge` なら `setAge`）。
- `Bind` には構造体へのポインタを渡します。JavaScript から見えるのは、エクスポートされたフィールドとメソッドだけです。

Go の関数から構造体（または構造体へのポインタ）を返すこともできます。JavaScript が受け取るのは、同じように Go とつながったプロパティと、呼び出せるメソッドを持つオブジェクトです。[ネイティブモジュール](modules.md#expose-typed-go-functions-as-a-module)がオブジェクトを返すのも、この仕組みです。JavaScript 側での変更は Go 側に反映され、その逆も同じです。構造体のインスタンスが解放されるのは `Runtime.Close()` を呼んだときで、JavaScript のガベージコレクションでは解放されません。

## 値の変換規則 {#how-values-convert}

=== "JavaScript to Go"

    `GoFunc` が `args` で受け取る値は、次のように変換されます。

    | JavaScript | Go |
    |------------|----|
    | `undefined`、`null` | `nil` |
    | 数値 | `float64` |
    | 文字列 | `string` |
    | 真偽値 | `bool` |
    | 関数 | `*ramune.JSFunc` |
    | ArrayBuffer、型付き配列、DataView | `[]byte`（バイト列のコピー） |
    | 配列 | `[]any` |
    | その他のオブジェクト | `map[string]any` |

    配列とオブジェクトは JSON を経由して届くので、中身はただのデータに限られます。関数、シンボル、循環参照は失われます。

=== "Go to JavaScript"

    Go の関数から返す値、`SetAttr` や `Call` に渡す値、`NewObject` に入れる値は、次のように変換されます。

    | Go | JavaScript |
    |----|------------|
    | `nil` | `null` |
    | `bool`、`string`、整数型と浮動小数点型 | 真偽値、文字列、数値 |
    | `[]byte` | `Uint8Array`（コピー） |
    | `map[string]any`、`[]any` | オブジェクト、配列 |
    | 任意のスライス、文字列をキーとするマップ | 配列、オブジェクト（`encoding/json` を経由するので `json` タグが効く） |
    | 構造体、構造体へのポインタ | Go とつながったプロパティとメソッドを持つオブジェクト |
    | `*ramune.Value`、`*ramune.JSFunc` | 同じ JavaScript の値（同じランタイムのものに限る） |
    | `*promise.Promise[T]` | `Promise` |

    これ以外の型はエラー（"unsupported Go type"）になります。

## Promise を双方向に渡す {#promises-in-both-directions}

### Go から Promise を返す {#return-a-promise-from-go}

`*promise.Promise[T]`（`github.com/i2y/ramune/jsrt/promise` パッケージ）を返す Go の関数は、JavaScript に本物の `Promise` を渡します。Ramune は goroutine で結果を待つので、時間のかかる呼び出しでもエンジンは止まりません。

```go
import "github.com/i2y/ramune/jsrt/promise"

ramune.Register(rt, "fetchPrice", func(sku string) *promise.Promise[float64] {
    return promise.New(func(resolve func(float64), reject func(error)) {
        time.Sleep(20 * time.Millisecond) // 遅いデータベース呼び出しの代わり
        if sku == "" {
            reject(fmt.Errorf("no sku"))
            return
        }
        resolve(9.99)
    })
})
```

```js
const price = await fetchPrice("A1"); // 9.99
```

`reject` に渡したエラーは、JavaScript にはエラーメッセージとして届きます。値とエラーを返す `Await()` メソッドを持つポインタ型なら、どれも同じように変換されます。

### Go で Promise を待つ {#wait-for-a-promise-in-go}

`EvalAsync` は Promise の結果が出るまでイベントループを回し、その値を返します。

```go
val, err := rt.EvalAsync(`(async () => {
    await new Promise(r => setTimeout(r, 100));
    return 42;
})()`)
```

async 関数を `Value.Call` で呼ぶと、返ってくるのは結果がまだ出ていない Promise そのもの（`*Value`）です。結果を待つには、その関数を `EvalAsync` 経由で呼ぶ（`rt.EvalAsync("work(21)")`）か、イベントループを回します。期限が必要なら `EvalAsyncWithContext` を使います。

## 次のステップ {#next-steps}

- [モジュール、プラグイン、npm パッケージ](modules.md)：Go の関数を、`require()` で読み込めるモジュールにまとめる。
- [ランタイムを組み込む](embed.md)：イベントループ、エラー、オプション。
- [信頼できないコードを安全に動かす](security.md)：テナントのコードから呼ばれる Go のブリッジが確かめるべきこと。

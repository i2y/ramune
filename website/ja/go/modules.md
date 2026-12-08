# モジュール、プラグイン、npm パッケージ

スクリプトが `require('mydb')` で読み込むモジュールを、Go で実装できます。npm パッケージも、`npm` でインストールする手順なしに使えます。Go で書いたモジュールなら、信頼できるコード（データベースへのアクセス、秘密情報、ネイティブライブラリ）を Go の側に置いたままにできます。npm パッケージを使えば、組み込んだランタイムでも JavaScript のエコシステムが手に入ります。

!!! note "NodeCompat が必要"
    `require()` と `import()` は、`ramune.NodeCompat()` を指定すると使えるようになります。指定しない場合は、代わりに `RegisterFunc` で普通のグローバル関数を登録します。

## Go で書いたモジュールを追加する {#add-a-go-module}

`Module` は、名前と Go の関数のマップからなります。ランタイムを作るときに `WithModule` で登録します。

```go
db := openDatabase() // 自分のコード

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(ramune.Module{
    Name: "mydb",
    Exports: map[string]ramune.GoFunc{
        "query": func(args []any) (any, error) {
            return db.Query(args[0].(string))
        },
    },
}))
```

```js
const db = require('mydb');
db.query("SELECT 1");
```

エクスポートはそれぞれ `GoFunc`（`func(args []any) (any, error)`）です。引数と戻り値は、「[Go と JavaScript を呼び合う](interop.md#how-values-convert)」で説明した規則で変換されます。

`Module` には `Init` フィールドもあります。エクスポートができた後に 1 回だけ呼ばれる関数で、エクスポートを包む JavaScript のラッパーを評価するといった追加の準備に使います。

作成済みのランタイムにモジュールを追加するには、`rt.LoadModule(m)` を呼びます。

```go
err := rt.LoadModule(ramune.Module{
    Name: "late",
    Exports: map[string]ramune.GoFunc{
        "ping": func([]any) (any, error) { return "pong", nil },
    },
})
// JS: require('late').ping() === "pong"
```

## 型付きの Go 関数をモジュールとして公開する {#expose-typed-go-functions-as-a-module}

引数のたびに `args[0].(string)` と書くのは、すぐに面倒になります。`NativeModuleFromFuncs` は型の付いた普通の Go の関数からモジュールを作り、[`Register`](interop.md#typed-functions-with-register) と同じように引数を変換します。

```go
type Point struct {
    X float64 `json:"x"`
    Y float64 `json:"y"`
}

mod := ramune.NativeModuleFromFuncs("native:geo", map[string]any{
    "add": func(a, b float64) float64 { return a + b },
    "distance": func(a, b Point) float64 {
        dx, dy := a.X-b.X, a.Y-b.Y
        return math.Sqrt(dx*dx + dy*dy)
    },
    "upper": strings.ToUpper, // 型付きの Go 関数なら何でもよい
})

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(mod))
```

```js
const geo = require('native:geo');
geo.add(3, 4);                              // 7
geo.distance({ x: 0, y: 0 }, { x: 3, y: 4 }); // 5
```

型付きの関数は、構造体の引数、型付きのスライス、エラー、panic からの回復に対応しています（panic は JavaScript の例外になります）。エラーを返す関数は、そのエラーを JavaScript の例外として投げます。`*promise.Promise[T]` を返す関数は、JavaScript に Promise を渡します。

関数が構造体へのポインタを返すと、JavaScript にはオブジェクトが届きます。このオブジェクトは、Go とつながったゲッターとセッターのプロパティと、呼び出せるメソッドを持ちます。

```go
type Counter struct{ Count int }

func (c *Counter) Inc() { c.Count++ }

"newCounter": func() *Counter { return &Counter{} },
```

```js
const c = require('native:geo').newCounter();
c.inc(); c.inc();
c.count; // 2
```

JavaScript 側での変更は Go 側に反映され、その逆も同じです。

!!! info "`native:` という接頭辞"
    `native:` は命名の慣習です。`ramune compile --native` が TypeScript から生成するモジュールと同じ付け方なので、Go で書いたモジュールでも TypeScript から生成したモジュールでも、同じ `require('native:math')` の 1 行で読み込めます。モジュール名は何でもかまいません。TypeScript から作る方法は「[ネイティブ拡張モジュール](../aot/native-modules.md)」を参照してください。ジェネリックな Go の関数はエクスポートできません。

## npm パッケージを使う {#use-npm-packages}

`Dependencies` は npm レジストリからパッケージをインストールし、esbuild でバンドルして、そのバンドルをランタイムで評価します。`npm` も `bun` も要りません。

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.Dependencies("lodash@4"),
)
val, _ := rt.Eval(`JSON.stringify(lodash.chunk([1,2,3,4,5,6], 2))`)
// [[1,2],[3,4],[5,6]]
```

各パッケージは、パッケージ名と同じ名前のグローバル変数になります。ただし、ハイフンとスラッシュはアンダースコアに変わるので、`date-fns` は `date_fns` です。`require('lodash')` でも読み込めます。パッケージは `"name"` か `"name@version"` の形で指定します。

`"react-dom/server"` のようなサブパスの読み込みも使えます。バンドルしたパッケージが前提とするグローバル（React なら `MessageChannel`）は、`PreloadJS` で定義します。

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.PreloadJS(`globalThis.MessageChannel = class { constructor() { this.port1 = {}; this.port2 = {}; } };`),
    ramune.Dependencies("react@18", "react-dom@18", "react-dom/server"),
)
```

### バンドルのキャッシュ {#the-bundle-cache}

あるパッケージの組み合わせで初めて `New` を呼ぶと、パッケージをダウンロードしてバンドルします。結果は `~/.cache/ramune/jsbundles/<hash>/`（環境変数 `XDG_CACHE_HOME` があれば `$XDG_CACHE_HOME/ramune/jsbundles`）にキャッシュされます。キャッシュのキーは、パッケージの一覧と NodeCompat の有無です。2 回目からはキャッシュを使って起動するので、ネットワークは要りません。

```go
ramune.ClearCache() // キャッシュしたバンドルをすべて消す
```

NodeCompat が有効なら、esbuild は Node を対象にバンドルし、Node.js の組み込みモジュール（`fs`、`path`、`http` など。一覧は `ramune.NodeBuiltins`）はランタイム自身のモジュールに任せます。NodeCompat がなければ、esbuild はブラウザを対象にします。

`ramune.InstallNpmPackages(specs, dir)` は、パッケージをバンドルせずに `dir/node_modules` にダウンロードします。ファイルそのものが欲しいときに使います。

## 次のステップ {#next-steps}

- [Go と JavaScript を呼び合う](interop.md)：これらのモジュールが従う変換規則。
- [ネイティブ拡張モジュール](../aot/native-modules.md)：TypeScript から Go のモジュールを生成する。
- [パッケージとバンドル](../cli/packages.md)：CLI で npm パッケージを扱う。
- [HTTP サーバーと Workers](http.md)：組み込んだランタイムでリクエストに応える。

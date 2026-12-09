# ハイブリッド AOT（--hybrid）

`ramune compile --hybrid` は、TypeScript で書いたアプリのうち、型の付いたホットパスをネイティブの Go にコンパイルし、残りは JavaScript のまま、1 つのバイナリにまとめます。コードを書き換える必要はありません。ピッカー（Go に移せる関数を選ぶ部分）は、関数の型と本体のすべてが、変換規則を用意してある範囲に収まるときだけ、その関数を Go に移します。移さなかった関数には、その理由を表示します。

## --hybrid でコンパイルする {#compile-with---hybrid}

```ts title="app.ts"
// Go に移る：型が付いていて、数値だけを扱い、外のものを使わない。
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}

// JavaScript に残る：引数の型がインラインのオブジェクト型。
export function show(r: { n: number; value: number }): string {
  return `fib(${r.n}) = ${r.value}`;
}

console.log(show({ n: 30, value: fib(30) }));
```

```console
$ ramune compile --hybrid-report -o app app.ts
picker: /Users/you/app/app.ts
  extracted  function fib
  skipped    function show  [object-type]  param 0 (r): object/reference type not supported (try: extract anonymous `{...}` into a named `interface`; `Map<K,V>` / `Set<T>` / tuples not yet accepted)
  1 extracted, 1 skipped
native: __hybrid_app__ → 1 functions
compiled: app
$ ./app
fib(30) = 832040
```

`fib` は、コンパイルされた Go として動くようになりました。`show` は JavaScript のまま、同じバイナリの中で動きます。トップレベルの `fib(30)` の呼び出しは、コードを変えなくても Go 版の `fib` に届きます。

- `--hybrid` で抽出が有効になります。`--hybrid-report` も抽出を有効にし、さらにピッカーの判定を stderr に出力します。
- エントリファイルは TypeScript（`.ts` か `.tsx`）にします。
- ピッカーは、エントリが直接または別のファイルを通して import する TypeScript のファイルを、すべて読みます（`.d.ts` ファイルと `node_modules` は除きます）。`lib/math.ts` に置いた計算処理の関数も Go に移り、ファイルをまたぐ呼び出しも動きます。
- JavaScriptCore でバイナリをビルドするには `--tags jsc` を付けます（既定は Ekuma）。

`ramune compile` は Go のプログラムをビルドします。そのため、`ramune` と同じディレクトリに `ramune-toolchain` が、`PATH` に Go 1.27.1 以降が必要です（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）。

## レポートを読む {#read-the-report}

レポートの 1 行が、トップレベルの宣言 1 つに対応します。

```text
  extracted  function fib
  skipped    function show  [object-type]  param 0 (r): object/reference type not supported (try: ...)
```

`extracted` は、その宣言が Go として動くことを表します。`skipped` は JavaScript のまま残ることを表し、角かっこの中のコードがその理由です。後ろに続く説明文は、書き直し方を示す `try:` のヒントで終わることがよくあります。抽出したコードが使うので、interface とモジュールスコープの定数もレポートに出てきます。

よく出会う理由のコードは次のとおりです。

| コード | ピッカーが見つけたもの | 対処 |
|---|---|---|
| `object-type` | インラインのオブジェクト型（`{ n: number }`）、入れ子の配列、要素の型がわからなくなる空の `[]` リテラル、オブジェクトの戻り値、`Map` か `Set` の引数、戻り値、フィールド | 型に `interface` で名前を付ける。配列は、型を付けたローカル変数に `push` で要素を入れる。オブジェクトを返す関数やコレクションを受け取る関数は JavaScript に残す |
| `any-type`、`unknown-type` | `any` か `unknown` の型を持つ値 | 具体的な型を付ける |
| `wide-union` | `string | number` のような union | 型ごとに別々の関数に分ける |
| `generic-type-param`、`generic-func` | 型パラメータ | 使う型に合わせた、ジェネリックでない関数で包む |
| `closure-capture` | 関数の外にある変数（抽出された定数を除く） | 値を引数で渡す |
| `mutates-parameter` | 引数への代入 | 先に引数をローカル変数にコピーする |
| `builtin-call` | `console.log` のように、ピッカーに規則のない呼び出しや、JavaScript に残る関数の呼び出し | 入出力は、呼び出し元の JavaScript の関数で行う |
| `inline-function-literal` | 本体の中のアロー関数や関数式 | トップレベルの関数にして、名前で渡す |
| `try-catch`、`throw-statement` | 例外 | 代わりに、状態を表す値を返す |
| `regex-literal` | 正規表現 | その関数は JavaScript に残す |
| `class-heritage`、`class-accessor`、`class-private`、`class-decorator`、`class-static` | `extends`（そのクラスがほかのクラスを継承するか、ほかのクラスがそのクラスを継承する）、ゲッターとセッター、`#private` フィールド、デコレータ、static フィールド | クラスを JavaScript に残すか、これらを使わない単純なクラスに書き直す |
| `unhandled-ast-kind` | `for...of` の中の分割代入のように、規則のない構文や、インデックスのループの外での配列の要素の読み出し（後で説明） | 単純な文で書き直す |
| `lone-surrogate-literal` | Go の文字列では表せない、対になっていないサロゲートを含む文字列リテラル | その関数は JavaScript に残す |

## Go に移るもの {#what-moves-to-go}

ピッカーは、関数やクラスの中身がすべて次の一覧に収まるとき、それを受け付けます。

- **引数**：`number`、`string`、`boolean`、それらの配列、フィールドがこれらの型である名前付きの `interface`（入れ子の interface と、`"user" | "guest"` のような文字列リテラルの union を含む）、`| null` か `| undefined` を付けた `number`、`string`、`boolean` と、これらの型の省略可能な引数（`x?: number`）、関数型の引数（コールバック）。コールバックは、本体で呼び出すことも、配列のメソッドに渡すこともできます。
- **戻り値**：`number`、`string`、`boolean`、それらの配列、それらの `Promise`（async 関数）。オブジェクトを返す関数は JavaScript に残ります。
- **文と演算子**：`if`、`switch`、`for`、`while`、`for...of`、ローカルの `let` と `const`、算術演算と比較、テンプレートリテラル、抽出された関数の呼び出しに対する `await`、配列のスプレッド（`[head, ...rest]`）。要素の読み出し `xs[i]` は、`for (let i = 0; i < xs.length; i++)` の中で、本体が `i` も `xs` も変えないときに限ります。
- **組み込み**：`Math` の関数と定数、`Number.isNaN`、`Number.isFinite`、`Number.isInteger`、`Number.isSafeInteger`、`Number.parseFloat` と `Number` の定数、グローバルの `parseFloat`、`isNaN`、`isFinite`、`String.fromCharCode` と `String.fromCodePoint`。
- **文字列のメソッド**：`toUpperCase`、`toLowerCase`、`trim`、`trimStart`、`trimEnd`、`includes`、`startsWith`、`endsWith`、`indexOf`、`lastIndexOf`、`split`、`repeat`、`replaceAll`、`slice`、`substring`、`padStart`、`padEnd`、`charAt`、`charCodeAt`。
- **配列のメソッド**：`includes`、`indexOf`、`lastIndexOf`、`join`、`slice`、`concat`、`reverse`。関数の中で作った配列への `push`。コールバックが引数で受け取った関数である（インラインのアロー関数でない）場合の `map`、`filter`、`forEach`、`some`、`every`、`find`、`findIndex`、`reduce`。
- **コレクション**：値がプリミティブの `Map<string, V>` と `Set<T>`（`get`、`set`、`add`、`has`、`delete`、`size`、`clear`）を、関数の中で作って使う場合。Go と JavaScript のあいだは渡せないので、`Map` や `Set` を引数や戻り値に持つ関数は JavaScript に残ります。
- **クラス**：プリミティブ型のフィールドをフィールドの初期化子（`value: number = 10`）かコンストラクタで設定し、`this` を使うメソッドや `static` メソッドを持つもの。ほかのファイルから呼び出す場合も含みます。
- **モジュールスコープの定数**：`const SCALE = 2` のように、ピッカーが値を受け付けるもの。

これ以外はすべて JavaScript のまま残ります。たとえば `Date`、正規表現、`try`/`catch`/`throw`、ジェネレータ、ジェネリクス、外側の変数を捕まえるクロージャ、インラインのアロー関数、クラスの継承、ゲッターとセッター、`#private` フィールド、デコレータです。JavaScript に残る関数を呼び出す関数も、JavaScript に残ります。

## 仕組み {#how-it-works}

```mermaid
flowchart LR
  A[TypeScript のファイル] --> B[tsgo で型検査]
  B --> C{ピッカー}
  C -- 規則がある --> D[Go の関数]
  C -- それ以外 --> E[JavaScript]
  D --> F[1 つのバイナリ]
  E --> F
```

Ramune は、組み込みの TypeScript コンパイラ（TypeScript を Go に移植した tsgo）でファイルを型検査します。次にピッカーが、トップレベルの関数とクラスを 1 つずつ調べます。シグネチャは型検査器で確かめ、本体はすべてのノードを規則と照らし合わせます。この判定は、意図して保守的にしてあります。規則のないものがあれば、その関数は JavaScript のまま残ります。

受け付けた宣言は 1 つの Go のパッケージになり、`go build` がそれをネイティブモジュールとしてバイナリにリンクします。バンドルの先頭には短いシム（差し替えのためのコード）が入り、自分のコードが動く前に、トップレベルの名前を Go 版に向け直します。そのため、トップレベルからの呼び出しも、JavaScript に残った関数からの呼び出しも、ネイティブコードに届きます。JavaScript に残る関数は、元のコードのままです。

Go のコードは、数値、文字列、配列について JavaScript と同じ意味で動きます。文字列は JavaScript と同じく UTF-16 で扱い、数値は JavaScript と同じ形で文字列になります。また、シムは抽出した関数ごとに元の JavaScript 版を残しておき、引数が TypeScript のシグネチャに合わない呼び出し、対になっていないサロゲートを含む文字列を渡す呼び出し、ネイティブ版が失敗した呼び出しでは、Go 版の代わりに JavaScript 版を実行します。

??? info "仕組みの詳細"
    - ネイティブモジュールの名前は `native:__hybrid_<entry name>__` です。たとえば `app.ts` なら `native:__hybrid_app__` です。
    - 抽出された関数どうしは、Go の中で直接呼び合います。ブリッジを通るのは、Go と JavaScript のあいだをまたぐ呼び出しだけです。
    - 抽出しても、バイナリはほとんど大きくなりません。[`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid) では +34 KB で、バイナリ全体は 86〜95 MB です。
    - `--hybrid-backend tinygo` は、Ramune のホストに依存しない Go を TinyGo 向けに出力します。「[TinyGo で単体の WASM を作る](wasm.md)」はこれを使います。

## 配布する前に測る {#measure-before-you-ship}

ピッカーは関数が何をするかを調べますが、速さは調べません。JavaScript と Go のあいだの呼び出しには毎回決まったブリッジのコストがかかり、配列は呼び出しのたびに変換されます。効果の大きさはエンジンによって変わります。Ekuma には JIT がないので、ネイティブの Go が最も効くのは Ekuma です。

Apple M4 Max で [`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid) を動かした結果です。

=== "Ekuma"

    | 負荷 | JS のみ | ハイブリッド | 結果 |
    |---|---:|---:|---|
    | `fib(30)` | 34239 µs/op | 2199 µs/op | 15.6 倍速い |
    | `countPrimes(10000)` | 620 µs/op | 2699 µs/op | 4.4 倍遅い |
    | `sumSquares`（1000 要素の配列） | 5.15 µs/op | 106 µs/op | 21 倍遅い |

=== "JavaScriptCore"

    | 負荷 | JS のみ | ハイブリッド | 結果 |
    |---|---:|---:|---|
    | `fib(30)` | 2958 µs/op | 2016 µs/op | 1.47 倍速い |
    | `countPrimes(10000)` | 44 µs/op | 2632 µs/op | 60 倍遅い |
    | `sumSquares`（1000 要素の配列） | 0.62 µs/op | 106 µs/op | 172 倍遅い |

    `--tags jsc` でビルドし、JIT を使って測りました。

`countPrimes` は、整数の `%` を回す密なループです。Go では `%` が浮動小数点数の剰余にコンパイルされますが、JIT と Ekuma のインタプリタは整数用の速い経路を通ります。`sumSquares` は呼び出しのたびに 1000 要素の配列を変換し、そのコストがループそのものよりはるかに大きくなります。

JIT を使う JavaScriptCore の場合、再帰のフィボナッチ計算では、ハイブリッドのバイナリが Bun と Node を上回ります。[`bench/run.sh`](https://github.com/i2y/ramune/blob/main/bench/run.sh) を使い、Apple M4 Max で Fib(40) を測った結果です。

| バイナリ | 合計（ms） | 起動（ms） | 計算（ms） |
|---|---:|---:|---:|
| `compile --tags jsc --hybrid` | **243** | 16 | **227** |
| `compile --tags jsc`（JavaScript） | 358 | 16 | 342 |
| `bun run fib.js` | 364 | 6 | 357 |
| `node fib.js` | 535 | 17 | 519 |

計算の部分だけで比べると、ハイブリッドのバイナリは、同じソースを JavaScriptCore で動かした場合より 1.5 倍、Node（V8）より 2.3 倍速く動きます。

!!! tip "目安"
    プリミティブ型の引数を取り、再帰や分岐の多い計算処理は抽出します。整数の `%` を回す密なループ、配列やオブジェクトを受け取る関数、とても頻繁に呼ばれる小さな関数は JavaScript に残します。そのうえで、両方のバイナリをビルドして比べてください。

    ```bash
    ramune compile -o app-js app.ts
    ramune compile --hybrid -o app-hybrid app.ts
    ```

!!! warning "スクリプトだけでなく、ハイブリッドのバイナリもテストする"
    JavaScript との違いが 1 つ残っています。抽出したクラスのフィールドは、宣言した型の値しか持てません。ほかの型の値を代入すると、JavaScript ならその値が入るところで、`TypeError`（`cannot assign to Counter.value: ...`）が投げられます。

    テストはコンパイルしたバイナリに対して実行し、どの関数が移ったかは `--hybrid-report` で確かめてください。

## Go から抽出の結果を調べる {#check-extraction-from-go}

`hybrid` パッケージ（[リファレンス](https://pkg.go.dev/github.com/i2y/ramune/hybrid)、英語）は、何もコンパイルせずにピッカーだけを動かします。自分のツールや CI で、どれだけ抽出できたかを報告するのに使えます。

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/i2y/ramune/hybrid"
)

func main() {
    report, err := hybrid.Analyze(os.Args[1])
    if err != nil {
        log.Fatal(err)
    }
    accepted, _, total := report.Stats()
    fmt.Printf("%d of %d declarations extracted: %v\n", accepted, total, report.ExtractedNames())
    for _, c := range report.Candidates {
        if !c.Extracted {
            fmt.Printf("  %s %s stays JavaScript: [%s]\n", c.Kind, c.Name, c.Reason.Code)
        }
    }
}
```

```console
$ go run . app.ts
1 of 2 declarations extracted: [fib]
  function show stays JavaScript: [object-type]
```

`Reason.Code` にはレポートと同じコード（`object-type`）が入り、`Reason.Detail` にはその後ろの説明文が入ります。

## サンプル {#examples}

- [`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid)：上のベンチマーク。どちらのエンジンでも、速くなる例と遅くなる例があります。
- [`examples/hybrid-multifile`](https://github.com/i2y/ramune/tree/main/examples/hybrid-multifile)：`lib/math.ts` と `lib/format.ts` の計算処理を、ファイルをまたいで抽出します。
- [`examples/hybrid-hono`](https://github.com/i2y/ramune/tree/main/examples/hybrid-hono)：抽出できるルートハンドラを持つ、Hono の Web アプリ。
- [`examples/hybrid-realworld`](https://github.com/i2y/ramune/tree/main/examples/hybrid-realworld)：lodash 風と zod 風のモジュールで、実際のコードをピッカーがどれだけ受け付けるかを測ります。

## 次のステップ {#next-steps}

- [ネイティブ拡張モジュール](native-modules.md)：何を Go に移すかを自分で決め、TypeScript のファイル全体を Go にコンパイルする。
- [TinyGo で単体の WASM を作る](wasm.md)：抽出した関数を小さな `.wasm` ファイルにする。
- [1 つのバイナリにコンパイルする](../cli/compile.md)：`ramune compile` のすべてのオプション。
- [性能](../reference/performance.md)：両方のエンジンの数値。

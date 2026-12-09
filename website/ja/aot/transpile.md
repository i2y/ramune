# TypeScript を Go に変換する

`ramune transpile` は、TypeScript のプログラムを Go のプロジェクトに変換します。できたプロジェクトは、読んで手を加え、Go のツールチェーンでビルドできます。TypeScript からは、`go:` という import の接頭辞を通して、どんな Go のパッケージでも呼べます。

!!! warning "実験的な機能"
    TypeScript から Go へのトランスパイラは、実験的な段階です。大きなコードベースや動的なコードベースでは、書き出された Go に手直しが必要になることがあります。アプリのホットパスをバイナリにコンパイルするなら、実用段階にある[ハイブリッド AOT](hybrid.md) を使ってください。ハイブリッド AOT は、規則のある関数だけを Go に移し、残りは JavaScript のまま動かします。

## ファイルをトランスパイルする {#transpile-a-file}

```ts title="main.ts"
import { Println } from "go:fmt";

interface Point {
  x: number;
  y: number;
}

enum Color {
  Red = "red",
  Green = "green",
}

class Counter {
  count: number;

  constructor(start: number) {
    this.count = start;
  }

  increment(): number {
    this.count += 1;
    return this.count;
  }
}

function first<T>(xs: T[]): T {
  return xs[0];
}

function dist(a: Point, b: Point): number {
  return Math.sqrt((a.x - b.x) ** 2 + (a.y - b.y) ** 2);
}

const c = new Counter(10);
c.increment();
Println("count:", c.increment());
Println("first:", first(["a", "b"]));
Println("color:", Color.Green);
const a: Point = { x: 0, y: 0 };
const b: Point = { x: 3, y: 4 };
Println("dist:", dist(a, b));
```

```bash
ramune transpile -o out main.ts
```

`out/` に `main.go` と `go.mod` ができます。

```go title="out/main.go"
package main

import (
	fmt "fmt"
	"github.com/i2y/ramune/jsrt"
	"math"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Color string

const (
	ColorRed   Color = "red"
	ColorGreen Color = "green"
)

type Counter struct {
	Count float64
}

func NewCounter(start float64) *Counter {
	s := &Counter{}
	s.Count = start
	return s
}

func (c *Counter) Increment() float64 {
	c.Count += float64(1)
	return c.Count
}

func first[T any](xs []T) T {
	return xs[0]
}

func dist(a Point, b Point) float64 {
	return math.Sqrt(jsrt.Pow((a.X-b.X), 2) + jsrt.Pow((a.Y-b.Y), 2))
}

func main() {
	c := NewCounter(10)
	c.Increment()
	fmt.Println("count:", c.Increment())
	fmt.Println("first:", first([]string{"a", "b"}))
	fmt.Println("color:", ColorGreen)
	a := Point{X: 0, Y: 0}
	b := Point{X: 3, Y: 4}
	fmt.Println("dist:", dist(a, b))
}
```

interface は構造体に、文字列の enum は型付きの定数のブロックになりました。クラスはコンストラクタとメソッドを持つ構造体に、ジェネリック関数は Go のジェネリック関数になっています。`**` は Ramune のランタイムヘルパーの `jsrt.Pow` になりました。Go の `math.Pow` と違い、JavaScript の規則に従います（`1 ** NaN` は `NaN`）。

## バイナリをビルドする {#build-a-binary}

`--compile` を付けると、一時ディレクトリにトランスパイルし、`go mod tidy` と `go build` を実行して、バイナリだけを残します。

```console
$ ramune transpile --compile -o app main.ts
$ ./app
count: 12
first: a
color: green
dist: 5
```

`ramune transpile` は `ramune-toolchain` の中で動きます。出力をビルドするには Go が必要です（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）。

## 複数のファイルをトランスパイルする {#transpile-several-files}

```bash
ramune transpile --module myapp -o out main.ts geometry.ts
```

最初のファイルがエントリです。ほかのファイルは、それぞれ専用のディレクトリにある Go のパッケージになり（`out/geometry/geometry.go`）、エクスポートした関数の名前は大文字で始まります（`geometry.Area`）。`--module` は Go のモジュール名を決めます。指定しなければ、エントリファイルの名前がモジュール名になります。

## TypeScript から Go のパッケージを呼ぶ {#call-go-packages-from-typescript}

Go のパッケージは、`go:` の接頭辞を付ければどれでも import できます。戻り値が複数ある Go の関数は、それらを配列で返すので、分割代入で受け取ります。

```ts title="main.ts"
import { Println } from "go:fmt";
import { Atoi } from "go:strconv";

const [n, err] = Atoi("42");
if (err !== null) {
  Println("not a number:", err);
} else {
  Println("parsed:", n);
}
```

これは `n, err := strconv.Atoi("42")` にコンパイルされます。接頭辞には、サードパーティの Go モジュールのパスも書けます（`go:github.com/...`）。

このようなファイルを型検査するには、使うパッケージの型宣言を生成します。

```console
$ ramune typegen -o go.d.ts go:fmt go:strconv
wrote go.d.ts
$ ramune check main.ts go.d.ts
✓ 2 file(s) checked, no errors
```

`go.d.ts` は、パッケージごとにモジュールを宣言します（`declare module "go:strconv"`）。複数の戻り値はタプルに、`error` の戻り値は `Error | null` になります。たとえば `Atoi(s: string): [number, Error | null]` です。

!!! note "`go:` の import にはトランスパイラが必要"
    `go:` の import を含むファイルは、`ramune transpile` で使うためのものです。`ramune run` は `go:fmt` を読み込めません。

## 型の対応 {#how-types-map}

| TypeScript | Go |
|---|---|
| `number` | `float64` |
| `string`、`boolean` | `string`、`bool` |
| `T[]` | `[]T` |
| `T | null`、`T | undefined` | `*T` |
| `Map<K, V>`、`Set<T>` | `map[K]V`、`map[T]struct{}` |
| `Promise<T>` | `*promise.Promise[T]`（Ramune の `jsrt/promise`） |
| `interface` | `struct` |
| `class` | `New<Name>` コンストラクタとメソッドを持つ `struct` |
| 文字列の enum | `const` ブロックを持つ名前付きの型 |
| 型パラメータ | Go の型パラメータ |
| テンプレートリテラル | `fmt.Sprintf` |
| `console.log` | Ramune の `jsrt/console` |

ランタイムの助けが要る変換（`console.log`、Promise、配列と文字列の一部のヘルパー）は、Ramune のモジュール `github.com/i2y/ramune/jsrt` にある小さなパッケージを使います。生成された `go.mod` がこのモジュールを require しているのは、そのためです。

## 制限を知っておく {#know-the-limits}

- デコレータ、ジェネレータ（`yield`）、動的な `import()`、`Symbol`、`Proxy` には対応していません。
- `number` はすべて `float64` ですが、ループのカウンタ、`.length`、Go の関数が返す整数は `int` です。両者を混ぜた算術は、ビルドに失敗することがあります（`mismatched types float64 and int`）。
- 別のファイルの interface で型を付けたオブジェクトリテラルは `map[string]any` になり、構造体が必要な場所でビルドに失敗します。

`--compile` を付けなければ、出力先のディレクトリで自分で `go build` を実行し、エラーを生成されたファイルと照らし合わせて、その場で直せます。

## 次のステップ {#next-steps}

- [ハイブリッド AOT（--hybrid）](hybrid.md)：変換できるものだけをコンパイルし、残りは JavaScript のまま動かす。
- [ネイティブ拡張モジュール](native-modules.md)：トランスパイルした TypeScript のモジュールを、Ramune のバイナリにリンクする。
- [型検査、整形、リント](../cli/check-fmt-lint.md)：`ramune check` などのコマンド。

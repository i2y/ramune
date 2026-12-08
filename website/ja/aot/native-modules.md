# ネイティブ拡張モジュール

TypeScript でモジュールを書くと、`ramune compile --native` がそれを Go に変換し、バイナリにリンクします。JavaScript からは `require('native:<name>')` で読み込みます。数値計算やデータ処理のライブラリのように、モジュールをまるごとコンパイルした Go として動かしたいときに使います。

!!! warning "実験的な機能"
    `--native` は、Ramune の TypeScript から Go へのトランスパイラを使います。このトランスパイラは実験的な段階です。このページに載せたような型付きの関数、interface、クラス、async 関数は動きます。それ以外のコードからは、コンパイルできない Go が生成されることがあります。そのときは `ramune compile` が止まって Go のコンパイラのエラーを表示するので、TypeScript の側を直します。変換できないものは JavaScript に残したまま自動で抽出したいなら、[ハイブリッド AOT](hybrid.md) を使ってください。

## TypeScript のモジュールを Go にコンパイルする {#compile-a-typescript-module-to-go}

```ts title="math.ts"
export function fibonacci(n: number): number {
  if (n <= 1) return n;
  return fibonacci(n - 1) + fibonacci(n - 2);
}
```

```js title="app.js"
const { fibonacci } = require('native:math');
console.log(fibonacci(35)); // コンパイルされた Go として動く
```

```console
$ ramune compile --native math.ts -o myapp app.js
native: math → 1 functions
compiled: myapp
$ ./myapp
9227465
```

モジュールの名前はファイル名から決まります。`math.ts` は `native:math` になり、エクスポートした関数の名前はそのままです。エントリの `app.js` は JavaScript のまま動きます（TypeScript でもかまいません）。

オプションはエントリファイルの前に書いてください。`ramune compile` は、最初のファイル名より後ろをすべて無視します。また、`ramune compile` は Go のプログラムをビルドするので、`ramune-toolchain` と Go 1.27.1 以降が必要です（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）。

!!! note "コンパイルしたバイナリの中だけで使える"
    `native:` のモジュールは、`ramune compile` がビルドしたバイナリの中にだけあります。`ramune run app.js` では `Cannot find module 'native:math'` というエラーになります。

## 複数のネイティブファイルを使う {#use-several-native-files}

ファイルごとに `--native` を繰り返します。あるネイティブファイルから、別のネイティブファイルを import することもできます。

```ts title="geometry.ts"
import { square } from "./math";

export function circleArea(radius: number): number {
  return Math.PI * square(radius);
}
```

```ts title="math.ts"
export function square(x: number): number {
  return x * x;
}
```

```js title="app.js"
const { square } = require('native:math');
const { circleArea } = require('native:geometry');

console.log(square(5));     // 25
console.log(circleArea(5)); // 78.53981633974483
```

```bash
ramune compile --native math.ts --native geometry.ts -o myapp app.js
```

## オブジェクトと配列を渡す {#pass-objects-and-arrays}

エクスポートした `interface` は、Go の構造体になります。JavaScript から渡したオブジェクトは、この構造体に変換されます。逆に戻り値として受け取ると、JavaScript には、構造体のフィールドを読むプロパティを持つオブジェクトが届きます。プロパティはゲッターとセッターなので、`JSON.stringify` では値が、`console.log` ではアクセサが表示されます。数値、文字列、真偽値の配列は、Go のスライスに変換されます。

```ts title="types.ts"
export interface Point {
  x: number;
  y: number;
}

export function distance(a: Point, b: Point): number {
  const dx = a.x - b.x;
  const dy = a.y - b.y;
  return Math.sqrt(dx * dx + dy * dy);
}

export function midpoint(a: Point, b: Point): Point {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
}

export function scale(xs: number[], k: number): number[] {
  return xs.map((x) => x * k);
}
```

```js title="app.js"
const { distance, midpoint, scale } = require('native:types');

const a = { x: 0, y: 0 };
const b = { x: 3, y: 4 };
console.log(distance(a, b)); // 5
console.log(JSON.stringify(midpoint(a, b))); // {"x":1.5,"y":2}
console.log(scale([1, 2, 3], 10)); // [ 10, 20, 30 ]
```

## Go とつながったクラスのインスタンスを返す {#return-class-instances-with-live-properties}

エクスポートしたクラスごとに、モジュールは `new` にクラス名を続けた名前のファクトリをエクスポートします。ファクトリが返すオブジェクトの裏には Go の構造体があります。プロパティを読むと Go のフィールドを読み、代入すると Go のフィールドに書き込み、メソッドは Go で動きます。

```ts title="counter.ts"
export class Counter {
  count: number;
  name: string;

  constructor(name: string) {
    this.name = name;
    this.count = 0;
  }

  increment(): number {
    this.count += 1;
    return this.count;
  }
}
```

```js title="app.js"
const { newCounter } = require('native:counter');

const c = newCounter("hits");
c.increment();
c.increment();
console.log(c.count); // 2
c.count = 100;        // Go のフィールドに書き込む
c.increment();
console.log(c.count); // 101
```

- 自分で `newCounter` を宣言しないでください。生成されるファクトリが、すでにその名前を使っています。
- 初期値はコンストラクタで代入します。`count: number = 10` のようなフィールドの初期化子は、現在のリリースでは引き継がれません。そのフィールドは Go のゼロ値（`0`、`""`、`false`）から始まります。

## Promise を返す {#return-promises}

`async` 関数は、JavaScript に Promise を返します。

```ts title="greet.ts"
export async function greet(name: string): Promise<string> {
  return "Hello, " + name + "!";
}
```

```js title="app.js"
const { greet } = require('native:greet');
greet("World").then((s) => console.log(s)); // Hello, World!
```

## 制限を知っておく {#know-the-limits}

- **ジェネリック関数**はエクスポートできません。コンパイルするとジェネリック関数ごとに警告が出て、その関数は除かれます。ジェネリックでない関数で包んでください。
- **インスタンスが解放されるのは、ランタイムを閉じたとき**です。JavaScript がインスタンスを手放しても解放されません。短命なインスタンスを大量に作る、長時間動くサーバーでは、メモリの使用量が増え続けます。
- **数値の型**：`number` は Go の `float64` になりますが、ループのカウンタと `.length` は `int` になります。両者が 1 つの式で出会うと、Go のビルドが `mismatched types float64 and int` で失敗することがあります。
- **対応していない TypeScript**：デコレータ、ジェネレータ、`Symbol`、`Proxy`。トランスパイラが扱える範囲は「[TypeScript を Go に変換する](transpile.md)」を参照してください。

## --native と --hybrid を使い分ける {#choose-between---native-and---hybrid}

| | `--native file.ts` | `--hybrid` |
|---|---|---|
| Go に移るもの | 指定したファイル全体 | ピッカー（Go に移せる関数を選ぶ部分）が受け付けた関数。すべてのファイルが対象 |
| 変換できないコード | Go のビルドが失敗するので、コードを直す | JavaScript のまま残る |
| 呼び出し方 | `require('native:<name>')` | 今ある呼び出しのまま |
| 状態 | 実験的 | 実用段階 |

まるごと Go にしたい、それだけで完結したモジュールには `--native` を使います。既存のアプリに手を入れずに速くしたいなら `--hybrid` を使います。

## モジュールを Go で書く {#write-the-module-in-go-instead}

ネイティブのコードを Go で書きたいなら、Ramune を組み込んだプログラムで `NativeModuleFromFuncs` を使います。型付きの Go 関数から、同じ種類の `native:` モジュールを作れます。`require('native:math')` を呼ぶ JavaScript のコードは、どちらの方法で作ったモジュールでも動きます。「[型付きの Go 関数をモジュールとして公開する](../go/modules.md#expose-typed-go-functions-as-a-module)」を参照してください。

## サンプル {#examples}

どれも、そのディレクトリで `ramune compile --native <file>.ts -o app app.js` を実行してビルドし（`native-multi` では 2 つのファイルにそれぞれ `--native` を付けます）、`./app` で動かします。

- [`native-class`](https://github.com/i2y/ramune/tree/main/examples/native-class)：Go とつながったプロパティとメソッドを持つクラス。
- [`native-struct`](https://github.com/i2y/ramune/tree/main/examples/native-struct)：interface を構造体として受け取り、構造体として返す。
- [`native-async`](https://github.com/i2y/ramune/tree/main/examples/native-async)：Promise を返す async 関数。
- [`native-multi`](https://github.com/i2y/ramune/tree/main/examples/native-multi)：一方がもう一方を import する、2 つのネイティブファイル。

## 次のステップ {#next-steps}

- [ハイブリッド AOT（--hybrid）](hybrid.md)：何を Go に移すかをピッカーに選ばせる。
- [TypeScript を Go に変換する](transpile.md)：プログラム全体を Go のプロジェクトにする。
- [モジュール、プラグイン、npm パッケージ](../go/modules.md)：Go のコードからネイティブモジュールを作る。

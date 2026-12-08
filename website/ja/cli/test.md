# テストする

`ramune test` はテストファイルを探し、組み込みの Jest 風の API（`describe`、`test`、`expect`、`jest.fn()`、`jest.spyOn()`）で実行します。インストールも設定も要らず、TypeScript のテストもそのまま動きます。

## テストを書く {#write-a-test}

```ts title="cart.ts"
export class Cart {
  items: { name: string; price: number }[] = [];
  add(name: string, price: number) {
    this.items.push({ name, price });
  }
  total(): number {
    return this.items.reduce((sum, item) => sum + item.price, 0);
  }
}
```

```ts title="cart.test.ts"
import { Cart } from "./cart";

describe("Cart", () => {
  let cart: Cart;

  beforeEach(() => {
    cart = new Cart();
  });

  test("starts empty", () => {
    expect(cart.items).toHaveLength(0);
    expect(cart.total()).toBe(0);
  });

  test("adds up prices", () => {
    cart.add("tea", 3.5);
    cart.add("cake", 4);
    expect(cart.total()).toBeCloseTo(7.5);
    expect(cart.items.map((i) => i.name)).toEqual(["tea", "cake"]);
  });

  test.todo("applies discounts");
});

test("mocks a callback", () => {
  const notify = jest.fn().mockReturnValue(true);
  expect(notify("paid")).toBe(true);
  expect(notify).toHaveBeenCalledWith("paid");
  expect(notify).toHaveBeenCalledTimes(1);
});
```

```console
$ ramune test
 cart.test.ts
  ✓ Cart > starts empty (1ms)
  ✓ Cart > adds up prices (0ms)
  ◌ Cart > applies discounts (todo)
  ✓ mocks a callback (0ms)

 3 passed, 1 skipped (55ms)
```

テストファイルでは `describe`、`test`、`expect` などがグローバルに用意されているので、import は要りません。

## テストを実行する {#run-tests}

```bash
ramune test                  # カレントディレクトリ以下のすべてのテストファイル
ramune test src/             # src/ 以下のすべてのテストファイル
ramune test cart.test.ts     # 1 つのファイルだけ
```

- テストファイルとして扱うのは、名前が `*.test.ts`、`*.test.js`、`*.spec.ts`、`*.spec.js`、`*_test.ts`、`*_test.js` のファイルです。`node_modules` は飛ばします。
- 引数はファイルかディレクトリです。名前のパターンではないので、`cart` がディレクトリでなければ、`ramune test cart` は何も見つけません。
- ファイルごとに、Node.js の API と `fetch` を備えた新しいランタイムで実行します。そのため、あるファイルの状態がほかのファイルに漏れることはありません。
- `-p <package>` は、[`ramune run -p`](run.md#add-npm-packages-with--p) と同じように、その実行のために npm パッケージを読み込みます。

`ramune test` は、失敗したテストがあるとき、読み込めないファイルがあるとき、テストファイルが 1 つも見つからないときに、ステータス 1 で終了します。それ以外は 0 で終了します。CI のジョブに必要なのは、これだけです。

## 失敗を読み解く {#read-a-failure}

```ts title="math.test.ts"
test("adds numbers", () => {
  expect(0.1 + 0.2).toBe(0.3);
});
```

```console
$ ramune test math.test.ts
 math.test.ts
  ✗ adds numbers (0ms)
    Error: Expected 0.3 but got 0.30000000000000004

 0 passed, 1 failed (50ms)
```

このような数値の比較には `toBeCloseTo` を使います。

## テストの API を使う {#use-the-test-api}

| 関数 | 動作 |
|---|---|
| `describe(name, fn)` | テストをまとめる。名前は入れ子になる（`Cart > adds up prices`） |
| `test(name, fn)`、`it(name, fn)` | テストを定義して実行する |
| `test.skip(name, fn)` | テストを実行せず、スキップしたと報告する |
| `test.todo(name)` | まだ書いていないテストとして報告する |
| `beforeEach(fn)`、`afterEach(fn)` | 現在の `describe` と、その中の `describe` に含まれる各テストの前後に実行する |

### マッチャー {#matchers}

`expect(value)` には次のマッチャーがあります。

- 等しさ：`toBe`（`===`）、`toEqual`（値の JSON を比べる）
- 真偽：`toBeTruthy`、`toBeFalsy`、`toBeNull`、`toBeUndefined`、`toBeDefined`
- 数値：`toBeGreaterThan`、`toBeGreaterThanOrEqual`、`toBeLessThan`、`toBeLessThanOrEqual`、`toBeCloseTo(n, digits = 2)`
- 文字列と配列：`toContain`、`toHaveLength`、`toMatch`（部分文字列か正規表現）
- オブジェクトとエラー：`toBeInstanceOf`、`toThrow`（メッセージの部分文字列も指定できる）
- モック：`toHaveBeenCalled`、`toHaveBeenCalledTimes`、`toHaveBeenCalledWith`、`toHaveReturnedWith`
- 否定：`expect(value).not.` に続けて使える `toBe`、`toEqual`、`toContain`、`toBeNull`、`toBeUndefined`、`toThrow`

### モックとスパイ {#mocks-and-spies}

```ts title="mock.test.ts"
test("mocks and spies", () => {
  const fetchUser = jest.fn()
    .mockReturnValueOnce({ name: "Ada" })
    .mockReturnValue(null);
  expect(fetchUser()).toEqual({ name: "Ada" });
  expect(fetchUser()).toBeNull();

  const spy = jest.spyOn(console, "log");
  console.log("done");
  expect(spy).toHaveBeenCalledWith("done");
  spy.mockRestore();
});
```

モック関数は、呼び出しを `mock.calls`、`mock.results`、`mock.instances` に記録します。メソッドには `mockImplementation`、`mockReturnValue`、`mockResolvedValue`、`mockRejectedValue`（どれも末尾に `Once` を付けた版がある）、`mockClear`、`mockReset` があります。`jest.spyOn(object, method)` は、メソッドを、元のメソッドを呼ぶモックに置き換えます。`mockRestore()` を呼ぶと元に戻ります。`jest.clearAllMocks()` と `jest.resetAllMocks()` は、すべてのモックに作用します。

### `bun:test` から import する {#import-from-buntest}

Bun 向けに書いたテストは、そのまま動きます。

```ts
import { describe, test, expect, mock, spyOn } from "bun:test";

describe("bun:test", () => {
  test("works", () => {
    const fn = mock(() => 42);
    expect(fn()).toBe(42);
  });
});
```

`bun:test` は、ほかに `it`、`beforeEach`、`afterEach`、`beforeAll`、`afterAll`、`jest` もエクスポートしています。

## 現時点での制限 {#know-the-limits}

このランナーは、同期的な単体テストなら十分にこなせます。ただし、Jest の API には、まだないものや、まだ動かないものがあります。

!!! warning "まだ対応していないもの"
    - **非同期のテスト**：Promise を返すテストは、関数が戻った時点で成功になります。`await` の後で失敗したアサーションや、reject された Promise は報告されません。
    - **`beforeAll` と `afterAll`** は、書いてもエラーにはなりませんが、実行されません。
    - **`test.only`** を使っても、実行するテストは絞られません。すべてのテストが動きます。
    - `jest.mock()` は何もしません。`describe.skip`、`describe.only`、`test.each`、`expect(...).resolves` と `.rejects`、`toStrictEqual`、`toMatchObject`、スナップショットテストはありません。
    - `toEqual` は JSON で比べるので、オブジェクトのキーの順序が結果に影響します。`Map`、`Set`、値が `undefined` のプロパティは比べられません。

## 次のステップ {#next-steps}

- [スクリプトを実行する](run.md)：テストしたコードを動かす。
- [型検査、整形、リント](check-fmt-lint.md)：CI で使うほかの検査。
- [パッケージとバンドル](packages.md)：テスト用のヘルパーを npm から入れる。

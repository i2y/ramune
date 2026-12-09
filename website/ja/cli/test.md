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

- テストファイルとして扱うのは、名前が `.test`、`_test`、`.spec`、`_spec` のどれかに `.js`、`.ts`、`.tsx` が続くファイル（`cart.test.ts`、`api_spec.js` など）です。`node_modules` は飛ばします。
- 引数はファイルかディレクトリです。名前のパターンではないので、`cart` がディレクトリでなければ、`ramune test cart` は何も見つけません。
- ファイルごとに、Node.js の API と `fetch` を備えた新しいランタイムで実行します。そのため、あるファイルの状態がほかのファイルに漏れることはありません。
- `--timeout <ms>` は、各テストとフックの制限時間を決めます。既定は 5000 です（「[非同期のテストとタイムアウト](#async-tests-and-timeouts)」を参照）。
- `-p <package>` は、[`ramune run -p`](run.md#add-npm-packages-with--p) と同じように、その実行のために npm パッケージを読み込みます。

`ramune test` は、失敗したテストがあるとき、読み込めないファイルがあるとき、テストファイルが 1 つも見つからないときに、ステータス 1 で終了します。それ以外は 0 で終了します。CI のジョブに必要なのは、これだけです。

結果は標準エラー出力に書き出されます。印と集計に色を付けるかどうかは、Node.js と同じ方法で決まります。色が付くのは、標準エラー出力が 2 色より多く使えるターミナルのときか、`FORCE_COLOR` で色を指定したときです。`FORCE_COLOR` がなければ、空でない `NO_COLOR` で色が付かなくなります（「[環境変数](../reference/cli.md#environment-variables-and-env-files)」を参照）。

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
| `test(name, fn, timeout?)`、`it(name, fn, timeout?)` | テストを定義する |
| `beforeAll(fn)`、`afterAll(fn)` | 現在の `describe`（トップレベルならファイル）のテストの前と後に、1 回ずつ実行する |
| `beforeEach(fn)`、`afterEach(fn)` | 現在の `describe` と、その中の `describe` に含まれる各テストの前後に実行する |
| `test.skip`、`describe.skip` | テストを実行せず、スキップしたと報告する |
| `test.only`、`describe.only` | ファイルの中で、これらのテストだけを実行する。ファイルのほかのテストは、スキップしたと報告する |
| `test.todo(name)`、`describe.todo` | まだ書いていないテストとして報告する |
| `test.each(table)`、`describe.each(table)` | 表の行ごとに、テストかグループを 1 つ定義する |
| `test.if(condition)`、`test.skipIf(condition)`、`test.todoIf(condition)`、`describe.if`、`describe.skipIf` | 条件に応じて、実行する、スキップする、todo にする |

### 非同期のテストとタイムアウト {#async-tests-and-timeouts}

テストやフックは、`async` 関数にしても、Promise を返しても、`done` コールバックを受け取ってもかまいません。ランナーはその完了を待ちます。Promise が reject されたり、`await` の後でアサーションが失敗したりすると、テストは失敗します。

```ts title="users.test.ts"
const db = { users: [] as string[], open: false };

beforeAll(async () => {
  await new Promise((r) => setTimeout(r, 10));
  db.open = true;
});

afterAll(() => {
  db.open = false;
});

describe("users", () => {
  test("the database is open", () => {
    expect(db.open).toBe(true);
  });

  test("loads a user", async () => {
    const user = await Promise.resolve({ name: "Ada", roles: ["admin"] });
    expect(user).toEqual({ name: "Ada", roles: ["admin"] });
    await expect(Promise.resolve(42)).resolves.toBe(42);
    await expect(Promise.reject(new Error("gone"))).rejects.toThrow("gone");
  });

  test.each([
    [1, 1, 2],
    [2, 3, 5],
  ])("add(%i, %i) is %i", (a, b, sum) => {
    expect(a + b).toBe(sum);
  });

  test("waits too long", async () => {
    await new Promise((r) => setTimeout(r, 200));
  }, 50);
});
```

```console
$ ramune test users.test.ts
 users.test.ts
  ✓ users > the database is open (0ms)
  ✓ users > loads a user (0ms)
  ✓ users > add(1, 1) is 2 (0ms)
  ✓ users > add(2, 3) is 5 (0ms)
  ✗ users > waits too long (51ms)
    Error: test timed out after 50ms

 4 passed, 1 failed (115ms)
```

- `expect(promise).resolves` と `.rejects` は、Promise の完了を待ってから、その値かエラーにマッチャーを適用します。`await` するか、テストから return してください。
- テストとフックは、それぞれ 5 秒まで実行できます。関数の後ろに数値（上の例では `50`）か `{ timeout: 50 }` を書くと、そのテストやフックの制限時間になります。`--timeout <ms>` は実行全体の既定値を、`jest.setTimeout(ms)`（`bun:test` では `setDefaultTimeout`）はそのファイルの既定値を変えます。`0` は制限なしを意味します。
- `test.each` には行の配列を渡します。配列の行は、その要素がテストの引数になります。それ以外の行は、行そのものが 1 つの引数になります。名前には、printf 風のプレースホルダー（`%s`、`%d`、`%i`、`%p`、`%j`、行の番号を表す `%#`）か、オブジェクトの行のプロパティを表す `$name` を書けます。

### マッチャー {#matchers}

`expect(value)` には次のマッチャーがあります。

- 等しさ：`toBe`（`Object.is`）、`toEqual`（中身を再帰的に比べる。`Map`、`Set`、日付、型付き配列も比べ、値が `undefined` のプロパティは無視する）、`toStrictEqual`（そうしたプロパティ、配列の穴、クラスも比べる）、`toMatchObject`（期待するオブジェクトにあるプロパティだけを比べる）
- 真偽：`toBeTruthy`、`toBeFalsy`、`toBeNull`、`toBeUndefined`、`toBeDefined`、`toBeNaN`
- 数値：`toBeGreaterThan`、`toBeGreaterThanOrEqual`、`toBeLessThan`、`toBeLessThanOrEqual`、`toBeCloseTo(n, digits = 2)`
- 文字列と配列：`toContain`、`toContainEqual`、`toHaveLength`、`toMatch`（部分文字列か正規表現）
- オブジェクトとエラー：`toHaveProperty(path, value?)`、`toBeInstanceOf`、`toBeTypeOf`、`toThrow`（メッセージの部分文字列か正規表現、エラーのクラス、エラーも指定できる）
- モック：`toHaveBeenCalled`、`toHaveBeenCalledTimes`、`toHaveBeenCalledWith`、`toHaveBeenLastCalledWith`、`toHaveBeenNthCalledWith`、`toHaveReturned`、`toHaveReturnedTimes`、`toHaveReturnedWith`。Jest の古い名前（`toBeCalled`、`toBeCalledWith` など）も使える

どのマッチャーも、`.not`、`.resolves`、`.rejects` に続けて使えます。`toEqual`、`toMatchObject`、`toHaveBeenCalledWith` などの期待値の中では、`expect.anything()`、`expect.any(Number)`、`expect.objectContaining({...})`、`expect.arrayContaining([...])`、`expect.stringContaining("...")`、`expect.stringMatching(/.../)` が、ある種類の値に一致します。`expect.assertions(n)` は、アサーションがちょうど `n` 個でないテストを、`expect.hasAssertions()` は、アサーションが 1 つもないテストを失敗させます。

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

モック関数は、呼び出しを `mock.calls`、`mock.results`、`mock.instances` に記録します。メソッドには `mockImplementation`、`mockReturnValue`、`mockResolvedValue`、`mockRejectedValue`（どれも末尾に `Once` を付けた版がある）、`mockReturnThis`、`mockClear`、`mockReset` があります。`jest.spyOn(object, method)` は、メソッドを、元のメソッドを呼ぶモックに置き換えます。`mockRestore()` を呼ぶと元に戻ります。`jest.clearAllMocks()`、`jest.resetAllMocks()`、`jest.restoreAllMocks()` は、すべてのモックに作用します。`jest.isMockFunction(f)` で、`f` がモックかどうかを確かめられます。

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

`bun:test` は、ほかに `it`、`beforeEach`、`afterEach`、`beforeAll`、`afterAll`、`setDefaultTimeout`、`jest` もエクスポートしています。

## 現時点での制限 {#know-the-limits}

!!! warning "まだ対応していないもの"
    - モジュールのモック：`jest.mock()` と `jest.unmock()` は何もしません。
    - スナップショットテスト（`toMatchSnapshot`）、偽のタイマー（`jest.useFakeTimers`）、`expect.extend`
    - `test.each` の、タグ付きテンプレートで書いた表。行の配列を使ってください。
    - テストの並行実行：ファイルの中のテストは、1 つずつ順に動きます。
    - 名前によるテストの選択（`-t`）、ウォッチモード、カバレッジ

## 次のステップ {#next-steps}

- [スクリプトを実行する](run.md)：テストしたコードを動かす。
- [型検査、整形、リント](check-fmt-lint.md)：CI で使うほかの検査。
- [パッケージとバンドル](packages.md)：テスト用のヘルパーを npm から入れる。

# 型検査、整形、リント

Ramune には、TypeScript の型検査器とフォーマッタ、それにリンターが入っています。型検査器とフォーマッタは TypeScript 7.0 のコンパイラである [typescript-go](https://github.com/microsoft/typescript-go)、リンターは [rslint](https://github.com/web-infra-dev/rslint) です。npm パッケージも設定もなしに `check`、`fmt`、`lint` が使えます。どれも問題を見つけるとステータス 1 で終了するので、そのまま CI に組み込めます。

!!! note "これらのコマンドは `ramune-toolchain` で動く"
    `ramune` は `check`、`fmt`、`lint` を `ramune-toolchain` に引き渡します。どのリリースアーカイブにも入っている、2 つめのバイナリです。`ramune` と同じディレクトリか、`PATH` の通った場所に置いてください（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）。`ramune lint` には `ramune` 自身も必要です。リントの設定ファイルを評価するのは `ramune` だからです。

## 型検査する {#type-check}

```bash
ramune check app.ts            # ファイルを検査する
ramune check src/              # src/ 以下のすべての .ts と .tsx を検査する
ramune check                   # カレントディレクトリを検査する
ramune run --check app.ts      # 検査して、エラーがなければ実行する
```

```ts title="bad.ts"
const count: number = "three";
```

```console
$ ramune check bad.ts
/Users/you/project/bad.ts(1,7): error TS2322: Type 'string' is not assignable to type 'number'.
$ ramune check ok.ts
✓ 1 file(s) checked, no errors
```

- `ramune check` は、`node_modules` を飛ばしながら、`.ts` と `.tsx` のファイルを TypeScript 7.0（`typescript/v7.0.2` に固定した typescript-go）で型検査します。
- 検査は常に strict モードで行い、`.tsx` の JSX は Ramune の[ターミナル UI のコンポーネント](../apps/tui.md)向けにコンパイルします。`tsconfig.json` は読みません。
- エラーは `file(line,column): error TScode: message` の形で標準エラー出力に書き出され、終了ステータスは 1 になります。

!!! warning "0.24.0 の既知の問題"
    型検査器が TypeScript の標準ライブラリを読み込みません。そのため、`console`、`Promise`、`Map`、配列のメソッドといった組み込みのものを使うと、どれもエラーとして報告され、正しいコードでも検査に通りません。

    ```ts title="app.ts"
    const names: string[] = ["a", "b"];
    console.log(names.map((n) => n.toUpperCase()));
    ```

    ```console
    $ ramune check app.ts
    /Users/you/project/app.ts(2,1): error TS2584: Cannot find name 'console'. Do you need to change your target library? Try changing the 'lib' compiler option to include 'dom'.
    /Users/you/project/app.ts(2,19): error TS2339: Property 'map' does not exist on type '{}'.
    /Users/you/project/app.ts(2,24): error TS7006: Parameter 'n' implicitly has an 'any' type.
    ```

    修正されるまでは、組み込みの名前についてのエラーは誤検知として扱ってください。また、`--check` はエラーが 1 つでもあると実行を止めるので、`ramune run` のコマンドには付けないでください。

## 整形する {#format}

```bash
ramune fmt .                   # カレントディレクトリ以下のすべての JS/TS ファイルを整形する
ramune fmt src/app.ts          # 1 つのファイルを整形する
ramune fmt --check .           # 整形が必要なファイルを報告するだけ（CI 向け）
```

次のファイルで試します。

```ts title="app.ts"
const greeting:string="hello"
function   shout(s:string){return s.toUpperCase()+"!"}
console.log( shout(greeting) )
```

```console
$ ramune fmt --check app.ts
app.ts
$ ramune fmt app.ts
✓ 1 file(s) formatted
$ cat app.ts
const greeting: string = "hello"
function shout(s: string) { return s.toUpperCase() + "!" }
console.log(shout(greeting))
```

- `ramune fmt` は、`node_modules` を飛ばしながら、`.js`、`.jsx`、`.ts`、`.tsx`、`.mjs`、`.mts`、`.cjs`、`.cts` のファイルをその場で書き換えて整形します。
- 整形には、typescript-go のフォーマッタを既定の設定のまま使います。空白を整え、インデントはスペース 4 つにします。引用符、セミコロン、改行はそのまま残します。整形の仕方を変えるオプションはありません。
- `--check` は、整形が必要なファイルを一覧にして、ステータス 1 で終了します。そうしたファイルがなければ、`✓ N file(s) already formatted` と表示します。

## リントする {#lint}

```bash
ramune lint                    # カレントディレクトリをリントする
ramune lint src/ app.ts        # いくつかのファイルとディレクトリをリントする
ramune lint --fix .            # 自動で直せるものを直す
```

```ts title="app.ts"
let unused = 1;
const value: any = JSON.parse("{}");
debugger;
if (value == null) {
  console.log("empty");
}
```

```console
$ ramune lint app.ts
/Users/you/project/app.ts(1,5): 'unused' is assigned a value but never used. Allowed unused vars must match /^_/u. [@typescript-eslint/no-unused-vars] error
/Users/you/project/app.ts(1,5): 'unused' is never reassigned. Use 'const' instead. [prefer-const] error
/Users/you/project/app.ts(2,14): Unexpected any. Specify a different type. [@typescript-eslint/no-explicit-any] error
/Users/you/project/app.ts(3,1): Unexpected 'debugger' statement. [no-debugger] error
```

設定ファイルがなければ、rslint が推奨する JavaScript と TypeScript のルールが適用されます。rslint と同じく、実行が失敗するのはエラーがあるときだけです。警告は表示されますが、終了ステータスは 0 のままです。問題がなければ、`ramune lint` は `✓ N file(s) linted, no issues` と表示します。

### 問題を自動で直す {#fix-issues-automatically}

```console
$ ramune lint --fix app.ts
/Users/you/project/app.ts(1,7): 'unused' is assigned a value but never used. Allowed unused vars must match /^_/u. [@typescript-eslint/no-unused-vars] error
/Users/you/project/app.ts(2,14): Unexpected any. Specify a different type. [@typescript-eslint/no-explicit-any] error
/Users/you/project/app.ts(3,1): Unexpected 'debugger' statement. [no-debugger] error
✓ fixed 1 issue(s)
```

`--fix` はファイルを書き換え（この例では `let` が `const` になりました）、残った問題を表示します。

### ルールを設定する {#configure-the-rules}

`ramune lint` は、`rslint` の CLI と同じように、rslint の flat config である `rslint.config.ts`（または `.js`、`.mjs`、`.mts`）を読み込みます。

```ts title="rslint.config.ts"
import { defineConfig, globalIgnores, js, ts } from '@rslint/core';

export default defineConfig([
  globalIgnores(['dist/**']),
  js.configs.recommended,
  ts.configs.recommended,
  { rules: { 'no-console': 'warn' } },
]);
```

```console
$ ramune lint
/Users/you/project/app.ts(2,1): Unexpected console statement. [no-console] warning
```

`@rslint/core` は、Ramune の rslint に合ったバージョンが Ramune に組み込まれているので、インストールは要りません。提供するのは `defineConfig`、`globalIgnores`、`globals` と、プリセットの `js`、`ts`、`importPlugin`、`jestPlugin`、`jsxA11yPlugin`、`nodePlugin`、`promisePlugin`、`reactHooksPlugin`、`reactPlugin`、`rstestPlugin`、`unicornPlugin` です。設定ファイルは、Ramune が自分のランタイムで評価します。`@rslint/core` を devDependencies に加える必要があるのは、エディタで設定ファイルを型検査したいときだけです。

ESLint のプラグイン（`plugins` のオブジェクト形式）には対応していません。

### 設定ファイルを作る {#create-a-config}

```console
$ ramune lint --init
Created rslint.config.ts with TypeScript recommended config.
```

`--init` は、カレントディレクトリにひな形の設定ファイルを書き出します。

- `tsconfig.json` があれば、JavaScript と TypeScript のプリセットを使う `rslint.config.ts` を書き出します。
- なければ、JavaScript のプリセットだけを使う設定を書き出します。ファイル名は、`"type": "module"` と書いた `package.json` の下なら `rslint.config.js`、そうでなければ `rslint.config.mjs` です。

`ramune lint` がもう読まない `rslint.json` や `rslint.jsonc` があれば、新しい形式に変換します。設定ファイルがすでにあれば、そこで止まります。

## CI で実行する {#run-them-in-ci}

```bash
ramune fmt --check .
ramune lint .
ramune test
```

どのコマンドも、問題を見つけるとステータス 1 で終了します。

## 次のステップ {#next-steps}

- [テストする](test.md)：組み込みのテストランナー。
- [スクリプトを実行する](run.md)：検査したコードを動かす。
- [1 つのバイナリにコンパイルする](compile.md)：できたものを配布する。

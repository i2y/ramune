# スクリプトを実行する

`ramune run` は、Node.js がメインスクリプトを実行するのと同じように、JavaScript や TypeScript のファイルを実行します。TypeScript、ES モジュール、CommonJS、トップレベルの `await`、npm パッケージが、設定なしで動きます。このページでは、式をその場で評価する方法、REPL、`.env` ファイル、`package.json` のスクリプトも扱います。

## ファイルを実行する {#run-a-file}

```console
$ ramune run app.ts
```

`ramune app.ts` と書いても同じです。ファイル名が `.js`、`.mjs`、`.ts`、`.tsx` で終わっていれば、`run` は省けます。`.cjs`、`.mts`、`.cts` のファイルは `ramune run app.cjs` のように書きます。

`.tsx` ファイルの JSX は、Ramune のターミナル UI のコンポーネント向けにコンパイルされます。「[ターミナル UI](../apps/tui.md)」を参照してください。

Ramune は、TypeScript のエントリ（`.ts`、`.tsx`、`.mts`、`.cts`）の型をすべて取り除きます。Node.js と同じく、`.cts` のファイルは CommonJS、`.mts` のファイルは ES モジュールとして扱います。

### スクリプトに引数を渡す {#pass-arguments-to-your-script}

ファイル名より後ろに書いたものは、すべて `process.argv` に入ってスクリプトに渡ります。

```ts title="args.ts"
console.log(process.argv.slice(2));
```

```console
$ ramune run args.ts --name Ada -v
[ '--name', 'Ada', '-v' ]
```

!!! tip "オプションはファイル名の前に書く"
    `ramune run` が自分のオプションとして読むのは、ファイル名の手前までです。`ramune run --watch app.ts` はファイルを監視しますが、`ramune run app.ts --watch` は `--watch` をスクリプトに渡します。

### プログラムを標準入力から読む {#read-the-program-from-standard-input}

ファイル名に `-` を指定します。

```console
$ echo 'console.log("2 + 2 =", 2 + 2);' | ramune run -
2 + 2 = 4
```

### 終了コード {#exit-codes}

プログラムは、Node.js のプログラムと同じように終了します。`process.on("exit")` のハンドラが実行され、`process.exitCode` の値が終了ステータスになります。どこでも捕捉されない例外があれば、そのスタックを表示して、ステータス 1 で終了します。

どこでも処理されなかった Promise の拒否も、同じようにプログラムを終わらせます。ただし、`process.on("unhandledRejection")` か `process.on("uncaughtException")` のリスナーがあれば、そちらが受け取ります。Node.js と同じく、こうした拒否は、それを残したコールバックとそのマイクロタスクが終わった直後、次のコールバックより前に処理されます。すでに時間になったタイマーよりも前です。そのため、後から `.catch()` を付けても間に合いません。

```js title="exit.js"
process.on("exit", (code) => console.log("exiting with", code));
process.exitCode = 3;
```

```console
$ ramune run exit.js
exiting with 3
$ echo $?
3
```

## ES モジュールと CommonJS を使う {#use-es-modules-and-commonjs}

2 つのモジュールシステムは、設定なしで、混ぜて使えます。

```js title="math.cjs"
exports.add = (a, b) => a + b;
```

```js title="main.mjs"
import { add } from "./math.cjs";
import config from "./config.json" with { type: "json" };
import { greet } from "./greet.ts";

console.log(add(2, 3), config.name, greet("ESM"));
```

```js title="legacy.js"
const { add } = require("./math.cjs");
const { greet } = require("./greet.ts");

console.log(add(1, 1), greet("CommonJS"));
```

```console
$ ramune run main.mjs
5 demo Hello, ESM!
$ ramune run legacy.js
2 Hello, CommonJS!
```

（`greet.ts` は「[クイックスタート](../quickstart.md)」のもので、`config.json` の中身は `{ "name": "demo" }` です。）

モジュールの種類は、次のように決まります。

- **ES モジュール**：`.mjs` のファイル、`"type": "module"` と書いた `package.json` の下にあるファイル、`import`、`export`、`import.meta` のどれかを使うファイル。
- **CommonJS**：`.cjs` のファイルと、それ以外のすべてのファイル。

ES モジュールは、CommonJS モジュールの名前付きエクスポートを import できます（エクスポートの名前は、Node.js と同じ方法で見つけます）。`require()` は TypeScript のファイルも読み込めます。モジュールの解決は Node.js v26.14.0 に従い、`package.json` の `exports` と `imports` のフィールドにも対応しています。「[Node.js 互換性](../reference/node.md)」を参照してください。

### トップレベルの `await` を使う {#use-top-level-await}

```ts title="tla.ts"
const res = await fetch("data:text/plain,hello");
console.log(await res.text());
```

```console
$ ramune run tla.ts
hello
```

## `package.json` のエントリを実行する {#run-the-packagejson-entry}

ファイル名を指定しないと、`ramune run` はプロジェクトのエントリポイントを実行します。

```json title="package.json"
{
  "name": "demo",
  "type": "module",
  "main": "src/index.ts"
}
```

```console
$ ramune run
entry: src/index.ts
```

次のうち、最初に見つかったものを実行します。

1. `package.json` の `main`。
2. `scripts.start` の最後の語（`"start": "ramune run server.ts"` なら `server.ts` を実行します）。
3. カレントディレクトリの `index.ts`、`index.js`、`main.ts`、`main.js`（`package.json` がなくても探します）。

このとき、`dependencies` にあるパッケージも、[`-p`](#add-npm-packages-with--p) と同じように読み込みます。

## `package.json` のスクリプトを実行する {#run-packagejson-scripts}

渡した名前がファイルでなく、`/` も含まないとき、`ramune run` はその名前を `scripts` から探します。

```json title="package.json"
{
  "scripts": {
    "dev": "ramune run --watch src/index.ts",
    "hello": "echo hello from a script"
  }
}
```

```console
$ ramune run hello
hello from a script
$ ramune run hello --and more
hello from a script --and more
```

スクリプトは `sh -c` で実行され、入出力はターミナルにつながります。名前の後ろに書いた語は、スクリプトの末尾に付け加えられます。`PATH` に `sh` が必要です。

## `-p` で npm パッケージを追加する {#add-npm-packages-with--p}

`-p` を使うと、`package.json` も `node_modules` もなしに、その 1 回の実行のためだけに npm パッケージを読み込めます。

```ts title="app.ts"
import { kebabCase } from "lodash";

console.log(lodash.chunk([1, 2, 3, 4, 5, 6], 2));
console.log(kebabCase("Hello World"));
```

```console
$ ramune run -p lodash@4 app.ts
[ [ 1, 2 ], [ 3, 4 ], [ 5, 6 ] ]
hello-world
```

- 複数のパッケージを使うときは、`-p` を繰り返します（`ramune run -p lodash -p dayjs app.ts`）。バージョンや範囲は `@` の後ろに書きます。
- Ramune は各パッケージを npm レジストリから取得し（npm は要りません）、esbuild でバンドルして、そのバンドルを `~/.cache/ramune/jsbundles` にキャッシュします（`$XDG_CACHE_HOME` が設定されていれば `$XDG_CACHE_HOME/ramune/jsbundles`）。2 回目からは、キャッシュを使って起動します。
- 各パッケージは、パッケージ名から作った名前のグローバル変数になります。名前の `-` と `/` は `_` に変わり、先頭の `@` は落ちます（`@scope/my-pkg` なら `scope_my_pkg`）。`require()` や `import` でも、パッケージ名で読み込めます。

プロジェクトでは、代わりに `package.json` と `node_modules` にパッケージを加えます。「[パッケージとバンドル](packages.md)」を参照してください。

## `.env` から環境変数を読み込む {#load-environment-variables-from-env}

`ramune run` と `ramune serve` は、コードが動き始める前に、カレントディレクトリの `.env` と `.env.local` を読み込みます。

```text title=".env"
# 共通の設定
GREETING=hello
PORT="8080"
```

```ts title="env.ts"
console.log(process.env.GREETING, process.env.PORT);
```

```console
$ ramune run env.ts
hello 8080
$ GREETING=shell ramune run env.ts
shell 8080
```

- すでに設定されている変数が優先されます。シェルの環境変数は両方のファイルより優先され、`.env.local` は `.env` より優先されます（Bun と同じく、Ramune は `.env.local` を先に読むため）。
- `--env-file <file>` を指定すると、2 つのファイルの代わりにそのファイルを読み込みます（`ramune run --env-file .env.production app.ts`）。読めないファイルを指定すると警告が表示されますが、プログラムはそのまま動きます。
- 各行は `NAME=value` の形です。`#` で始まる行はコメントです。値を囲む対の引用符は、1 組だけ取り除かれます。

## `--watch` で変更のたびに再起動する {#restart-on-changes-with---watch}

```console
$ ramune run --watch hello.ts
version 1
Completed running 'run hello.ts'. Waiting for file changes before restarting...
Restarting 'run hello.ts'
version 2
Completed running 'run hello.ts'. Waiting for file changes before restarting...
```

短縮形は `-w` です。Node の `--watch` と同じく、プログラムは子プロセスで動きます。エントリのディレクトリとその下のディレクトリ（`node_modules` と、名前が `.` で始まるディレクトリを除きます）で `.js`、`.ts`、`.tsx`、`.mjs`、`.json` のファイルが変わると、Ramune はプログラムを起動し直します。サーバーのようにまだ動いているプログラムは、先に止めます。端末では、起動し直すたびに画面を消去します。止めるには ++ctrl+c++ を押します。Windows では、監視しているプロセスがどのように終わっても、プログラムも一緒に終わります。

## `--check` で実行の前に型検査する {#type-check-before-running-with---check}

```bash
ramune run --check app.ts
```

`--check` は、組み込みの TypeScript 7.0 コンパイラで `.ts` か `.tsx` のエントリを型検査し、エラーがなかったときだけ実行します。`ramune-toolchain` が必要です（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）。

## `--workers` で HTTP の処理を複数のコアに分ける {#serve-http-on-several-cores-with---workers}

`--workers N` は N 個のランタイムを並列に動かし、`Ramune.serve()` のサーバーに届いたリクエストをそれらに振り分けます。

```ts title="server.ts"
Ramune.serve({
  port: 3000,
  fetch(request: Request) {
    return new Response(`hello from ${new URL(request.url).pathname}\n`);
  },
});
```

```console
$ ramune run --workers 4 server.ts
Ramune multi-worker server (4 workers) on 0.0.0.0:3000
```

各ランタイムが、スクリプト全体を実行します。そのため、カウンターやキャッシュのようにプロセス全体で 1 つにしたい状態は、スクリプトの中に持たないか、共有のストアに置いてください。`Bun.serve()` も同じように動きます。

ハンドラは `async` でもかまいません。本文はテキストでもバイナリでも届きます。どちらも 1 つのランタイムで動かすときと同じです。サーバーは、`hostname` を指定すればそのアドレスで、指定しなければすべてのインターフェースで待ち受けます。

## `--location` で `location` を設定する {#set-a-location-with---location}

`--location` を付けると、プログラムに `globalThis.location` ができます。`fetch()` と `Request` の相対 URL はこの URL を基準に解決され、`blob:` URL のオリジンはこの URL のオリジンになります。

```ts title="loc.ts"
console.log(location.href, location.origin);
console.log(new Request("api/items").url);
```

```console
$ ramune run --location https://example.com/app/ loc.ts
https://example.com/app/ https://example.com
https://example.com/app/api/items
```

`--location` がなければ、Node.js と同じく `globalThis.location` は `undefined` です。`ramune repl` も `--location` を受け付けます。

## 式を評価する {#evaluate-an-expression}

```console
$ ramune eval "1 + 2"
3
$ ramune eval "require('crypto').randomUUID()"
98b2fa54-74f6-4df3-98f1-f5c2979b5f5c
$ ramune eval "const x: number = 42; x"
42
$ ramune eval "fetch('data:,hi').then((r) => r.text())"
hi
```

`ramune eval` は TypeScript も受け付けます。1 つ以上の文を実行し、最後の文の値を文字列にして表示します。値が Promise なら、結果を待ってその値を表示します。`undefined` と `null` のときは何も表示しません。

- オブジェクトは `[object Object]` と表示されるので、`JSON.stringify` で包みます（`ramune eval "JSON.stringify({ a: 1 })"`）。
- `await` は使えません。代わりに、`fetch` の例のように Promise で終えます。
- `require()` と Node.js のモジュールが使えます。解決はカレントディレクトリを基準にします。

## REPL を使う {#use-the-repl}

```bash
ramune repl
```

`ramune>` のプロンプトに JavaScript か TypeScript を入力すると、その結果が表示されます。主な操作は次のとおりです。

- ++up++ と ++down++ で履歴をたどります。履歴は `~/.ramune_history` に保存されます。
- ++tab++ でグローバルな名前を補完します。
- `.help` でヘルプを表示し、`.clear` で新しいランタイムからやり直し、`.exit` か ++ctrl+d++ で終了します。

REPL は `./package.json` の `dependencies` にあるパッケージを読み込みます。そのため、`ramune add lodash` の後なら、すぐに `lodash.chunk([1, 2, 3, 4, 5, 6], 2)` を呼べます。代わりにほかのパッケージを読み込むには、`-p <package>` を渡します。

## 信頼できないコードを動かす {#run-code-you-dont-trust}

`ramune run --sandbox` は、許可しない限り、ファイル、ネットワーク、環境変数、プロセスへのアクセスを拒否します。`ramune run --docker` は、スクリプトをコンテナの中で動かします。「[信頼できないコードを隔離する](sandbox.md)」を参照してください。

## 次のステップ {#next-steps}

- [テストする](test.md)：`ramune test` でテストを実行する。
- [パッケージとバンドル](packages.md)：`package.json`、`node_modules`、`ramune build`。
- [Workers 形式のハンドラを動かす](serve.md)：KV、SQL、シークレットを使う HTTP ハンドラ。
- [Node.js 互換性](../reference/node.md)：どの Node.js のモジュールと API が使えるか。

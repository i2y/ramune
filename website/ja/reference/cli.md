# CLI コマンド

`ramune` コマンドは、JavaScript と TypeScript の実行、Workers 形式のモジュールの提供、コードの検査と整形、バイナリのビルド、npm の依存パッケージの管理を行います。このページには、現在のソースが定義するすべてのコマンドとフラグを載せています。

## コマンドラインの解析規則 {#how-command-line-parsing-works}

Ramune のコマンドは、Go の `flag` パッケージで引数を解析します。

- `-flag` と `--flag` は同じ意味です。
- 真偽値でないフラグは、`--flag=value` とも `--flag value` とも書けます。
- 真偽値のフラグは `--flag` か `--flag=true` と書きます。`--flag true` とは書けません。
- フラグは、ファイル名、パッケージ、パターンの前にも後ろにも書けます。例外は `ramune run` と `ramune <file>` で、フラグとして読むのはファイル名の手前までです。残りはスクリプトに渡ります。`--` より後ろは、フラグとして扱いません。

`check`、`fmt`、`lint`、`compile`、`transpile`、`typegen` は、`ramune` から付属の `ramune-toolchain` バイナリに引き渡されます。このバイナリは `ramune` と同じディレクトリか、`PATH` の通った場所に置いてください。見つからないと、これらのコマンドは起動できません。

## コードを実行する {#run-code}

### ramune run {#ramune-run}

```text
ramune run [options] [file] [script arguments...]
ramune [file]
```

JavaScript か TypeScript のファイルを実行します。ファイルを直接渡す短縮形が認識する拡張子は、`.js`、`.mjs`、`.ts`、`.tsx` です。ファイルに `-` を指定すると、プログラムを標準入力から読み込みます。

ファイルを指定しないと、`run` は `package.json` を探し、`main` フィールド、`scripts.start`、`index.ts`、`index.js`、`main.ts`、`main.js` の順に、実行するものを決めます。そのパッケージが依存するパッケージも使えるようにします。最初の引数が既存のファイルでなく、パスの区切り文字も含まないときは、代わりに `package.json` の `scripts` からその名前を探します（「[package.json のスクリプト](#packagejson-scripts)」を参照）。

TypeScript は実行の前にトランスパイルされます。ES モジュールはバンドルせずに、Node.js と同じくモジュールローダーで読み込みます。ランタイムには、Node.js 互換、`fetch`、Docker モジュール、`Ramune.tui` が組み込まれます。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-p` | package spec | none | 読み込む npm パッケージ。繰り返し指定できる |
| `-w` | boolean | `false` | ファイルの変更を監視し、変更があれば再起動する |
| `--watch` | boolean | `false` | `-w` と同じ |
| `--check` | boolean | `false` | 実行の前に、tsgo で TypeScript を型検査する |
| `--workers` | integer | `0` | `Ramune.serve()` の並列ワーカー数。0 より大きければ、ランタイムのプールを使う |
| `--sandbox` | boolean | `false` | 既定ですべての権限を拒否する |
| `--docker` | boolean | `false` | スクリプトを Docker コンテナのサンドボックスで実行する。スクリプトのファイルが必要 |
| `--docker-image` | string | `ubuntu:24.04` | サンドボックスに使う Docker イメージ |
| `--docker-network` | string | empty | サンドボックスに使う Docker ネットワーク |
| `--docker-memory` | integer | `0` | サンドボックスのメモリ上限（MB） |
| `--docker-no-network` | boolean | `false` | サンドボックスのネットワークを無効にする |
| `--allow-read` | string | empty | `--sandbox` のとき、ファイルの読み込みを許可する。すべてのパスなら `true`、一部ならパスをカンマ区切りで並べる |
| `--allow-write` | string | empty | `--sandbox` のとき、ファイルの書き込みを許可する。すべてのパスなら `true`、一部ならパスをカンマ区切りで並べる |
| `--allow-net` | string | empty | `--sandbox` のとき、ネットワークへのアクセスを許可する。すべてのホストなら `true`、一部ならホストをカンマ区切りで並べる |
| `--allow-env` | string | empty | `--sandbox` のとき、環境変数へのアクセスを許可する。すべての変数なら `true`、一部なら変数名をカンマ区切りで並べる |
| `--allow-run` | string | empty | `--sandbox` のとき、サブプロセスの実行を許可する。すべてのコマンドなら `true`、一部ならコマンドをカンマ区切りで並べる |
| `--env-file` | string | empty | 既定の `.env` と `.env.local` の代わりに、このファイルから環境変数を読み込む |
| `--location` | URL string | empty | `globalThis.location` の URL（`http` か `https` の絶対 URL）を設定する。`fetch()` の相対 URL はこの URL を基準に解決され、`blob:` URL にはこのオリジンが使われる |

!!! warning "権限のフラグには `--sandbox` が必要"
    `--allow-*` フラグが変えるのは、`--sandbox` が作る権限の設定だけです。値の `true` は、その権限を制限なしに与えます。カンマ区切りの値は、並べたパス、ホスト、変数、コマンドだけにアクセスを限ります。どれも文字列のフラグなので、値は `--allow-read=true` や `--allow-read=/tmp,/var/data` のように書きます。

```bash
ramune run --check -p lodash app.ts
ramune run --sandbox --allow-read=/tmp --workers 4 server.ts
echo 'console.log("stdin")' | ramune run -
```

### ramune serve {#ramune-serve}

```text
ramune serve [options] <entry.ts>
```

Workers 形式の ES モジュールを HTTP サーバーとして動かします。エントリは、`fetch` ハンドラを持つオブジェクトを default export しなければなりません（例：`export default { fetch }`）。このコマンドは独立した JavaScript の VM を 1 つ以上起動し、HTTP リクエストをラウンドロビンで振り分けます。

`--no-config` を付けない限り、`serve` は `ramune.toml` から依存パッケージ、権限、名前付きの KV 名前空間を読み込みます。`-p` と TOML ファイルの依存パッケージは、重複を除いてまとめられます。既定では、`env.DB` と `env.KV` の保存先は `.ramune/data.db` の SQLite で、`env.SECRETS` には `RAMUNE_SECRET_` で始まるプロセスの環境変数が入ります。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-p` | package spec | none | 読み込む npm パッケージ。繰り返し指定でき、`ramune.toml` の指定とまとめられる |
| `--port` | integer | `3000` | 待ち受けるポート |
| `--workers` | integer | `1` | 並列に動かす JavaScript の VM の数。リクエストはラウンドロビンで振り分ける。1 未満は 1 になる |
| `--sqlite` | path | empty | `env.DB` と `env.KV` に使う SQLite データベース。空なら、SQLite が有効なときは `.ramune/data.db` |
| `--no-sqlite` | boolean | `false` | `env.DB` と `env.KV` を完全に無効にする |
| `--config` | path | `ramune.toml` | TOML の設定ファイルのパス |
| `--no-config` | boolean | `false` | `ramune.toml` を読み込まない |
| `--secrets-prefix` | string | empty | `env.SECRETS` に入れる変数の接頭辞。空なら `RAMUNE_SECRET_` |
| `--wait-until-timeout` | duration | `30s` | `ctx.waitUntil` に渡した Promise を待つ時間の上限。`0` なら無期限に待つ |
| `--error-stacks` | boolean | `false` | fetch ハンドラの例外に、エラーとスタックを本文に載せた 500 で応答する。開発用。付けなければ本文は `Internal Server Error` で、スタックは標準エラーに出る |
| `--env-file` | string | empty | `.env` と `.env.local` の代わりに、このファイルから環境変数を読み込む |
| `--sandbox` | boolean | `false` | 既定ですべての権限を拒否する |
| `--allow-read` | string | empty | サンドボックスか TOML で権限を設定したとき、ファイルの読み込みを許可する。すべてのパスなら `true`、一部ならカンマ区切りで並べる |
| `--allow-write` | string | empty | サンドボックスか TOML で権限を設定したとき、ファイルの書き込みを許可する。すべてのパスなら `true`、一部ならカンマ区切りで並べる |
| `--allow-net` | string | empty | サンドボックスか TOML で権限を設定したとき、ネットワークへのアクセスを許可する。すべてのホストなら `true`、一部ならカンマ区切りで並べる |
| `--allow-env` | string | empty | サンドボックスか TOML で権限を設定したとき、環境変数へのアクセスを許可する。すべての変数なら `true`、一部ならカンマ区切りで並べる |
| `--allow-run` | string | empty | サンドボックスか TOML で権限を設定したとき、サブプロセスの実行を許可する。すべてのコマンドなら `true`、一部ならカンマ区切りで並べる |

```bash
ramune serve --port 8080 worker.ts
ramune serve --workers 4 --sqlite :memory: worker.ts
```

### ramune eval {#ramune-eval}

```text
ramune eval <expression>
```

JavaScript か TypeScript のコードを評価し、結果が `undefined` でも `null` でもなければ表示します。引数は空白でつながれ、TypeScript の型の構文は取り除かれます。`import()` はカレントディレクトリを基準に解決され、式は非同期に評価されます。

```bash
ramune eval "1 + 2"
ramune eval "const x: number = 42; x"
```

### ramune repl {#ramune-repl}

```text
ramune repl [options]
```

JavaScript と TypeScript の対話型の REPL を起動します。履歴、タブ補完、色付け、複数行の入力、パッケージの読み込みに対応しています。`-p` フラグがなければ、カレントディレクトリの `package.json` にある依存パッケージを自動で読み込みます。

REPL の中では、`.help` でコマンドの一覧を表示し、`.clear` でランタイムのコンテキストをリセットし、`.exit` か Ctrl+D で終了します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-p` | package spec | none | 読み込む npm パッケージ。繰り返し指定できる |
| `--location` | URL string | empty | `globalThis.location` の URL（`http` か `https` の絶対 URL）を設定する。`fetch()` の相対 URL はこの URL を基準に解決され、`blob:` URL にはこのオリジンが使われる |

```bash
ramune repl
ramune repl -p lodash --location https://example.com/app/
```

## 開発する {#develop}

### ramune test {#ramune-test}

```text
ramune test [options] [pattern]
```

`pattern`（既定は `.`）以下のテストファイルを探して実行します。`node_modules` は飛ばします。対象は、名前が `.test`、`_test`、`.spec`、`_spec` のどれかと、それに続く `.js`、`.ts`、`.tsx` で終わるファイルです。ランナーは `describe`、`test`、`it`、`expect`、ライフサイクルのフック、`jest.fn()`、`jest.spyOn()` を用意し、非同期のテストの完了を待ち、成功、失敗、スキップ、todo のテストを報告します。「[テストする](../cli/test.md)」を参照してください。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-p` | package spec | none | 各テストのランタイムに読み込む npm パッケージ。繰り返し指定できる |
| `--timeout` | ミリ秒 | `5000` | 各テストとフックの制限時間の既定値。`0` なら制限なし |

```ts title="math.test.ts"
describe("math", () => {
  test("addition", () => {
    expect(1 + 2).toBe(3);
  });
});
```

```bash
ramune test
ramune test -p dayjs ./src
```

### ramune bench {#ramune-bench}

```text
ramune bench [options] [pattern]
```

`pattern`（既定は `.`）以下のベンチマークのファイルを探して実行します。`node_modules` は飛ばします。対象は、名前が `.bench.js` か `.bench.ts` で終わるファイルです。グローバル関数 `bench(name, fn, options)` は、ウォームアップの後に計測し、1 秒あたりの操作数、1 操作あたりのナノ秒、繰り返し回数、経過時間（ミリ秒）を報告します。既定のオプションでは、ウォームアップが 100 回、計測が 1000 回です。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-p` | package spec | none | 各ベンチマークのランタイムに読み込む npm パッケージ。繰り返し指定できる |

```js title="json.bench.js"
bench("JSON round trip", () => {
  JSON.stringify({ value: 1 });
}, { iterations: 1000, warmup: 100 });
```

```bash
ramune bench
ramune bench ./bench
```

### ramune check {#ramune-check}

```text
ramune check [file-or-directory...]
```

同梱の tsgo コンパイラで、TypeScript のファイルを型検査します。引数がなければ `.` を検査します。ディレクトリは `node_modules` を飛ばしながら再帰的にたどり、`.ts` と `.tsx` のファイルだけを集めます。検査は strict モードで行い、Ramune の TUI 用の JSX ファクトリの設定を使います。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

このコマンドにフラグはありません。

```bash
ramune check app.ts
ramune check src/
```

### ramune fmt {#ramune-fmt}

```text
ramune fmt [options] [file-or-directory...]
```

typescript-go のフォーマッタで、JavaScript と TypeScript のファイルを整形します。引数がなければ `.` を整形します。ディレクトリは `node_modules` を飛ばしながら再帰的にたどります。集める拡張子は `.js`、`.jsx`、`.ts`、`.tsx`、`.mjs`、`.mts`、`.cjs`、`.cts` です。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `--check` | boolean | `false` | ファイルを書き換えずに、整形されているかを確かめる。整形されていないファイルを一覧にし、1 つでもあればコマンドは失敗する |

```bash
ramune fmt .
ramune fmt --check src/
```

### ramune lint {#ramune-lint}

```text
ramune lint [options] [file-or-directory-or-glob...]
```

rslint で JavaScript と TypeScript をリントします。入力がなければ、カレントディレクトリが対象です。rslint の flat config（`rslint.config.ts`、`.js`、`.mjs`、`.mts`）を読み込み、Ramune のランタイムで評価します。設定ファイルがなければ、JavaScript と TypeScript の推奨プリセットが適用されます。実行が失敗するのは、エラーがあるときだけです。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `--fix` | boolean | `false` | リントの問題を自動で修正する |
| `--init` | boolean | `false` | `rslint.config.ts` を作るか、`rslint.json` をそれに移行して、終了する |

```bash
ramune lint .
ramune lint --fix src/
```

## ビルドして配布する {#build-and-ship}

### ramune build {#ramune-build}

```text
ramune build [options] <file...>
```

esbuild で、エントリファイルをバンドルまたは変換します。`--outdir` も `--outfile` も指定しなければ、`dist` に出力します。両方を指定すると、`--outdir` が優先されます。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `--outdir` | path | empty | 出力先のディレクトリ。空で `--outfile` も空なら `dist` |
| `--outfile` | path | empty | エントリが 1 つのときの出力ファイル |
| `--format` | string | empty | 出力形式。`esm`、`cjs`、`iife` のいずれか。空なら esbuild の既定のまま |
| `--platform` | string | `browser` | 対象のプラットフォーム。`browser` か `node` |
| `--minify` | boolean | `false` | 構文、空白、識別子を minify する |
| `--bundle` | boolean | `false` | 依存パッケージをバンドルする |
| `--sourcemap` | boolean | `false` | ソースマップを別ファイルに生成し、出力からリンクする |

```bash
ramune build --outdir=dist --bundle --minify app.ts
ramune build --format=esm --platform=node --outfile=dist/server.js server.ts
```

### ramune compile {#ramune-compile}

```text
ramune compile [options] <file>
```

JavaScript か TypeScript のプログラムを、単体で動く Go のバイナリにコンパイルします。ソースはバンドルされて `go:embed` で埋め込まれ、バイナリが起動すると Ramune が実行します。ネイティブコードへの抽出と、TypeScript から Go に変換した拡張モジュールは、使うかどうかを選べます。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-o` | path | empty | 出力するバイナリの名前。空なら、エントリファイルのベース名から拡張子を除いたもの。`wasm-wasi` では、その名前に `.wasm` を付けたもの |
| `--minify` | boolean | `false` | バンドルした JavaScript を minify する |
| `--http` | boolean | `false` | 互換性のために受け付けるだけのフラグ。生成したバイナリのイベントループは、もともと `Ramune.serve` などのサーバーが動いている間は回り続ける |
| `--hybrid` | boolean | `false` | 型が確定した TypeScript の関数を、ネイティブの Go に抽出する。抽出しなかったコードは JavaScript のランタイムで動く |
| `--hybrid-report` | boolean | `false` | ハイブリッドのピッカー（Go に移せる関数を選ぶ部分）の抽出レポートを stderr に出力する。`--hybrid` も有効になる |
| `--native` | TypeScript file | none | TypeScript のファイルを、ネイティブ拡張としてトランスパイルする。繰り返し指定できる。結果は `require("native:<name>")` で使える |
| `--tags` | comma-separated strings | empty | 埋め込むランタイムの Go のビルドタグ。たとえば JavaScriptCore なら `jsc`。既定で `nowebview` が加わり、`webview` を含めると `nowebview` は外れる |
| `--hybrid-backend` | string | empty | ハイブリッドで出力する Go のバックエンド。`go` か `tinygo`。空なら `go` |
| `--target` | string | empty | ビルドの対象。空なら、JavaScript のランタイムを含むネイティブのバイナリ。`wasm-wasi` は、ピッカーが抽出した Go から単体の TinyGo の WASI モジュールを作る。`--hybrid` と TinyGo のハイブリッドバックエンドも有効になり、`PATH` に `tinygo` が必要 |

```bash
ramune compile -o myserver --minify server.ts
ramune compile --hybrid --hybrid-report -o myapp app.ts
ramune compile --target wasm-wasi -o app.wasm app.ts
```

詳しくは、「[1 つのバイナリにコンパイルする](../cli/compile.md)」「[ハイブリッド AOT](../aot/hybrid.md)」「[ネイティブ拡張モジュール](../aot/native-modules.md)」「[TinyGo で単体の WASM を作る](../aot/wasm.md)」を参照してください。

### ramune transpile {#ramune-transpile}

```text
ramune transpile [options] <files...>
```

TypeScript のソースファイルを Go にトランスパイルします。ファイルが 1 つなら 1 つのファイルを、複数なら Go のプロジェクトを出力します。カレントディレクトリに `node_modules` があれば、プロジェクトを出力するときに npm パッケージも扱います。`--compile` を付けると、続けて `go mod tidy` と `go build` を実行します。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-o` | path | empty | 出力先のディレクトリ。`--compile` のときはバイナリの名前。空なら、`--compile` なしでは `.`、ありではモジュール名 |
| `--module` | string | empty | Go のモジュール名。空なら、最初のエントリファイルのベース名から拡張子を除いたもの |
| `--compile` | boolean | `false` | トランスパイルの後、生成した Go のプロジェクトをバイナリにコンパイルする |

```bash
ramune transpile -o out/ main.ts
ramune transpile --compile -o myapp main.ts utils.ts
```

### ramune typegen {#ramune-typegen}

```text
ramune typegen [options] <go-package...>
```

トランスパイルする TypeScript が `go:` の import で使う Go のパッケージについて、TypeScript の型宣言を生成します。`ramune` はこのコマンドを `ramune-toolchain` に引き渡します。

| フラグ | 引数 | 既定値 | 意味 |
|--------|------|--------|------|
| `-o` | path | `go.d.ts` | 出力する `.d.ts` ファイル |

```bash
ramune typegen -o go.d.ts go:fmt go:strings
```

### ramune setup-jit {#ramune-setup-jit}

```text
ramune setup-jit
```

macOS で、インストール済みの `ramune` バイナリに JavaScriptCore の JIT 用のエンタイトルメントを付けて署名します。必要なのは、`-tags jsc` でビルドしたバイナリだけです。Linux では JIT が最初から有効で、Ekuma には JIT がないので、どちらの場合もこのコマンドは設定が要らないと表示します。

```bash
ramune setup-jit
```

インストールの流れは、インストールのガイドを参照してください。

## パッケージを管理する {#packages}

### ramune init {#ramune-init}

```text
ramune init
```

カレントディレクトリに `package.json` を作ります。生成するパッケージは、名前がディレクトリ名（`npm init` と同じく、小文字にして空白をハイフンに変えたもの）、バージョンが `1.0.0`、`main` が `index.ts`、`type` が `module` で、`dependencies` は空のオブジェクトです。`package.json` がすでにあると、コマンドは失敗します。

```bash
ramune init
```

### ramune add {#ramune-add}

```text
ramune add [-D|-O|-P] [-E] <package> [package...]
```

`npm install <package>` と同じように、npm パッケージを `package.json` に加えてインストールします。パッケージには、`lodash@4`、`react@next`、`string-width-cjs@npm:string-width@4` のように、バージョン、範囲、タグ、エイリアスを指定できます。Ramune は npm が選ぶのと同じバージョンを選び、`^version` を保存します。指定した範囲に `^version` が収まらないときは、指定した範囲をそのまま保存します。`package.json` がなければ作ります。

| フラグ | 意味 |
|--------|------|
| `-D`、`-d`、`--dev`、`--save-dev` | `devDependencies` に保存する |
| `-O`、`--optional`、`--save-optional` | `optionalDependencies` に保存する |
| `-P`、`--save-prod` | `dependencies` に保存する |
| `-E`、`--exact`、`--save-exact` | `^` を付けずにバージョンを保存する |

保存先のフラグがなければ、すでに `devDependencies` か `optionalDependencies` にあるパッケージはそこに残り、それ以外は `dependencies` に入ります。

```bash
ramune add lodash dayjs
ramune add -D typescript
```

### ramune remove {#ramune-remove}

```text
ramune remove <package> [package...]
```

パッケージを `package.json` のすべての依存オブジェクトから外し、インストールし直します。これで、そのパッケージと、それだけが必要としていたパッケージが `node_modules` から消え、`ramune.lock` も更新されます。

このコマンドにフラグはありません。

```bash
ramune remove lodash
```

### ramune install {#ramune-install}

```text
ramune install [-D|-O|-P] [-E] [package...]
```

`package.json` の依存パッケージを、npm と同じ配置で `node_modules` にインストールします。`package.json` の `overrides` も npm と同じように適用します。`ramune.lock` に記録したバージョンは、`package.json` を満たすかぎりそのまま使い、残りを npm の設定（`.npmrc` と `npm_config_*` 環境変数。認証情報、証明書、プロキシも含みます）が指定するレジストリで解決します。ツリーにないパッケージは削除し、`ramune.lock` を npm の `package-lock.json` の `packages` と同じ形で書き出します。パッケージのスクリプトは実行しません。パッケージを指定すると `ramune add` と同じです。`ramune i` も同じコマンドです。

```bash
ramune install
```

### ramune x {#ramune-x}

```text
ramune x <command|package[@version]> [args...]
```

`npx` と同じように、パッケージの実行ファイルを動かします。バージョンのない名前なら、まず `./package.json` の bin か、カレントディレクトリとその上にある `node_modules/.bin` のコマンドを探します。次に、指定したバージョンを満たすインストール済みのパッケージを探します。どちらもなければ、パッケージを `~/.cache/ramune/x`（`$XDG_CACHE_HOME/ramune/x`）にインストールします。バージョンや範囲を指定したときは最初にインストールしたものを使い続け、名前だけやタグのときは実行のたびにレジストリでバージョンを確かめます。実行ファイルは、パッケージの bin が 1 つならそれ、複数あればパッケージと同じ名前のものです。JavaScript なら `ramune run` と同じように `process.argv` を設定して Ramune で実行し、それ以外のファイルはプロセスとして実行します。インストールスクリプトは実行しません。

このコマンドにフラグはありません。

```bash
ramune x cowsay hello
ramune x tsc --noEmit
```

## そのほかのコマンド {#other-commands}

### ramune skills {#ramune-skills}

```text
ramune skills install
```

AI エージェント向けに、Ramune の Agent Skill をインストールします。同梱の `SKILL.md` を、`~/.agents/skills/ramune/SKILL.md` と `.claude/skills/ramune/SKILL.md` の両方に書き込みます。

```bash
ramune skills install
```

### ramune version {#ramune-version}

```text
ramune version
ramune --version
ramune -v
```

Ramune のロゴ、バージョン、使っているエンジン（`Ekuma` か `JavaScriptCore`）を表示します。

```bash
ramune version
```

### ramune help {#ramune-help}

```text
ramune help
ramune --help
ramune -h
```

コマンド全体の概要と、よく使う run のオプションを表示します。

```bash
ramune help
```

## 環境変数と `.env` ファイル {#environment-variables-and-env-files}

`ramune run` と `ramune serve` は、既定で `.env` を、次に `.env.local` を読み込みます。`--env-file` を使うと、この 2 つの代わりに、指定した 1 つのファイルを読み込みます。各行は `KEY=value` の形です。空行と `#` で始まる行は無視され、値を囲む対のシングルクォートかダブルクォートは取り除かれます。すでにある変数は上書きされません。プロセスの環境変数が優先され、`.env` が先に読み込まれるので、`.env` の変数は `.env.local` の同じ名前の変数より優先されます。

CLI と付属のツールチェーンは、次の名前や接頭辞の環境変数も読みます。

| 名前 | 読むもの | 意味 |
|------|----------|------|
| `HOME` | `ramune repl` | REPL の履歴ファイルを `$HOME/.ramune_history` に置く |
| `GOPATH` | `ramune setup-jit` | `PATH` に `ramune` がないときに、インストールしたバイナリを探す場所。空なら、ユーザーの `go/bin/ramune` を探す |
| `RAMUNE_EXECUTABLE` | `ramune-toolchain lint` | JavaScript か TypeScript で書いた rslint の設定を評価する `ramune` バイナリのパス。`ramune` がツールチェーンにコマンドを引き渡すとき、自動で設定する |
| `RAMUNE_SECRET_*` | `ramune serve` | この接頭辞を持つ変数が `env.SECRETS` に入る。別の接頭辞にするには `--secrets-prefix` を使う |
| `NODE_PATH` | Node 互換のモジュール解決 | `require` と `require.resolve` で、Node の CommonJS の解決規則が探す場所の 1 つ |
| `FORCE_COLOR` | `console`、`ramune test` | 出力先がターミナルでなくても色を付ける。空、`1`、`true` なら 16 色、`2` なら 256 色、`3` なら 1600 万色。それ以外の値なら色を付けない |
| `NO_COLOR`、`NODE_DISABLE_COLORS` | `console`、`ramune test` | 空でない値なら色を付けない。ただし `FORCE_COLOR` があれば、そちらに従う |
| `TERM` | `console`、`ramune test` | `dumb` なら色を付けない。それ以外の値は、`COLORTERM`、`TERM_PROGRAM`、`TMUX`、CI サービスの変数とあわせて、Node.js と同じくターミナルの色数を決める。色を付けるのは、2 色より多く使えるターミナルに出力するときだけ |

## package.json のスクリプト {#packagejson-scripts}

`ramune run` は、`package.json` を 2 通りに使います。

1. ファイルを指定しないと、パッケージのエントリポイントを選びます。`main`、`scripts.start`、`index.ts`、`index.js`、`main.ts`、`main.js` の順です。
2. 既存のファイルではない名前だけを渡すと、その名前のスクリプトを `sh -c` で実行します。

```json title="package.json"
{
  "main": "index.ts",
  "type": "module",
  "scripts": {
    "dev": "ramune run -w server.ts",
    "build": "ramune build --bundle --minify app.ts"
  }
}
```

```bash
ramune run         # パッケージのエントリポイントを実行する
ramune run dev     # scripts.dev を実行する
ramune run build   # scripts.build を実行する
```

スクリプト名の後ろに書いた引数は、スクリプトのコマンドの末尾に付け加えられます。名前が既存のファイルなら、スクリプトではなく、そのファイルを実行します。

## 次のステップ {#next-steps}

- [スクリプトを実行する](../cli/run.md)：やりたいことごとにまとめた、実行のガイド。
- [テストする](../cli/test.md)、[型検査、整形、リント](../cli/check-fmt-lint.md)、[パッケージとバンドル](../cli/packages.md)：それぞれの作業をくわしく。
- [1 つのバイナリにコンパイルする](../cli/compile.md)：デプロイのために。
- [Node.js 互換性](node.md)、[Web プラットフォーム API](web.md)、[Ramune と Bun の API](bun.md)：これらのコマンドで使えるランタイムの API。

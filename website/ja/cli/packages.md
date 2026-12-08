# パッケージとバンドル

Ramune は npm パッケージを npm レジストリから直接 `node_modules` にインストールし、ロックファイルも書き出します。npm も pnpm も Bun も要りません。`ramune build` は、組み込みの esbuild で、ブラウザ向けや Node.js 向けにコードをバンドルします。

## プロジェクトを始める {#start-a-project}

```console
$ mkdir my-app && cd my-app
$ ramune init
Created package.json
$ cat package.json
{
  "dependencies": {},
  "main": "index.ts",
  "name": "my-app",
  "type": "module",
  "version": "1.0.0"
}
```

パッケージの名前は、ディレクトリ名になります。エントリポイントは `index.ts` で、ファイル名を指定しない [`ramune run`](run.md#run-the-packagejson-entry) はこれを実行します。パッケージは ES モジュールのパッケージになります。`package.json` がすでにあれば、`ramune init` はそこで止まります。

## パッケージを追加する {#add-packages}

```bash
ramune add hono zod              # dependencies に加える
ramune add lodash@4              # バージョンや範囲を指定する
ramune add -d @types/node        # devDependencies に加える
```

`ramune add` は、パッケージごとに、指定した範囲に合う最も新しいバージョンを選びます。範囲を指定しなければ、レジストリが `latest` のタグを付けたバージョンを選びます（`next` のようなほかのタグも使えます）。選んだバージョンを `+ name@version` の形で表示し、`package.json` に `^version` と記録して（ファイルがなければ作ります）、`ramune install` と同じようにインストールします。

あとは、いつもどおりにパッケージを import します。

```ts title="index.ts"
import { Hono } from "hono";
```

## パッケージをインストールする {#install-packages}

```bash
ramune install
```

`ramune install` は、`package.json` の `dependencies` と `devDependencies` を `node_modules` にインストールします。

- `ramune.lock` がなければ、`Resolving packages...` と表示し、すべてのパッケージとその依存パッケージを npm レジストリで解決してインストールし、`ramune.lock` を書き出します。
- `ramune.lock` があれば、`Installing from ramune.lock...` と表示し、解決し直さずに、ロックファイルにあるとおりのバージョンをインストールします。

最後に `Done` と表示します。`package.json` に依存パッケージが 1 つもなければ、`No dependencies to install` と表示します。

??? info "パッケージのインストールの仕組み"
    - ダウンロードは並列に行います。各 tarball は、展開する前に、レジストリにある SHA-512 の integrity ハッシュと照合します。すでに `node_modules` にあるパッケージは飛ばします。
    - `node_modules` はフラットです。1 つのパッケージ名に対して、入るバージョンは 1 つだけです。
    - パッケージのスクリプト（`preinstall`、`postinstall` など）は一切実行しません。`bcrypt`、`sharp`、`better-sqlite3` のようにネイティブアドオン（`.node` ファイル）が必要なパッケージは、そもそも Ramune では動きません。純粋な JavaScript で書かれた代わりのパッケージを使ってください。
    - 解決やダウンロードに失敗したオプションの依存パッケージ（たとえば、ほかのプラットフォーム向けのもの）は飛ばします。
    - Ramune が使うのは、公開レジストリの `https://registry.npmjs.org` です。ほかのレジストリや `.npmrc` の設定は使いません。

## パッケージを削除する {#remove-packages}

```console
$ ramune remove lodash
- lodash
```

`ramune remove` は、パッケージを `dependencies` と `devDependencies` から外し、`node_modules/lodash` を削除して、`ramune.lock` からも取り除きます。そのパッケージだけが依存していたパッケージは、`node_modules` に残ります。

`ramune add` と `ramune remove` は、`package.json` を書き直すとき、インデントをスペース 2 つにし、キーをアルファベット順に並べます。

## `ramune.lock` でインストールを再現できるようにする {#keep-installs-reproducible-with-ramunelock}

`ramune.lock` は、インストールしたすべてのパッケージについて、正確なバージョン、tarball の URL、integrity ハッシュを記録します。形式は JSON です。

```json title="ramune.lock"
{
  "version": 1,
  "packages": {
    "hono@4.12.14": {
      "name": "hono",
      "version": "4.12.14",
      "integrity": "sha512-am5zfg3yu6sqn5yjKBNqhnTX7Cv+m00ox+7jbaKkrLMRJ4rAdldd1xPd/JzbBWspqaQv6RSTrgFN95EsfhC+7w==",
      "tarball": "https://registry.npmjs.org/hono/-/hono-4.12.14.tgz"
    }
  }
}
```

このファイルをコミットしておけば、どのマシンでも、どの CI の実行でも、同じバージョンがインストールされます。

!!! warning "0.24.0 の既知の問題：パッケージを追加したら解決し直す"
    `ramune.lock` ができると、`ramune install` はそこにあるものしかインストールしません。そのうえ `ramune add` は新しいパッケージをロックファイルに加えないので、新しいパッケージはインストールされません。パッケージを追加したら（`ramune add` を使った場合も、`package.json` を編集した場合も）、`ramune.lock` を削除して `ramune install` を実行してください。すべてのパッケージを解決し直し、新しいロックファイルを書き出します。

## インストールせずにパッケージを使う {#use-a-package-without-installing-it}

ちょっとしたスクリプトなら、`-p` を使って、`package.json` も `node_modules` もなしに、その 1 回の実行のためだけにパッケージを読み込めます。

```bash
ramune run -p lodash -p dayjs app.ts
```

「[`-p` で npm パッケージを追加する](run.md#add-npm-packages-with--p)」を参照してください。`ramune serve`、`ramune test`、`ramune repl` も `-p` を受け付けます。Workers のプロジェクトなら、使うパッケージを [`ramune.toml`](serve.md#configure-with-ramunetoml) に書いておけます。

## `ramune build` でバンドルする {#bundle-with-ramune-build}

`ramune build` は、エントリファイルに [esbuild](https://esbuild.github.io/) をかけます。

```console
$ ramune build --bundle --minify --outdir=dist main.ts

  dist/main.js  72b

⚡ Done in 2ms
$ cat dist/main.js
(()=>{function e(r){return`Hello, ${r}!`}console.log(e("Ramune"));})();
```

（`main.ts` と `greet.ts` は「[クイックスタート](../quickstart.md)」のファイルです。）

| オプション | 動作 |
|---|---|
| `--bundle` | import したファイルとパッケージを、出力に取り込む。付けなければ、各エントリを変換する（TypeScript から JavaScript へ）だけ |
| `--minify` | 構文、空白、識別子を minify する |
| `--outdir=<dir>` | このディレクトリに出力する。既定は `dist` |
| `--outfile=<file>` | 代わりに、1 つのエントリをこのファイルに出力する |
| `--format=esm`、`cjs`、`iife` のどれか | 出力のモジュール形式を決める |
| `--platform=browser` か `node` | ブラウザ向け（既定）か Node.js 向けにビルドする。Node.js 向けでは、Node.js の組み込みモジュールはバンドルせず、外部のまま残す |
| `--sourcemap` | 出力ファイルごとに、リンクしたソースマップを隣に書き出す |

オプションはエントリファイルより前に書きます。`ramune build main.ts --bundle` と書くと、`--bundle` をエントリファイルとして扱い、`Could not resolve "--bundle"` で失敗します。

Node.js 向けにビルドしたバンドルは、Ramune でも動きます。

```console
$ ramune build --bundle --platform=node --format=esm --outfile=out/app.mjs main.ts

  out/app.mjs  107b

⚡ Done in 1ms
$ ramune run out/app.mjs
Hello, Ramune!
```

プログラムをランタイムと一緒に 1 つの実行ファイルにして配布するなら、代わりに [`ramune compile`](compile.md) を使います。

## 次のステップ {#next-steps}

- [スクリプトを実行する](run.md)：プロジェクトを動かす。
- [1 つのバイナリにコンパイルする](compile.md)：コードとランタイムを 1 つのファイルにまとめる。
- [モジュール、プラグイン、npm パッケージ](../go/modules.md)：Go から npm パッケージを使う。

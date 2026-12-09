# パッケージとバンドル

Ramune は npm パッケージを npm レジストリから直接 `node_modules` にインストールし、ロックファイルも書き出します。npm も pnpm も Bun も要りません。`ramune build` は、組み込みの esbuild で、ブラウザ向けや Node.js 向けにコードをバンドルします。

## プロジェクトを始める {#start-a-project}

```console
$ mkdir my-app && cd my-app
$ ramune init
Created package.json
$ cat package.json
{
  "name": "my-app",
  "version": "1.0.0",
  "main": "index.ts",
  "type": "module",
  "dependencies": {}
}
```

パッケージの名前は、`npm init` と同じく、ディレクトリ名を小文字にして空白をハイフンに変えたものになります。エントリポイントは `index.ts` で、ファイル名を指定しない [`ramune run`](run.md#run-the-packagejson-entry) はこれを実行します。パッケージは ES モジュールのパッケージになります。`package.json` がすでにあれば、`ramune init` はそこで止まります。

## パッケージを追加する {#add-packages}

```console
$ ramune add hono zod
+ hono@5.0.0
+ zod@4.6.7
added 2 packages in 431ms
$ ramune add -D @types/node
+ @types/node@26.6.11
added 2 packages in 560ms
```

`ramune add` は、`npm install <package>` と同じようにパッケージをインストールします。バージョンは npm と同じ規則で選びます。`latest` のタグが付いたバージョンが指定に合えばそれを、合わなければ指定に合う最も新しいバージョンを選びます。このとき、非推奨のバージョンや、`engines.node` が Node.js 26.14.0 を外しているバージョンは、ほかに合うバージョンがあれば避けます。`lodash@4` や `react@next` のように、バージョン、範囲、タグを指定できます。選んだバージョンを `+ name@version` と表示し、npm と同じ形で `package.json` に保存します（`^version`。指定した範囲に `^version` が収まらないときは、指定した範囲のまま）。ファイルがなければ作ります。そのあと、`ramune install` と同じようにインストールします。

| フラグ | 保存先 |
|---|---|
| `-D`、`-d`、`--dev`、`--save-dev` | `devDependencies` |
| `-O`、`--optional`、`--save-optional` | `optionalDependencies` |
| `-P`、`--save-prod` | `dependencies` |
| `-E`、`--exact`、`--save-exact` | `^` を付けずにバージョンそのものを保存する |

フラグは、コマンドに指定したすべてのパッケージに効きます。フラグがなければ、すでに `devDependencies` か `optionalDependencies` にあるパッケージはそこに残り、それ以外は `dependencies` に入ります。`ramune install <package>` は `ramune add <package>` と同じです。

`package.json` のインデント、改行コード、キーの順序はそのまま保ちます。依存オブジェクトの中は、npm と同じく名前順に並べます。

あとは、いつもどおりにパッケージを import します。

```ts title="index.ts"
import { Hono } from "hono";
```

## パッケージをインストールする {#install-packages}

```console
$ ramune install
added 4 packages in 529ms
```

`ramune install` は、`package.json` が依存するパッケージ（`dependencies`、`devDependencies`、`optionalDependencies`、`peerDependencies`）をインストールし、`node_modules` を npm と同じ配置にします。各パッケージはできるだけ上の階層に置き、そこにあるものとは別のバージョンが必要なパッケージには、その下に専用のコピーを入れます。`ramune.lock` に記録したバージョンは、`package.json` を満たすかぎりそのまま使い、残りをレジストリで解決します。ツリーにないものは削除し、`ramune.lock` を書き出します。変わった内容を npm と同じ形（`added 4 packages`、`removed 1 package`、`changed 2 packages`）で、何も変わらなければ `up to date` と表示します。`ramune.lock` と `node_modules` が最新なら、ネットワークには一度もアクセスしません。

??? info "パッケージのインストールの仕組み"
    - ダウンロードは並列に行います。各 tarball は、展開する前に、レジストリにある integrity ハッシュ（SHA-512）と照合します。`node_modules` を書き換えるのは、すべてのダウンロードが照合に通ってからです。
    - 依存パッケージは、peer dependency も含めて、npm と同じように解決します。peer dependency は、それを必要とするパッケージと同じ階層に入ります。満たせない peer dependency は警告になります。非推奨のパッケージも警告になります。
    - ほかのプラットフォーム向け（`os`、`cpu`、`libc` が合わない）のオプションの依存パッケージは、`ramune.lock` には記録しますが、インストールはしません。それだけが必要とするパッケージもインストールしません。ほかのプラットフォーム向けのパッケージが必須の依存にあれば、エラーになります。
    - 各 `node_modules` には、そこにあるパッケージの実行ファイルへのリンクを集めた `.bin` を作ります（Windows を除く）。
    - パッケージのスクリプト（`preinstall`、`postinstall` など）は一切実行しません。スクリプトを持つパッケージがあれば、その名前を表示します。`bcrypt`、`sharp`、`better-sqlite3` のようにネイティブアドオン（`.node` ファイル）が必要なパッケージは、そもそも Ramune では動きません。純粋な JavaScript で書かれた代わりのパッケージを使ってください。
    - `package.json` の `overrides` は npm と同じように適用します。パッケージへのすべての依存に効くルール（`"ms": "2.1.3"`）、範囲が特定のバージョンに重なる依存だけに効くルール（`"ms@2.0.0": "2.1.1"`）、あるパッケージの依存だけを変える入れ子のルール（`"send": {"ms": "2.1.1"}`。そのパッケージ自身のバージョンは `"."` で指定）が書けます。`"$name"` は、プロジェクト自身が持つその名前の依存の指定を表します。npm と同じく、直接の依存の指定を変えるルールはエラーになります。
    - git リポジトリ、tarball の URL、ローカルのパス（`file:`）への依存には対応していません。エイリアス（`npm:name@range`）には対応しています。ワークスペースにも対応しておらず、ワークスペースを宣言したプロジェクトとそのワークスペースの中では `ramune install` がエラーで止まります。

## パッケージを削除する {#remove-packages}

```console
$ ramune remove zod
- zod
removed 1 package in 36ms
```

`ramune remove` は、パッケージを `package.json` のすべての依存オブジェクトから外し、インストールし直します。そのため、そのパッケージと、それだけが必要としていたパッケージが `node_modules` から消えます。空になった依存オブジェクトは、npm と同じく削除します。

## `ramune.lock` でインストールを再現できるようにする {#keep-installs-reproducible-with-ramunelock}

`ramune.lock` はツリーを記録します。各パッケージを `node_modules` での位置で表し、バージョン、tarball の URL、integrity ハッシュを、npm の `package-lock.json` の `packages` と同じ形で書きます。

```json title="ramune.lock"
{
  "version": 2,
  "packages": {
    "node_modules/hono": {
      "version": "5.0.0",
      "resolved": "https://registry.npmjs.org/hono/-/hono-5.0.0.tgz",
      "integrity": "sha512-+EP4+PFiq78pifh+iQKBQFkavoP37i+ZAPaV1cVdU+fpBRe25Sp1M2pwZb01Ixt5d3GL5Hndtv9V9pGHgw7hxw==",
      "engines": {
        "node": ">=22.12.0"
      }
    }
  }
}
```

このファイルをコミットしておけば、どのマシンでも、どの CI の実行でも、同じツリーがインストールされます。`package.json` を変えたときは、記録したバージョンのうち、まだ `package.json` を満たすものはそのまま使い、残りを解決します。Ramune の以前の形式（`"version": 1`）の `ramune.lock` は、バージョンの固定として読み込み、この形式で書き直します。

パッケージは、npm の設定が指定するレジストリから取得します。設定は npm 11 と同じように読みます。読むのは、プロジェクトの `.npmrc`（`package.json` か `node_modules` がある、上方向でいちばん近いディレクトリのもの。そのディレクトリがさらに上の `package.json` の `workspaces` に含まれるときは、その `package.json` があるディレクトリのもの。ワークスペース自身の `.npmrc` は npm が無視します）、ユーザーの `~/.npmrc`（`userconfig` で別のファイルを指定できます）、npm のプレフィックスの `etc/npmrc`（`globalconfig` で指定できます）、npm 自身の `npmrc`、そして `npm_config_*` 環境変数です。環境変数がいちばん優先されます。値の中の `${VAR}` は環境変数の値に置き換えます。`ramune x` は、`npx` と同じく、実行したディレクトリの設定を読みます。使う設定は次のとおりです。

- `registry`。スコープのパッケージには `@scope:registry`。
- レジストリの URL ごとの認証情報。`//host/path/:_authToken`、`:_auth`、`:username` と `:_password`、クライアント証明書の `:certfile` と `:keyfile` です。リクエストには、その URL が前方一致するレジストリの URL のうち最も長いものの認証情報を付けます。レジストリと同じホストにある tarball には、そのレジストリの認証情報を付けます。それ以外のリクエストには付けず、別のホスト名へリダイレクトしたときも外します。
- `ca`、`cafile`、`cert`、`key`、`strict-ssl`。
- `https-proxy`、`proxy`、`noproxy`。設定がなければ、環境変数 `https_proxy`、`http_proxy`、`proxy`、`no_proxy` を npm と同じように読みます。使えるプロキシは http、https、socks5 です。
- `replace-registry-host`。tarball の URL を、npm と同じように、設定したレジストリへ移します。既定で移すのは `registry.npmjs.org` の URL です。

レジストリを指定しない認証情報（単独の `_authToken`、`_auth`、`username`、`_password`）は、npm と同じく拒否します。読めないファイルや受け付けない値について npm は警告を出して無視しますが、Ramune はエラーで止まります。`workspaces` のパターンが、名前、`*`、`?`、`**`、文字クラス、波括弧以外の glob の構文（extglob やバックスラッシュによるエスケープなど）を使っているときや、波括弧の展開が絶対パスになるときもエラーで止まります。npm がどのディレクトリに一致させるかを判断できないためです。

## ramune x でパッケージのコマンドを実行する {#run-a-packages-command-with-ramune-x}

```console
$ ramune x cowsay hello
 _______
< hello >
 -------
        \   ^__^
         \  (oo)\_______
            (__)\       )\/\
                ||----w |
                ||     ||
```

`ramune x` は `npx` と同じものを実行します。バージョンのない名前なら、まずプロジェクトの `package.json` の bin か、カレントディレクトリとその上にある `node_modules/.bin` のコマンドを探します。そのため、`ramune x tsc` はプロジェクトの TypeScript を実行します。次に、指定したバージョンを満たす、その名前のインストール済みのパッケージを探します（`ramune x cowsay@1`）。どちらもなければ、パッケージを Ramune のキャッシュ `~/.cache/ramune/x`（`$XDG_CACHE_HOME/ramune/x`）にインストールします。バージョンや範囲を指定したときは最初にインストールしたものを使い続け、名前だけやタグのときは実行のたびにレジストリでバージョンを確かめます。実行するのは、パッケージの実行ファイルが 1 つならそれ、複数あればパッケージと同じ名前のものです。JavaScript の実行ファイルは、`ramune run` がファイルを実行するのと同じように Ramune で実行し、それ以外（バイナリやシェルスクリプト）はプロセスとして実行します。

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

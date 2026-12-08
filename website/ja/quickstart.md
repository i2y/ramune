# クイックスタート

数分で、TypeScript のファイルを実行し、テストし、1 つのバイナリにコンパイルします。`tsconfig.json` もビルドの手順も `node_modules` も要りません。そのあと、Ramune を Go のプログラムに組み込み、Workers 形式のハンドラを動かします。先に [Ramune をインストール](install.md)しておいてください。

## 1. TypeScript のファイルを実行する {#1-run-a-typescript-file}

空のディレクトリを作り、次の 2 つのファイルを置きます。

```ts title="greet.ts"
export function greet(name: string): string {
  return `Hello, ${name}!`;
}
```

```ts title="main.ts"
import { greet } from "./greet";

console.log(greet("Ramune"));
```

エントリポイントのファイルを実行します。

```console
$ ramune run main.ts
Hello, Ramune!
```

Ramune は内蔵の TypeScript 7.0 コンパイラで型を取り除き、import を Node.js と同じ方法で解決します。`ramune main.ts` でも動きます。ファイル名が `.js`、`.mjs`、`.ts`、`.tsx` で終わっていれば、`run` を付けなくても実行できます。

## 2. テストする {#2-test-it}

コードの隣にテストのファイルを追加します。

```ts title="greet.test.ts"
import { greet } from "./greet";

test("greet says hello", () => {
  expect(greet("Ramune")).toBe("Hello, Ramune!");
});
```

```console
$ ramune test
 greet.test.ts
  ✓ greet says hello (0ms)

 1 passed (57ms)
```

`ramune test` は、カレントディレクトリより下にある `*.test.ts` や `*.spec.js` などのファイルを、すべて見つけます。`describe`、`test`、`expect`、`jest.fn()` は組み込みなので、インストールするものはありません。「[テストする](cli/test.md)」を参照してください。

## 3. 単一のバイナリにコンパイルする {#3-compile-it-to-one-binary}

```console
$ ramune compile -o hello main.ts
compiled: hello
$ ./hello
Hello, Ramune!
```

`hello` には、バンドルしたコードとランタイム全体が入っています。OS とアーキテクチャが同じ別のマシン（Linux なら glibc のあるもの）にコピーすれば、そのまま実行できます。Ramune も Node.js も `node_modules` も要りません。

!!! note "`compile` に必要なもの"
    `ramune compile` は `ramune-toolchain`（どのリリースのアーカイブにも入っています）の中で動き、Go のプログラムをビルドします。そのため、`PATH` の通った場所に Go 1.27.1 以降が必要です。初回のコンパイルでは、Ramune の Go モジュールを Go のモジュールキャッシュにダウンロードします。「[1 つのバイナリにコンパイルする](cli/compile.md)」を参照してください。

## Go に組み込む {#embed-it-in-go}

同じエンジンは、Go のライブラリとしても使えます。モジュールを作り、Ramune を追加します。

```console
$ mkdir hello-go && cd hello-go
$ go mod init example.com/hello
$ go get github.com/i2y/ramune@latest
```

```go title="main.go"
package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/i2y/ramune"
)

func main() {
	rt, err := ramune.New()
	if err != nil {
		log.Fatal(err)
	}
	defer rt.Close()

	// JavaScript から呼べる Go の関数。
	rt.RegisterFunc("shout", func(args []any) (any, error) {
		return strings.ToUpper(args[0].(string)) + "!", nil
	})

	val, err := rt.Eval(`shout("hello from " + ["Java", "Script"].join(""))`)
	if err != nil {
		log.Fatal(err)
	}
	defer val.Close()
	fmt.Println(val.String())
}
```

```console
$ go run .
HELLO FROM JAVASCRIPT!
```

ビルドに要るのは Go 1.27.1 以降だけです。cgo も C のツールチェーンも要りません。続きは「[ランタイムを組み込む](go/embed.md)」と「[Go と JavaScript を呼び合う](go/interop.md)」で説明しています。

## Workers 形式のハンドラを動かす {#serve-a-workers-style-handler}

Workers 形式のモジュールは、`fetch` メソッドを持つオブジェクトを default としてエクスポートします。

```ts title="worker.ts"
export default {
  async fetch(request: Request) {
    const name = new URL(request.url).searchParams.get("name") ?? "world";
    return Response.json({ hello: name });
  },
};
```

```console
$ ramune serve worker.ts
ramune serve worker.ts on http://localhost:3000 (1 worker)
```

別のターミナルで、次のように実行します。

```console
$ curl "http://localhost:3000/?name=Ada"
{"hello":"Ada"}
```

`ramune serve` は、ハンドラに `env.KV`、`env.DB`、`env.SECRETS`（データは `.ramune/data.db` に作る SQLite のファイルに入ります）と `ctx.waitUntil` も渡します。別のポートで待ち受けるには `--port` を、N 個のランタイムを並列に動かすには `--workers N` を使います。「[Workers 形式のハンドラを動かす](cli/serve.md)」を参照してください。

## 次のステップ {#next-steps}

- [スクリプトを実行する](cli/run.md)：ES モジュール、CommonJS、npm パッケージ、ウォッチモード、`.env` ファイル。
- [Workers 形式のハンドラを動かす](cli/serve.md)：KV、SQL、シークレット、`ramune.toml`。
- [ランタイムを組み込む](go/embed.md)：Go のライブラリとしての Ramune。
- [エンジンを選ぶ](backends.md)：JavaScriptCore に切り替えるべきとき。

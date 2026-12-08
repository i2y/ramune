# TinyGo で単体の WASM を作る

`ramune compile --target wasm-wasi` は、TypeScript のファイルの関数を、TinyGo で小さな WebAssembly モジュールにコンパイルします。モジュールが持つのはネイティブコードにした自分の関数だけで、JavaScript のエンジンは入っていません。そのため、Go のプログラムで使う wazero や wasmtime など、どの WASI ホストでも読み込めます。

## TypeScript から .wasm を作る {#build-a-wasm-from-typescript}

```ts title="app.ts"
export function add(a: number, b: number): number {
  return a + b;
}

export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}
```

```console
$ ramune compile --target wasm-wasi -o app.wasm app.ts
compiled wasm: /Users/you/app/app.wasm
exports (call after `_initialize`):
  add(float64, float64) float64
  fib(float64) float64
```

できあがるのは、約 110〜320 KB の `.wasm` ファイル 1 つです。このファイルは WASI の *reactor* です。ホストは最初に `_initialize` 関数を 1 回だけ実行し、その後はエクスポートされた関数を何度でも呼べます。

モジュールに入れるものは、[ハイブリッド AOT](hybrid.md) と同じピッカー（Go に移せる関数を選ぶ部分）が選びます。規則も同じで、`--hybrid-report` を付ければ、ここでも判定が表示されます。コンパイルされるのは、ピッカーが抽出したものだけです。トップレベルの文と、ハイブリッドのバイナリなら JavaScript に残る関数は含まれません。ピッカーが何も抽出しなければ、コマンドはエラーで止まります。

## wazero を使って Go から呼ぶ {#call-it-from-go-with-wazero}

```go title="main.go"
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/tetratelabs/wazero"
    "github.com/tetratelabs/wazero/api"
    "github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

func main() {
    ctx := context.Background()
    wasm, err := os.ReadFile("app.wasm")
    if err != nil {
        log.Fatal(err)
    }

    r := wazero.NewRuntime(ctx)
    defer r.Close(ctx)
    wasi_snapshot_preview1.MustInstantiate(ctx, r)

    // WASI の reactor なので、_start ではなく _initialize を実行する。
    mod, err := r.InstantiateWithConfig(ctx, wasm,
        wazero.NewModuleConfig().WithStartFunctions("_initialize"))
    if err != nil {
        log.Fatal(err)
    }

    res, err := mod.ExportedFunction("add").Call(ctx, api.EncodeF64(2.5), api.EncodeF64(3.25))
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println("add(2.5, 3.25) =", api.DecodeF64(res[0]))

    res, err = mod.ExportedFunction("fib").Call(ctx, api.EncodeF64(10))
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println("fib(10) =", api.DecodeF64(res[0]))
}
```

```console
$ go get github.com/tetratelabs/wazero
$ go run .
add(2.5, 3.25) = 5.75
fib(10) = 55
```

どのホストでも、大事なのは次の 3 点です。

- WASI のインポート（`wasi_snapshot_preview1`）を用意する。
- エクスポートを呼ぶ前に、`_initialize` を 1 回実行する。wazero では、`WithStartFunctions("_initialize")` がインスタンス化のときに実行します。
- TypeScript の `number` は WebAssembly では `f64` なので、64 ビットの浮動小数点数を渡し、受け取る。

## エクスポートされる関数 {#what-gets-exported}

引数と戻り値がすべて数値か真偽値の関数は、TypeScript での名前のまま WebAssembly のエクスポートになります（Go の型では `float64`、`float32`、`int`、`int32`、`int64`、`uint`、`uint32`、`uint64`、`bool`）。

文字列、配列、オブジェクト、コールバックを受け取るか返す関数も、モジュールにはコンパイルされ、抽出されたほかの関数から呼び出せます。ただし、WASI のエクスポートのインターフェースではこれらの型を受け渡せないので、エクスポートはされません。コマンドは、エクスポートしなかった関数ごとに警告を表示します。

??? info "Ramune が生成するコード"
    Ramune は、抽出した関数を包む Go のプログラムを書き、エクスポートする関数ごとに `//go:wasmexport` のラッパーを付けます。

    ```go
    package main

    import app "ramune-wasm-app/nativehybrid_app"

    func main() {}

    //go:wasmexport add
    func wasmExport_Add(a0 float64, a1 float64) float64 { return app.Add(a0, a1) }

    //go:wasmexport fib
    func wasmExport_Fib(a0 float64) float64 { return app.Fib(a0) }
    ```

    抽出されたパッケージには、変換された関数が入ります。

    ```go
    func Fib(n float64) float64 {
        if n < float64(2) {
            return n
        }
        return Fib(n-float64(1)) + Fib(n-float64(2))
    }
    ```

    続いて `tinygo build -target=wasi -buildmode=c-shared` でこれらをビルドし、reactor のモジュールを作ります。この Go は、ピッカーの TinyGo 向けバックエンド（`--hybrid-backend tinygo`。`--target wasm-wasi` を指定すると有効になります）が出力したもので、Ramune のホストに依存しません。

## TinyGo をインストールする {#install-tinygo}

`--target wasm-wasi` を使うには、`ramune-toolchain` と Go（「[ツールチェーンのバイナリ](../install.md#the-toolchain-binary)」を参照）に加えて、[`tinygo`](https://tinygo.org/getting-started/install/)（英語）が `PATH` に必要です。

TinyGo のリリースごとに対応する Go のリリースの範囲が決まっていて、手元の Go のほうが新しいとビルドが止まります。

```text
tinygo build failed: exit status 1
requires go version 1.19 through 1.26, got go1.27
```

その場合は、そのコマンドに限って、`GOTOOLCHAIN` で TinyGo が対応している Go のリリースを指定します。たとえば次のようにします。

```bash
GOTOOLCHAIN=go1.26.11 ramune compile --target wasm-wasi -o app.wasm app.ts
```

## .wasm とハイブリッドのバイナリを使い分ける {#choose-between-a-wasm-and-a-hybrid-binary}

| | `--target wasm-wasi` | `--hybrid` |
|---|---|---|
| 出力 | 抽出した関数だけの `.wasm` ファイル | JavaScript のエンジンを含むネイティブの実行ファイル |
| ピッカーが抽出しないコード | 含まれない | JavaScript として動く |
| 動く場所 | どの WASI ホストでも | ビルドの対象にしたプラットフォーム |
| 必要なもの | Go と TinyGo | Go |

## 次のステップ {#next-steps}

- [ハイブリッド AOT（--hybrid）](hybrid.md)：ピッカーの規則とレポート。
- [ネイティブ拡張モジュール](native-modules.md)：TypeScript のファイル全体をバイナリにコンパイルする。
- [1 つのバイナリにコンパイルする](../cli/compile.md)：`ramune compile` のすべてのオプション。

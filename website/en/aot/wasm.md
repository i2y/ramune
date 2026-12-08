# Standalone WASM with TinyGo

`ramune compile --target wasm-wasi` compiles the functions of a TypeScript file to a small WebAssembly module with TinyGo. The module holds only your functions as native code, with no JavaScript engine inside, so any WASI host can load it: wazero in a Go program, or wasmtime.

## Build a .wasm from TypeScript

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

The result is a single `.wasm` file of about 110 to 320 KB. It is a WASI *reactor*: the host runs its `_initialize` function once, then calls the exported functions as often as it likes.

The same picker as [Hybrid AOT](hybrid.md) chooses what goes in, so the same rules apply, and `--hybrid-report` prints its decisions here too. Only what the picker extracts is compiled: top-level statements, and functions that would stay JavaScript in a hybrid binary, are left out. If the picker extracts nothing, the command stops with an error.

## Call it from Go with wazero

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

    // A WASI reactor: run _initialize instead of _start.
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

Three things matter for any host:

- Provide the WASI imports (`wasi_snapshot_preview1`).
- Run `_initialize` once before you call an export. In wazero, `WithStartFunctions("_initialize")` does it at instantiation.
- A TypeScript `number` is an `f64` in WebAssembly, so pass and read 64-bit floats.

## What gets exported

A function becomes a WebAssembly export, under its TypeScript name, when all its parameters and its result are numbers or booleans (in Go: `float64`, `float32`, `int`, `int32`, `int64`, `uint`, `uint32`, `uint64` or `bool`).

A function that takes or returns a string, an array, an object or a callback is still compiled into the module, and the extracted functions can call it, but the WASI export interface cannot carry those types, so it is not exported. The command prints a warning for each function it skips.

??? info "What Ramune generates"
    Ramune writes a Go program around the extracted functions, with a `//go:wasmexport` wrapper for each function it exports:

    ```go
    package main

    import app "ramune-wasm-app/nativehybrid_app"

    func main() {}

    //go:wasmexport add
    func wasmExport_Add(a0 float64, a1 float64) float64 { return app.Add(a0, a1) }

    //go:wasmexport fib
    func wasmExport_Fib(a0 float64) float64 { return app.Fib(a0) }
    ```

    The extracted package holds the translated functions:

    ```go
    func Fib(n float64) float64 {
        if n < float64(2) {
            return n
        }
        return Fib(n-float64(1)) + Fib(n-float64(2))
    }
    ```

    It then builds them with `tinygo build -target=wasi -buildmode=c-shared`, which produces a reactor module. The Go comes from the picker's TinyGo backend (`--hybrid-backend tinygo`, implied by `--target wasm-wasi`), which does not depend on the Ramune host.

## Install TinyGo

`--target wasm-wasi` needs [`tinygo`](https://tinygo.org/getting-started/install/) on your `PATH`, besides `ramune-toolchain` and Go (see [The toolchain binary](../install.md#the-toolchain-binary)).

Each TinyGo release supports a range of Go releases and stops if your Go is newer:

```text
tinygo build failed: exit status 1
requires go version 1.19 through 1.26, got go1.27
```

Then point `GOTOOLCHAIN` at a Go release your TinyGo supports for that one command, for example:

```bash
GOTOOLCHAIN=go1.26.11 ramune compile --target wasm-wasi -o app.wasm app.ts
```

## Choose between a .wasm and a hybrid binary

| | `--target wasm-wasi` | `--hybrid` |
|---|---|---|
| Output | A `.wasm` file of the extracted functions | A native executable with the JavaScript engine |
| Code the picker does not extract | Left out | Runs as JavaScript |
| Runs on | Any WASI host | The platform you build for |
| Needs | Go and TinyGo | Go |

## Next steps

- [Hybrid AOT (--hybrid)](hybrid.md): the picker's rules and its report.
- [Native extension modules](native-modules.md): compile a whole TypeScript file into a binary.
- [Compile to a single binary](../cli/compile.md): every option of `ramune compile`.

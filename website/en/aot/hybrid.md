# Hybrid AOT (--hybrid)

`ramune compile --hybrid` compiles the typed hot paths of a TypeScript app to native Go and keeps the rest as JavaScript, in one binary. You don't change your code: a picker moves a function to Go only when its types and every part of its body are inside a subset it has translation rules for, and it tells you why it left the others alone.

## Compile with --hybrid

```ts title="app.ts"
// Moves to Go: typed, numeric, uses nothing from outside.
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}

// Stays JavaScript: the parameter has an inline object type.
export function show(r: { n: number; value: number }): string {
  return `fib(${r.n}) = ${r.value}`;
}

console.log(show({ n: 30, value: fib(30) }));
```

```console
$ ramune compile --hybrid-report -o app app.ts
picker: /Users/you/app/app.ts
  extracted  function fib
  skipped    function show  [object-type]  param 0 (r): object/reference type not supported (try: extract anonymous `{...}` into a named `interface`; `Map<K,V>` / `Set<T>` / tuples not yet accepted)
  1 extracted, 1 skipped
native: __hybrid_app__ → 1 functions
compiled: app
$ ./app
fib(30) = 832040
```

`fib` now runs as compiled Go. `show` stays JavaScript and runs in the same binary, and the top-level `fib(30)` call reaches the Go version without any change to your code.

- `--hybrid` turns extraction on. `--hybrid-report` does the same and also prints the picker's decisions to stderr.
- The entry file must be TypeScript (`.ts` or `.tsx`).
- The picker reads every TypeScript file your entry imports, directly or through other files (not `.d.ts` files, not `node_modules`). A kernel in `lib/math.ts` moves to Go too, and calls between files work.
- Add `--tags jsc` to build the binary on JavaScriptCore instead of Ekuma.

`ramune compile` builds a Go program, so it needs `ramune-toolchain` next to `ramune` and Go 1.27.1 or later on your `PATH` (see [The toolchain binary](../install.md#the-toolchain-binary)).

## Read the report

Each line names one top-level declaration:

```text
  extracted  function fib
  skipped    function show  [object-type]  param 0 (r): object/reference type not supported (try: ...)
```

`extracted` means the declaration now runs as Go. `skipped` means it stays JavaScript; the code in brackets says why, and the text after it often ends with a `try:` hint that tells you how to rewrite it. Interfaces and module-scope constants show up as well, because extracted code uses them.

The reason codes you are most likely to meet:

| Code | What the picker found | What you can do |
|---|---|---|
| `object-type` | An inline object type (`{ n: number }`), a nested array, an empty `[]` literal, whose element type is lost, an object result, or a `Map` or `Set` parameter, result or field | Name the type with an `interface`; fill a typed local with `push`; keep functions that return objects or take collections in JavaScript |
| `any-type`, `unknown-type` | A value typed `any` or `unknown` | Give it a concrete type |
| `wide-union` | A union such as `string | number` | Split it into separately typed functions |
| `generic-type-param`, `generic-func` | Type parameters | Wrap it in a non-generic function for the type you use |
| `closure-capture` | A variable from outside the function (other than an extracted constant) | Pass the value in as a parameter |
| `mutates-parameter` | An assignment to a parameter | Copy the parameter into a local first |
| `builtin-call` | A call the picker has no rule for, such as `console.log`, or a call to a function that stays JavaScript | Keep I/O in a JavaScript caller |
| `inline-function-literal` | An arrow function or function expression in the body | Make it a top-level function and pass it by name |
| `try-catch`, `throw-statement` | Exceptions | Return a status value instead |
| `regex-literal` | A regular expression | Keep the function in JavaScript |
| `class-heritage`, `class-accessor`, `class-private`, `class-decorator`, `class-static` | `extends` (the class extends another, or another class extends it), getters and setters, `#private` fields, decorators, static fields | Keep the class in JavaScript, or flatten it |
| `unhandled-ast-kind` | Syntax with no rule, such as destructuring in `for...of`, or an array element read outside an index loop (see below) | Rewrite it with plain statements |
| `lone-surrogate-literal` | A string literal with a lone surrogate, which a Go string cannot hold | Keep the function in JavaScript |

## What moves to Go

The picker accepts a function or class when everything in it is on this list:

- **Parameters:** `number`, `string`, `boolean`, arrays of them, named `interface`s whose fields are of these types (nested interfaces and string literal unions such as `"user" | "guest"` included), `number`, `string` and `boolean` with `| null` or `| undefined`, optional parameters of these types (`x?: number`), and function-typed parameters (callbacks), which the body may call or pass to an array method.
- **Results:** `number`, `string`, `boolean`, arrays of them, and `Promise` of them (async functions). A function that returns an object stays JavaScript.
- **Statements and operators:** `if`, `switch`, `for`, `while`, `for...of`, local `let` and `const`, arithmetic and comparison, template literals, `await` on extracted calls, array spread (`[head, ...rest]`). An element read `xs[i]` only inside `for (let i = 0; i < xs.length; i++)`, in a body that changes neither `i` nor `xs`.
- **Built-ins:** `Math` functions and constants, `Number.isNaN`, `Number.isFinite`, `Number.isInteger`, `Number.isSafeInteger`, `Number.parseFloat` and the `Number` constants, global `parseFloat`, `isNaN` and `isFinite`, `String.fromCharCode` and `String.fromCodePoint`.
- **String methods:** `toUpperCase`, `toLowerCase`, `trim`, `trimStart`, `trimEnd`, `includes`, `startsWith`, `endsWith`, `indexOf`, `lastIndexOf`, `split`, `repeat`, `replaceAll`, `slice`, `substring`, `padStart`, `padEnd`, `charAt`, `charCodeAt`.
- **Array methods:** `includes`, `indexOf`, `lastIndexOf`, `join`, `slice`, `concat`, `reverse`; `push` on an array the function created; `map`, `filter`, `forEach`, `some`, `every`, `find`, `findIndex` and `reduce` with a callback that is a parameter (not an inline arrow).
- **Collections:** `Map<string, V>` and `Set<T>` of primitive values (`get`, `set`, `add`, `has`, `delete`, `size`, `clear`) that the function makes and uses itself. They cannot cross between Go and JavaScript, so a function with a `Map` or `Set` parameter or result stays JavaScript.
- **Classes** with primitive fields, set by field initializers (`value: number = 10`) or in the constructor, methods that use `this`, and `static` methods, also called from other files.
- **Module-scope constants** whose value the picker accepts, such as `const SCALE = 2`.

Everything else stays JavaScript: `Date`, regular expressions, `try`/`catch`/`throw`, generators, generics, closures over outer variables, inline arrow functions, class inheritance, getters and setters, `#private` fields and decorators. A function that calls one that stays JavaScript stays JavaScript too.

## How it works

```mermaid
flowchart LR
  A[TypeScript files] --> B[Type check with tsgo]
  B --> C{Picker}
  C -- has rules for it --> D[Go functions]
  C -- anything else --> E[JavaScript]
  D --> F[One binary]
  E --> F
```

Ramune type-checks your files with its built-in TypeScript compiler (tsgo, the Go port of TypeScript). The picker then walks each top-level function and class. It checks the signature with the type checker and every node of the body against its rules. The gate is conservative by design: when it has no rule for something, the function stays JavaScript.

The accepted declarations become one Go package, which `go build` links into the binary as a native module. A short shim at the start of your bundle points your top-level names at the Go versions before any of your code runs, so calls from the top level and from functions that stayed JavaScript reach the native code. A function that stays JavaScript is your original code, unchanged.

The Go code follows JavaScript's semantics for numbers, strings and arrays: strings are UTF-16, as in JavaScript, and numbers print as JavaScript prints them. The shim also keeps your JavaScript version of each extracted function and runs it instead of the Go one for a call whose arguments do not fit the TypeScript signature, a call that passes a string with a lone surrogate, and a call whose native version fails.

??? info "Details"
    - The native module is named `native:__hybrid_<entry name>__`, for example `native:__hybrid_app__` for `app.ts`.
    - Extracted functions call each other directly in Go. Only calls that cross between Go and JavaScript go through the bridge.
    - Extraction adds little to the binary: +34 KB in [`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid), whose binaries are 86 to 95 MB.
    - `--hybrid-backend tinygo` emits Go that does not depend on the Ramune host, for TinyGo. [Standalone WASM with TinyGo](wasm.md) uses it.

## Measure before you ship

The picker checks what a function does, not how fast it is. Every call between JavaScript and Go pays a fixed bridge cost, and arrays are converted on every call. The gains depend on the backend: Ekuma has no JIT, so native Go wins most there.

From [`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid) on an Apple M4 Max:

=== "Ekuma"

    | Workload | JS only | Hybrid | Result |
    |---|---:|---:|---|
    | `fib(30)` | 34239 µs/op | 2199 µs/op | 15.6× faster |
    | `countPrimes(10000)` | 620 µs/op | 2699 µs/op | 4.4× slower |
    | `sumSquares` (1000-element array) | 5.15 µs/op | 106 µs/op | 21× slower |

=== "JavaScriptCore"

    | Workload | JS only | Hybrid | Result |
    |---|---:|---:|---|
    | `fib(30)` | 2958 µs/op | 2016 µs/op | 1.47× faster |
    | `countPrimes(10000)` | 44 µs/op | 2632 µs/op | 60× slower |
    | `sumSquares` (1000-element array) | 0.62 µs/op | 106 µs/op | 172× slower |

    Built with `--tags jsc`, with the JIT.

`countPrimes` is a tight loop around integer `%`, which compiles to a floating-point remainder in Go, while the JIT and Ekuma's interpreter take an integer fast path. `sumSquares` converts a 1000-element array on every call, which costs far more than the loop.

On JavaScriptCore with its JIT, the hybrid binary beats Bun and Node on a recursive Fibonacci. [`bench/run.sh`](https://github.com/i2y/ramune/blob/main/bench/run.sh), Fib(40), Apple M4 Max:

| Binary | Total (ms) | Startup (ms) | Compute (ms) |
|---|---:|---:|---:|
| `compile --tags jsc --hybrid` | **243** | 16 | **227** |
| `compile --tags jsc` (JavaScript) | 358 | 16 | 342 |
| `bun run fib.js` | 364 | 6 | 357 |
| `node fib.js` | 535 | 17 | 519 |

Compute only, the hybrid binary is 1.5× faster than the same source on JavaScriptCore and 2.3× faster than Node (V8).

!!! tip "Rule of thumb"
    Extract recursive or branch-heavy kernels that take primitive arguments. Leave tight integer `%` loops, functions that take arrays or objects, and small functions called very often in JavaScript. Then build both binaries and compare:

    ```bash
    ramune compile -o app-js app.ts
    ramune compile --hybrid -o app-hybrid app.ts
    ```

!!! warning "Test the hybrid binary, not only the script"
    One difference from JavaScript remains: a field of an extracted class holds only its declared type. Assigning a value of another type to it throws a `TypeError` (`cannot assign to Counter.value: ...`), where JavaScript would store the value.

    Run your tests against the compiled binary, and read `--hybrid-report` to see which functions moved.

## Check extraction from Go

The [`hybrid`](https://pkg.go.dev/github.com/i2y/ramune/hybrid) package runs the picker without compiling anything. Use it to report extraction coverage in your own tools or in CI:

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/i2y/ramune/hybrid"
)

func main() {
    report, err := hybrid.Analyze(os.Args[1])
    if err != nil {
        log.Fatal(err)
    }
    accepted, _, total := report.Stats()
    fmt.Printf("%d of %d declarations extracted: %v\n", accepted, total, report.ExtractedNames())
    for _, c := range report.Candidates {
        if !c.Extracted {
            fmt.Printf("  %s %s stays JavaScript: [%s]\n", c.Kind, c.Name, c.Reason.Code)
        }
    }
}
```

```console
$ go run . app.ts
1 of 2 declarations extracted: [fib]
  function show stays JavaScript: [object-type]
```

`Reason.Code` holds the same code as the report (`object-type`), and `Reason.Detail` the text after it.

## Examples

- [`examples/hybrid`](https://github.com/i2y/ramune/tree/main/examples/hybrid): the benchmark above, with wins and regressions on both backends.
- [`examples/hybrid-multifile`](https://github.com/i2y/ramune/tree/main/examples/hybrid-multifile): kernels in `lib/math.ts` and `lib/format.ts`, extracted across files.
- [`examples/hybrid-hono`](https://github.com/i2y/ramune/tree/main/examples/hybrid-hono): a Hono web app with extractable route handlers.
- [`examples/hybrid-realworld`](https://github.com/i2y/ramune/tree/main/examples/hybrid-realworld): lodash-shaped and zod-shaped modules that measure how much real code the picker accepts.

## Next steps

- [Native extension modules](native-modules.md): compile a whole TypeScript file to Go when you choose what moves.
- [Standalone WASM with TinyGo](wasm.md): build the extracted functions into a small `.wasm` file.
- [Compile to a single binary](../cli/compile.md): every option of `ramune compile`.
- [Performance](../reference/performance.md): the numbers for both backends.

# Transpile TypeScript to Go

`ramune transpile` turns a TypeScript program into a Go project that you can read, change and build with the Go toolchain. From TypeScript you can also call any Go package through the `go:` import prefix.

!!! warning "Experimental"
    The TypeScript-to-Go transpiler is experimental: the Go it writes for larger or more dynamic code bases may need changes by hand. To compile the hot paths of an app into a binary, use [Hybrid AOT](hybrid.md), the mature path: it moves only the functions it has rules for and keeps the rest as JavaScript.

## Transpile a file

```ts title="main.ts"
import { Println } from "go:fmt";

interface Point {
  x: number;
  y: number;
}

enum Color {
  Red = "red",
  Green = "green",
}

class Counter {
  count: number;

  constructor(start: number) {
    this.count = start;
  }

  increment(): number {
    this.count += 1;
    return this.count;
  }
}

function first<T>(xs: T[]): T {
  return xs[0];
}

function dist(a: Point, b: Point): number {
  return Math.sqrt((a.x - b.x) ** 2 + (a.y - b.y) ** 2);
}

const c = new Counter(10);
c.increment();
Println("count:", c.increment());
Println("first:", first(["a", "b"]));
Println("color:", Color.Green);
const a: Point = { x: 0, y: 0 };
const b: Point = { x: 3, y: 4 };
Println("dist:", dist(a, b));
```

```bash
ramune transpile -o out main.ts
```

`out/` now holds `main.go` and a `go.mod`:

```go title="out/main.go"
package main

import (
	fmt "fmt"
	"github.com/i2y/ramune/jsrt"
	"math"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Color string

const (
	ColorRed   Color = "red"
	ColorGreen Color = "green"
)

type Counter struct {
	Count float64
}

func NewCounter(start float64) *Counter {
	s := &Counter{}
	s.Count = start
	return s
}

func (c *Counter) Increment() float64 {
	c.Count += float64(1)
	return c.Count
}

func first[T any](xs []T) T {
	return xs[0]
}

func dist(a Point, b Point) float64 {
	return math.Sqrt(jsrt.Pow((a.X-b.X), 2) + jsrt.Pow((a.Y-b.Y), 2))
}

func main() {
	c := NewCounter(10)
	c.Increment()
	fmt.Println("count:", c.Increment())
	fmt.Println("first:", first([]string{"a", "b"}))
	fmt.Println("color:", ColorGreen)
	a := Point{X: 0, Y: 0}
	b := Point{X: 3, Y: 4}
	fmt.Println("dist:", dist(a, b))
}
```

The interface became a struct, the string enum a typed constant block, the class a struct with a constructor and methods, and the generic function a Go generic function. `**` became `jsrt.Pow` from Ramune's runtime helpers, which follows JavaScript's rules where Go's `math.Pow` does not (`1 ** NaN` is `NaN`).

## Build a binary

`--compile` transpiles into a temporary directory, runs `go mod tidy` and `go build`, and leaves only the binary:

```console
$ ramune transpile --compile -o app main.ts
$ ./app
count: 12
first: a
color: green
dist: 5
```

`ramune transpile` runs in `ramune-toolchain`, and building the output needs Go (see [The toolchain binary](../install.md#the-toolchain-binary)).

## Transpile several files

```bash
ramune transpile --module myapp -o out main.ts geometry.ts
```

The first file is the entry. Each other file becomes a Go package in its own directory (`out/geometry/geometry.go`), and its exported functions start with a capital letter (`geometry.Area`). `--module` names the Go module; without it, the module takes the entry file's name.

## Call Go packages from TypeScript

Import any Go package with the `go:` prefix. A Go function with several results returns them as an array, which you destructure:

```ts title="main.ts"
import { Println } from "go:fmt";
import { Atoi } from "go:strconv";

const [n, err] = Atoi("42");
if (err !== null) {
  Println("not a number:", err);
} else {
  Println("parsed:", n);
}
```

This compiles to `n, err := strconv.Atoi("42")`. The prefix also takes the paths of third-party Go modules (`go:github.com/...`).

To type-check such a file, generate declarations for the packages you use:

```console
$ ramune typegen -o go.d.ts go:fmt go:strconv
wrote go.d.ts
$ ramune check main.ts go.d.ts
✓ 2 file(s) checked, no errors
```

`go.d.ts` declares each package as a module (`declare module "go:strconv"`). Multiple results become tuples, and an `error` result becomes `Error | null`: `Atoi(s: string): [number, Error | null]`.

!!! note "`go:` imports need the transpiler"
    A file with `go:` imports is meant for `ramune transpile`. `ramune run` cannot load `go:fmt`.

## How types map

| TypeScript | Go |
|---|---|
| `number` | `float64` |
| `string`, `boolean` | `string`, `bool` |
| `T[]` | `[]T` |
| `T | null`, `T | undefined` | `*T` |
| `Map<K, V>`, `Set<T>` | `map[K]V`, `map[T]struct{}` |
| `Promise<T>` | `*promise.Promise[T]` (from Ramune's `jsrt/promise`) |
| `interface` | `struct` |
| `class` | `struct` with a `New<Name>` constructor and methods |
| String enum | Named type with a `const` block |
| Type parameters | Go type parameters |
| Template literal | `fmt.Sprintf` |
| `console.log` | Ramune's `jsrt/console` |

Translations that need runtime support (`console.log`, Promises and some array and string helpers) use small packages from Ramune's module, `github.com/i2y/ramune/jsrt`, which is why the generated `go.mod` requires it.

## Know the limits

- No decorators, generators (`yield`), dynamic `import()`, `Symbol` or `Proxy`.
- Every `number` is a `float64`, but loop counters, `.length` and integers that Go functions return are `int`. Arithmetic that mixes them can fail to build (`mismatched types float64 and int`).
- An object literal typed with an interface from another file becomes a `map[string]any`, which fails to build where the struct is expected.

Without `--compile`, you can run `go build` in the output directory yourself, read the errors against the generated files and fix them there.

## Next steps

- [Hybrid AOT (--hybrid)](hybrid.md): compile only what translates, keep the rest as JavaScript.
- [Native extension modules](native-modules.md): link a transpiled TypeScript module into a Ramune binary.
- [Type-check, format and lint](../cli/check-fmt-lint.md): `ramune check` and friends.

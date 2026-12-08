# Native extension modules

Write a module in TypeScript, and `ramune compile --native` translates it to Go and links it into your binary, where JavaScript loads it with `require('native:<name>')`. Use it when you want a whole module, such as a math or data-processing library, to run as compiled Go.

!!! warning "Experimental"
    `--native` uses Ramune's TypeScript-to-Go transpiler, which is experimental. Typed functions, interfaces, classes and async functions like the ones on this page work. Other code can produce Go that does not compile: `ramune compile` then stops and prints the Go compiler's error, and you adjust the TypeScript. For automatic extraction that leaves anything it cannot translate in JavaScript, use [Hybrid AOT](hybrid.md).

## Compile a TypeScript module to Go

```ts title="math.ts"
export function fibonacci(n: number): number {
  if (n <= 1) return n;
  return fibonacci(n - 1) + fibonacci(n - 2);
}
```

```js title="app.js"
const { fibonacci } = require('native:math');
console.log(fibonacci(35)); // runs as compiled Go
```

```console
$ ramune compile --native math.ts -o myapp app.js
native: math → 1 functions
compiled: myapp
$ ./myapp
9227465
```

The module takes its name from the file: `math.ts` becomes `native:math`, and its exported functions keep their names. `app.js`, the entry, stays JavaScript (it can also be TypeScript).

Put options before the entry file: `ramune compile` ignores everything after the first file name. `ramune compile` builds a Go program, so it needs `ramune-toolchain` and Go 1.27.1 or later (see [The toolchain binary](../install.md#the-toolchain-binary)).

!!! note "Only in compiled binaries"
    `native:` modules exist inside the binary that `ramune compile` builds. `ramune run app.js` reports `Cannot find module 'native:math'`.

## Use several native files

Repeat `--native` for each file. A native file can import another one:

```ts title="geometry.ts"
import { square } from "./math";

export function circleArea(radius: number): number {
  return Math.PI * square(radius);
}
```

```ts title="math.ts"
export function square(x: number): number {
  return x * x;
}
```

```js title="app.js"
const { square } = require('native:math');
const { circleArea } = require('native:geometry');

console.log(square(5));     // 25
console.log(circleArea(5)); // 78.53981633974483
```

```bash
ramune compile --native math.ts --native geometry.ts -o myapp app.js
```

## Pass objects and arrays

An exported `interface` becomes a Go struct. JavaScript objects convert to it on the way in. On the way out, JavaScript gets an object whose properties read the struct's fields (getters and setters, so `JSON.stringify` shows the values and `console.log` shows the accessors). Arrays of numbers, strings and booleans convert to Go slices.

```ts title="types.ts"
export interface Point {
  x: number;
  y: number;
}

export function distance(a: Point, b: Point): number {
  const dx = a.x - b.x;
  const dy = a.y - b.y;
  return Math.sqrt(dx * dx + dy * dy);
}

export function midpoint(a: Point, b: Point): Point {
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
}

export function scale(xs: number[], k: number): number[] {
  return xs.map((x) => x * k);
}
```

```js title="app.js"
const { distance, midpoint, scale } = require('native:types');

const a = { x: 0, y: 0 };
const b = { x: 3, y: 4 };
console.log(distance(a, b)); // 5
console.log(JSON.stringify(midpoint(a, b))); // {"x":1.5,"y":2}
console.log(scale([1, 2, 3], 10)); // [ 10, 20, 30 ]
```

## Return class instances with live properties

For each exported class, the module exports a factory named `new` plus the class name. The object it returns is backed by a Go struct: reading a property reads the Go field, assigning writes it, and methods run in Go.

```ts title="counter.ts"
export class Counter {
  count: number;
  name: string;

  constructor(name: string) {
    this.name = name;
    this.count = 0;
  }

  increment(): number {
    this.count += 1;
    return this.count;
  }
}
```

```js title="app.js"
const { newCounter } = require('native:counter');

const c = newCounter("hits");
c.increment();
c.increment();
console.log(c.count); // 2
c.count = 100;        // writes the Go field
c.increment();
console.log(c.count); // 101
```

- Do not declare your own `newCounter`: the generated factory has that name already.
- Assign initial values in the constructor. A field initializer such as `count: number = 10` is not carried over in this release, so the field starts at Go's zero value (`0`, `""` or `false`).

## Return Promises

An `async` function returns a Promise to JavaScript:

```ts title="greet.ts"
export async function greet(name: string): Promise<string> {
  return "Hello, " + name + "!";
}
```

```js title="app.js"
const { greet } = require('native:greet');
greet("World").then((s) => console.log(s)); // Hello, World!
```

## Know the limits

- **Generic functions** cannot be exports. The compile prints a warning for each one and leaves it out; wrap it in a non-generic function.
- **Instances are freed when the runtime closes**, not when JavaScript drops them. A long-running server that creates many short-lived instances keeps using more memory.
- **Number types.** `number` becomes Go's `float64`, but loop counters and `.length` become `int`. When the two meet in one expression, the Go build can fail with `mismatched types float64 and int`.
- **Unsupported TypeScript:** decorators, generators, `Symbol` and `Proxy`. See [Transpile TypeScript to Go](transpile.md) for what the transpiler handles.

## Choose between --native and --hybrid

| | `--native file.ts` | `--hybrid` |
|---|---|---|
| What moves to Go | The whole file you name | Each function the picker accepts, in every file |
| Code it cannot translate | The Go build fails; you change the code | Stays JavaScript |
| How you call it | `require('native:<name>')` | Your existing calls, unchanged |
| Status | Experimental | Mature |

Use `--native` for a self-contained module you want entirely in Go. Use `--hybrid` to speed up an existing app without touching it.

## Write the module in Go instead

If you would rather write the native code in Go, `NativeModuleFromFuncs` builds the same kind of `native:` module from typed Go functions in a program that embeds Ramune. JavaScript code that calls `require('native:math')` works with either source. See [Expose typed Go functions as a module](../go/modules.md#expose-typed-go-functions-as-a-module).

## Examples

Build each one in its directory with `ramune compile --native <file>.ts -o app app.js` (repeat `--native` for both files of `native-multi`), then run `./app`.

- [`native-class`](https://github.com/i2y/ramune/tree/main/examples/native-class): a class with live properties and methods.
- [`native-struct`](https://github.com/i2y/ramune/tree/main/examples/native-struct): interfaces passed in and returned as structs.
- [`native-async`](https://github.com/i2y/ramune/tree/main/examples/native-async): an async function that returns a Promise.
- [`native-multi`](https://github.com/i2y/ramune/tree/main/examples/native-multi): two native files, one importing the other.

## Next steps

- [Hybrid AOT (--hybrid)](hybrid.md): let the picker choose what moves to Go.
- [Transpile TypeScript to Go](transpile.md): turn a whole program into a Go project.
- [Modules, plugins and npm packages](../go/modules.md): native modules from Go code.

# Quick start

In a few minutes you run a TypeScript file, test it, and compile it into a single binary, with no `tsconfig.json`, no build step and no `node_modules`. Then you embed Ramune in a Go program and serve a Workers-style handler. You need [Ramune installed](install.md).

## 1. Run a TypeScript file

Make an empty directory with two files:

```ts title="greet.ts"
export function greet(name: string): string {
  return `Hello, ${name}!`;
}
```

```ts title="main.ts"
import { greet } from "./greet";

console.log(greet("Ramune"));
```

Run the entry file:

```console
$ ramune run main.ts
Hello, Ramune!
```

Ramune strips the types with the built-in TypeScript 7.0 compiler and resolves imports the way Node.js does. `ramune main.ts` works too: a file name ending in `.js`, `.mjs`, `.ts` or `.tsx` is enough.

## 2. Test it

Add a test file next to the code:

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

`ramune test` finds every `*.test.ts`, `*.spec.js` (and similar) file under the current directory. `describe`, `test`, `expect` and `jest.fn()` are built in, so there is nothing to install. See [Test](cli/test.md).

## 3. Compile it to one binary

```console
$ ramune compile -o hello main.ts
compiled: hello
$ ./hello
Hello, Ramune!
```

`hello` holds your bundled code and the whole runtime. Copy it to another machine with the same OS and architecture (on Linux, one with glibc) and run it there: it needs no Ramune, no Node.js and no `node_modules`.

!!! note "What `compile` needs"
    `ramune compile` runs in `ramune-toolchain` (part of every release archive) and builds a Go program, so it needs Go 1.27.1 or later on your `PATH`. The first compile downloads Ramune's Go module into Go's module cache. See [Compile to a single binary](cli/compile.md).

## Embed it in Go

The same engine is a Go library. Create a module and add Ramune to it:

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

	// A Go function that JavaScript can call.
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

Building it needs Go 1.27.1 or later and nothing else: no cgo and no C toolchain. Continue with [Embed a runtime](go/embed.md) and [Call between Go and JavaScript](go/interop.md).

## Serve a Workers-style handler

A Workers-style module exports a default object with a `fetch` method:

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

In another terminal:

```console
$ curl "http://localhost:3000/?name=Ada"
{"hello":"Ada"}
```

`ramune serve` also gives the handler `env.KV`, `env.DB` and `env.SECRETS` (backed by a SQLite file it creates at `.ramune/data.db`) and `ctx.waitUntil`. Use `--port` to listen elsewhere and `--workers N` to run N runtimes in parallel. See [Serve Workers-style handlers](cli/serve.md).

## Next steps

- [Run scripts](cli/run.md): ES modules, CommonJS, npm packages, watch mode and `.env` files.
- [Serve Workers-style handlers](cli/serve.md): KV, SQL, secrets and `ramune.toml`.
- [Embed a runtime](go/embed.md): Ramune as a Go library.
- [Choose a backend](backends.md): when to switch to JavaScriptCore.

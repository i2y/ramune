# Run scripts

`ramune run` runs a JavaScript or TypeScript file the way Node.js runs a main script: TypeScript, ES modules, CommonJS, top-level `await` and npm packages work with no configuration. This page also covers one-off expressions, the REPL, `.env` files and `package.json` scripts.

## Run a file

```console
$ ramune run app.ts
```

`ramune app.ts` does the same: a file name ending in `.js`, `.mjs`, `.ts` or `.tsx` is enough. For a `.cjs` file, write `ramune run app.cjs`.

`.tsx` files compile their JSX for Ramune's terminal UI components; see [Terminal UIs](../apps/tui.md).

!!! note "Name TypeScript entries `.ts` or `.tsx`"
    Ramune removes the types of a `.ts` or `.tsx` entry. A `.cts` entry, or an `.mts` entry without `import` or `export`, keeps its types and fails with a `SyntaxError`. Modules that your entry imports or requires can use any of these extensions.

### Pass arguments to your script

Everything after the file name goes to the script, in `process.argv`:

```ts title="args.ts"
console.log(process.argv.slice(2));
```

```console
$ ramune run args.ts --name Ada -v
[ '--name', 'Ada', '-v' ]
```

!!! tip "Options go before the file"
    `ramune run` reads its own options only up to the file name. `ramune run --watch app.ts` watches the file; `ramune run app.ts --watch` passes `--watch` to your script.

### Read the program from standard input

Use `-` as the file name:

```console
$ echo 'console.log("2 + 2 =", 2 + 2);' | ramune run -
2 + 2 = 4
```

### Exit codes

A program ends as a Node.js program does: `process.on("exit")` handlers run, `process.exitCode` sets the exit status, and an exception nothing catches prints its stack and exits with status 1.

```js title="exit.js"
process.on("exit", (code) => console.log("exiting with", code));
process.exitCode = 3;
```

```console
$ ramune run exit.js
exiting with 3
$ echo $?
3
```

## Use ES modules and CommonJS

Both module systems work, together, without configuration:

```js title="math.cjs"
exports.add = (a, b) => a + b;
```

```js title="main.mjs"
import { add } from "./math.cjs";
import config from "./config.json" with { type: "json" };
import { greet } from "./greet.ts";

console.log(add(2, 3), config.name, greet("ESM"));
```

```js title="legacy.js"
const { add } = require("./math.cjs");
const { greet } = require("./greet.ts");

console.log(add(1, 1), greet("CommonJS"));
```

```console
$ ramune run main.mjs
5 demo Hello, ESM!
$ ramune run legacy.js
2 Hello, CommonJS!
```

(`greet.ts` is the one from the [Quick start](../quickstart.md), and `config.json` is `{ "name": "demo" }`.)

What decides the module system:

- **ES module:** a `.mjs` file, a file under a `package.json` with `"type": "module"`, or a file that uses `import`, `export` or `import.meta`.
- **CommonJS:** a `.cjs` file, or any other file.

An ES module can import the named exports of a CommonJS module (found the way Node.js finds them), and `require()` loads TypeScript files. Module resolution follows Node.js v26.14.0, including the `exports` and `imports` fields of `package.json`. See [Node.js compatibility](../reference/node.md).

### Use top-level await

```ts title="tla.ts"
const res = await fetch("data:text/plain,hello");
console.log(await res.text());
```

```console
$ ramune run tla.ts
hello
```

## Run the package.json entry

With no file name, `ramune run` runs your project's entry point:

```json title="package.json"
{
  "name": "demo",
  "type": "module",
  "main": "src/index.ts"
}
```

```console
$ ramune run
entry: src/index.ts
```

It takes the first of these that exists:

1. `main` in `package.json`.
2. The last word of `scripts.start` (so `"start": "ramune run server.ts"` runs `server.ts`).
3. `index.ts`, `index.js`, `main.ts`, `main.js` in the current directory (also when there is no `package.json`).

It also loads the packages that `dependencies` lists, as [`-p`](#add-npm-packages-with--p) does.

## Run package.json scripts

When the name you pass is not a file (and has no `/`), `ramune run` looks for it in `scripts`:

```json title="package.json"
{
  "scripts": {
    "dev": "ramune run --watch src/index.ts",
    "hello": "echo hello from a script"
  }
}
```

```console
$ ramune run hello
hello from a script
$ ramune run hello --and more
hello from a script --and more
```

The script runs through `sh -c` with your terminal's input and output, and extra words are appended to it. It needs `sh` on your `PATH`.

## Add npm packages with -p

`-p` loads an npm package for one run, with no `package.json` and no `node_modules`:

```ts title="app.ts"
import { kebabCase } from "lodash";

console.log(lodash.chunk([1, 2, 3, 4, 5, 6], 2));
console.log(kebabCase("Hello World"));
```

```console
$ ramune run -p lodash@4 app.ts
[ [ 1, 2 ], [ 3, 4 ], [ 5, 6 ] ]
hello-world
```

- Repeat `-p` for more packages: `ramune run -p lodash -p dayjs app.ts`. Add a version or range after `@`.
- Ramune downloads each package from the npm registry (no npm needed), bundles it with esbuild and caches the bundle in `~/.cache/ramune/jsbundles` (`$XDG_CACHE_HOME/ramune/jsbundles` when that is set). Later runs start from the cache.
- Each package becomes a global named after it, with `-` and `/` turned into `_` and a leading `@` dropped (`@scope/my-pkg` becomes `scope_my_pkg`). `require()` and `import` load it by name too.

For a project, add packages to `package.json` and `node_modules` instead: see [Packages and bundles](packages.md).

## Load environment variables from .env

`ramune run` and `ramune serve` read `.env` and `.env.local` from the current directory before your code starts:

```text title=".env"
# shared settings
GREETING=hello
PORT="8080"
```

```ts title="env.ts"
console.log(process.env.GREETING, process.env.PORT);
```

```console
$ ramune run env.ts
hello 8080
$ GREETING=shell ramune run env.ts
shell 8080
```

- A variable that is already set wins: your shell's environment wins over both files, and `.env` wins over `.env.local` (Ramune reads `.env` first).
- `--env-file <file>` reads that file instead of both: `ramune run --env-file .env.production app.ts`. A file it cannot read prints a warning, and the program still runs.
- Each line is `NAME=value`. Lines starting with `#` are comments, and one pair of matching quotes around a value is removed.

## Restart on changes with --watch

```console
$ ramune run --watch hello.ts
version 1
[watch] watching /Users/you/project/hello.ts

[watch] hello.ts changed, restarting...

version 2
[watch] watching /Users/you/project/hello.ts
```

`-w` is the short form. Once the program finishes, Ramune waits for a `.js`, `.ts`, `.tsx`, `.mjs` or `.json` file in the entry's directory to change, then runs it again. Press ++ctrl+c++ to stop.

!!! warning "Watch mode does not restart servers"
    Ramune starts watching only after the program finishes, and a server never finishes. Stop it with ++ctrl+c++ and start it again after you edit it. Files in subdirectories of the entry's directory are not watched.

## Type-check before running with --check

```bash
ramune run --check app.ts
```

`--check` type-checks a `.ts` or `.tsx` entry with the built-in TypeScript 7.0 compiler and runs it only if there are no errors. It needs `ramune-toolchain` (see [The toolchain binary](../install.md#the-toolchain-binary)).

!!! warning "Known issue in 0.24.0"
    The type checker does not load TypeScript's standard library, so it reports errors such as `Cannot find name 'console'` and `Property 'map' does not exist on type '{}'` for correct code, and `--check` then refuses to run it. See [Type-check, format and lint](check-fmt-lint.md#type-check).

## Serve HTTP on several cores with --workers

`--workers N` runs N runtimes in parallel and spreads the requests of a `Ramune.serve()` server across them:

```ts title="server.ts"
Ramune.serve({
  port: 3000,
  fetch(request: Request) {
    return new Response(`hello from ${new URL(request.url).pathname}\n`);
  },
});
```

```console
$ ramune run --workers 4 server.ts
Ramune multi-worker server (4 workers) on :3000
```

Each runtime runs your whole script, so keep per-process state (counters, caches) out of it or in a shared store. `Bun.serve()` works the same way.

!!! warning "Return the Response directly"
    In multi-worker mode, `fetch` must return its `Response` synchronously, and only text bodies come through. An `async fetch` (or one that returns a Promise) answers `{}`. For async handlers on several cores, write a Workers-style module and use [`ramune serve --workers N`](serve.md).

Without `--workers`, `Ramune.serve()` runs on one runtime and async handlers work as usual.

## Set a location with --location

`--location` gives the program a `globalThis.location`. Relative `fetch()` and `Request` URLs resolve against it, and its origin is the origin of `blob:` URLs:

```ts title="loc.ts"
console.log(location.href, location.origin);
console.log(new Request("api/items").url);
```

```console
$ ramune run --location https://example.com/app/ loc.ts
https://example.com/app/ https://example.com
https://example.com/app/api/items
```

Without `--location`, `globalThis.location` is `undefined`, as in Node.js. `ramune repl` takes `--location` too.

## Evaluate an expression

```console
$ ramune eval "1 + 2"
3
$ ramune eval "require('crypto').randomUUID()"
98b2fa54-74f6-4df3-98f1-f5c2979b5f5c
$ ramune eval "const x: number = 42; x"
42
$ ramune eval "fetch('data:,hi').then((r) => r.text())"
hi
```

`ramune eval` takes TypeScript, runs one or more statements, and prints the value of the last one as a string. It waits for a Promise and prints its value. It prints nothing for `undefined` and `null`.

- Objects print as `[object Object]`, so wrap them: `ramune eval "JSON.stringify({ a: 1 })"`.
- `await` is not allowed; end with a Promise instead, as in the `fetch` example.
- `require()` and Node.js modules work, resolved from the current directory.

## Use the REPL

```bash
ramune repl
```

Type JavaScript or TypeScript at the `ramune>` prompt and see each result. The REPL has:

- History (++up++ and ++down++), kept in `~/.ramune_history`.
- ++tab++ completion of global names.
- `.help` for help, `.clear` to start over with a fresh runtime, and `.exit` or ++ctrl+d++ to quit.

The REPL loads the packages that `dependencies` in `./package.json` lists, so after `ramune add lodash` you can call `lodash.chunk([1, 2, 3, 4, 5, 6], 2)` right away. Pass `-p <package>` to load others instead.

## Run code you don't trust

`ramune run --sandbox` denies file, network, environment and process access unless you allow it, and `ramune run --docker` runs the script in a container. See [Sandbox untrusted code](sandbox.md).

## Next steps

- [Test](test.md): run your tests with `ramune test`.
- [Packages and bundles](packages.md): `package.json`, `node_modules` and `ramune build`.
- [Serve Workers-style handlers](serve.md): HTTP handlers with KV, SQL and secrets.
- [Node.js compatibility](../reference/node.md): which Node.js modules and APIs work.

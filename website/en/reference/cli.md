# CLI commands

The `ramune` command runs JavaScript and TypeScript, serves Workers-style modules, checks and formats code, builds binaries, and manages npm dependencies. This reference lists every command and every flag the current source defines.

## How command-line parsing works

Ramune's commands use Go's `flag` package:

- `-flag` and `--flag` are equivalent.
- A non-boolean flag accepts `--flag=value` or `--flag value`.
- A boolean flag accepts `--flag` or `--flag=true`, not `--flag true`.
- Flags may come before or after file names, packages, or patterns, except on `ramune run` and `ramune <file>`, which read flags only up to the file name and pass the rest to the script. `--` ends the flags.

`check`, `fmt`, `lint`, `compile`, `transpile`, and `typegen` are handed from `ramune` to the companion `ramune-toolchain` binary. Keep that binary next to `ramune` or on `PATH`; otherwise these commands cannot start.

## Run code

### ramune run

```text
ramune run [options] [file] [script arguments...]
ramune [file]
```

Runs a JavaScript or TypeScript file. The direct-file shorthand recognizes `.js`, `.mjs`, `.ts`, and `.tsx`. Use `-` as the file to read the program from standard input.

With no file, `run` looks for `package.json`: first its `main` field, then `scripts.start`, then `index.ts`, `index.js`, `main.ts`, or `main.js`. It also makes the package's dependencies available. If the first argument is not an existing file and contains no path separator, `run` looks it up in `package.json` `scripts` instead (see [package.json scripts](#packagejson-scripts)).

TypeScript is transpiled before execution, and ES modules load through the module loader, as Node.js loads them, without bundling. Node.js compatibility, `fetch`, the Docker module, and `Ramune.tui` are installed in the runtime.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-p` | package spec | none | npm package to include. Repeatable. |
| `-w` | boolean | `false` | Watch for file changes and restart. |
| `--watch` | boolean | `false` | Same as `-w`. |
| `--check` | boolean | `false` | Type-check TypeScript with tsgo before running. |
| `--workers` | integer | `0` | Number of parallel workers for `Ramune.serve()`. A value greater than zero uses a runtime pool. |
| `--sandbox` | boolean | `false` | Deny all permissions by default. |
| `--docker` | boolean | `false` | Run the script in a Docker container sandbox. Requires a script file. |
| `--docker-image` | string | `ubuntu:24.04` | Docker image for the sandbox. |
| `--docker-network` | string | empty | Docker network for the sandbox. |
| `--docker-memory` | integer | `0` | Memory limit in MB for the sandbox. |
| `--docker-no-network` | boolean | `false` | Disable networking in the sandbox. |
| `--allow-read` | string | empty | With `--sandbox`, allow file reads. Use `true` for all paths or a comma-separated list of paths. |
| `--allow-write` | string | empty | With `--sandbox`, allow file writes. Use `true` for all paths or a comma-separated list of paths. |
| `--allow-net` | string | empty | With `--sandbox`, allow network access. Use `true` for all hosts or a comma-separated list of hosts. |
| `--allow-env` | string | empty | With `--sandbox`, allow environment access. Use `true` for all variables or a comma-separated list of names. |
| `--allow-run` | string | empty | With `--sandbox`, allow subprocess execution. Use `true` for all commands or a comma-separated list of commands. |
| `--env-file` | string | empty | Load environment variables from this file instead of the default `.env` and `.env.local` files. |
| `--location` | URL string | empty | Set the absolute `http` or `https` URL of `globalThis.location`; relative `fetch()` URLs resolve against it, and its origin is used for `blob:` URLs. |

!!! warning "Permission flags need `--sandbox`"
    The `--allow-*` flags only change a permission set when `--sandbox` creates one. The value `true` means unrestricted access for that permission. A comma-separated value restricts access to the listed paths, hosts, variables, or commands. Because these are string flags, write the value as `--allow-read=true` or `--allow-read=/tmp,/var/data`.

```bash
ramune run --check -p lodash app.ts
ramune run --sandbox --allow-read=/tmp --workers 4 server.ts
echo 'console.log("stdin")' | ramune run -
```

### ramune serve

```text
ramune serve [options] <entry.ts>
```

Serves a Workers-style ES module. The entry must export a default object with a `fetch` handler, for example `export default { fetch }`. The command starts one or more independent JavaScript VMs and dispatches HTTP requests to them round-robin.

Unless `--no-config` is set, `serve` reads `ramune.toml` for dependencies, permissions, and named KV namespaces. Dependencies from `-p` and the TOML file are merged and deduplicated. By default, `env.DB` and `env.KV` are backed by SQLite at `.ramune/data.db`, and `env.SECRETS` exposes process environment variables with the `RAMUNE_SECRET_` prefix.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-p` | package spec | none | npm package to include. Repeatable and merged with `ramune.toml`. |
| `--port` | integer | `3000` | Listening port. |
| `--workers` | integer | `1` | Number of parallel JavaScript VMs, round-robined. Values below 1 become 1. |
| `--sqlite` | path | empty | SQLite database for `env.DB` and `env.KV`. Empty means `.ramune/data.db` when SQLite is enabled. |
| `--no-sqlite` | boolean | `false` | Disable `env.DB` and `env.KV` entirely. |
| `--config` | path | `ramune.toml` | Path to the TOML configuration file. |
| `--no-config` | boolean | `false` | Skip loading `ramune.toml`. |
| `--secrets-prefix` | string | empty | Prefix for variables in `env.SECRETS`. Empty means `RAMUNE_SECRET_`. |
| `--wait-until-timeout` | duration | `30s` | Timeout for promises passed to `ctx.waitUntil`. Use `0` to wait indefinitely. |
| `--error-stacks` | boolean | `false` | Answer a fetch handler's uncaught exception with the error and its stack in the 500 response, for development. Without it the body is `Internal Server Error`, and the stack goes to standard error. |
| `--env-file` | string | empty | Load environment variables from this file instead of `.env` and `.env.local`. |
| `--sandbox` | boolean | `false` | Deny all permissions by default. |
| `--allow-read` | string | empty | With sandboxed or TOML permissions, allow file reads. Use `true` for all paths or a comma-separated list. |
| `--allow-write` | string | empty | With sandboxed or TOML permissions, allow file writes. Use `true` for all paths or a comma-separated list. |
| `--allow-net` | string | empty | With sandboxed or TOML permissions, allow network access. Use `true` for all hosts or a comma-separated list. |
| `--allow-env` | string | empty | With sandboxed or TOML permissions, allow environment access. Use `true` for all variables or a comma-separated list. |
| `--allow-run` | string | empty | With sandboxed or TOML permissions, allow subprocess execution. Use `true` for all commands or a comma-separated list. |

```bash
ramune serve --port 8080 worker.ts
ramune serve --workers 4 --sqlite :memory: worker.ts
```

### ramune eval

```text
ramune eval <expression>
```

Evaluates JavaScript or TypeScript code and prints the result when it is neither `undefined` nor `null`. Arguments are joined with spaces, TypeScript type syntax is stripped, `import()` resolves from the current directory, and the expression is evaluated asynchronously.

```bash
ramune eval "1 + 2"
ramune eval "const x: number = 42; x"
```

### ramune repl

```text
ramune repl [options]
```

Starts an interactive JavaScript and TypeScript REPL with history, tab completion, colors, multiline input, and package loading. When no `-p` flag is given, dependencies from the current `package.json` are loaded automatically.

Inside the REPL, `.help` shows commands, `.clear` resets the runtime context, and `.exit` or Ctrl+D quits.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-p` | package spec | none | npm package to include. Repeatable. |
| `--location` | URL string | empty | Set the absolute `http` or `https` URL of `globalThis.location`; relative `fetch()` URLs resolve against it, and its origin is used for `blob:` URLs. |

```bash
ramune repl
ramune repl -p lodash --location https://example.com/app/
```

## Develop

### ramune test

```text
ramune test [options] [pattern]
```

Finds and runs test files below `pattern` (`.` by default), skipping `node_modules`. File names ending in `.test`, `_test`, `.spec`, or `_spec` followed by `.js`, `.ts`, or `.tsx` are included. The runner provides `describe`, `test`, `it`, `expect`, lifecycle hooks, `jest.fn()`, and `jest.spyOn()`, waits for async tests, and reports passed, failed, skipped, and todo tests. See [Test](../cli/test.md).

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-p` | package spec | none | npm package to include in each test runtime. Repeatable. |
| `--timeout` | milliseconds | `5000` | Default time limit of each test and hook. `0` means none. |

```ts title="math.test.ts"
describe("math", () => {
  test("addition", () => {
    expect(1 + 2).toBe(3);
  });
});
```

```bash
ramune test
ramune test -p dayjs ./src
```

### ramune bench

```text
ramune bench [options] [pattern]
```

Finds and runs benchmark files below `pattern` (`.` by default), skipping `node_modules`. File names ending in `.bench.js` or `.bench.ts` are included. The global `bench(name, fn, options)` function runs a warmup and then reports operations per second, nanoseconds per operation, iterations, and elapsed milliseconds. The default options are 100 warmup iterations and 1000 measured iterations.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-p` | package spec | none | npm package to include in each benchmark runtime. Repeatable. |

```js title="json.bench.js"
bench("JSON round trip", () => {
  JSON.stringify({ value: 1 });
}, { iterations: 1000, warmup: 100 });
```

```bash
ramune bench
ramune bench ./bench
```

### ramune check

```text
ramune check [file-or-directory...]
```

Type-checks TypeScript files with the bundled tsgo compiler. With no argument it checks `.`; directories are walked recursively while skipping `node_modules`. Only `.ts` and `.tsx` files are collected. Checking uses strict mode and Ramune's TUI JSX factory settings. `ramune` dispatches this command to `ramune-toolchain`.

This command defines no flags.

```bash
ramune check app.ts
ramune check src/
```

### ramune fmt

```text
ramune fmt [options] [file-or-directory...]
```

Formats JavaScript and TypeScript files with typescript-go's formatter. With no argument it formats `.`; directories are walked recursively while skipping `node_modules`. The collected extensions are `.js`, `.jsx`, `.ts`, `.tsx`, `.mjs`, `.mts`, `.cjs`, and `.cts`. `ramune` dispatches this command to `ramune-toolchain`.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `--check` | boolean | `false` | Check formatting without writing changes. Unformatted files are listed and the command fails if any are found. |

```bash
ramune fmt .
ramune fmt --check src/
```

### ramune lint

```text
ramune lint [options] [file-or-directory-or-glob...]
```

Lints JavaScript and TypeScript with rslint. With no input it uses the current directory. It reads rslint's flat config (`rslint.config.ts`, `.js`, `.mjs`, or `.mts`) and evaluates it in Ramune's runtime; without a config, the recommended JavaScript and TypeScript presets apply. Only errors fail the run. `ramune` dispatches this command to `ramune-toolchain`.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `--fix` | boolean | `false` | Automatically fix lint issues. |
| `--init` | boolean | `false` | Create `rslint.config.ts`, or migrate `rslint.json` to it, then exit. |

```bash
ramune lint .
ramune lint --fix src/
```

## Build and ship

### ramune build

```text
ramune build [options] <file...>
```

Bundles or transforms entry files with esbuild. When neither `--outdir` nor `--outfile` is given, output goes to `dist`. If both are given, `--outdir` wins.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `--outdir` | path | empty | Output directory. Empty means `dist` when `--outfile` is also empty. |
| `--outfile` | path | empty | Output file for a single entry. |
| `--format` | string | empty | Output format: `esm`, `cjs`, or `iife`. Empty leaves esbuild's default. |
| `--platform` | string | `browser` | Target platform: `browser` or `node`. |
| `--minify` | boolean | `false` | Minify syntax, whitespace, and identifiers. |
| `--bundle` | boolean | `false` | Bundle dependencies. |
| `--sourcemap` | boolean | `false` | Generate a linked source map. |

```bash
ramune build --outdir=dist --bundle --minify app.ts
ramune build --format=esm --platform=node --outfile=dist/server.js server.ts
```

### ramune compile

```text
ramune compile [options] <file>
```

Compiles a JavaScript or TypeScript program into a standalone Go binary. The source is bundled, embedded with `go:embed`, and run by Ramune when the binary starts. Native extraction and TypeScript-to-Go extension modules are optional. `ramune` dispatches this command to `ramune-toolchain`.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-o` | path | empty | Output binary name. Empty means the entry file's base name without its extension; for `wasm-wasi`, the same name plus `.wasm`. |
| `--minify` | boolean | `false` | Minify the bundled JavaScript. |
| `--http` | boolean | `false` | Accepted for compatibility. The generated binary's event loop already runs as long as a server such as `Ramune.serve` does. |
| `--hybrid` | boolean | `false` | Extract type-confirmed TypeScript functions to native Go. Unextracted code remains on the JavaScript runtime. |
| `--hybrid-report` | boolean | `false` | Print the hybrid picker's extraction report to stderr. Implies `--hybrid`. |
| `--native` | TypeScript file | none | Transpile a TypeScript file as a native extension. Repeatable; the result is available as `require("native:<name>")`. |
| `--tags` | comma-separated strings | empty | Go build tags for the embedded runtime, for example `jsc` for JavaScriptCore. `nowebview` is added by default; including `webview` removes `nowebview`. |
| `--hybrid-backend` | string | empty | Backend used for emitted hybrid Go: `go` or `tinygo`. Empty means `go`. |
| `--target` | string | empty | Build target. Empty means a native binary with the JavaScript runtime. `wasm-wasi` builds a standalone TinyGo WASI module of picker-extracted Go, implies `--hybrid` and the TinyGo hybrid backend, and requires `tinygo` on `PATH`. |

```bash
ramune compile -o myserver --minify server.ts
ramune compile --hybrid --hybrid-report -o myapp app.ts
ramune compile --target wasm-wasi -o app.wasm app.ts
```

For more detail, see [Compile to a single binary](../cli/compile.md), [Hybrid AOT](../aot/hybrid.md), [Native extension modules](../aot/native-modules.md), and [Standalone WASM](../aot/wasm.md).

### ramune transpile

```text
ramune transpile [options] <files...>
```

Transpiles TypeScript source files to Go. With one file it writes a single-file output; with several files it writes a Go project. If the current directory has `node_modules`, the project path includes npm package handling. `--compile` then runs `go mod tidy` and `go build`. `ramune` dispatches this command to `ramune-toolchain`.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-o` | path | empty | Output directory, or the binary name with `--compile`. Empty means `.` without `--compile`, or the module name with `--compile`. |
| `--module` | string | empty | Go module name. Empty means the first entry file's base name without its extension. |
| `--compile` | boolean | `false` | Compile the generated Go project to a binary after transpilation. |

```bash
ramune transpile -o out/ main.ts
ramune transpile --compile -o myapp main.ts utils.ts
```

### ramune typegen

```text
ramune typegen [options] <go-package...>
```

Generate TypeScript declarations for Go packages used through `go:` imports in transpiled TypeScript. `ramune` dispatches this command to `ramune-toolchain`.

| Flag | Argument | Default | Meaning |
|------|----------|---------|---------|
| `-o` | path | `go.d.ts` | Output `.d.ts` file. |

```bash
ramune typegen -o go.d.ts go:fmt go:strings
```

### ramune setup-jit

```text
ramune setup-jit
```

Signs the installed `ramune` binary with JavaScriptCore's JIT entitlements on macOS. It is needed only for a binary built with `-tags jsc`. On Linux the JIT is enabled by default, and on Ekuma there is no JIT, so the command prints that no setup is needed in those cases.

```bash
ramune setup-jit
```

See the install guide for the installation flow.

## Packages

### ramune init

```text
ramune init
```

Creates `package.json` in the current directory: the directory's name as `npm init` makes a package name of it, version `1.0.0`, `main` set to `index.ts`, `type` set to `module`, and an empty `dependencies` object. The command fails if `package.json` already exists.

```bash
ramune init
```

### ramune add

```text
ramune add [-D|-O|-P] [-E] <package> [package...]
```

Adds npm packages to `package.json` and installs them, as `npm install <package>` does. A package can name a version, a range, a tag or an alias, such as `lodash@4`, `react@next` or `string-width-cjs@npm:string-width@4`. Ramune picks the version npm would pick and saves `^version`, or the range given when `^version` is not inside it. Without a `package.json`, it creates one.

| Flag | Meaning |
|------|---------|
| `-D`, `-d`, `--dev`, `--save-dev` | Save to `devDependencies`. |
| `-O`, `--optional`, `--save-optional` | Save to `optionalDependencies`. |
| `-P`, `--save-prod` | Save to `dependencies`. |
| `-E`, `--exact`, `--save-exact` | Save the version without `^`. |

Without a save flag, a package already in `devDependencies` or `optionalDependencies` stays there; any other goes to `dependencies`.

```bash
ramune add lodash dayjs
ramune add -D typescript
```

### ramune remove

```text
ramune remove <package> [package...]
```

Removes packages from every dependency object of `package.json`, then installs, which removes them from `node_modules` with the packages only they needed and updates `ramune.lock`.

This command defines no flags.

```bash
ramune remove lodash
```

### ramune install

```text
ramune install [-D|-O|-P] [-E] [package...]
```

Installs the dependencies of `package.json` into `node_modules` in npm's layout, applying its `overrides` as npm does, keeping the versions `ramune.lock` records while they still meet `package.json`, resolving the rest against the registries npm's configuration names (`.npmrc` files and `npm_config_*` variables, with their credentials, certificates and proxies), removing packages the tree no longer has, and writing `ramune.lock` in the form of the `packages` of npm's `package-lock.json`. Package scripts never run. With packages, it is `ramune add`. `ramune i` is the same command.

```bash
ramune install
```

### ramune x

```text
ramune x <command|package[@version]> [args...]
```

Runs a package's executable, as `npx` does. A bare name is first a bin of `./package.json` or a command of `node_modules/.bin` in the current directory or above it; then an installed package that meets the version asked for; otherwise the package is installed into `~/.cache/ramune/x` (`$XDG_CACHE_HOME/ramune/x`), where a version or range keeps its first install and a bare name or tag is looked up again on each run. The executable is the package's only bin, or the one named after the package. JavaScript runs in Ramune with `process.argv` set as for `ramune run`; another file runs as a process. Install scripts do not run.

This command defines no flags.

```bash
ramune x cowsay hello
ramune x tsc --noEmit
```

## Other commands

### ramune skills

```text
ramune skills install
```

Installs Ramune's Agent Skill for AI agents. It writes the bundled `SKILL.md` to both `~/.agents/skills/ramune/SKILL.md` and `.claude/skills/ramune/SKILL.md`.

```bash
ramune skills install
```

### ramune version

```text
ramune version
ramune --version
ramune -v
```

Prints the Ramune logo, version, and active backend (`Ekuma` or `JavaScriptCore`).

```bash
ramune version
```

### ramune help

```text
ramune help
ramune --help
ramune -h
```

Prints the top-level command summary and common run options.

```bash
ramune help
```

## Environment variables and `.env` files

`ramune run` and `ramune serve` load `.env` and then `.env.local` by default. `--env-file` replaces both with one chosen file. Lines have the form `KEY=value`, blank lines and lines starting with `#` are ignored, and matching single or double quotes are stripped from values. A variable that already exists is not overwritten: process environment variables win, and because `.env` is loaded first, a variable there wins over the same variable in `.env.local`.

The CLI and its companion toolchain also read these names or prefixes:

| Name | Read by | Meaning |
|------|---------|---------|
| `HOME` | `ramune repl` | Locates the REPL history file as `$HOME/.ramune_history`. |
| `GOPATH` | `ramune setup-jit` | Fallback location for the installed binary when `ramune` is not on `PATH`; if empty, the fallback is the user's `go/bin/ramune`. |
| `RAMUNE_EXECUTABLE` | `ramune-toolchain lint` | Path to the `ramune` binary used to evaluate JavaScript or TypeScript rslint configs. `ramune` sets this automatically when it dispatches to the toolchain. |
| `RAMUNE_SECRET_*` | `ramune serve` | Variables with this prefix are exposed in `env.SECRETS`. Use `--secrets-prefix` to choose another prefix. |
| `NODE_PATH` | Node-compatible module resolution | One of the locations used by Node's CommonJS resolution rules for `require` and `require.resolve`. |
| `FORCE_COLOR` | `console`, `ramune test` | Colors output even when it does not go to a terminal: empty, `1` or `true` for 16 colors, `2` for 256, `3` for 16 million. Any other value turns colors off. |
| `NO_COLOR`, `NODE_DISABLE_COLORS` | `console`, `ramune test` | A non-empty value turns colors off, unless `FORCE_COLOR` is set. |
| `TERM` | `console`, `ramune test` | `dumb` turns colors off. Otherwise it gives the terminal's color depth as in Node.js, together with `COLORTERM`, `TERM_PROGRAM`, `TMUX` and the variables of CI services; output is colored only on a terminal with more than two colors. |

## package.json scripts

`ramune run` can use `package.json` in two ways:

1. With no file, it chooses the package entry point: `main`, then `scripts.start`, then `index.ts`, `index.js`, `main.ts`, or `main.js`.
2. With a bare name that is not an existing file, it runs the script of that name through `sh -c`.

```json title="package.json"
{
  "main": "index.ts",
  "type": "module",
  "scripts": {
    "dev": "ramune run -w server.ts",
    "build": "ramune build --bundle --minify app.ts"
  }
}
```

```bash
ramune run         # runs the package entry point
ramune run dev     # runs scripts.dev
ramune run build   # runs scripts.build
```

Additional arguments after the script name are appended to the script command. If the name is an existing file, the file itself is run instead.

## Next steps

- [Run scripts](../cli/run.md) for a task-oriented running guide.
- [Test](../cli/test.md), [Type-check, format and lint](../cli/check-fmt-lint.md), and [Packages and bundles](../cli/packages.md) for deeper workflows.
- [Compile to a single binary](../cli/compile.md) for deployment.
- [Node.js compatibility](node.md), [Web platform APIs](web.md), and [Ramune and Bun APIs](bun.md) for the runtime surface these commands expose.

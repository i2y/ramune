# Type-check, format and lint

Ramune ships a TypeScript type checker and formatter ([typescript-go](https://github.com/microsoft/typescript-go), the compiler of TypeScript 7.0) and a linter ([rslint](https://github.com/web-infra-dev/rslint)). You get `check`, `fmt` and `lint` with no npm packages and no configuration, and each one exits with status 1 when it finds a problem, ready for CI.

!!! note "These commands run in `ramune-toolchain`"
    `ramune` hands `check`, `fmt` and `lint` to `ramune-toolchain`, the second binary of every release archive. Keep it next to `ramune` or on your `PATH`; see [The toolchain binary](../install.md#the-toolchain-binary). `ramune lint` also needs `ramune` itself, which evaluates your lint config.

## Type-check

```bash
ramune check app.ts            # check files
ramune check src/              # check every .ts and .tsx file under src/
ramune check                   # check the current directory
ramune run --check app.ts      # check, then run if there are no errors
```

```ts title="bad.ts"
const count: number = "three";
```

```console
$ ramune check bad.ts
/Users/you/project/bad.ts(1,7): error TS2322: Type 'string' is not assignable to type 'number'.
$ ramune check ok.ts
✓ 1 file(s) checked, no errors
```

- `ramune check` type-checks `.ts` and `.tsx` files, skipping `node_modules`, with TypeScript 7.0 (typescript-go pinned at `typescript/v7.0.2`).
- It always uses strict mode and compiles `.tsx` JSX for Ramune's [terminal UI components](../apps/tui.md). It does not read `tsconfig.json`.
- Errors go to standard error as `file(line,column): error TScode: message`, and the exit status is 1.

!!! warning "Known issue in 0.24.0"
    The checker does not load TypeScript's standard library. Every use of a built-in, such as `console`, `Promise`, `Map` or an array method, is reported as an error, so correct code fails:

    ```ts title="app.ts"
    const names: string[] = ["a", "b"];
    console.log(names.map((n) => n.toUpperCase()));
    ```

    ```console
    $ ramune check app.ts
    /Users/you/project/app.ts(2,1): error TS2584: Cannot find name 'console'. Do you need to change your target library? Try changing the 'lib' compiler option to include 'dom'.
    /Users/you/project/app.ts(2,19): error TS2339: Property 'map' does not exist on type '{}'.
    /Users/you/project/app.ts(2,24): error TS7006: Parameter 'n' implicitly has an 'any' type.
    ```

    Until this is fixed, treat errors about built-in names as false alarms, and keep `--check` out of `ramune run` commands, since it stops the run on any error.

## Format

```bash
ramune fmt .                   # format every JS/TS file under the current directory
ramune fmt src/app.ts          # format one file
ramune fmt --check .           # only report files that need formatting (CI)
```

Given this file:

```ts title="app.ts"
const greeting:string="hello"
function   shout(s:string){return s.toUpperCase()+"!"}
console.log( shout(greeting) )
```

```console
$ ramune fmt --check app.ts
app.ts
$ ramune fmt app.ts
✓ 1 file(s) formatted
$ cat app.ts
const greeting: string = "hello"
function shout(s: string) { return s.toUpperCase() + "!" }
console.log(shout(greeting))
```

- `ramune fmt` formats `.js`, `.jsx`, `.ts`, `.tsx`, `.mjs`, `.mts`, `.cjs` and `.cts` files in place, skipping `node_modules`.
- It uses typescript-go's formatter with its default settings: it fixes spacing and indents with 4 spaces. It keeps your quotes, semicolons and line breaks, and it has no options.
- `--check` lists the files that need formatting and exits with status 1, or prints `✓ N file(s) already formatted`.

## Lint

```bash
ramune lint                    # lint the current directory
ramune lint src/ app.ts        # lint some files and directories
ramune lint --fix .            # fix what can be fixed automatically
```

```ts title="app.ts"
let unused = 1;
const value: any = JSON.parse("{}");
debugger;
if (value == null) {
  console.log("empty");
}
```

```console
$ ramune lint app.ts
/Users/you/project/app.ts(1,5): 'unused' is assigned a value but never used. Allowed unused vars must match /^_/u. [@typescript-eslint/no-unused-vars] error
/Users/you/project/app.ts(1,5): 'unused' is never reassigned. Use 'const' instead. [prefer-const] error
/Users/you/project/app.ts(2,14): Unexpected any. Specify a different type. [@typescript-eslint/no-explicit-any] error
/Users/you/project/app.ts(3,1): Unexpected 'debugger' statement. [no-debugger] error
```

Without a config file, rslint's recommended JavaScript and TypeScript rules apply. As in rslint, only errors fail the run: warnings are printed, and the exit status stays 0. With no issues, `ramune lint` prints `✓ N file(s) linted, no issues`.

### Fix issues automatically

```console
$ ramune lint --fix app.ts
/Users/you/project/app.ts(1,7): 'unused' is assigned a value but never used. Allowed unused vars must match /^_/u. [@typescript-eslint/no-unused-vars] error
/Users/you/project/app.ts(2,14): Unexpected any. Specify a different type. [@typescript-eslint/no-explicit-any] error
/Users/you/project/app.ts(3,1): Unexpected 'debugger' statement. [no-debugger] error
✓ fixed 1 issue(s)
```

`--fix` rewrites the files (here `let` became `const`) and prints what is left.

### Configure the rules

`ramune lint` reads rslint's flat config, `rslint.config.ts` (or `.js`, `.mjs`, `.mts`), as the `rslint` CLI does:

```ts title="rslint.config.ts"
import { defineConfig, globalIgnores, js, ts } from '@rslint/core';

export default defineConfig([
  globalIgnores(['dist/**']),
  js.configs.recommended,
  ts.configs.recommended,
  { rules: { 'no-console': 'warn' } },
]);
```

```console
$ ramune lint
/Users/you/project/app.ts(2,1): Unexpected console statement. [no-console] warning
```

`@rslint/core` is built into Ramune, in the version that matches its rslint, so you install nothing. It provides `defineConfig`, `globalIgnores`, `globals` and the presets `js`, `ts`, `importPlugin`, `jestPlugin`, `jsxA11yPlugin`, `nodePlugin`, `promisePlugin`, `reactHooksPlugin`, `reactPlugin`, `rstestPlugin` and `unicornPlugin`. Ramune evaluates the config in its own runtime. Add `@rslint/core` as a dev dependency only if your editor should type-check the config.

ESLint plugins (the object form of `plugins`) are not supported.

### Create a config

```console
$ ramune lint --init
Created rslint.config.ts with TypeScript recommended config.
```

`--init` writes a starter config in the current directory:

- `rslint.config.ts` with the JavaScript and TypeScript presets when there is a `tsconfig.json`;
- otherwise the JavaScript preset only, in `rslint.config.js` under a `package.json` with `"type": "module"`, or in `rslint.config.mjs`.

It converts an existing `rslint.json` or `rslint.jsonc`, which `ramune lint` no longer reads, and stops if a config file already exists.

## Run them in CI

```bash
ramune fmt --check .
ramune lint .
ramune test
```

Each command exits with status 1 when it finds a problem.

## Next steps

- [Test](test.md): the built-in test runner.
- [Run scripts](run.md): run what you checked.
- [Compile to a single binary](compile.md): ship it.

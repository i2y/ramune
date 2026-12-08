# Packages and bundles

Ramune installs npm packages straight from the npm registry into `node_modules`, with a lock file, so you need no npm, pnpm or Bun. `ramune build` bundles your code for the browser or for Node.js with the built-in esbuild.

## Start a project

```console
$ mkdir my-app && cd my-app
$ ramune init
Created package.json
$ cat package.json
{
  "dependencies": {},
  "main": "index.ts",
  "name": "my-app",
  "type": "module",
  "version": "1.0.0"
}
```

The package is named after the directory, its entry point is `index.ts` (what [`ramune run`](run.md#run-the-packagejson-entry) runs with no file name), and it is an ES module package. `ramune init` stops if a `package.json` already exists.

## Add packages

```bash
ramune add hono zod              # add dependencies
ramune add lodash@4              # a version or range
ramune add -d @types/node        # add to devDependencies
```

For each package, `ramune add` picks the highest version that matches the range you give, or the version the registry tags `latest` when you give none (other tags, such as `next`, work too). It prints the version as `+ name@version`, records `^version` in `package.json` (creating the file if needed), and then installs, as `ramune install` does.

Then import the package as usual:

```ts title="index.ts"
import { Hono } from "hono";
```

## Install packages

```bash
ramune install
```

`ramune install` installs the `dependencies` and `devDependencies` of `package.json` into `node_modules`:

- With no `ramune.lock`, it prints `Resolving packages...`, resolves every package and its dependencies against the npm registry, installs them, and writes `ramune.lock`.
- With a `ramune.lock`, it prints `Installing from ramune.lock...` and installs exactly the versions it lists, without resolving again.

It prints `Done` at the end, or `No dependencies to install` when `package.json` lists none.

??? info "How packages are installed"
    - Downloads run in parallel, and each tarball is checked against the registry's SHA-512 integrity hash before it is unpacked. A package already in `node_modules` is skipped.
    - `node_modules` is flat: each package name gets one version.
    - Package scripts (`preinstall`, `postinstall` and the like) never run. Packages that need a native addon (`.node` files), such as `bcrypt`, `sharp` or `better-sqlite3`, do not work in Ramune anyway; use pure JavaScript alternatives.
    - Optional dependencies that fail to resolve or download (for example, ones built for another platform) are skipped.
    - Ramune talks to the public registry, `https://registry.npmjs.org`. Other registries and `.npmrc` settings are not used.

## Remove packages

```console
$ ramune remove lodash
- lodash
```

`ramune remove` deletes the package from `dependencies` and `devDependencies`, deletes `node_modules/lodash`, and drops it from `ramune.lock`. Packages that only it depended on stay in `node_modules`.

`ramune add` and `ramune remove` rewrite `package.json` with two-space indentation and its keys in alphabetical order.

## Keep installs reproducible with ramune.lock

`ramune.lock` records the exact version, tarball URL and integrity hash of every installed package. It is JSON:

```json title="ramune.lock"
{
  "version": 1,
  "packages": {
    "hono@4.12.14": {
      "name": "hono",
      "version": "4.12.14",
      "integrity": "sha512-am5zfg3yu6sqn5yjKBNqhnTX7Cv+m00ox+7jbaKkrLMRJ4rAdldd1xPd/JzbBWspqaQv6RSTrgFN95EsfhC+7w==",
      "tarball": "https://registry.npmjs.org/hono/-/hono-4.12.14.tgz"
    }
  }
}
```

Commit it, so every machine and CI run installs the same versions.

!!! warning "Known issue in 0.24.0: resolve again after adding a package"
    Once `ramune.lock` exists, `ramune install` installs only what it lists, and `ramune add` does not add the new package to it, so the new package is not installed. After you add a package (with `ramune add` or by editing `package.json`), delete `ramune.lock` and run `ramune install`: it resolves every package again and writes a new lock file.

## Use a package without installing it

For a quick script, `-p` loads a package for one run, with no `package.json` and no `node_modules`:

```bash
ramune run -p lodash -p dayjs app.ts
```

See [Add npm packages with -p](run.md#add-npm-packages-with--p). `ramune serve`, `ramune test` and `ramune repl` take `-p` too, and a Workers project can list its packages in [`ramune.toml`](serve.md#configure-with-ramunetoml).

## Bundle with ramune build

`ramune build` runs [esbuild](https://esbuild.github.io/) on your entry files:

```console
$ ramune build --bundle --minify --outdir=dist main.ts

  dist/main.js  72b

⚡ Done in 2ms
$ cat dist/main.js
(()=>{function e(r){return`Hello, ${r}!`}console.log(e("Ramune"));})();
```

(`main.ts` and `greet.ts` are the files of the [Quick start](../quickstart.md).)

| Option | What it does |
|---|---|
| `--bundle` | Inlines imported files and packages into the output. Without it, each entry is only transformed (TypeScript to JavaScript). |
| `--minify` | Minifies syntax, whitespace and identifiers. |
| `--outdir=<dir>` | Writes the output into this directory. The default is `dist`. |
| `--outfile=<file>` | Writes one entry to this file instead. |
| `--format=esm`, `cjs` or `iife` | Sets the module format of the output. |
| `--platform=browser` or `node` | Builds for browsers (the default) or for Node.js, where Node.js built-in modules stay external. |
| `--sourcemap` | Writes a linked source map next to each output file. |

Options go before the entry files: `ramune build main.ts --bundle` takes `--bundle` for an entry file and fails with `Could not resolve "--bundle"`.

A bundle built for Node.js runs on Ramune too:

```console
$ ramune build --bundle --platform=node --format=esm --outfile=out/app.mjs main.ts

  out/app.mjs  107b

⚡ Done in 1ms
$ ramune run out/app.mjs
Hello, Ramune!
```

To ship your program with the runtime in one executable, use [`ramune compile`](compile.md) instead.

## Next steps

- [Run scripts](run.md): run your project.
- [Compile to a single binary](compile.md): your code and the runtime in one file.
- [Modules, plugins and npm packages](../go/modules.md): use npm packages from Go.

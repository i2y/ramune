# Packages and bundles

Ramune installs npm packages straight from the npm registry into `node_modules`, with a lock file, so you need no npm, pnpm or Bun. `ramune build` bundles your code for the browser or for Node.js with the built-in esbuild.

## Start a project

```console
$ mkdir my-app && cd my-app
$ ramune init
Created package.json
$ cat package.json
{
  "name": "my-app",
  "version": "1.0.0",
  "main": "index.ts",
  "type": "module",
  "dependencies": {}
}
```

The package is named after the directory, as `npm init` names it (lowercase, with hyphens for spaces). Its entry point is `index.ts` (what [`ramune run`](run.md#run-the-packagejson-entry) runs with no file name), and it is an ES module package. `ramune init` stops if a `package.json` already exists.

## Add packages

```console
$ ramune add hono zod
+ hono@5.0.0
+ zod@4.6.7
added 2 packages in 431ms
$ ramune add -D @types/node
+ @types/node@26.6.11
added 2 packages in 560ms
```

`ramune add` installs packages as `npm install <package>` does. For each one it picks the version npm would pick: the version tagged `latest` when it matches what you ask for, else the highest matching version, passing over deprecated versions and those whose `engines.node` excludes Node.js 26.14.0 while another version matches. You can ask for a version, a range or a tag, such as `lodash@4` or `react@next`. It prints `+ name@version`, saves the package in `package.json` as npm saves it (`^version`, or the range you gave when `^version` is not inside it), creating the file if needed, and then installs, as `ramune install` does.

| Flag | Saves to |
|---|---|
| `-D`, `-d`, `--dev`, `--save-dev` | `devDependencies` |
| `-O`, `--optional`, `--save-optional` | `optionalDependencies` |
| `-P`, `--save-prod` | `dependencies` |
| `-E`, `--exact`, `--save-exact` | Saves the version itself, without `^`. |

The flags apply to every package of the command. Without one, a package already in `devDependencies` or `optionalDependencies` stays there, and any other goes to `dependencies`. `ramune install <package>` is `ramune add <package>`.

`package.json` keeps its indentation, line endings and key order. The dependency objects are sorted by name, as npm writes them.

Then import the package as usual:

```ts title="index.ts"
import { Hono } from "hono";
```

## Install packages

```console
$ ramune install
added 4 packages in 529ms
```

`ramune install` installs what `package.json` depends on (`dependencies`, `devDependencies`, `optionalDependencies` and `peerDependencies`) and lays `node_modules` out as npm does: each package goes as high up as it can, and a package that needs another version than the one there gets its own copy nested under it. It keeps the versions `ramune.lock` records while they still meet `package.json`, resolves the rest against the registry, removes what the tree no longer has, and writes `ramune.lock`. It reports what changed as npm does (`added 4 packages`, `removed 1 package`, `changed 2 packages`), or `up to date`. When `ramune.lock` and `node_modules` are current, it makes no network request.

??? info "How packages are installed"
    - Downloads run in parallel, and each tarball is checked against the registry's integrity hash (SHA-512) before it is unpacked. `node_modules` changes only once every download has passed.
    - Dependencies resolve as npm resolves them, peer dependencies included: a peer dependency is installed beside the package that needs it, and an unmet one is a warning. Deprecated packages are warnings too.
    - Optional dependencies built for another platform (their `os`, `cpu` or `libc`) are recorded in `ramune.lock` but not installed, and neither is what only they need. A required package built for another platform is an error.
    - Each `node_modules` gets a `.bin` with links to the executables of its packages (not on Windows).
    - Package scripts (`preinstall`, `postinstall` and the like) never run; the install names the packages that have them. Packages that need a native addon (`.node` files), such as `bcrypt`, `sharp` or `better-sqlite3`, do not work in Ramune anyway; use pure JavaScript alternatives.
    - `overrides` in `package.json` apply as npm applies them: a rule for every dependency on a package (`"ms": "2.1.3"`), for those whose range meets some versions (`"ms@2.0.0": "2.1.1"`), or nested under the package whose dependencies it changes (`"send": {"ms": "2.1.1"}`, with `"."` for the package's own version); `"$name"` is the spec of the project's own dependency of that name. As with npm, a rule may not change the spec of a direct dependency.
    - Dependencies on git repositories, tarball URLs or local paths (`file:`) are not supported; aliases (`npm:name@range`) are. Workspaces are not supported either: `ramune install` stops with an error in a project that declares them, and in one of its workspaces.

## Remove packages

```console
$ ramune remove zod
- zod
removed 1 package in 36ms
```

`ramune remove` deletes the package from every dependency object of `package.json` and then installs, so the package leaves `node_modules`, and so do the packages only it needed. A dependency object left empty is deleted, as npm deletes it.

## Keep installs reproducible with ramune.lock

`ramune.lock` records the tree: each package by its place in `node_modules`, with its version, tarball URL and integrity hash, in the form of the `packages` of npm's `package-lock.json`:

```json title="ramune.lock"
{
  "version": 2,
  "packages": {
    "node_modules/hono": {
      "version": "5.0.0",
      "resolved": "https://registry.npmjs.org/hono/-/hono-5.0.0.tgz",
      "integrity": "sha512-+EP4+PFiq78pifh+iQKBQFkavoP37i+ZAPaV1cVdU+fpBRe25Sp1M2pwZb01Ixt5d3GL5Hndtv9V9pGHgw7hxw==",
      "engines": {
        "node": ">=22.12.0"
      }
    }
  }
}
```

Commit it, so every machine and CI run installs the same tree. When `package.json` changes, `ramune install` keeps the recorded versions that still meet it and resolves the rest. A `ramune.lock` of Ramune's earlier format (`"version": 1`) is read as version pins and written again in this one.

Packages come from the registries npm's configuration names, read as npm 11 reads it: the `.npmrc` of the project (the nearest directory above with a `package.json` or a `node_modules`, or, when that directory is one of the `workspaces` of a `package.json` further up, that package's directory: npm ignores a workspace's own `.npmrc`), the user's `~/.npmrc` (or the file `userconfig` names), the global `etc/npmrc` of npm's prefix (or the file `globalconfig` names), npm's own `npmrc`, and the `npm_config_*` environment variables, which come first. `${VAR}` in a value is the environment variable's. `ramune x` reads the configuration of the directory it runs in, as `npx` does. These settings apply:

- `registry`, and `@scope:registry` for the packages of a scope.
- The credentials of a registry URL: `//host/path/:_authToken`, `:_auth`, `:username` with `:_password`, and `:certfile` with `:keyfile` for a client certificate. A request gets those of the longest registry URL that its URL starts with, and a tarball on its registry's host those of its registry. Others get none, and a redirect to another host name drops them.
- `ca`, `cafile`, `cert`, `key` and `strict-ssl`.
- `https-proxy`, `proxy` and `noproxy`, or else the `https_proxy`, `http_proxy`, `proxy` and `no_proxy` environment variables as npm reads them. A proxy is http, https or socks5.
- `replace-registry-host`, which moves tarball URLs to the configured registry as npm does: by default, those of `registry.npmjs.org`.

As npm does, Ramune refuses credentials that name no registry (`_authToken`, `_auth`, `username` and `_password` on their own). Where npm warns about a file it cannot read or a value it does not accept and goes on without it, Ramune stops with an error. It also stops at a `workspaces` pattern that uses glob syntax other than names, `*`, `?`, `**`, character classes and braces (extglobs or backslash escapes, for example), or whose braces expand to an absolute path, as it cannot tell which directories npm would match.

## Run a package's command with ramune x

```console
$ ramune x cowsay hello
 _______
< hello >
 -------
        \   ^__^
         \  (oo)\_______
            (__)\       )\/\
                ||----w |
                ||     ||
```

`ramune x` runs what `npx` runs. A bare name is first a command of the project's own `package.json` or of a `node_modules/.bin` in the current directory or above it, so `ramune x tsc` runs the project's TypeScript. Next comes an installed package of that name, when it meets the version you ask for (`ramune x cowsay@1`). Otherwise the package is installed into Ramune's cache, `~/.cache/ramune/x` (or `$XDG_CACHE_HOME/ramune/x`): a version or range keeps what it installed the first time, and a bare name or a tag asks the registry for its version on each run. The command is the package's only executable, or the one named after the package. A JavaScript executable runs in Ramune, as `ramune run` runs a file; any other (a binary, a shell script) runs as a process.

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

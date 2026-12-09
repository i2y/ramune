# Install

Download a prebuilt binary and you are ready in a minute, with no Go toolchain needed. Build with `go install` instead when you want JavaScriptCore and its JIT, other build tags, or a smaller binary.

## Install a prebuilt binary

Each [release](https://github.com/i2y/ramune/releases) has an archive for macOS (Apple silicon), Linux (x64 and arm64) and Windows (x64 and arm64). Every archive holds three files:

`ramune`
:   The runtime and the CLI: `run`, `serve`, `eval`, `repl`, `test`, packages and builds.

`ramune-toolchain`
:   The development tools that `ramune` hands work to: `check`, `fmt`, `lint`, `compile`, `transpile` and `typegen`. Keep it next to `ramune` or on your `PATH` (see [The toolchain binary](#the-toolchain-binary)).

`THIRD_PARTY_NOTICES`
:   License notices for the Unicode and locale data that the engine embeds. Ship this file with the binaries if you redistribute them.

=== "macOS"

    ```bash
    VERSION=0.26.0
    curl -fsSL "https://github.com/i2y/ramune/releases/download/v$VERSION/ramune-$VERSION-darwin-arm64.tar.gz" | tar -xz
    sudo mv ramune ramune-toolchain /usr/local/bin/
    ```

=== "Linux"

    ```bash
    VERSION=0.26.0
    ARCH=x64   # or arm64
    curl -fsSL "https://github.com/i2y/ramune/releases/download/v$VERSION/ramune-$VERSION-linux-$ARCH.tar.gz" | tar -xz
    sudo mv ramune ramune-toolchain /usr/local/bin/
    ```

    The Linux binaries link the C library (glibc) dynamically, so they need a glibc-based system. The programs they build with `ramune compile` do not: those are static.

=== "Windows"

    Download `ramune-0.26.0-win32-x64.zip` (or `ramune-0.26.0-win32-arm64.zip`) from the [releases page](https://github.com/i2y/ramune/releases), extract it, and add the folder to your `PATH`. The archive holds `ramune.exe`, `ramune-toolchain.exe` and `THIRD_PARTY_NOTICES`.

The prebuilt binaries all run on Ekuma, the default engine: they need no JavaScript library on the system, at the cost of JavaScriptCore's CPU throughput. For JavaScriptCore and its JIT, [install with `go install -tags jsc`](#javascriptcore). [Choose a backend](backends.md) compares the two.

## Install with go install

Use `go install` for JavaScriptCore and its JIT, non-default build tags, a smaller binary, or to embed the Go API in your own program. You need Go 1.27.1 or later.

### Ekuma (default)

```bash
go install github.com/i2y/ramune/cmd/ramune@latest
go install github.com/i2y/ramune/cmd/ramune-toolchain@latest  # for check / fmt / lint / compile / transpile / typegen
```

This builds the default engine, [Ekuma](https://github.com/hajimehoshi/ekuma): a JavaScript engine written in pure Go, a bytecode interpreter that implements nearly all of ES2026. It needs no cgo and no shared JavaScript library, so it builds for every Go target: Windows, macOS and Linux.

The trade-offs:

- No JIT, so CPU-bound code is slower than on JavaScriptCore (see [Performance](reference/performance.md)).
- `WebAssembly` runs on wazero's interpreter, tens of times slower than on JavaScriptCore.
- `ResourceLimits` caps execution time, but not memory.

Ekuma embeds Unicode data, and its `Intl` the data of every CLDR locale. A binary you distribute must include the Unicode license notice and the notices of the locale, collation, calendar and word break data, and a Windows binary also the CLDR time zone notice (see the License section of [Ekuma's README](https://github.com/hajimehoshi/ekuma#license)). The release archives carry them all as `THIRD_PARTY_NOTICES`; in a checkout of the repository, `scripts/ekuma-notices.sh <goos>` prints them.

### JavaScriptCore

=== "macOS"

    JavaScriptCore is built into macOS: there is nothing else to install.

    ```bash
    go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
    ramune setup-jit   # enable the JIT (~10x faster, recommended)
    ```

    `setup-jit` is explained in [Use the JIT on macOS](#use-the-jit-on-macos).

=== "Linux"

    Install the JavaScriptCore library first:

    ```bash
    sudo apt install libjavascriptcoregtk-4.1-dev   # JavaScriptCore (required)
    go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
    ```

    Ramune finds `libjavascriptcoregtk` 6.0, 4.1 or 4.0 in `/usr/lib` and its multiarch directories when it starts. The JIT needs no setup on Linux.

Multiple runtimes in one process (`RuntimePool`, `worker_threads`) work out of the box, without cgo. `ramune-toolchain` needs no tag: install it as in [Ekuma (default)](#ekuma-default). Windows has no JavaScriptCore.

### Use the JIT on macOS

On macOS, JavaScriptCore turns on its JIT only for a program signed with the JIT entitlement. Without it, a `-tags jsc` build still works, just without the JIT. Sign the binary once after each `go install` (which replaces it):

```bash
ramune setup-jit
```

`setup-jit` finds the `ramune` on your `PATH` (or in `$GOPATH/bin`, then `~/go/bin`) and signs it with `codesign`, adding the `com.apple.security.cs.allow-jit` and `com.apple.security.cs.allow-unsigned-executable-memory` entitlements. It prints the path it signed.

On Linux there is nothing to set up, and Ekuma has no JIT. An Ekuma build says so:

```console
$ ramune setup-jit
This ramune runs on Ekuma, which has no JIT. No setup needed.
A ramune built with -tags jsc runs on JavaScriptCore and its JIT.
```

??? info "Building from a checkout of the repository"
    `make build-cli-jsc` builds `./ramune-jsc` with `-tags jsc` and signs it for the JIT on macOS. `make build-cli` builds `./ramune` on Ekuma.

## The toolchain binary

`ramune` keeps its startup fast by handing `check`, `fmt`, `lint`, `compile`, `transpile` and `typegen` to a second binary, `ramune-toolchain` (~150MB), which holds the TypeScript compiler, the linter and the TypeScript-to-Go transpiler. `ramune` looks for it next to itself first, then on your `PATH`. Without it, those commands stop with:

```text
ramune-toolchain not found. Install with `go install github.com/i2y/ramune/cmd/ramune-toolchain@latest` or rebuild from source with `make build-cli`.
```

If you only use `ramune run`, `serve`, `eval`, `repl` and `test`, you can skip `ramune-toolchain` entirely. Install both binaries from the same release.

!!! note "`ramune compile` also needs Go"
    `ramune compile` builds a Go program around your code, so it runs `go build`: it needs Go 1.27.1 or later on your `PATH`. See [Compile to a single binary](cli/compile.md).

## A smaller binary

```bash
go install -tags nosqlite -ldflags="-s -w" github.com/i2y/ramune/cmd/ramune@latest
```

The main `ramune` binary is ~100MB (~90MB with `-tags jsc`). `-tags nosqlite` leaves out `bun:sqlite`, and `-ldflags="-s -w"` strips debug information. Together they bring `ramune` to ~70MB (~60MB with `-tags jsc`).

Without SQLite, `ramune serve` has no store for `env.DB` and `env.KV`, so start it with `--no-sqlite`.

## Check the install

```console
$ ramune version

  ┏━┓┏━┓┏┳┓╻ ╻┏┓╻┏━╸  ○
  ┣┳┛┣━┫┃┃┃┃ ┃┃┗┫┣╸ ○
  ╹┗╸╹ ╹╹ ╹┗━┛╹ ╹┗━╸ 。
  0.26.0 · JS/TS runtime for Go (Ekuma)

```

The last line names the version and the engine: `Ekuma`, or `JavaScriptCore` for a `-tags jsc` build. A `go install` build shows the module version (`v0.26.0`). `ramune help` lists every command.

## Install the Agent Skill

`ramune skills install` adds an [Agent Skill](https://agentskills.io/) that teaches AI coding agents (Claude Code, GitHub Copilot and similar tools) how to use Ramune's APIs and CLI. Run it in the root of your project:

```console
$ ramune skills install
+ ramune skill installed
  /Users/you/.agents/skills/ramune/SKILL.md
  .claude/skills/ramune/SKILL.md
```

It writes the same `SKILL.md` to two places: `.agents/skills/ramune/` in your home directory, and `.claude/skills/ramune/` in the current directory. Run it again after you upgrade Ramune to refresh the file.

## Requirements

| | Ekuma (default) | JavaScriptCore (`-tags jsc`) |
|---|---|---|
| Go (for `go install`, embedding and `ramune compile`) | 1.27.1+ | 1.27.1+ |
| Platforms | macOS, Linux, Windows | macOS, Linux |
| System dependencies | None (the `ramune` CLI on Linux: glibc) | macOS: none. Linux: `apt install libjavascriptcoregtk-4.1-dev` |

All tools are built in: `check`, `fmt`, `lint` and TypeScript transpilation need nothing else. npm packages come straight from the npm registry, so you need no npm or bun CLI.

## Next steps

- [Quick start](quickstart.md): run, test and compile your first TypeScript file.
- [Choose a backend](backends.md): Ekuma or JavaScriptCore.
- [Embed a runtime](go/embed.md): use Ramune as a Go library.

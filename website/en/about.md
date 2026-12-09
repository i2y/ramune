# About

Ramune is a JavaScript and TypeScript runtime for Go programs, built around two selectable engines and a Go-native embedding API. This page covers the project itself: how contributors work on it, where the name comes from, related projects, and the licenses that apply.

<figure class="ramune-figure" markdown>
![The Go gopher drinking Ramune](assets/gopher.png)
<figcaption>The Ramune logo includes the Go Gopher, originally designed by <a href="https://reneefrench.blogspot.com/">Renée French</a>, licensed under <a href="https://creativecommons.org/licenses/by/4.0/">Creative Commons Attribution 4.0</a>.</figcaption>
</figure>

## Developing Ramune

Make targets for working on Ramune itself (contributor setup):

| Target | What it does |
|--------|--------------|
| `make ci` | Runs fmt, build, vet and test on Ekuma. |
| `make test-jsc` | Runs the tests on JavaScriptCore (`-tags jsc`). |
| `make test-wpt` | Runs WPT conformance tests; requires a `test/wpt` checkout. |
| `make build-cli` | Builds `./ramune` on Ekuma. |
| `make build-cli-jsc` | Builds `./ramune-jsc` on JavaScriptCore, with the JIT entitlement on macOS. |
| `make bench` | Runs CLI benchmarks against Bun and Node with hyperfine and wrk, on `ramune-jsc`. |
| `make bench-go` | Compares against goja and otto, the Go-embedded runtimes. |
| `make sync` | Syncs typescript-go and rslint from submodules. |

## About the name

Ramune is named after [Ramune](https://en.wikipedia.org/wiki/Ramune), a Japanese carbonated soft drink served in a Codd-neck bottle: the one with the marble you have to press down into the neck to open. The project hopes for the same "fizz" inside a Go binary.

## Related projects

- **Chinotto**: Self-host platform built on Ramune's env framework. A single Go binary that runs `export default { fetch, scheduled }` modules with KV / SQL / blob / durable-workflow / cron bindings. Chinotto plugs concrete backends (Pebble KV, filesystem blob, Romancy durable workflows) into Ramune's `KVBackend` / `BlobBackend` / scheduled-handler interfaces and wraps the result with a daemon (HTTP router, sandbox subprocess, TOML manifest, ops CLI).
- **[Soda](https://github.com/i2y/soda)**: A drop-in Ramune-backed replacement for PocketBase's JSVM plugin. It lets PocketBase hooks be written as Workers-style `export default { fetch }` modules.
- **[Dark](https://github.com/i2y/dark)**: Go SSR web framework (Preact/React templates, htmx, Islands hydration) built on `net/http`. It uses Ramune internally for SSR, and ships as a native desktop app via WebView with Go↔JS bindings.

## License

Ramune is licensed under the MIT License.

### Third-party licenses

Ramune includes code from the following projects:

| Project | License | Usage | Inclusion |
|---------|---------|-------|-----------|
| [microsoft/typescript-go](https://github.com/microsoft/typescript-go) | Apache-2.0 | Type checker, formatter, and TypeScript→JavaScript transpiler (TypeScript 7.0, `typescript/v7.0.2`) | Source copy (`internal/tsgo/`) |
| [web-infra-dev/rslint](https://github.com/web-infra-dev/rslint) | MIT | Linter | Source copy (`internal/rslint/`) |
| [hajimehoshi/ekuma](https://github.com/hajimehoshi/ekuma) | 0BSD; its Unicode and locale data are under the Unicode License v3, some of its calendar data under the MIT License | Ekuma backend (the default) and its `Intl` | Go module dependency |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) | BSD-3-Clause | Pure-Go SQLite for `bun:sqlite` and the Workers-style `env.DB` default | Go module dependency |
| [evanw/esbuild](https://github.com/evanw/esbuild) | MIT | Bundling (`ramune build`, `Ramune.build`, `ramune compile`, npm-dep cache); TS→JS emit moved to typescript-go | Go module dependency |

License texts for source-copied projects are in `internal/tsgo/LICENSE`, `internal/rslint/LICENSE`, and `internal/rslint/tsgo_pinned/LICENSE` (a separate tsgo copy pinned to rslint's version for its shim bindings).

Binaries built on Ekuma, the default backend (without `-tags jsc`), embed Unicode data and must ship its license notice, as well as the notices of the locale, collation, calendar and word break data of `Intl`; Windows builds also need the CLDR time zone notice. `scripts/ekuma-notices.sh <goos>` prints them from the Ekuma module in use, and the release archives carry them as `THIRD_PARTY_NOTICES`.

## Next steps

- [Overview](index.md) for what Ramune is for.
- [Install](install.md) for installation choices.
- [Requirements and limitations](reference/limitations.md) for backend and platform boundaries.
- [Ramune on GitHub](https://github.com/i2y/ramune) for the source repository.

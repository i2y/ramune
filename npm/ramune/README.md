# @ramunejs/cli

A JS/TS runtime with soundness-gated AOT native compilation. Embeddable in Go, self-hostable as Cloudflare Workers-style handlers. This package ships the Ramune CLI via npm.

Project homepage: https://github.com/i2y/ramune

## Install

```
npm install -g @ramunejs/cli
```

The correct platform-specific binary is installed automatically via `optionalDependencies`.

## Supported platforms

macOS arm64, Linux x64 and arm64, Windows x64 and arm64.

Every binary runs on [Ekuma](https://github.com/hajimehoshi/ekuma), a JavaScript engine written in Go: no host libraries, the same engine on every platform. Each platform package carries the notices of the Unicode data Ekuma embeds (`THIRD_PARTY_NOTICES`).

## JavaScriptCore

For JavaScriptCore and its JIT (macOS, Linux), build from source with the `jsc` tag:

```
# Linux: sudo apt install libjavascriptcoregtk-4.1-dev
go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
ramune setup-jit   # macOS: sign the binary with the JIT entitlement
```

## Usage

```
ramune run script.ts
ramune serve worker.ts
ramune eval "1 + 1"
ramune repl
ramune --help
```

See the main project README for the full command list, Workers-style API, Node/Bun compatibility notes, and embeddable-engine docs.

## License

MIT

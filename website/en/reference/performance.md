# Performance

These measurements compare Ramune's two backends with Go-embedded JavaScript runtimes, Bun and Node.js. Read the machine, workload and method beside each table before comparing the numbers with your own system.

**TL;DR.** Ramune's primary competition is `goja` / `otto` (Go-embedded JS runtimes) and "no tool at all" (self-hosting Workers-style handlers). Ekuma, the default, is a pure-Go build that is still about 5× faster than goja and scales 3.1× across 6 workers; pick JSC (`-tags jsc`) for raw single-worker throughput (JIT, 66× faster than goja on CPU-bound code). Both share the same Ramune API.

## Compare with Go-embedded JS runtimes

This is Ramune's primary comparison. Absolute ms per workload, lower is better. Apple M4 Max. Reproduce with `make bench-go` (JSC); for the Ekuma column, `go test -run '^$' -bench '_Ramune$' -benchtime 3s ./bench/`.

| Test | Ramune (JSC+JIT) | Ramune (Ekuma) | goja | otto |
|------|-----------------|----------------|------|------|
| Fibonacci(35) | **30 ms** | 388 ms | 2,010 ms | 23,829 ms |
| JSON 10K objects | **0.72 ms** | 2.05 ms | 9.9 ms | 21.8 ms |

JSC with JIT is the fastest Go-embedded JS runtime by 1-2 orders of magnitude on CPU-heavy code. Ekuma, a bytecode interpreter written in Go, is 5.2× faster than goja on Fibonacci(35) and 4.8× on JSON. otto is an order of magnitude slower across the board.

## Scale with the Multi-Runtime Pool

Ramune runs N JS VMs in parallel on separate OS threads within one process. Bun and Node are single-threaded; their equivalents (`cluster`, `worker_threads`) require separate processes or message passing.

Apple M4 Max, `bench/pool/pool_bench.go` (JSON generate/filter/map handler, 200 objects per request, `wrk -t4 -c100 -d10s`), median of 3 runs per backend. Reproduce with `go build [-tags jsc] -o pool bench/pool/pool_bench.go && ./pool 6`.

### JSC (`-tags jsc`)

| Workers | req/s | Scaling |
|---------|-------|---------|
| 1 | 44,273 | 1.0x |
| 2 | 52,624 | 1.19x |
| 3 | 56,309 | 1.27x |
| 4 | 57,674 | 1.30x |
| 5 | 58,709 | 1.33x |
| 6 | 59,420 | 1.34x |

JSC wins on absolute throughput thanks to the JIT. Multi-worker scaling is shallow but monotonic: the single-worker JIT throughput is already close to saturating what the handler can generate, so additional workers add modest headroom (~34% over 1-worker at 6 workers). For latency-sensitive workloads, 1-3 workers is usually optimal; past 3 workers the curve is close to flat.

### Ekuma (default)

| Workers | req/s | Scaling |
|---------|-------|---------|
| 1 | 14,833 | 1.0x |
| 2 | 25,873 | 1.74x |
| 3 | 33,762 | 2.28x |
| 4 | 39,336 | 2.65x |
| 5 | 43,336 | 2.92x |
| 6 | 46,062 | 3.11x |

Monotonic out to 6 workers and still climbing. At 1 worker Ekuma serves a third of JSC's throughput; at 6 workers, 78%.

**Backend selection by shape.** JSC wins on absolute throughput at every worker count (~44k single-worker, ~59k at 6 workers). Ekuma scales better (3.11× at 6 workers) and closes most of the gap as workers are added, with no system library and no cgo.

## Compare with Bun and Node.js

This is a secondary, single-process comparison. Ramune's value lives in embedding and multi-core scaling, not raw CLI speed. For readers evaluating CLI use anyway, here are the numbers on Apple M4 Max with JSC+JIT (`-tags jsc`); run `make bench` for numbers on your machine.

| Workload | Ramune vs Node.js | Ramune vs Bun |
|---|---|---|
| Hello World startup | ~1.1x faster | ~2.3x slower |
| Fibonacci(35) CPU | ~1.3x faster | ~1.2x slower |
| JSON 10K objects | ~1.2x faster | ~2x slower |
| Crypto SHA256 x1000 | comparable | ~2x slower |
| File I/O x100 | comparable | ~1.7x slower |
| HTTP req/s (single) | ~equal | ~1.2x slower |

Ramune is Node-equivalent on HTTP and faster on CPU-fib. Bun is faster on most axes but the gap has narrowed from ~1.7× to ~1.2× on single-process HTTP. If raw single-process throughput is all you need, Bun is still the right answer. If you need Go embedding, multi-core scaling in one process, or self-hosted Workers, those aren't offered by Bun or Node and that's where Ramune's value lives.

### Ekuma backend (no JIT, pure Go)

| Workload (Apple M4 Max) | Ekuma | Ratio vs JSC |
|---|---|---|
| Fibonacci(35) | 388 ms | ~13x slower |
| JSON 10K objects | 2.05 ms | ~2.8x slower |

Ekuma is a bytecode interpreter, so CPU-bound JS is materially slower than JSC's JIT; JSON-heavy work narrows the gap. Best for deployments that should need no JavaScript library on the machine (Windows included; `ramune compile` output needs nothing on Linux either) and for multi-worker servers, where it scales better than JSC.

## Use the JIT

On macOS, JavaScriptCore's JIT requires a code signing entitlement for a `ramune` built with `-tags jsc`. See [Use the JIT on macOS](../install.md#use-the-jit-on-macos) for setup. Linux does not need JIT setup, and Ekuma has no JIT.

## Next steps

- [Choose a backend](../backends.md) for the Ekuma/JSC trade-off outside these numbers.
- [CLI commands](cli.md#ramune-compile) for building the binaries you benchmark.
- [Requirements and limitations](limitations.md) for backend-specific behavior that can affect performance.
- [Ramune and Bun APIs](bun.md) for the `Ramune.serve` API used in HTTP workloads.

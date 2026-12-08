# Hono + Hybrid Extraction

Demonstrates `ramune compile --hybrid` applied to a real web framework. The
Hono routing, middleware, and request/response plumbing stay on the JS floor
— the picker rejects them because they use `Map`, `Headers`, `Request`,
closures over captured state, etc. The CPU-heavy route handlers call small
typed kernel functions that the picker _does_ extract to native Go.

## Files

- `app.ts` — Hono app with two compute-heavy routes (`/fib/:n`, `/primes/:limit`)
  and a `/health` control endpoint.
- `package.json` — declares `hono` as a dependency.
- `run.sh` — installs deps, builds four binaries (JSC / Ekuma × JS-only /
  hybrid), and runs a `wrk` benchmark across the routes.

## Run it

```sh
ramune add hono   # or: ramune install   (reads package.json)
./run.sh
```

Or manually:

```sh
ramune compile app.ts --http --tags jsc                          -o server-js
ramune compile app.ts --http --tags jsc --hybrid --hybrid-report -o server-hybrid
ramune compile app.ts --http                                     -o server-js-ekuma
ramune compile app.ts --http --hybrid                            -o server-hybrid-ekuma
./server-hybrid &                        # listens on :3001
curl http://localhost:3001/fib/30
curl http://localhost:3001/primes/10000
```

## Picker report

```
  extracted  function fib
  extracted  function isPrime
  extracted  function countPrimes
  3 extracted, 0 skipped
```

Hono itself doesn't show up in the picker output because `--hybrid-report`
only enumerates top-level functions in the entry file. Inside each handler
body, calls to `fib(n)` / `countPrimes(limit)` bind to module-scope — which
the shim rewires to the native Go functions at boot.

## Results (Apple M4 Max, wrk -t2 -c50 -d5s)

### JSC + JIT (--tags jsc)

```
endpoint               JS req/s     Hybrid req/s ratio
-----------------------------------------------------------
/fib/30                347          529          1.53x
/fib/20                25689        30588        1.19x
/primes/10000          18956        375          0.02x   (51x SLOWER)
/primes/1000           88372        9274         0.10x   (9.5x SLOWER)
/health                87692        88588        ~1.0x   (control)
```

### Ekuma (default, no JIT)

```
endpoint               JS req/s     Hybrid req/s ratio
-----------------------------------------------------------
/fib/30                29           483          16.6x
/fib/20                3195         25808        8.1x
/primes/10000          1497         375          0.25x   (4x SLOWER)
/primes/1000           14000        7380         0.53x   (1.9x slower)
/health                73987        74358        ~1.0x   (control)
```

## Reading the results

**`/fib/30` is the hybrid-extraction win in its purest form.** Recursive
calls with small integer arguments. JSC's JIT doesn't optimise recursion as
aggressively as straight-line arithmetic, so native Go wins 1.53× even at the
top of the JIT's skill ladder. On Ekuma (interpreter, no JIT), the same
kernel wins **16.6×**.

**`/primes/10000` regresses 51× on JSC.** The kernel is a tight loop of
`n % i === 0` checks. JSC's JIT detects that `n` and `i` are always integer at
runtime and emits a single-cycle integer modulo. The native Go emitted by the
transpiler uses `math.Mod` — the IEEE-754 float remainder, tens of ns per
call, software-implemented — because `number` in TypeScript is float64 and the
transpiler can't prove the operand is integer without wider static analysis.
`countPrimes(10000)` makes ~66k `math.Mod` calls → ~2.6 ms of pure Go work
per request, where the JIT-compiled JS does it in ~50 µs. Ekuma's interpreter
also has an integer fast path for `%`, so the native path loses there too,
by 4×.

**`/health` is a control.** It returns a static `{ok:true}` — no extractable
kernel involved. Throughput is unchanged between JS-only and hybrid builds,
confirming the JS floor + framework path is untouched.

## Takeaway

For Hono-on-JSC, `--hybrid` is a targeted tool: use it for routes whose hot
path is recursion-heavy or otherwise outside JSC's JIT sweet spot; don't reach
for it when the kernel is "tight integer loop with `%`" because JSC JIT is
hard to beat there.

For Hono-on-Ekuma (`FROM scratch` Docker, Windows), the recursion-heavy
kernel went 8×-17× faster, and the routes it _couldn't_ extract (Hono routing,
response JSON) ran at the same speed as before. The `%`-heavy kernel still
regresses, so measure per route there too.

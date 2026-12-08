# Hybrid Extraction Example

Demonstrates `ramune compile --hybrid`: the compiler walks the app, extracts
every top-level function / pure class whose signature and body are inside a
statically-verified subset, and compiles them to native Go. Whatever it can't
extract keeps running on the JS floor.

## Files

- `app.ts` — four workloads plus a bench harness.
- `run.sh` — builds four binaries (JSC / Ekuma × JS-only / hybrid) and runs
  them side by side.

## Run it

```sh
./run.sh
```

Or manually:

```sh
ramune compile app.ts --tags jsc              -o bench-js
ramune compile app.ts --tags jsc --hybrid     -o bench-hybrid
ramune compile app.ts                         -o bench-js-ekuma
ramune compile app.ts --hybrid                -o bench-hybrid-ekuma
```

## Picker report

`--hybrid-report` prints what the picker decided, per function. On this file:

```
  extracted  function fib
  extracted  function isPrime
  extracted  function countPrimes
  extracted  function sumSquares
  skipped    function bucketSign  [unhandled-ast-kind]  for-of destructuring not supported
  skipped    function bench  [object-type]  param 2 (fn): object/reference type not supported (try: ...)
  4 extracted, 2 skipped
```

`bucketSign` destructures `[k, v]` in a `for...of`, which the picker does not
support — it stays on the JS floor. `bench` takes a callback whose return type
is `unknown`, which the picker also declines. Both still run (as JS) in the
hybrid binary. The module-scope `const ys = Array.from(...)` is not extracted
either: a top-level const is extracted only when its initializer is an
expression the picker accepts in a function body.

## Results (Apple M4 Max)

```
### JSC + JIT (--tags jsc) ###
workload                          JS-only      Hybrid       Ratio
-----------------------------------------------------------------
fib(30)                          2958 us/op   2016 us/op    1.47x
countPrimes(10000)                 44 us/op   2632 us/op    0.02x  (60x SLOWER)
sumSquares(1000 arr)             0.62 us/op    106 us/op    0.01x  (172x SLOWER)
bucketSign(1000) [JS floor]      4.63 us/op   4.65 us/op    1.0x   (not extracted)

### Ekuma (the default: pure Go, no JIT) ###
workload                          JS-only      Hybrid       Ratio
-----------------------------------------------------------------
fib(30)                         34239 us/op   2199 us/op   15.6x
countPrimes(10000)                620 us/op   2699 us/op    0.23x  (4.4x SLOWER)
sumSquares(1000 arr)             5.15 us/op    106 us/op    0.05x  (21x SLOWER)
bucketSign(1000) [JS floor]      56.7 us/op   55.3 us/op    1.0x   (not extracted)
```

## Reading the results

**`--hybrid` pays off most on Ekuma, which has no JIT.** `fib(30)` goes 15.6×
faster on Ekuma because native Go recursion beats the bytecode interpreter.
If your deployment target is a pure-Go `FROM scratch` container or a Windows
binary — where JSC isn't available — `--hybrid` is a meaningful accelerant for
recursion- and call-heavy kernels. It is not a blanket win there either: the
two cliffs below apply to Ekuma too.

**On JSC + JIT the picture is mixed.** JSC's JIT aggressively specialises
integer-typed JavaScript (it notices `n % 2` and emits a single-cycle integer
modulo; it notices loops and unrolls them). The naive Go emitted by the
transpiler uses `math.Mod` (IEEE-754 float remainder, software-implemented,
~10 ns per call) for `%` on `number` operands because JS `%` is float-correct
by default. For `countPrimes`, that single cost difference makes the native
Go path 60× slower than JSC's JIT-compiled JS. Ekuma's interpreter also takes
a fast path for integer `%`, so the native version loses there too (4.4×).
`fib(30)` still wins 1.47× on JSC — recursive function calls are an area JSC's
JIT handles less well.

**Array marshalling is the other cliff.** `sumSquares(xs)` crosses the JS/Go
boundary once per call, but has to convert a 1000-element JavaScript array to
`[]float64` on each crossing. That marshalling cost (~100 ns per element)
dominates the ~1 µs of body work; on JSC+JIT the hybrid version is 172× slower
than staying in JS. On Ekuma the JS baseline is slower, so the regression is
21×, but the sign is the same.

**Rejected functions keep working.** `bucketSign` uses a destructuring
`for...of`, which the picker refuses to extract. The hybrid binary still runs
it — at the same speed as the JS-only build, because it _is_ the JS-only
version. No silent skip, no broken behavior.

## Binary size

The extracted Go adds to the compiled binary. Measured on this example
(4 functions + 1 class):

```
             JSC           Ekuma
JS-only     86.13 MB      94.74 MB
Hybrid      86.17 MB      94.78 MB
delta       +34 KB        +34 KB
```

The 86-95 MB baseline is dominated by the embedded ramune runtime; the
extraction itself is a rounding-error contribution for typical kernel
sizes. The Hono example (3 extracted functions) measured +18 KB.

## Rules of thumb

The picker proves semantic equivalence, not speed. Two patterns to watch for
before reaching for `--hybrid`:

- **Backend choice dominates.** If you're deploying on JSC, treat `--hybrid`
  as a targeted tool (recursive functions, complex control flow), not a
  blanket win. On Ekuma the wins are larger (15× on `fib` here) because there
  is no JIT to beat, but the same two cliffs apply.
- **Measure per-endpoint when arrays or per-call-frequency is high.** Integer
  modulo in tight loops and array-arg marshalling are the two known regression
  sources on both backends. For everything else, `--hybrid-report` + a quick `wrk` tells
  you whether the extraction was worth it for that specific function.

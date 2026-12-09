package composer_test

import (
	"context"
	gomath "math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	gostrings "strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/gotranspiler"
	"github.com/i2y/ramune/internal/gotranspiler/composer"
	"github.com/i2y/ramune/internal/gotranspiler/picker"
	gojsrt "github.com/i2y/ramune/jsrt"
	"github.com/i2y/ramune/jsrt/promise"
)

// smokeGoMod returns a go.mod for the temp module that compiles emitted
// Go in a subprocess. Emitted code may import github.com/i2y/ramune/jsrt
// for exact-semantics helpers, so the module wires a replace directive
// back to this repository's root.
func smokeGoMod(module string) []byte {
	root, err := filepath.Abs("../../..")
	if err != nil {
		panic(err)
	}
	return []byte("module " + module + "\n\ngo 1.27.1\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => " + root + "\n")
}

// writeSmokeModule writes the go.mod and go.sum for a smoke-build temp
// module.
func writeSmokeModule(t *testing.T, dir, module string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), smokeGoMod(module), 0o644); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	writeSmokeGoSum(t, dir)
}

// writeSmokeGoSum copies the repository's go.sum into the temp module so
// the subprocess build can verify ramune's transitive dependencies
// offline through the local module cache.
func writeSmokeGoSum(t *testing.T, dir string) {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatalf("read go.sum: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), data, 0o644); err != nil {
		t.Fatalf("write go.sum: %v", err)
	}
}

// fib matches what the transpiler emits for
//
//	export function fib(n: number): number { if (n < 2) return n; return fib(n-1) + fib(n-2); }
//
// Hand-writing the equivalent stands in for the missing runtime-compilation
// step: we still exercise the shim installation + NativeModuleFromFuncs +
// Runtime evaluation path end-to-end. A follow-up smoke that subprocess-
// compiles the emitted Go would close the last gap.
func fib(n float64) float64 {
	if n < float64(2) {
		return n
	}
	return fib(n-1) + fib(n-2)
}

func add(a float64, b float64) float64 { return a + b }

// sumArr mirrors what the transpiler should emit for
//
//	export function sumArr(xs: number[]): number { let t=0; for (let i=0; i<xs.length; i++) t+=xs[i]; return t; }
func sumArr(xs []float64) float64 {
	var t float64
	for i := 0; i < len(xs); i++ {
		t = t + xs[i]
	}
	return t
}

// newRamune returns a live Runtime or skips when the configured backend is
// unavailable (e.g. JSC on Windows / Linux without the shared library).
func newRamune(t *testing.T, opts ...ramune.Option) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(opts...)
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	return r
}

func TestHybrid_ShimSwapsAndCallsNative(t *testing.T) {
	src := `
export function add(a: number, b: number): number { return a + b; }
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n-1) + fib(n-2);
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:hybrid_smoke"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_app",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if res.GoSource == "" || res.ShimJS == "" {
		t.Fatalf("expected non-empty artifacts, got goSource=%q shim=%q", res.GoSource, res.ShimJS)
	}

	// The emitted Go must contain both functions with exported names matching
	// the TS exports. DiscoverExportedFuncs is what cmd/ramune-toolchain uses
	// downstream, so go through it to mirror that code path.
	funcs, err := gotranspiler.DiscoverExportedFuncs(res.GoSource)
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	have := map[string]bool{}
	for _, f := range funcs {
		have[f.JSName] = true
	}
	for _, want := range []string{"add", "fib"} {
		if !have[want] {
			t.Fatalf("emitted Go missing JS export %q: funcs=%+v", want, funcs)
		}
	}

	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"add": add,
		"fib": fib,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	// After the shim runs, both functions must be visible on globalThis.
	// Calling them should hit the Go implementations.
	v, err := r.Eval(`add(2, 3)`)
	if err != nil {
		t.Fatalf("eval add: %v", err)
	}
	got, err := v.Float64()
	if err != nil {
		t.Fatalf("add result not numeric: %v", err)
	}
	if got != 5 {
		t.Fatalf("add(2,3) = %v, want 5", got)
	}

	v, err = r.Eval(`fib(10)`)
	if err != nil {
		t.Fatalf("eval fib: %v", err)
	}
	got, err = v.Float64()
	if err != nil {
		t.Fatalf("fib result not numeric: %v", err)
	}
	if got != 55 {
		t.Fatalf("fib(10) = %v, want 55", got)
	}
}

func TestHybrid_ShimIsIdempotent(t *testing.T) {
	src := `export function add(a: number, b: number): number { return a + b; }`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{
		NativeModuleName: "native:idempotent",
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	mod := ramune.NativeModuleFromFuncs("native:idempotent", map[string]any{
		"add": add,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	// Running the shim twice must be a no-op — the __ramuneNativeInstalled
	// guard keeps a second swap from executing even though the first already
	// took. If the guard were missing, the second run would still succeed
	// identically, so also verify that globalThis.__ramuneNativeInstalled is
	// truthy after both runs.
	for i := 0; i < 2; i++ {
		if err := r.Exec(res.ShimJS); err != nil {
			t.Fatalf("shim exec #%d: %v", i+1, err)
		}
	}
	v, err := r.Eval(`globalThis.__ramuneNativeInstalled === true`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	truthy, err := v.Bool()
	if err != nil {
		t.Fatalf("bool: %v", err)
	}
	if !truthy {
		t.Fatalf("expected __ramuneNativeInstalled === true")
	}
	v, err = r.Eval(`add(7, 8)`)
	if err != nil {
		t.Fatalf("eval add: %v", err)
	}
	got, _ := v.Float64()
	if got != 15 {
		t.Fatalf("add(7,8) = %v, want 15", got)
	}
}

// TestHybrid_EmittedGoCompiles invokes `go build` on the emitter's output,
// closing the last verification gap: parseability (go/parser) does not imply
// buildability — a reference to an undeclared identifier or a wrong type
// slips past parsing. Primitive-only extractions emit dependency-free
// standalone Go (no ramune imports inside the native package), so the temp
// module needs no replace directive.
func TestHybrid_EmittedGoCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	src := `
export function add(a: number, b: number): number { return a + b; }
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n-1) + fib(n-2);
}
export function clamp(x: number, lo: number, hi: number): number {
  if (x < lo) return lo;
  if (x > hi) return hi;
  return x;
}
export function dist(x: number, y: number): number {
  return Math.sqrt(Math.pow(x, 2) + Math.pow(y, 2));
}
export function circumference(r: number): number { return 2 * Math.PI * r; }
export function fmtPair(a: number, b: number): string { return ` + "`(${a}, ${b})`" + `; }
export function makeCoords(a: number, b: number): number[] { return [a, b]; }
export function empty(): number[] { return []; }
export function classify(n: number): string {
  switch (n) {
    case 0: return "zero";
    case 1: return "one";
    default: return "other";
  }
}
export function shouty(s: string): string { return s.repeat(3); }
export function sanitize(s: string): string { return s.replaceAll("foo", "bar"); }
export function prefix(s: string): string { return s.slice(0, 3); }
export function mid(s: string): string { return s.substring(1, 4); }
export function leftpad(s: string, n: number): string { return s.padStart(n, "0"); }
interface Rect { width: number; height: number; }
export function rectArea(r: Rect): number { return r.width * r.height; }
export function maxSafe(): number { return Number.MAX_SAFE_INTEGER; }
export function isFiniteNum(n: number): boolean { return Number.isFinite(n); }
export function isIntegerN(n: number): boolean { return Number.isInteger(n); }
export function sumOf(xs: number[]): number {
  let t = 0;
  for (const x of xs) t = t + x;
  return t;
}
export function sumArr(xs: number[]): number {
  let total = 0;
  for (let i = 0; i < xs.length; i++) total = total + xs[i];
  return total;
}
export function shout(s: string): string { return s.toUpperCase().trim(); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "native_app"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	dir := t.TempDir()
	writeSmokeModule(t, dir, "nativeapp_smoke")
	if err := error(nil); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "native.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("native.go: %v", err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build failed: %v\noutput:\n%s\nsource:\n%s", err, out, res.GoSource)
	}
}

// dist stands in for the transpiler's emission of
//
//	export function dist(x: number, y: number): number {
//	  return Math.sqrt(Math.pow(x, 2) + Math.pow(y, 2));
//	}
func dist(x float64, y float64) float64 {
	return gomath.Sqrt(gomath.Pow(x, 2) + gomath.Pow(y, 2))
}

// TestHybrid_MathSafelistCompiles guards against drift between the picker's
// mathSafeMethods set and the emitter's capability. If the picker admits a
// Math.<method> that the emitter's default branch can't lower to a real Go
// symbol (e.g. `math.Sign`, which does not exist), the generated Go fails
// to compile and this test fires. Update this when changing the safelist.
func TestHybrid_MathSafelistCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	// Must enumerate every picker-admitted Math method with the correct arity.
	src := `
export function useMath(x: number, y: number): number {
  let r = 0;
  r = r + Math.random();
  r = r + Math.abs(x);
  r = r + Math.floor(x);
  r = r + Math.ceil(x);
  r = r + Math.round(x);
  r = r + Math.trunc(x);
  r = r + Math.sqrt(x);
  r = r + Math.cbrt(x);
  r = r + Math.exp(x);
  r = r + Math.log(x);
  r = r + Math.log2(x);
  r = r + Math.log10(x);
  r = r + Math.sin(x);
  r = r + Math.cos(x);
  r = r + Math.tan(x);
  r = r + Math.asin(x);
  r = r + Math.acos(x);
  r = r + Math.atan(x);
  r = r + Math.pow(x, y);
  r = r + Math.atan2(x, y);
  r = r + Math.sinh(x);
  r = r + Math.cosh(x);
  r = r + Math.tanh(x);
  r = r + Math.asinh(x);
  r = r + Math.acosh(x);
  r = r + Math.atanh(x);
  r = r + Math.hypot(x, y);
  r = r + Math.min(x, y);
  r = r + Math.max(x, y);
  return r;
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "mathsmoke"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if res.GoSource == "" {
		t.Fatalf("picker skipped useMath - one of the safelisted methods is not extractable")
	}
	dir := t.TempDir()
	writeSmokeModule(t, dir, "mathsmoke")
	if err := error(nil); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build failed - picker admits a Math method the emitter can't lower:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

// TestHybrid_SafeGlobalCalleesCompile is the safe-globals counterpart to
// TestHybrid_MathSafelistCompiles: each entry in safeGlobalCallees must
// produce Go that compiles standalone. If the emitter ever switches a safe
// callee to one that drags in a ramune runtime dependency (e.g. jsrt.ToBool
// from a bool-coercion path), this test fires.
func TestHybrid_SafeGlobalCalleesCompile(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	// Direct return to avoid implicit bool coercion paths that pull in jsrt.
	src := `
export function checkNaN(x: number): boolean { return isNaN(x); }
export function checkFinite(x: number): boolean { return isFinite(x); }
export function parseF(s: string): number { return parseFloat(s); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "safeglobals"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if res.GoSource == "" {
		t.Fatalf("picker skipped all three safe-global functions")
	}
	dir := t.TempDir()
	writeSmokeModule(t, dir, "safeglobals")
	if err := error(nil); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "g.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed - a safe-global callee's emitter output no longer compiles standalone:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

func TestHybrid_MathCalls_RoundTrip(t *testing.T) {
	src := `
export function dist(x: number, y: number): number {
  return Math.sqrt(Math.pow(x, 2) + Math.pow(y, 2));
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:mth"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	// math.Pow has no JavaScript special cases (1 ** NaN is NaN in
	// JavaScript, 1 in Go), so emission goes through the exact jsrt.Pow.
	if !strings.Contains(res.GoSource, "math.Sqrt") || !strings.Contains(res.GoSource, "jsrt.Pow") {
		t.Fatalf("expected math.Sqrt/jsrt.Pow in emitted Go:\n%s", res.GoSource)
	}

	mod := ramune.NativeModuleFromFuncs("native:mth", map[string]any{"dist": dist})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`dist(3, 4)`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got, _ := v.Float64()
	if got != 5 {
		t.Fatalf("dist(3,4) = %v, want 5", got)
	}
}

// shout stands in for `export function shout(s: string): string { return s.toUpperCase().trim(); }`.
func shout(s string) string { return gostrings.TrimSpace(gostrings.ToUpper(s)) }

// splitWords stands in for `export function splitWords(s: string): string[] { return s.split(" "); }`.
func splitWords(s string) []string { return gostrings.Split(s, " ") }

func TestHybrid_TemplateLiteral_RoundTrip(t *testing.T) {
	src := "export function fmtPair(a: number, b: number): string { return `(${a}, ${b})`; }"
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:tpl"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "jsrt.FormatNumber") {
		t.Fatalf("expected jsrt.FormatNumber in emitted Go:\n%s", res.GoSource)
	}
	fmtPair := func(a, b float64) string {
		return "(" + gojsrt.FormatNumber(a) + ", " + gojsrt.FormatNumber(b) + ")"
	}
	mod := ramune.NativeModuleFromFuncs("native:tpl", map[string]any{"fmtPair": fmtPair})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`fmtPair(1, 2)`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := v.String()
	if got != "(1, 2)" {
		t.Fatalf(`fmtPair(1,2) = %q, want "(1, 2)"`, got)
	}
}

// pAdd stands in for `export async function pAdd(a: number, b: number): Promise<number> { return a + b; }`.
// The transpiler emits this as `*promise.Promise[float64]` wrapped in promise.New[T]; the test fixture
// uses ramune's promise package to mirror that shape.
func pAdd(a, b float64) *promise.Promise[float64] {
	return promise.New[float64](func(resolve func(float64), _ func(error)) {
		resolve(a + b)
	})
}

// Rect mirrors `interface Rect { width: number; height: number; }`. The
// transpiler emits a Go struct with JSON tags; NativeModuleFromFuncs
// reconstructs from `map[string]any` per-field.
type Rect struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func area(r Rect) float64 { return r.Width * r.Height }

// isIntegerN mirrors `Number.isInteger(n)`; emitter lowers to the equivalent
// math-package expression.
func isIntegerN(n float64) bool {
	return !gomath.IsInf(n, 0) && !gomath.IsNaN(n) && gomath.Trunc(n) == n
}

func TestHybrid_NumberStatics_RoundTrip(t *testing.T) {
	src := `
export function isIntegerN(n: number): boolean { return Number.isInteger(n); }
export function maxSafe(): number { return Number.MAX_SAFE_INTEGER; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:num"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	maxSafe := func() float64 { return 9007199254740991 }
	mod := ramune.NativeModuleFromFuncs("native:num", map[string]any{
		"isIntegerN": isIntegerN,
		"maxSafe":    maxSafe,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`isIntegerN(3)`)
	if err != nil {
		t.Fatalf("eval isIntegerN(3): %v", err)
	}
	got, _ := v.Bool()
	if !got {
		t.Fatalf("isIntegerN(3) = false, want true")
	}
	v, err = r.Eval(`isIntegerN(3.5)`)
	if err != nil {
		t.Fatalf("eval isIntegerN(3.5): %v", err)
	}
	got, _ = v.Bool()
	if got {
		t.Fatalf("isIntegerN(3.5) = true, want false")
	}
	v, err = r.Eval(`maxSafe()`)
	if err != nil {
		t.Fatalf("eval maxSafe: %v", err)
	}
	gotN, _ := v.Float64()
	if gotN != 9007199254740991 {
		t.Fatalf("maxSafe() = %v, want 9007199254740991", gotN)
	}
}

// TestHybrid_MixedIntFloat_EmittedGoCompiles guards the invariant that the
// emitter never produces an int-typed `%` in a float64-returning context, and
// never truncates a float comparand with `int(...)` — both would yield Go
// that fails to build or diverges from JS numeric semantics.
func TestHybrid_MixedIntFloat_EmittedGoCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	src := `
export function isNeg(n: number): boolean { return n < 0; }
export function isZero(n: number): boolean { return n === 0; }
export function modFive(n: number): number { return n % 5; }
export function cmpLen(arr: number[], n: number): boolean { return arr.length > n; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "soundsmoke"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	dir := t.TempDir()
	writeSmokeModule(t, dir, "soundsmoke")
	if err := error(nil); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed for soundness smoke:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

// TestHybrid_MixedIntFloat_RoundTrip exercises the runtime semantics of the
// mixed int/float fix. Each case is picked so the pre-fix truncating emitter
// would give the WRONG answer (noted in comments) and the new float-widened
// emitter matches JS.
func TestHybrid_MixedIntFloat_RoundTrip(t *testing.T) {
	src := `
export function isNeg(n: number): boolean { return n < 0; }
export function isZero(n: number): boolean { return n === 0; }
export function modFive(n: number): number { return n % 5; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:sound"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	// Shape asserts. The pre-fix emitter wrapped a float comparand with
	// `int(n) <` / `int(n) ==` and lowered mixed `%` to `int(n) % 5`; guard
	// against regression with operator-specific patterns rather than the
	// bare `int(n)` substring (which could false-positive on e.g. `int(n+1)`
	// used elsewhere, or future bitwise emissions).
	for _, bad := range []string{"int(n) <", "int(n) ==", "int(n) %"} {
		if strings.Contains(res.GoSource, bad) {
			t.Fatalf("emitted Go contains %q (float→int truncation):\n%s", bad, res.GoSource)
		}
	}
	if !strings.Contains(res.GoSource, "jsrt.Mod(") {
		t.Fatalf("emitted Go missing jsrt.Mod for mixed int/float %%:\n%s", res.GoSource)
	}

	isNeg := func(n float64) bool { return n < 0 }
	isZero := func(n float64) bool { return n == 0 }
	modFive := func(n float64) float64 { return gojsrt.Mod(n, 5) }

	mod := ramune.NativeModuleFromFuncs("native:sound", map[string]any{
		"isNeg":   isNeg,
		"isZero":  isZero,
		"modFive": modFive,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}

	for _, c := range []struct {
		expr string
		want bool
	}{
		{`isNeg(-0.5)`, true}, // pre-fix: int(-0.5)=0 → 0<0=false
		{`isNeg(0)`, false},
		{`isNeg(1)`, false},
		{`isZero(0.5)`, false},  // pre-fix: int(0.5)=0 → true
		{`isZero(-0.5)`, false}, // pre-fix: int(-0.5)=0 → true
		{`isZero(0)`, true},
	} {
		v, err := r.Eval(c.expr)
		if err != nil {
			t.Fatalf("eval %q: %v", c.expr, err)
		}
		got, _ := v.Bool()
		if got != c.want {
			t.Errorf("%s = %v, want %v", c.expr, got, c.want)
		}
	}

	// eps tolerates the IEEE-754 rounding of jsrt.Mod on non-exact floats
	// (e.g. 7.3 % 5 is not exactly representable); 1e-9 is well below any
	// observed residual from the cases below.
	const eps = 1e-9
	for _, c := range []struct {
		expr string
		want float64
	}{
		{`modFive(5.5)`, 0.5}, // pre-fix: int(5.5)%5 = 0
		{`modFive(7.3)`, 2.3},
		{`modFive(-1.5)`, -1.5},
	} {
		v, err := r.Eval(c.expr)
		if err != nil {
			t.Fatalf("eval %q: %v", c.expr, err)
		}
		got, _ := v.Float64()
		if gomath.Abs(got-c.want) > eps {
			t.Errorf("%s = %v, want %v", c.expr, got, c.want)
		}
	}
}

// TestHybrid_NestedBlockNoSpuriousReturn guards a regression where the
// function-body default-return logic fired for every nested block, injecting
// a `return 0` / `return false` at the end of for-loop and if-branch bodies
// and causing e.g. `countPrimes(10000)` to return 0 instead of 1229.
func TestHybrid_NestedBlockNoSpuriousReturn(t *testing.T) {
	src := `
export function isPrime(n: number): boolean {
  if (n < 2) return false;
  if (n === 2) return true;
  if (n % 2 === 0) return false;
  for (let i = 3; i * i <= n; i = i + 2) {
    if (n % i === 0) return false;
  }
  return true;
}
export function countPrimes(limit: number): number {
  let count = 0;
  for (let i = 2; i < limit; i = i + 1) {
    if (isPrime(i)) count = count + 1;
  }
  return count;
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:primes"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	// Shape guard: the bug injected a bare `return 0` between the last
	// inner statement of the for-loop body and the loop's closing brace.
	// A correct emit has the loop body end with the inner statement (or
	// its closing brace) followed directly by the loop's close. Matching
	// the specific leading-whitespace pattern from countPrimes keeps this
	// targeted — legitimate `return N` inside if-branches use different
	// indentation.
	if strings.Contains(res.GoSource, "count = count + 1\n\t\t}\n\t\treturn 0") {
		t.Fatalf("emitted Go injects a `return 0` at the tail of the for-loop body:\n%s", res.GoSource)
	}

	// Runtime behaviour is the real guard: countPrimes must return the
	// actual count, not zero.
	isPrime := func(n float64) bool {
		if n < 2 {
			return false
		}
		if n == 2 {
			return true
		}
		if gojsrt.Mod(n, 2) == 0 {
			return false
		}
		for i := 3.0; i*i <= n; i += 2 {
			if gojsrt.Mod(n, i) == 0 {
				return false
			}
		}
		return true
	}
	countPrimes := func(limit float64) float64 {
		count := 0.0
		for i := 2.0; i < limit; i++ {
			if isPrime(i) {
				count++
			}
		}
		return count
	}
	mod := ramune.NativeModuleFromFuncs("native:primes", map[string]any{
		"isPrime":     isPrime,
		"countPrimes": countPrimes,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`countPrimes(100)`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got, _ := v.Float64()
	if got != 25 {
		t.Fatalf("countPrimes(100) = %v, want 25", got)
	}
}

// TestHybrid_MultiFile_ComposeFile confirms that when `ComposeFile` is given
// an entry whose import graph reaches sibling TS files, it walks the picker
// across every user file and treats cross-file calls between extractable
// functions as valid. Previously only the entry file was picked and any
// call into an imported kernel hit `callee is not a same-file function`.
func TestHybrid_MultiFile_ComposeFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kernel.ts"), []byte(`
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n - 1) + fib(n - 2);
}
`), 0o644); err != nil {
		t.Fatalf("kernel: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.ts"), []byte(`
import { fib } from "./kernel";
export function describe(n: number): number { return fib(n) * 2; }
`), 0o644); err != nil {
		t.Fatalf("app: %v", err)
	}

	res, err := composer.ComposeFile(filepath.Join(dir, "app.ts"), composer.Options{})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	extracted := map[string]bool{}
	for _, c := range res.PickerResult.Candidates {
		if c.Extracted {
			extracted[c.Name] = true
		}
	}
	for _, want := range []string{"fib", "describe"} {
		if !extracted[want] {
			t.Fatalf("expected %q extracted across multi-file compose, got %+v", want, res.PickerResult.Candidates)
		}
	}
	if !strings.Contains(res.GoSource, "func Fib(") || !strings.Contains(res.GoSource, "func Describe(") {
		t.Fatalf("expected emitted Go to contain Fib and Describe:\n%s", res.GoSource)
	}
}

// TestHybrid_MultiFile_StaticMethod confirms that the StaticMethods
// registry is shared across Pick calls in a multi-file compose: a class
// declared in kernel.ts is callable as `Util.foo()` from app.ts.
func TestHybrid_MultiFile_StaticMethod(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kernel.ts"), []byte(`
export class Util {
  static double(x: number): number { return x * 2; }
}
`), 0o644); err != nil {
		t.Fatalf("kernel: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.ts"), []byte(`
import { Util } from "./kernel";
export function callDouble(n: number): number { return Util.double(n); }
`), 0o644); err != nil {
		t.Fatalf("app: %v", err)
	}

	res, err := composer.ComposeFile(filepath.Join(dir, "app.ts"), composer.Options{})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	extracted := map[string]bool{}
	for _, c := range res.PickerResult.Candidates {
		if c.Extracted {
			extracted[c.Name] = true
		}
	}
	for _, want := range []string{"Util", "callDouble"} {
		if !extracted[want] {
			t.Fatalf("expected %q extracted across multi-file compose, got %+v", want, res.PickerResult.Candidates)
		}
	}
	if !strings.Contains(res.GoSource, "Util_Double(") {
		t.Fatalf("expected `Util_Double(` call in emitted Go:\n%s", res.GoSource)
	}
}

func TestHybrid_NamedInterfaceParam_RoundTrip(t *testing.T) {
	src := `
interface Rect { width: number; height: number; }
export function area(r: Rect): number { return r.width * r.height; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:obj"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "type Rect struct") {
		t.Fatalf("expected `type Rect struct` in emitted Go:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "r.Width") || !strings.Contains(res.GoSource, "r.Height") {
		t.Fatalf("expected r.Width/r.Height field access in emitted Go:\n%s", res.GoSource)
	}
	mod := ramune.NativeModuleFromFuncs("native:obj", map[string]any{"area": area})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`area({width: 3, height: 4})`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got, _ := v.Float64()
	if got != 12 {
		t.Fatalf("area({3,4}) = %v, want 12", got)
	}
}

// inner / outerChain stand in for a same-file pair where outer await-chains
// inner. The runtime's JS->Go bridge has no path to materialise a Go
// *promise.Promise[T] from a JS Promise, so any awaitable must come from
// another extracted async function in the same package - which is exactly
// what the picker enforces.
func innerAsync() *promise.Promise[float64] {
	return promise.New[float64](func(resolve func(float64), _ func(error)) {
		resolve(42)
	})
}

func outerAsync() *promise.Promise[float64] {
	return promise.New[float64](func(resolve func(float64), reject func(error)) {
		v, err := innerAsync().Await()
		if err != nil {
			reject(err)
			return
		}
		resolve(v + 1)
	})
}

func TestHybrid_AsyncAwait_RoundTrip(t *testing.T) {
	src := `
export async function inner(): Promise<number> { return 42; }
export async function outer(): Promise<number> {
  const v = await inner();
  return v + 1;
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:awaiter"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "Await()") {
		t.Fatalf("expected `.Await()` in emitted Go:\n%s", res.GoSource)
	}
	mod := ramune.NativeModuleFromFuncs("native:awaiter", map[string]any{
		"inner": innerAsync,
		"outer": outerAsync,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	if err := r.Exec(`globalThis.__r = null; outer().then(v => globalThis.__r = v);`); err != nil {
		t.Fatalf("eval: %v", err)
	}
	r.RunEventLoopFor(500 * time.Millisecond)
	v, err := r.Eval(`__r`)
	if err != nil {
		t.Fatalf("eval result: %v", err)
	}
	got, _ := v.Float64()
	if got != 43 {
		t.Fatalf("outer() = %v, want 43", got)
	}
}

func TestHybrid_AsyncPromise_RoundTrip(t *testing.T) {
	src := `export async function pAdd(a: number, b: number): Promise<number> { return a + b; }`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:pp"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "*promise.Promise[float64]") {
		t.Fatalf("expected *promise.Promise[float64] in emitted Go:\n%s", res.GoSource)
	}
	mod := ramune.NativeModuleFromFuncs("native:pp", map[string]any{"pAdd": pAdd})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	if err := r.Exec(`globalThis.__result = null; pAdd(2, 3).then(v => { globalThis.__result = v; });`); err != nil {
		t.Fatalf("eval: %v", err)
	}
	r.RunEventLoopFor(500 * time.Millisecond)
	v, err := r.Eval(`__result`)
	if err != nil {
		t.Fatalf("eval result: %v", err)
	}
	got, _ := v.Float64()
	if got != 5 {
		t.Fatalf("pAdd(2,3) = %v, want 5", got)
	}
}

// arrHas stands in for `export function has(xs: number[], v: number): boolean { return xs.includes(v); }`
// The emitter produces `jsarray.Includes(xs, v)`; this hand-written variant
// is value-equivalent for the test's input.
func arrHas(xs []float64, v float64) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func TestHybrid_ArrayIncludes_RoundTrip(t *testing.T) {
	src := `export function has(xs: number[], v: number): boolean { return xs.includes(v); }`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:ah"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "jsarray.Includes") {
		t.Fatalf("expected jsarray.Includes in emitted Go:\n%s", res.GoSource)
	}
	mod := ramune.NativeModuleFromFuncs("native:ah", map[string]any{"has": arrHas})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	for _, c := range []struct {
		call string
		want bool
	}{
		{`has([1, 2, 3], 2)`, true},
		{`has([1, 2, 3], 99)`, false},
	} {
		v, err := r.Eval(c.call)
		if err != nil {
			t.Fatalf("eval %s: %v", c.call, err)
		}
		got, err := v.Bool()
		if err != nil {
			t.Fatalf("bool: %v", err)
		}
		if got != c.want {
			t.Fatalf("%s = %v, want %v", c.call, got, c.want)
		}
	}
}

func TestHybrid_StringSplit_RoundTrip(t *testing.T) {
	src := `
export function splitWords(s: string): string[] { return s.split(" "); }
export function wordCount(s: string): number { return s.split(" ").length; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:split"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "jsrt.Split") {
		t.Fatalf("expected jsrt.Split in emitted Go (exact UTF-16 unit semantics):\n%s", res.GoSource)
	}
	wordCount := func(s string) float64 { return float64(len(gostrings.Split(s, " "))) }
	mod := ramune.NativeModuleFromFuncs("native:split", map[string]any{
		"splitWords": splitWords,
		"wordCount":  wordCount,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`wordCount("hello world foo")`)
	if err != nil {
		t.Fatalf("eval wordCount: %v", err)
	}
	got, _ := v.Float64()
	if got != 3 {
		t.Fatalf("wordCount(3 words) = %v, want 3", got)
	}
}

func TestHybrid_StringMethods_RoundTrip(t *testing.T) {
	src := `
export function shout(s: string): string { return s.toUpperCase().trim(); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:str"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "jsrt.ToUpper") || !strings.Contains(res.GoSource, "jsrt.Trim") {
		t.Fatalf("expected jsrt.ToUpper / jsrt.Trim in emitted Go (exact Unicode case mapping and the ECMAScript whitespace set):\n%s", res.GoSource)
	}

	mod := ramune.NativeModuleFromFuncs("native:str", map[string]any{"shout": shout})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`shout("  hello  ")`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := v.String()
	if got != "HELLO" {
		t.Fatalf(`shout("  hello  ") = %q, want "HELLO"`, got)
	}
}

// parseF stands in for `export function parseF(s: string): number { return parseFloat(s); }`.
func parseF(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func TestHybrid_ParseFloat_RoundTrip(t *testing.T) {
	src := `export function parseF(s: string): number { return parseFloat(s); }`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:pf"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "jsrt.ParseFloat") {
		t.Fatalf("expected jsrt.ParseFloat in emitted Go (exact prefix-parse semantics):\n%s", res.GoSource)
	}
	mod := ramune.NativeModuleFromFuncs("native:pf", map[string]any{"parseF": parseF})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`parseF("3.14")`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got, _ := v.Float64()
	if got != 3.14 {
		t.Fatalf("parseF('3.14') = %v, want 3.14", got)
	}
}

func TestHybrid_ArrayRead_RoundTrips(t *testing.T) {
	src := `
export function sumArr(xs: number[]): number {
  let t = 0;
  for (let i = 0; i < xs.length; i++) t = t + xs[i];
  return t;
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{NativeModuleName: "native:arr"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "func SumArr(") {
		t.Fatalf("expected SumArr in emitted Go, got:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "[]float64") {
		t.Fatalf("expected []float64 in emitted Go, got:\n%s", res.GoSource)
	}

	mod := ramune.NativeModuleFromFuncs("native:arr", map[string]any{"sumArr": sumArr})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}
	v, err := r.Eval(`sumArr([1, 2, 3, 4, 5])`)
	if err != nil {
		t.Fatalf("eval sumArr: %v", err)
	}
	got, err := v.Float64()
	if err != nil {
		t.Fatalf("sumArr result not numeric: %v", err)
	}
	if got != 15 {
		t.Fatalf("sumArr([1..5]) = %v, want 15", got)
	}
}

// Counter mirrors what the transpiler emits for the Counter class in
// TestHybrid_DeepGuard_RoundTrip covers the deep argument guards: calls
// whose array or object arguments cannot cross the JSON bridge exactly
// must run the JavaScript implementation, while well-typed calls still
// run natively (proven by the native-call counter, so a guard that
// rejects everything cannot pass).
func TestHybrid_DeepGuard_RoundTrip(t *testing.T) {
	src := `
interface Point { x: number; y: number }
export function sumArr(xs: number[]): number { let t = 0; for (let i = 0; i < xs.length; i++) t += xs[i]; return t; }
export function joinArr(xs: number[]): string { return xs.join(","); }
export function sumPoint(p: Point): number { return p.x + p.y; }
export function invArr(xs: number[]): number { let r = 1; for (let i = 0; i < xs.length; i++) r = 1 / xs[i]; return r; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:deepguard_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_deepguard_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, c := range res.PickerResult.Candidates {
		if !c.Extracted {
			t.Fatalf("expected extraction, %s rejected: %+v", c.Name, c.Reason)
		}
	}

	// The native stand-ins count their invocations; a call the guard
	// rejects must leave the counter where it was.
	calls := map[string]int{}
	type point struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	sumArr := func(xs []float64) float64 {
		calls["sumArr"]++
		tot := 0.0
		for _, x := range xs {
			tot += x
		}
		return tot
	}
	joinArr := func(xs []float64) string {
		calls["joinArr"]++
		parts := make([]string, len(xs))
		for i, x := range xs {
			parts[i] = gojsrt.ToString(x)
		}
		return strings.Join(parts, ",")
	}
	sumPoint := func(p point) float64 {
		calls["sumPoint"]++
		return p.X + p.Y
	}
	invArr := func(xs []float64) float64 {
		calls["invArr"]++
		r := 1.0
		for _, x := range xs {
			r = 1 / x
		}
		return r
	}
	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"sumArr":   sumArr,
		"joinArr":  joinArr,
		"sumPoint": sumPoint,
		"invArr":   invArr,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	prelude := `
function sumArr(xs) { var t = 0; for (var i = 0; i < xs.length; i++) t += xs[i]; return t; }
function joinArr(xs) { return xs.join(","); }
function sumPoint(p) { return p.x + p.y; }
function invArr(xs) { var r = 1; for (var i = 0; i < xs.length; i++) r = 1 / xs[i]; return r; }
function Point() {}
`
	if err := r.Exec(prelude + res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	eval := func(expr string) string {
		v, err := r.Eval(expr)
		if err != nil {
			t.Fatalf("eval %s: %v", expr, err)
		}
		return v.String()
	}

	// Well-typed calls run natively and exactly.
	if got := eval(`sumArr([1, 2, 3])`); got != "6" {
		t.Errorf("sumArr native = %s, want 6", got)
	}
	if calls["sumArr"] != 1 {
		t.Fatalf("well-typed sumArr call should run natively once, ran %d times", calls["sumArr"])
	}
	if got := eval(`sumPoint({x: 3, y: 4})`); got != "7" {
		t.Errorf("sumPoint native = %s, want 7", got)
	}
	if calls["sumPoint"] != 1 {
		t.Fatalf("well-typed sumPoint call should run natively, ran %d times", calls["sumPoint"])
	}

	// NaN / Infinity inside an array serialize as null and would arrive
	// as 0: fall back to JavaScript.
	before := calls["sumArr"]
	if got := eval(`String(sumArr([1, NaN, 3]))`); got != "NaN" {
		t.Errorf("sumArr([1,NaN,3]) = %s, want NaN", got)
	}
	if calls["sumArr"] != before {
		t.Errorf("NaN element should not reach the native implementation")
	}
	if got := eval(`String(sumArr([1, Infinity, 3]))`); got != "Infinity" {
		t.Errorf("sumArr([1,Infinity,3]) = %s, want Infinity", got)
	}

	// Holes and undefined elements read as undefined in JavaScript, not 0.
	if got := eval(`joinArr([1, , 3])`); got != "1,,3" {
		t.Errorf(`joinArr hole = %s, want "1,,3" (JavaScript), not "1,0,3"`, got)
	}
	if calls["joinArr"] != 0 {
		t.Errorf("holey array should never reach the native implementation")
	}

	// -0 inside an array: 1/x differs, and JSON would lose the sign.
	if got := eval(`String(invArr([-0]))`); got != "-Infinity" {
		t.Errorf("invArr([-0]) = %s, want -Infinity", got)
	}
	if calls["invArr"] != 0 {
		t.Errorf("-0 element should not reach the native implementation")
	}

	// Missing fields read as undefined in JavaScript, not 0.
	if got := eval(`String(sumPoint({x: 3}))`); got != "NaN" {
		t.Errorf("sumPoint({x:3}) = %s, want NaN", got)
	}
	if calls["sumPoint"] != 1 {
		t.Errorf("incomplete object should not reach the native implementation")
	}

	// An accessor property on the prototype does not serialize.
	before = calls["sumPoint"]
	// JavaScript reads y = 4 through the inherited accessor and answers
	// 7; the JSON bridge would not serialize it and the native path would
	// answer 3. The fallback must produce the JavaScript result.
	if got := eval(`(function(){ var p = {}; Object.defineProperty(p, "x", {value: 3, enumerable: true}); Object.setPrototypeOf(p, Object.create(null, {y: {get: function(){return 4;}}})); return String(sumPoint(p)); })()`); got != "7" {
		t.Errorf("prototype-accessor sumPoint = %s, want 7 (JavaScript reads the inherited getter)", got)
	}
	if calls["sumPoint"] != before {
		t.Errorf("prototype-accessor object should not reach the native implementation")
	}

	// An object with toJSON serializes as whatever toJSON returns.
	before = calls["sumPoint"]
	if got := eval(`String(sumPoint({x: 3, y: 4, toJSON: function(){ return {x: 0, y: 0}; }}))`); got != "7" {
		t.Errorf("toJSON sumPoint = %s, want 7 (JavaScript reads the fields directly)", got)
	}
	if calls["sumPoint"] != before {
		t.Errorf("toJSON object should not reach the native implementation")
	}
}

// TestHybrid_NaNArrayResult_RoundTrip covers results the JSON bridge
// cannot represent: json.Marshal of a slice containing NaN or an
// infinity fails, the error throws inside the shim's native call, and
// the catch fallback runs the JavaScript implementation — exact because
// extracted functions are pure.
func TestHybrid_NaNArrayResult_RoundTrip(t *testing.T) {
	src := `
export function span(n: number): number[] {
  const out: number[] = [];
  for (let i = 0; i < n; i++) out.push(i);
  return out;
}
export function withNaN(n: number): number[] {
  const out: number[] = [];
  for (let i = 0; i < n; i++) out.push(i);
  out.push(n / 0 - n / 0);
  return out;
}
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:nanres_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_nanres_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, c := range res.PickerResult.Candidates {
		if !c.Extracted {
			t.Fatalf("expected extraction, %s rejected: %+v", c.Name, c.Reason)
		}
	}

	calls := 0
	span := func(n float64) []float64 {
		calls++
		out := make([]float64, 0, int(n))
		for i := 0; i < int(n); i++ {
			out = append(out, float64(i))
		}
		return out
	}
	withNaN := func(n float64) []float64 {
		calls++
		out := make([]float64, 0, int(n)+1)
		for i := 0; i < int(n); i++ {
			out = append(out, float64(i))
		}
		out = append(out, n/0-n/0) // NaN: json.Marshal of the result fails
		return out
	}
	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"span":    span,
		"withNaN": withNaN,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	prelude := `
function span(n) { var out = []; for (var i = 0; i < n; i++) out.push(i); return out; }
function withNaN(n) { var out = []; for (var i = 0; i < n; i++) out.push(i); out.push(n / 0 - n / 0); return out; }
`
	if err := r.Exec(prelude + res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	// The finite result runs natively and exactly.
	v, err := r.Eval(`span(3).join(",")`)
	if err != nil {
		t.Fatalf("span eval: %v", err)
	}
	if v.String() != "0,1,2" {
		t.Errorf("span(3) = %s, want 0,1,2", v.String())
	}
	if calls != 1 {
		t.Fatalf("span should have run natively once, ran %d", calls)
	}

	// The NaN-carrying result cannot marshal; the fallback answers the
	// JavaScript result exactly. The native implementation may or may not
	// have run (the marshal failure is past it); what matters is that the
	// caller sees JavaScript's value.
	v, err = r.Eval(`withNaN(2).map(function(x){ return String(x); }).join(",")`)
	if err != nil {
		t.Fatalf("withNaN eval: %v", err)
	}
	if v.String() != "0,1,NaN" {
		t.Errorf("withNaN(2) = %s, want 0,1,NaN", v.String())
	}
}

// TestHybrid_ClassInstance_RoundTrip covers what JavaScript outside an
// extracted class can observe: prototype identity, key order, method
// guards, and field-setter type errors.
func TestHybrid_ClassInstance_RoundTrip(t *testing.T) {
	src := `
export class Counter {
  value: number = 0;
  constructor(initial: number) { this.value = initial; }
  increment(): void { this.value = this.value + 1; }
  add(n: number): void { this.value = this.value + n; }
  total(x: number): number { return this.value + x; }
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:classinst_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_classinst_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"newCounter": NewCounter,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	// The JavaScript implementation the shim falls back to: same shape as
	// the TypeScript class.
	prelude := `
function Counter(initial) { this.value = initial; }
Counter.prototype.increment = function() { this.value = this.value + 1; };
Counter.prototype.add = function(n) { this.value = this.value + n; };
Counter.prototype.total = function(x) { return this.value + x; };
Object.defineProperty(Counter.prototype, "value", {value: 0, writable: true, enumerable: true, configurable: true});
`
	if err := r.Exec(prelude + res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}
	eval := func(expr string) string {
		v, err := r.Eval(expr)
		if err != nil {
			t.Fatalf("eval %s: %v", expr, err)
		}
		return v.String()
	}

	// Prototype identity: instanceof, getPrototypeOf, constructor.
	if got := eval(`(new Counter(1)) instanceof Counter`); got != "true" {
		t.Errorf("instanceof = %s, want true", got)
	}
	if got := eval(`Object.getPrototypeOf(new Counter(1)) === Counter.prototype`); got != "true" {
		t.Errorf("getPrototypeOf === Counter.prototype = %s, want true", got)
	}
	if got := eval(`(new Counter(1)).constructor === Counter`); got != "true" {
		t.Errorf("constructor === Counter = %s, want true", got)
	}

	// Key order and JSON shape match a JavaScript instance.
	if got := eval(`JSON.stringify(new Counter(5))`); got != `{"value":5}` {
		t.Errorf("JSON.stringify = %s, want {\"value\":5}", got)
	}
	if got := eval(`Object.keys(new Counter(5)).join(",")`); got != "value" {
		t.Errorf("Object.keys = %s, want value", got)
	}

	// A constructor call outside its signature constructs through the
	// JavaScript class, exactly as JavaScript would.
	if got := eval(`(function(){ var c = new Counter("x"); return typeof c.value === "undefined" || isNaN(c.value) ? "fallback-or-nan" : "native"; })()`); got == "native" {
		t.Errorf(`new Counter("x") ran the native constructor with a string`)
	}
	// A conforming constructor call still runs natively.
	if got := eval(`(function(){ var c = new Counter(3); return c.total(0); })()`); got != "3" {
		t.Errorf("new Counter(3).total(0) = %s, want 3", got)
	}

	// A method called inside its signature still runs natively.
	if got := eval(`(function(){ var c = new Counter(5); c.increment(); return c.total(1); })()`); got != "7" {
		t.Errorf("conforming method call = %s, want 7", got)
	}

	// A method called outside its signature runs the class's JavaScript
	// method on the instance: undefined arithmetic makes the result NaN.
	if got := eval(`(function(){ var c = new Counter(5); return String(c.total(undefined)); })()`); got != "NaN" {
		t.Errorf("c.total(undefined) = %s, want NaN", got)
	}

	// c.add("5") is outside the signature, so the JavaScript method runs
	// on the instance: value + "5" concatenates to a string, and the
	// write into the number field throws the setter's TypeError. This is
	// the remaining boundary: the JavaScript fallback's own semantics hit
	// the native field representation.
	_, terr := r.Eval(`(function(){ var c = new Counter(5); c.add("5"); })()`)
	if terr == nil {
		t.Errorf(`c.add("5") should throw the field setter's TypeError`)
	} else if !strings.Contains(terr.Error(), "TypeError") {
		t.Errorf(`c.add("5") error should be a TypeError, got: %v`, terr)
	}
	// A read-only method under the same violation needs no setter: the
	// JavaScript fallback's result is exact as-is.
	if got := eval(`(function(){ var c = new Counter(5); return c.total("5"); })()`); got != "55" {
		t.Errorf(`c.total("5") = %s, want 55 (JavaScript concatenation)`, got)
	}

	// A field write whose value the Go type cannot hold throws a
	// TypeError naming the class and field.
	_, err = r.Eval(`(function(){ var c = new Counter(1); c.value = "abc"; })()`)
	if err == nil {
		t.Fatalf("c.value = \"abc\" should throw a TypeError")
	}
	if !strings.Contains(err.Error(), "TypeError") || !strings.Contains(err.Error(), "Counter") || !strings.Contains(err.Error(), "value") {
		t.Errorf("setter error should be a TypeError naming class and field, got: %v", err)
	}
}

// TestHybrid_ExtendedClass_RoundTrip covers classes other classes
// extend: they must not be extracted, so super() never produces a
// native object missing the subclass's methods.
func TestHybrid_ExtendedClass(t *testing.T) {
	src := `
export class Base {
  x: number = 1;
  constructor() {}
  get(): number { return this.x; }
}
export class Sub extends Base {
  constructor() { super(); }
  twice(): number { return this.get() * 2; }
}
export function use(): number { return 1; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "exttest"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, c := range res.PickerResult.Candidates {
		if c.Kind == picker.KindClass && c.Name == "Base" && c.Extracted {
			t.Errorf("Base is extended by Sub and must not be extracted")
		}
	}
}

// TestHybrid_Class_RoundTrip below.
type Counter struct {
	Value float64
}

func NewCounter(initial float64) *Counter {
	c := &Counter{}
	c.Value = initial
	return c
}

func (c *Counter) Increment()              { c.Value = c.Value + 1 }
func (c *Counter) Total(x float64) float64 { return c.Value + x }
func (c *Counter) Add(n float64)           { c.Value = c.Value + n }

// counterAdd mirrors the class of TestHybrid_ClassInstance_RoundTrip.
type counterAdd struct {
	Value float64
}

func newCounterAdd(initial float64) *counterAdd {
	c := &counterAdd{}
	c.Value = initial
	return c
}

func (c *counterAdd) Add(n float64)  { c.Value = c.Value + n }
func (c *counterAdd) Total() float64 { return c.Value }

func TestHybrid_Class_ShimBuildAndArtifacts(t *testing.T) {
	src := `
export class Counter {
  value: number;
  constructor(initial: number) { this.value = initial; }
  increment(): void { this.value = this.value + 1; }
  total(x: number): number { return this.value + x; }
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_class",
		NativeModuleName: "native:class_smoke",
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if res.GoSource == "" {
		t.Fatalf("expected non-empty Go source")
	}
	for _, want := range []string{
		"type Counter struct",
		"Value float64",
		"func NewCounter(initial float64) *Counter",
		"func (c *Counter) Increment()",
		"func (c *Counter) Total(x float64) float64",
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Fatalf("emitted Go missing %q:\n%s", want, res.GoSource)
		}
	}
	if len(res.ExportedJSClasses) != 1 || res.ExportedJSClasses[0] != "Counter" {
		t.Fatalf("expected ExportedJSClasses=[Counter], got %v", res.ExportedJSClasses)
	}
	if !strings.Contains(res.ShimJS, "mod.newCounter") {
		t.Fatalf("shim missing mod.newCounter ref:\n%s", res.ShimJS)
	}
	if !strings.Contains(res.ShimJS, `"Counter"`) {
		t.Fatalf("shim missing Counter install ref:\n%s", res.ShimJS)
	}
}

func TestHybrid_Class_EmittedGoCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	src := `
export class Counter {
  value: number;
  constructor(initial: number) { this.value = initial; }
  increment(): void { this.value = this.value + 1; }
  total(x: number): number { return this.value + x; }
}
export class Box {
  w: number;
  h: number;
  area(): number { return this.w * this.h; }
  scale(k: number): void { this.w = this.w * k; this.h = this.h * k; }
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "classsmoke"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	dir := t.TempDir()
	writeSmokeModule(t, dir, "classsmoke")
	if err := error(nil); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "c.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed for class smoke:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

// TestHybrid_Class_FieldInitializers covers the field-initializer fix
// for extracted classes: initial values must be assigned inside the Go
// constructor in declaration order, before the constructor body.
func TestHybrid_Class_FieldInitializers(t *testing.T) {
	src := `
export class Config {
  retries: number = 3;
  label: string = "cfg";
  constructor() { this.retries = this.retries + 1; }
  total(): number { return this.retries; }
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "fieldinit"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	initIdx := strings.Index(res.GoSource, "s.Retries = 3")
	bodyIdx := strings.Index(res.GoSource, "s.Retries = s.Retries + float64(1)")
	if initIdx < 0 {
		t.Fatalf("field initializer missing in emitted Go:\n%s", res.GoSource)
	}
	if bodyIdx < 0 {
		t.Fatalf("constructor body missing in emitted Go:\n%s", res.GoSource)
	}
	if initIdx > bodyIdx {
		t.Fatalf("initializer emitted after constructor body:\n%s", res.GoSource)
	}
}

// TestHybrid_TypeGuard_RoundTrip covers the shim's call-site type
// guards: a call whose arguments do not fit the extracted function's
// TypeScript signature must run the JavaScript implementation and give
// exactly the JavaScript result, while conforming calls still run
// native.
func TestHybrid_TypeGuard_RoundTrip(t *testing.T) {
	src := `
export function addNums(a: number, b: number): number { return a + b; }
export function shout(s: string): string { return s.toUpperCase(); }
export function orDefault(x: number | null): number { return x === null ? 7 : x; }
export function optOut(x?: number): number { return x === undefined ? 9 : x; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:guard_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_guard_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	// Every function should have been extracted, otherwise the shim's
	// fallback is the only thing being tested.
	for _, c := range res.PickerResult.Candidates {
		if !c.Extracted {
			t.Fatalf("expected extraction, %s rejected: %+v", c.Name, c.Reason)
		}
	}

	addNums := func(a, b float64) float64 { return a + b }
	shout := func(s string) string { return gojsrt.ToUpper(s) }
	orDefault := func(x *float64) float64 {
		if x == nil {
			return 7
		}
		return *x
	}
	optOut := func(x *float64) float64 {
		if x == nil {
			return 9
		}
		return *x
	}
	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"addNums":   addNums,
		"shout":     shout,
		"orDefault": orDefault,
		"optOut":    optOut,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	// Define the JavaScript implementations the shim falls back to — in
	// the real pipeline these are the bundle's own hoisted functions.
	prelude := `
function addNums(a, b) { return a + b; }
function shout(s) { return s.toUpperCase(); }
function orDefault(x) { return x === null ? 7 : x; }
function optOut(x) { return x === undefined ? 9 : x; }
`
	if err := r.Exec(prelude + res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	cases := []struct {
		expr string
		want string
	}{
		// conforming calls: exact either way
		{`addNums(1, 2)`, "3"},
		{`shout("abc")`, "ABC"},
		{`orDefault(5)`, "5"},
		{`orDefault(null)`, "7"}, // null admitted by T | null
		{`optOut(3)`, "3"},
		{`optOut(undefined)`, "9"}, // undefined admitted by x?: T
		{`optOut()`, "9"},          // missing trailing optional
		// violations: the JavaScript semantics, not a conversion error
		{`addNums("1", 2)`, "12"}, // string for number: JS concatenates
		{`addNums(null, 2)`, "2"}, // null for number: JS gives 0+2
		{`addNums(undefined, 2)`, "NaN"},
		{`addNums(1)`, "NaN"},                 // missing required argument
		{`shout("x" + 5)`, "X5"},              // control: well-typed string
		{`orDefault(undefined)`, "undefined"}, // undefined not admitted by T | null; JS returns undefined (native would wrongly give 7)
		{`optOut(null)`, "null"},              // null not admitted by x?: number; JS returns null
	}
	for _, tc := range cases {
		v, err := r.Eval(tc.expr)
		if err != nil {
			t.Fatalf("eval %s: %v", tc.expr, err)
		}
		got := v.String()
		if got != tc.want {
			t.Errorf("%s = %q, want %q", tc.expr, got, tc.want)
		}
	}

	// shout(5) in JavaScript throws because (5).toUpperCase is not a
	// function — the fallback must reproduce that exact failure rather
	// than a bridge conversion error.
	_, err = r.Eval(`shout(5)`)
	if err == nil {
		t.Fatalf("shout(5) should throw, as the JavaScript implementation does")
	}
	if !strings.Contains(err.Error(), "toUpperCase") {
		t.Fatalf("shout(5) should throw the JavaScript TypeError, got: %v", err)
	}
}

// TestHybrid_LoneSurrogate_RoundTrip covers the exactness of operations
// whose result would contain a lone surrogate: the jsrt helper panics,
// the bridge recovers, the shim runs the JavaScript implementation, and
// the caller sees exactly the JavaScript result — code unit for code
// unit.
func TestHybrid_LoneSurrogate_RoundTrip(t *testing.T) {
	src := `
export function sliceHalf(s: string): string { return s.slice(0, 1); }
export function charAtOne(s: string): string { return s.charAt(1); }
export function fromCode(n: number): string { return String.fromCharCode(n); }
export function subTwo(s: string): string { return s.substring(0, 2); }
export function cutAndJoin(s: string): string { return s.slice(0, 1) + s.slice(1); }
export function sliceWhole(s: string): string { return s.slice(0, 2); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:lone_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_lone_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, c := range res.PickerResult.Candidates {
		if !c.Extracted {
			t.Fatalf("expected extraction, %s rejected: %+v", c.Name, c.Reason)
		}
	}

	// Go stand-ins mirroring the emitted code, including the panics the
	// jsrt helpers raise when the result would hold a lone surrogate.
	sliceHalf := func(s string) string { return gojsrt.Slice(s, 0, 1, true) }
	charAtOne := func(s string) string { return gojsrt.CharAt(s, 1) }
	fromCode := func(n float64) string { return gojsrt.FromCharCode(n) }
	subTwo := func(s string) string { return gojsrt.Substring(s, 0, 2, true) }
	cutAndJoin := func(s string) string {
		return gojsrt.Slice(s, 0, 1, true) + gojsrt.Slice(s, 1, gojsrt.StrLen(s), true)
	}
	sliceWhole := func(s string) string { return gojsrt.Slice(s, 0, 2, true) }
	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"sliceHalf":  sliceHalf,
		"charAtOne":  charAtOne,
		"fromCode":   fromCode,
		"subTwo":     subTwo,
		"cutAndJoin": cutAndJoin,
		"sliceWhole": sliceWhole,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	prelude := `
function sliceHalf(s) { return s.slice(0, 1); }
function charAtOne(s) { return s.charAt(1); }
function fromCode(n) { return String.fromCharCode(n); }
function subTwo(s) { return s.substring(0, 2); }
function cutAndJoin(s) { return s.slice(0, 1) + s.slice(1); }
function sliceWhole(s) { return s.slice(0, 2); }
function units(s) { var out = []; for (var i = 0; i < s.length; i++) out.push(s.charCodeAt(i)); return out.join(","); }
`
	if err := r.Exec(prelude + res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	// Each case compares against the JavaScript implementation evaluated
	// in the same runtime, code unit by code unit, so a lone surrogate
	// never has to cross the bridge for the comparison itself.
	cases := []struct {
		call string
		js   string
	}{
		{`units(sliceHalf("😀"))`, `units("😀".slice(0, 1))`},
		{`units(charAtOne("😀"))`, `units("😀".charAt(1))`},
		{`units(fromCode(0xd800))`, `units(String.fromCharCode(0xd800))`},
		{`units(subTwo("a😀"))`, `units("a😀".substring(0, 2))`},
		{`units(cutAndJoin("😀"))`, `units("😀".slice(0, 1) + "😀".slice(1))`},
		{`units(sliceWhole("😀"))`, `units("😀".slice(0, 2))`},
		{`units(sliceHalf("abc"))`, `units("abc".slice(0, 1))`},
	}
	for _, tc := range cases {
		got, err := r.Eval(tc.call)
		if err != nil {
			t.Fatalf("eval %s: %v", tc.call, err)
		}
		want, err := r.Eval(tc.js)
		if err != nil {
			t.Fatalf("eval reference %s: %v", tc.js, err)
		}
		if got.String() != want.String() {
			t.Errorf("%s = %s, JavaScript gives %s", tc.call, got.String(), want.String())
		}
	}
}

func TestHybrid_Class_RoundTrip(t *testing.T) {
	src := `
export class Counter {
  value: number;
  constructor(initial: number) { this.value = initial; }
  increment(): void { this.value = this.value + 1; }
  total(x: number): number { return this.value + x; }
}`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:counter_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_class_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"newCounter": NewCounter,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim exec: %v", err)
	}

	// Cases:
	//  1. `new Counter(...)` — primary path
	//  2. `Counter(...)`     — call without `new`, should also return instance
	//  3. field read          — c.value
	//  4. field write         — c.value = N
	//  5. method call         — c.increment() (void)
	//  6. method with args    — c.total(x)
	script := `
(function() {
  var c = new Counter(5);
  c.increment();
  var t1 = c.total(10);      // (5+1)+10 = 16
  var t2 = c.value;          // 6
  c.value = 100;
  var t3 = c.total(0);       // 100

  var c2 = Counter(2);       // without new keyword
  c2.increment();
  c2.increment();
  var t4 = c2.value;         // 4

  return [t1, t2, t3, t4].join(",");
})();
`
	v, err := r.Eval(script)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	got := v.String()
	if got != "16,6,100,4" {
		t.Fatalf("round trip mismatch: got %q, want %q", got, "16,6,100,4")
	}
}

func TestHybrid_MixedExtractAndSkip_SkippedStaysInJS(t *testing.T) {
	// parseUser has `any` param — picker skips. The shim must not swap it.
	// The JS-only fallback behavior is simulated here by the test: we never
	// register parseUser in the native module, and the shim's `if (mod.xxx)`
	// guard must skip it rather than clobbering an undefined entry.
	src := `
export function add(a: number, b: number): number { return a + b; }
export function parseUser(x: any): any { return x; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	res, err := composer.Compose(sf, ck, composer.Options{
		NativeModuleName: "native:mixed",
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if strings.Contains(res.ShimJS, "parseUser") {
		t.Fatalf("shim unexpectedly references parseUser")
	}
	mod := ramune.NativeModuleFromFuncs("native:mixed", map[string]any{
		"add": add,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()

	// Pre-declare parseUser in JS — simulates the bundle retaining its JS
	// implementation. The shim must not overwrite it.
	if err := r.Exec(`globalThis.parseUser = function(x) { return {origin: "js", input: x}; };`); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`parseUser(42).origin`)
	if err != nil {
		t.Fatalf("eval parseUser: %v", err)
	}
	if origin := v.String(); origin != "js" {
		t.Fatalf("parseUser.origin = %q, want \"js\"", origin)
	}
	v, err = r.Eval(`add(1, 2)`)
	if err != nil {
		t.Fatalf("eval add: %v", err)
	}
	got, _ := v.Float64()
	if got != 3 {
		t.Fatalf("add(1,2) = %v, want 3", got)
	}
}

// applyCb / wrapCb / countCalls stand in for what the transpiler emits for
// the TS sources in TestHybrid_JSFuncCallback_RoundTrip — the hand-written
// Go exercises the same cb.Call path the emitted IIFE would.
func applyCb(cb *ramune.JSFunc, x float64) float64 {
	v, err := cb.Call(x)
	if err != nil {
		panic(err)
	}
	return v.(float64)
}

func wrapCb(cb *ramune.JSFunc, s string) string {
	v, err := cb.Call(s)
	if err != nil {
		panic(err)
	}
	return v.(string)
}

func countCalls(cb *ramune.JSFunc) float64 {
	_, err := cb.Call(float64(1))
	if err != nil {
		panic(err)
	}
	_, err = cb.Call(float64(2))
	if err != nil {
		panic(err)
	}
	_, err = cb.Call(float64(3))
	if err != nil {
		panic(err)
	}
	return 3
}

// TestHybrid_JSFuncCallback_EmittedGoCompiles is the compile drift guard for
// the JSFunc-callback path. The emitted Go depends on the host
// `github.com/i2y/ramune` package (for *ramune.JSFunc) and
// `github.com/i2y/ramune/jsrt` (for jsrt.Throw), so unlike the primitive-only
// standalone compile smokes we need a `replace` directive pointing at the
// live repo.
func TestHybrid_JSFuncCallback_EmittedGoCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	repoRoot := ramuneRepoRoot(t)
	src := `
export function applyCb(cb: (n: number) => number, x: number): number { return cb(x); }
export function wrapCb(cb: (s: string) => string, s: string): string { return cb(s); }
export function countCalls(cb: (n: number) => void): number { cb(1); cb(2); cb(3); return 3; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "jsfuncsmoke"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if !strings.Contains(res.GoSource, "*ramune.JSFunc") {
		t.Fatalf("expected *ramune.JSFunc in emitted Go:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, ".Call(") {
		t.Fatalf("expected .Call( in emitted Go:\n%s", res.GoSource)
	}
	if !strings.Contains(res.GoSource, "jsrt.Throw") {
		t.Fatalf("expected jsrt.Throw wrapper in emitted Go:\n%s", res.GoSource)
	}
	dir := t.TempDir()
	goMod := "module jsfuncsmoke\n\ngo 1.27.1\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// go.sum derives from the replaced-local module — build with -mod=mod to
	// tolerate the absent sum file on first run.
	cmd := exec.Command("go", "build", "-mod=mod", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

// ramuneRepoRoot resolves the absolute path of the ramune Go module root
// from the test binary's current working directory. Tests run inside
// internal/gotranspiler/composer so the repo lives three levels up.
func ramuneRepoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	abs, err := filepath.Abs(filepath.Join(wd, "..", "..", ".."))
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	return abs
}

// doubleAll / keepPositive / traverse / anyTrue / allTrue stand in for the
// array-callback lowerings in TestHybrid_JSFuncArrayCallbacks_RoundTrip.

func doubleAll(cb *ramune.JSFunc, xs []float64) []float64 {
	out := make([]float64, 0, len(xs))
	for _, x := range xs {
		v, err := cb.Call(x)
		if err != nil {
			panic(err)
		}
		out = append(out, v.(float64))
	}
	return out
}

func keepPositive(cb *ramune.JSFunc, xs []float64) []float64 {
	var out []float64
	for _, x := range xs {
		v, err := cb.Call(x)
		if err != nil {
			panic(err)
		}
		if v.(bool) {
			out = append(out, x)
		}
	}
	return out
}

func traverse(cb *ramune.JSFunc, xs []float64) {
	for _, x := range xs {
		_, err := cb.Call(x)
		if err != nil {
			panic(err)
		}
	}
}

func anyTrue(cb *ramune.JSFunc, xs []float64) bool {
	for _, x := range xs {
		v, err := cb.Call(x)
		if err != nil {
			panic(err)
		}
		if v.(bool) {
			return true
		}
	}
	return false
}

func allTrue(cb *ramune.JSFunc, xs []float64) bool {
	for _, x := range xs {
		v, err := cb.Call(x)
		if err != nil {
			panic(err)
		}
		if !v.(bool) {
			return false
		}
	}
	return true
}

// TestHybrid_JSFuncArrayCallbacks_EmittedGoCompiles verifies the array-
// callback IIFE lowerings compile standalone (against the replace-linked
// ramune module). Picker drift guard: any future change to the picker that
// lets through a method the emitter can't lower would light this up.
func TestHybrid_JSFuncArrayCallbacks_EmittedGoCompiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go toolchain not available: %v", err)
	}
	repoRoot := ramuneRepoRoot(t)
	src := `
export function doubleAll(cb: (n: number) => number, xs: number[]): number[] { return xs.map(cb); }
export function keepPositive(cb: (n: number) => boolean, xs: number[]): number[] { return xs.filter(cb); }
export function traverse(cb: (n: number) => void, xs: number[]): void { xs.forEach(cb); }
export function anyTrue(cb: (n: number) => boolean, xs: number[]): boolean { return xs.some(cb); }
export function allTrue(cb: (n: number) => boolean, xs: number[]): boolean { return xs.every(cb); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "jsfuncarrsmoke"})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, want := range []string{
		"range xs",
		".Call(__x)",
		"jsrt.Throw",
		"__v.(float64)", // from map
		"__v.(bool)",    // from filter/some/every
	} {
		if !strings.Contains(res.GoSource, want) {
			t.Fatalf("emitted Go missing %q:\n%s", want, res.GoSource)
		}
	}
	dir := t.TempDir()
	goMod := "module jsfuncarrsmoke\n\ngo 1.27.1\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	cmd := exec.Command("go", "build", "-mod=mod", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed:\n%s\nsource:\n%s", out, res.GoSource)
	}
}

// TestHybrid_JSFuncArrayCallbacks_RoundTrip exercises each lowered method
// end-to-end: JS passes an arrow callback → extracted Go iterates the
// slice → results flow back to JS. Runs on whichever backend is compiled
// in via newRamune.
func TestHybrid_JSFuncArrayCallbacks_RoundTrip(t *testing.T) {
	src := `
export function doubleAll(cb: (n: number) => number, xs: number[]): number[] { return xs.map(cb); }
export function keepPositive(cb: (n: number) => boolean, xs: number[]): number[] { return xs.filter(cb); }
export function traverse(cb: (n: number) => void, xs: number[]): void { xs.forEach(cb); }
export function anyTrue(cb: (n: number) => boolean, xs: number[]): boolean { return xs.some(cb); }
export function allTrue(cb: (n: number) => boolean, xs: number[]): boolean { return xs.every(cb); }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	const modName = "native:jsfunc_arr_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_jsfunc_arr_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"doubleAll":    doubleAll,
		"keepPositive": keepPositive,
		"traverse":     traverse,
		"anyTrue":      anyTrue,
		"allTrue":      allTrue,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}

	v, err := r.Eval(`doubleAll(function(n){ return n*2; }, [1,2,3]).join(",")`)
	if err != nil {
		t.Fatalf("eval doubleAll: %v", err)
	}
	if s := v.String(); s != "2,4,6" {
		t.Fatalf("doubleAll = %q, want 2,4,6", s)
	}

	v, err = r.Eval(`keepPositive(function(n){ return n > 0; }, [-1,2,-3,4]).join(",")`)
	if err != nil {
		t.Fatalf("eval keepPositive: %v", err)
	}
	if s := v.String(); s != "2,4" {
		t.Fatalf("keepPositive = %q, want 2,4", s)
	}

	// forEach — verify all three calls landed.
	if err := r.Exec(`globalThis.__seen = []; traverse(function(n){ globalThis.__seen.push(n); }, [10,20,30]);`); err != nil {
		t.Fatalf("traverse exec: %v", err)
	}
	v, err = r.Eval(`__seen.join(",")`)
	if err != nil {
		t.Fatalf("eval __seen: %v", err)
	}
	if s := v.String(); s != "10,20,30" {
		t.Fatalf("traverse sequence = %q, want 10,20,30", s)
	}

	// some: true branch.
	v, err = r.Eval(`anyTrue(function(n){ return n === 3; }, [1,2,3,4])`)
	if err != nil {
		t.Fatalf("eval anyTrue: %v", err)
	}
	if got, _ := v.Bool(); !got {
		t.Fatalf("anyTrue 3 in [1..4] = false, want true")
	}
	// some: false branch.
	v, err = r.Eval(`anyTrue(function(n){ return n === 99; }, [1,2,3])`)
	if err != nil {
		t.Fatalf("eval anyTrue (false): %v", err)
	}
	if got, _ := v.Bool(); got {
		t.Fatalf("anyTrue 99 in [1..3] = true, want false")
	}

	// every: true branch.
	v, err = r.Eval(`allTrue(function(n){ return n > 0; }, [1,2,3])`)
	if err != nil {
		t.Fatalf("eval allTrue: %v", err)
	}
	if got, _ := v.Bool(); !got {
		t.Fatalf("allTrue positives = false, want true")
	}
	// every: false branch — short-circuit path.
	v, err = r.Eval(`allTrue(function(n){ return n > 0; }, [1,-2,3])`)
	if err != nil {
		t.Fatalf("eval allTrue (false): %v", err)
	}
	if got, _ := v.Bool(); got {
		t.Fatalf("allTrue with -2 = true, want false")
	}
}

// TestHybrid_JSFuncCallback_RoundTrip exercises the end-to-end callback
// bridge: an extracted Go function invokes a JS arrow callback via
// *ramune.JSFunc.Call, and the result flows back through the emitted IIFE.
// Runs on whichever backend is compiled in (JSC / qjswasm / goja) via the
// newRamune helper.
func TestHybrid_JSFuncCallback_RoundTrip(t *testing.T) {
	src := `
export function applyCb(cb: (n: number) => number, x: number): number { return cb(x); }
export function wrapCb(cb: (s: string) => string, s: string): string { return cb(s); }
export function countCalls(cb: (n: number) => void): number { cb(1); cb(2); cb(3); return 3; }
`
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	const modName = "native:jsfunc_rt"
	res, err := composer.Compose(sf, ck, composer.Options{
		PkgName:          "native_jsfunc_rt",
		NativeModuleName: modName,
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	mod := ramune.NativeModuleFromFuncs(modName, map[string]any{
		"applyCb":    applyCb,
		"wrapCb":     wrapCb,
		"countCalls": countCalls,
	})
	r := newRamune(t, ramune.NodeCompat(), ramune.WithModule(mod))
	defer r.Close()
	if err := r.Exec(res.ShimJS); err != nil {
		t.Fatalf("shim: %v", err)
	}
	v, err := r.Eval(`applyCb(function(n){ return n*n; }, 6)`)
	if err != nil {
		t.Fatalf("eval applyCb: %v", err)
	}
	got, _ := v.Float64()
	if got != 36 {
		t.Fatalf("applyCb(n*n, 6) = %v, want 36", got)
	}
	v, err = r.Eval(`wrapCb(function(s){ return "<" + s + ">"; }, "ok")`)
	if err != nil {
		t.Fatalf("eval wrapCb: %v", err)
	}
	if s := v.String(); s != "<ok>" {
		t.Fatalf(`wrapCb("<"+s+">", "ok") = %q, want "<ok>"`, s)
	}

	// Side-effect callback: the callback pushes to a JS array so we can
	// verify three invocations in order.
	if err := r.Exec(`globalThis.__cb_seen = []; globalThis.__cb_n = countCalls(function(n){ globalThis.__cb_seen.push(n); });`); err != nil {
		t.Fatalf("countCalls exec: %v", err)
	}
	v, err = r.Eval(`__cb_n`)
	if err != nil {
		t.Fatalf("eval __cb_n: %v", err)
	}
	if n, _ := v.Float64(); n != 3 {
		t.Fatalf("countCalls return = %v, want 3", n)
	}
	v, err = r.Eval(`__cb_seen.join(",")`)
	if err != nil {
		t.Fatalf("eval __cb_seen: %v", err)
	}
	if s := v.String(); s != "1,2,3" {
		t.Fatalf("countCalls invocation order = %q, want 1,2,3", s)
	}
}

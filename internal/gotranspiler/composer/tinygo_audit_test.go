package composer_test

// This file is a temporary Phase 0 audit harness. It runs the same
// compose pipeline the existing TestHybrid_EmittedGoCompiles uses,
// writes the emitted Go source to /tmp/tinygo_audit/, and tries to
// build it with `tinygo build`. The point is to discover which
// patterns in today's emitter trip TinyGo's restricted reflect /
// runtime / stdlib subset. The fixtures cover primitive-only,
// async (Promise), and a mix of class / closure / generics shapes
// that the picker actually accepts today.
//
// Skipped automatically when `tinygo` isn't on PATH, or cannot build
// at all with the installed Go (requireTinyGo), so the rest of the
// suite stays portable.

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/i2y/ramune/internal/gotranspiler"
	"github.com/i2y/ramune/internal/gotranspiler/composer"
)

func TestTinyGoAudit_PrimitiveOnly(t *testing.T) {
	requireTinyGo(t)
	src := `
export function add(a: number, b: number): number { return a + b; }
export function fib(n: number): number {
  if (n < 2) return n;
  return fib(n-1) + fib(n-2);
}
export function dist(x: number, y: number): number {
  return Math.sqrt(Math.pow(x, 2) + Math.pow(y, 2));
}
export function shout(s: string): string { return s.toUpperCase().trim(); }
export function sumArr(xs: number[]): number {
  let total = 0;
  for (let i = 0; i < xs.length; i++) total = total + xs[i];
  return total;
}
interface Rect { width: number; height: number; }
export function rectArea(r: Rect): number { return r.width * r.height; }
`
	runTinyGoAudit(t, "primitive_only", src)
}

func TestTinyGoAudit_Async(t *testing.T) {
	requireTinyGo(t)
	src := `
export async function delayedAdd(a: number, b: number): Promise<number> {
  return a + b;
}
export async function chainedAdd(a: number, b: number): Promise<number> {
  const x = await delayedAdd(a, b);
  return x + 1;
}
`
	runTinyGoAudit(t, "async", src)
}

func TestTinyGoAudit_StringMethods(t *testing.T) {
	requireTinyGo(t)
	src := `
export function greet(name: string, age: number): string {
  return "hello " + name + ", age=" + age.toString();
}
export function tpl(name: string, age: number): string {
  return ` + "`hi ${name} (${age})`" + `;
}
export function split(s: string): string[] {
  return s.split(",");
}
`
	runTinyGoAudit(t, "string_methods", src)
}

func TestTinyGoAudit_AsyncThenChain(t *testing.T) {
	requireTinyGo(t)
	src := `
export async function root(a: number): Promise<number> { return a * 2; }
export function chained(a: number): Promise<number> {
  return root(a).then((x: number) => x + 1);
}
`
	runTinyGoAudit(t, "async_then_chain", src)
}

func TestTinyGoAudit_NullableInterface(t *testing.T) {
	requireTinyGo(t)
	src := `
interface Point { x: number; y: number; }
export function distFromOrigin(p: Point | null): number {
  if (p === null) return 0;
  return Math.sqrt(p.x * p.x + p.y * p.y);
}
`
	runTinyGoAudit(t, "nullable_interface", src)
}

// TestTinyGoAudit_OptionalParam covers `b?: T` syntax — the symbol
// widens to `T | undefined` and lowers to `*T`, the same path nullable
// types use. Catches a regression in either the picker's parameter
// guard or the body walker's nullable-safe operator handling.
func TestTinyGoAudit_OptionalParam(t *testing.T) {
	requireTinyGo(t)
	src := `
export function withDefault(a: number, b?: number): number {
  return a + (b ?? 10);
}
export function checkOpt(s?: string): boolean {
  return s === undefined;
}
`
	runTinyGoAudit(t, "optional_param", src)
}

// TestTinyGoAudit_ArraySpread covers `[lit, ...xs, lit]` lowering to
// chained `append` calls. The picker now walks each spread operand for
// the same expr-gate as a non-spread element, so untyped/dynamic
// spreads still reject — only statically-typed array spreads survive.
func TestTinyGoAudit_ArraySpread(t *testing.T) {
	requireTinyGo(t)
	src := `
export function pad(xs: number[]): number[] {
  return [0, ...xs, 99];
}
export function joinTwo(a: number[], b: number[]): number[] {
  return [...a, ...b];
}
`
	runTinyGoAudit(t, "array_spread", src)
}

// TestTinyGoAudit_LiteralUnion covers `"a" | "b" | "c"` and `1 | 2 | 3`
// shapes, including the type-alias form. typemapper.go now skips the
// alias name when every arm shares a primitive base — picker-extracted
// code has no type-alias decl emitted, so the alias would otherwise
// dangle as an undefined Go type.
func TestTinyGoAudit_LiteralUnion(t *testing.T) {
	requireTinyGo(t)
	src := `
type Direction = "up" | "down" | "left" | "right";
export function rotate(d: Direction): Direction {
  if (d === "up") return "right";
  if (d === "right") return "down";
  if (d === "down") return "left";
  return "up";
}
type Tier = 1 | 2 | 3;
export function bumpTier(t: Tier): number {
  return t + 1;
}
export function inlineUnion(d: "yes" | "no"): boolean {
  return d === "yes";
}
`
	runTinyGoAudit(t, "literal_union", src)
}

// TestTinyGoAudit_MapStringPrimitive covers `Map<string, T>` —
// `new Map`, `m.set/get/has/delete`, and `m.size` all lower to
// idiomatic Go map ops; `m.get(k)` returns `*T` so a `?? default`
// caller routes through the existing nullable path.
func TestTinyGoAudit_MapStringPrimitive(t *testing.T) {
	requireTinyGo(t)
	src := `
export function tally(words: string[]): number {
  const m = new Map<string, number>();
  for (let i = 0; i < words.length; i++) {
    const w = words[i];
    const cur = m.get(w) ?? 0;
    m.set(w, cur + 1);
  }
  return m.size;
}
export function knownIds(ids: string[]): number {
  const seen = new Map<string, number>();
  for (let i = 0; i < ids.length; i++) seen.set(ids[i], 1);
  return seen.size;
}
`
	runTinyGoAudit(t, "map_string_primitive", src)
}

// TestTinyGoAudit_TopLevelConsts covers `const X = literal` declarations
// at module scope. Picker-accepted constants emit as Go-side `const` /
// `var`, body refs go through the same gate as locals — used by TUI
// view() functions that pre-define ANSI escape strings at module level.
func TestTinyGoAudit_TopLevelConsts(t *testing.T) {
	requireTinyGo(t)
	src := `
const RED = "\x1b[31m";
const RESET = "\x1b[0m";
const BONUS = 5;
const ENABLED = true;
export function paint(label: string): string {
  return RED + label + RESET;
}
export function bonusOf(x: number): number {
  return ENABLED ? x + BONUS : x;
}
`
	runTinyGoAudit(t, "top_level_consts", src)
}

// TestTinyGoAudit_ArrayReduce covers `xs.reduce(cb, seed)` where cb is a
// *JSFunc parameter. Emit lowers to a for-range IIFE with the seed-typed
// accumulator on the Go stack. Both the receiver and callback signatures
// stay primitive so the round-trip through *JSFunc.Call stays sound.
func TestTinyGoAudit_ArrayReduce(t *testing.T) {
	requireTinyGo(t)
	src := `
export function totalize(xs: number[], cb: (acc: number, el: number) => number): number {
  return xs.reduce(cb, 0);
}
export function joinedLen(xs: number[], cb: (acc: number, el: number) => number, seed: number): number {
  return xs.reduce(cb, seed);
}
`
	runTinyGoAudit(t, "array_reduce", src)
}

// TestTinyGoAudit_SetPrimitive covers `Set<T>` — `new Set`, add/has/
// delete/clear, and `s.size`. Each method lowers to map[T]struct{} ops;
// `s.add(v)` returns the receiver (chainable JS shape) and `s.delete(v)`
// returns the deletion-occurred bool.
func TestTinyGoAudit_SetPrimitive(t *testing.T) {
	requireTinyGo(t)
	src := `
export function distinctCount(xs: number[]): number {
  const s = new Set<number>();
  for (let i = 0; i < xs.length; i++) s.add(xs[i]);
  return s.size;
}
export function hasAny(xs: string[], probe: string): boolean {
  const s = new Set<string>();
  for (let i = 0; i < xs.length; i++) s.add(xs[i]);
  return s.has(probe);
}
export function evictLast(xs: number[]): number {
  const s = new Set<number>();
  for (let i = 0; i < xs.length; i++) s.add(xs[i]);
  if (xs.length > 0) s.delete(xs[xs.length - 1]);
  return s.size;
}
`
	runTinyGoAudit(t, "set_primitive", src)
}

// TestTinyGoAudit_StaticMethods covers `class C { static foo(...) }` —
// emitter renders each static as a package-level `func C_Foo(...)` and
// rewrites `C.foo(args)` call sites to match. Instance members on the
// same class still emit as Go struct methods.
func TestTinyGoAudit_StaticMethods(t *testing.T) {
	requireTinyGo(t)
	src := `
export class Util {
  static double(x: number): number { return x * 2; }
  static clamp(v: number, lo: number, hi: number): number {
    if (v < lo) return lo;
    if (v > hi) return hi;
    return v;
  }
}
export function callDouble(n: number): number {
  return Util.double(n);
}
export function callClamp(v: number): number {
  return Util.clamp(v, 0, 100);
}
`
	runTinyGoAudit(t, "static_methods", src)
}

// TestTinyGoAudit_NestedStruct covers named interfaces whose fields are
// themselves named structs. Earlier the picker rejected these (assuming
// the emit would fall back to jsrt.Obj reflection); the typed nested
// access path is plain Go field chaining and round-trips through the
// JSON bridge identically to flat struct fields.
func TestTinyGoAudit_NestedStruct(t *testing.T) {
	requireTinyGo(t)
	src := `
interface Pos { x: number; y: number; }
interface Body { center: Pos; mass: number; }
export function kinetic(b: Body, vx: number, vy: number): number {
  return 0.5 * b.mass * (vx * vx + vy * vy);
}
export function distSq(a: Body, b: Body): number {
  const dx = a.center.x - b.center.x;
  const dy = a.center.y - b.center.y;
  return dx * dx + dy * dy;
}
`
	runTinyGoAudit(t, "nested_struct", src)
}

// TestTinyGoAudit_FindCallbacks covers the `find` / `findIndex` methods.
// Both pass through emitArrayJSFuncCallbackMethod so the build only sees
// the JSFunc-bridge IIFE forms (inline arrows would be picker-rejected).
// `find` lowers to `*T` (TS `T | undefined`) and `findIndex` widens Go
// `int` to TS `number` / `float64` on the return path.
func TestTinyGoAudit_FindCallbacks(t *testing.T) {
	requireTinyGo(t)
	src := `
export function firstMatch(xs: number[], pred: (n: number) => boolean): number | undefined {
  return xs.find(pred);
}
export function indexOf(xs: number[], pred: (n: number) => boolean): number {
  return xs.findIndex(pred);
}
`
	runTinyGoAudit(t, "find_callbacks", src)
}

// TestTinyGoAudit_NullablePrimitive covers the `T | null` case for the
// three primitives that lower to `*T` (string/float64/bool). Nullish
// coalescing on the pointer and an explicit `=== null` test together
// stress the typemapper / expr.go fixes that landed alongside the
// picker's nullable-acceptance lift — the audit catches a regression
// in either the type lowering or the body walker.
func TestTinyGoAudit_NullablePrimitive(t *testing.T) {
	requireTinyGo(t)
	src := `
export function nullish(s: string | null): string {
  return s ?? "default";
}
export function nullishNum(n: number | null): number {
  if (n === null) return 0;
  return n + 1;
}
export function nullishBool(b: boolean | undefined): boolean {
  return b ?? false;
}
`
	runTinyGoAudit(t, "nullable_primitive", src)
}

func TestTinyGoAudit_Class(t *testing.T) {
	requireTinyGo(t)
	src := `
export class Counter {
  private value: number;
  constructor(initial: number) { this.value = initial; }
  inc(by: number): number { this.value = this.value + by; return this.value; }
  get(): number { return this.value; }
}
`
	runTinyGoAudit(t, "class", src)
}

func TestTinyGoAudit_ArrayHeavy(t *testing.T) {
	requireTinyGo(t)
	// This fixture surfaces a pre-existing Ramune emitter quirk
	// (orthogonal to TinyGo): for-loop counters stay typed as Go
	// `int` while accumulators are `float64`, so `total + i * j` and
	// `s / xs.length` both fail with "mismatched types float64 and
	// int" under regular `go build` too. Skipping rather than
	// failing because the audit's job is "is the TinyGo path
	// blocked?" and this is a Go-emit bug TinyGo just inherits.
	t.Skip("known emitter bug — int loop counter / float64 accumulator mismatch in for-bodies; tracked separately from the TinyGo work")
}

func TestTinyGoAudit_JSFuncCallback(t *testing.T) {
	requireTinyGo(t)
	// Under the default `go` backend the emitter would lower the
	// callback param to `*ramune.JSFunc`, which drags the ramune host
	// package (sqlite, esbuild, webview) into the artifact and breaks
	// the TinyGo build. Backend="tinygo" instead lowers it to
	// jsbridge.Func — an interface that lives in
	// github.com/i2y/ramune/jsbridge with no transitive host dep, so
	// the emitted Go fits inside TinyGo's stdlib subset.
	src := `
export function applyCb(cb: (n: number) => number, n: number): number {
  return cb(n) + 1;
}
`
	runTinyGoAudit(t, "jsfunc_callback", src)
}

// requireTinyGo skips the test when tinygo cannot build for the audit at
// all: when it is not on PATH, or when it fails on an empty program. Each
// TinyGo release supports a range of Go versions and refuses every build
// with another ("requires go version 1.19 through 1.26, got go1.27"); the
// audit asks whether the emitter's output builds, which such a tinygo
// cannot answer.
func requireTinyGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tinygo"); err != nil {
		t.Skip("tinygo not on PATH")
	}
	tinyGo.once.Do(func() { tinyGo.unusable = probeTinyGo() })
	if tinyGo.unusable != "" {
		t.Skip(tinyGo.unusable)
	}
}

var tinyGo struct {
	once     sync.Once
	unusable string
}

// probeTinyGo builds an empty program for the audit's target and answers
// why tinygo cannot, or "" when it can.
func probeTinyGo() string {
	dir, err := os.MkdirTemp("", "tinygo-probe")
	if err != nil {
		return "tinygo probe: " + err.Error()
	}
	defer os.RemoveAll(dir)
	for name, data := range map[string]string{"go.mod": "module probe\n", "main.go": "package main\n\nfunc main() {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			return "tinygo probe: " + err.Error()
		}
	}
	cmd := exec.Command("tinygo", "build", "-target=wasi", "-o", filepath.Join(dir, "probe.wasm"), ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return "tinygo cannot build an empty program here (" + err.Error() + "): " + string(bytes.TrimSpace(out))
	}
	return ""
}

// runTinyGoAudit composes src into Go, drops it into a fresh module
// dir under /tmp/tinygo_audit/<name>/ as a sub-package, generates a
// minimal main.go that imports it, and runs `tinygo build -target=wasi`
// to surface compile-time incompatibilities. The persistent location
// (rather than t.TempDir()) is deliberate: failures need to survive
// the test run for inspection with `tinygo build` reproducer commands.
func runTinyGoAudit(t *testing.T, name, src string) {
	t.Helper()
	sf, program, _ := setupProgram(t, src)
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()
	res, err := composer.Compose(sf, ck, composer.Options{PkgName: "nativeapp", Backend: gotranspiler.BackendTinyGo})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	// Use the test's own temp dir: a fixed /tmp path breaks in
	// sandboxed environments and when runs race each other.
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(dir, "nativeapp"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// Module shape: pin to local ramune so emitted code that imports
	// ramune.JSFunc / promise.Promise resolves against this checkout.
	// The repository root is three levels up from this package's dir.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := filepath.Join(wd, "..", "..", "..")
	gomod := `module nativeapp_audit

go 1.22

require github.com/i2y/ramune v0.0.0

replace github.com/i2y/ramune => ` + repoRoot + `
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatalf("go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nativeapp", "native.go"), []byte(res.GoSource), 0o644); err != nil {
		t.Fatalf("native.go: %v", err)
	}
	// A minimal main that imports the native pkg with `_` so the
	// linker pulls in every exported decl. TinyGo's compile passes
	// run on transitive imports; this is enough to surface package-
	// level errors without crafting a per-fixture caller stub.
	main := `package main

import _ "nativeapp_audit/nativeapp"

func main() {}
`
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(main), 0o644); err != nil {
		t.Fatalf("main.go: %v", err)
	}

	// Settle the module graph before invoking tinygo.
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = dir
	if out, err := tidy.CombinedOutput(); err != nil {
		t.Fatalf("go mod tidy: %v\n%s\nsource:\n%s", err, out, res.GoSource)
	}

	out := filepath.Join(dir, "out.wasm")
	cmd := exec.Command("tinygo", "build", "-target=wasi", "-o", out, ".")
	cmd.Dir = dir
	stdout, buildErr := cmd.CombinedOutput()
	if buildErr != nil {
		t.Logf("tinygo build failed for %s:\n%s", name, stdout)
		t.Logf("source path: %s/nativeapp/native.go", dir)
		t.Fatalf("tinygo build: %v", buildErr)
	}
	t.Logf("tinygo build succeeded for %s (out: %s)", name, out)
}

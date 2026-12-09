// Package composer orchestrates the hybrid TS→Go extraction pipeline.
//
// Given a TypeScript source file and its tsgo checker, it runs the picker,
// transpiles the approved top-level declarations to a Go source module, and
// produces a JS postlude that swaps module.exports entries at boot time with
// the native implementations registered via NativeModuleFromFuncs.
//
// The composer is backend-neutral: the resulting Go and JS artifacts compile
// and run on either backend, Ekuma (the default) or JSC (-tags jsc).
package composer

import (
	"context"
	"fmt"
	"strings"

	"github.com/i2y/ramune/internal/gotranspiler"
	"github.com/i2y/ramune/internal/gotranspiler/picker"
	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/checker"
	"github.com/i2y/ramune/internal/tsgo/compiler"
)

// Options controls composer behavior.
type Options struct {
	// PkgName is the Go package name for the emitted native module.
	// Defaults to "native_app".
	PkgName string
	// NativeModuleName is the JS require() specifier registered with
	// NativeModuleFromFuncs. Defaults to "native:__transpiled_app__".
	NativeModuleName string
	// Backend chooses the JS-function bridge concrete type emitted for
	// TS callable params. See gotranspiler.Backend for the semantics of
	// each value; the zero value selects gotranspiler.BackendGo.
	Backend gotranspiler.Backend
}

// Result holds the artifacts produced for one source file.
type Result struct {
	PickerResult picker.Result
	// GoSource is the formatted Go source for the extracted native module.
	// Empty when no candidates were extracted.
	GoSource string
	// ShimJS is the ES5 postlude to append to the JS bundle. Empty when no
	// candidates were extracted.
	ShimJS string
	// ExportedJSNames are the JS-visible function names (camelCase) that will
	// be swapped at boot. Same set as ShimJS function references, in source
	// order.
	ExportedJSNames []string
	// ExportedJSClasses are the JS-visible class names (PascalCase, as declared
	// in TS) that the shim swaps. Each Counter binds to the factory registered
	// under `mod.newCounter` so `new Counter(...)` returns the native instance.
	ExportedJSClasses []string
}

// ComposeFile is a file-path wrapper that builds the tsgo Program, enumerates
// every user TypeScript source file reachable from filename's import graph
// (excluding .d.ts and node_modules), picks extractable declarations across
// all of them, and merges the output into a single Go source + shim.
//
// Functions declared in imported files are now eligible for extraction — the
// picker walks each user SourceFile with a shared top-level function name
// set, so `entry.ts`'s call to `fib()` from `kernel.ts` is accepted.
//
// Callers that already hold a single-file *ast.SourceFile + *checker.Checker
// and want single-file behaviour can call Compose directly.
func ComposeFile(filename string, opts Options) (*Result, error) {
	program, sf, err := gotranspiler.BuildProgramForFile(filename)
	if err != nil {
		return nil, err
	}
	ck, done := program.GetTypeCheckerForFile(context.Background(), sf)
	defer done()

	userFiles := userSourceFiles(program)
	if len(userFiles) <= 1 {
		return Compose(sf, ck, opts)
	}
	return composeAll(userFiles, ck, opts)
}

// userSourceFiles returns the SourceFiles in program that represent user
// code: not .d.ts declaration files, not under a node_modules path. Lib
// files bundled with tsgo are all .d.ts so they drop out via the first
// predicate.
func userSourceFiles(program *compiler.Program) []*ast.SourceFile {
	var out []*ast.SourceFile
	for _, f := range program.SourceFiles() {
		if f == nil || f.IsDeclarationFile {
			continue
		}
		if strings.Contains(f.FileName(), "/node_modules/") {
			continue
		}
		out = append(out, f)
	}
	return out
}

// composeAll runs the picker across all supplied user SourceFiles with a
// shared top-level function name set, transpiles the merged extracted nodes
// into one Go package, and builds one shim for all of them.
func composeAll(files []*ast.SourceFile, ck *checker.Checker, opts Options) (*Result, error) {
	if opts.PkgName == "" {
		opts.PkgName = "native_app"
	}
	if opts.NativeModuleName == "" {
		opts.NativeModuleName = "native:__transpiled_app__"
	}

	// Union of every top-level function name across the user files. Fed
	// back into the picker so a call to fib() in app.ts resolves to
	// kernel.ts's extractable fib instead of tripping the
	// "callee is not a same-file function" rejection.
	globalFuncs := map[string]struct{}{}
	for _, sf := range files {
		if sf.Statements == nil {
			continue
		}
		for _, stmt := range sf.Statements.Nodes {
			if stmt.Kind != ast.KindFunctionDeclaration {
				continue
			}
			fd := stmt.AsFunctionDeclaration()
			if fd == nil || fd.Name() == nil {
				continue
			}
			globalFuncs[fd.Name().AsIdentifier().Text] = struct{}{}
		}
	}

	// Cross-file static-method registry. Pre-collected across every user
	// file before any per-file Pick runs, so a function in file B can
	// resolve `Class.method(...)` against a class declared later in file
	// A regardless of compose order.
	globalStaticMethods := map[string]map[string]bool{}
	for _, sf := range files {
		picker.PreCollectStaticMethods(sf, globalStaticMethods)
	}
	// Cross-file const registry — populated across Pick calls below
	// (each Pick mutates this map in place when its TopLevelConsts opt
	// is non-nil), so a view() in app.ts can reference an ANSI constant
	// declared in palette.ts regardless of file order.
	globalConsts := map[string]struct{}{}
	pickerOpts := picker.Options{
		TopLevelFuncs:  globalFuncs,
		StaticMethods:  globalStaticMethods,
		TopLevelConsts: globalConsts,
	}
	merged := &picker.Result{File: files[0].FileName()}
	mergedParamInfos := map[string][]picker.ParamInfo{}
	mergedClassMethods := map[string][]string{}
	for _, sf := range files {
		pick := picker.Pick(sf, ck, pickerOpts)
		merged.Candidates = append(merged.Candidates, pick.Candidates...)
		for name, infos := range pick.ParamInfos {
			mergedParamInfos[name] = infos
		}
		for cname, ms := range pick.ClassMethods {
			mergedClassMethods[cname] = ms
		}
	}
	// Fixed-point callee enforcement must run on the merged set: a call
	// to an extracted function in another file is fine, but a call to a
	// non-extracted function (wherever it is declared) must un-extract
	// the caller, cascading until stable.
	picker.EnforceExtractedCallees(merged.Candidates, globalFuncs)
	picker.EnforceNoExtendedClasses(merged.Candidates, files)
	var allNodes []*ast.Node
	var allFuncNames []string
	var allClassNames []string
	allNodes = append(allNodes, merged.ExtractedNodes()...)
	allFuncNames = append(allFuncNames, merged.ExtractedFunctions()...)
	allClassNames = append(allClassNames, merged.ExtractedClasses()...)

	res := &Result{PickerResult: *merged}
	if len(allNodes) == 0 {
		return res, nil
	}

	goSrc, err := gotranspiler.TranspileNodes(ck, allNodes, opts.PkgName, opts.Backend)
	if err != nil {
		return nil, fmt.Errorf("transpile nodes: %w", err)
	}
	res.GoSource = goSrc
	res.ExportedJSNames = allFuncNames
	res.ExportedJSClasses = allClassNames
	res.ShimJS = BuildShimWithClasses(opts.NativeModuleName, allFuncNames, allClassNames, mergedParamInfos, mergedClassMethods)
	return res, nil
}

// Compose runs the picker, transpiles approved candidates, and builds the shim
// for a single TypeScript source file.
func Compose(sf *ast.SourceFile, ck *checker.Checker, opts Options) (*Result, error) {
	if opts.PkgName == "" {
		opts.PkgName = "native_app"
	}
	if opts.NativeModuleName == "" {
		opts.NativeModuleName = "native:__transpiled_app__"
	}

	pick := picker.Pick(sf, ck, picker.Options{})
	picker.EnforceNoExtendedClasses(pick.Candidates, []*ast.SourceFile{sf})
	res := &Result{PickerResult: pick}

	nodes := pick.ExtractedNodes()
	if len(nodes) == 0 {
		return res, nil
	}

	goSrc, err := gotranspiler.TranspileNodes(ck, nodes, opts.PkgName, opts.Backend)
	if err != nil {
		return nil, fmt.Errorf("transpile nodes: %w", err)
	}
	res.GoSource = goSrc

	// The JS-visible names match the set of extracted top-level TS functions.
	res.ExportedJSNames = pick.ExtractedFunctions()
	res.ExportedJSClasses = pick.ExtractedClasses()
	res.ShimJS = BuildShimWithClasses(opts.NativeModuleName, res.ExportedJSNames, res.ExportedJSClasses, pick.ParamInfos, pick.ClassMethods)

	return res, nil
}

// classFactoryJSName is the JS module-export key for a class's Go factory.
// The transpiler emits `func New<Class>(...)`; DiscoverExportedFuncs then
// runs it through GoNameToJS.
func classFactoryJSName(className string) string {
	if className == "" {
		return ""
	}
	return gotranspiler.GoNameToJS("New" + className)
}

// BuildShim returns the ES5 JS postlude that swaps module.exports entries for
// the named functions with the implementations returned by the native module.
// Classes are not installed by this overload — use BuildShimWithClasses when
// the source file contains extracted classes.
//
// The shim is idempotent via the __ramuneNativeInstalled guard. It is safe to
// embed repeatedly (second and subsequent evaluations are no-ops) and safe to
// prepend or append to an esbuild bundle.
//
// Only ES5 syntax is used so the shim runs under goja (pre-ESNext) without
// lowering and under QuickJS-NG without incident.
func BuildShim(moduleName string, jsNames []string) string {
	return BuildShimWithClasses(moduleName, jsNames, nil, nil, nil)
}

// JS-side globals the shim writes through. Centralised so tests and
// future hooks can reach them by the same name as the runtime emit.
const (
	shimInstalledKey = "__ramuneNativeInstalled"
	shimExportsKey   = "__ramuneNativeExports"
)

// BuildShimWithClasses is the class-aware variant. classNames are the TS class
// names as declared (PascalCase); each one is installed as `globalThis.<Name>`
// pointing at the Go factory registered under `mod.new<Name>`. Calling
// `new Counter(...)` or `Counter(...)` both return the native instance object.
// paramInfos carries the picker's per-parameter type rows for each extracted
// function (and each class constructor, keyed by class name); the shim
// generates one guard per function from them, so a call whose arguments do
// not fit the TypeScript signature runs the JavaScript implementation
// instead of the native one.
func BuildShimWithClasses(moduleName string, jsNames []string, classNames []string, paramInfos map[string][]picker.ParamInfo, classMethods map[string][]string) string {
	if len(jsNames) == 0 && len(classNames) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(280 + 180*(len(jsNames)+len(classNames)))
	b.WriteString("\n;(function(){\n")
	fmt.Fprintf(&b, "  if (globalThis.%s) return;\n", shimInstalledKey)
	fmt.Fprintf(&b, "  globalThis.%s = true;\n", shimInstalledKey)
	fmt.Fprintf(&b, "  var mod = require(%q);\n", moduleName)
	// The shim's own exports object holds the wrapped functions and class
	// constructors. Module-scope rebinding reads from here, never from
	// globalThis directly, so a user global of the same name or a failed
	// install on a getter-only property cannot substitute anything else.
	b.WriteString("  var _se = {};\n")
	fmt.Fprintf(&b, "  globalThis.%s = _se;\n", shimExportsKey)
	b.WriteString("  var _me = (typeof module !== 'undefined' && module && module.exports) ? module.exports : null;\n")
	// esbuild's CommonJS output defines exports via Object.defineProperty with
	// only a getter, so a plain assignment throws "no setter for property" on
	// strict engines like QuickJS-NG. defineProperty with writable+configurable
	// replaces the getter with a writable data slot. Try/catch protects against
	// non-configurable exports from other bundlers.
	b.WriteString("  function _install(obj, key, value) {\n")
	b.WriteString("    try { Object.defineProperty(obj, key, {value: value, writable: true, configurable: true, enumerable: true}); }\n")
	b.WriteString("    catch (e) { try { obj[key] = value; } catch (e2) { /* getter-only, no setter - skip */ } }\n")
	b.WriteString("  }\n")
	// Arguments carrying lone surrogates have no lossless representation
	// across the Go bridge (both engines map them to U+FFFD), so those
	// calls fall back to JavaScript. The scan is recursive because arrays
	// and struct-shaped objects carry strings across the bridge too; the
	// depth cap makes cyclic or pathologically deep inputs fall back,
	// which is exact, only slower.
	b.WriteString("  var _loneRe = /(?:^|[^\\ud800-\\udbff])[\\udc00-\\udfff]|[\\ud800-\\udbff](?![\\udc00-\\udfff])/;\n")
	b.WriteString("  function _hasLone(v) { return typeof v === 'string' && _loneRe.test(v); }\n")
	b.WriteString("  function _hasLoneDeep(v, d) {\n")
	b.WriteString("    if (typeof v === 'string') return _loneRe.test(v);\n")
	b.WriteString("    if (v === null || typeof v !== 'object') return false;\n")
	b.WriteString("    if (d > 8) return true;\n")
	b.WriteString("    if (Array.isArray(v)) { for (var i = 0; i < v.length; i++) { if (_hasLoneDeep(v[i], d + 1)) return true; } return false; }\n")
	b.WriteString("    for (var k in v) { if (_hasLoneDeep(v[k], d + 1)) return true; }\n")
	b.WriteString("    return false;\n")
	b.WriteString("  }\n")
	// Every wrapped function keeps a reference to the JavaScript
	// implementation it replaces. The call runs JavaScript when an
	// argument carries a lone surrogate, when the generated type guard
	// rejects the arguments (the call then violates the TypeScript
	// signature and only the JavaScript implementation has the exact
	// semantics for it), or when the native call itself raises — the
	// bridge recovers Go panics into errors, and the conversion of an
	// argument nested inside an array or object can still fail past the
	// guard. Falling back is always exact because extracted functions
	// are pure computations over copied inputs.
	// _fits is the deep type guard interpreter. spec is data generated
	// from the picker's type shapes: a value passes only when the JSON
	// bridge converts it to exactly what JavaScript sees. Numbers inside
	// containers must be finite and not -0 (JSON serializes NaN and the
	// infinities as null and -0 as 0); top-level number parameters need
	// no such check because the bridge reads the float exactly. Object
	// fields must be own, enumerable data properties, because anything
	// else (prototype accessors, non-enumerable or inherited properties)
	// does not serialize although JavaScript reads it. A callable toJSON
	// anywhere on the chain would redirect the serialization, so the
	// value falls back. Arrays must be holeless: holes read as undefined
	// and serialize as null, neither of which the element type admits.
	b.WriteString("  function _fits(v, s) {\n")
	b.WriteString("    if (v === undefined) return !!s.u;\n")
	b.WriteString("    if (v === null) return !!s.n;\n")
	b.WriteString("    switch (s.k) {\n")
	b.WriteString("    case 'num': return typeof v === 'number';\n")
	b.WriteString("    case 'numc': return typeof v === 'number' && isFinite(v) && !Object.is(v, -0);\n")
	b.WriteString("    case 'str': return typeof v === 'string';\n")
	b.WriteString("    case 'bool': return typeof v === 'boolean';\n")
	b.WriteString("    case 'func': return typeof v === 'function';\n")
	b.WriteString("    case 'arr':\n")
	b.WriteString("      if (!Array.isArray(v) || typeof v.toJSON === 'function') return false;\n")
	b.WriteString("      for (var i = 0; i < v.length; i++) { if (!(i in v) || !_fits(v[i], s.e)) return false; }\n")
	b.WriteString("      return true;\n")
	b.WriteString("    case 'obj':\n")
	b.WriteString("      if (typeof v !== 'object' || typeof v.toJSON === 'function') return false;\n")
	b.WriteString("      for (var key in s.f) {\n")
	b.WriteString("        var d = Object.getOwnPropertyDescriptor(v, key);\n")
	b.WriteString("        if (!d) { if (!_fits(undefined, s.f[key])) return false; continue; }\n")
	b.WriteString("        if (!('value' in d) || !d.enumerable) return false;\n")
	b.WriteString("        if (!_fits(d.value, s.f[key])) return false;\n")
	b.WriteString("      }\n")
	b.WriteString("      var own = Object.keys(v);\n")
	b.WriteString("      for (var oi = 0; oi < own.length; oi++) { if (!Object.prototype.hasOwnProperty.call(s.f, own[oi])) return false; }\n")
	b.WriteString("      return true;\n")
	b.WriteString("    }\n")
	b.WriteString("    return false;\n")
	b.WriteString("  }\n")
	b.WriteString("  function _wrapNative(nativeFn, jsFn, guard) {\n")
	b.WriteString("    return function() {\n")
	b.WriteString("      for (var i = 0; i < arguments.length; i++) { if (_hasLoneDeep(arguments[i], 0)) return jsFn.apply(this, arguments); }\n")
	b.WriteString("      if (guard && !guard(arguments)) return jsFn.apply(this, arguments);\n")
	b.WriteString("      try { return nativeFn.apply(null, arguments); } catch (e) { return jsFn.apply(this, arguments); }\n")
	b.WriteString("    };\n")
	b.WriteString("  }\n")
	for _, name := range jsNames {
		guard := "null"
		if infos, ok := paramInfos[name]; ok {
			guard = guardJS("_g_"+name, infos)
		}
		if guard != "null" {
			fmt.Fprintf(&b, "  var _g_%s = %s;\n", name, guard)
			guard = "_g_" + name
		}
		fmt.Fprintf(&b, "  if (mod.%s) {\n", name)
		fmt.Fprintf(&b, "    var _js_%s = (typeof %s === 'function') ? %s : ((_me && typeof _me[%q] === 'function') ? _me[%q] : null);\n", name, name, name, name, name)
		fmt.Fprintf(&b, "    var _nat_%s = _js_%s ? _wrapNative(mod.%s, _js_%s, %s) : mod.%s;\n", name, name, name, name, guard, name)
		fmt.Fprintf(&b, "    _se.%s = _nat_%s;\n", name, name)
		fmt.Fprintf(&b, "    if (_me) _install(_me, %q, _nat_%s);\n", name, name)
		fmt.Fprintf(&b, "    _install(globalThis, %q, _nat_%s);\n", name, name)
		b.WriteString("  }\n")
	}
	for _, cname := range classNames {
		factory := classFactoryJSName(cname)
		// The constructor wrapper runs the original class through
		// Reflect.construct when the guard rejects the arguments; the Go
		// factory has no answer for a call outside the signature. Methods
		// of the native instance are not wrapped — the instance objects
		// are native throughout, so their conversions are the bridge's
		// own and cannot diverge on argument types the signature admits.
		guard := "null"
		if infos, ok := paramInfos[cname]; ok {
			g := guardJS("_g_"+cname, infos)
			fmt.Fprintf(&b, "  var _g_%s = %s;\n", cname, g)
			guard = "_g_" + cname
		}
		fmt.Fprintf(&b, "  if (mod.%s) {\n", factory)
		fmt.Fprintf(&b, "    var _jsC_%s = (typeof %s === 'function') ? %s : null;\n", cname, cname, cname)
		// One prototype object for every instance of the class, whichever
		// construction path produced it: the JavaScript class's own
		// prototype when the fallback exists, else the wrapper's default.
		// Native instances are re-prototyped onto it, so instanceof,
		// getPrototypeOf and constructor read exactly as they do for a
		// JavaScript instance.
		fmt.Fprintf(&b, "    var _proto_%s = _jsC_%s ? _jsC_%s.prototype : null;\n", cname, cname, cname)
		fmt.Fprintf(&b, "    var _ctor_%s = (function(factory, jsC, guard, proto, methods, guards){ return function(){\n", cname)
		fmt.Fprintf(&b, "      for (var i = 0; i < arguments.length; i++) { if (_hasLoneDeep(arguments[i], 0) && jsC) return Reflect.construct(jsC, Array.prototype.slice.call(arguments)); }\n")
		fmt.Fprintf(&b, "      if (guard && !guard(arguments) && jsC) return Reflect.construct(jsC, Array.prototype.slice.call(arguments));\n")
		fmt.Fprintf(&b, "      var inst;\n")
		fmt.Fprintf(&b, "      try { inst = factory.apply(null, arguments); } catch (e) { if (jsC) return Reflect.construct(jsC, Array.prototype.slice.call(arguments)); throw e; }\n")
		fmt.Fprintf(&b, "      if (proto) Object.setPrototypeOf(inst, proto);\n")
		fmt.Fprintf(&b, "      for (var mi = 0; mi < methods.length; mi++) {\n")
		fmt.Fprintf(&b, "        var mn = methods[mi], natM = inst[mn], jsM = (jsC && proto) ? proto[mn] : null, mg = guards[mn];\n")
		fmt.Fprintf(&b, "        if (typeof natM === 'function') {\n")
		fmt.Fprintf(&b, "            var wrapped = (function(natM, jsM, mg){ return function(){\n")
		fmt.Fprintf(&b, "              for (var ai = 0; ai < arguments.length; ai++) { if (_hasLoneDeep(arguments[ai], 0) && jsM) return jsM.apply(this, arguments); }\n")
		fmt.Fprintf(&b, "              if (mg && !mg(arguments) && jsM) return jsM.apply(this, arguments);\n")
		fmt.Fprintf(&b, "              try { return natM.apply(this, arguments); } catch (e) { if (jsM) return jsM.apply(this, arguments); throw e; }\n")
		fmt.Fprintf(&b, "            }; })(natM, jsM, mg);\n")
		// JavaScript class methods live on the prototype and never
		// enumerate; the bridge puts them on the instance as enumerable
		// data properties. defineProperty with enumerable:false keeps the
		// own-method shape (the bridge needs it) while making Object.keys
		// and JSON.stringify match a JavaScript instance exactly.
		fmt.Fprintf(&b, "            Object.defineProperty(inst, mn, {value: wrapped, writable: true, configurable: true, enumerable: false});\n")
		fmt.Fprintf(&b, "        }\n")
		fmt.Fprintf(&b, "      }\n")
		fmt.Fprintf(&b, "      return inst;\n")
		fmt.Fprintf(&b, "    }; })(mod.%s, _jsC_%s, %s, _proto_%s, %s, %s);\n", factory, cname, guard, cname, methodListJS(classMethods[cname]), methodGuardsJS(cname, classMethods[cname], paramInfos))
		// The wrapper's own prototype is the shared one, and the shared
		// prototype's constructor is the wrapper: c.constructor === C then
		// holds for native and JavaScript-constructed instances alike.
		fmt.Fprintf(&b, "    if (_proto_%s) { _ctor_%s.prototype = _proto_%s; try { Object.defineProperty(_proto_%s, 'constructor', {value: _ctor_%s, writable: true, configurable: true}); } catch (e) {} }\n", cname, cname, cname, cname, cname)
		fmt.Fprintf(&b, "    _se.%s = _ctor_%s;\n", cname, cname)
		fmt.Fprintf(&b, "    if (_me) _install(_me, %q, _ctor_%s);\n", cname, cname)
		fmt.Fprintf(&b, "    _install(globalThis, %q, _ctor_%s);\n", cname, cname)
		b.WriteString("  }\n")
	}
	b.WriteString("})();\n")
	// Module-scope reassignments override the hoisted local bindings the
	// IIFE above can't reach. They read the wrapped values from the
	// shim's own exports object — never from globalThis, where a user
	// global of the same name or a failed install could substitute
	// something else. Per-name try/catch so a missing or non-bundled
	// symbol doesn't take the rest of the swap down with it.
	for _, name := range jsNames {
		fmt.Fprintf(&b, "try { if (globalThis.%s && globalThis.%s.%s) %s = globalThis.%s.%s; } catch (e) {}\n", shimExportsKey, shimExportsKey, name, name, shimExportsKey, name)
	}
	for _, cname := range classNames {
		fmt.Fprintf(&b, "try { if (globalThis.%s && globalThis.%s.%s) %s = globalThis.%s.%s; } catch (e) {}\n", shimExportsKey, shimExportsKey, cname, cname, shimExportsKey, cname)
	}
	return b.String()
}

// guardJS renders one guard function expression for the shim from the
// picker's parameter rows. The guard receives the arguments object and
// answers whether the call fits the TypeScript signature. TypeScript's
// own distinction is kept exactly: `T | null` admits null but not
// undefined, `T | undefined` and `x?: T` admit undefined but not null,
// and fewer arguments than the required parameters fail.
func guardJS(name string, infos []picker.ParamInfo) string {
	var b strings.Builder
	b.WriteString("function(args){return ")
	required := 0
	for _, info := range infos {
		if !info.Optional {
			required++
		}
	}
	fmt.Fprintf(&b, "args.length >= %d", required)
	for i, info := range infos {
		b.WriteString(" && ")
		x := fmt.Sprintf("args[%d]", i)
		spec := specJS(shapeOf(info), true)
		base := "_fits(" + x + ", " + spec + ")"
		if info.Optional {
			// A missing trailing argument reads as undefined, which the
			// type admits; arguments.length < i is covered the same way.
			base = "args.length <= " + fmt.Sprint(i) + " || " + base
		}
		b.WriteString("(" + base + ")")
	}
	b.WriteString(";}")
	return b.String()
}

// shapeOf answers the parameter's recursive type shape, degrading to a
// shallow one-node shape from the flat fields when the recursive data is
// missing (the guard is then still exact for primitives, the common
// case, and container types reject inside _fits for lack of element
// data — exact, only conservative).
func shapeOf(info picker.ParamInfo) *picker.TypeShape {
	if info.Shape != nil {
		return info.Shape
	}
	return &picker.TypeShape{Kind: info.Kind, Nullable: info.Nullable, Undefok: info.Undefok}
}

// specJS serializes a type shape into the JavaScript object literal the
// shim's _fits interpreter reads. top marks the parameter itself: the
// bridge reads top-level numbers exactly, so only contained numbers need
// the finite-and-not-minus-zero check.
func specJS(s *picker.TypeShape, top bool) string {
	var b strings.Builder
	b.WriteString("{k:")
	var kind string
	switch s.Kind {
	case picker.ParamNumber:
		if top {
			kind = "'num'"
		} else {
			kind = "'numc'"
		}
	case picker.ParamString:
		kind = "'str'"
	case picker.ParamBoolean:
		kind = "'bool'"
	case picker.ParamArray:
		kind = "'arr'"
	case picker.ParamCallable:
		kind = "'func'"
	default:
		kind = "'obj'"
	}
	b.WriteString(kind)
	if s.Nullable {
		b.WriteString(",n:1")
	}
	if s.Undefok {
		b.WriteString(",u:1")
	}
	if s.Elem != nil {
		b.WriteString(",e:")
		b.WriteString(specJS(s.Elem, false))
	}
	if len(s.Fields) > 0 {
		b.WriteString(",f:{")
		for i, f := range s.Fields {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, "%s:%s", quoteJSKey(f.Name), specJS(f.Shape, false))
		}
		b.WriteString("}")
	}
	b.WriteString("}")
	return b.String()
}

// methodListJS renders the instance-method name list the constructor
// wrapper iterates.
func methodListJS(methods []string) string {
	if len(methods) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteString("[")
	for i, m := range methods {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "%q", m)
	}
	b.WriteString("]")
	return b.String()
}

// methodGuardsJS renders the per-method guard map for one class: an
// object literal from method name to the guard function expression, or
// to null when the method's rows are unknown (the wrapper then depends
// on the bridge's own conversion errors).
func methodGuardsJS(cname string, methods []string, paramInfos map[string][]picker.ParamInfo) string {
	if len(methods) == 0 {
		return "{}"
	}
	var b strings.Builder
	b.WriteString("{")
	for i, m := range methods {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "%s:", quoteJSKey(m))
		if infos, ok := paramInfos[cname+"."+m]; ok {
			b.WriteString(guardJS("_mg_"+cname+"_"+m, infos))
		} else {
			b.WriteString("null")
		}
	}
	b.WriteString("}")
	return b.String()
}

// quoteJSKey renders a field name as a JavaScript object literal key.
func quoteJSKey(name string) string {
	ident := len(name) > 0
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			ident = false
			break
		}
	}
	if ident {
		return name
	}
	return fmt.Sprintf("%q", name)
}

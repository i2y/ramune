package ramune

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	esbuild "github.com/evanw/esbuild/pkg/api"
	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
)

// RunFileOptions tunes RunFile. The zero value is fine.
type RunFileOptions struct {
	// Argv supplies the script arguments visible as process.argv inside the
	// script. RunFile follows Node.js convention: process.argv is always set
	// to [runner, scriptPath, ...Argv], so callers should pass only the
	// script-side args. If Argv[0] is exactly "ramune", RunFile treats Argv
	// as a fully-formed process.argv and uses it verbatim instead.
	//
	// Examples (script path "/abs/foo.ts"):
	//   Argv: nil                    -> process.argv = ["ramune", "/abs/foo.ts"]
	//   Argv: []string{"--flag"}     -> process.argv = ["ramune", "/abs/foo.ts", "--flag"]
	//   Argv: []string{"ramune","X"} -> process.argv = ["ramune", "X"]   (verbatim)
	Argv []string
}

// RunFile executes a JS or TypeScript file in rt with the same setup the
// `ramune run` CLI applies: __filename / __dirname / process.argv globals,
// tsgo TS transpile (with experimental decorators), esbuild ESM bundling
// when the source has import/export, IIFE wrap.
//
// path must be a real on-disk file (relative or absolute); RunFile reads
// it directly so esbuild's bundler can resolve sibling imports the same
// way the CLI does.
//
// rt is expected to have been built with NodeCompat() — RunFile relies on
// the Node-compat layer for require()/process/__filename/__dirname. Without
// it, process.argv is silently skipped and require() in the loaded source
// will fail. WithFetch() is similarly recommended if the script does network
// I/O.
//
// RunFile runs the file as Node.js runs a main script: a CommonJS file is
// the main module (require.main), and RunFile drives the event loop to
// completion, emitting process's beforeExit and exit events, before
// returning: it returns once no work is left, which a server (Ramune.serve)
// never reaches until it stops. An exception that nothing handled (no
// process 'uncaughtException' listener, for one) is reported on the
// Runtime's console and ends the run: RunFile returns it as a *JSError.
// process.exitCode is the script's to read afterwards.
//
// Use this when embedding Ramune as a library and you need to run a TS
// entrypoint that pulls in its own dependency graph (e.g. pyright-internal
// reached via vendored `./src/...` imports). For a JS string with no
// imports, Runtime.Exec is enough.
func RunFile(rt *Runtime, path string, opts RunFileOptions) error {
	abs := path
	if !filepath.IsAbs(abs) {
		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("ramune: RunFile: %w", err)
		}
		abs = filepath.Join(cwd, path)
	}
	source, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("ramune: RunFile: %w", err)
	}

	// process.argv[1] is the entry's absolute path, and the main module is
	// its real path, as in Node.
	name := mainModulePath(abs)
	if err := setRunGlobals(rt, name, abs, opts.Argv); err != nil {
		return err
	}

	code, asyncEntry, esm, err := compileRunFile(name, source)
	if err != nil {
		return err
	}
	kind := "main"
	if esm {
		kind = "esm"
	}
	entry, shape := entrySource(code, asyncEntry)
	_, uncaught, err := rt.runProgram(context.Background(), startProgramAs(kind, name), name, entry, shape)
	if err != nil {
		return err
	}
	if uncaught != nil {
		uncaught.Context = "RunFile"
		return uncaught
	}
	return nil
}

// compileRunFile turns the source of the file at abs into the code that
// runs it as `ramune run` does: TypeScript is transpiled, and an ES module
// (esm) bundled into CommonJS. asyncEntry reports whether the code has
// top-level await. Its import() calls call the entry's import function
// (internal/importcall).
func compileRunFile(abs string, source []byte) (code string, asyncEntry, esm bool, err error) {
	compiled := source
	if isTypeScriptFile(abs) {
		// Before tsgo, whose CommonJS emit would make import() calls
		// require() calls, and keep import.meta, which only an ES module
		// has.
		var rewritten string
		if isTypeScriptModule(abs, string(compiled)) {
			rewritten = importcall.RewriteModule(string(compiled), abs, importcall.MetaArguments(abs, true))
		} else {
			rewritten = importcall.Rewrite(string(compiled), abs)
		}
		compiled, err = transformTypeScriptForRun(abs, []byte(rewritten))
		if err != nil {
			return "", false, false, err
		}
	}
	if isESMSource(abs, string(compiled)) {
		compiled, asyncEntry, err = bundleESMForRun(abs, compiled)
		if err != nil {
			return "", false, false, err
		}
		return string(compiled), asyncEntry, true, nil
	}
	return importcall.Rewrite(string(compiled), abs), tsgotranspile.HasTopLevelAwait(string(source), abs), false, nil
}

// hashbangToComment turns the hashbang comment that begins code, if any,
// into a line comment: code may then be part of a larger script.
func hashbangToComment(code string) string {
	if strings.HasPrefix(code, "#!") {
		return "//" + code[2:]
	}
	return code
}

// entrySource returns the entry script that runs code, the compiled code
// of a program's entry, and its shape (ramuneUtil.program.runEntry): a
// function expression of the entry's import function, which code's import()
// calls call, and of its import.meta function, which the import.meta of its
// ES modules calls (internal/importcall), that returns the function that
// runs code and, when code has top-level await (async), returns its
// Promise. The functions keep the code's declarations out of the global
// scope, and the first line is the code's, so line numbers stay the code's.
func entrySource(code string, async bool) (entry, shape string) {
	code = hashbangToComment(code)
	function, shape := "function () {", entryFunction
	if async {
		function, shape = "async function () {", entryAsync
	}
	return "(function (" + importcall.Binding + ", " + importcall.MetaBinding + ") { return " + function + code + "\n}; })", shape
}

// isTypeScriptModule reports whether the TypeScript file filename, of
// source, is an ES module: a .mts file, or one that is not a .cts file and
// that the package's type or its syntax makes one (isESMSource).
func isTypeScriptModule(filename, source string) bool {
	switch filepath.Ext(filename) {
	case ".mts":
		return true
	case ".cts":
		return false
	}
	return isESMSource(filename, source)
}

// setRunGlobals installs __filename / __dirname / process.argv on rt
// matching the `ramune run` CLI's preamble: name is the main module's file,
// and abs the entry's absolute path, process.argv[1].
func setRunGlobals(rt *Runtime, name, abs string, argv []string) error {
	dir := filepath.Dir(name)
	if err := rt.Exec(fmt.Sprintf(`globalThis.__filename = %q; globalThis.__dirname = %q;`, name, dir)); err != nil {
		return err
	}
	if argv == nil {
		argv = []string{"ramune", abs}
	} else if len(argv) == 0 || argv[0] != "ramune" {
		argv = append([]string{"ramune", abs}, argv...)
	}
	jsArgv, err := json.Marshal(argv)
	if err != nil {
		return fmt.Errorf("ramune: RunFile: marshal argv: %w", err)
	}
	return rt.Exec(fmt.Sprintf(`if(typeof process!=='undefined')process.argv=%s;`, string(jsArgv)))
}

func isTypeScriptFile(name string) bool {
	ext := filepath.Ext(name)
	return ext == ".ts" || ext == ".tsx"
}

func transformTypeScriptForRun(filename string, code []byte) ([]byte, error) {
	opts := tsgotranspile.Options{
		FileName:               filepath.Base(filename),
		Target:                 tsgoTarget(),
		Module:                 core.ModuleKindCommonJS,
		ExperimentalDecorators: true,
	}
	if filepath.Ext(filename) == ".tsx" {
		// .tsx defaults to the Ramune.tui JSX runtime: <Box>foo</Box>
		// lowers to `Ramune.tui.h(Box, props, "foo")`. Users wanting a
		// different runtime can pre-transpile or wire their own jsx
		// factory via the `runtime` API.
		opts.JSX = core.JsxEmitReact
		opts.JsxFactory = "Ramune.tui.h"
		opts.JsxFragmentFactory = "Ramune.tui.Fragment"
	}
	r, err := tsgotranspile.Transpile(string(code), opts)
	if err != nil {
		return nil, fmt.Errorf("ramune: TypeScript %s: %w", filepath.Base(filename), err)
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return nil, fmt.Errorf("ramune: TypeScript %s: %w", filepath.Base(filename), e)
	}
	return []byte(r.JS), nil
}

func bundleESMForRun(filename string, code []byte) ([]byte, bool, error) {
	external := append([]string{}, NodeBuiltins...)
	external = append(external, "bun:sqlite", "ramune:sockets", "cloudflare:sockets", "native:*")

	buildOptions := esbuild.BuildOptions{
		EntryPoints: []string{filename},
		Bundle:      true,
		Format:      esbuild.FormatCommonJS,
		Platform:    esbuild.PlatformNode,
		Write:       false,
		External:    external,
		LogLevel:    esbuild.LogLevelSilent,
		MainFields:  importcall.NodeMainFields(),
		Conditions:  importcall.NodeConditions(),
		// Each module of the bundle has its own import.meta, the entry's
		// that of the program's entry.
		Plugins: []esbuild.Plugin{importcall.MetaPlugin(filename, filename, true)},
	}
	// A require() of a package that esbuild cannot resolve throws when it
	// runs, as in Node.
	result := importcall.Build(&buildOptions)
	if len(result.Errors) == 0 && len(result.OutputFiles) != 0 {
		// esbuild bundles the import() calls of the files it bundles, and
		// leaves those of other modules.
		out := importcall.Rewrite(string(result.OutputFiles[0].Contents), "bundle.js")
		return []byte(out), false, nil
	}
	buildErr := fmt.Errorf("ramune: bundleESM %s: %s", filename, esbuildErrorSummary(result.Errors))

	buildOptions.Format = esbuild.FormatESModule
	buildOptions.Define = map[string]string{"import.meta": "{}"}
	result = esbuild.Build(buildOptions)
	if len(result.Errors) == 0 && len(result.OutputFiles) != 0 {
		out := string(result.OutputFiles[0].Contents)
		if tsgotranspile.HasTopLevelAwait(out, "bundle.js") {
			// Before tsgo, as for TypeScript.
			converted, err := transpileBundledESMForRun(importcall.Rewrite(out, "bundle.js"))
			if err != nil {
				return nil, false, fmt.Errorf("ramune: bundleESM %s: %w", filename, err)
			}
			return []byte(converted), true, nil
		}
	}
	return nil, false, buildErr
}

func transpileBundledESMForRun(source string) (string, error) {
	r, err := tsgotranspile.Transpile(source, tsgotranspile.Options{
		FileName: "bundle.js",
		Target:   tsgoTarget(),
		Module:   core.ModuleKindCommonJS,
	})
	if err != nil {
		return "", err
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return "", e
	}
	return r.JS, nil
}

func esbuildErrorSummary(errs []esbuild.Message) string {
	if len(errs) == 0 {
		return "(no diagnostics)"
	}
	parts := make([]string, 0, len(errs))
	for _, m := range errs {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "; ")
}

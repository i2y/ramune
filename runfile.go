package ramune

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/i2y/ramune/internal/importcall"
	"github.com/i2y/ramune/internal/sourcemap"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
)

// RunFileOptions tunes RunFile and RunProgram. The zero value is fine.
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

	// Source, when not nil, is the entry's source, which runs as the file at
	// path: that file is not read and need not exist, but path still names
	// the entry. It is the module's file (__filename, import.meta.url, the
	// directory its imports and requires resolve from), and whether the
	// entry is an ES module is decided as for that file: by its extension,
	// the package scope above it, and then the source's syntax. A program
	// that `ramune compile` builds runs its bundle this way, as a file next
	// to the executable.
	Source []byte
}

// RunFile executes a JS or TypeScript file in rt with the same setup the
// `ramune run` CLI applies: __filename / __dirname / process.argv globals,
// tsgo TS transpile (with experimental decorators) for CommonJS
// TypeScript, the module loader for ES modules, IIFE wrap.
//
// path names the entry's file (relative or absolute), which RunFile reads
// unless opts.Source gives the source; either way the module loader
// resolves the entry's imports from the file's directory, as the CLI does.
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
	run, err := prepareRunFile(rt, path, opts, "RunFile")
	if err != nil {
		return err
	}
	_, uncaught, err := rt.runProgram(context.Background(), run.start, run.name, run.entry, run.shape, run.positions)
	if err != nil {
		return err
	}
	if uncaught != nil {
		uncaught.Context = "RunFile"
		return uncaught
	}
	return nil
}

// RunProgram runs the program whose entry is the file at path in rt as the
// process's program, as the ramune command runs one, and returns its exit
// code. The entry runs as RunFile runs it, with the same options. In
// addition, while the program runs the process ends as Node.js's does on a
// signal that no script listens for, and once the program ends, the
// terminal and standard input get back the modes they had, as Node.js
// leaves them when it exits.
//
// The exit code is the one the program decided: process.exitCode, 13 for
// an entry whose top-level await never settled, or the code of an exception
// nothing handled, which was reported on the Runtime's console. err is an
// error that was not reported there: the file could not be read or
// compiled, or the Runtime failed; the exit code is then 1. process.exit()
// ends the process itself, as in Node.js.
//
// A main function that runs a program and exits with its code:
//
//	code, err := ramune.RunProgram(rt, "app.ts", ramune.RunFileOptions{Argv: os.Args[1:]})
//	if err != nil {
//		fmt.Fprintln(os.Stderr, err)
//	}
//	rt.Close()
//	os.Exit(code)
func RunProgram(rt *Runtime, path string, opts RunFileOptions) (exitCode int, err error) {
	run, err := prepareRunFile(rt, path, opts, "RunProgram")
	if err != nil {
		return 1, err
	}
	return rt.runProcessProgram(run.start, run.name, run.entry, run.shape, run.positions)
}

// fileProgram is a program whose entry is a file, ready to run
// (prepareRunFile): its start, the entry's file name, and the entry script
// of the shape shape (runProgram).
type fileProgram struct {
	start        func(*Value) error
	name         string
	entry, shape string
	// positions maps the entry's code back to its source, or is nil.
	positions *entryPositions
}

// prepareRunFile prepares the program whose entry is the file at path, of
// the source opts.Source or else the file's, for RunFile and RunProgram
// (caller, which errors name): it sets process.argv and the globals of the
// entry, and compiles the entry.
func prepareRunFile(rt *Runtime, path string, opts RunFileOptions, caller string) (fileProgram, error) {
	abs := path
	if !filepath.IsAbs(abs) {
		cwd, err := os.Getwd()
		if err != nil {
			return fileProgram{}, fmt.Errorf("ramune: %s: %w", caller, err)
		}
		abs = filepath.Join(cwd, path)
	}
	source := opts.Source
	if source == nil {
		var err error
		if source, err = os.ReadFile(abs); err != nil {
			return fileProgram{}, fmt.Errorf("ramune: %s: %w", caller, err)
		}
	}

	// process.argv[1] is the entry's absolute path, and the main module is
	// its real path, as in Node.
	name := mainModulePath(abs)
	if err := setRunGlobals(rt, name, abs, opts.Argv); err != nil {
		return fileProgram{}, err
	}

	code, asyncEntry, esm, err := compileRunFile(name, source)
	if err != nil {
		return fileProgram{}, err
	}
	if esm {
		// An ES module entry is the loader's: the program loads the file
		// itself, unless the source is not the file's, which the program
		// then evaluates as the file's module.
		start := startProgramAs("esm", name)
		if opts.Source != nil {
			start = startMemoryModule(name)
		}
		return fileProgram{start: start, name: name, entry: string(source), shape: entryScript}, nil
	}
	entry, shape := entrySource(code, asyncEntry)
	return fileProgram{start: startProgramAs("main", name), name: name, entry: entry, shape: shape, positions: commonJSEntryPositions(name, string(source), code)}, nil
}

// compileRunFile turns the source of the file at abs into the code that
// runs it as `ramune run` does: CommonJS TypeScript is transpiled, and an
// ES module (esm) keeps its source for the module loader. asyncEntry
// reports whether a CommonJS entry has top-level await. Its import() calls
// call the entry's import function (internal/importcall).
func compileRunFile(abs string, source []byte) (code string, asyncEntry, esm bool, err error) {
	text := string(source)
	if isTypeScriptFile(abs) && isTypeScriptModule(abs, text) || !isTypeScriptFile(abs) && isESMSource(abs, text) {
		// The loader compiles ES modules, TypeScript's included, itself.
		return text, false, true, nil
	}
	code, asyncEntry, _, err = compileCommonJSEntry(abs, text, false)
	return code, asyncEntry, false, err
}

// compileCommonJSEntry compiles text, the source of the CommonJS entry
// abs: TypeScript is transpiled, and import() calls call the entry's
// import function (internal/importcall). With positions, it also maps the
// code's positions back to the source's; the code is the same either way.
func compileCommonJSEntry(abs, text string, positions bool) (code string, asyncEntry bool, m *positionMap, err error) {
	// Before tsgo, whose CommonJS emit would make import() calls require()
	// calls.
	rewritten, edits := importcall.RewriteWithEdits(text, abs)
	var undo []*sourcemap.EditMap
	if positions && len(edits) != 0 {
		undo = append(undo, sourcemap.NewEditMap(text, rewritten, edits))
	}
	asyncEntry = tsgotranspile.HasTopLevelAwait(text, abs)
	if !isTypeScriptFile(abs) {
		code = hashbangToComment(rewritten)
		if positions && len(edits) != 0 {
			m = newPositionMap(text, code, "", undo)
		}
		return code, asyncEntry, m, nil
	}
	js, sourceMap, err := transpileTypeScriptForRun(abs, rewritten, positions)
	if err != nil {
		return "", false, nil, err
	}
	code = hashbangToComment(js)
	if positions {
		m = newPositionMap(text, code, sourceMap, undo)
	}
	return code, asyncEntry, m, nil
}

// entryPositions is what a program's entry needs for its frames to show
// the positions of its source: the source, the code compiled from it, and
// how to compile it again with the map of the code's positions (nil when
// the code is the source).
type entryPositions struct {
	source, code string
	transform    func() (string, *positionMap)
}

// commonJSEntryPositions returns the entryPositions of the CommonJS entry
// abs, whose code compileCommonJSEntry made from source. When the code is
// the source, only the wrapper's columns move (transform nil).
func commonJSEntryPositions(abs, source, code string) *entryPositions {
	if code == hashbangToComment(source) {
		return &entryPositions{code: code}
	}
	return &entryPositions{source: source, code: code, transform: func() (string, *positionMap) {
		again, _, m, err := compileCommonJSEntry(abs, source, true)
		if err != nil {
			return "", nil
		}
		return again, m
	}}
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
	shape = entryFunction
	if async {
		shape = entryAsync
	}
	return entryPrefix(async) + hashbangToComment(code) + "\n}; })", shape
}

// entryPrefix is the text of an entry script (entrySource) before the
// code, all of it on the code's first line.
func entryPrefix(async bool) string {
	function := "function () {"
	if async {
		function = "async function () {"
	}
	return "(function (" + importcall.Binding + ", " + importcall.MetaBinding + ") { return " + function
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
	return ext == ".ts" || ext == ".tsx" || ext == ".mts" || ext == ".cts"
}

func transformTypeScriptForRun(filename string, code []byte) ([]byte, error) {
	js, _, err := transpileTypeScriptForRun(filename, string(code), false)
	return []byte(js), err
}

// transpileTypeScriptForRun is transformTypeScriptForRun, and returns the
// source map of the JavaScript when sourceMap is true.
func transpileTypeScriptForRun(filename, code string, sourceMap bool) (js, jsSourceMap string, err error) {
	opts := tsgotranspile.Options{
		FileName:               filepath.Base(filename),
		Target:                 tsgoTarget(),
		Module:                 core.ModuleKindCommonJS,
		ExperimentalDecorators: true,
		SourceMap:              sourceMap,
		// A script stays as strict as its source, as Node runs it.
		NoImplicitUseStrict: true,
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
	r, err := tsgotranspile.Transpile(code, opts)
	if err != nil {
		return "", "", fmt.Errorf("ramune: TypeScript %s: %w", filepath.Base(filename), err)
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return "", "", fmt.Errorf("ramune: TypeScript %s: %w", filepath.Base(filename), e)
	}
	return r.JS, r.SourceMap, nil
}

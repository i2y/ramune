package ramune

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/i2y/ramune/internal/runmain"
)

// A program is what `ramune run`, RunFile and a worker thread run: an entry
// script, and then its event loop until no work is left, as Node.js runs a
// main script. Its JavaScript side is ramuneUtil.program (nodecompat.go),
// which makes the entry the main module and runs it, emits process's
// beforeExit and exit events, and ends the program when an exception that
// nothing handled reaches process (onUncaught).

// program is the state of the program running in a Runtime.
type program struct {
	cancel context.CancelFunc
	ended  atomic.Bool
	// code and err, which the engine thread writes before it sets ended, are
	// the exit code and the exception that ended the program.
	code int
	err  *JSError
}

// The shapes of entry scripts (ramuneUtil.program.runEntry).
const (
	// entryScript is a script.
	entryScript = "script"
	// entryFunction is a function expression whose call runs the entry.
	entryFunction = "function"
	// entryAsync is a function expression whose call returns the Promise of
	// an entry with top-level await.
	entryAsync = "async"
)

func init() {
	runmain.Run = func(rt any, filename, code string, kind int, async bool) (int, error) {
		r, ok := rt.(*Runtime)
		if !ok {
			return 1, fmt.Errorf("ramune: runmain: %T is not a *ramune.Runtime", rt)
		}
		entry, shape := entrySource(code, async)
		var positions *entryPositions
		if kind == runmain.File {
			// The source of a CommonJS file, compiled as RunFile compiles
			// one.
			compiled, compiledAsync, _, err := compileCommonJSEntry(filename, code, false)
			if err != nil {
				return 1, err
			}
			entry, shape = entrySource(compiled, compiledAsync)
			positions = commonJSEntryPositions(filename, code, compiled)
		}
		if kind == runmain.Module {
			// An ES module entry is the loader's. The source is for an
			// entry that has no file (standard input).
			entry, shape = code, entryScript
		}
		var start func(*Value) error
		switch kind {
		case runmain.Main, runmain.File:
			start = startProgramAs("main", filename)
		case runmain.Module:
			start = startProgramAs("esm", filename)
		case runmain.Stdin:
			// Node.js runs the script it reads from standard input as a
			// script, with the module object [stdin].
			start = startProgramAs("eval", "[stdin]")
			if !async {
				entry, shape = hashbangToComment(code), entryScript
			}
		default:
			return 1, fmt.Errorf("ramune: runmain: unknown kind %d", kind)
		}
		return r.runProcessProgram(start, filename, entry, shape, positions)
	}
}

// runProcessProgram runs a program in r as the process's program, as the
// ramune command and RunProgram run one (runProgram's arguments), and
// returns its exit code and an error it did not report on the console.
func (r *Runtime) runProcessProgram(start func(*Value) error, name, entry, shape string, positions *entryPositions) (int, error) {
	// While the program runs, its process ends as Node's does on a signal
	// no script listens for (SignalExit).
	disarm := armSignalExit()
	defer disarm()
	exitCode, _, err := r.runProgram(context.Background(), start, name, entry, shape, positions)
	// The process exits once the program ends. As Node does when the
	// process exits (ResetStdio), the terminal gets back its mode and
	// standard input its blocking mode, after the program's read handles
	// close.
	r.closeReadHandles()
	resetStdio()
	if err != nil {
		return 1, err
	}
	return exitCode, nil
}

// mainModulePath is the file of the main module whose entry is the file
// abs, an absolute path: its real path, as Node's Module._findPath gives it
// for a main module (toRealPath), or abs when it has none.
func mainModulePath(abs string) string {
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// startProgramAs starts a program on the main thread whose entry, of kind
// kind ("main", "esm" or "eval"), is name.
func startProgramAs(kind, name string) func(*Value) error {
	return func(api *Value) error {
		start, err := api.AttrErr("start")
		if err != nil {
			return err
		}
		defer start.Close()
		v, err := start.Call(kind, name)
		if err != nil {
			return err
		}
		return v.Close()
	}
}

// startMemoryModule starts a program on the main thread whose entry is an ES
// module of the file name whose source is not the file's: the entry script
// the program runs is the module's source (RunFileOptions.Source).
func startMemoryModule(name string) func(*Value) error {
	return func(api *Value) error {
		start, err := api.AttrErr("start")
		if err != nil {
			return err
		}
		defer start.Close()
		v, err := start.Call("esm", name, map[string]any{"memory": true})
		if err != nil {
			return err
		}
		return v.Close()
	}
}

// errProgramRunning is runProgram's error for a Runtime that runs a program
// already.
var errProgramRunning = errors.New("ramune: a program is already running in this Runtime")

// runProgram runs a program in r. start starts it, given ramuneUtil.program;
// then the entry runs, of the shape shape, from the file name (which stack
// traces show for a function entry), and the event loop runs until no
// work is left. At that point beforeExit is emitted, and while its listeners
// give the event loop more work, the loop goes on; then exit is emitted, and
// runProgram returns the exit code. An exception nothing handled ends the
// program, with the exit code it decided, and runProgram returns it as
// uncaught: it was reported on the console. A worker's program ends when
// the worker stops, with the exit code the worker decides (worker.go).
// positions, when the entry's code is not its source, maps the entry's
// frames back to the source.
func (r *Runtime) runProgram(ctx context.Context, start func(api *Value) error, name, entry, shape string, positions *entryPositions) (code int, uncaught *JSError, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &program{cancel: cancel}
	if !r.program.CompareAndSwap(nil, p) {
		return 1, nil, errProgramRunning
	}
	defer r.program.Store(nil)
	stopping := func() bool {
		return p.ended.Load() || (r.workerSelf != nil && r.workerSelf.halted.Load())
	}

	// The functions of ramuneUtil.program, taken before any of the
	// program's own JavaScript runs.
	api, err := r.Eval("typeof __ramuneUtil === 'object' && __ramuneUtil !== null ? __ramuneUtil.program : undefined")
	if err != nil {
		return 1, nil, err
	}
	defer api.Close()
	if api.IsUndefined() {
		return r.runPlainProgram(ctx, entry, shape)
	}
	call := func(name string, args ...any) (*Value, error) {
		fn, err := api.AttrErr(name)
		if err != nil {
			return nil, err
		}
		defer fn.Close()
		return fn.Call(args...)
	}
	// finish ends the program on the JavaScript side once runProgram
	// returns: what is uncaught later is reported as in any Runtime.
	defer func() {
		if v, err := call("finish"); err == nil {
			v.Close()
		}
	}()

	err = start(api)
	if err == nil && !stopping() {
		// A function entry is compiled as a script named after its file,
		// which stack traces show; one that does not compile goes to
		// runEntry as it is, whose evaluation throws its SyntaxError. The
		// entry reports its own exceptions, as uncaught.
		var arg any = entry
		if shape != entryScript {
			if positions != nil {
				r.sourceMaps.register(name, positions.source, positions.code, len(entryPrefix(shape == entryAsync)), positions.transform)
			}
			var fn *Value
			r.dispatch(func() {
				fn, _ = r.evalNamedLocked(entry, name)
			})
			if fn != nil {
				defer fn.Close()
				arg = fn
			}
		}
		var v *Value
		if v, err = call("runEntry", arg, shape); err == nil {
			v.Close()
		}
	}
	for err == nil && !stopping() {
		// The loop begins with the timers due, as libuv's uv_run does.
		r.dispatch(func() {
			err = r.runTimersFirstLocked()
		})
		if err != nil || stopping() {
			break
		}
		if err = r.runEventLoop(ctx, time.Time{}); err != nil || stopping() {
			break
		}
		var v *Value
		if v, err = call("beforeExit"); err != nil {
			break
		}
		listened, _ := v.Bool()
		v.Close()
		if !listened {
			break
		}
		// A listener of beforeExit may have given the event loop more
		// work, which the next round runs before beforeExit is emitted
		// again; without any, the program exits.
		var pending bool
		r.dispatch(func() {
			pending = r.hasPendingLocked()
		})
		if !pending {
			break
		}
	}
	if err == nil && !stopping() {
		var v *Value
		if v, err = call("exit"); err == nil {
			var f float64
			f, err = v.Float64()
			code = int(f)
			v.Close()
		}
	}
	switch {
	case p.ended.Load():
		return p.code, p.err, nil
	case stopping():
		return 1, nil, errProgramStopped
	case err != nil:
		return 1, nil, err
	}
	return code, nil, nil
}

// runPlainProgram runs a program in a Runtime made without NodeCompat, which
// has no process: the entry runs, then the event loop, until no work is
// left, as in any Runtime. It has no module loader either: its import()
// calls reject.
func (r *Runtime) runPlainProgram(ctx context.Context, entry, shape string) (int, *JSError, error) {
	var err error
	switch shape {
	case entryScript:
		err = r.Exec(entry)
	case entryAsync:
		_, err = r.EvalAsyncWithContext(ctx, entry+"("+noImportFunction+")()")
	default:
		err = r.Exec(entry + "(" + noImportFunction + ")();")
	}
	if err == nil {
		err = r.runEventLoop(ctx, time.Time{})
	}
	if err != nil {
		return 1, nil, err
	}
	return 0, nil, nil
}

// noImportFunction is the import function of an entry in a Runtime made
// without NodeCompat.
const noImportFunction = `function () { return Promise.reject(new Error("import() needs a Runtime made with ramune.NodeCompat()")); }`

// errProgramStopped is runProgram's error for a worker's program that ended
// because the worker stopped.
var errProgramStopped = errors.New("ramune: the worker stopped")

// endProgram ends the program running in r, after an exception nothing
// handled, with the exit code code. Called on the engine thread
// (__go_program_end).
func (r *Runtime) endProgram(code int, message, stack string) {
	p := r.program.Load()
	if p == nil || p.ended.Load() {
		return
	}
	p.code = code
	p.err = &JSError{Context: "uncaught exception", Message: message, Stack: stack}
	p.ended.Store(true)
	p.cancel()
}

// programEnded reports whether an exception ended the program running in r.
func (r *Runtime) programEnded() bool {
	p := r.program.Load()
	return p != nil && p.ended.Load()
}

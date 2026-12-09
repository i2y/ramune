// Package namedscript lets package workers run a module's script under the
// module's name, with what stack traces need to show the positions of the
// module's source, and the packages built on package ramune run code of the
// runtime's own as package ramune runs its own, without making either part
// of package ramune's API.
package namedscript

import "context"

// Source is the source a script's code was made from.
type Source struct {
	// Text is the source.
	Text string
	// Code is the code made from Text, which the script runs from Column
	// of its first line on: the script's text before the code is all on
	// that line, so the code's line numbers are the script's.
	Code   string
	Column int
	// Transform makes Code again from Text, with the source map of the
	// code (JSON, as tsgo makes it), or returns "" when it cannot. The
	// runtime calls it the first time a stack trace has a frame of the
	// script. It may be called from several goroutines, once for each
	// Runtime the script runs in. It is nil when Code is Text itself.
	Transform func() (code, sourceMap string)
}

// Exec is set by package ramune. It runs script in rt, a *ramune.Runtime,
// as Runtime.Exec runs a script, as a script named name, which its stack
// frames show. With source, the frames of the script's code show the
// positions of source.Text, where the engine's frames are mapped (Ekuma);
// JavaScriptCore's show the positions of the script.
var Exec func(rt any, name, script string, source *Source) error

// The names of the runtime's own scripts in Ekuma's stack traces, where
// Runtime.Exec's scripts, an embedder's code, are <eval>.
// JavaScriptCore's frames of the runtime's scripts have no URL.
const (
	// Internal names the runtime's own code, as Node's traces name the
	// frames of its internal modules: inspect dims its frames as it dims
	// theirs (BuiltinModule.exists in inspect_lazy.js), and the runtime's
	// walkers of raw traces pass them, by their node: prefix, as they pass
	// Node's modules.
	Internal = "node:internal/ramune"
	// Dispatcher names code that runs as a Workers runtime's native
	// dispatcher runs, which calls a module's handlers. Its name begins
	// with node:internal/ramune/, whose scripts' frames Ekuma's traces
	// leave out, as V8's leave out its built-ins', so a handler's stack
	// ends with the handler's frames, as a Workers runtime's does.
	Dispatcher = "node:internal/ramune/dispatcher"
)

// ExecInternal is set by package ramune. It runs script in rt, a
// *ramune.Runtime, as the runtime's own code named name, Internal or
// Dispatcher, as Runtime.Exec runs an embedder's.
var ExecInternal func(rt any, name, script string) error

// EvalAsyncInternal is set by package ramune. It is
// Runtime.EvalAsyncWithContext for code of the runtime's own, which it runs
// as ExecInternal runs a script named name, discarding the value.
var EvalAsyncInternal func(ctx context.Context, rt any, name, code string) error

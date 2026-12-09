// Package namedscript lets package workers run a module's script under the
// module's name, with what stack traces need to show the positions of the
// module's source, without making that part of package ramune's API.
package namedscript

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

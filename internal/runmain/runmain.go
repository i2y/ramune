// Package runmain lets the ramune command run its entry script the way
// package ramune runs a program (RunFile), without making the runner part of
// package ramune's API.
package runmain

// The kinds of entry scripts.
const (
	// Main is a CommonJS script, which becomes the main module.
	Main = iota
	// Module is an ES module bundled into a script.
	Module
	// Stdin is a CommonJS script read from standard input, which runs as
	// Node.js runs the script it reads from standard input.
	Stdin
)

// Run is set by package ramune. It runs code, the compiled code of the
// entry of the file filename (CommonJS, or a CommonJS bundle of an ES
// module), in rt, a *ramune.Runtime made with NodeCompat, as Node.js runs a
// main script, and returns the program's exit code. async reports whether
// code has top-level await. err is an error Run did not report on the
// Runtime's console: an exception that ended the program was reported
// there. While the program runs, the process ends as Node.js's does on a
// signal no script listens for.
var Run func(rt any, filename, code string, kind int, async bool) (exitCode int, err error)

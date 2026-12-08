package ramune

import (
	"embed"
	"fmt"
	"strings"
)

// nodeLibFiles holds Ramune's verbatim copies of the Node.js builtin modules
// that share the lazy internal-module graph with the inspect port
// (nodelib/), and the JavaScript ports of the C++ bindings they call through
// internalBinding (nodebinding/). A directory pattern leaves out the files
// whose names start with an underscore, such as _http_agent.js, so a
// pattern of their own names them.
//
//go:embed nodelib nodebinding nodelib/_*.js
var nodeLibFiles embed.FS

// nodeBindingPrefix starts the ids of the binding modules: internalBinding
// requires "binding:buffer" for internalBinding('buffer').
const nodeBindingPrefix = "binding:"

// nodeModuleSource returns the source of an embedded Node module. The inspect
// port predates the generic loader and is already textually wrapped as a
// function expression; the other sources are wrapped by nodeModuleWrapper.
func nodeModuleSource(id string) (string, bool) {
	if id == "internal/util/inspect" {
		return inspectNodeJS, true
	}
	path := "nodelib/" + id + ".js"
	if name, ok := strings.CutPrefix(id, nodeBindingPrefix); ok {
		path = "nodebinding/" + name + ".js"
	}
	b, err := nodeLibFiles.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// nodeModuleWrapper returns the module's source as a function expression of
// Node's internal-module parameters. The wrapper's head shares the first line
// with the source, so line numbers in stack traces are those of the file.
func nodeModuleWrapper(id string) (string, error) {
	src, ok := nodeModuleSource(id)
	if !ok {
		return "", fmt.Errorf("unknown Node module %q", id)
	}
	if id == "internal/util/inspect" {
		return src, nil
	}
	return "(function (exports, require, module, process, internalBinding, primordials) {" + src + "\n})", nil
}

// nodeModuleScriptName is the script name of a Node module in stack traces:
// Node's own "node:buffer" form, which Node's isInsideNodeModules skips as
// an internal frame.
func nodeModuleScriptName(id string) string {
	return "node:" + id
}

// captureStartupGlobalsLocked hands the internal-module graph the globals
// that the install steps define and that Node's modules use as Node's
// internals use theirs (typed array constructors, Blob, File, DOMException,
// process). It must run after the last install step and before any user code,
// user modules and preload JS included, so that what user code assigns to
// those globals does not reach the modules.
func (r *Runtime) captureStartupGlobalsLocked() error {
	return r.execLocked("globalThis.__ramuneUtil.captureStartupGlobals()")
}

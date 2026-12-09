//go:build !jsc

package ramune

import _ "embed"

// stackTraceJS installs V8's stack trace API (Error.captureStackTrace,
// Error.stackTraceLimit, Error.prepareStackTrace and the formatting of
// stacks) in the realm it is evaluated in. JavaScriptCore has
// Error.captureStackTrace and Error.stackTraceLimit of its own.
//
//go:embed stacktrace_ekuma.js
var stackTraceJS string

// stackTraceScriptName names the script in Ekuma's traces. The traces that
// the script formats leave out the calls of the scripts whose names begin
// with this one's up to its last slash (node:internal/ramune/: this script,
// objectAssignScriptName's, the lazy graph of inspect_lazy.js and
// namedscript.Dispatcher's), the runtime's stand-ins for native code, as
// V8's leave out its built-ins; the node: prefix makes the runtime's walkers
// of raw traces (callerFrame and isInsideNodeModules in inspect_lazy.js)
// pass them, and the runtime's other scripts (namedscript.Internal), as they
// pass Node's modules.
const stackTraceScriptName = "node:internal/ramune/stack_trace"

// stackTraceScript installs the stack trace API in a realm (see
// installRealmBuiltins). With true as its argument (the realm of the
// Runtime), the runtime's own JavaScript gets the hooks
// (globalThis.__ramuneStackTrace, which captureStartupGlobals removes).
var stackTraceScript = &realmScript{name: stackTraceScriptName, source: stackTraceJS, what: "stack trace API"}

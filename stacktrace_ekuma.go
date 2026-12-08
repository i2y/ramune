//go:build !jsc

package ramune

import (
	"context"
	_ "embed"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

// stackTraceJS installs V8's stack trace API (Error.captureStackTrace,
// Error.stackTraceLimit, Error.prepareStackTrace and the formatting of
// stacks) in the realm it is evaluated in. JavaScriptCore has
// Error.captureStackTrace and Error.stackTraceLimit of its own.
//
//go:embed stacktrace_ekuma.js
var stackTraceJS string

// stackTraceScriptName names the script in Ekuma's traces. The traces that
// the script formats leave its calls out; the node: prefix makes the
// runtime's walkers of raw traces (callerFrame and isInsideNodeModules in
// inspect_lazy.js) pass them as they pass Node's modules.
const stackTraceScriptName = "node:internal/ramune/stack_trace"

var (
	stackTraceScriptOnce sync.Once
	stackTraceUnbound    *ekuma.UnboundScript
	stackTraceParseErr   error
)

// installStackTraceAPI installs the stack trace API in realm. With
// exposeHooks (the realm of the Runtime), the runtime's own JavaScript gets
// the hooks (globalThis.__ramuneStackTrace, which captureStartupGlobals
// removes). Must be called on the engine goroutine.
func (r *Runtime) installStackTraceAPI(realm *ekuma.Realm, exposeHooks bool) error {
	stackTraceScriptOnce.Do(func() {
		// Not under this Runtime's context: the result, or the error, is
		// kept for every Runtime of the process.
		stackTraceUnbound, stackTraceParseErr = ekuma.ParseUnboundScript(context.Background(), stackTraceScriptName, stackTraceJS)
	})
	if stackTraceParseErr != nil {
		return r.jsError("Parse stack trace API", stackTraceParseErr)
	}
	ctx, leave := r.entry()
	defer leave()
	install, err := realm.BindScript(stackTraceUnbound).Evaluate(ctx)
	if err != nil {
		return r.jsError("Install stack trace API", err)
	}
	if _, err := install.Invoke(ctx, exposeHooks); err != nil {
		return r.jsError("Install stack trace API", err)
	}
	return nil
}

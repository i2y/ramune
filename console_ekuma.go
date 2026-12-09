//go:build !jsc

package ramune

import (
	"context"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

var (
	inspectNodeScriptOnce sync.Once
	inspectLazyUnbound    *ekuma.UnboundScript
	inspectNodeParseErr   error
)

// installConsoleHooksLocked installs the backend-specific inspection hooks.
// Ekuma exposes a Promise's state and result without marking it handled. The
// shim captures both hooks and removes them before user code runs.
func (r *Runtime) installConsoleHooksLocked() error {
	if err := r.execLocked("globalThis.__go_console_backend = 'ekuma';"); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_compile_node_module", func(args []any) (any, error) {
		if len(args) == 0 {
			return nil, nil
		}
		id, _ := args[0].(string)
		return r.compileNodeModuleLocked(id)
	}); err != nil {
		return err
	}
	if err := r.installNodeNativesLocked(); err != nil {
		return err
	}
	fn := r.vm.FuncOf("__go_inspect_promise", func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		if len(args) == 0 || !args[0].IsPromise() {
			return nil, nil
		}
		state, result := args[0].PromiseState()
		return map[string]any{
			"state":  state.String(),
			"result": result,
		}, nil
	})
	if err := r.vm.Global().Set(context.Background(), "__go_inspect_promise", fn); err != nil {
		return r.jsError("installConsoleHooks", err)
	}
	return r.registerFuncLocked("__go_load_node_inspect", func(args []any) (any, error) {
		if err := r.evalInspectModuleLocked(); err != nil {
			return nil, err
		}
		return true, nil
	})
}

// evalInspectModuleLocked evaluates Node's inspect module. The parse is
// process-wide; each VM binds the immutable unbound script and evaluates it
// under the same entry context that execLocked uses.
func (r *Runtime) evalInspectModuleLocked() error {
	inspectNodeScriptOnce.Do(func() {
		// Not under this Runtime's context: the result, or the error, is
		// kept for every Runtime of the process. The graph stands in for
		// V8's primordials and Node's C++ bindings: its name begins with
		// node:internal/ramune/, so traces leave out its frames, as they
		// leave out built-ins' (see stackTraceScriptName).
		inspectLazyUnbound, inspectNodeParseErr = ekuma.ParseUnboundScript(context.Background(), "node:internal/ramune/inspect_lazy", inspectLazyJS)
	})
	if inspectNodeParseErr != nil {
		return r.jsError("Parse inspect", inspectNodeParseErr)
	}
	lazyScript := r.vm.BindScript(inspectLazyUnbound)
	ctx, leave := r.entry()
	defer leave()
	if _, err := lazyScript.Evaluate(ctx); err != nil {
		return r.jsError("Exec", err)
	}
	return nil
}

//go:build ekuma

package ramune

import (
	"context"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

var (
	inspectNodeScriptOnce sync.Once
	inspectLazyUnbound    *ekuma.UnboundScript
	inspectNodeUnbound    *ekuma.UnboundScript
	inspectNodeParseErr   error
)

// installConsoleHooksLocked installs the backend-specific inspection hooks.
// Ekuma exposes a Promise's state and result without marking it handled. The
// shim captures both hooks and removes them before user code runs.
func (r *Runtime) installConsoleHooksLocked() error {
	if err := r.execLocked("globalThis.__go_console_backend = 'ekuma';"); err != nil {
		return err
	}
	fn := r.vm.FuncOf("__go_inspect_promise", func(_ ekuma.Value, args []ekuma.Value) (any, error) {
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
		inspectLazyUnbound, inspectNodeParseErr = ekuma.ParseUnboundScript(scriptName+"#lazy", inspectLazyJS)
		if inspectNodeParseErr != nil {
			return
		}
		inspectNodeUnbound, inspectNodeParseErr = ekuma.ParseUnboundScript(scriptName, inspectNodeJS+inspectNodeInvokeJS)
	})
	if inspectNodeParseErr != nil {
		return r.jsError("Parse inspect", inspectNodeParseErr)
	}
	lazyScript := r.vm.BindScript(inspectLazyUnbound)
	inspectScript := r.vm.BindScript(inspectNodeUnbound)
	ctx, leave := r.entry()
	defer leave()
	if _, err := lazyScript.Evaluate(ctx); err != nil {
		return r.jsError("Exec", err)
	}
	if _, err := inspectScript.Evaluate(ctx); err != nil {
		return r.jsError("Exec", err)
	}
	return nil
}

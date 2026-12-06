//go:build !ekuma

package ramune

// installConsoleHooksLocked installs the backend-specific inspection hooks.
// The JavaScriptCore C API does not expose a Promise's state. The backend
// marker lets the inspect port convert JavaScriptCore's native stack syntax;
// the shim captures it before user code runs. The inspect loader is likewise
// temporary: the shim captures it and removes it before installation returns.
func (r *Runtime) installConsoleHooksLocked() error {
	if err := r.execLocked("globalThis.__go_console_backend = 'jsc';"); err != nil {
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
	return r.registerFuncLocked("__go_load_node_inspect", func(args []any) (any, error) {
		if err := r.evalInspectModuleLocked(); err != nil {
			return nil, err
		}
		return true, nil
	})
}

// evalInspectModuleLocked evaluates Node's inspect module. JSC has no
// process-wide compile cache in its C API, so each Runtime evaluates the
// source once on first use. Nested entry from the GoFunc callback is safe:
// dispatch() executes it directly on this Runtime's engine goroutine.
func (r *Runtime) evalInspectModuleLocked() error {
	return r.execLocked(inspectLazyJS)
}

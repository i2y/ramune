//go:build ekuma

package ramune

import (
	"context"

	"github.com/hajimehoshi/ekuma"
)

// installConsoleHooksLocked installs the backend-specific inspection hooks.
// Ekuma exposes a Promise's state and result without marking it handled.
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
	return nil
}

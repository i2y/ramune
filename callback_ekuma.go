//go:build !jsc

package ramune

import (
	"context"
	"fmt"

	"github.com/hajimehoshi/ekuma"
)

// RegisterFunc registers a Go function as a global JavaScript function.
func (r *Runtime) RegisterFunc(name string, fn GoFunc) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	err := ErrAlreadyClosed
	r.dispatch(func() {
		err = r.registerFuncLocked(name, fn)
	})
	return err
}

// registerFuncLocked registers a Go function. Must be called on the engine
// goroutine. The arguments and the result are converted as on
// JavaScriptCore: objects reach fn through JSON, functions as *JSFunc, and
// a result that cannot be converted is undefined.
func (r *Runtime) registerFuncLocked(name string, fn GoFunc) error {
	f := r.vm.FuncOf(name, func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
		goArgs := make([]any, len(args))
		for i, arg := range args {
			goArgs[i] = r.jsToGoCallback(arg)
		}
		result, err := fn(goArgs)
		if err != nil {
			return nil, r.goFuncError(err)
		}
		jsVal, err := r.goToJS(result)
		if err != nil {
			// A result that cannot cross (NaN in a slice, an unsupported
			// type) must throw, not silently become undefined: the hybrid
			// shim's try/catch fallback depends on the error surfacing.
			return nil, r.goFuncError(fmt.Errorf("ramune: result conversion: %w", err))
		}
		return jsVal, nil
	})
	if err := r.vm.Global().Set(context.Background(), name, f); err != nil {
		return r.jsError("RegisterFunc", err)
	}
	return nil
}

// goFuncError returns the exception that the error of a GoFunc throws: an
// Error whose string form is the error's message, which JavaScriptCore
// throws as a string.
func (r *Runtime) goFuncError(err error) error {
	e, callErr := r.builtins.goError.Invoke(context.Background(), err.Error())
	if callErr != nil {
		// Ekuma throws new Error(err.Error()).
		return err
	}
	return &ekuma.ScriptError{Value: e}
}

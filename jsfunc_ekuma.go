//go:build ekuma

package ramune

import (
	"fmt"
	"sync/atomic"

	"github.com/hajimehoshi/ekuma"
)

// JSFunc wraps a JavaScript function reference, allowing it to be called from Go.
// Created automatically when a JS function is passed as an argument to a GoFunc callback.
// Ekuma values are garbage collected; Close only marks the JSFunc as released.
type JSFunc struct {
	noCopy noCopy
	rt     *Runtime
	fn     ekuma.Value
	closed atomic.Bool
}

func (r *Runtime) newJSFunc(fn ekuma.Value) *JSFunc {
	return &JSFunc{rt: r, fn: fn}
}

// Call invokes the JavaScript function with the given arguments.
// Returns the result converted to a Go value (bool, float64, string, nil,
// map[string]any, []any, or *JSFunc).
// Safe to call from any goroutine and from within GoFunc callbacks.
func (f *JSFunc) Call(args ...any) (any, error) {
	if f == nil || f.closed.Load() {
		return nil, ErrNilValue
	}
	var result any
	err := ErrAlreadyClosed
	f.rt.dispatch(func() {
		result, err = f.callLocked(args...)
	})
	return result, err
}

// callLocked is Call for code that runs on the engine goroutine: a GoFunc,
// or a manager's ProcessEvents. It skips dispatch, whose check for the
// engine goroutine costs a stack trace.
func (f *JSFunc) callLocked(args ...any) (any, error) {
	if f == nil || f.closed.Load() {
		return nil, ErrNilValue
	}
	jsArgs := make([]any, len(args))
	for i, arg := range args {
		jsVal, e := f.rt.goToJS(arg)
		if e != nil {
			return nil, fmt.Errorf("ramune: JSFunc.Call arg %d: %w", i, e)
		}
		jsArgs[i] = jsVal
	}
	ret, e := f.rt.call(f.fn, jsArgs...)
	if e != nil {
		return nil, f.rt.jsError("JSFunc.Call", e)
	}
	return f.rt.jsToGoCallback(ret), nil
}

// Close releases the JavaScript function reference.
// Safe to call multiple times or on nil.
func (f *JSFunc) Close() error {
	if f != nil {
		f.closed.Store(true)
	}
	return nil
}

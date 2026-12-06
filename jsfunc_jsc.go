//go:build !ekuma

package ramune

import (
	"fmt"
	"sync/atomic"
)

// JSFunc wraps a JavaScript function reference, allowing it to be called from Go.
// Created automatically when a JS function is passed as an argument to a GoFunc callback.
// Call Close() when done to release the JS reference.
type JSFunc struct {
	noCopy noCopy
	rt     *Runtime
	ptr    uintptr // JSObjectRef (protected)
	closed atomic.Bool
}

func (r *Runtime) newJSFunc(ptr uintptr) *JSFunc {
	r.jsValueProtect(r.ctx, ptr)
	r.unprotectMu.Lock()
	if r.protectedPtrs == nil {
		r.protectedPtrs = make(map[uintptr]int)
	}
	r.protectedPtrs[ptr]++
	r.unprotectMu.Unlock()
	return &JSFunc{rt: r, ptr: ptr}
}

// Call invokes the JavaScript function with the given arguments.
// Returns the result converted to a Go value (bool, float64, string, nil,
// map[string]any, or []any).
// Safe to call from any goroutine and from within GoFunc callbacks.
func (f *JSFunc) Call(args ...any) (any, error) {
	if f == nil || f.closed.Load() {
		return nil, ErrNilValue
	}
	var result any
	var err error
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
	roots := jsTempRoots{r: f.rt}
	defer roots.release()
	jsArgs := make([]uintptr, len(args))
	for i, arg := range args {
		jsVal, e := roots.conv(arg)
		if e != nil {
			return nil, fmt.Errorf("ramune: JSFunc.Call arg %d: %w", i, e)
		}
		jsArgs[i] = jsVal
	}

	var exc uintptr
	ret := f.rt.jsObjectCallAsFunction(
		f.rt.ctx, f.ptr, 0,
		uint64(len(jsArgs)), jsArgs,
		&exc,
	)
	if ret == 0 {
		if exc != 0 {
			msg, stack := f.rt.getExceptionInfo(exc)
			return nil, &JSError{Context: "JSFunc.Call", Message: msg, Stack: stack}
		}
		return nil, &JSError{Context: "JSFunc.Call", Message: "JavaScript exception occurred"}
	}

	// Converting ret takes several calls and can run JS.
	roots.keep(ret)
	return f.rt.jsToGoCallback(ret), nil
}

// Close releases the JavaScript function reference.
// Safe to call multiple times or on nil.
func (f *JSFunc) Close() error {
	if f == nil || f.closed.Swap(true) {
		return nil
	}
	if f.rt.closed.Load() {
		f.ptr = 0
		return nil
	}
	f.rt.unprotectMu.Lock()
	f.rt.unprotectQueue = append(f.rt.unprotectQueue, f.ptr)
	if f.rt.protectedPtrs != nil {
		f.rt.protectedPtrs[f.ptr]--
		if f.rt.protectedPtrs[f.ptr] <= 0 {
			delete(f.rt.protectedPtrs, f.ptr)
		}
	}
	f.rt.unprotectMu.Unlock()
	f.ptr = 0
	return nil
}

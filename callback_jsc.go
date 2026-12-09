//go:build jsc

package ramune

import (
	"encoding/json"
	"unsafe"

	"github.com/ebitengine/purego"
)

// RegisterFunc registers a Go function as a global JavaScript function.
func (r *Runtime) RegisterFunc(name string, fn GoFunc) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	var err error
	r.dispatch(func() {
		err = r.registerFuncLocked(name, fn)
	})
	return err
}

// registerFuncLocked registers a Go function. Must be called with rt.mu held.
// Each function is a host function of its own, made with the Runtime's one
// purego callback (purego has a fixed number of callback slots, so a callback
// per function would run out). The callback finds the Go function by the
// function object JSC calls it with, and converts the arguments where JSC
// passes them: no JavaScript wrapper, arguments array or id crosses the FFI.
func (r *Runtime) registerFuncLocked(name string, fn GoFunc) error {
	if err := r.ensureDispatcher(); err != nil {
		return err
	}

	jsName := r.jsStringCreate(name)
	defer r.jsStringRelease(jsName)

	fnObj := r.jsObjectMakeFunctionWithCallback(r.ctx, jsName, r.goFuncCallback)
	if fnObj == 0 {
		return &JSError{Context: "RegisterFunc", Message: "failed to create the function"}
	}
	// JSC does not move objects, so the function's address names it for as
	// long as it lives. A collected function's address can only be reused by
	// a function registered later, which replaces the entry.
	r.goFuncs[fnObj] = fn

	global := r.jsContextGetGlobalObject(r.ctx)
	r.jsObjectSetProperty(r.ctx, global, jsName, fnObj, 0, nil)

	return nil
}

// ensureDispatcher creates the callback of every registered Go function
// (once per Runtime).
func (r *Runtime) ensureDispatcher() error {
	if r.goFuncCallback != 0 {
		return nil
	}

	// Serialize via puregoMu: purego.NewCallback uses global state.
	puregoMu.Lock()
	cb := purego.NewCallback(func(ctx, function, thisObject uintptr, argc uint64, argv, exc uintptr) uintptr {
		fn, ok := r.goFuncs[function]
		if !ok {
			return r.jsValueMakeUndefined(r.ctx)
		}

		goArgs := make([]any, argc)
		for i := range goArgs {
			arg := *(*uintptr)(unsafe.Pointer(argv + uintptr(i)*unsafe.Sizeof(uintptr(0))))
			goArgs[i] = r.jsToGoCallback(arg)
		}

		result, err := fn(goArgs)
		if err != nil {
			if exc != 0 {
				errStr := r.jsStringCreate(err.Error())
				errVal := r.jsValueMakeString(r.ctx, errStr)
				r.jsStringRelease(errStr)
				*(*uintptr)(unsafe.Pointer(exc)) = errVal
			}
			return r.jsValueMakeUndefined(r.ctx)
		}

		jsVal, convErr := r.goToJS(result)
		if convErr != nil {
			// A result that cannot cross (NaN in a slice, an unsupported
			// type) must throw, not silently become undefined: the hybrid
			// shim's try/catch fallback depends on the error surfacing.
			if exc != 0 {
				errStr := r.jsStringCreate("ramune: result conversion: " + convErr.Error())
				errVal := r.jsValueMakeString(r.ctx, errStr)
				r.jsStringRelease(errStr)
				*(*uintptr)(unsafe.Pointer(exc)) = errVal
			}
			return r.jsValueMakeUndefined(r.ctx)
		}
		return jsVal
	})
	puregoMu.Unlock()

	r.callbacks = append(r.callbacks, cb)
	r.goFuncs = make(map[uintptr]GoFunc)
	r.goFuncCallback = cb
	return nil
}

// jsToGoCallback converts a JSValueRef to a Go value without returning *Value.
// This avoids mutex deadlock since callbacks run with the mutex already held.
// Functions become *JSFunc; ArrayBuffers, typed arrays and DataViews become a
// []byte copy of their bytes; other objects are converted via JSON.stringify
// to map[string]any or []any.
func (r *Runtime) jsToGoCallback(ptr uintptr) any {
	if ptr == 0 {
		return nil
	}
	typ := r.jsValueGetType(r.ctx, ptr)
	switch typ {
	case jsTypeUndefined, jsTypeNull:
		return nil
	case jsTypeBoolean:
		return r.jsValueToBoolean(r.ctx, ptr)
	case jsTypeNumber:
		return r.jsValueToNumber(r.ctx, ptr, nil)
	case jsTypeString:
		return r.jsValueToGoString(ptr)
	default:
		// Function: wrap as *JSFunc for callable access from Go.
		obj := r.jsValueToObject(r.ctx, ptr, nil)
		if obj != 0 && r.jsObjectIsFunction(r.ctx, obj) {
			return r.newJSFunc(obj)
		}
		if b, ok := r.bufferSourceBytes(obj); ok {
			return b
		}
		// Object: convert via JSON.stringify → json.Unmarshal.
		return r.jsObjectToGo(ptr)
	}
}

// ensureJSONStringify caches the JSON.stringify function reference.
// Must be called with rt.mu held.
func (r *Runtime) ensureJSONStringify() {
	if r.jsonStringifyFn != 0 {
		return
	}
	global := r.jsContextGetGlobalObject(r.ctx)
	jsonName := r.jsStringCreate("JSON")
	defer r.jsStringRelease(jsonName)
	jsonObj := r.jsObjectGetProperty(r.ctx, global, jsonName, nil)

	strName := r.jsStringCreate("stringify")
	defer r.jsStringRelease(strName)
	fn := r.jsObjectGetProperty(r.ctx, jsonObj, strName, nil)

	r.jsValueProtect(r.ctx, fn)
	r.jsonStringifyFn = fn
}

// jsObjectToGo converts a JS object to map[string]any or []any via JSON.stringify.
// Falls back to toString on failure. Must be called with rt.mu held.
func (r *Runtime) jsObjectToGo(ptr uintptr) any {
	r.ensureJSONStringify()

	fnObj := r.jsValueToObject(r.ctx, r.jsonStringifyFn, nil)
	if fnObj == 0 {
		return r.jsValueToGoString(ptr)
	}

	args := []uintptr{ptr}
	result := r.jsObjectCallAsFunction(r.ctx, fnObj, 0, 1, args, nil)
	if result == 0 {
		return r.jsValueToGoString(ptr)
	}

	jsonStr := r.jsValueToGoString(result)
	var v any
	if err := json.Unmarshal([]byte(jsonStr), &v); err != nil {
		return r.jsValueToGoString(ptr)
	}
	return v
}

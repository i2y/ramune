//go:build !ekuma

package ramune

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JSType constants matching JavaScriptCore's JSType enum.
const (
	jsTypeUndefined int32 = 0
	jsTypeNull      int32 = 1
	jsTypeBoolean   int32 = 2
	jsTypeNumber    int32 = 3
	jsTypeString    int32 = 4
	jsTypeObject    int32 = 5
	jsTypeSymbol    int32 = 6
)

// jsTempRoots keeps the JS values Go holds between two JSC calls alive.
// JSC finds its roots by scanning the native thread stack conservatively,
// and never sees goroutine stacks or the Go heap, so a value that only Go
// refers to can be freed by any call that allocates; using it afterwards
// reads freed memory. Keep each value as soon as it is created, and release
// them once JSC holds them (after the call they are arguments to, for
// example). Use it on the engine thread only.
type jsTempRoots struct {
	r    *Runtime
	vals []uintptr
}

// keep protects v until release.
func (t *jsTempRoots) keep(v uintptr) uintptr {
	if v != 0 {
		t.r.jsValueProtect(t.r.ctx, v)
		t.vals = append(t.vals, v)
	}
	return v
}

// conv converts v with goToJS and keeps the result when it is a new
// cell. Booleans, numbers and null are not cells, and a *Value or *JSFunc
// is already protected, so those skip the two extra JSC calls.
func (t *jsTempRoots) conv(v any) (uintptr, error) {
	jv, err := t.r.goToJS(v)
	if err != nil {
		return 0, err
	}
	switch v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32,
		float32, float64, *Value, *JSFunc:
		return jv, nil
	}
	return t.keep(jv), nil
}

// release unprotects every kept value.
func (t *jsTempRoots) release() {
	for _, v := range t.vals {
		t.r.jsValueUnprotect(t.r.ctx, v)
	}
	t.vals = t.vals[:0]
}

// jsStringCreate returns a new JSStringRef holding s; release it with
// jsStringRelease. JSStringCreateWithUTF8CString ends a string at its first NUL
// byte and turns one that is not valid UTF-8 into the empty string, so such
// strings go through UTF-16 instead, with U+FFFD for each byte that is not
// part of valid UTF-8.
func (r *Runtime) jsStringCreate(s string) uintptr {
	if strings.IndexByte(s, 0) < 0 && utf8.ValidString(s) {
		return r.jsStringCreateWithUTF8CString(s)
	}
	units := utf16.Encode([]rune(s))
	ret := r.jsStringCreateWithCharacters(&units[0], uint64(len(units)))
	runtime.KeepAlive(units)
	return ret
}

// goToJS converts a Go value to a JSValueRef. The result is not protected:
// keep it with jsTempRoots if another JSC call can run before JSC holds it.
// Must be called with rt.mu held.
func (r *Runtime) goToJS(v any) (uintptr, error) {
	switch val := v.(type) {
	case *Value:
		if val == nil || val.ptr == 0 {
			return r.jsValueMakeNull(r.ctx), nil
		}
		runtime.KeepAlive(val)
		return val.ptr, nil
	case ownedValue:
		if val.Value == nil || val.ptr == 0 {
			return r.jsValueMakeNull(r.ctx), nil
		}
		// Close queues the unprotect, which runs at the next evaluation:
		// JavaScript holds the value by then.
		ptr := val.ptr
		val.Close()
		return ptr, nil
	case *JSFunc:
		if val == nil || val.ptr == 0 {
			return r.jsValueMakeNull(r.ctx), nil
		}
		return val.ptr, nil
	case bool:
		return r.jsValueMakeBoolean(r.ctx, val), nil
	case int:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case int8:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case int16:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case int32:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case int64:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case uint:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case uint8:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case uint16:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case uint32:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case float32:
		return r.jsValueMakeNumber(r.ctx, float64(val)), nil
	case float64:
		return r.jsValueMakeNumber(r.ctx, val), nil
	case string:
		jsStr := r.jsStringCreate(val)
		defer r.jsStringRelease(jsStr)
		return r.jsValueMakeString(r.ctx, jsStr), nil
	case nil:
		return r.jsValueMakeNull(r.ctx), nil
	case []byte:
		return r.makeUint8Array(val)
	case map[string]any:
		return r.jsonParseToJS(val)
	case []any:
		return r.jsonParseToJS(val)
	case jsArray:
		return r.jsArrayToJS(val)
	default:
		rv := reflect.ValueOf(v)
		origVal := rv

		// Check for Promise type (has Await() method) → convert to JS Promise
		if rv.Kind() == reflect.Ptr && rv.MethodByName("Await").IsValid() {
			return r.promiseToJS(rv)
		}

		// Handle arbitrary slices via reflection (e.g. []int, []string)
		if rv.Kind() == reflect.Slice {
			return r.jsonParseToJS(val)
		}

		// Handle arbitrary maps with string keys via reflection (e.g. map[string]int)
		if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
			return r.jsonParseToJS(val)
		}

		if rv.Kind() == reflect.Ptr {
			rv = rv.Elem()
		}
		if rv.Kind() == reflect.Struct {
			return r.structToJSObject(origVal, rv)
		}
		return 0, fmt.Errorf("ramune: unsupported Go type %T", v)
	}
}

// jsArrayToJS makes the Array of a jsArray. Its elements are kept until the
// Array holds them, as converting one can collect what the others made.
func (r *Runtime) jsArrayToJS(items jsArray) (uintptr, error) {
	roots := jsTempRoots{r: r}
	defer roots.release()
	elems := make([]uintptr, len(items))
	for i, item := range items {
		jv, err := roots.conv(item)
		if err != nil {
			return 0, fmt.Errorf("ramune: array item %d: %w", i, err)
		}
		elems[i] = jv
	}
	var exc uintptr
	arr := r.jsObjectMakeArray(r.ctx, uint64(len(elems)), elems, &exc)
	runtime.KeepAlive(elems)
	if exc != 0 {
		return 0, &JSError{Context: "jsArray", Message: r.jsValueToGoString(exc)}
	}
	return arr, nil
}

// promiseToJS converts a Go *promise.Promise[T] to a JS Promise.
// It spawns a goroutine that calls Await(), then resolves/rejects the JS Promise.
func (r *Runtime) promiseToJS(rv reflect.Value) (uintptr, error) {
	r.nativeMethodSeq++
	seq := r.nativeMethodSeq
	resolveName := fmt.Sprintf("__promise_resolve_%d", seq)
	rejectName := fmt.Sprintf("__promise_reject_%d", seq)

	// Create JS Promise that stores resolve/reject as globals
	jsCode := fmt.Sprintf(
		`new Promise(function(resolve, reject) {
			globalThis.%s = function(v) { resolve(v); };
			globalThis.%s = function(e) { reject(e); };
		})`,
		resolveName, rejectName,
	)
	jsPromise, err := r.evalScriptLocked(jsCode, "promise-bridge")
	if err != nil {
		return 0, fmt.Errorf("promiseToJS: %w", err)
	}

	awaitMethod := rv.MethodByName("Await")
	// Mark this bridge as pending so RunEventLoopFor doesn't return before
	// the resolver fires. Decrement after the dispatched resolve/reject runs.
	r.nativePromiseCount.Add(1)
	go func() {
		defer r.nativePromiseCount.Add(-1)
		results := awaitMethod.Call(nil)
		// results[0] = value, results[1] = error
		r.dispatch(func() {
			if len(results) >= 2 && !results[1].IsNil() {
				errMsg := results[1].Interface().(error).Error()
				r.execLocked(fmt.Sprintf("globalThis.%s(%q);delete globalThis.%s;delete globalThis.%s;",
					rejectName, errMsg, resolveName, rejectName))
			} else if len(results) >= 1 {
				val := results[0].Interface()
				// Convert value to JSON for passing to JS
				jsVal, convErr := r.goToJS(val)
				if convErr != nil {
					r.execLocked(fmt.Sprintf("globalThis.%s(%q);delete globalThis.%s;delete globalThis.%s;",
						rejectName, convErr.Error(), resolveName, rejectName))
					return
				}
				// Store value in temp, resolve, cleanup
				tmpName := fmt.Sprintf("__pval_%d", seq)
				jsKey := r.jsStringCreate(tmpName)
				globalObj := r.jsContextGetGlobalObject(r.ctx)
				r.jsObjectSetProperty(r.ctx, globalObj, jsKey, jsVal, 0, nil)
				r.jsStringRelease(jsKey)
				r.execLocked(fmt.Sprintf("globalThis.%s(globalThis.%s);delete globalThis.%s;delete globalThis.%s;delete globalThis.%s;",
					resolveName, tmpName, resolveName, rejectName, tmpName))
			}
		})
		r.Wake()
	}()

	return jsPromise, nil
}

// ensureJSONParse caches the JSON.parse function reference.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) ensureJSONParse() {
	if r.jsonParseFn != 0 {
		return
	}
	global := r.jsContextGetGlobalObject(r.ctx)
	jsonName := r.jsStringCreate("JSON")
	defer r.jsStringRelease(jsonName)
	jsonObj := r.jsObjectGetProperty(r.ctx, global, jsonName, nil)

	parseName := r.jsStringCreate("parse")
	defer r.jsStringRelease(parseName)
	fn := r.jsObjectGetProperty(r.ctx, jsonObj, parseName, nil)

	r.jsValueProtect(r.ctx, fn)
	r.jsonParseFn = fn
}

// jsonParseToJS converts a Go value to a JSValueRef via JSON.parse.
// This avoids using jsObjectMake + jsObjectSetProperty which can corrupt
// JSC's structure table under rapid structure transitions.
// Must be called on the dedicated JSC goroutine.
func (r *Runtime) jsonParseToJS(v any) (uintptr, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return 0, fmt.Errorf("ramune: json.Marshal: %w", err)
	}
	r.ensureJSONParse()
	fnObj := r.jsValueToObject(r.ctx, r.jsonParseFn, nil)
	if fnObj == 0 {
		return 0, fmt.Errorf("ramune: JSON.parse not available")
	}
	jsStr := r.jsStringCreate(string(data))
	jsVal := r.jsValueMakeString(r.ctx, jsStr)
	r.jsStringRelease(jsStr)
	args := []uintptr{jsVal}
	var exc uintptr
	result := r.jsObjectCallAsFunction(r.ctx, fnObj, 0, 1, args, &exc)
	if exc != 0 {
		msg := r.jsValueToGoString(exc)
		return 0, fmt.Errorf("ramune: JSON.parse: %s", msg)
	}
	if result == 0 {
		return r.jsValueMakeNull(r.ctx), nil
	}
	return result, nil
}

// structToJSObject converts a Go struct to a JS object with live getter/setter
// properties and callable methods. Uses per-type callback registration to avoid
// leaking GoFuncs for every instance.
func (r *Runtime) structToJSObject(origVal, rv reflect.Value) (uintptr, error) {
	methodTarget := origVal
	if methodTarget.Kind() != reflect.Ptr {
		ptr := reflect.New(rv.Type())
		ptr.Elem().Set(rv)
		methodTarget = ptr
	}

	r.ensureNativeReg()
	info := r.nativeReg.ensureTypeRegistered(r, rv.Type())
	instanceID := r.nativeReg.registerInstance(methodTarget)
	jsCode := info.generateJSObject(instanceID)

	jsObj, err := r.evalScriptLocked(jsCode, "native-struct")
	if err != nil {
		r.nativeReg.releaseInstance(instanceID)
		return 0, fmt.Errorf("structToJSObject: %w", err)
	}
	return jsObj, nil
}

// jsToGo converts a JSValueRef to a Go value.
// Must be called with rt.mu held.
func (r *Runtime) jsToGo(ptr uintptr) (any, error) {
	if ptr == 0 {
		return nil, nil
	}

	typ := r.jsValueGetType(r.ctx, ptr)
	switch typ {
	case jsTypeUndefined, jsTypeNull:
		return nil, nil
	case jsTypeBoolean:
		return r.jsValueToBoolean(r.ctx, ptr), nil
	case jsTypeNumber:
		return r.jsValueToNumber(r.ctx, ptr, nil), nil
	case jsTypeString:
		return r.jsValueToGoString(ptr), nil
	default:
		// Object, Symbol, etc. — return as *Value.
		return r.newValue(ptr), nil
	}
}

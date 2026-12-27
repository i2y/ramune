//go:build !jsc

package ramune

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"

	"github.com/hajimehoshi/ekuma"
)

// goToJS converts a Go value to a JavaScript value.
// Must be called on the engine goroutine.
func (r *Runtime) goToJS(v any) (ekuma.Value, error) {
	switch val := v.(type) {
	case *Value:
		if !val.live() {
			return ekuma.Null(), nil
		}
		if val.rt != r {
			return ekuma.Undefined(), errors.New("ramune: the Value belongs to another Runtime")
		}
		return val.val, nil
	case ownedValue:
		converted, err := r.goToJS(val.Value)
		val.Close()
		return converted, err
	case *JSFunc:
		if val == nil || val.closed.Load() {
			return ekuma.Null(), nil
		}
		if val.rt != r {
			return ekuma.Undefined(), errors.New("ramune: the JSFunc belongs to another Runtime")
		}
		return val.fn, nil
	case ekuma.Value:
		return val, nil
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, float32, float64, string:
		return r.vm.ValueOf(val), nil
	case nil:
		return ekuma.Null(), nil
	case []byte:
		return r.newUint8Array(val)
	case map[string]any:
		return r.jsonParseToJS(val)
	case []any:
		return r.jsonParseToJS(val)
	case jsArray:
		elems := make([]any, len(val))
		for i, item := range val {
			jv, err := r.goToJS(item)
			if err != nil {
				return ekuma.Undefined(), fmt.Errorf("ramune: array item %d: %w", i, err)
			}
			elems[i] = jv
		}
		return r.vm.ValueOf(elems), nil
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
		return ekuma.Undefined(), fmt.Errorf("ramune: unsupported Go type %T", v)
	}
}

// newUint8Array returns a new Uint8Array holding a copy of data.
func (r *Runtime) newUint8Array(data []byte) (ekuma.Value, error) {
	u8, err := r.builtins.uint8Array.New(context.Background(), len(data))
	if err != nil {
		return ekuma.Undefined(), r.jsError("NewUint8Array", err)
	}
	ekuma.CopyBytesToJS(u8, data)
	return u8, nil
}

// jsonParseToJS converts a Go value to a JavaScript value through JSON, as
// the JavaScriptCore backend does, so both make the same values.
func (r *Runtime) jsonParseToJS(v any) (ekuma.Value, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return ekuma.Undefined(), fmt.Errorf("ramune: json.Marshal: %w", err)
	}
	result, err := r.builtins.jsonParse.Invoke(context.Background(), string(data))
	if err != nil {
		return ekuma.Undefined(), fmt.Errorf("ramune: JSON.parse: %w", r.jsError("JSON.parse", err))
	}
	return result, nil
}

// promiseToJS converts a Go *promise.Promise[T] to a JS Promise.
// It spawns a goroutine that calls Await(), then resolves/rejects the JS Promise.
func (r *Runtime) promiseToJS(rv reflect.Value) (ekuma.Value, error) {
	promise, resolver := r.vm.NewPromise()
	awaitMethod := rv.MethodByName("Await")
	// Mark this bridge as pending so RunEventLoopFor doesn't return before
	// the resolver fires. Decrement after the dispatched resolve/reject runs.
	r.nativePromiseCount.Add(1)
	go func() {
		defer r.nativePromiseCount.Add(-1)
		results := awaitMethod.Call(nil)
		// results[0] = value, results[1] = error
		r.dispatch(func() {
			ctx, leave := r.entry()
			defer leave()
			// As on JavaScriptCore, the promise is rejected with the message.
			if len(results) >= 2 && !results[1].IsNil() {
				resolver.Reject(ctx, results[1].Interface().(error).Error())
			} else if len(results) >= 1 {
				jsVal, err := r.goToJS(results[0].Interface())
				if err != nil {
					resolver.Reject(ctx, err.Error())
					return
				}
				resolver.Resolve(ctx, jsVal)
			}
		})
		r.Wake()
	}()
	return promise, nil
}

// structToJSObject converts a Go struct to a JS object with live getter/setter
// properties and callable methods. Uses per-type callback registration to avoid
// leaking GoFuncs for every instance.
func (r *Runtime) structToJSObject(origVal, rv reflect.Value) (ekuma.Value, error) {
	methodTarget := origVal
	if methodTarget.Kind() != reflect.Ptr {
		ptr := reflect.New(rv.Type())
		ptr.Elem().Set(rv)
		methodTarget = ptr
	}
	r.ensureNativeReg()
	info := r.nativeReg.ensureTypeRegistered(r, rv.Type())
	instanceID := r.nativeReg.registerInstance(methodTarget)
	jsObj, err := r.evalScriptLocked(info.generateJSObject(instanceID), "native-struct")
	if err != nil {
		r.nativeReg.releaseInstance(instanceID)
		return ekuma.Undefined(), fmt.Errorf("structToJSObject: %w", err)
	}
	return jsObj, nil
}

// jsToGo converts a JavaScript value to a Go value: nil, bool, float64,
// string, or a *Value for objects, symbols and BigInts.
func (r *Runtime) jsToGo(v ekuma.Value) (any, error) {
	switch v.Type() {
	case ekuma.TypeUndefined, ekuma.TypeNull:
		return nil, nil
	case ekuma.TypeBoolean:
		return v.Bool(), nil
	case ekuma.TypeNumber:
		return v.Float(), nil
	case ekuma.TypeString:
		return v.String(), nil
	default:
		return r.wrapValue(v), nil
	}
}

// jsToGoCallback converts a JavaScript value to the Go value a GoFunc gets:
// a function becomes a *JSFunc, an ArrayBuffer, typed array or DataView a
// []byte copy of its bytes, and another object a map[string]any or an []any
// through JSON.stringify.
func (r *Runtime) jsToGoCallback(v ekuma.Value) any {
	switch v.Type() {
	case ekuma.TypeUndefined, ekuma.TypeNull:
		return nil
	case ekuma.TypeBoolean:
		return v.Bool()
	case ekuma.TypeNumber:
		return v.Float()
	case ekuma.TypeString:
		return v.String()
	case ekuma.TypeFunction:
		return r.newJSFunc(v)
	default:
		// ArrayBuffers, typed arrays and DataViews: a copy of their bytes.
		if b, err := r.bytesOf(v); err == nil {
			return b
		}
		return r.jsObjectToGo(v)
	}
}

// jsObjectToGo converts a JS value to map[string]any or []any via
// JSON.stringify, falling back to its string form.
func (r *Runtime) jsObjectToGo(v ekuma.Value) any {
	ctx, leave := r.entry()
	defer leave()
	s, err := r.builtins.jsonStringify.Invoke(ctx, v)
	if err != nil || s.Type() != ekuma.TypeString {
		return r.toGoString(v)
	}
	var result any
	if err := json.Unmarshal([]byte(s.String()), &result); err != nil {
		return r.toGoString(v)
	}
	return result
}

// toGoString returns the string form of v, as String(v) does.
// It returns "<error>" when the conversion throws.
func (r *Runtime) toGoString(v ekuma.Value) string {
	if v.Type() == ekuma.TypeString {
		return v.String()
	}
	ctx, leave := r.entry()
	defer leave()
	s, err := r.builtins.stringFn.Invoke(ctx, v)
	if err != nil || s.Type() != ekuma.TypeString {
		return "<error>"
	}
	return s.String()
}

// toNumber returns v converted to a number, as Number(v) does.
// It returns NaN when the conversion throws.
func (r *Runtime) toNumber(v ekuma.Value) float64 {
	if v.Type() == ekuma.TypeNumber {
		return v.Float()
	}
	ctx, leave := r.entry()
	defer leave()
	n, err := r.builtins.numberFn.Invoke(ctx, v)
	if err != nil || n.Type() != ekuma.TypeNumber {
		return math.NaN()
	}
	return n.Float()
}

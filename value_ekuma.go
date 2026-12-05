//go:build ekuma

package ramune

import (
	"context"
	"fmt"
	"math"
	"sync/atomic"

	"github.com/hajimehoshi/ekuma"
)

// Value wraps an Ekuma value. Ekuma values are garbage collected; Close
// only marks the Value as released, after which it behaves as a nil Value.
type Value struct {
	noCopy noCopy
	val    ekuma.Value
	rt     *Runtime
	closed atomic.Bool
}

// wrapValue wraps a value of r's VM.
func (r *Runtime) wrapValue(v ekuma.Value) *Value {
	return &Value{val: v, rt: r}
}

// live reports whether v holds a value: it is not nil and not closed.
func (v *Value) live() bool {
	return v != nil && v.rt != nil && !v.closed.Load()
}

// Close releases the value. Safe to call multiple times or on nil.
func (v *Value) Close() error {
	if v != nil {
		v.closed.Store(true)
	}
	return nil
}

// Ptr returns 0: Ekuma values have no raw pointer.
func (v *Value) Ptr() uintptr { return 0 }

// String returns the JavaScript string representation.
func (v *Value) String() string {
	if !v.live() {
		return "<nil>"
	}
	var s string
	v.rt.dispatch(func() {
		s = v.rt.toGoString(v.val)
	})
	return s
}

// Float64 returns the value as a float64.
func (v *Value) Float64() (float64, error) {
	if !v.live() {
		return 0, ErrNilValue
	}
	n := math.NaN()
	v.rt.dispatch(func() {
		n = v.rt.toNumber(v.val)
	})
	return n, nil
}

// Int64 returns the value as an int64 (truncated from float64, since JS has no integer type).
func (v *Value) Int64() (int64, error) {
	f, err := v.Float64()
	if err != nil {
		return 0, err
	}
	return int64(f), nil
}

// Bool returns the value as a bool.
func (v *Value) Bool() (bool, error) {
	if !v.live() {
		return false, ErrNilValue
	}
	var b bool
	v.rt.dispatch(func() {
		b = v.val.Truthy()
	})
	return b, nil
}

// Bytes returns the contents of a TypedArray, DataView or ArrayBuffer as a Go byte slice.
func (v *Value) Bytes() ([]byte, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	var result []byte
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		result, err = v.rt.bytesOf(v.val)
	})
	return result, err
}

// GoString returns the JavaScript string value as a Go string.
func (v *Value) GoString() (string, error) {
	if !v.live() {
		return "", ErrNilValue
	}
	var s string
	v.rt.dispatch(func() {
		s = v.rt.toGoString(v.val)
	})
	return s, nil
}

// IsNull reports whether this value is JavaScript null.
func (v *Value) IsNull() bool {
	if !v.live() {
		return false
	}
	var result bool
	v.rt.dispatch(func() {
		result = v.val.IsNull()
	})
	return result
}

// IsUndefined reports whether this value is JavaScript undefined.
func (v *Value) IsUndefined() bool {
	if !v.live() {
		return false
	}
	var result bool
	v.rt.dispatch(func() {
		result = v.val.IsUndefined()
	})
	return result
}

// IsArray reports whether this value is a JavaScript array.
func (v *Value) IsArray() bool {
	if !v.live() {
		return false
	}
	var result bool
	v.rt.dispatch(func() {
		ctx, leave := v.rt.entry()
		defer leave()
		res, err := v.rt.builtins.isArray.Invoke(ctx, v.val)
		result = err == nil && res.Truthy()
	})
	return result
}

// IsFunction reports whether this value is a JavaScript function.
func (v *Value) IsFunction() bool {
	if !v.live() {
		return false
	}
	var result bool
	v.rt.dispatch(func() {
		result = v.val.Type() == ekuma.TypeFunction
	})
	return result
}

// Keys returns the enumerable property names of the JS object, those that
// for-in lists.
func (v *Value) Keys() ([]string, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	var result []string
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		result, err = v.rt.keysOf(v.val)
	})
	return result, err
}

// Len returns the "length" property as an integer.
// Works for arrays, strings, and any object with a length property.
func (v *Value) Len() (int, error) {
	if !v.live() {
		return 0, ErrNilValue
	}
	var n int
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		err = nil
		prop, e := v.rt.getProp(v.val, "length")
		if e != nil {
			err = v.rt.propError("Len", e)
			return
		}
		if prop.IsUndefined() {
			return
		}
		n = int(v.rt.toNumber(prop))
	})
	return n, err
}

// Has reports whether the JS object has the named property.
func (v *Value) Has(name string) bool {
	if !v.live() {
		return false
	}
	var result bool
	v.rt.dispatch(func() {
		prop, err := v.rt.getProp(v.val, name)
		result = err == nil && !prop.IsUndefined()
	})
	return result
}

// Delete removes a property from the JS object.
func (v *Value) Delete(name string) error {
	if !v.live() {
		return ErrNilValue
	}
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		err = nil
		switch v.val.Type() {
		case ekuma.TypeUndefined, ekuma.TypeNull:
			err = &JSError{Context: "Delete", Message: "value is not an object"}
		case ekuma.TypeObject, ekuma.TypeFunction:
			ctx, leave := v.rt.entry()
			defer leave()
			if e := v.val.Delete(ctx, name); e != nil {
				err = v.rt.jsError("Delete", e)
			}
		}
		// A primitive has no properties of its own to delete.
	})
	return err
}

// Index returns the value at the given array index.
func (v *Value) Index(i int) *Value {
	if !v.live() {
		return nil
	}
	var result *Value
	v.rt.dispatch(func() {
		obj, err := v.rt.toObject(v.val)
		if err != nil {
			return
		}
		ctx, leave := v.rt.entry()
		defer leave()
		prop, err := obj.Index(ctx, i)
		if err != nil || prop.IsUndefined() {
			return
		}
		result = v.rt.wrapValue(prop)
	})
	return result
}

// ToMap converts a JS object to a Go map via JSON serialization.
// Returns an error if the value is not a JSON-serializable object.
func (v *Value) ToMap() (map[string]any, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	var m map[string]any
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		err = nil
		switch r := v.rt.jsObjectToGo(v.val).(type) {
		case map[string]any:
			m = r
		default:
			err = &JSError{Context: "ToMap", Message: "value is not a JSON-serializable object"}
		}
	})
	return m, err
}

// ToSlice converts a JS array to a Go slice via JSON serialization.
func (v *Value) ToSlice() ([]any, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	var s []any
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		err = nil
		switch r := v.rt.jsObjectToGo(v.val).(type) {
		case []any:
			s = r
		default:
			err = &JSError{Context: "ToSlice", Message: "value is not a JSON-serializable array"}
		}
	})
	return s, err
}

// Attr returns a property by name from the JS object.
// Returns nil if this is not an object or the property doesn't exist.
func (v *Value) Attr(name string) *Value {
	if !v.live() {
		return nil
	}
	var result *Value
	v.rt.dispatch(func() {
		prop, err := v.rt.getProp(v.val, name)
		if err != nil || prop.IsUndefined() {
			return
		}
		result = v.rt.wrapValue(prop)
	})
	return result
}

// SetAttr sets a property on the JS object.
func (v *Value) SetAttr(name string, val any) error {
	if !v.live() {
		return ErrNilValue
	}
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		err = nil
		switch v.val.Type() {
		case ekuma.TypeUndefined, ekuma.TypeNull:
			err = &JSError{Context: "SetAttr", Message: "value is not an object"}
			return
		case ekuma.TypeObject, ekuma.TypeFunction:
		default:
			// The property would be set on a wrapper object made for the
			// assignment, which nothing can see.
			return
		}
		jsVal, e := v.rt.goToJS(val)
		if e != nil {
			err = fmt.Errorf("ramune: SetAttr(%q): %w", name, e)
			return
		}
		ctx, leave := v.rt.entry()
		defer leave()
		if e := v.val.Set(ctx, name, jsVal); e != nil {
			err = v.rt.jsError("SetAttr", e)
		}
	})
	return err
}

// AttrErr returns a property by name or an error.
func (v *Value) AttrErr(name string) (*Value, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	result := v.Attr(name)
	if result == nil {
		return nil, &JSError{
			Context: fmt.Sprintf("Attr(%q)", name),
			Message: "property not found or value is not an object",
		}
	}
	return result, nil
}

// Call calls this value as a function with the given arguments.
func (v *Value) Call(args ...any) (*Value, error) {
	if !v.live() {
		return nil, ErrNilValue
	}
	var val *Value
	err := ErrAlreadyClosed
	v.rt.dispatch(func() {
		if v.val.Type() != ekuma.TypeFunction {
			err = &JSError{Context: "Call", Message: "value is not callable"}
			return
		}
		jsArgs := make([]any, len(args))
		for i, arg := range args {
			jsVal, e := v.rt.goToJS(arg)
			if e != nil {
				err = fmt.Errorf("ramune: Call arg %d: %w", i, e)
				return
			}
			jsArgs[i] = jsVal
		}
		result, e := v.rt.call(v.val, jsArgs...)
		if e != nil {
			err = v.rt.jsError("Call", e)
			return
		}
		val, err = v.rt.wrapValue(result), nil
	})
	return val, err
}

// errNotObject reports a property operation on undefined or null.
var errNotObject = fmt.Errorf("value is not an object")

// toObject returns x as an object whose properties can be read, as
// JavaScript's ToObject does: a string is used as it is, and a number,
// boolean, symbol or BigInt is wrapped in an object.
// Must be called on the engine goroutine.
func (r *Runtime) toObject(x ekuma.Value) (ekuma.Value, error) {
	switch x.Type() {
	case ekuma.TypeUndefined, ekuma.TypeNull:
		return ekuma.Undefined, errNotObject
	case ekuma.TypeObject, ekuma.TypeFunction, ekuma.TypeString:
		return x, nil
	}
	return r.builtins.objectFn.Invoke(context.Background(), x)
}

// getProp returns the property name of x, as x[name] does.
// Must be called on the engine goroutine.
func (r *Runtime) getProp(x ekuma.Value, name string) (ekuma.Value, error) {
	obj, err := r.toObject(x)
	if err != nil {
		return ekuma.Undefined, err
	}
	ctx, leave := r.entry()
	defer leave()
	return obj.Get(ctx, name)
}

// propError converts an error of getProp.
func (r *Runtime) propError(where string, err error) error {
	if err == errNotObject {
		return &JSError{Context: where, Message: err.Error()}
	}
	return r.jsError(where, err)
}

// keysOf returns the property names that for-in lists for x.
// Must be called on the engine goroutine.
func (r *Runtime) keysOf(x ekuma.Value) ([]string, error) {
	if t := x.Type(); t == ekuma.TypeUndefined || t == ekuma.TypeNull {
		return nil, &JSError{Context: "Keys", Message: "value is not an object"}
	}
	ctx, leave := r.entry()
	defer leave()
	names, err := r.builtins.keys.Invoke(ctx, x)
	if err != nil {
		return nil, r.jsError("Keys", err)
	}
	n, err := names.Get(ctx, "length")
	if err != nil {
		return nil, r.jsError("Keys", err)
	}
	result := make([]string, n.Int())
	for i := range result {
		name, err := names.Index(ctx, i)
		if err != nil {
			return nil, r.jsError("Keys", err)
		}
		result[i] = name.String()
	}
	return result, nil
}

// bytesOf returns a copy of the bytes of a TypedArray, a DataView or an
// ArrayBuffer. Must be called on the engine goroutine.
func (r *Runtime) bytesOf(x ekuma.Value) ([]byte, error) {
	if t := x.Type(); t == ekuma.TypeUndefined || t == ekuma.TypeNull {
		return nil, &JSError{Context: "Bytes", Message: "value is not an object"}
	}
	ctx := context.Background()
	pair, err := r.builtins.bytes.Invoke(ctx, x)
	if err != nil || pair.IsUndefined() {
		return nil, &JSError{Context: "Bytes", Message: "value is not a TypedArray or ArrayBuffer"}
	}
	view, err := pair.Index(ctx, 0)
	if err != nil {
		return nil, r.jsError("Bytes", err)
	}
	n, err := pair.Index(ctx, 1)
	if err != nil {
		return nil, r.jsError("Bytes", err)
	}
	b := make([]byte, n.Int())
	ekuma.CopyBytesToGo(b, view)
	return b, nil
}

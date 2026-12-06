//go:build !ekuma

package ramune

import (
	"fmt"
	"strconv"
	"unsafe"
)

// Bytes cross between Go and JavaScriptCore through copies made on the
// JavaScript side. The C API hands out a buffer's bytes only by pinning the
// buffer, and a pinned buffer can no longer be detached: transfer() copies it
// and leaves it attached, so structuredClone, postMessage and the streams
// that transfer buffers would see it differ from the standards. Neither the
// buffers scripts pass to Go nor the ones Go creates for them get pinned.
// Bytes up to byteScratchSize go through a scratch buffer that only this file
// references, pinned once; larger ones through a fresh copy, pinned instead.
// Either way one call into JavaScript moves them, and the copy reads a
// WebAssembly memory, whose bytes the C API does not hand out, like any other
// buffer.

// byteScratchSize is the size of the scratch buffer.
const byteScratchSize = 64 << 10

// byteCrossingJSSource evaluates to the object byteCrossing keeps: the
// scratch Uint8Array and the functions that fill and read it. Given an
// ArrayBuffer, a SharedArrayBuffer or a view on one, toScratch returns the
// count of the bytes the value covers (see bufferSourceViewJS), with the bytes
// in the scratch when they fit and in the copy takeLarge returns when they do
// not; given anything else, -1. fromScratch(n) returns a new Uint8Array
// holding a copy of the first n scratch bytes, and copyOf(value) a new
// Uint8Array with a copy of the bytes value covers. The functions use only
// what they captured when the script ran, before any polyfill, and so run no
// script code; nothing else runs between Go's access to the scratch and the
// call that fills or reads it.
var byteCrossingJSSource = `(function(view, size) {
	'use strict';
	var U8 = Uint8Array;
	var call = Function.prototype.call.bind(Function.prototype.call);
	var typedArray = Object.getPrototypeOf(Uint8Array.prototype);
	var set = typedArray.set;
	var lengthOf = Object.getOwnPropertyDescriptor(typedArray, 'length').get;
	var scratch = new U8(size);
	var scratchBuffer = call(Object.getOwnPropertyDescriptor(typedArray, 'buffer').get, scratch);
	var large;
	function copy(bytes, n) {
		var out = new U8(n);
		call(set, out, bytes);
		return out;
	}
	return {
		scratch: scratch,
		toScratch: function(value) {
			var bytes = view(value);
			if (bytes === undefined) return -1;
			var n = call(lengthOf, bytes);
			if (n <= size) call(set, scratch, bytes);
			else large = copy(bytes, n);
			return n;
		},
		takeLarge: function() {
			var out = large;
			large = undefined;
			return out;
		},
		fromScratch: function(n) {
			return copy(new U8(scratchBuffer, 0, n), n);
		},
		copyOf: function(value) {
			var bytes = view(value);
			return bytes === undefined ? undefined : copy(bytes, call(lengthOf, bytes));
		}
	};
})(` + bufferSourceViewJS + `, ` + strconv.Itoa(byteScratchSize) + `)`

// byteCrossing holds the object byteCrossingJSSource evaluates to, as
// protected JSObjectRefs. All zero when the C API has no typed arrays.
type byteCrossing struct {
	scratch, toScratch, takeLarge, fromScratch, copyOf uintptr
}

// release unprotects the references. Must be called on the engine goroutine.
func (c *byteCrossing) release(r *Runtime) {
	for _, p := range []*uintptr{&c.scratch, &c.toScratch, &c.takeLarge, &c.fromScratch, &c.copyOf} {
		if *p != 0 {
			r.jsValueUnprotect(r.ctx, *p)
			*p = 0
		}
	}
}

// initByteCopy evaluates byteCrossingJSSource into r.bytesJS and pins the
// scratch. It runs before any polyfill, which could replace the built-ins the
// functions keep. Must be called on the engine goroutine.
func (r *Runtime) initByteCopy() error {
	if r.jsObjectMakeTypedArray == nil || r.jsObjectGetTypedArrayBuffer == nil {
		return nil
	}
	v, err := r.evalScriptLocked(byteCrossingJSSource, "byte crossing")
	if err != nil {
		return err
	}
	r.jsValueProtect(r.ctx, v)
	defer r.jsValueUnprotect(r.ctx, v)
	obj := r.jsValueToObject(r.ctx, v, nil)
	if obj == 0 {
		return fmt.Errorf("ramune: the byte crossing script returned no object")
	}
	var c byteCrossing
	for _, f := range []struct {
		name string
		dst  *uintptr
	}{
		{"scratch", &c.scratch}, {"toScratch", &c.toScratch}, {"takeLarge", &c.takeLarge},
		{"fromScratch", &c.fromScratch}, {"copyOf", &c.copyOf},
	} {
		name := r.jsStringCreate(f.name)
		p := r.jsObjectGetProperty(r.ctx, obj, name, nil)
		r.jsStringRelease(name)
		o := r.jsValueToObject(r.ctx, p, nil)
		if o == 0 {
			c.release(r)
			return fmt.Errorf("ramune: the byte crossing has no %s", f.name)
		}
		r.jsValueProtect(r.ctx, o)
		*f.dst = o
	}
	if r.scratchBytes(&c) == nil {
		c.release(r)
		return fmt.Errorf("ramune: failed to get the bytes of the scratch buffer")
	}
	r.bytesJS = c
	return nil
}

// scratchBytes returns the scratch buffer's bytes. The C API keeps the
// pointer valid only until the next call into it, so it is fetched for each
// use. Must be called on the engine goroutine.
func (r *Runtime) scratchBytes(c *byteCrossing) []byte {
	ptr := r.jsObjectGetTypedArrayBytesPtr(r.ctx, c.scratch, nil)
	if ptr == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(ptr)), byteScratchSize)
}

// bufferSourceBytes returns a copy of the bytes obj holds when it is an
// ArrayBuffer, a SharedArrayBuffer or a view on one (a typed array or a
// DataView); a view's bytes start at its byteOffset. ok is false for any
// other object. Must be called on the engine goroutine.
func (r *Runtime) bufferSourceBytes(obj uintptr) (b []byte, ok bool) {
	c := &r.bytesJS
	if obj == 0 || c.toScratch == 0 {
		return nil, false
	}
	if r.jsValueGetTypedArrayType(r.ctx, obj, nil) == jsTypedArrayTypeNone &&
		r.jsObjectGetTypedArrayBuffer(r.ctx, obj, nil) == 0 {
		// Neither a buffer nor a view. DataView and Float16Array are views
		// the C API has no type constant for, but they have a buffer.
		return nil, false
	}
	var exc uintptr
	res := r.jsObjectCallAsFunction(r.ctx, c.toScratch, 0, 1, []uintptr{obj}, &exc)
	if exc != 0 || res == 0 {
		return nil, false
	}
	// toScratch returns a number, so the conversion runs no script code.
	n := r.jsValueToNumber(r.ctx, res, nil)
	switch {
	case n < 0:
		return nil, false
	case n == 0:
		return []byte{}, true
	case n <= byteScratchSize:
		scratch := r.scratchBytes(c)
		if scratch == nil {
			return nil, false
		}
		return append([]byte(nil), scratch[:int(n)]...), true
	}
	large := r.jsObjectCallAsFunction(r.ctx, c.takeLarge, 0, 0, nil, &exc)
	if exc != 0 || large == 0 || !r.jsValueIsObject(r.ctx, large) {
		return nil, false
	}
	r.jsValueProtect(r.ctx, large)
	defer r.jsValueUnprotect(r.ctx, large)
	largeObj := r.jsValueToObject(r.ctx, large, nil)
	length := r.jsObjectGetTypedArrayByteLength(r.ctx, largeObj, nil)
	data := r.jsObjectGetTypedArrayBytesPtr(r.ctx, largeObj, nil)
	if data == 0 {
		return nil, false
	}
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(data)), length)...), true
}

// makeUint8Array returns a new Uint8Array holding a copy of data. Like the
// values JSObjectMakeTypedArray returns, it is not protected. Must be called
// on the engine goroutine.
func (r *Runtime) makeUint8Array(data []byte) (uintptr, error) {
	c := &r.bytesJS
	if c.fromScratch == 0 {
		return 0, fmt.Errorf("ramune: TypedArray API not available")
	}
	switch {
	case len(data) == 0:
		// No bytes to write, so nothing gets pinned.
		return r.makeTypedArray(0)
	case len(data) > byteScratchSize:
		return r.makeLargeUint8Array(data)
	}
	scratch := r.scratchBytes(c)
	if scratch == nil {
		return 0, fmt.Errorf("ramune: failed to get the bytes of the scratch buffer")
	}
	copy(scratch, data)
	var exc uintptr
	n := r.jsValueMakeNumber(r.ctx, float64(len(data)))
	out := r.jsObjectCallAsFunction(r.ctx, c.fromScratch, 0, 1, []uintptr{n}, &exc)
	if exc != 0 || out == 0 {
		return 0, fmt.Errorf("ramune: failed to copy bytes into a Uint8Array")
	}
	return out, nil
}

// makeTypedArray returns a new, unprotected Uint8Array of n zero bytes.
// Must be called on the engine goroutine.
func (r *Runtime) makeTypedArray(n int) (uintptr, error) {
	var exc uintptr
	out := r.jsObjectMakeTypedArray(r.ctx, jsTypedArrayTypeUint8Array, uint64(n), &exc)
	if exc != 0 {
		return 0, fmt.Errorf("ramune: JSObjectMakeTypedArray: %s", r.jsValueToGoString(exc))
	}
	if out == 0 {
		return 0, fmt.Errorf("ramune: JSObjectMakeTypedArray returned NULL")
	}
	return out, nil
}

// makeLargeUint8Array is makeUint8Array for data larger than the scratch:
// the bytes go into a temporary typed array, pinned, and copyOf copies them
// into the result. Must be called on the engine goroutine.
func (r *Runtime) makeLargeUint8Array(data []byte) (uintptr, error) {
	tmp, err := r.makeTypedArray(len(data))
	if err != nil {
		return 0, err
	}
	var exc uintptr
	r.jsValueProtect(r.ctx, tmp)
	defer r.jsValueUnprotect(r.ctx, tmp)
	ptr := r.jsObjectGetTypedArrayBytesPtr(r.ctx, tmp, nil)
	if ptr == 0 {
		return 0, fmt.Errorf("ramune: failed to get TypedArray bytes pointer")
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data)), data)
	out := r.jsObjectCallAsFunction(r.ctx, r.bytesJS.copyOf, 0, 1, []uintptr{tmp}, &exc)
	if exc != 0 || out == 0 || !r.jsValueIsObject(r.ctx, out) {
		return 0, fmt.Errorf("ramune: failed to copy a Uint8Array")
	}
	return out, nil
}

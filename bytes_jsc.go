//go:build !ekuma

package ramune

import (
	"fmt"
	"unsafe"
)

// Bytes cross between Go and JavaScriptCore through a fresh copy on the
// JavaScript side. The C API hands out a buffer's bytes only by pinning the
// buffer, and a pinned buffer can no longer be detached: transfer() copies it
// and leaves it attached, so structuredClone, postMessage and the streams
// that transfer buffers would see it differ from the standards. Neither the
// buffers scripts pass to Go nor the ones Go creates for them get pinned;
// only the copies do, which nothing else references. The C API also hands out
// no bytes of a WebAssembly memory, which the copy reads like any other
// buffer.

// byteCopyJSSource evaluates to the function that copyBytesFn holds: given an
// ArrayBuffer, a SharedArrayBuffer or a view on one, it returns a new
// Uint8Array with its own copy of the bytes the value covers (see
// bufferSourceViewJS); given anything else, undefined.
const byteCopyJSSource = `(function(view) {
	'use strict';
	var U8 = Uint8Array;
	return function copyBytes(value) {
		var bytes = view(value);
		return bytes === undefined ? undefined : new U8(bytes);
	};
})(` + bufferSourceViewJS + `)`

// initByteCopy evaluates byteCopyJSSource into copyBytesFn. It runs before
// any polyfill, which could replace the built-ins the function keeps. Must be
// called on the engine goroutine.
func (r *Runtime) initByteCopy() error {
	if r.jsObjectMakeTypedArray == nil || r.jsObjectGetTypedArrayBuffer == nil {
		return nil
	}
	fn, err := r.evalScriptLocked(byteCopyJSSource, "byte copy")
	if err != nil {
		return err
	}
	r.jsValueProtect(r.ctx, fn)
	r.copyBytesFn = fn
	return nil
}

// copyBytes calls copyBytesFn on value and returns the copy, protected, or 0
// when value holds no bytes. The caller unprotects the copy. Must be called
// on the engine goroutine.
func (r *Runtime) copyBytes(value uintptr) uintptr {
	var exc uintptr
	fn := r.jsValueToObject(r.ctx, r.copyBytesFn, nil)
	out := r.jsObjectCallAsFunction(r.ctx, fn, 0, 1, []uintptr{value}, &exc)
	if exc != 0 || out == 0 || !r.jsValueIsObject(r.ctx, out) {
		return 0
	}
	r.jsValueProtect(r.ctx, out)
	return out
}

// bufferSourceBytes returns a copy of the bytes obj holds when it is an
// ArrayBuffer, a SharedArrayBuffer or a view on one (a typed array or a
// DataView); a view's bytes start at its byteOffset. ok is false for any
// other object. Must be called on the engine goroutine.
func (r *Runtime) bufferSourceBytes(obj uintptr) (b []byte, ok bool) {
	if obj == 0 || r.copyBytesFn == 0 {
		return nil, false
	}
	if r.jsValueGetTypedArrayType(r.ctx, obj, nil) == jsTypedArrayTypeNone &&
		r.jsObjectGetTypedArrayBuffer(r.ctx, obj, nil) == 0 {
		// Neither a buffer nor a view. DataView and Float16Array are views
		// the C API has no type constant for, but they have a buffer.
		return nil, false
	}
	cp := r.copyBytes(obj)
	if cp == 0 {
		return nil, false
	}
	defer r.jsValueUnprotect(r.ctx, cp)
	cpObj := r.jsValueToObject(r.ctx, cp, nil)
	length := r.jsObjectGetTypedArrayByteLength(r.ctx, cpObj, nil)
	if length == 0 {
		return []byte{}, true
	}
	data := r.jsObjectGetTypedArrayBytesPtr(r.ctx, cpObj, nil)
	if data == 0 {
		return nil, false
	}
	return append([]byte(nil), unsafe.Slice((*byte)(unsafe.Pointer(data)), length)...), true
}

// makeUint8Array returns a new Uint8Array holding a copy of data. Like the
// values JSObjectMakeTypedArray returns, it is not protected. Must be called
// on the engine goroutine.
func (r *Runtime) makeUint8Array(data []byte) (uintptr, error) {
	if r.jsObjectMakeTypedArray == nil || r.copyBytesFn == 0 {
		return 0, fmt.Errorf("ramune: TypedArray API not available")
	}
	var exc uintptr
	tmp := r.jsObjectMakeTypedArray(r.ctx, jsTypedArrayTypeUint8Array, uint64(len(data)), &exc)
	if exc != 0 {
		return 0, fmt.Errorf("ramune: JSObjectMakeTypedArray: %s", r.jsValueToGoString(exc))
	}
	if tmp == 0 {
		return 0, fmt.Errorf("ramune: JSObjectMakeTypedArray returned NULL")
	}
	if len(data) == 0 {
		// Nothing to write, so nothing gets pinned.
		return tmp, nil
	}
	r.jsValueProtect(r.ctx, tmp)
	defer r.jsValueUnprotect(r.ctx, tmp)
	ptr := r.jsObjectGetTypedArrayBytesPtr(r.ctx, tmp, nil)
	if ptr == 0 {
		return 0, fmt.Errorf("ramune: failed to get TypedArray bytes pointer")
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), len(data)), data)
	out := r.copyBytes(tmp)
	if out == 0 {
		return 0, fmt.Errorf("ramune: failed to copy a Uint8Array")
	}
	r.jsValueUnprotect(r.ctx, out)
	return out, nil
}

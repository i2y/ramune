package ramune

import "sync"

// bufferSourceViewJS evaluates to a function that tells which values scripts
// pass to Go are bytes. Given an ArrayBuffer, a SharedArrayBuffer or a view on
// one (a typed array or a DataView), it returns a new Uint8Array over the
// bytes the value covers; given anything else, undefined. A detached buffer,
// and a view whose buffer was detached or no longer covers it, give an empty
// Uint8Array. It checks the internal slots through the built-in accessors,
// which it keeps when it is evaluated, before any polyfill: neither objects
// that only look like buffers nor scripts that later replace the built-ins
// change what Go receives. It tells the kinds apart without throwing, except
// for a SharedArrayBuffer and for values that are none of them.
const bufferSourceViewJS = `(function() {
	'use strict';
	var U8 = Uint8Array;
	var call = Function.prototype.call.bind(Function.prototype.call);
	var isView = ArrayBuffer.isView;
	function getter(prototype, name) {
		return Object.getOwnPropertyDescriptor(prototype, name).get;
	}
	var typedArray = Object.getPrototypeOf(Uint8Array.prototype);
	var typedArrayName = getter(typedArray, Symbol.toStringTag);
	var typedArrayBuffer = getter(typedArray, 'buffer');
	var typedArrayByteOffset = getter(typedArray, 'byteOffset');
	var typedArrayByteLength = getter(typedArray, 'byteLength');
	var dataViewBuffer = getter(DataView.prototype, 'buffer');
	var dataViewByteOffset = getter(DataView.prototype, 'byteOffset');
	var dataViewByteLength = getter(DataView.prototype, 'byteLength');
	var buffers = [getter(ArrayBuffer.prototype, 'byteLength')];
	// Only an engine's own SharedArrayBuffer has the accessor; the one
	// NodeCompat installs on JavaScriptCore (sharedbuf_jsc.go) is an
	// ArrayBuffer to the built-in accessors.
	var shared = typeof SharedArrayBuffer === 'function' &&
		Object.getOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength');
	if (shared && shared.get) buffers.push(shared.get);
	return function bufferSourceView(value) {
		var offset, length;
		// The toStringTag accessor returns undefined for anything but a typed
		// array, and a typed array's accessors return 0 once its buffer was
		// detached or no longer covers it.
		if (call(typedArrayName, value) !== undefined) {
			length = call(typedArrayByteLength, value);
			return length === 0 ? new U8(0) : new U8(call(typedArrayBuffer, value), call(typedArrayByteOffset, value), length);
		}
		if (isView(value)) {
			// A DataView, whose accessors throw instead.
			try {
				offset = call(dataViewByteOffset, value);
				length = call(dataViewByteLength, value);
			} catch (outOfBounds) {
				return new U8(0);
			}
			return length === 0 ? new U8(0) : new U8(call(dataViewBuffer, value), offset, length);
		}
		for (var i = 0; i < buffers.length; i++) {
			try {
				length = call(buffers[i], value);
			} catch (notThisBuffer) {
				continue;
			}
			return length === 0 ? new U8(0) : new U8(value, 0, length);
		}
		return undefined;
	};
})()`

// bytePayloadStore carries binary event payloads outside JSON. The JSON
// event carries only the numeric id; the receiving JavaScript takes the
// payload once, which deletes it. Payload slices belong to the store until
// then and must not be mutated by their producer.
type bytePayloadStore struct {
	mu   sync.Mutex
	next int
	data map[int][]byte
}

func newBytePayloadStore() *bytePayloadStore {
	return &bytePayloadStore{next: 1, data: make(map[int][]byte)}
}

func (s *bytePayloadStore) add(b []byte) int {
	s.mu.Lock()
	id := s.next
	s.next++
	s.data[id] = b
	s.mu.Unlock()
	return id
}

func (s *bytePayloadStore) take(id int) []byte {
	s.mu.Lock()
	b := s.data[id]
	delete(s.data, id)
	s.mu.Unlock()
	return b
}

func (s *bytePayloadStore) clear() {
	s.mu.Lock()
	s.data = make(map[int][]byte)
	s.mu.Unlock()
}

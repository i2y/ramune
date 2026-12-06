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
// change what Go receives.
const bufferSourceViewJS = `(function() {
	'use strict';
	var U8 = Uint8Array;
	var call = Function.prototype.call.bind(Function.prototype.call);
	function getter(prototype, name) {
		return Object.getOwnPropertyDescriptor(prototype, name).get;
	}
	var typedArray = Object.getPrototypeOf(Uint8Array.prototype);
	var views = [
		[getter(typedArray, 'buffer'), getter(typedArray, 'byteOffset'), getter(typedArray, 'byteLength')],
		[getter(DataView.prototype, 'buffer'), getter(DataView.prototype, 'byteOffset'), getter(DataView.prototype, 'byteLength')]
	];
	var buffers = [getter(ArrayBuffer.prototype, 'byteLength')];
	// Only a native SharedArrayBuffer has the accessor; the one NodeCompat
	// emulates on JavaScriptCore has none.
	var shared = typeof SharedArrayBuffer === 'function' &&
		Object.getOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength');
	if (shared && shared.get) buffers.push(shared.get);
	return function bufferSourceView(value) {
		for (var i = 0; i < views.length; i++) {
			var buffer, offset, length;
			try {
				buffer = call(views[i][0], value);
			} catch (notThisView) {
				continue;
			}
			try {
				offset = call(views[i][1], value);
				length = call(views[i][2], value);
			} catch (outOfBounds) {
				// A DataView whose buffer was detached or shrank.
				return new U8(0);
			}
			return length === 0 ? new U8(0) : new U8(buffer, offset, length);
		}
		for (var j = 0; j < buffers.length; j++) {
			var byteLength;
			try {
				byteLength = call(buffers[j], value);
			} catch (notThisBuffer) {
				continue;
			}
			return byteLength === 0 ? new U8(0) : new U8(value, 0, byteLength);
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

//go:build !ekuma

package ramune

import (
	"io"
	"runtime"
	"testing"
	"time"
)

func newSharedBufferTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	r, err := New(NodeCompat(), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	return r
}

// collectFully runs two full collections on the engine thread.
func collectFully(r *Runtime) {
	r.dispatch(func() {
		r.collectGarbageLocked()
		r.collectGarbageLocked()
	})
}

// liveSharedBlocks counts the blocks with an id in (from, to] that
// JavaScriptCore still has ArrayBuffers over.
func liveSharedBlocks(from, to uint64) int {
	sharedBlocks.mu.Lock()
	defer sharedBlocks.mu.Unlock()
	n := 0
	for id := range sharedBlocks.byID {
		if id > from && id <= to {
			n++
		}
	}
	return n
}

func lastSharedBlockID() uint64 {
	sharedBlocks.mu.Lock()
	defer sharedBlocks.mu.Unlock()
	return sharedBlocks.next
}

// A view keeps its SharedArrayBuffer: the buffer a typed array or DataView
// gives after the script dropped the SharedArrayBuffer and collections ran
// is the same object, which JavaScriptCore would otherwise make again as an
// ArrayBuffer.
func TestSharedArrayBufferViewKeepsBuffer(t *testing.T) {
	r := newSharedBufferTestRuntime(t)
	defer r.Close()
	if err := r.Exec(`
		globalThis.views = [];
		for (let i = 0; i < 64; i++) {
			const sab = new SharedArrayBuffer(8);
			views.push(i % 2 ? new Int32Array(sab) : new DataView(sab));
			views[i].buffer.tag = i;
		}
		// Garbage, so that the collections have work.
		for (let i = 0; i < 1000; i++) new SharedArrayBuffer(16);
	`); err != nil {
		t.Fatal(err)
	}
	collectFully(r)
	v, err := r.Eval(`views.every((view, i) => view.buffer instanceof SharedArrayBuffer &&
		require('util').types.isSharedArrayBuffer(view.buffer) && view.buffer.tag === i &&
		view.buffer.byteLength === 8)`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if ok, err := v.Bool(); err != nil || !ok {
		t.Fatalf("a view's buffer is no longer its SharedArrayBuffer after a collection (%v)", err)
	}
}

// JavaScriptCore's collections free the memory of the SharedArrayBuffers
// that nothing refers to: the blocks leave the registry, and Go unmaps the
// mapped ones.
func TestSharedArrayBufferMemoryReleased(t *testing.T) {
	r := newSharedBufferTestRuntime(t)
	defer r.Close()
	mappedBefore := sharedMappedBytes.Load()
	first := lastSharedBlockID()
	if err := r.Exec(`
		globalThis.keep = [];
		for (let i = 0; i < 200; i++) keep.push(new SharedArrayBuffer(16));
		for (let i = 0; i < 8; i++) keep.push(new Int32Array(new SharedArrayBuffer(256 * 1024)));
	`); err != nil {
		t.Fatal(err)
	}
	last := lastSharedBlockID()
	if n := liveSharedBlocks(first, last); n != 208 {
		t.Fatalf("live blocks after allocation: got %d, want 208", n)
	}
	if mapped := sharedMappedBytes.Load() - mappedBefore; mapped < 8*256*1024 {
		t.Fatalf("mapped bytes: got %d, want at least %d", mapped, 8*256*1024)
	}
	if err := r.Exec(`keep = null;`); err != nil {
		t.Fatal(err)
	}
	collectFully(r)
	// The conservative scan of the engine thread's stack may keep a few.
	if n := liveSharedBlocks(first, last); n > 10 {
		t.Fatalf("live blocks after collections: got %d of 208", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for sharedMappedBytes.Load()-mappedBefore > 2*256*1024 {
		if time.Now().After(deadline) {
			t.Fatalf("mapped bytes after collections: %d still mapped", sharedMappedBytes.Load()-mappedBefore)
		}
		runtime.GC()
		time.Sleep(10 * time.Millisecond)
	}
}

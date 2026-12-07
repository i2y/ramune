package ramune_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestSharedArrayBufferBasic(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(16);
			var view = new Int32Array(sab);
			view[0] = 42;
			view[1] = 100;
			return JSON.stringify({
				byteLength: sab.byteLength,
				len: view.length,
				v0: view[0],
				v1: view[1]
			});
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	expected := `{"byteLength":16,"len":4,"v0":42,"v1":100}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestAtomicsLoadStore(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(16);
			var view = new Int32Array(sab);
			Atomics.store(view, 0, 42);
			Atomics.store(view, 1, 99);
			var v0 = Atomics.load(view, 0);
			var v1 = Atomics.load(view, 1);
			return JSON.stringify({v0: v0, v1: v1});
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	expected := `{"v0":42,"v1":99}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestAtomicsAddSub(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(8);
			var view = new Int32Array(sab);
			Atomics.store(view, 0, 10);
			var oldAdd = Atomics.add(view, 0, 5);
			var afterAdd = Atomics.load(view, 0);
			var oldSub = Atomics.sub(view, 0, 3);
			var afterSub = Atomics.load(view, 0);
			return JSON.stringify({oldAdd: oldAdd, afterAdd: afterAdd, oldSub: oldSub, afterSub: afterSub});
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	expected := `{"oldAdd":10,"afterAdd":15,"oldSub":15,"afterSub":12}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestAtomicsCompareExchange(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(8);
			var view = new Int32Array(sab);
			Atomics.store(view, 0, 5);
			var old1 = Atomics.compareExchange(view, 0, 5, 10);
			var val1 = Atomics.load(view, 0);
			var old2 = Atomics.compareExchange(view, 0, 5, 20);
			var val2 = Atomics.load(view, 0);
			return JSON.stringify({old1: old1, val1: val1, old2: old2, val2: val2});
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	// First CAS succeeds (5→10), second fails (expected 5, actual 10)
	expected := `{"old1":5,"val1":10,"old2":10,"val2":10}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestAtomicsIsLockFree(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		JSON.stringify({
			s1: Atomics.isLockFree(1),
			s2: Atomics.isLockFree(2),
			s4: Atomics.isLockFree(4),
			s8: Atomics.isLockFree(8),
			s3: Atomics.isLockFree(3)
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	expected := `{"s1":true,"s2":true,"s4":true,"s8":true,"s3":false}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestSharedArrayBufferWorker(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	workerFile := filepath.Join(t.TempDir(), "sab_worker.js")
	err := os.WriteFile(workerFile, []byte(`
		var { parentPort, workerData } = require('worker_threads');
		// workerData contains the SharedArrayBuffer
		var sab = workerData;
		var view = new Int32Array(sab);
		Atomics.store(view, 0, 42);
		parentPort.postMessage("done");
	`), 0644)
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var { Worker } = require('worker_threads');
			var sab = new SharedArrayBuffer(16);
			var view = new Int32Array(sab);
			Atomics.store(view, 0, 0);

			var w = new Worker(` + strconv.Quote(workerFile) + `, { workerData: sab });
			w.on('message', function(msg) {
				// Worker wrote 42 to shared memory
				var val = Atomics.load(view, 0);
				w.terminate();
				resolve(val);
			});
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, err := v.Float64()
	if err != nil {
		t.Fatalf("Float64: %v", err)
	}
	if f != 42 {
		t.Errorf("got %v, want 42 (shared memory not visible)", f)
	}
}

func TestSharedArrayBufferSlice(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(16);
			var view = new Int32Array(sab);
			view[0] = 10; view[1] = 20; view[2] = 30; view[3] = 40;
			var sliced = sab.slice(4, 12);
			var slicedView = new Int32Array(sliced);
			return JSON.stringify({
				byteLength: sliced.byteLength,
				v0: slicedView[0],
				v1: slicedView[1]
			});
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	expected := `{"byteLength":8,"v0":20,"v1":30}`
	if got := v.String(); got != expected {
		t.Errorf("got %s, want %s", got, expected)
	}
}

func TestAtomicsWaitAsync(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var sab = new SharedArrayBuffer(4);
			var view = new Int32Array(sab);
			Atomics.store(view, 0, 0);

			var result = Atomics.waitAsync(view, 0, 0);
			if (!result.async) { resolve('not async'); return; }

			result.value.then(resolve);

			setTimeout(function() {
				Atomics.store(view, 0, 1);
				Atomics.notify(view, 0, 1);
			}, 10);
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "ok" {
		t.Fatalf("got %q, want ok", s)
	}
}

func TestAtomicsNotifyCount(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		(function() {
			var sab = new SharedArrayBuffer(4);
			var view = new Int32Array(sab);
			// No waiters, so notify should return 0.
			var n = Atomics.notify(view, 0, 5);
			return n;
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	f, _ := v.Float64()
	if f != 0 {
		t.Fatalf("got %v, want 0 (no waiters)", f)
	}
}

// NodeCompat's SharedArrayBuffer replaces Atomics.wait, waitAsync and notify.
// Typed arrays must keep every native behavior: identity, subclassing,
// TypeError without new, and Atomics on non-shared buffers.
func TestTypedArraysKeepNativeBehavior(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`(function() {
		var out = [];
		class Sub extends Uint8Array {}
		var s = new Sub(4);
		out.push(s instanceof Sub, s instanceof Uint8Array, Object.getPrototypeOf(s) === Sub.prototype, s.length);
		out.push(new Float64Array(2) instanceof Float64Array);
		out.push(Object.getPrototypeOf(new Int16Array(1)) === Int16Array.prototype);
		out.push(Uint8Array.name, Uint8Array.length, Int32Array.BYTES_PER_ELEMENT);
		out.push(Object.getPrototypeOf(Uint8Array) === Object.getPrototypeOf(Int8Array));
		out.push(new Uint8Array(1).constructor === Uint8Array, Int16Array.prototype.constructor === Int16Array);
		var mapped = new Int32Array(2).map(function(x) { return x; });
		out.push(new Float32Array(2).slice(1) instanceof Float32Array, mapped.constructor === Int32Array);
		try { Uint8Array(2); out.push('no error'); } catch (e) { out.push(e.name); }
		out.push(Uint8Array.from([1, 2, 3]) instanceof Uint8Array, Int32Array.of(7)[0]);
		var ia = new Int32Array(4);
		out.push(Atomics.add(ia, 0, 5), Atomics.load(ia, 0), Atomics.compareExchange(ia, 0, 5, 9), ia[0]);
		out.push(Object.prototype.toString.call(Atomics));
		var sab = new SharedArrayBuffer(16), shared = new Int32Array(sab);
		Atomics.store(shared, 1, 11);
		out.push(Atomics.add(shared, 1, 1), Atomics.load(shared, 1));
		return out.join(',');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := "true,true,true,4,true,true,Uint8Array,3,4,true,true,true,true,true,TypeError,true,7,0,5,5,9,[object Atomics],11,12"
	if got := v.String(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Close ends an Atomics.wait that would wait forever.
func TestAtomicsWaitEndsAtClose(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	waiting := make(chan struct{})
	if err := r.RegisterFunc("__testWaiting", func([]any) (any, error) {
		close(waiting)
		return nil, nil
	}); err != nil {
		r.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := r.Eval(`__testWaiting(); Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0)`)
		done <- err
	}()
	select {
	case <-waiting:
	case <-time.After(10 * time.Second):
		t.Fatal("the script did not start")
	}
	time.Sleep(20 * time.Millisecond)
	closed := make(chan struct{})
	go func() {
		r.Close()
		close(closed)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Atomics.wait returned normally at Close")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Atomics.wait still waits after Close")
	}
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
}

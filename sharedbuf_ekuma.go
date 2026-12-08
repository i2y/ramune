//go:build ekuma

package ramune

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// Ekuma's SharedArrayBuffer and Atomics are the standard's, and its
// SharedArrayBuffer's memory (an ekuma.SharedDataBlock) can back
// SharedArrayBuffers of other VMs, with the waiter lists of Atomics.wait and
// notify on it. What Ramune adds: Atomics.wait may block, as on Node.js's
// threads; the SharedArrayBuffers that messages carry reach other Runtimes
// with their SharedDataBlock; and the event loop learns when the promise of
// an Atomics.waitAsync may settle. Ekuma settles one when its VM next runs
// promise jobs after the timeout, or after another agent's notify, while
// Ramune's event loop sleeps until something wakes it: the wrapper of
// waitAsync wakes the Runtime at the timeout, and that of notify, when it
// woke a waiter, every Runtime with waiters.

// sharedBlockRef is the memory of a SharedArrayBuffer that a message holds
// (sharedbuf.go).
type sharedBlockRef = *ekuma.SharedDataBlock

// sharedMemoryManager tracks the pending Atomics.waitAsync waiters of a
// Runtime. A pending waitAsync does not keep the event loop alive, as in
// Node.js.
type sharedMemoryManager struct {
	r *Runtime
	// waiters holds the timer of each waiter that has a timeout (nil for
	// one without); nil once closed. Guarded by asyncWaiting.mu.
	waiters map[uint64]*time.Timer
	nextID  uint64
}

// asyncWaiting holds the managers with waiters, which a notify that woke a
// waiter wakes.
var asyncWaiting = struct {
	mu       sync.Mutex
	managers map[*sharedMemoryManager]struct{}
}{managers: map[*sharedMemoryManager]struct{}{}}

// add records a waiter and returns its id; timeout is in milliseconds, +Inf
// for none.
func (m *sharedMemoryManager) add(timeout float64) uint64 {
	asyncWaiting.mu.Lock()
	defer asyncWaiting.mu.Unlock()
	if m.waiters == nil {
		return 0
	}
	m.nextID++
	var t *time.Timer
	if timeout < float64(math.MaxInt64/int64(time.Millisecond)) {
		t = time.AfterFunc(time.Duration(timeout*float64(time.Millisecond)), m.r.Wake)
	}
	m.waiters[m.nextID] = t
	asyncWaiting.managers[m] = struct{}{}
	return m.nextID
}

// done forgets the waiter id once its promise settled.
func (m *sharedMemoryManager) done(id uint64) {
	asyncWaiting.mu.Lock()
	defer asyncWaiting.mu.Unlock()
	t, ok := m.waiters[id]
	if !ok {
		return
	}
	if t != nil {
		t.Stop()
	}
	delete(m.waiters, id)
	if len(m.waiters) == 0 {
		delete(asyncWaiting.managers, m)
	}
}

// wakeAsyncWaiting wakes every Runtime that has waiters.
func wakeAsyncWaiting() {
	asyncWaiting.mu.Lock()
	defer asyncWaiting.mu.Unlock()
	for m := range asyncWaiting.managers {
		m.r.Wake()
	}
}

func (m *sharedMemoryManager) ProcessEvents(*Runtime) {}

func (m *sharedMemoryManager) HasActive() bool { return false }

func (m *sharedMemoryManager) Close() {
	asyncWaiting.mu.Lock()
	defer asyncWaiting.mu.Unlock()
	for _, t := range m.waiters {
		if t != nil {
			t.Stop()
		}
	}
	m.waiters = nil
	delete(asyncWaiting.managers, m)
}

// sharedDataBlockOf returns the memory of the SharedArrayBuffer v.
func sharedDataBlockOf(v ekuma.Value) (b *ekuma.SharedDataBlock, err error) {
	defer func() {
		if recover() != nil {
			b, err = nil, errors.New("SharedArrayBuffer: not a SharedArrayBuffer")
		}
	}()
	return v.SharedDataBlock(), nil
}

// installSharedArrayBuffer lets Atomics.wait block and installs what
// structured cloning and the event loop need of SharedArrayBuffers.
func (r *Runtime) installSharedArrayBuffer() error {
	r.vm.SetCanBlock(true)
	m := &sharedMemoryManager{r: r, waiters: map[uint64]*time.Timer{}}
	r.sabMgr = m
	r.customTickMgrs = append(r.customTickMgrs, m)

	natives := map[string]ekuma.Func{
		// sab_pack(...buffers) puts their memories in a parcel and returns
		// its id.
		"sab_pack": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			refs := make([]sharedBlockRef, len(args))
			for i, a := range args {
				b, err := sharedDataBlockOf(a)
				if err != nil {
					return nil, err
				}
				refs[i] = b
			}
			return float64(putSABParcel(refs)), nil
		},
		// sab_open(parcel) takes the parcel and returns a SharedArrayBuffer
		// over each of its memories.
		"sab_open": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			var id uint64
			if len(args) > 0 {
				if f := args[0].Float(); f > 0 {
					id = uint64(f)
				}
			}
			refs := takeSABParcel(id)
			out := make([]any, len(refs))
			for i, b := range refs {
				out[i] = b
			}
			return out, nil
		},
		// sab_clone(buffer) is another SharedArrayBuffer over buffer's
		// memory.
		"sab_clone": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if len(args) == 0 {
				return nil, errors.New("SharedArrayBuffer: not a SharedArrayBuffer")
			}
			return sharedDataBlockOf(args[0])
		},
		// sab_wait_async(timeout) records a pending waiter of
		// Atomics.waitAsync, whose timeout (milliseconds, +Infinity for
		// none) wakes the Runtime, and returns its id.
		"sab_wait_async": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			timeout := math.Inf(1)
			if len(args) > 0 {
				timeout = args[0].Float()
			}
			return float64(m.add(timeout)), nil
		},
		// sab_settled(id) forgets the waiter id, whose promise settled.
		"sab_settled": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if len(args) > 0 {
				m.done(uint64(args[0].Float()))
			}
			return nil, nil
		},
		// sab_notified() wakes the Runtimes with waiters after a notify that
		// woke one.
		"sab_notified": func(context.Context, ekuma.Value, []ekuma.Value) (any, error) {
			wakeAsyncWaiting()
			return nil, nil
		},
	}
	global := r.vm.Global()
	for name, f := range natives {
		global.Set(context.Background(), "__go_"+name, r.vm.FuncOf("__go_"+name, f))
	}
	return r.execLocked(sharedArrayBufferJSSource)
}

// sharedArrayBufferJSSource wraps Atomics.waitAsync and Atomics.notify for
// the event loop, and gives structured cloning what it needs. The script
// uses only what it captured when it ran.
var sharedArrayBufferJSSource = strings.TrimSpace(`
(function() {
'use strict';
var natives = {
	pack: __go_sab_pack,
	open: __go_sab_open,
	clone: __go_sab_clone,
	waitAsync: __go_sab_wait_async,
	settled: __go_sab_settled,
	notified: __go_sab_notified
};
['pack', 'open', 'clone', 'wait_async', 'settled', 'notified'].forEach(function(name) {
	delete globalThis['__go_sab_' + name];
});

var call = Function.prototype.call.bind(Function.prototype.call);
var reflectApply = Reflect.apply;
var defineProperty = Object.defineProperty;
var getOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
var MathMax = Math.max;
var promiseThen = Promise.prototype.then;
var sharedArrayBufferByteLength = getOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength').get;
var NativeAtomics = Atomics;
var nativeWaitAsync = NativeAtomics.waitAsync;
var nativeNotify = NativeAtomics.notify;

function isSharedArrayBuffer(value) {
	if (typeof value !== 'object' || value === null) return false;
	try {
		call(sharedArrayBufferByteLength, value);
		return true;
	} catch (e) {
		return false;
	}
}

var atomicsMethods = {
	waitAsync(typedArray, index, value, timeout) {
		// The engine converts timeout through probe, once and in its turn,
		// which keeps the number for the wake-up.
		var q;
		var probe = { valueOf: function() { q = +timeout; return q; } };
		var result = call(nativeWaitAsync, NativeAtomics, typedArray, index, value, probe);
		if (result.async === true) {
			var t = q !== q || q === Infinity ? Infinity : q === -Infinity ? 0 : MathMax(q, 0);
			var id = natives.waitAsync(t);
			var settled = function() { natives.settled(id); };
			call(promiseThen, result.value, settled, settled);
		}
		return result;
	},
	notify(typedArray, index, count) {
		var woken = call(nativeNotify, NativeAtomics, typedArray, index, count);
		if (woken > 0) natives.notified();
		return woken;
	}
};
['waitAsync', 'notify'].forEach(function(name) {
	defineProperty(NativeAtomics, name, {
		value: atomicsMethods[name], writable: true, enumerable: false, configurable: true
	});
});

defineProperty(globalThis.__ramuneWebInternal, 'sharedMemory', {
	value: {
		__proto__: null,
		is: isSharedArrayBuffer,
		clone: natives.clone,
		pack: function(buffers) { return reflectApply(natives.pack, undefined, buffers); },
		unpack: natives.open
	},
	writable: false, enumerable: false, configurable: false
});
})();
`)

//go:build !ekuma

package ramune

import (
	"errors"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// A SharedArrayBuffer on JavaScriptCore is an ArrayBuffer over a sharedBlock,
// memory of Go's, whose prototype is SharedArrayBuffer.prototype; every
// Runtime the buffer reaches makes ArrayBuffers of its own over the same
// memory (JSObjectMakeArrayBufferWithBytesNoCopy). Typed arrays and DataViews
// on it are JavaScriptCore's own, and so are the Atomics operations on them,
// which use the processor's atomic instructions whether or not JavaScriptCore
// takes the memory for shared. Atomics.wait, waitAsync and notify, which
// JavaScriptCore performs only on its own SharedArrayBuffers, run here, on
// waiter lists that every Runtime shares.
//
// What differs from a SharedArrayBuffer of the standard: the ArrayBuffer
// methods and accessors, called on one, treat it as an ArrayBuffer (so do the
// engine's own WebAssembly functions; the platform objects' BufferSource
// conversions ask isSharedArrayBuffer, webmessaging.go), and a
// SharedArrayBuffer cannot grow: one with a maxByteLength fails to allocate,
// and growable is false.

// sharedBlockRef is the memory of a SharedArrayBuffer that a message holds
// (sharedbuf.go).
type sharedBlockRef = *sharedBlock

// sharedBlock is the memory of a SharedArrayBuffer.
type sharedBlock struct {
	id   uint64
	data []byte // 8-byte aligned, for the 64-bit atomics
	// jsBuffers counts the ArrayBuffers over data that JavaScriptCore has
	// not freed. Guarded by sharedBlocks.mu.
	jsBuffers int
	// waiters are the waiter lists of the block: the waiters of Atomics.wait
	// and Atomics.waitAsync by byte offset, oldest first. Guarded by waitMu,
	// the critical section of the lists.
	waitMu  sync.Mutex
	waiters map[int][]*sabWaiter
}

// sharedBlocks holds the blocks that JavaScriptCore has ArrayBuffers over.
// Only the deallocator of an ArrayBuffer (sharedBlockDeallocator) tells when
// JavaScriptCore stops using the memory, so a block stays here until the
// last one is freed. Messages and waiters hold blocks with Go pointers.
var sharedBlocks = struct {
	mu   sync.Mutex
	byID map[uint64]*sharedBlock
	next uint64
}{byID: map[uint64]*sharedBlock{}}

// maxSharedByteLength is the length of the largest ArrayBuffer that
// JavaScriptCore makes (MAX_ARRAY_BUFFER_SIZE).
const maxSharedByteLength = 1 << 32

// sharedMapThreshold is the length from which a block's memory is mapped
// from the operating system, which zeroes the pages lazily and reports a
// failure where Go's allocator would end the process; shorter blocks come
// from Go's heap.
const sharedMapThreshold = 64 << 10

// sharedMappedBytes counts the bytes of the mapped blocks that are not
// unmapped yet.
var sharedMappedBytes atomic.Int64

// newSharedBlock returns a block of n zero bytes.
func newSharedBlock(n int) (*sharedBlock, error) {
	if n < 0 || n > maxSharedByteLength {
		return nil, errors.New("SharedArrayBuffer: invalid length")
	}
	b := &sharedBlock{}
	if n >= sharedMapThreshold {
		mem, err := syscall.Mmap(-1, 0, n, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
		if err != nil {
			return nil, err
		}
		b.data = mem
		sharedMappedBytes.Add(int64(n))
		runtime.AddCleanup(b, func(mem []byte) {
			if syscall.Munmap(mem) == nil {
				sharedMappedBytes.Add(-int64(len(mem)))
			}
		}, mem)
	} else {
		// At least one word, so that an empty block has an address too.
		words := make([]uint64, max(1, (n+7)/8))
		b.data = unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), len(words)*8)[:n]
	}
	sharedBlocks.mu.Lock()
	sharedBlocks.next++
	b.id = sharedBlocks.next
	sharedBlocks.mu.Unlock()
	return b, nil
}

// lookupSharedBlock returns the block id, which JavaScriptCore holds an
// ArrayBuffer over, or nil.
func lookupSharedBlock(id uint64) *sharedBlock {
	sharedBlocks.mu.Lock()
	defer sharedBlocks.mu.Unlock()
	return sharedBlocks.byID[id]
}

// sharedBlockDeallocator is the deallocator of the ArrayBuffers over blocks
// (JSTypedArrayBytesDeallocator), with the block's id for its context: one
// callback for every block, since purego has a fixed number of them.
var sharedBlockDeallocator = sync.OnceValue(func() uintptr {
	puregoMu.Lock()
	defer puregoMu.Unlock()
	return purego.NewCallback(func(_, id uintptr) uintptr {
		sharedBlocks.mu.Lock()
		if b := sharedBlocks.byID[uint64(id)]; b != nil {
			b.jsBuffers--
			if b.jsBuffers == 0 {
				delete(sharedBlocks.byID, uint64(id))
			}
		}
		sharedBlocks.mu.Unlock()
		return 0
	})
})

// sharedArrayBufferLocked returns a new ArrayBuffer over b's memory. Must be
// called on the engine thread.
func (r *Runtime) sharedArrayBufferLocked(b *sharedBlock) (*Value, error) {
	sharedBlocks.mu.Lock()
	if b.jsBuffers == 0 {
		sharedBlocks.byID[b.id] = b
	}
	b.jsBuffers++
	sharedBlocks.mu.Unlock()
	// JavaScriptCore frees the buffer it makes with the deallocator, even
	// when it fails after making it.
	var exc uintptr
	ptr := r.jsObjectMakeArrayBufferWithBytesNoCopy(r.ctx, uintptr(unsafe.Pointer(unsafe.SliceData(b.data))), uint64(len(b.data)), sharedBlockDeallocator(), uintptr(b.id), &exc)
	if exc != 0 {
		return nil, &JSError{Context: "SharedArrayBuffer", Message: r.jsValueToGoString(exc)}
	}
	if ptr == 0 {
		return nil, errors.New("SharedArrayBuffer: JavaScriptCore made no ArrayBuffer")
	}
	return r.newValue(ptr), nil
}

// load reads the size-byte (4 or 8) element at offset.
func (b *sharedBlock) load(offset, size int) uint64 {
	p := unsafe.Pointer(&b.data[offset])
	if size == 8 {
		return atomic.LoadUint64((*uint64)(p))
	}
	return uint64(atomic.LoadUint32((*uint32)(p)))
}

// sabWaiter is a waiter of Atomics.wait, which ch notifies, or of
// Atomics.waitAsync, which its manager settles.
type sabWaiter struct {
	block  *sharedBlock
	offset int
	// listed reports whether the waiter is in its waiter list. Guarded by
	// block.waitMu.
	listed bool
	ch     chan struct{}
	mgr    *sharedMemoryManager
	id     uint64
	timer  *time.Timer // the timeout of an asynchronous waiter, or nil
}

func (b *sharedBlock) addWaiterLocked(w *sabWaiter) {
	if b.waiters == nil {
		b.waiters = map[int][]*sabWaiter{}
	}
	b.waiters[w.offset] = append(b.waiters[w.offset], w)
	w.listed = true
}

func (b *sharedBlock) removeWaiterLocked(w *sabWaiter) {
	list := b.waiters[w.offset]
	for i, x := range list {
		if x == w {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(b.waiters, w.offset)
	} else {
		b.waiters[w.offset] = list
	}
	w.listed = false
}

// notify wakes up to count waiters of the list at offset, oldest first, and
// returns how many it woke.
func (b *sharedBlock) notify(offset int, count float64) int {
	b.waitMu.Lock()
	list := b.waiters[offset]
	n := len(list)
	if count < float64(n) {
		n = int(count)
	}
	woken := list[:n:n]
	if n == len(list) {
		delete(b.waiters, offset)
	} else {
		b.waiters[offset] = append([]*sabWaiter(nil), list[n:]...)
	}
	for _, w := range woken {
		w.listed = false
	}
	b.waitMu.Unlock()
	for _, w := range woken {
		if w.ch != nil {
			w.ch <- struct{}{}
			continue
		}
		if w.timer != nil {
			w.timer.Stop()
		}
		w.mgr.settle(w, "ok")
	}
	return n
}

// millisToDuration converts a finite, positive wait in milliseconds; ok is
// false for one too long for a timer, which is as good as no end.
func millisToDuration(ms float64) (time.Duration, bool) {
	if ms >= float64(math.MaxInt64/int64(time.Millisecond)) {
		return 0, false
	}
	return time.Duration(ms * float64(time.Millisecond)), true
}

// errSharedWaitInterrupted ends an Atomics.wait of a Runtime that is stopped
// or closed.
var errSharedWaitInterrupted = errors.New("Atomics.wait: the thread was stopped while it waited")

// sharedMemoryManager runs the Atomics waits of a Runtime: it settles the
// promises of Atomics.waitAsync from the event loop, and stops an
// Atomics.wait when the Runtime is interrupted or closed. A waitAsync that
// still waits does not keep the event loop alive, as in Node.js.
type sharedMemoryManager struct {
	r *Runtime

	mu       sync.Mutex
	pending  map[uint64]*sabWaiter // nil once closed
	settled  []sabSettlement
	nextID   uint64
	settleJS *JSFunc

	interrupted   chan struct{}
	interruptOnce sync.Once
}

type sabSettlement struct {
	id     uint64
	result string
}

func newSharedMemoryManager(r *Runtime) *sharedMemoryManager {
	return &sharedMemoryManager{r: r, pending: map[uint64]*sabWaiter{}, interrupted: make(chan struct{})}
}

// interrupt ends the Atomics.wait the Runtime is in, and every later one.
func (m *sharedMemoryManager) interrupt() {
	m.interruptOnce.Do(func() { close(m.interrupted) })
}

// wait is Atomics.wait: it suspends the engine thread until a notify, the
// timeout (milliseconds; +Inf for none) or an interruption.
func (m *sharedMemoryManager) wait(b *sharedBlock, offset, size int, value uint64, timeout float64) (string, error) {
	b.waitMu.Lock()
	if b.load(offset, size) != value {
		b.waitMu.Unlock()
		return "not-equal", nil
	}
	if timeout <= 0 {
		b.waitMu.Unlock()
		return "timed-out", nil
	}
	w := &sabWaiter{block: b, offset: offset, ch: make(chan struct{}, 1)}
	b.addWaiterLocked(w)
	b.waitMu.Unlock()
	var expired <-chan time.Time
	if d, ok := millisToDuration(timeout); ok {
		t := time.NewTimer(d)
		defer t.Stop()
		expired = t.C
	}
	interrupted := false
	select {
	case <-w.ch:
		return "ok", nil
	case <-expired:
	case <-m.interrupted:
		interrupted = true
	}
	b.waitMu.Lock()
	notified := !w.listed
	if w.listed {
		b.removeWaiterLocked(w)
	}
	b.waitMu.Unlock()
	switch {
	case notified:
		return "ok", nil
	case interrupted:
		return "", errSharedWaitInterrupted
	}
	return "timed-out", nil
}

// waitAsync is Atomics.waitAsync: it returns "not-equal" or "timed-out" when
// the wait ends at once, or else the id of a waiter whose result the
// manager settles later.
func (m *sharedMemoryManager) waitAsync(b *sharedBlock, offset, size int, value uint64, timeout float64) any {
	b.waitMu.Lock()
	defer b.waitMu.Unlock()
	if b.load(offset, size) != value {
		return "not-equal"
	}
	if timeout <= 0 {
		return "timed-out"
	}
	m.mu.Lock()
	if m.pending == nil {
		m.mu.Unlock()
		return "timed-out"
	}
	m.nextID++
	w := &sabWaiter{block: b, offset: offset, mgr: m, id: m.nextID}
	m.pending[w.id] = w
	m.mu.Unlock()
	b.addWaiterLocked(w)
	if d, ok := millisToDuration(timeout); ok {
		w.timer = time.AfterFunc(d, func() {
			b.waitMu.Lock()
			listed := w.listed
			if listed {
				b.removeWaiterLocked(w)
			}
			b.waitMu.Unlock()
			if listed {
				m.settle(w, "timed-out")
			}
		})
	}
	return float64(w.id)
}

// settle queues the result of an asynchronous waiter for the event loop.
func (m *sharedMemoryManager) settle(w *sabWaiter, result string) {
	m.mu.Lock()
	if m.pending == nil {
		m.mu.Unlock()
		return
	}
	delete(m.pending, w.id)
	m.settled = append(m.settled, sabSettlement{w.id, result})
	m.mu.Unlock()
	m.r.Wake()
}

// ProcessEvents resolves the promises of the waiters settled since the last
// tick.
func (m *sharedMemoryManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	settled := m.settled
	m.settled = nil
	fn := m.settleJS
	m.mu.Unlock()
	if fn == nil {
		return
	}
	for _, s := range settled {
		_, _ = fn.callLocked(float64(s.id), s.result)
	}
}

// HasActive reports whether results wait to be delivered. As Node.js's
// event loop runs the tasks that V8 posts before it ends (DrainTasks), the
// promise of a waiter that was notified or timed out settles; but a waiter
// that is still waiting does not keep the loop alive.
func (m *sharedMemoryManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.settled) > 0
}

// Close ends the Atomics.wait of the Runtime and takes its asynchronous
// waiters out of their lists.
func (m *sharedMemoryManager) Close() {
	m.interrupt()
	m.mu.Lock()
	pending := m.pending
	m.pending = nil
	m.settled = nil
	fn := m.settleJS
	m.settleJS = nil
	m.mu.Unlock()
	for _, w := range pending {
		w.block.waitMu.Lock()
		if w.listed {
			w.block.removeWaiterLocked(w)
		}
		w.block.waitMu.Unlock()
		if w.timer != nil {
			w.timer.Stop()
		}
	}
	if fn != nil {
		_ = fn.Close()
	}
}

// sharedWaitArgs reads (id, byteOffset, size, low, high) of a wait native:
// the block, the element's offset and size, and its expected value from the
// two 32-bit halves.
func sharedWaitArgs(args []any) (*sharedBlock, int, int, uint64, error) {
	b := lookupSharedBlock(uint64(goFuncIntArg(args, 0)))
	offset := goFuncIntArg(args, 1)
	size := goFuncIntArg(args, 2)
	if b == nil || (size != 4 && size != 8) || offset < 0 || offset%size != 0 || offset+size > len(b.data) {
		return nil, 0, 0, 0, errors.New("Atomics: invalid shared memory access")
	}
	low, _ := goFuncArg(args, 3).(float64)
	high, _ := goFuncArg(args, 4).(float64)
	return b, offset, size, uint64(uint32(low)) | uint64(uint32(high))<<32, nil
}

// installSharedArrayBuffer installs SharedArrayBuffer and the Atomics
// operations that wait.
func (r *Runtime) installSharedArrayBuffer() error {
	if r.jsObjectMakeArrayBufferWithBytesNoCopy == nil {
		return nil
	}
	m := newSharedMemoryManager(r)
	r.sabMgr = m
	r.customTickMgrs = append(r.customTickMgrs, m)

	natives := map[string]GoFunc{
		// sab_new(byteLength) makes a block and an ArrayBuffer over it:
		// [buffer, id], or null when the memory cannot be had.
		"sab_new": func(args []any) (any, error) {
			n, _ := goFuncArg(args, 0).(float64)
			b, err := newSharedBlock(int(n))
			if err != nil {
				return nil, nil
			}
			buf, err := r.sharedArrayBufferLocked(b)
			if err != nil {
				return nil, err
			}
			return jsArray{ownedValue{buf}, float64(b.id)}, nil
		},
		// sab_buffer(id) makes another ArrayBuffer over the block id.
		"sab_buffer": func(args []any) (any, error) {
			b := lookupSharedBlock(uint64(goFuncIntArg(args, 0)))
			if b == nil {
				return nil, errors.New("SharedArrayBuffer: no such memory")
			}
			buf, err := r.sharedArrayBufferLocked(b)
			if err != nil {
				return nil, err
			}
			return ownedValue{buf}, nil
		},
		// sab_pack(...ids) puts the blocks in a parcel and returns its id.
		"sab_pack": func(args []any) (any, error) {
			refs := make([]sharedBlockRef, len(args))
			for i := range args {
				if refs[i] = lookupSharedBlock(uint64(goFuncIntArg(args, i))); refs[i] == nil {
					return nil, errors.New("SharedArrayBuffer: no such memory")
				}
			}
			return float64(putSABParcel(refs)), nil
		},
		// sab_open(parcel) takes the parcel and makes an ArrayBuffer over
		// each of its blocks: [buffer, id, buffer, id, ...].
		"sab_open": func(args []any) (any, error) {
			refs := takeSABParcel(parcelArg(args, 0))
			out := make(jsArray, 0, 2*len(refs))
			for _, b := range refs {
				buf, err := r.sharedArrayBufferLocked(b)
				if err != nil {
					return nil, err
				}
				out = append(out, ownedValue{buf}, float64(b.id))
			}
			return out, nil
		},
		// sab_wait(id, byteOffset, size, low, high, timeout) is
		// Atomics.wait's wait; timeout is in milliseconds, +Infinity for
		// none.
		"sab_wait": func(args []any) (any, error) {
			b, offset, size, value, err := sharedWaitArgs(args)
			if err != nil {
				return nil, err
			}
			timeout, _ := goFuncArg(args, 5).(float64)
			return m.wait(b, offset, size, value, timeout)
		},
		// sab_wait_async(id, byteOffset, size, low, high, timeout) is
		// Atomics.waitAsync's: "not-equal", "timed-out", or the id of the
		// waiter that settle later gets.
		"sab_wait_async": func(args []any) (any, error) {
			b, offset, size, value, err := sharedWaitArgs(args)
			if err != nil {
				return nil, err
			}
			timeout, _ := goFuncArg(args, 5).(float64)
			return m.waitAsync(b, offset, size, value, timeout), nil
		},
		// sab_notify(id, byteOffset, count) is Atomics.notify's notify.
		"sab_notify": func(args []any) (any, error) {
			b := lookupSharedBlock(uint64(goFuncIntArg(args, 0)))
			offset := goFuncIntArg(args, 1)
			if b == nil || offset < 0 || offset >= len(b.data) {
				return nil, errors.New("Atomics: invalid shared memory access")
			}
			count, _ := goFuncArg(args, 2).(float64)
			return float64(b.notify(offset, count)), nil
		},
		// sab_on_settle(fn) registers settle(id, result), which resolves
		// the promise of an asynchronous waiter.
		"sab_on_settle": func(args []any) (any, error) {
			fn, _ := goFuncArg(args, 0).(*JSFunc)
			m.mu.Lock()
			old := m.settleJS
			m.settleJS = fn
			m.mu.Unlock()
			if old != nil {
				_ = old.Close()
			}
			return nil, nil
		},
	}
	for name, fn := range natives {
		if err := r.registerFuncLocked("__go_"+name, fn); err != nil {
			return err
		}
	}
	return r.execLocked(sharedArrayBufferJSSource)
}

// sharedArrayBufferJSSource is SharedArrayBuffer and the Atomics wrappers on
// JavaScriptCore. Atomics.wait, waitAsync and notify go to the natives for a
// typed array over one of these SharedArrayBuffers, and to the engine's own
// for anything else. The script uses only what it captured when it ran.
var sharedArrayBufferJSSource = strings.TrimSpace(`
(function() {
'use strict';
var natives = {
	create: __go_sab_new,
	buffer: __go_sab_buffer,
	pack: __go_sab_pack,
	open: __go_sab_open,
	wait: __go_sab_wait,
	waitAsync: __go_sab_wait_async,
	notify: __go_sab_notify,
	onSettle: __go_sab_on_settle
};
['new', 'buffer', 'pack', 'open', 'wait', 'wait_async', 'notify', 'on_settle'].forEach(function(name) {
	delete globalThis['__go_sab_' + name];
});

var call = Function.prototype.call.bind(Function.prototype.call);
var reflectApply = Reflect.apply;
var getOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
var defineProperty = Object.defineProperty;
var getPrototypeOf = Object.getPrototypeOf;
var setPrototypeOf = Object.setPrototypeOf;
var ProxyConstructor = Proxy;
var PromiseConstructor = Promise;
var TypeErrorConstructor = TypeError;
var RangeErrorConstructor = RangeError;
var StringConstructor = String;
var Uint8ArrayConstructor = Uint8Array;
var MathMax = Math.max;
var MathMin = Math.min;
var MathTrunc = Math.trunc;
var SymbolSpecies = Symbol.species;
var SymbolToStringTag = Symbol.toStringTag;
var TypedArrayPrototype = getPrototypeOf(Uint8Array.prototype);
var typedArrayName = getOwnPropertyDescriptor(TypedArrayPrototype, SymbolToStringTag).get;
var typedArrayBuffer = getOwnPropertyDescriptor(TypedArrayPrototype, 'buffer').get;
var typedArrayLength = getOwnPropertyDescriptor(TypedArrayPrototype, 'length').get;
var typedArrayByteOffset = getOwnPropertyDescriptor(TypedArrayPrototype, 'byteOffset').get;
var typedArraySet = TypedArrayPrototype.set;
var arrayBufferByteLength = getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
var WeakMapConstructor = WeakMap;
var weakMapGet = WeakMap.prototype.get;
var weakMapSet = WeakMap.prototype.set;
var MapConstructor = Map;
var mapGet = Map.prototype.get;
var mapSet = Map.prototype.set;
var mapDelete = Map.prototype.delete;
var NativeAtomics = Atomics;
var nativeWait = NativeAtomics.wait;
var nativeWaitAsync = NativeAtomics.waitAsync;
var nativeNotify = NativeAtomics.notify;
// Assigning to an element converts a value as Atomics.wait does (ToInt32,
// ToBigInt64); the two words then hold its bits, little-endian.
var scratch = new ArrayBuffer(8);
var scratchInt32 = new Int32Array(scratch);
var scratchBigInt64 = new BigInt64Array(scratch);
var scratchWords = new Uint32Array(scratch);

// The block id of each SharedArrayBuffer.
var blockIds = new WeakMapConstructor();
function blockIdOf(value) {
	if ((typeof value !== 'object' && typeof value !== 'function') || value === null) return undefined;
	return call(weakMapGet, blockIds, value);
}
function adopt(buffer, id, prototype) {
	setPrototypeOf(buffer, prototype);
	call(weakMapSet, blockIds, buffer, id);
	return buffer;
}

function toIntegerOrInfinity(value) {
	var number = +value;
	if (number !== number) return 0;
	return MathTrunc(number) + 0;
}
// ToIndex, or -1 for a value out of its range.
function toIndex(value) {
	var integer = toIntegerOrInfinity(value);
	return integer < 0 || integer > 9007199254740991 ? -1 : integer;
}
function receiverName(value) {
	if ((typeof value !== 'object' && typeof value !== 'function') || value === null) return StringConstructor(value);
	var name = 'Object';
	try {
		var prototype = getPrototypeOf(value);
		var constructor = prototype === null ? undefined : getOwnPropertyDescriptor(prototype, 'constructor');
		if (constructor !== undefined && typeof constructor.value === 'function' && typeof constructor.value.name === 'string' && constructor.value.name !== '') {
			name = constructor.value.name;
		}
	} catch (e) {}
	return '#<' + name + '>';
}
function incompatibleReceiver(method, value) {
	return new TypeErrorConstructor('Method ' + method + ' called on incompatible receiver ' + receiverName(value));
}
// IsConstructor, without touching the value: a Proxy of it is a constructor
// when it is, and constructing the Proxy runs only the trap.
var constructTrap = { __proto__: null, construct: function() { return constructTrap; } };
function isConstructor(value) {
	if (typeof value !== 'function') return false;
	try {
		new (new ProxyConstructor(value, constructTrap))();
		return true;
	} catch (e) {
		return false;
	}
}
function speciesConstructor(object, defaultConstructor) {
	var C = object.constructor;
	if (C === undefined) return defaultConstructor;
	if ((typeof C !== 'object' && typeof C !== 'function') || C === null) throw new TypeErrorConstructor('The .constructor property is not an object');
	var S = C[SymbolSpecies];
	if (S === undefined || S === null) return defaultConstructor;
	if (isConstructor(S)) return S;
	throw new TypeErrorConstructor('object.constructor[Symbol.species] is not a constructor');
}

// --- SharedArrayBuffer ---

// SharedArrayBuffer(length, options). JavaScriptCore makes no ArrayBuffer
// over external memory that can grow, so a SharedArrayBuffer cannot either:
// asking for one with a maxByteLength fails to allocate.
function SharedArrayBuffer(length) {
	if (new.target === undefined) throw new TypeErrorConstructor("Constructor SharedArrayBuffer requires 'new'");
	var byteLength = toIndex(length);
	if (byteLength < 0) throw new RangeErrorConstructor('Invalid array buffer length');
	var options = arguments.length > 1 ? arguments[1] : undefined;
	if ((typeof options === 'object' || typeof options === 'function') && options !== null) {
		var max = options.maxByteLength;
		if (max !== undefined) {
			var maxByteLength = toIndex(max);
			if (maxByteLength < 0 || byteLength > maxByteLength) throw new RangeErrorConstructor('Invalid array buffer max length');
			throw new RangeErrorConstructor('Growable SharedArrayBuffers are not supported on JavaScriptCore');
		}
	}
	var prototype = new.target.prototype;
	if ((typeof prototype !== 'object' && typeof prototype !== 'function') || prototype === null) prototype = SharedArrayBufferPrototype;
	var made = natives.create(byteLength);
	if (made === null) throw new RangeErrorConstructor('Array buffer allocation failed');
	return adopt(made[0], made[1], prototype);
}
var SharedArrayBufferPrototype = SharedArrayBuffer.prototype;
defineProperty(SharedArrayBuffer, 'prototype', { writable: false });
defineProperty(SharedArrayBuffer, SymbolSpecies, {
	get: getOwnPropertyDescriptor({ get [Symbol.species]() { return this; } }, SymbolSpecies).get,
	enumerable: false,
	configurable: true
});
var methods = {
	get byteLength() {
		if (blockIdOf(this) === undefined) throw incompatibleReceiver('get SharedArrayBuffer.prototype.byteLength', this);
		return call(arrayBufferByteLength, this);
	},
	get growable() {
		if (blockIdOf(this) === undefined) throw incompatibleReceiver('get SharedArrayBuffer.prototype.growable', this);
		return false;
	},
	get maxByteLength() {
		if (blockIdOf(this) === undefined) throw incompatibleReceiver('get SharedArrayBuffer.prototype.maxByteLength', this);
		return call(arrayBufferByteLength, this);
	},
	// Only a growable SharedArrayBuffer has grow's internal slot.
	grow(newLength) {
		throw incompatibleReceiver('SharedArrayBuffer.prototype.grow', this);
	},
	slice(start, end) {
		var id = blockIdOf(this);
		if (id === undefined) throw incompatibleReceiver('SharedArrayBuffer.prototype.slice', this);
		var length = call(arrayBufferByteLength, this);
		var relativeStart = toIntegerOrInfinity(start);
		var first = relativeStart < 0 ? MathMax(length + relativeStart, 0) : MathMin(relativeStart, length);
		var relativeEnd = end === undefined ? length : toIntegerOrInfinity(end);
		var final = relativeEnd < 0 ? MathMax(length + relativeEnd, 0) : MathMin(relativeEnd, length);
		var newLength = MathMax(final - first, 0);
		var Constructor = speciesConstructor(this, SharedArrayBuffer);
		var result = new Constructor(newLength);
		var resultId = blockIdOf(result);
		if (resultId === undefined) throw incompatibleReceiver('SharedArrayBuffer.prototype.slice', result);
		if (resultId === id) throw new TypeErrorConstructor('SharedArrayBuffer subclass returned this from species constructor');
		if (call(arrayBufferByteLength, result) < newLength) throw new TypeErrorConstructor('Derived SharedArrayBuffer constructor created a buffer which was too small');
		if (newLength > 0) call(typedArraySet, new Uint8ArrayConstructor(result, 0, newLength), new Uint8ArrayConstructor(this, first, newLength));
		return result;
	}
};
['byteLength', 'growable', 'maxByteLength'].forEach(function(name) {
	defineProperty(SharedArrayBufferPrototype, name, {
		get: getOwnPropertyDescriptor(methods, name).get, enumerable: false, configurable: true
	});
});
['grow', 'slice'].forEach(function(name) {
	defineProperty(SharedArrayBufferPrototype, name, {
		value: methods[name], writable: true, enumerable: false, configurable: true
	});
});
defineProperty(SharedArrayBufferPrototype, SymbolToStringTag, {
	value: 'SharedArrayBuffer', writable: false, enumerable: false, configurable: true
});
defineProperty(globalThis, 'SharedArrayBuffer', {
	value: SharedArrayBuffer, writable: true, enumerable: false, configurable: true
});

// --- Atomics.wait, waitAsync and notify ---

// The block id and element type of a typed array over one of these
// SharedArrayBuffers, or undefined.
function sharedView(value) {
	var name = call(typedArrayName, value);
	if (name === undefined) return undefined;
	var id = blockIdOf(call(typedArrayBuffer, value));
	return id === undefined ? undefined : { id: id, name: name };
}
// ValidateIntegerTypedArray(typedArray, true) and ValidateAtomicAccess: the
// byte offset of the element at index in the buffer.
function waitableAccess(view, typedArray, index) {
	if (view.name !== 'Int32Array' && view.name !== 'BigInt64Array') {
		throw new TypeErrorConstructor('[object ' + view.name + '] is not an int32 or BigInt64 typed array.');
	}
	var length = call(typedArrayLength, typedArray);
	var accessIndex = toIndex(index);
	if (accessIndex < 0 || accessIndex >= length) throw new RangeErrorConstructor('Invalid atomic access index');
	return accessIndex * (view.name === 'BigInt64Array' ? 8 : 4) + call(typedArrayByteOffset, typedArray);
}
// DoWait's steps up to the wait: [id, byteOffset, size, low, high, timeout].
function waitArguments(view, typedArray, index, value, timeout) {
	var byteOffset = waitableAccess(view, typedArray, index);
	var size = 4;
	if (view.name === 'BigInt64Array') {
		scratchBigInt64[0] = value;
		size = 8;
	} else {
		scratchInt32[0] = value;
		scratchWords[1] = 0;
	}
	var low = scratchWords[0];
	var high = scratchWords[1];
	var q = +timeout;
	var t = q !== q || q === Infinity ? Infinity : q === -Infinity ? 0 : MathMax(q, 0);
	return [view.id, byteOffset, size, low, high, t];
}

var waiters = new MapConstructor();
natives.onSettle(function settle(id, result) {
	var resolve = call(mapGet, waiters, id);
	if (resolve === undefined) return;
	call(mapDelete, waiters, id);
	resolve(result);
});

var atomicsMethods = {
	wait(typedArray, index, value, timeout) {
		var view = sharedView(typedArray);
		if (view === undefined) return call(nativeWait, NativeAtomics, typedArray, index, value, timeout);
		return reflectApply(natives.wait, undefined, waitArguments(view, typedArray, index, value, timeout));
	},
	waitAsync(typedArray, index, value, timeout) {
		var view = sharedView(typedArray);
		if (view === undefined) {
			if (typeof nativeWaitAsync === 'function') return call(nativeWaitAsync, NativeAtomics, typedArray, index, value, timeout);
			var name = call(typedArrayName, typedArray);
			if (name === 'Int32Array' || name === 'BigInt64Array') throw new TypeErrorConstructor('[object ' + name + '] is not a shared typed array.');
			throw new TypeErrorConstructor('[object ' + (name === undefined ? 'Object' : name) + '] is not an int32 or BigInt64 typed array.');
		}
		var result = reflectApply(natives.waitAsync, undefined, waitArguments(view, typedArray, index, value, timeout));
		if (typeof result === 'string') return { async: false, value: result };
		var resolve;
		var promise = new PromiseConstructor(function(resolvePromise) { resolve = resolvePromise; });
		call(mapSet, waiters, result, resolve);
		return { async: true, value: promise };
	},
	notify(typedArray, index, count) {
		var view = sharedView(typedArray);
		if (view === undefined) return call(nativeNotify, NativeAtomics, typedArray, index, count);
		var byteOffset = waitableAccess(view, typedArray, index);
		var c = count === undefined ? Infinity : MathMax(toIntegerOrInfinity(count), 0);
		return natives.notify(view.id, byteOffset, c);
	}
};
['wait', 'waitAsync', 'notify'].forEach(function(name) {
	defineProperty(NativeAtomics, name, {
		value: atomicsMethods[name], writable: true, enumerable: false, configurable: true
	});
});

// --- What structured cloning and the brand checks need ---

defineProperty(globalThis.__ramuneWebInternal, 'sharedMemory', {
	value: {
		__proto__: null,
		// The SharedArrayBuffers are not the engine's, which util.types
		// tells (inspect_shims.js).
		emulated: true,
		// is(value) tells whether value is a SharedArrayBuffer, without
		// throwing or running user code.
		is: function(value) { return blockIdOf(value) !== undefined; },
		// clone(buffer) is another SharedArrayBuffer over buffer's memory.
		clone: function(buffer) {
			var id = blockIdOf(buffer);
			return adopt(natives.buffer(id), id, SharedArrayBufferPrototype);
		},
		// pack(buffers) is the parcel of their memories (sharedbuf.go).
		pack: function(buffers) {
			var ids = [];
			for (var i = 0; i < buffers.length; i++) ids[i] = blockIdOf(buffers[i]);
			return reflectApply(natives.pack, undefined, ids);
		},
		// unpack(parcel) is a SharedArrayBuffer over each memory of parcel.
		unpack: function(parcel) {
			var made = natives.open(parcel);
			var out = [];
			for (var i = 0; i < made.length; i += 2) out[out.length] = adopt(made[i], made[i + 1], SharedArrayBufferPrototype);
			return out;
		}
	},
	writable: false, enumerable: false, configurable: false
});
})();
`)

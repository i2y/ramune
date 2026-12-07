package ramune

import "sync"

// SharedArrayBuffer under NodeCompat. Ekuma has the standard's own, whose
// memory (an ekuma.SharedDataBlock) any VM can make SharedArrayBuffers over:
// sharedbuf_ekuma.go keeps it and adds what the event loop and the worker
// threads need. JavaScriptCore's C API neither makes a SharedArrayBuffer nor
// shares one with another VM, so sharedbuf_jsc.go makes them: ArrayBuffers
// over memory of Go's, whose typed arrays and Atomics are the engine's own.
//
// A SharedArrayBuffer reaches another Runtime (a worker thread) in a message
// of the message hub (messagehub.go). The message holds the memory of each
// SharedArrayBuffer it carries, a sharedBlockRef, from the call that posts it
// until the Runtime that receives it makes SharedArrayBuffers of its own over
// that memory. Between JavaScript and Go a list of memories is a parcel:
// webmessaging.go's serialization packs the SharedArrayBuffers of a message
// into one, which the native that posts the message takes, and the delivery
// of a message gives JavaScript one to unpack.

// sabParcels holds the parcels that JavaScript and Go hand each other. A
// parcel lives for one call: the one that posts a message, or the one that
// delivers it.
var sabParcels = struct {
	sync.Mutex
	next uint64
	byID map[uint64][]sharedBlockRef
}{byID: map[uint64][]sharedBlockRef{}}

// putSABParcel stores refs as a parcel and returns its id.
func putSABParcel(refs []sharedBlockRef) uint64 {
	sabParcels.Lock()
	defer sabParcels.Unlock()
	sabParcels.next++
	sabParcels.byID[sabParcels.next] = refs
	return sabParcels.next
}

// takeSABParcel removes the parcel id and returns its memories: nil for 0
// and for a parcel already taken.
func takeSABParcel(id uint64) []sharedBlockRef {
	if id == 0 {
		return nil
	}
	sabParcels.Lock()
	defer sabParcels.Unlock()
	refs := sabParcels.byID[id]
	delete(sabParcels.byID, id)
	return refs
}

// parcelArg reads a parcel id from a native's argument.
func parcelArg(args []any, i int) uint64 {
	f, _ := goFuncArg(args, i).(float64)
	if f <= 0 {
		return 0
	}
	return uint64(f)
}

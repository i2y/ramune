//go:build ekuma

package ramune

import "runtime/metrics"

// Ekuma's JavaScript heap is Go's heap. heapTotal is heap objects plus free
// heap memory and heapUsed the objects, the closest of runtime/metrics's
// stable numbers to V8's total_heap_size and used_heap_size. It has no
// separate external memory number.
func (r *Runtime) processHeapNumbers() (total, used, external float64) {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/heap/free:bytes"}}
	metrics.Read(samples)
	objects := float64(samples[0].Value.Uint64())
	return objects + float64(samples[1].Value.Uint64()), objects, 0
}

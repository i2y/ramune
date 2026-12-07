//go:build !ekuma

package ramune

import (
	"sync"

	"github.com/ebitengine/purego"
)

var jscMemoryStatistics struct {
	once sync.Once
	fn   uintptr
}

func (r *Runtime) jscMemoryStatisticsFunction() uintptr {
	jscMemoryStatistics.once.Do(func() {
		jscMemoryStatistics.fn, _ = purego.Dlsym(r.handle, "JSGetMemoryUsageStatistics")
	})
	return jscMemoryStatistics.fn
}

func (r *Runtime) jsNumberProperty(object uintptr, name string) float64 {
	jsName := r.jsStringCreateWithUTF8CString(name)
	defer r.jsStringRelease(jsName)
	value := r.jsObjectGetProperty(r.ctx, object, jsName, nil)
	if value == 0 || !r.jsValueIsNumber(r.ctx, value) {
		return 0
	}
	return r.jsValueToNumber(r.ctx, value, nil)
}

// processHeapNumbers is JSGetMemoryUsageStatistics(ctx), a private export of
// JavaScriptCore on macOS and of libjavascriptcoregtk-4.1 on Linux. Its
// heapCapacity is heapTotal, heapSize heapUsed and extraMemorySize external.
// JavaScriptCore gives no separate total for ArrayBuffer backing stores, so
// arrayBuffers remains zero; their memory is part of extraMemorySize.
func (r *Runtime) processHeapNumbers() (total, used, external float64) {
	fn := r.jscMemoryStatisticsFunction()
	if fn == 0 {
		return 0, 0, 0
	}
	object, _, _ := purego.SyscallN(fn, r.ctx)
	if object == 0 || !r.jsValueIsObject(r.ctx, object) {
		return 0, 0, 0
	}
	return r.jsNumberProperty(object, "heapCapacity"), r.jsNumberProperty(object, "heapSize"), r.jsNumberProperty(object, "extraMemorySize")
}

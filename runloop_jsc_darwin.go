//go:build !ekuma && darwin

package ramune

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var coreFoundation struct {
	once                   sync.Once
	err                    error
	runLoopGetCurrent      func() uintptr
	runLoopRunInMode       func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	nextTimerFireDate      func(rl, mode uintptr) float64
	absoluteTimeGetCurrent func() float64
	sourceCreate           func(allocator uintptr, order int, context *cfRunLoopSourceContext) uintptr
	addSource              func(rl, source, mode uintptr)
	sourceSignal           func(source uintptr)
	sourceInvalidate       func(source uintptr)
	wakeUp                 func(rl uintptr)
	release                func(cf uintptr)
	defaultMode            uintptr
	perform                uintptr // the sources' perform callback, shared by every Runtime
}

// cfRunLoopSourceContext is CFRunLoopSourceContext (version 0).
type cfRunLoopSourceContext struct {
	version         int
	info            uintptr
	retain          uintptr
	release         uintptr
	copyDescription uintptr
	equal           uintptr
	hash            uintptr
	schedule        uintptr
	cancel          uintptr
	perform         uintptr
}

func loadCoreFoundation() error {
	cf := &coreFoundation
	cf.once.Do(func() {
		h, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			cf.err = err
			return
		}
		mode, err := purego.Dlsym(h, "kCFRunLoopDefaultMode")
		if err != nil {
			cf.err = err
			return
		}
		purego.RegisterLibFunc(&cf.runLoopGetCurrent, h, "CFRunLoopGetCurrent")
		purego.RegisterLibFunc(&cf.runLoopRunInMode, h, "CFRunLoopRunInMode")
		purego.RegisterLibFunc(&cf.nextTimerFireDate, h, "CFRunLoopGetNextTimerFireDate")
		purego.RegisterLibFunc(&cf.absoluteTimeGetCurrent, h, "CFAbsoluteTimeGetCurrent")
		purego.RegisterLibFunc(&cf.sourceCreate, h, "CFRunLoopSourceCreate")
		purego.RegisterLibFunc(&cf.addSource, h, "CFRunLoopAddSource")
		purego.RegisterLibFunc(&cf.sourceSignal, h, "CFRunLoopSourceSignal")
		purego.RegisterLibFunc(&cf.sourceInvalidate, h, "CFRunLoopSourceInvalidate")
		purego.RegisterLibFunc(&cf.wakeUp, h, "CFRunLoopWakeUp")
		purego.RegisterLibFunc(&cf.release, h, "CFRelease")
		// kCFRunLoopDefaultMode is a CFStringRef variable: read its value.
		cf.defaultMode = *(*uintptr)(unsafe.Pointer(mode))
		// Handling the signaled source is what makes the engine thread's
		// CFRunLoopRunInMode return; the source itself has nothing to do.
		cf.perform = purego.NewCallback(func(info uintptr) uintptr { return 0 })
	})
	return cf.err
}

// jscRunLoop runs the engine thread's CFRunLoop. A version 0 source wakes the
// thread: a signal stays pending until the run loop handles it, so a wake sent
// just before the thread starts to sleep is not lost.
type jscRunLoop struct {
	runLoopState

	mu     sync.Mutex // guards rl and source against exit while signal uses them
	rl     uintptr
	source uintptr
}

// start sets up the run loop of the calling thread, which must be the engine
// thread.
func (l *jscRunLoop) start() {
	if loadCoreFoundation() != nil {
		return
	}
	cf := &coreFoundation
	ctx := cfRunLoopSourceContext{perform: cf.perform}
	source := cf.sourceCreate(0, 0, &ctx)
	if source == 0 {
		return
	}
	rl := cf.runLoopGetCurrent()
	cf.addSource(rl, source, cf.defaultMode)
	l.mu.Lock()
	l.rl, l.source = rl, source
	l.mu.Unlock()
	l.running = true
}

// stop stops running the run loop before the Runtime releases its context,
// so that no deferred JSC work runs during or after the release.
func (l *jscRunLoop) stop() {
	l.running = false
}

// exit releases the source when the engine thread ends.
func (l *jscRunLoop) exit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.source != 0 {
		coreFoundation.sourceInvalidate(l.source)
		coreFoundation.release(l.source)
		l.rl, l.source = 0, 0
	}
}

// runDue fires the run loop's due timers and sources without waiting.
func (l *jscRunLoop) runDue() {
	cf := &coreFoundation
	for range maxRunLoopPasses {
		cf.runLoopRunInMode(cf.defaultMode, 0, true)
		next := cf.nextTimerFireDate(l.rl, cf.defaultMode)
		if next == 0 || next > cf.absoluteTimeGetCurrent() {
			return
		}
	}
}

// wait runs the run loop until it handles a source, normally the one signal
// signals. Timers fire meanwhile without ending the wait.
func (l *jscRunLoop) wait() {
	// More than CFRunLoop's timer interval limit means no timeout.
	coreFoundation.runLoopRunInMode(coreFoundation.defaultMode, 1e10, true)
}

// signal makes wait return, or the next wait if none is in progress.
func (l *jscRunLoop) signal() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.source != 0 {
		coreFoundation.sourceSignal(l.source)
		coreFoundation.wakeUp(l.rl)
	}
}

//go:build !ekuma && darwin

package ramune

import (
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// JavaScriptCore schedules deferred work on the run loop of the thread that
// created the VM: FinalizationRegistry cleanup and the other DeferredWorkTimer
// tasks, the garbage collector's activity timers and the incremental sweeper.
// On macOS that is the thread's CFRunLoop, and nothing runs it on a Runtime's
// engine thread but Ramune.

var coreFoundation struct {
	once                   sync.Once
	err                    error
	runLoopGetCurrent      func() uintptr
	runLoopRunInMode       func(mode uintptr, seconds float64, returnAfterSourceHandled bool) int32
	nextTimerFireDate      func(rl, mode uintptr) float64
	absoluteTimeGetCurrent func() float64
	defaultMode            uintptr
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
		// kCFRunLoopDefaultMode is a CFStringRef variable: read its value.
		cf.defaultMode = *(*uintptr)(unsafe.Pointer(mode))
	})
	return cf.err
}

// jscRunLoop runs the engine thread's CFRunLoop between the operations the
// engine goroutine executes. A waker goroutine owns the timer that says when
// the run loop is due, and sends a task through callCh then, so the engine
// goroutine's select has no timer in it: a timer there would cost each
// dispatch a few hundred nanoseconds.
type jscRunLoop struct {
	// Used only on the engine goroutine.
	rl       uintptr   // 0 when the run loop is not run
	lastPump time.Time // end of the last run
	cfNext   time.Time // the run loop's next timer after the last run; zero if none
	dirty    bool      // operations ran since the last run
	woke     bool      // the operation that just ran was the waker's task
	task     func()

	// Shared with the waker goroutine.
	wakeAt atomic.Int64  // UnixNano when the engine wants a run; 0 for none
	kick   chan struct{} // wakeAt moved earlier
}

// runLoopPumpInterval bounds how long a timer that an operation scheduled
// waits for the run loop, and how often the run loop runs while the engine
// thread is busy.
const runLoopPumpInterval = 4 * time.Millisecond

// maxRunLoopPasses bounds the passes of one run, in case timers keep coming
// due while they fire.
const maxRunLoopPasses = 16

// start binds the run loop of the calling thread, which must be the engine
// thread, and starts the waker goroutine.
func (l *jscRunLoop) start(callCh chan<- func(), stopCh <-chan struct{}) {
	if loadCoreFoundation() != nil {
		return
	}
	l.rl = coreFoundation.runLoopGetCurrent()
	l.kick = make(chan struct{}, 1)
	l.task = l.onWake
	go l.waker(callCh, stopCh)
	l.lastPump = time.Now()
	l.afterWork() // the Runtime's initialization ran JavaScript
}

// stop ends the run loop's use before the Runtime releases its context, so
// that no deferred JSC work runs during or after the release.
func (l *jscRunLoop) stop() {
	l.rl = 0
}

// afterWork records that an operation ran and asks for a run at most
// runLoopPumpInterval after the last one.
func (l *jscRunLoop) afterWork() {
	if l.rl == 0 {
		return
	}
	if l.woke {
		l.woke = false
		return
	}
	l.dirty = true
	l.requestWake()
}

// onWake is the waker's task: it runs the run loop if it is due.
func (l *jscRunLoop) onWake() {
	if l.rl == 0 {
		return
	}
	l.woke = true
	now := time.Now()
	if (l.dirty && !now.Before(l.lastPump.Add(runLoopPumpInterval))) ||
		(!l.cfNext.IsZero() && !now.Before(l.cfNext)) {
		l.pump()
	}
	l.requestWake()
}

// requestWake makes the waker fire by the next time the run loop is due,
// unless it is already set to fire by then.
func (l *jscRunLoop) requestWake() {
	var want time.Time
	if l.dirty {
		want = l.lastPump.Add(runLoopPumpInterval)
	}
	if !l.cfNext.IsZero() && (want.IsZero() || l.cfNext.Before(want)) {
		want = l.cfNext
	}
	if want.IsZero() {
		return
	}
	w := want.UnixNano()
	for {
		prev := l.wakeAt.Load()
		if prev != 0 && prev <= w {
			return
		}
		if l.wakeAt.CompareAndSwap(prev, w) {
			break
		}
	}
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// waker sends the task through callCh when wakeAt passes.
func (l *jscRunLoop) waker(callCh chan<- func(), stopCh <-chan struct{}) {
	t := time.NewTimer(time.Hour)
	t.Stop()
	for {
		at := l.wakeAt.Load()
		var fire <-chan time.Time
		if at != 0 {
			t.Reset(time.Until(time.Unix(0, at)))
			fire = t.C
		}
		select {
		case <-l.kick:
			t.Stop()
		case <-fire:
			if !l.wakeAt.CompareAndSwap(at, 0) {
				continue // moved earlier meanwhile
			}
			select {
			case callCh <- l.task:
			case <-stopCh:
				return
			}
		case <-stopCh:
			t.Stop()
			return
		}
	}
}

// pump fires the run loop's due timers and sources without waiting, and
// records when its next timer fires.
func (l *jscRunLoop) pump() {
	cf := &coreFoundation
	l.cfNext = time.Time{}
	for range maxRunLoopPasses {
		cf.runLoopRunInMode(cf.defaultMode, 0, true)
		next := cf.nextTimerFireDate(l.rl, cf.defaultMode)
		if next == 0 {
			break
		}
		if d := next - cf.absoluteTimeGetCurrent(); d > 0 {
			// JSC parks idle timers about a decade ahead.
			l.cfNext = time.Now().Add(min(time.Duration(d*float64(time.Second)), 24*time.Hour))
			break
		}
	}
	l.lastPump = time.Now()
	l.dirty = false
}

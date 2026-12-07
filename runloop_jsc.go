//go:build !ekuma

package ramune

import (
	"sync/atomic"
	"time"
)

// JavaScriptCore schedules deferred work on the native run loop of the thread
// that created the VM: FinalizationRegistry cleanup and the other
// DeferredWorkTimer tasks, and the incremental sweeper. (Its collection
// timers are off: see idleCollectMinDelay.) Its collector thread can arm
// those timers from another thread.
// runloop_jsc_darwin.go runs the CFRunLoop, runloop_jsc_linux.go the
// thread-default GLib main context.
//
// While operations keep coming, the engine thread waits for the next one on
// callCh, as without a run loop, and a waker goroutine has it run the run
// loop's due work every runLoopInterval. Once a whole interval passes without
// an operation, the thread sleeps in the run loop instead, so that timers armed
// from any thread fire on time, and whoever sends an operation to callCh then
// wakes the run loop. Waking a run loop costs more than waking a goroutine, so
// only the first operation after an idle interval pays for it.

// runLoopInterval bounds how long the run loop's due work waits while the
// engine thread is active, and is how long it must be idle to sleep in the run
// loop.
const runLoopInterval = 4 * time.Millisecond

// maxRunLoopPasses bounds the passes of one run of due work, in case work keeps
// coming due while it runs.
const maxRunLoopPasses = 16

// JavaScriptCore's collection timers, which ask for a collection some time
// after a program allocated so that its garbage goes once it stops, are off
// (jscLoadedLocked). The engine thread does their job itself: once it has
// been idle for idleCollectDelay after operations ran, it runs a full
// collection (onWake).
//
// The delay is idleCollectMinDelay, or idleCollectDelayFactor times the
// thread's last idle collection if that is longer, so that idle collections
// take at most about 5% of the thread's time, the share JavaScriptCore allows
// its timers' collections (collectionTimerMaxPercentCPU).
const (
	idleCollectMinDelay    = time.Second
	idleCollectDelayFactor = 20
)

// runLoopState is the part of jscRunLoop that does not depend on the platform.
type runLoopState struct {
	sleeping atomic.Bool // the engine thread is in, or about to enter, wait

	// Used only on the engine thread.
	running      bool          // start succeeded and stop was not called
	nativeIdle   bool          // an interval passed without operations: sleep in the run loop when idle
	busy         bool          // operations ran since the waker's last task
	woke         bool          // the operation that just ran was the waker's task
	lastRun      time.Time     // when the run loop last ran
	task         func()        // the waker's task, onWake
	dirty        bool          // operations ran since the last idle collection
	idleSince    time.Time     // when nativeIdle was last set
	collectDelay time.Duration // how long the thread must be idle before it collects
	collect      func()        // runs a collection on the engine thread

	// Shared with the waker goroutine.
	wakeAt atomic.Int64  // UnixNano when the waker sends its task; 0 for none
	kick   chan struct{} // wakeAt moved earlier
}

// startWaker starts the waker goroutine. The engine thread calls it after
// start, before it receives from callCh. collect runs a collection on the
// engine thread once it has been idle for a while.
func (l *jscRunLoop) startWaker(callCh chan<- func(), stopCh <-chan struct{}, collect func()) {
	if !l.running {
		return
	}
	l.kick = make(chan struct{}, 1)
	l.task = l.onWake
	l.collect = collect
	l.collectDelay = idleCollectMinDelay
	l.dirty = true // setting up the Runtime allocated
	l.lastRun = time.Now()
	go l.waker(callCh, stopCh)
	l.requestWake(l.lastRun.Add(runLoopInterval))
}

// afterWork records that an operation ran on the engine thread.
func (l *jscRunLoop) afterWork() {
	if !l.running {
		return
	}
	if l.woke {
		l.woke = false
		return
	}
	l.busy = true
	l.dirty = true
	if l.nativeIdle {
		l.nativeIdle = false
		l.requestWake(l.lastRun.Add(runLoopInterval))
	}
}

// onWake is the waker's task. It runs the run loop's due work, and lets the
// engine thread sleep in the run loop if no operation ran since the last task.
// Once the thread has slept there for collectDelay, with operations run since
// its last idle collection, it collects.
func (l *jscRunLoop) onWake() {
	if !l.running {
		return
	}
	l.woke = true
	l.runDue()
	l.lastRun = time.Now()
	switch {
	case l.busy:
		l.busy = false
		l.requestWake(l.lastRun.Add(runLoopInterval))
	case !l.nativeIdle:
		l.nativeIdle = true
		l.idleSince = l.lastRun
		if l.dirty {
			l.requestWake(l.idleSince.Add(l.collectDelay))
		}
	case l.dirty:
		if at := l.idleSince.Add(l.collectDelay); l.lastRun.Before(at) {
			l.requestWake(at)
			return
		}
		l.dirty = false
		start := time.Now()
		l.collect()
		l.collectDelay = max(idleCollectMinDelay, idleCollectDelayFactor*time.Since(start))
	}
}

// idleWait waits in the run loop for the next operation. It reports false if
// the engine thread should wait on callCh instead.
func (l *jscRunLoop) idleWait(callCh <-chan func(), stopCh <-chan struct{}) (fn func(), stopped, ok bool) {
	if !l.running || !l.nativeIdle {
		return nil, false, false
	}
	// A sender that sends after this store sees it and wakes the run loop; one
	// that sent before leaves an operation that the receive below finds.
	l.sleeping.Store(true)
	select {
	case fn := <-callCh:
		l.sleeping.Store(false)
		return fn, false, true
	case <-stopCh:
		l.sleeping.Store(false)
		return nil, true, true
	default:
	}
	l.wait()
	l.sleeping.Store(false)
	l.lastRun = time.Now()
	return nil, false, true
}

// wake makes the engine thread return from the run loop if it sleeps there.
// It is called after an operation is sent to callCh, from any goroutine.
func (l *jscRunLoop) wake() {
	if l.sleeping.Load() {
		l.signal()
	}
}

// requestWake makes the waker send its task at t, unless it is set to send it
// earlier.
func (l *jscRunLoop) requestWake(t time.Time) {
	w := t.UnixNano()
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
				l.wake()
			case <-stopCh:
				return
			}
		case <-stopCh:
			t.Stop()
			return
		}
	}
}

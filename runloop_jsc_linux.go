//go:build !ekuma && linux

package ramune

import (
	"sync"

	"github.com/ebitengine/purego"
)

var glibMainLoop struct {
	once              sync.Once
	err               error
	contextNew        func() uintptr
	pushThreadDefault func(ctx uintptr)
	popThreadDefault  func(ctx uintptr)
	iteration         func(ctx uintptr, mayBlock int32) int32
	wakeup            func(ctx uintptr)
	unref             func(ctx uintptr)
}

func loadGLibMainLoop() error {
	g := &glibMainLoop
	g.once.Do(func() {
		h, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			g.err = err
			return
		}
		purego.RegisterLibFunc(&g.contextNew, h, "g_main_context_new")
		purego.RegisterLibFunc(&g.pushThreadDefault, h, "g_main_context_push_thread_default")
		purego.RegisterLibFunc(&g.popThreadDefault, h, "g_main_context_pop_thread_default")
		purego.RegisterLibFunc(&g.iteration, h, "g_main_context_iteration")
		purego.RegisterLibFunc(&g.wakeup, h, "g_main_context_wakeup")
		purego.RegisterLibFunc(&g.unref, h, "g_main_context_unref")
	})
	return g.err
}

// jscRunLoop runs a GLib main context that the engine thread makes its
// thread-default context before the VM exists, so that WebKit's run loop for
// the thread, which the VM schedules its timers on, uses it.
// g_main_context_wakeup stays pending until the context next polls, so a wake
// sent just before the thread starts to sleep is not lost.
type jscRunLoop struct {
	runLoopState

	mu  sync.Mutex // guards ctx against exit while signal uses it
	ctx uintptr
}

// start sets up the main context of the calling thread, which must be the
// engine thread, before the Runtime creates its VM.
func (l *jscRunLoop) start() {
	if loadGLibMainLoop() != nil {
		return
	}
	ctx := glibMainLoop.contextNew()
	if ctx == 0 {
		return
	}
	glibMainLoop.pushThreadDefault(ctx)
	l.mu.Lock()
	l.ctx = ctx
	l.mu.Unlock()
	l.running = true
}

// stop stops running the main context before the Runtime releases its
// context, so that no deferred JSC work runs during or after the release.
func (l *jscRunLoop) stop() {
	l.running = false
}

// exit releases the main context when the engine thread ends.
func (l *jscRunLoop) exit() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx != 0 {
		glibMainLoop.popThreadDefault(l.ctx)
		glibMainLoop.unref(l.ctx)
		l.ctx = 0
	}
}

// runDue dispatches the main context's ready sources without waiting.
func (l *jscRunLoop) runDue() {
	for range maxRunLoopPasses {
		if glibMainLoop.iteration(l.ctx, 0) == 0 {
			return
		}
	}
}

// wait polls the main context until a source is ready or signal wakes it, and
// dispatches what is ready.
func (l *jscRunLoop) wait() {
	glibMainLoop.iteration(l.ctx, 1)
}

// signal makes wait return, or the next wait if none is in progress.
func (l *jscRunLoop) signal() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx != 0 {
		glibMainLoop.wakeup(l.ctx)
	}
}

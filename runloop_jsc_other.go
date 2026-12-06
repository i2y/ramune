//go:build !ekuma && !darwin

package ramune

// jscRunLoop does nothing here: JavaScriptCore on Linux schedules its deferred
// work (FinalizationRegistry cleanup, the garbage collector's timers) on a
// GLib main context, which Ramune does not run yet.
type jscRunLoop struct{}

func (l *jscRunLoop) start(callCh chan<- func(), stopCh <-chan struct{}) {}
func (l *jscRunLoop) stop()                                              {}
func (l *jscRunLoop) afterWork()                                         {}

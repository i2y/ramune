//go:build !jsc

package ramune

import (
	"context"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

// realmScript is a script of the runtime that installs something in a
// realm: its source evaluates to a function, which install calls with its
// arguments. The source is parsed once per process.
type realmScript struct {
	name   string // the script's name in Ekuma's traces
	source string
	what   string // what the script installs, for errors

	once    sync.Once
	unbound *ekuma.UnboundScript
	err     error
}

// install runs the script in realm. Must be called on the engine goroutine.
func (s *realmScript) install(r *Runtime, realm *ekuma.Realm, args ...any) error {
	s.once.Do(func() {
		// Not under this Runtime's context: the result, or the error, is
		// kept for every Runtime of the process.
		s.unbound, s.err = ekuma.ParseUnboundScript(context.Background(), s.name, s.source)
	})
	if s.err != nil {
		return r.jsError("Parse "+s.what, s.err)
	}
	ctx, leave := r.entry()
	defer leave()
	install, err := realm.BindScript(s.unbound).Evaluate(ctx)
	if err != nil {
		return r.jsError("Install "+s.what, err)
	}
	if _, err := install.Invoke(ctx, args...); err != nil {
		return r.jsError("Install "+s.what, err)
	}
	return nil
}

// installRealmBuiltins installs the runtime's changes to the built-ins of
// realm: V8's stack trace API, then Object.assign. With exposeHooks (the
// realm of the Runtime), the runtime's own JavaScript gets the stack trace
// hooks. Must be called on the engine goroutine, before any other script
// runs in realm.
func (r *Runtime) installRealmBuiltins(realm *ekuma.Realm, exposeHooks bool) error {
	if err := stackTraceScript.install(r, realm, exposeHooks); err != nil {
		return err
	}
	return objectAssignScript.install(r, realm)
}

//go:build ekuma

package ramune

import (
	"context"
	"sync"

	"github.com/hajimehoshi/ekuma"
)

var nodeModuleScripts = struct {
	sync.Mutex
	scripts map[string]*ekuma.UnboundScript
	errs    map[string]error
}{scripts: map[string]*ekuma.UnboundScript{}, errs: map[string]error{}}

// compileNodeModuleLocked evaluates a Node module wrapper and returns the
// function object. The immutable parse is process-wide; each runtime binds it
// to its own VM.
func (r *Runtime) compileNodeModuleLocked(id string) (*Value, error) {
	src, err := nodeModuleWrapper(id)
	if err != nil {
		return nil, err
	}
	nodeModuleScripts.Lock()
	unbound, ok := nodeModuleScripts.scripts[id]
	if !ok {
		if err, failed := nodeModuleScripts.errs[id]; failed {
			nodeModuleScripts.Unlock()
			return nil, err
		}
		// Not under this Runtime's context: the result, or the error, is
		// kept for every Runtime of the process.
		unbound, err = ekuma.ParseUnboundScript(context.Background(), nodeModuleScriptName(id), src)
		if err != nil {
			nodeModuleScripts.errs[id] = err
			nodeModuleScripts.Unlock()
			return nil, err
		}
		nodeModuleScripts.scripts[id] = unbound
	}
	nodeModuleScripts.Unlock()
	ctx, leave := r.entry()
	defer leave()
	v, err := r.vm.BindScript(unbound).Evaluate(ctx)
	if err != nil {
		return nil, r.jsError("node module "+id, err)
	}
	return r.wrapValue(v), nil
}

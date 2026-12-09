//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"fmt"

	"github.com/hajimehoshi/ekuma"
)

// vmManager manages the realms of the vm module's contexts.
// All methods are called on the engine goroutine (no mutex needed).
type vmManager struct {
	contexts map[int]*ekuma.Realm // context ID -> realm
	nextID   int
}

func newVMManager() *vmManager {
	return &vmManager{
		contexts: make(map[int]*ekuma.Realm),
		nextID:   1,
	}
}

// installVM sets up the vm module (createContext, runInContext, Script).
// Each context is a realm of the Runtime's VM: a global object with its own
// built-ins.
func (r *Runtime) installVM() error {
	mgr := newVMManager()
	r.vmMgr = mgr

	if err := r.registerFuncLocked("__go_vm_create_context", func(args []any) (any, error) {
		realm := r.vm.NewRealm()
		if err := r.installRealmBuiltins(realm, false); err != nil {
			return nil, err
		}
		id := mgr.nextID
		mgr.nextID++
		mgr.contexts[id] = realm
		return float64(id), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_vm_run_in_context", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("vm.runInContext: code and contextId required")
		}
		code, _ := args[0].(string)
		ctxID, _ := args[1].(float64)
		realm, ok := mgr.contexts[int(ctxID)]
		if !ok {
			return nil, fmt.Errorf("vm.runInContext: invalid context %d", int(ctxID))
		}
		ctx, leave := r.entry()
		defer leave()
		script, err := realm.ParseScript(ctx, userScriptName, code)
		if err != nil {
			return nil, &JSError{Context: "vm.runInContext", Message: err.Error()}
		}
		result, err := script.Evaluate(ctx)
		if err != nil {
			var se *ekuma.ScriptError
			if errors.As(err, &se) {
				return nil, &JSError{Context: "vm.runInContext", Message: r.toGoString(se.Value)}
			}
			return nil, err
		}
		return r.vmResult(result), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_vm_close_context", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("vm: contextId required")
		}
		ctxID, _ := args[0].(float64)
		delete(mgr.contexts, int(ctxID))
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(vmJSSource())
}

// vmResult converts the result of runInContext to what vmJSSource expects,
// as the JavaScriptCore backend does: a boolean, number or string as it is,
// an object as its JSON, and anything else as nil.
func (r *Runtime) vmResult(v ekuma.Value) any {
	switch v.Type() {
	case ekuma.TypeBoolean:
		return v.Bool()
	case ekuma.TypeNumber:
		return v.Float()
	case ekuma.TypeString:
		return v.String()
	case ekuma.TypeObject, ekuma.TypeFunction:
		s, err := r.builtins.jsonStringify.Invoke(context.Background(), v)
		if err != nil {
			return ""
		}
		return r.toGoString(s)
	default:
		return nil
	}
}

//go:build !jsc

package ramune

// EvalFloat64 evaluates JS code and returns the result as float64.
func (cc *CallbackContext) EvalFloat64(code string) (float64, error) {
	result, err := cc.rt.evalUserScriptLocked(code, "CallbackEval")
	if err != nil {
		return 0, err
	}
	return cc.rt.toNumber(result), nil
}

// EvalString evaluates JS code and returns the result as string.
func (cc *CallbackContext) EvalString(code string) (string, error) {
	result, err := cc.rt.evalUserScriptLocked(code, "CallbackEval")
	if err != nil {
		return "", err
	}
	return cc.rt.toGoString(result), nil
}

// EvalBool evaluates JS code and returns the result as bool.
func (cc *CallbackContext) EvalBool(code string) (bool, error) {
	result, err := cc.rt.evalUserScriptLocked(code, "CallbackEval")
	if err != nil {
		return false, err
	}
	return result.Truthy(), nil
}

// Eval evaluates JS code and returns the result as any (Go value).
func (cc *CallbackContext) Eval(code string) (any, error) {
	result, err := cc.rt.evalUserScriptLocked(code, "CallbackEval")
	if err != nil {
		return nil, err
	}
	return cc.rt.jsToGo(result)
}

// Exec executes JavaScript code, discarding the result.
func (cc *CallbackContext) Exec(code string) error {
	_, err := cc.rt.evalUserScriptLocked(code, "CallbackExec")
	return err
}

// GetProperty reads a property from the global object.
func (cc *CallbackContext) GetProperty(name string) (any, error) {
	ctx, leave := cc.rt.entry()
	defer leave()
	val, err := cc.rt.vm.Global().Get(ctx, name)
	if err != nil {
		return nil, nil
	}
	return cc.rt.jsToGo(val)
}

// SetProperty sets a property on the global object.
func (cc *CallbackContext) SetProperty(name string, value any) error {
	jsVal, err := cc.rt.goToJS(value)
	if err != nil {
		return err
	}
	ctx, leave := cc.rt.entry()
	defer leave()
	if err := cc.rt.vm.Global().Set(ctx, name, jsVal); err != nil {
		return cc.rt.jsError("SetProperty", err)
	}
	return nil
}

// RegisterFuncWithContext registers a Go function that receives a CallbackContext,
// allowing access to the runtime from within the callback without deadlocking.
func (r *Runtime) RegisterFuncWithContext(name string, fn GoFuncWithContext) error {
	cc := &CallbackContext{rt: r}
	return r.RegisterFunc(name, func(args []any) (any, error) {
		return fn(cc, args)
	})
}

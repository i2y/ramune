//go:build !ekuma

package ramune

// compileNodeModuleLocked evaluates a Node module wrapper and returns the
// function object. JSC has no process-wide compile cache in its C API.
func (r *Runtime) compileNodeModuleLocked(id string) (*Value, error) {
	src, err := nodeModuleWrapper(id)
	if err != nil {
		return nil, err
	}
	ptr, err := r.evalScriptURLLocked(src, nodeModuleScriptName(id), "node module "+id)
	if err != nil {
		return nil, err
	}
	return r.newValue(ptr), nil
}

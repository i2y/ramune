package ramune

import "errors"

// ownedValue is the result of a native (GoFunc) that gives JavaScript a
// Value the native made: goToJS converts the Value and closes it, since
// JavaScript holds the value from then on.
type ownedValue struct{ *Value }

// goCompileFunctionFunc returns __go_compile_function(code, name), which
// compiles code, a function expression, as a script named name, the
// location stack traces show for the function's frames, and returns the
// function; or null when code does not compile, which the caller then
// compiles another way, to throw its SyntaxError.
func (r *Runtime) goCompileFunctionFunc() GoFunc {
	return func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, errors.New("compileFunction: code and name required")
		}
		code, _ := args[0].(string)
		name, _ := args[1].(string)
		fn, err := r.evalNamedLocked(code, name)
		if err != nil {
			return nil, nil
		}
		return ownedValue{fn}, nil
	}
}

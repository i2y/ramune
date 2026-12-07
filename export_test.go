package ramune

// ExecNamed runs code as a script named name, which stack traces show as its
// location, as a page shows the URL of a script element. It is for the tests
// of package ramune_test (the WPT runner), and exists only in tests.
func ExecNamed(r *Runtime, code, name string) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	err := ErrAlreadyClosed
	r.dispatch(func() {
		var v *Value
		v, err = r.evalNamedLocked(code, name)
		if v != nil {
			v.Close()
		}
	})
	return err
}

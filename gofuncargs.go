package ramune

// The arguments of a GoFunc that the runtime's own JavaScript calls, by
// position: one that is missing, or of another type, reads as the zero value.

// goFuncArg is the i-th argument, or nil (undefined) when there is none.
func goFuncArg(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}

func goFuncStringArg(args []any, i int) string {
	s, _ := goFuncArg(args, i).(string)
	return s
}

func goFuncIntArg(args []any, i int) int {
	if f, ok := goFuncArg(args, i).(float64); ok {
		return int(f)
	}
	return 0
}

func goFuncBytesArg(args []any, i int) []byte {
	b, _ := goFuncArg(args, i).([]byte)
	return b
}

func goFuncBoolArg(args []any, i int) bool {
	b, _ := goFuncArg(args, i).(bool)
	return b
}

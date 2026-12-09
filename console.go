package ramune

import (
	"fmt"
	"io"
	"strings"

	"github.com/i2y/ramune/internal/nodecolor"
	"github.com/i2y/ramune/internal/nodeconst"
)

// installConsole registers the Console Standard namespace backed by the
// Runtime's stdout/stderr writers. Called unconditionally during Runtime
// initialization (before NodeCompat).
func (r *Runtime) installConsole() error {
	if err := r.registerFuncLocked("__go_stdout", r.printFunc(r.stdout)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_stderr", r.printFunc(r.stderr)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_stdout_raw", r.rawWriteFunc(r.stdout)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_stderr_raw", r.rawWriteFunc(r.stderr)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_tty_isatty", goTTYIsatty); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_console_should_color", func(args []any) (any, error) {
		if len(args) == 0 {
			return false, nil
		}
		fd, ok := args[0].(float64)
		if !ok {
			return false, nil
		}
		return nodecolor.ShouldColorizeFD(int(fd)), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_console_now", func(args []any) (any, error) {
		return monotonicMilliseconds(), nil
	}); err != nil {
		return err
	}
	// The platform's constants of Node's os, fs and uv bindings, by part
	// (internal/nodeconst), which the shim captures.
	if err := r.registerFuncLocked("__go_node_constants", func(args []any) (any, error) {
		var part string
		if len(args) > 0 {
			part, _ = args[0].(string)
		}
		text, ok := nodeconst.JSON(part)
		if !ok {
			return nil, fmt.Errorf("no Node constants %q", part)
		}
		return text, nil
	}); err != nil {
		return err
	}
	if err := r.installConsoleHooksLocked(); err != nil {
		return err
	}
	if err := r.execLocked(inspectShimsJS); err != nil {
		return fmt.Errorf("install inspect shims: %w", err)
	}
	// Node's inspect module is intentionally not evaluated here. The shim
	// evaluates it through the backend loader the first time inspection is needed.
	if err := r.execLocked(consoleRuntimeJS); err != nil {
		return fmt.Errorf("install console: %w", err)
	}
	return nil
}

func (r *Runtime) printFunc(w io.Writer) GoFunc {
	return func(args []any) (any, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			parts[i] = fmt.Sprint(a)
		}
		fmt.Fprintln(w, strings.Join(parts, " "))
		return nil, nil
	}
}

func (r *Runtime) rawWriteFunc(w io.Writer) GoFunc {
	return func(args []any) (any, error) {
		if len(args) > 0 {
			switch data := args[0].(type) {
			case string:
				_, _ = io.WriteString(w, data)
			case []byte:
				_, _ = w.Write(data)
			default:
				fmt.Fprint(w, args[0])
			}
		}
		return true, nil
	}
}

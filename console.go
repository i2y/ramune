package ramune

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"golang.org/x/term"

	"github.com/i2y/ramune/internal/nodecolor"
	"github.com/i2y/ramune/internal/nodeconst"
)

// stdioTerminal returns the descriptor of the terminal that the Runtime's
// standard output (fd 1) or standard error (fd 2) writes to, or -1 when its
// writer is not a terminal. Only a file can be one: output that WithStdout
// or WithStderr captures in another writer, or a worker's, which goes to its
// parent, is never a terminal, whatever the process's own descriptors are.
func (r *Runtime) stdioTerminal(fd int) int {
	var w io.Writer
	switch fd {
	case 1:
		w = r.stdout
	case 2:
		w = r.stderr
	default:
		return -1
	}
	f, ok := w.(*os.File)
	if !ok || f == nil {
		return -1
	}
	tfd := -1
	if runtime.GOOS == "windows" {
		// A Windows file's SyscallConn gives a handle, and the tty natives
		// take the descriptors of the process's own output.
		switch f {
		case os.Stdout:
			tfd = 1
		case os.Stderr:
			tfd = 2
		}
	} else if rc, err := f.SyscallConn(); err == nil {
		// SyscallConn, not Fd, which would make a nonblocking file
		// blocking.
		rc.Control(func(d uintptr) { tfd = int(d) })
	}
	if tfd >= 0 && term.IsTerminal(tfd) {
		return tfd
	}
	return -1
}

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
	// __go_stdio_tty(fd) is the terminal the Runtime's standard output (1)
	// or standard error (2) writes to (stdioTerminal), or -1.
	if err := r.registerFuncLocked("__go_stdio_tty", func(args []any) (any, error) {
		fd, _ := goFuncArg(args, 0).(float64)
		return float64(r.stdioTerminal(int(fd))), nil
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_console_should_color", func(args []any) (any, error) {
		fd, ok := goFuncArg(args, 0).(float64)
		if !ok {
			return false, nil
		}
		return nodecolor.ShouldColorize(nodecolor.ProcessEnvironment(), r.stdioTerminal(int(fd)) >= 0), nil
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

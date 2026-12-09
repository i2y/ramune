package ramune

import (
	"context"
	"fmt"
	"strings"

	"github.com/i2y/ramune/internal/namedscript"
)

func init() {
	namedscript.Exec = func(rt any, name, script string, source *namedscript.Source) error {
		r, err := namedscriptRuntime(rt)
		if err != nil {
			return err
		}
		return r.execNamed(name, script, source)
	}
	namedscript.ExecInternal = func(rt any, name, script string) error {
		r, err := namedscriptRuntime(rt)
		if err != nil {
			return err
		}
		return r.execInternal(name, script)
	}
	namedscript.EvalAsyncInternal = func(ctx context.Context, rt any, name, code string) error {
		r, err := namedscriptRuntime(rt)
		if err != nil {
			return err
		}
		run := func(script string) error { return r.execInternal(name, script) }
		v, err := r.evalAsync(ctx, code, "EvalAsyncWithContext", run)
		if v != nil {
			v.Close()
		}
		return err
	}
}

func namedscriptRuntime(rt any) (*Runtime, error) {
	r, ok := rt.(*Runtime)
	if !ok {
		return nil, fmt.Errorf("ramune: namedscript: %T is not a *ramune.Runtime", rt)
	}
	return r, nil
}

// execInternal runs code of the runtime's own as a script named name,
// namedscript.Internal or Dispatcher, as Exec runs an embedder's.
func (r *Runtime) execInternal(name, code string) error {
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	err := ErrAlreadyClosed
	r.dispatch(func() {
		err = r.execInternalLocked(code, name)
	})
	return err
}

// execNamed runs script as a script named name, whose code was made from
// source (namedscript.Exec). The source map store keeps how, for the
// script's frames to show the source's positions.
func (r *Runtime) execNamed(name, script string, source *namedscript.Source) error {
	if name == "" {
		return r.Exec(script)
	}
	if r.closed.Load() {
		return ErrAlreadyClosed
	}
	if source != nil && codeAt(script, source.Code, source.Column) {
		var transform func() (string, *positionMap)
		if again := source.Transform; again != nil {
			text := source.Text
			transform = func() (string, *positionMap) {
				code, sourceMap := again()
				if code == "" {
					return "", nil
				}
				return code, newPositionMap(text, code, sourceMap, nil)
			}
		}
		r.sourceMaps.register(name, source.Text, source.Code, source.Column, transform)
	}
	err := ErrAlreadyClosed
	r.dispatch(func() {
		err = r.execNamedLocked(script, name)
	})
	return err
}

// codeAt reports whether script has code at column of its first line,
// after text of ASCII characters only, so that the column counts the
// columns before the code on the line.
func codeAt(script, code string, column int) bool {
	if column < 0 || column > len(script) || !strings.HasPrefix(script[column:], code) {
		return false
	}
	for i := 0; i < column; i++ {
		if c := script[i]; c == '\n' || c == '\r' || c >= 0x80 {
			return false
		}
	}
	return true
}

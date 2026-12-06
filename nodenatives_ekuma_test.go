//go:build ekuma

package ramune

import (
	"context"
	"fmt"
	"testing"

	"github.com/hajimehoshi/ekuma"
)

// TestNodeNativesRejectWrongArguments calls each Go native with too few
// arguments and with values of the wrong types, negative lengths included:
// each call must throw, never panic.
func TestNodeNativesRejectWrongArguments(t *testing.T) {
	r, err := New()
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	// Every native takes a Uint8Array or a string first, so plain objects
	// and numbers are wrong everywhere.
	obj := map[string]any{}
	calls := [][]any{
		nil,
		{obj, obj, obj, obj, obj, obj},
		{obj, -1, 1, 2, -5, 1},
		{1, 2, 3, 4, 5, 6},
	}
	var problems []string
	r.dispatch(func() {
		for name, v := range r.nodeNativeFuncs() {
			fn, ok := v.(ekuma.Value)
			if !ok {
				continue // kStringMaxLength
			}
			for _, args := range calls {
				func() {
					defer func() {
						if p := recover(); p != nil {
							problems = append(problems, fmt.Sprintf("%s%v panicked: %v", name, args, p))
						}
					}()
					if _, err := fn.Invoke(context.Background(), args...); err == nil {
						problems = append(problems, fmt.Sprintf("%s%v did not throw", name, args))
					}
				}()
			}
		}
	})
	for _, p := range problems {
		t.Error(p)
	}
}

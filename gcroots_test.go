package ramune_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

// The JS values Go creates for a call must stay alive while the next one is
// converted. JSC's garbage collector does not see Go memory, and converting
// a large map allocates enough to collect an earlier argument, which then
// arrived as some other value or crashed the process.
func TestCallArgumentsSurviveCollection(t *testing.T) {
	r := newOrSkip(t)
	defer r.Close()

	big := map[string]any{}
	for i := 0; i < 20000; i++ {
		big[fmt.Sprintf("k%d", i)] = strings.Repeat("v", 20)
	}
	const describe = `(function(a, b) { return typeof a + ':' + (typeof a === 'string' ? a.length : String(a)); })`
	fn, err := r.Eval(describe)
	if err != nil {
		t.Fatal(err)
	}
	defer fn.Close()
	var jf *ramune.JSFunc
	if err := r.RegisterFunc("capture", func(args []any) (any, error) {
		jf, _ = args[0].(*ramune.JSFunc)
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Exec(`capture(` + describe + `)`); err != nil {
		t.Fatal(err)
	}
	if jf == nil {
		t.Fatal("no JSFunc")
	}
	defer jf.Close()

	for i := 0; i < 20; i++ {
		first := strings.Repeat("x", 100+i)
		want := fmt.Sprintf("string:%d", len(first))

		v, err := fn.Call(first, big)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := v.GoString()
		v.Close()
		if got != want {
			t.Fatalf("Value.Call: first argument arrived as %q, want %q", got, want)
		}

		res, err := jf.Call(first, big)
		if err != nil {
			t.Fatal(err)
		}
		if res != want {
			t.Fatalf("JSFunc.Call: first argument arrived as %v, want %q", res, want)
		}

		arr, err := r.NewArray(first, big)
		if err != nil {
			t.Fatal(err)
		}
		item := arr.Index(0)
		if s, _ := item.GoString(); s != first {
			t.Fatalf("NewArray: item 0 is %.20q, want %.20q", s, first)
		}
		item.Close()
		arr.Close()

		obj, err := r.NewObject(map[string]any{"a": first, "b": big, "c": big})
		if err != nil {
			t.Fatal(err)
		}
		a := obj.Attr("a")
		if s, _ := a.GoString(); s != first {
			t.Fatalf("NewObject: a is %.20q, want %.20q", s, first)
		}
		a.Close()
		obj.Close()
	}
}

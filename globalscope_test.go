package ramune_test

import (
	"testing"

	"github.com/i2y/ramune"
)

// ECMA-429 §5.2 requires self and navigator.userAgent, and §7 recommends a
// user agent of a single product token without a version.
func TestGlobalScopeSelfAndUserAgent(t *testing.T) {
	configs := []struct {
		name string
		opts []ramune.Option
	}{
		{"NodeCompat", []ramune.Option{ramune.NodeCompat()}},
		{"WithWinterTC", []ramune.Option{ramune.WithWinterTC()}},
	}
	for _, c := range configs {
		t.Run(c.name, func(t *testing.T) {
			r, err := ramune.New(c.opts...)
			if err != nil {
				t.Skipf("engine not available: %v", err)
			}
			defer r.Close()

			v, err := r.Eval(`(function() {
				var d = Object.getOwnPropertyDescriptor(globalThis, 'self');
				var before = [self === globalThis, typeof d.get, d.enumerable, d.configurable].join();
				self = 42;
				var after = [self, globalThis.self, Object.getOwnPropertyDescriptor(globalThis, 'self').writable].join();
				return [before, after, navigator.userAgent].join('|');
			})()`)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			got, _ := v.GoString()
			if want := "true,function,true,true|42,42,true|Ramune"; got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

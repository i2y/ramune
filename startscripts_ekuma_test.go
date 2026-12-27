//go:build !jsc

package ramune

import (
	"fmt"
	"sync"
	"testing"
)

// A start parses next to nothing for one Runtime alone: a polyfill that is
// not in loadStartScripts would cost every start its parse.
func TestStartScriptsAreShared(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts []Option
	}{
		{"plain", nil},
		{"WithFetch", []Option{WithFetch()}},
		{"WinterTC", []Option{WithWinterTC()}},
		{"NodeCompat", []Option{NodeCompat()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := New(tt.opts...)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			var own int
			r.dispatch(func() { own = r.scripts.ownBytes })
			if own > 8<<10 {
				t.Errorf("%d bytes of the runtime's own scripts were parsed for this Runtime alone: is a source missing in loadStartScripts?", own)
			}
		})
	}
}

// Runtimes that start at the same time bind the same parsed scripts, and
// what a program changes in one does not show in another.
func TestStartScriptsConcurrentRuntimes(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := New(NodeCompat())
			if err != nil {
				t.Error(err)
				return
			}
			defer r.Close()
			v, err := r.Eval(fmt.Sprintf(`(() => {
				const path = require('path'), url = new URL('https://example.com/a?b=1');
				if (path.mark !== undefined || URL.prototype.mark !== undefined) return 'shared state';
				path.mark = URL.prototype.mark = %d;
				path.join = () => 'mine';
				return [url.mark, url.host, path.join('x'), Buffer.from('hi').toString('hex')].join(' ');
			})()`, i))
			if err != nil {
				t.Error(err)
				return
			}
			defer v.Close()
			if got, want := v.String(), fmt.Sprintf("%d example.com mine 6869", i); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		}()
	}
	wg.Wait()
}

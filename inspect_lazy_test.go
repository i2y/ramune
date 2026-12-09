package ramune

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func inspectLazyHarness(patch string) string {
	return `(function(){
		function Foo() { this.x = 1; }
		var objectValue = { a: 1, b: [1, 2], c: 'x' };
		var mapValue = new Map([[1, { x: 2 }]]);
		var errorValue = new Error('boom');
		var instanceValue = new Foo();
		` + patch + `
		var api = typeof require === 'function' ? require('util') : globalThis.__ramuneUtil.load();
		var results = [
			api.inspect(objectValue),
			api.inspect(mapValue),
			api.inspect(errorValue),
			api.inspect(instanceValue),
			api.format('%s %d %j %o', 'x', 12, { a: 1 }, { b: 2 })
		];
		console.log(objectValue);
		console.log('%s:%d', 'a', 1);
		return JSON.stringify(results);
	})()`
}

func runInspectLazyHarness(t *testing.T, nodeCompat bool, patch string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	opts := []Option{WithStdout(&stdout), WithStderr(&stderr)}
	if nodeCompat {
		opts = append([]Option{NodeCompat()}, opts...)
	}
	r, err := New(opts...)
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(inspectLazyHarness(patch))
	if err != nil {
		t.Fatalf("Eval with patch %q (NodeCompat=%v): %v", patch, nodeCompat, err)
	}
	defer v.Close()
	if stderr.Len() != 0 {
		t.Fatalf("stderr with patch %q (NodeCompat=%v): %q", patch, nodeCompat, stderr.String())
	}
	return v.String(), stdout.String()
}

func TestInspectLazyPatchedBuiltinsBeforeFirstUse(t *testing.T) {
	patches := []struct {
		name  string
		patch string
	}{
		{"Array.prototype.push", "Array.prototype.push = null;"},
		{"Array.prototype.join", "Array.prototype.join = null;"},
		{"String.prototype.charAt", "String.prototype.charAt = null;"},
		{"String.prototype.slice", "String.prototype.slice = null;"},
		{"Object.keys", "Object.keys = null;"},
		{"Reflect.ownKeys", "Reflect.ownKeys = null;"},
		{"Function.prototype.bind", "Function.prototype.bind = null;"},
		{"Function.prototype.call", "Function.prototype.call = null;"},
		{"Map.prototype.forEach", "Map.prototype.forEach = null;"},
		{"Map.prototype.entries", "Map.prototype.entries = null;"},
		{"globalThis.String", "globalThis.String = null;"},
	}
	for _, nodeCompat := range []bool{false, true} {
		t.Run(fmt.Sprintf("NodeCompat=%v", nodeCompat), func(t *testing.T) {
			wantResult, wantStdout := runInspectLazyHarness(t, nodeCompat, "")
			for _, tc := range patches {
				t.Run(tc.name, func(t *testing.T) {
					gotResult, gotStdout := runInspectLazyHarness(t, nodeCompat, tc.patch)
					if gotResult != wantResult {
						t.Fatalf("inspect/format mismatch after %s\ngot:  %s\nwant: %s", tc.patch, gotResult, wantResult)
					}
					if gotStdout != wantStdout {
						t.Fatalf("console output mismatch after %s\ngot:  %q\nwant: %q", tc.patch, gotStdout, wantStdout)
					}
				})
			}
		})
	}
}

func TestInspectLazyInstallDoesNotEvaluateModule(t *testing.T) {
	for _, nodeCompat := range []bool{false, true} {
		t.Run(fmt.Sprintf("NodeCompat=%v", nodeCompat), func(t *testing.T) {
			opts := []Option{WithStdout(io.Discard), WithStderr(io.Discard)}
			if nodeCompat {
				opts = append([]Option{NodeCompat()}, opts...)
			}
			r, err := New(opts...)
			if err != nil {
				t.Skipf("runtime unavailable: %v", err)
			}
			defer r.Close()
			v, err := r.Eval(`(function(){
				var names = [
					'__go_console_backend',
					'__go_inspect_promise',
					'__go_load_node_inspect',
					'__ramuneInspectState',
					'__ramuneInspectFinish'
				];
				var present = [];
				for (var i = 0; i < names.length; i++) {
					if (names[i] in globalThis) present.push(names[i]);
				}
				var bridge = globalThis.__ramuneUtil;
				var legacy = globalThis.__ramuneNodeInspect;
				var inspectInstalled = !!(bridge && typeof bridge.inspect === 'function') || !!legacy;
				var loaded = inspectInstalled;
				if (bridge && typeof bridge.isLoaded === 'function') loaded = bridge.isLoaded();
				return JSON.stringify({ present: present, loaded: loaded, inspectInstalled: inspectInstalled });
			})()`)
			if err != nil {
				t.Fatalf("Eval: %v", err)
			}
			defer v.Close()
			got := v.String()
			if !strings.Contains(got, `"present":[]`) {
				t.Fatalf("temporary globals remain: %s", got)
			}
			if !strings.Contains(got, `"loaded":false`) || !strings.Contains(got, `"inspectInstalled":false`) {
				t.Fatalf("inspect module was evaluated during construction: %s", got)
			}
		})
	}
}

func TestInspectLazyUtilModuleShape(t *testing.T) {
	r, stdout, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function(){
		var util = require('util');
		var inspect = util.inspect;
		var descriptor = Object.getOwnPropertyDescriptor(util, 'inspect');
		var before = typeof inspect.custom + ',' + typeof inspect.defaultOptions + ',' + typeof inspect.colors + ',' + typeof inspect.styles;
		console.log({ a: { b: 1 } });
		inspect.defaultOptions.depth = 0;
		console.log({ a: { b: 1 } });
		return JSON.stringify({
			destructured: inspect === require('util').inspect,
			nodeAlias: inspect === require('node:util').inspect,
			types: before,
			dataProperty: !!descriptor && typeof descriptor.value === 'function' && descriptor.writable === true && descriptor.enumerable === true && descriptor.configurable === true && !('get' in descriptor) && !('set' in descriptor)
		});
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	const wantJSON = `{"destructured":true,"nodeAlias":true,"types":"symbol,object,object,object","dataProperty":true}`
	if v.String() != wantJSON {
		t.Fatalf("util shape mismatch\ngot:  %s\nwant: %s", v.String(), wantJSON)
	}
	const wantStdout = "{ a: { b: 1 } }\n{ a: [Object] }\n"
	if stdout.String() != wantStdout {
		t.Fatalf("console defaultOptions coupling mismatch\ngot:  %q\nwant: %q", stdout.String(), wantStdout)
	}
}

func TestInspectLazyESMImport(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	dir := t.TempDir()
	filename := filepath.Join(dir, "inspect-user.mjs")
	if err := os.WriteFile(filename, []byte(`import { inspect } from 'node:util';
export default inspect({ a: 1 });
`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	v, err := r.Eval(`require(` + strconv.Quote(filename) + `)`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	defaultValue := v.Attr("default")
	if got := defaultValue.String(); got != "{ a: 1 }" {
		t.Fatalf("ESM import inspect = %q", got)
	}
}

func TestInspectLazyConsoleAndRequireOrders(t *testing.T) {
	for _, order := range []string{"console-first", "require-first"} {
		t.Run(order, func(t *testing.T) {
			r, stdout, _ := consoleCaptureRuntime(t, true)
			script := `(function(){
				if (` + strconvOrder(order == "console-first") + `) console.log({ a: { b: 1 } });
				var inspect = require('util').inspect;
				inspect.defaultOptions.depth = 0;
				console.log({ a: { b: 1 } });
				return inspect === require('util').inspect;
			})()`
			v, err := r.Eval(script)
			if err != nil {
				t.Fatalf("Eval: %v", err)
			}
			defer v.Close()
			same, err := v.Bool()
			if err != nil {
				t.Fatalf("Bool: %v", err)
			}
			if !same {
				t.Fatal("require('util') did not return the same inspect function")
			}
			want := "{ a: [Object] }\n"
			if order == "console-first" {
				want = "{ a: { b: 1 } }\n" + want
			}
			if stdout.String() != want {
				t.Fatalf("stdout mismatch\ngot:  %q\nwant: %q", stdout.String(), want)
			}
		})
	}
}

func strconvOrder(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func TestInspectLazyFirstUseContexts(t *testing.T) {
	t.Run("GoFunc callback", func(t *testing.T) {
		r, _, _ := consoleCaptureRuntime(t, true)
		if err := r.RegisterFunc("triggerInspect", func(args []any) (any, error) {
			v, err := r.Eval(`require('util').inspect({ a: 1 })`)
			if err != nil {
				return nil, err
			}
			defer v.Close()
			return v.String(), nil
		}); err != nil {
			t.Fatalf("RegisterFunc: %v", err)
		}
		v, err := r.Eval(`triggerInspect()`)
		if err != nil {
			t.Fatalf("Eval: %v", err)
		}
		defer v.Close()
		if v.String() != "{ a: 1 }" {
			t.Fatalf("GoFunc first inspect = %q", v.String())
		}
	})

	t.Run("setTimeout callback", func(t *testing.T) {
		r, _, _ := consoleCaptureRuntime(t, true)
		if err := r.Exec(`setTimeout(function() { globalThis.lazyInspectResult = require('util').inspect({ a: 1 }); }, 0);`); err != nil {
			t.Fatalf("Exec: %v", err)
		}
		if err := r.RunEventLoop(); err != nil {
			t.Fatalf("RunEventLoop: %v", err)
		}
		v, err := r.Eval(`lazyInspectResult`)
		if err != nil {
			t.Fatalf("Eval result: %v", err)
		}
		defer v.Close()
		if v.String() != "{ a: 1 }" {
			t.Fatalf("setTimeout first inspect = %q", v.String())
		}
	})

	t.Run("Promise job", func(t *testing.T) {
		r, _, _ := consoleCaptureRuntime(t, true)
		v, err := r.EvalAsync(`Promise.resolve().then(function() { return require('util').inspect({ a: 1 }); })`)
		if err != nil {
			t.Fatalf("EvalAsync: %v", err)
		}
		defer v.Close()
		if v.String() != "{ a: 1 }" {
			t.Fatalf("Promise first inspect = %q", v.String())
		}
	})

	t.Run("Ramune.serve handler", func(t *testing.T) {
		r, _, _ := consoleCaptureRuntime(t, true)
		v, err := r.Eval(`(function(){
			globalThis.lazyInspectServer = Bun.serve({
				port: 0,
				hostname: "127.0.0.1",
				fetch: function() { return new Response(require('util').inspect({ a: 1 })); }
			});
			return lazyInspectServer.port;
		})()`)
		if err != nil {
			t.Fatalf("start server: %v", err)
		}
		port, _ := v.Float64()
		v.Close()
		done := make(chan error, 1)
		go func() { done <- r.RunEventLoopFor(2 * time.Second) }()
		resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", int(port)))
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		var body strings.Builder
		_, _ = io.Copy(&body, resp.Body)
		resp.Body.Close()
		if err := r.Exec(`lazyInspectServer.stop()`); err != nil {
			t.Fatalf("stop server eval: %v", err)
		}
		if body.String() != "{ a: 1 }" {
			t.Fatalf("serve first inspect body = %q", body.String())
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("event loop: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("event loop did not finish")
		}
	})
}

// Each console operation works as the first console call of a runtime, before
// anything has loaded the inspect module.
func TestInspectLazyFirstConsoleOperation(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"groupEnd", `console.groupEnd(); console.log('a');`, "a\n"},
		{"group", `console.group(); console.log('a');`, "  a\n"},
		{"groupCollapsed", `console.groupCollapsed(); console.log('a');`, "  a\n"},
		{"count", `console.count(); console.countReset();`, "default: 1\n"},
		{"assert", `console.assert(true); console.log('a');`, "a\n"},
		{"time", `console.time('t'); console.log('a');`, "a\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, stdout, stderr := consoleCaptureRuntime(t, false)
			if err := r.Exec(tc.script); err != nil {
				t.Fatalf("Exec: %v", err)
			}
			if stdout.String() != tc.want || stderr.Len() != 0 {
				t.Fatalf("stdout %q, stderr %q; want stdout %q", stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}

// Object.prototype fields and a Symbol description getter that user code adds
// before the first inspection do not reach the primordials built at that
// point.
func TestInspectLazyPrototypePollutionBeforeFirstUse(t *testing.T) {
	patches := []string{
		"Object.prototype.get = function () {};",
		"Object.prototype.set = function () {};",
		"Object.prototype.value = function () {};",
		"Object.defineProperty(Symbol.prototype, 'description', { get() { return 'x'; }, configurable: true });",
	}
	for _, nodeCompat := range []bool{false, true} {
		t.Run(fmt.Sprintf("NodeCompat=%v", nodeCompat), func(t *testing.T) {
			wantResult, wantStdout := runInspectLazyHarness(t, nodeCompat, "")
			for _, patch := range patches {
				gotResult, gotStdout := runInspectLazyHarness(t, nodeCompat, patch)
				if gotResult != wantResult || gotStdout != wantStdout {
					t.Errorf("after %s\ngot:  %s %q\nwant: %s %q", patch, gotResult, gotStdout, wantResult, wantStdout)
				}
			}
		})
	}
}

// Node builds its set of built-in constructor names at startup, so a class
// that Ramune or user code puts on the global object later keeps its own
// toString in util.format's %s.
func TestInspectLazyBuiltInNamesFromStartup(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function(){
		globalThis.Point = function Point() {};
		Point.prototype.toString = function () { return 'point'; };
		var util = require('util');
		return JSON.stringify([util.format('%s', new Point()), util.format('%s', new URLSearchParams('a=1'))]);
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if got, want := v.String(), `["point","a=1"]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// Output whose arguments are all primitives prints as Node prints it without
// loading the inspect module, on stdout and stderr.
func TestInspectLazyPrimitiveConsoleOutput(t *testing.T) {
	r, stdout, stderr := consoleCaptureRuntime(t, false)
	v, err := r.Eval(`(function(){
		console.log(42);
		console.log('a', 1, true, null, undefined, 5n, -0, Symbol('s'));
		console.info();
		console.log('', 1);
		console.error('e', 2);
		console.warn(3);
		return globalThis.__ramuneUtil.isLoaded();
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	if loaded, _ := v.Bool(); loaded {
		t.Error("primitive console output loaded the inspect module")
	}
	if got, want := stdout.String(), "42\na 1 true null undefined 5n -0 Symbol(s)\n\n 1\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
	if got, want := stderr.String(), "e 2\n3\n"; got != want {
		t.Errorf("stderr %q, want %q", got, want)
	}
	// The formatted first argument is printed even when it is empty.
	stdout.Reset()
	if err := r.Exec(`console.log('%c', 'color: red', 'x'); console.log('%s', 'a', {});`); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if got, want := stdout.String(), " x\na {}\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
}

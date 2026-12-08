// Package ramune is a JavaScript and TypeScript runtime for Go programs,
// with no Cgo. It runs on one of two engines, chosen at build time:
//
//   - Ekuma, the default: a JavaScript engine written in Go
//     ([github.com/hajimehoshi/ekuma]), with no system libraries, for every Go
//     target.
//   - JavaScriptCore, with -tags jsc: the system framework on macOS and
//     libjavascriptcoregtk on Linux, loaded at startup through [purego], with
//     its JIT.
//
// The API is the same on both.
//
// # Basic Usage
//
// Evaluate JavaScript and read results:
//
//	rt, err := ramune.New()
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer rt.Close()
//
//	val, err := rt.Eval("1 + 2")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	defer val.Close()
//	fmt.Println(val.Float64()) // 3
//
// # Constructing Objects
//
// Create JS objects and arrays directly from Go:
//
//	obj, _ := rt.NewObject(map[string]any{"name": "Alice", "age": 30})
//	arr, _ := rt.NewArray(1, "two", true)
//	obj.SetAttr("tags", arr)
//
// # Go Callbacks
//
// Register Go functions callable from JavaScript:
//
//	rt.RegisterFunc("add", func(args []any) (any, error) {
//	    return args[0].(float64) + args[1].(float64), nil
//	})
//	val, _ := rt.Eval("add(3, 4)") // 7
//
// # npm Packages
//
// Use npm packages via automatic esbuild bundling:
//
//	rt, _ := ramune.New(
//	    ramune.NodeCompat(),
//	    ramune.Dependencies("lodash@4"),
//	)
//	val, _ := rt.Eval(`lodash.chunk([1,2,3,4,5,6], 2)`)
//
// # Event Loop and Async
//
// setTimeout, setInterval, and Promises work with the built-in event loop:
//
//	val, _ := rt.EvalAsync(`
//	    new Promise(resolve => setTimeout(() => resolve(42), 100))
//	`)
//	fmt.Println(val.Float64()) // 42
//
// # Fetch
//
// HTTP requests via globalThis.fetch backed by Go's net/http:
//
//	rt, _ := ramune.New(ramune.WithFetch())
//	val, _ := rt.EvalAsync(`
//	    fetch("https://api.example.com/data").then(r => r.json())
//	`)
//
// [github.com/hajimehoshi/ekuma]: https://github.com/hajimehoshi/ekuma
// [purego]: https://github.com/ebitengine/purego
package ramune

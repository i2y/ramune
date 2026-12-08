# Modules, plugins and npm packages

Give your scripts `require('mydb')` backed by Go, and give them any npm package without an `npm` install step. Go modules keep your trusted code (database access, secrets, native libraries) on the Go side. npm packages bring the JavaScript ecosystem to your embedded runtime.

!!! note "NodeCompat required"
    `require()` and `import()` come with `ramune.NodeCompat()`. Without it, register plain global functions with `RegisterFunc` instead.

## Add a Go module

A `Module` has a name and a map of Go functions. Register it with `WithModule` when you create the runtime:

```go
db := openDatabase() // your own code

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(ramune.Module{
    Name: "mydb",
    Exports: map[string]ramune.GoFunc{
        "query": func(args []any) (any, error) {
            return db.Query(args[0].(string))
        },
    },
}))
```

```js
const db = require('mydb');
db.query("SELECT 1");
```

Each export is a `GoFunc`: `func(args []any) (any, error)`. Arguments and results convert as described in [Call between Go and JavaScript](interop.md#how-values-convert).

`Module` also has an `Init` field, a function called once after the exports exist, for extra setup such as evaluating a JavaScript wrapper around the exports.

To add a module to a runtime that already exists, call `rt.LoadModule(m)`:

```go
err := rt.LoadModule(ramune.Module{
    Name: "late",
    Exports: map[string]ramune.GoFunc{
        "ping": func([]any) (any, error) { return "pong", nil },
    },
})
// JS: require('late').ping() === "pong"
```

## Expose typed Go functions as a module

Writing `args[0].(string)` for every argument gets old. `NativeModuleFromFuncs` builds a module from ordinary typed Go functions and converts the arguments for you, as [`Register`](interop.md#typed-functions-with-register) does:

```go
type Point struct {
    X float64 `json:"x"`
    Y float64 `json:"y"`
}

mod := ramune.NativeModuleFromFuncs("native:geo", map[string]any{
    "add": func(a, b float64) float64 { return a + b },
    "distance": func(a, b Point) float64 {
        dx, dy := a.X-b.X, a.Y-b.Y
        return math.Sqrt(dx*dx + dy*dy)
    },
    "upper": strings.ToUpper, // any typed Go function
})

rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithModule(mod))
```

```js
const geo = require('native:geo');
geo.add(3, 4);                              // 7
geo.distance({ x: 0, y: 0 }, { x: 3, y: 4 }); // 5
```

Typed functions support struct parameters, typed slices, errors and panic recovery (a panic becomes a JavaScript exception). A function that returns an error throws it as a JavaScript exception. A function that returns a `*promise.Promise[T]` gives JavaScript a Promise.

When a function returns a struct pointer, JavaScript gets an object with live getter and setter properties and callable methods:

```go
type Counter struct{ Count int }

func (c *Counter) Inc() { c.Count++ }

"newCounter": func() *Counter { return &Counter{} },
```

```js
const c = require('native:geo').newCounter();
c.inc(); c.inc();
c.count; // 2
```

Changes made in JavaScript show in Go, and the other way round.

!!! info "The `native:` prefix"
    `native:` is a naming convention. It matches the modules that `ramune compile --native` generates from TypeScript, so one `require('native:math')` line works with either source. You can use any module name. See [Native extension modules](../aot/native-modules.md) for the TypeScript route. Generic Go functions cannot be exported.

## Use npm packages

`Dependencies` installs packages from the npm registry, bundles them with esbuild and evaluates the bundle in the runtime. No `npm` or `bun` is needed.

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.Dependencies("lodash@4"),
)
val, _ := rt.Eval(`JSON.stringify(lodash.chunk([1,2,3,4,5,6], 2))`)
// [[1,2],[3,4],[5,6]]
```

Each package becomes a global named after it (hyphens and slashes become underscores, so `date-fns` is `date_fns`) and is also available through `require('lodash')`. Package specs are `"name"` or `"name@version"`.

Subpath imports work too, for example `"react-dom/server"`. Use `PreloadJS` to define globals that a bundled package expects, such as `MessageChannel` for React:

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.PreloadJS(`globalThis.MessageChannel = class { constructor() { this.port1 = {}; this.port2 = {}; } };`),
    ramune.Dependencies("react@18", "react-dom@18", "react-dom/server"),
)
```

### The bundle cache

The first `New` with a given package list downloads and bundles it. The result is cached under `~/.cache/ramune/jsbundles/<hash>/` (or `$XDG_CACHE_HOME/ramune/jsbundles` when that variable is set), keyed by the package list and by whether NodeCompat is on. Later runs start from the cache and need no network.

```go
ramune.ClearCache() // delete every cached bundle
```

With NodeCompat on, esbuild targets Node and leaves Node.js built-ins (`fs`, `path`, `http` and the rest, listed in `ramune.NodeBuiltins`) to the runtime's own modules. Without it, esbuild targets the browser platform.

`ramune.InstallNpmPackages(specs, dir)` downloads packages into `dir/node_modules` without bundling, if you want the files themselves.

## Next steps

- [Call between Go and JavaScript](interop.md): the conversion rules these modules rely on.
- [Native extension modules](../aot/native-modules.md): generate Go modules from TypeScript.
- [Packages and bundles](../cli/packages.md): the CLI side of npm packages.
- [HTTP servers and Workers](http.md): serve requests from your embedded runtime.

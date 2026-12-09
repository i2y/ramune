# Call between Go and JavaScript

Expose Go functions, structs and Promises to JavaScript, and call JavaScript functions back from Go. This is how you hand a database driver, an image library or a gRPC client to a script without writing any glue code by hand.

## Call Go from JavaScript

`RegisterFunc` makes a Go function a global JavaScript function:

```go
rt.RegisterFunc("greet", func(args []any) (any, error) {
    return fmt.Sprintf("Hello, %s!", args[0]), nil
})

val, _ := rt.Eval(`greet("World")`) // "Hello, World!"
```

The arguments arrive as Go values (see the [conversion table](#how-values-convert)). Numbers are always `float64`. If the function returns an error, JavaScript sees a thrown `Error` with that message, and your `Eval` returns a `*JSError`.

### Typed functions with `Register`

`Register[F]` takes a normal typed Go function and converts the arguments for you:

```go
ramune.Register(rt, "add", func(a, b float64) float64 { return a + b })

ramune.Register(rt, "div", func(a, b float64) (float64, error) {
    if b == 0 {
        return 0, fmt.Errorf("division by zero")
    }
    return a / b, nil
})

type Point struct {
    X float64 `json:"x"`
    Y float64 `json:"y"`
}

ramune.Register(rt, "norm1", func(p Point) float64 { return p.X + p.Y })
ramune.Register(rt, "sum", func(xs []int) int { /* ... */ })
```

```js
add(1, 2);              // 3
norm1({ x: 1, y: 2 });  // 3
sum([1, 2, 3]);         // 6
try { div(1, 0) } catch (e) { String(e) } // "Error: division by zero"
```

Supported parameter types: `float32`, `float64`, `int`, `int8` to `int64`, `uint` and `uint8` to `uint64`, `string`, `bool`, `map[string]any`, `[]any`, `any`, `*ramune.JSFunc`, slices of these (`[]int`, `[]string`, `[]byte`), structs and pointers to structs, and pointers to the number, `string` and `bool` types (`*float64`, `*string`, `*bool`, ...), which are `nil` for `null` or `undefined`. A struct is filled from a JavaScript object: each field takes its `json` tag name, or its name with the first letter in lower case.

Supported results: nothing, one value, one `error`, or a value and an error. A panic inside the function becomes a JavaScript exception.

### Reach the engine from inside a callback

A Go function that JavaScript calls already runs on the engine goroutine. `Value` methods work there too (Ramune detects the situation and runs them directly). For plain evaluation, `RegisterFuncWithContext` hands you a `CallbackContext` that talks to the engine without any dispatch:

```go
rt.RegisterFuncWithContext("counter", func(cc *ramune.CallbackContext, args []any) (any, error) {
    return cc.EvalFloat64(`globalThis.count = (globalThis.count || 0) + 1`)
})
```

`CallbackContext` has `Eval`, `EvalString`, `EvalFloat64`, `EvalBool`, `Exec`, `GetProperty` and `SetProperty` (on the global object).

## Receive JavaScript functions in Go

When JavaScript passes a function to a Go callback, you get a `*ramune.JSFunc`. Call it from Go:

```go
rt.RegisterFunc("forEach", func(args []any) (any, error) {
    items := args[0].([]any)
    fn := args[1].(*ramune.JSFunc)
    defer fn.Close()
    for _, item := range items {
        if _, err := fn.Call(item); err != nil {
            return nil, err
        }
    }
    return nil, nil
})
```

```js
forEach(["a", "b", "c"], function (item) { console.log(item); });
// a, b, c
```

`Call` returns the result converted to a Go value. It is safe from any goroutine, so you can keep a `JSFunc` and call it later as an event handler:

```go
var handler *ramune.JSFunc
rt.RegisterFunc("onEvent", func(args []any) (any, error) {
    handler = args[0].(*ramune.JSFunc)
    return nil, nil
})
rt.Exec(`onEvent((name) => "got " + name)`)

res, _ := handler.Call("ping") // "got ping"
handler.Close()
```

Call `Close` when you are done with a `JSFunc`. A `JSFunc` belongs to the runtime that made it, and passing it to another runtime is an error.

To call a global function that you did not receive as an argument, use `rt.GlobalObject().Attr("name").Call(args...)`.

## Pass Go structs to JavaScript

`Bind` exposes a pointer to a struct as a global object. Fields become properties and methods become functions, both live:

```go
type User struct {
    Name string `js:"name"`
    Age  int    `js:"age"`
}

func (u *User) Greet() string    { return "Hello, " + u.Name }
func (u *User) SetAge(n float64) { u.Age = int(n) }

rt.Bind("user", &User{Name: "Alice", Age: 30})
```

```js
user.name;        // "Alice"
user.greet();     // "Hello, Alice"
user.setAge(31);  // changes the Go struct
user.name = "Bob" // so does assignment
```

- Reading a property reads the Go field now. Writing a property writes the Go field.
- A field name comes from the `js` tag, or the field name with its first letter in lower case (`Name` becomes `name`).
- Methods on the pointer receiver become camelCase functions (`SetAge` becomes `setAge`).
- Bind needs a pointer to a struct. Only exported fields and methods are visible.

A Go function can also return a struct (or a pointer to one). JavaScript gets an object with live properties and callable methods in the same way, which is how [native modules](modules.md#expose-typed-go-functions-as-a-module) return objects. Changes made in JavaScript show in Go, and the other way round. Struct instances are released when you call `Runtime.Close()`, not when JavaScript garbage-collects them.

## How values convert

=== "JavaScript to Go"

    This is what a `GoFunc` receives in `args`.

    | JavaScript | Go |
    |------------|----|
    | `undefined`, `null` | `nil` |
    | number | `float64` |
    | string | `string` |
    | boolean | `bool` |
    | function | `*ramune.JSFunc` |
    | ArrayBuffer, typed array, DataView | `[]byte` (a copy of the bytes) |
    | array | `[]any` |
    | other object | `map[string]any` |

    Arrays and objects arrive through JSON, so they hold plain data only. Functions, symbols and cycles do not survive.

=== "Go to JavaScript"

    This is what you can return from a Go function, pass to `SetAttr` or `Call`, or put in `NewObject`.

    | Go | JavaScript |
    |----|------------|
    | `nil` | `null` |
    | `bool`, `string`, any integer or float type | boolean, string, number |
    | `[]byte` | `Uint8Array` (a copy) |
    | `map[string]any`, `[]any` | object, array |
    | any slice, or a map with string keys | array, object (through `encoding/json`, so `json` tags apply) |
    | struct, pointer to struct | object with live properties and methods |
    | `*ramune.Value`, `*ramune.JSFunc` | the same JavaScript value (must belong to the same runtime) |
    | `*promise.Promise[T]` | `Promise` |

    Any other type is an error ("unsupported Go type").

## Promises in both directions

### Return a Promise from Go

A Go function that returns a `*promise.Promise[T]` (from `github.com/i2y/ramune/jsrt/promise`) gives JavaScript a real `Promise`. Ramune waits for it on a goroutine, so a slow call does not block the engine:

```go
import "github.com/i2y/ramune/jsrt/promise"

ramune.Register(rt, "fetchPrice", func(sku string) *promise.Promise[float64] {
    return promise.New(func(resolve func(float64), reject func(error)) {
        time.Sleep(20 * time.Millisecond) // a slow database call
        if sku == "" {
            reject(fmt.Errorf("no sku"))
            return
        }
        resolve(9.99)
    })
})
```

```js
const price = await fetchPrice("A1"); // 9.99
```

A rejection reaches JavaScript as the error message. Any pointer type with an `Await()` method that returns a value and an error converts the same way.

### Wait for a Promise in Go

`EvalAsync` runs the event loop until the Promise settles and returns its value:

```go
val, err := rt.EvalAsync(`(async () => {
    await new Promise(r => setTimeout(r, 100));
    return 42;
})()`)
```

`Value.Call` on an async function returns the pending Promise itself (a `*Value`). To wait for it, call the function through `EvalAsync` (`rt.EvalAsync("work(21)")`) or run the event loop. Use `EvalAsyncWithContext` when you need a deadline.

## Next steps

- [Modules, plugins and npm packages](modules.md): package Go functions as `require()`-able modules.
- [Embed a runtime](embed.md): the event loop, errors and options.
- [Run untrusted code safely](security.md): what a Go bridge must check when a tenant's code calls it.

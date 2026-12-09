# WebView windows

Ramune gives your scripts two kinds of browser views. `Ramune.WebView` opens a native desktop window that shows your HTML, using the WebView the operating system already ships, so you can build a desktop app from a script. `Bun.WebView` drives a headless Chrome, for automation, scraping and screenshots.

## Open a desktop window

```js title="window.js"
const wv = new Ramune.WebView({
  title: "Hello",
  width: 480,
  height: 320,
  html: "<h1>Hello from Ramune</h1>",
});
wv.onclose(() => console.log("window closed"));
```

```bash
ramune run window.js
```

The script keeps running while the window is open, and ends after you close it.

| Option | Meaning |
|---|---|
| `title` | The window title |
| `width`, `height` | The size in pixels (set both) |
| `html` | HTML to show |
| `url` | A page to load when `html` is not set |
| `debug` | `true` turns on the browser's developer tools |

| Method | Does |
|---|---|
| `navigate(url)` | Loads a page |
| `setHtml(html)` | Replaces the page with this HTML |
| `eval(js)` | Runs JavaScript in the page (no result comes back) |
| `init(js)` | Runs JavaScript at the start of every page load, before the page's own scripts |
| `setTitle(title)`, `setSize(width, height)` | Changes the window |
| `destroy()` | Closes the window from your code |
| `onclose(fn)` | Calls `fn` when the user closes the window |

All methods except `destroy` return the WebView, so you can chain them.

!!! note "One window at a time"
    The window runs on the main thread until it closes. Open the next window after the first one has closed.

The window uses the system's WebView:

=== "macOS"

    WKWebView, built into macOS. Nothing to install.

=== "Linux"

    WebKitGTK, for GTK 4 or GTK 3, from your distribution's packages.

=== "Windows"

    The Microsoft Edge WebView2 Runtime, preinstalled on current Windows 10 and 11.

## Talk to your page

Your script reaches into the page with `eval`. For the other direction, serve the app from a local HTTP server with [`Ramune.serve`](../reference/bun.md) and let the page call it with `fetch`:

```js title="app.js"
const server = Ramune.serve({
  port: 0, // any free port
  fetch(req) {
    const url = new URL(req.url);
    if (url.pathname === "/api/time") {
      return Response.json({ now: new Date().toISOString() });
    }
    return new Response(
      `<button onclick="fetch('/api/time').then((r) => r.json()).then((j) => document.body.append(' ' + j.now))">Time</button>`,
      { headers: { "content-type": "text/html" } },
    );
  },
});

const wv = new Ramune.WebView({
  title: "My App",
  width: 640,
  height: 480,
  url: `http://localhost:${server.port}/`,
});
wv.onclose(() => server.stop());
```

Each click on the button asks the server for the time, and the server's handler can use everything your script can: files, databases, npm packages.

## Build a desktop app in Go

A window has to run on the main thread of the process. `ramune run` sets that up; in your own Go program, keep `main` on the main thread and hand it to Ramune:

```go title="main.go"
package main

import (
    "log"
    "runtime"

    "github.com/i2y/ramune"
)

// Windows must run on the main thread, so keep main on it.
func init() { runtime.LockOSThread() }

func main() {
    ramune.InitWebViewMain()

    rt, err := ramune.New(ramune.NodeCompat())
    if err != nil {
        log.Fatal(err)
    }
    defer rt.Close()

    done := make(chan struct{})
    go func() {
        defer close(done)
        err := rt.Exec(`
            const wv = new Ramune.WebView({ title: "My App", width: 800, height: 600 });
            wv.setHtml("<h1>Hello from Go</h1>");
        `)
        if err != nil {
            log.Print(err)
            return
        }
        if err := rt.RunEventLoop(); err != nil {
            log.Print(err)
        }
    }()
    ramune.DrainWebViewMain(done) // runs the window until done closes
}
```

- [`InitWebViewMain`](https://pkg.go.dev/github.com/i2y/ramune#InitWebViewMain) turns WebView support on. Call it before any window is created.
- [`DrainWebViewMain`](https://pkg.go.dev/github.com/i2y/ramune#DrainWebViewMain) runs the windows on the main goroutine until `done` closes.
- `Ramune.WebView` comes with Node.js compatibility (`ramune.NodeCompat()`).

!!! note "Binaries from `ramune compile`"
    `ramune compile` leaves the desktop WebView out by default. With `--tags webview` the binary has `Ramune.WebView`, but its generated `main` does not set up the main thread, so creating a window throws `WebView requires InitWebViewMain() and DrainWebViewMain() on the main goroutine`. To ship a desktop app as one binary, write a Go `main` like the one above.

??? info "Leave the desktop WebView out of a Go build"
    Build with `-tags nowebview` to drop the desktop WebView and [glaze](https://github.com/crgimenes/glaze), the library it uses. The binary still links the system's C library on Linux, and [purego](https://github.com/ebitengine/purego), which the runtime also uses for DNS lookups and the `os` module. `InitWebViewMain` then does nothing, `DrainWebViewMain` only waits for `done`, and `Ramune.WebView` is undefined. `Bun.WebView` stays.

## Automate a headless browser

```js title="shot.js"
const wv = new Bun.WebView({ width: 1280, height: 720 });
await wv.navigate("https://example.com");
console.log(await wv.evaluate("document.title")); // "Example Domain"
await Bun.write("page.png", await wv.screenshot());
wv.close();
```

```bash
ramune run shot.js
```

Each `Bun.WebView` starts its own headless Chrome (the default size is 1280 × 720) and talks to it over the Chrome DevTools Protocol. Every method returns a Promise:

| Method | Does |
|---|---|
| `navigate(url)` | Loads a page; resolves when its load event fires, or after 30 seconds at most |
| `evaluate(expression)` | Runs an expression in the page and resolves with its value (a Promise is awaited); an exception rejects it with the exception's message, such as `TypeError: boom` |
| `screenshot({ format, quality, fullPage })` | Resolves with the image as a `Buffer`: PNG by default, or `format: "jpeg"` with a `quality` |
| `click(x, y, { button })` | Clicks at a point of the page |
| `type(text)` | Types text into the focused element |
| `press(key, { modifiers })` | Sends a key press (key down, then key up) |
| `scroll(dx, dy)`, `resize(width, height)` | Scrolls; changes the viewport |
| `back()`, `forward()` | Moves through history; resolves when the page has loaded, also one the back/forward cache restores (after 30 seconds at most, and at once when there is no page to go to) |
| `reload()` | Reloads the page |
| `cdp(method, params)` | Sends any DevTools Protocol command and resolves with its result |

`close()` stops Chrome. With `using wv = new Bun.WebView()`, it closes at the end of the block (on Ekuma; JSC has no `using` declarations, so call `wv[Symbol.dispose]()` or `close()` there), and `Bun.WebView.closeAll()` closes every one. Chrome also ends with your program, however the program ends. Each Chrome keeps its profile in a temporary directory of its own, which Chrome removes on macOS and Linux when it closes normally: by `close()` or when your program ends. If your program is killed (`SIGKILL`), Chrome still ends, but the directory stays in the temporary folder.

`wv.url`, `wv.title` and `wv.loading` tell where the view is; `wv.title` follows the page's title as it changes. Set `wv.onNavigated = (url, title) => ...` and `wv.onNavigationFailed = (err) => ...` to follow navigations.

Ramune looks for Chrome or Chromium in the usual places: the `Google Chrome` and `Chromium` apps on macOS, and `google-chrome`, `google-chrome-stable`, `chromium-browser` or `chromium` on your `PATH`. Set `CHROME_PATH` to the browser's executable to choose another one; on Windows, set it to the path of `chrome.exe`.

`Bun.WebView` works in binaries from `ramune compile` as well.

## Grant permissions in a sandbox

Both views reach outside the script on their own, so with [`--sandbox`](../cli/sandbox.md) they need permissions:

```bash
# A desktop window reads files and the network itself: grant both in full.
ramune run --sandbox --allow-read=true --allow-net=true window.js

# A headless view starts Chrome: allow running it, and writing the screenshot.
ramune run --sandbox --allow-run=true --allow-write=page.png shot.js
```

Without them, creating the view throws a `PermissionDenied` error that names the flags.

## Next steps

- [Terminal UIs](tui.md): build an app for the terminal instead.
- [Ramune and Bun APIs](../reference/bun.md): `Ramune.serve`, `Bun.write` and the rest.
- [Embed a runtime](../go/embed.md): more about running Ramune inside Go.
- [Sandbox untrusted code](../cli/sandbox.md): the permission flags.

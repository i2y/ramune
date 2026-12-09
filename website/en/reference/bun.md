# Ramune and Bun APIs

Ramune exposes its own JavaScript API namespace, `Ramune.*`, for servers, files, passwords, bundling, plugins and SQLite. `Bun.*` is available as an alias for existing Bun code, but that compatibility is partial and will improve over time.

## API coverage

| API | What it does |
|-----|--------------|
| `Ramune.serve({port, hostname, fetch, websocket})` | Starts an HTTP/WebSocket server on Go's `net/http` backend, listening on `hostname`, or on every interface without one. `server.hostname` and `server.url` report the address as Bun's do (`localhost` without a `hostname`). Async `fetch` handlers and `setTimeout` are supported; a handler that throws or rejects answers 500 and the server keeps serving. |
| `Ramune.file(path)` | Represents a file, with `text()`, `json()`, `exists()`, `size` and `name`. |
| `Ramune.write(path, data)` | Writes data to a file. |
| `Ramune.password.hash` / `Ramune.password.verify` | Hashes and verifies passwords with bcrypt. |
| `Ramune.sleep(ms)` | Returns a Promise that resolves after the given number of milliseconds. |
| `Ramune.hash(data)` | Hashes data with FNV. |
| `Ramune.randomUUIDv7(encoding?, timestamp?)` | Returns a version 7 UUID for the timestamp (`Date.now()`, a number of milliseconds or a `Date`), as Bun makes them: the UUIDs of one millisecond count up, so they sort in the order they were made. The encoding is `"hex"` (the dashed form, the default), `"base64"`, `"base64url"`, `"buffer"`, or another encoding that gives a `Buffer`'s string. |
| `Ramune.plugin({setup})` | Registers build plugins with `onLoad` filters and virtual modules. |
| `Request` / `Response` | Web API polyfills with a `ReadableStream` body; these enable Hono and similar frameworks. |
| `Ramune.build({entrypoints, outdir, ...})` | Bundles with the esbuild backend, including minify, splitting and sourcemap support. |
| `bun:sqlite` | Pure-Go SQLite with `Database` and `Statement`, transactions, WAL and a prepared statement cache. |
| `Bun.*` | Alias for `Ramune.*`, for partial Bun compatibility. |

## Serve HTTP

```js
Ramune.serve({
  port: 3000,
  fetch(req) {
    return new Response("Hello from Ramune!");
  },
});
```

The same object shape also works through `Bun.serve` because `Bun.*` is an alias. For throughput numbers and multi-worker behavior, see [Performance](performance.md).

## Read and write files

```js
await Ramune.write("hello.txt", "hello");

const file = Ramune.file("hello.txt");
console.log(file.exists());      // true
console.log(await file.text());  // "hello"
console.log(file.size);          // 5
```

`file.json()` parses the file as JSON, and `file.name` is the file name. `Ramune.write` and `Ramune.file` are small conveniences; the `fs` module in [Node.js compatibility](node.md) is the broader file API.

## Wait, hash and bundle

```js
await Ramune.sleep(100);
console.log(Ramune.hash("data"));

await Ramune.build({
  entrypoints: ["./app.ts"],
  outdir: "./dist",
  minify: true,
});
```

`Ramune.sleep` is Promise-based, so it composes with `async` handlers. `Ramune.build` uses the same esbuild backend as the `ramune build` command.

## Use SQLite

```js
import { Database } from "bun:sqlite";

const db = new Database("app.db");
db.exec("PRAGMA journal_mode = WAL");
db.exec("CREATE TABLE IF NOT EXISTS notes (body TEXT)");

db.exec("BEGIN");
const insert = db.prepare("INSERT INTO notes (body) VALUES (?)");
insert.run("hello");
db.exec("COMMIT");

const rows = db.query("SELECT body FROM notes").all();
console.log(rows);
```

The module is implemented in pure Go through SQLite. Transactions, WAL mode and prepared statements are part of the supported surface.

## Compatibility boundary

Use `Ramune.*` as the canonical namespace in new code. `Bun.*` exists so existing Bun-shaped code can start running, but it is not a claim of full Bun compatibility. Treat the alias as a compatibility aid, not as the whole Bun API.

## Next steps

- [Node.js compatibility](node.md) for core Node modules.
- [Web platform APIs](web.md) for `fetch`, streams, `Request` and `Response`.
- [Performance](performance.md) for HTTP serving and backend numbers.
- [CLI commands](cli.md#ramune-serve) for serving Workers-style modules from the command line.

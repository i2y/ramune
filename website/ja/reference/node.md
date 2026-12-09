# Node.js 互換性

Ramune は Node.js のコアモジュールの大部分を備えているので、Node.js 向けに書いた JavaScript は多くの場合、書き直さずに動きます。ここでいう「互換」とは、そのモジュールが Node.js と同じ形の API を持ち、備考に書いた範囲では Node.js と同じようにふるまう、という意味です。すべてが Node.js と同じというわけではないので、モジュールごとの備考を確かめてください。ネイティブアドオンは読み込めません。

## 互換性の意味 {#what-compatibility-means}

互換層の実装には 2 種類あります。できるところでは、Node.js 自身の `lib/*.js` のファイルをそのまま動かします。それらのファイルが前提とする下の層（Node の内部バインディングや libuv など）は、Go に移植したものです。それ以外のところでは Ramune が同じ API を実装し、そのふるまいを差分テストのコーパスで Node.js と比べています。コーパスの同じケースを Node.js と Ramune の両方で動かし、結果を突き合わせます。

表の備考が大事なのは、このためです。「95%」は、細かなケースまですべてそろっているという約束ではありません。「基本機能のみ」と書いたモジュールは、表に挙げた小さな範囲だけを意図して公開しています。N-API と `.node` のバイナリアドオンは、この互換層の外にあります。「[動作要件と制限](limitations.md)」を参照してください。

## モジュールごとの対応状況 {#module-coverage}

| モジュール | 対応度 | 備考 |
|------------|--------|------|
| `path` | 100% | Node 自身の `lib/path.js`（`posix`、`win32`、`matchesGlob`） |
| `zlib` | 90% | Node 自身の `lib/zlib.js` を、Go に翻訳した zlib 1.4 の上で動かす。Brotli はカスタム辞書なし。zstd と ZIP API はない |
| `fs` | 95% | macOS と Linux では、Node 自身の `lib/fs.js` と `fs/promises` を、Go に翻訳した libuv のファイルシステムの上で動かす。`fs.watch` は kqueue か inotify を使う。`openAsBlob` はファイルを一度に読み込む。Windows の実装はこれより小さい |
| `os` | 95% | Node 自身の `lib/os.js` を、Go に翻訳した libuv 1.52.1 のコードの上で動かす。macOS と Linux で、メモリ、CPU、ネットワークインターフェース、ロードアベレージ、ユーザーデータベース、優先度、並列度を扱える。Windows でも `userInfo()`、`networkInterfaces()`、優先度は Node と同じ。`os.constants` は Node と同じ |
| `child_process` | 90% | `exec`、`execFile`、`spawnSync`、`execSync`、`execFileSync` は Node のもの。`options.stdio` も Node と同じで、pipe、ignore、inherit、ディスクリプタ番号、ディスクリプタを持つストリームを指定できる。ただし `'ipc'` はなく（fork もない）、`spawn` の stdio で最初の 3 つより後ろはパイプにできない。環境変数（`options.env` か `process.env`）と、その `PATH` からコマンドを探す方法は Node と同じ。`kill` はシグナルを送り、`exit` と `close` のイベントはプロセスを終わらせたシグナルを伝える |
| `events` | 95% | Node 自身の `lib/events.js` |
| `crypto` | 90% | Node 自身の `lib/crypto.js` と `internal/crypto` を Go の上で動かす。ハッシュ、HMAC、乱数、鍵導出関数、共通鍵暗号と AEAD、`KeyObject`、鍵の生成、署名、RSA 暗号、Diffie-Hellman と ECDH、KEM のカプセル化（`crypto.encapsulate`、`crypto.decapsulate`）を扱い、非同期のジョブは libuv と同じ形のスレッドプールで動く。`crypto.subtle` は Ramune 自身の WebCrypto で、`keyObject.toCryptoKey()` の鍵もこれが作る（WebCrypto にない ML-KEM-512 の鍵は作れない）。X.509 証明書と `parsePKCS12` はなく、Go が実装していないアルゴリズム（Ed448、X448、ML-KEM-512、SLH-DSA、secp256k1、brainpool 曲線）もない |
| `url` | 95% | Node 自身の `lib/url.js` を、Ramune の WHATWG URL の上で動かす |
| `stream` | 95% | Node 自身の `lib/stream.js` と内部のストリーム |
| `Buffer` | 99% | Node 自身の `lib/buffer.js` と `string_decoder` |
| `http` / `https` | `http` 95%、`https` 80% | `http` は、Node 自身の `lib/http.js`、`_http_*`、`internal/http` を、`node_http_parser.cc` の移植と Go に翻訳した llhttp 9.4.4 の上で、Node の net を使って動かす（macOS と Linux）。`Server`、`ServerResponse`、`ClientRequest`、keep-alive のエージェント、パイプライン処理、upgrade と CONNECT、1xx の応答、トレーラー、ヘッダーとリクエストのタイムアウトに対応する。Windows は以前の実装のまま。`https` は Go の `net/http` の上で `request`、`get`、`createServer` に対応する |
| `assert` | 95% | Node 自身の `lib/assert.js` と `assert/strict`。`assert.ok` が失敗したときのメッセージには、ローダーがコンパイルしたモジュールなら呼び出し部分のソースが入る。ES モジュールと TypeScript では、CommonJS にコンパイルした後のソースになる。eval したコードでは入らない |
| `http2` | 75% | `connect`、`createServer`、トレーラー、多重化 |
| `dns` | 95% | Node 自身の `lib/dns.js` と `dns/promises` を、Go に移植した `cares_wrap` と c-ares 1.34.9 の問い合わせエンジンの上で動かす。システムの `getaddrinfo`/`getnameinfo` を使う `lookup` と `lookupService`、`Resolver`、`setServers`/`getServers`、TTL 付きのすべての resolve の種類、TCP へのフォールバック、キャンセルに対応する |
| `net` / `tls` | `net` 90%、`tls` 70% | `net` は、Node 自身の `lib/net.js` を、`stream_wrap`、`tcp_wrap`、`pipe_wrap` の移植と、Go に翻訳した libuv 1.52.1 の Unix ストリームの上で動かす（macOS と Linux）。バックプレッシャー、ハーフオープンのソケット、Unix ドメインソケット、`onread` のユーザーバッファ、`autoSelectFamily`、`BlockList`、`SocketAddress` に対応する。IPC のパイプはない。Windows は以前の実装のまま。`tls` は `connect` と `createServer` に対応する |
| `readline` | 95% | Node 自身の `lib/readline.js` と `readline/promises` |
| `worker_threads` | 90% | Node の `Worker` と `MessagePort` の API、`env` オプションと `SHARE_ENV`、構造化複製、`SharedArrayBuffer`、`Atomics.waitAsync`、`worker_threads.locks`。`terminate()` は処理中のワーカーも止める。リソース制限はない |
| `querystring` | 100% | Node 自身の `lib/querystring.js` |
| `vm` | 70% | |
| `perf_hooks` | 基本機能のみ | |
| `timers` | 95% | `Timeout` と `Immediate` のオブジェクト（`ref`/`unref`、`hasRef`、`refresh`、`close`、`Symbol.dispose`）。イベントループは Node と同じく、libuv のフェーズ（タイマー、I/O、Immediate、close のコールバック）の順に回る |
| `timers/promises` | 95% | `setTimeout`、`setImmediate`、非同期イテレータを返す `setInterval`、scheduler、`AbortSignal` |
| `util` | 95% | Node 自身の `lib/util.js`（`inspect`、`isDeepStrictEqual`、`parseArgs`、`MIMEType`、`parseEnv`、`styleText`、`diff`、`debounce`、`throttle`、`getCallSites`）。`setTraceSigInt` はない |
| `process` | 92% | Node のスレッドごとの process メソッド：`hrtime`、`cpuUsage`、`threadCpuUsage`、`resourceUsage`、エンジンのヒープ統計を使う `memoryUsage`（JavaScriptCore はそのためにヒープのオブジェクトを数えるので、100 万オブジェクトあたり約 20 ms かかる。`memoryUsage.rss()` は軽いまま）、`execve`、`loadEnvFile`、`SIGABRT` による abort、`debugProcess`、`ppid`、`title`、資格情報、ワーカーでは使えない操作の扱い。stdin は Node と同じ方法で作られる。シグナルのイベントと `process.kill`、終了のイベント、`env`、`cwd`、`chdir`、`umask` は Node と同じ。`hrtime` は単調に増える。report、inspector、アドオンはない |
| `dgram` | 70% | UDP |
| `async_hooks` | 基本機能のみ | `AsyncLocalStorage` |
| `tty` | 85% | `isatty`、`setRawMode` を持つ `ReadStream`（libuv の raw モードと io モードを使い、ストリームを閉じるかプログラムが終わると元に戻す）、Node と同じ `getColorDepth()` と `hasColors()` を持つ `WriteStream` |
| `module` | | Node の `Module` クラスと CommonJS ローダー。`require` と `import()` は `Module._load`、`_resolveFilename`、`_extensions`、`wrap`、`_compile` を通して読み込むので、スクリプトがこれらを置き換えられる（pirates、module-alias、require-in-the-middle はそうしている）。`builtinModules`、`createRequire`、`findPackageJSON`、`require.main`。解決は Node のローダーと同じ（exports、imports、条件、パターン、シンボリックリンク）。`require` では ESM を CJS に変換する。`import()` で読み込む CommonJS モジュールの名前付きエクスポートは、Node の字句解析器（merve を Go に翻訳したもの）が見つけたものになる。`registerHooks` とソースマップの API はない |
| `diagnostics_channel` | 95% | Node 自身の `lib/diagnostics_channel.js`。ネイティブのチャネルはない |
| `punycode` | 100% | Node 自身の `lib/punycode.js` |
| `console` | 95% | Node 自身の `Console` クラス。グローバルの console は Console Standard のとおりに書式を整え、Node と同じく `process.stdout` を通して書き出し、診断チャネルに発行し、色を付けるかどうかを決める。Map や Set のイテレータを `console.table` に渡しても、要素は表に出ない |

## ストリームのクラスを使う {#use-stream-classes}

ストリームのクラス（`Readable`、`Writable`、`Duplex`、`Transform`、`PassThrough`）は ES6 のクラスなので、`class extends` で継承できます。

```js
const { Transform } = require('stream');

class Upper extends Transform {
  _transform(chunk, encoding, cb) {
    this.push(String(chunk).toUpperCase());
    cb();
  }
}
```

主な機能は、`Symbol.asyncIterator`（`for await...of`）、バックプレッシャーを考慮する `pipe()`、`cork()`/`uncork()`、`unshift()`、`unpipe()`、`objectMode`、`readableFlowing`/`readableEnded`/`writableEnded`/`writableFinished` の各プロパティ、`stream.pipeline()`、`stream.finished()` です。

`http.IncomingMessage` は `Readable` を継承しているので、リクエストの本文にも `pipe()`、`read()`、`for await...of` を使えます。

## HTTP/2 を使う {#use-http2}

```js
const http2 = require('http2');

// クライアント
const session = http2.connect('http://localhost:8080');
session.on('connect', () => {
  const req = session.request({ ':method': 'POST', ':path': '/api' });
  req.on('response', (headers) => { /* ... */ });
  req.on('data', (chunk) => { /* ... */ });
  req.on('trailers', (trailers) => { /* grpc-status, grpc-message */ });
  req.end(body);
});

// サーバー（平文の h2c）
const server = http2.createServer((stream, headers) => {
  stream.respond({ ':status': 200, 'content-type': 'text/plain' });
  stream.end('hello');
});
server.listen(3000);
```

HTTP/2 で使えるのは、`http2.connect()`、`createServer()`、`createSecureServer()`、ストリームの多重化、トレーラー（gRPC 用）、`http2.constants` です。

## `require()` と ESM でファイルを読み込む {#load-files-with-require-and-esm-support}

`require()` はファイルシステムからファイルを読み込み、ESM は自動で CJS に変換します。

```js
const { hello } = require('./lib.mjs');     // ESM を CJS に変換
const data = require('./config.json');      // JSON を解析
const utils = require('./utils.ts');        // TypeScript の型を除去
const pkg = require('some-package');        // node_modules から解決
```

ESM かどうかは、拡張子 `.mjs`、`package.json` の `"type": "module"`、`import`/`export` のキーワード、`import.meta` のいずれかで判定します。`.cjs` と `.cts` のファイルは CommonJS です。ESM で書いた TypeScript のファイル（`import`/`export` のある `.ts`）は、tsgo が 1 回の出力で、型の除去と ESM から CommonJS への変換をまとめて行います。モジュールは解決後の絶対パスをキーにキャッシュされます。ただし Node と同じく、クエリかフラグメントの付いた URL で import した ES モジュール（``import(`./mod.mjs?t=${Date.now()}`)``）は、別のモジュールになります。CommonJS のモジュールはそれぞれ自分の `require` を持ち、相対パスをそのモジュールのディレクトリから解決します。

Node.js と同じく、ES モジュールには `require`、`module`、`exports`、`__filename`、`__dirname` がありません。`typeof require` は `"undefined"` で、`require()` を呼ぶと `ReferenceError` になります。これらの名前の変数を、モジュールが自分で宣言することはできます。代わりに `import.meta.filename` と `import.meta.dirname` を使うか、`require` が要るなら `module.createRequire(import.meta.url)` で作ります。

モジュールの解決は Node.js と同じです。`require` と `require.resolve` は Node の CommonJS ローダーに従います（`"main"`、条件とパターンを含む `"exports"` と `"imports"`、自己参照、実パスに解決するシンボリックリンク、`NODE_PATH` とグローバルフォルダ、`require.resolve` の `paths` オプション）。`import()` は Node 自身の ESM リゾルバを動かします。Ramune はアドオンを読み込めません。Node の `--no-addons` と同じく `node-addons` の条件はオフで、`.node` ファイルは `ERR_DLOPEN_DISABLED` で失敗します。Node の ESM の解決でファイルが見つからないとき、`import()` と静的な import は、`require` が試すもの、つまり拡張子の補完とディレクトリのインデックスも試します。

`import()` は CommonJS のモジュールやスクリプトの中でも使えます。CommonJS モジュールの名前空間には、Node と同じ名前付きエクスポートが入ります。Node の字句解析器がモジュールのソースから見つける名前で、`exports.x = ...`、`Object.defineProperty(exports, ...)`、`module.exports = { ... }`、TypeScript、Babel、esbuild が出力する再エクスポートが対象です。Ramune は、同じ字句解析器を Go に翻訳したものを動かしています。

ES モジュールの `import.meta` は、Node が与えるのと同じオブジェクトで、`url`、`filename`、`dirname`、`main`（プログラムのエントリでは true）、`resolve()` を持ちます。`import()` と静的な import は、Node のローダーと同じく `data:` URL のモジュール（JavaScript と JSON）も読み込みます。

プログラムのエントリである ES モジュールと、`import()` と `require` が読み込む ES モジュールは、Node と同じ手順でリンクされます。どのモジュールを実行するよりも前に、import されるモジュールを深さに関係なくすべて解決し、import 属性を確かめ（JSON モジュールには `with { type: 'json' }` が必要）、ソースを解析します。そのあと各モジュールは、自分が import するモジュールの後に、順番どおり実行されます。トップレベル await を持つモジュールが待たせるのは、それを import するモジュールだけです。`require` では、import のグラフのどこかにトップレベル await を含む ES モジュールは読み込めません（`ERR_REQUIRE_ASYNC_MODULE`）。

## 次のステップ {#next-steps}

- [Web プラットフォーム API](web.md)：`fetch`、ストリーム、ワーカー、そのほかの共通の Web API。
- [Ramune と Bun の API](bun.md)：`Ramune.*`、別名の `Bun.*`、`bun:sqlite`。
- [動作要件と制限](limitations.md)：使えないアドオン、プラットフォームの制限、エンジンの違い。
- [CLI コマンド](cli.md)：これらのモジュールを使うプログラムを動かす。

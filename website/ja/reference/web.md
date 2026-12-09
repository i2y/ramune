# Web プラットフォーム API

Ramune は WinterTC Minimum Common Web API（ECMA-429）を実装しています。ブラウザ以外の JavaScript ランタイムが共通して持つ API の集まりです。`fetch`、ストリーム、エンコーディング、イベント、タイマー、暗号、ワーカー向けのメッセージ API などを、Ramune のどちらのエンジンでも同じ形で使えます。

```js
const response = await fetch("https://example.com/");
console.log(response.status);
console.log(await response.text());
```

## 対応している API {#api-coverage}

Ramune が実装する [WinterTC Minimum Common Web API](https://min-common-api.proposal.wintertc.org/)（ECMA-429、英語）は、ブラウザ以外の JS ランタイムに共通する標準の API です。Deno、Cloudflare Workers、Bun、Node.js が、この API を共有しています。実装は Go の側にあるので、Web API はどちらのエンジン（JSC と Ekuma）でもそろっていて、下の表の API は両方で同じようにふるまいます。`WebAssembly` は、JSC では JavaScriptCore 自身のものを使い、Ekuma では wazero のインタプリタで動きます。

| API | 状態 |
|-----|------|
| `fetch` / `Headers` / `Request` / `Response` | 対応（Go の net/http の上で動く。応答の本文はバイトストリームで、スクリプトが読み進めるのに合わせてネットワークから埋まる。gzip、deflate、brotli のコンテンツコーディングは解除し、zstd は解除しない。`WebSocket` と同じく、Fetch Standard の bad port は拒否する。ネットワークエラーは Node と同じ `TypeError('fetch failed')` で、原因（cause）は undici と同じ。リダイレクトは最大 20 回までたどる。undici のタイムアウトが適用され、接続までが 10 秒、応答のヘッダーまでと本文のデータの間隔がそれぞれ 300 秒） |
| `ReadableStream` / `WritableStream` / `TransformStream` | 対応（pipeTo、pipeThrough、tee、BYOB、非同期イテレータ） |
| `ReadableStreamBYOBReader` / `ReadableByteStreamController` | 対応 |
| `CompressionStream` / `DecompressionStream` | 対応（gzip、deflate、deflate-raw、brotli） |
| `TextEncoder` / `TextDecoder` | 対応（エンコードは UTF-8。デコードは Encoding Standard のすべてのエンコーディング） |
| `TextEncoderStream` / `TextDecoderStream` | 対応 |
| `crypto.subtle` | 対応（digest、sign/verify、encrypt/decrypt、importKey/exportKey、deriveBits/deriveKey、wrapKey/unwrapKey）。[Modern Algorithms](https://wicg.github.io/webcrypto-modern-algos/) ドラフトの encapsulate/decapsulate、getPublicKey とアルゴリズム（ML-KEM-768 と ML-KEM-1024、ML-DSA、ハイブリッド KEM、AES-OCB、ChaCha20-Poly1305、SHA-3、cSHAKE、TurboSHAKE、KangarooTwelve、KMAC、Argon2）にも対応する。Go が実装していない ML-KEM-512、Ed448、X448 と、`SubtleCrypto.supports()` は未対応 |
| `crypto.getRandomValues` / `randomUUID` | 対応 |
| `Blob` / `File` / `FormData` | 対応（stream、textStream、bytes、slice、MIME タイプの正規化） |
| `URL.createObjectURL` / `revokeObjectURL` | 対応（`blob:` URL。fetch するときは `Range` も使える） |
| `FileReader` / `ProgressEvent` | 対応 |
| `AbortController` / `AbortSignal` | 対応（timeout、abort、any） |
| `EventTarget` / `Event` / `CustomEvent` | 対応（addEventListener、once、signal、handleEvent） |
| `ErrorEvent` / `PromiseRejectionEvent` / `MessageEvent` | 対応 |
| `MessageChannel` / `MessagePort` | 対応 |
| `BroadcastChannel` | 対応（1 つのランタイムの中のチャネルどうし） |
| `DOMException` | 対応（レガシーのエラーコードもすべてある） |
| `URL` / `URLSearchParams` / `URLPattern` | 対応 |
| `location` / `WorkerLocation` | `WithLocation(url)` か `--location <url>` を使うと対応。どちらもランタイムに URL とオリジンを与える（後述） |
| `WebSocket` / `CloseEvent` | 対応（WHATWG のクライアント。サーバー側は Ramune.serve を使う） |
| `connect`（WinterTC の Sockets API） | Node.js 互換を有効にすると対応。`ramune:sockets` か `cloudflare:sockets`（同じモジュール）から、`require`、`import()`、静的な import で読み込む。TCP をバイトストリームとして扱う。`secureTransport` は `"off"`、`"on"`、`"starttls"` で、`"starttls"` なら `startTls()` で接続を TLS に切り替えられる。`sni`、`alpn`、`allowHalfOpen` も指定できる。`opened` は、実際のリモートとローカルのアドレスと、ネゴシエートされた ALPN のプロトコルで解決する |
| `Performance` / `performance.now` | 対応（mark、measure、getEntries、PerformanceObserver、timeOrigin、Server-Timing を含む `fetch()` のリソースタイミング） |
| `SharedArrayBuffer` / `Atomics` | 対応（ワーカースレッドと共有できる。`Atomics.wait`、`notify`、`waitAsync` がある。growable にできるのは Ekuma だけ） |
| `structuredClone` | 対応（HTML の構造化シリアライズ。ArrayBuffer と MessagePort を転送できる） |
| `atob` / `btoa` | 対応 |
| `setTimeout` / `setInterval` / `queueMicrotask` | 対応 |
| `navigator` | 対応（`userAgent`。Node.js 互換を有効にすると Node の `Navigator` になり、`hardwareConcurrency`、`language`、`languages`、`platform`、`locks` を持つ） |
| `navigator.locks` / `LockManager` / `Lock` | Node.js 互換を有効にすると対応（Node の Web Locks の実装。1 つの Runtime から生まれたワーカースレッドどうしでは共有し、独立した Runtime の間では共有しない） |
| `reportError` / `onerror` / `onunhandledrejection` | 対応 |
| `CountQueuingStrategy` / `ByteLengthQueuingStrategy` | 対応 |
| `WebAssembly` | 対応（compile、instantiate、validate、ストリーミング。Ekuma では共有メモリがない） |
| `console` | 対応（Console Standard の 19 の操作すべて。表示と書式は Node.js 互換） |

## ランタイムに location とオリジンを与える {#give-the-runtime-a-location-and-an-origin}

ランタイムは自分の URL を持ちません。オリジンは不透明（opaque）で、文字列にすると `"null"` になり、`fetch()` と `Request` は相対 URL を受け取ると `TypeError` を投げます。Go の `ramune.WithLocation(url)`、または `ramune run` と `ramune repl` の `--location <url>` を使うと、Deno の `--location` と同じように、ランタイムに URL を与えられます。URL は `http` か `https` の絶対 URL でなければなりません。

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.WithLocation("https://example.com/app/"))
rt.Eval(`location.origin`)              // "https://example.com"
rt.Eval(`new Request("api/items").url`) // "https://example.com/app/api/items"
```

- `globalThis.location` は、Web Worker と同じく読み取り専用の `WorkerLocation` です。
- `fetch()`、`Request`、`Response.redirect()`、`new WebSocket()` は、相対 URL をこの URL を基準に解決します。
- `URL.createObjectURL()` が作る `blob:` URL と、`BroadcastChannel` のメッセージのオリジンは、この URL のオリジンになります。

## WPT への準拠を確かめる {#check-wpt-conformance}

Ramune の Web API の実装は、[Web Platform Tests](https://github.com/web-platform-tests/wpt)（WPT、英語）のテストスイートで検証しています。

```bash
make test-wpt   # WPT の準拠テストを実行する
```

ランナーは、下の表のカテゴリにある `.any.js` のテスト（`.https` と idlharness のテストを含む）を 1 つずつ、WinterTC と Node.js の API を備えたランタイムに読み込みます。サブテストはすべて数え、読み込めなかったテストや、最後まで終わらなかったテストは失敗として扱います。**表の数値は、既定のエンジンである Ekuma のものです。** JavaScriptCore では、62561 のサブテストのうち 55365 が通ります（88.5%）。JavaScriptCore が通り、Ekuma が落とすのは次のテストです。

- WebAssembly の共有メモリを必要とする compression、scripting、WebAssembly のテスト
- そのほかの WebAssembly のテスト（JS String Builtins、JS Promise Integration、例外処理の `Tag` と `Exception`、リサイズできるバッファ、wazero が拒否する空のモジュール名からの import）
- 変更できないグローバルプロトタイプを必要とするテスト 1 つ

逆に、JavaScriptCore が落とすテストのうち 4 つは Ekuma が通ります。WebAssembly のガベージコレクションの提案を対象にしたテストのうち 3 つは、Ekuma ではアサーションを 1 つも実行しないので、数に入れていません。

残りの失敗の多くは、次のいくつかに分けられます。

- 草案の `.tentative` テスト：WebCryptoAPI の失敗 5978 件すべて（Modern Algorithms の草案、Ed448、X448）と、WebAssembly の失敗の半分（ESM との統合、型のリフレクション、共有メモリ、例外処理）がこれに当たります。
- Blob と File の type を MIME タイプとして解析すること（mimesniff）：File API はこれを採用していません（[w3c/FileAPI#43](https://github.com/w3c/FileAPI/issues/43)）。
- 禁止リクエストヘッダー（fetch/api/headers の大半）と HTTP キャッシュ（fetch/api/request の大半）：サーバーのランタイムは禁止リクエストヘッダーを制限せず、`fetch()` は HTTP キャッシュを持ちません。
- `XMLHttpRequest`、Web Worker、共有の `WebAssembly.Memory` から作る `SharedArrayBuffer`：ここではどちらのエンジンも対応していません。
- 同梱の urlpattern-polyfill より新しい URLPattern の機能。
- タイマーのハンドル：Node.js の API があると、`setTimeout` と `setInterval` は Node.js や Bun と同じく、数値ではなく Node の `Timeout` オブジェクトを返します（webidl のサブテスト 1 つ）。

| カテゴリ | 成功 | サブテスト | 成功率 |
|----------|-----:|-----------:|-------:|
| encoding | 11692 | 11790 | 99.2% |
| url | 4818 | 4818 | 100% |
| urlpattern | 757 | 809 | 93.6% |
| dom/abort | 35 | 35 | 100% |
| dom/events | 41 | 41 | 100% |
| dom (idlharness) | 219 | 219 | 100% |
| web-locks | 114 | 119 | 95.8% |
| compression | 320 | 336 | 95.2% |
| streams | 1404 | 1416 | 99.2% |
| webmessaging | 53 | 58 | 91.4% |
| FileAPI | 523 | 555 | 94.2% |
| hr-time | 34 | 36 | 94.4% |
| performance-timeline | 98 | 100 | 98.0% |
| resource-timing | 82 | 86 | 95.3% |
| user-timing | 117 | 117 | 100% |
| html/webappapis/atob | 380 | 380 | 100% |
| html/webappapis/timers | 10 | 10 | 100% |
| html/webappapis/microtask-queuing | 6 | 6 | 100% |
| html/webappapis/structured-clone | 133 | 134 | 99.3% |
| html/webappapis/scripting | 5 | 9 | 55.6% |
| html/webappapis/system-state-and-capabilities | 7 | 12 | 58.3% |
| html/infrastructure/safe-passing-of-structured-data | 133 | 134 | 99.3% |
| fetch/api/headers | 178 | 286 | 62.2% |
| fetch/api/request | 296 | 427 | 69.3% |
| fetch/api/response | 229 | 231 | 99.1% |
| fetch/api/body | 23 | 23 | 100% |
| fetch/api (idlharness) | 149 | 150 | 99.3% |
| fetch/data-urls | 154 | 154 | 100% |
| fetch/range | 33 | 36 | 91.7% |
| xhr/formdata | 39 | 39 | 100% |
| mimesniff/mime-types | 1294 | 1898 | 68.2% |
| console | 51 | 51 | 100% |
| webidl | 296 | 303 | 97.7% |
| wasm/jsapi | 1018 | 1163 | 87.5% |
| wasm/webapi | 280 | 284 | 98.6% |
| WebCryptoAPI | 29989 | 35967 | 83.4% |
| websockets | 227 | 294 | 77.2% |
| **合計** | **55237** | **62526** | **88.3%** |

実行には WPT のチェックアウト（`test/wpt/`）が必要です。準備の手順は `make test-wpt` の出力に表示されます。

## 次のステップ {#next-steps}

- [Node.js 互換性](node.md)：Node のコアモジュールと、ファイルを読み込む `require()`。
- [Ramune と Bun の API](bun.md)：サーバー、ファイル、パスワード、ビルド、SQLite のヘルパー。
- [動作要件と制限](limitations.md)：WebAssembly の制限と、エンジンごとの制限。
- [CLI コマンド](cli.md#ramune-run)：`--location` フラグ。

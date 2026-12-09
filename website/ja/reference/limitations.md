# 動作要件と制限

このページは、互換性の境界をまとめたものです。Ramune を動かすのに何が必要か、どのエンジンがどこで動くか、どこを現時点で意図して制限しているかを載せています。エンジンを選ぶ前や、ワーカー、ネイティブモジュール、WebAssembly を使うサーバーをデプロイする前に確かめてください。

## 動作要件 {#requirements}

| | Ekuma エンジン（既定） | JSC エンジン（`-tags jsc`） |
|---|---|---|
| **Go** | 1.27.1+ | 1.27.1+ |
| **プラットフォーム** | macOS、Linux、Windows | macOS、Linux |
| **システムへの依存** | なし | macOS：なし。Linux：`apt install libjavascriptcoregtk-4.1-dev` |

Go のバージョンの要件は `go.mod` に従います。`go.mod` の go ディレクティブは `go 1.27.1` なので、Go 1.27.1 以降（Go 1.27 系か、それより新しいもの）を使ってください。

ツールはすべて組み込みです。`check`、`fmt`、`lint`、TypeScript のトランスパイルに、外部の依存は要りません。Ramune 自身がパッケージをインストールするときは npm レジストリから直接取得するので、npm や bun の CLI は要りません。例外は別コマンドの `ramune x` で、実行するパッケージのインストールに、`bun` があればそれを、なければ `npm` を使います。

## 既知の制限 {#known-limitations}

### N-API とネイティブアドオン {#n-api-and-native-addons}

N-API とネイティブアドオンには対応していません。`.node` のネイティブバイナリを必要とするパッケージ（たとえば `bcrypt`、`sharp`、`better-sqlite3`）は動きません。代わりに、純粋な JavaScript で書かれたパッケージを使ってください。

### 自分のサーバーへの fetch {#http-self-fetch}

`Ramune.serve()` のハンドラは、自分のサーバーに fetch できません。サーバーと fetch が同じ JavaScript のコンテキストを必要とするので、デッドロックします。

### Windows でのエンジン {#windows-backend}

Windows には JSC のエンジンがありません。Windows のビルドは、既定のエンジンである Ekuma で動きます。

システムのエラーには、Windows の Node.js と同じく、libuv が Windows で付けるコードが付きます。たとえば、ファイルがないときは `ENOENT` で、`errno` は -4058 です。`os.userInfo()` の `uid` と `gid` は -1、`shell` は `null` で、これも Windows の Node.js と同じです。

### JSC での複数ワーカーのスケーリング {#multi-worker-scaling-on-jsc}

macOS では、JSC の JIT の競合と purego の FFI のオーバーヘッドのため、3〜4 ワーカーあたりでスケーリングが頭打ちになります。Linux（`libjavascriptcoregtk`）では違う結果になるかもしれません。

### Ekuma エンジン {#ekuma-backend}

Ekuma には JIT がないので、CPU 負荷の高い JavaScript は JSC より遅くなります（「[性能](performance.md#ekuma-backend-no-jit-pure-go)」を参照）。ほかに次の制限があります。

- `WebAssembly` は wazero のインタプリタで動き、JSC より数十倍遅くなります。
- WebAssembly には、共有メモリも `Memory.prototype.toResizableBuffer()` もありません。どちらにも、モジュールのメモリを共有するバッファが必要ですが、Ekuma はそれを作れません。
- `ResourceLimits` で効くのは `MaxExecutionTime` だけです。メモリ、スタック、GC の制限は無視されます。
- V8 のスタックトレース API（`Error.captureStackTrace`、`Error.stackTraceLimit`、CallSite オブジェクトを使う `Error.prepareStackTrace`）は、Ekuma のトレースの上で動きます。Ekuma のトレースに残る呼び出しは、最大 16 個です。
- `captureStackTrace` は、コンストラクタでない `constructorOpt` を名前で照合します。CallSite には `getThis`、`getFunction`、eval の由来（eval origin）がありません。

### 2.52 より前の JavaScriptCore でのワーカーの停止 {#worker-termination-on-javascriptcore-before-252}

Ramune は、JavaScriptCore の実行時間の制限を使ってワーカーを止めます。この制限は、スクリプトの実行を 1 回ずつ数えます。ところが、2.52 より前の WebKitGTK と WPE（たとえば Ubuntu 22.04 の `libjavascriptcoregtk-4.0` 2.50）は、マイクロタスクを 1 つずつ別の実行として動かします。

そのため、マイクロタスクだけでループするワーカー（再帰する `queueMicrotask` や Promise の連鎖など）は、1 つのマイクロタスクが CPU 時間で 20 ms 動き続けるまで、`worker.terminate()` では止まりません。`Runtime.Close()` は、そのワーカーを待ちます。1 つの関数の中で回るループは、ほかの環境と同じように止まります。

### ネイティブモジュールのインスタンスの寿命 {#native-module-instance-lifecycle}

JavaScript に返した構造体のインスタンスは、JavaScript のオブジェクトがガベージコレクションで回収されても、自動では解放されません。インスタンスが片付くのは、`Runtime.Close()` を呼んだときです。短命な構造体のインスタンスを大量に作る、長時間動くサーバーでは、メモリ使用量が増えることがあります。

## 次のステップ {#next-steps}

- [エンジンを選ぶ](../backends.md)：プラットフォームと依存の観点から見た得失。
- [性能](performance.md)：計測で見るエンジンの違い。
- [Node.js 互換性](node.md)：ネイティブアドオンがなくても使えるモジュールの対応状況。
- [CLI コマンド](cli.md)：上の要件に関わるツール。

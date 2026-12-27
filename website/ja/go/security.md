# 信頼できないコードを安全に動かす

顧客が JavaScript をアップロードできるプラットフォームでは、そのコードを動かしつつ、マシンそのものは明け渡さないようにする必要があります。Ramune には、重ねて使える層がそろっています。既定ですべてを拒否する権限ポリシー、その権限を確かめる Go のブリッジ、実行時間の上限、そして外壁としての Docker です。各層が何を防ぎ、何を防がないかを、このページで説明します。防がないものを知っておくことも、防ぐものと同じくらい大事です。

## 4 つの層 {#the-layers-at-a-glance}

| 層 | 内容 | 使えるエンジン |
|----|------|----------------|
| 1. I/O を持たないエンジン | エンジン自体は、ファイル、ネットワーク、プロセスにアクセスする手段を持たない。コードがホストに触れられるのは、Ramune が登録した Go の関数を通したときだけ | Ekuma（既定のエンジン） |
| 2. 権限で守られたブリッジ | そうした関数は、どれもまず Go の側で `Read`、`Write`、`Net`、`Env`、`Run` の権限を確かめる | 両方 |
| 3. 実行時間の上限 | `MaxExecutionTime` と `EvalWithContext` が、暴走したスクリプトを止める | Ekuma |
| 4. Docker サンドボックス | カーネルレベルの隔離、メモリの上限、必要ならネットワークの遮断を備えたコンテナの中で、スクリプトを動かす | 両方（Docker が必要） |

## 権限を設定する {#set-permissions}

`Permissions` には 5 つのスイッチ（`Read`、`Write`、`Net`、`Env`、`Run`）があり、それぞれ `PermGranted` か `PermDenied` を取ります。さらに、許可したスイッチの範囲を絞る許可リストがあります。

```go
rt, _ := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(&ramune.Permissions{
        Read:      ramune.PermGranted,
        ReadPaths: []string{"/tmp", "/var/data"},
        Write:     ramune.PermDenied,
        Net:       ramune.PermDenied,
    }),
)
```

| スイッチ | 許可リスト | 対象 |
|----------|------------|------|
| `Read` | `ReadPaths` | ファイルとディレクトリの読み取り |
| `Write` | `WritePaths` | ファイルの書き込み |
| `Net` | `NetHosts` | `fetch`、ソケット、DNS。ホストの指定はそのサブドメインも含む。ポートを書けばそのポートだけ、書かなければすべてのポートが対象になる |
| `Env` | `EnvVars` | 環境変数の読み取り |
| `Run` | `RunCmds` | 子プロセスの実行 |

許可したスイッチの許可リストが空なら、すべてを許可します。パスは、ファイルシステムが解決した形で比較します。

!!! warning "ゼロ値はすべてを許可する"
    `PermGranted` がゼロ値なので、`&ramune.Permissions{}` はすべての権限を与えます。`ramune.SandboxPermissions()`（すべて拒否）から始めて、必要なものだけを開けてください。すべてを許可すると明示したいときは、`ramune.AllPermissions()` を使います。

拒否された呼び出しは、JavaScript の中で例外を投げます。

```text
Error: PermissionDenied: read access to '/etc/hosts'. Use --allow-read to grant
```

自分で書く Go の関数でも、同じ確認ができます。`Permissions` の値には `CheckRead`、`CheckWrite`、`CheckNet`、`CheckRun`、`CheckEnv` があり、`DeniesFS()` はファイルへのアクセスが制限されているかを返します。これを使えば、確認を素通りしてしまう独自のファイルシステムアクセスを閉じられます。

## プロセス内にサンドボックスを作る {#build-an-in-process-sandbox}

既定の Ekuma エンジンなら、`SandboxPermissions()` と `WithResourceLimits` を組み合わせるだけで、層を重ねたサンドボックスが 1 つのプロセスの中にできます。Docker は要りません。

```go
rt, err := ramune.New(
    ramune.NodeCompat(),
    ramune.WithPermissions(ramune.SandboxPermissions()), // 既定ですべての I/O を拒否する
    ramune.WithResourceLimits(ramune.ResourceLimits{
        MaxExecutionTime: 5 * time.Second, // 暴走したスクリプトを止める
    }),
)
```

それぞれの部分の役割は次のとおりです。

1. **I/O を持たないエンジン。** Ekuma は Go で書かれた JavaScript エンジンで、ファイル、ネットワーク、プロセスの API を自前では持ちません。スクリプトも、スクリプトが wazero のインタプリタ（機械語を生成しない）上でインスタンス化する WebAssembly モジュールも、ホストに触れられるのは Ramune が登録した Go の関数を通したときだけです。
2. **権限で守られた Go のブリッジ。** そうした関数（`fs.readFile`、`fetch`、`child_process.spawn` など）は、何かをする前に、Go の側で `CheckRead`、`CheckWrite`、`CheckNet`、`CheckRun`、`CheckEnv` のいずれかを確かめます。この関門は両方のエンジンに共通です。
3. **実行時間の上限。** ランタイムの持ち時間が尽きると、`MaxExecutionTime` は実行中のスクリプトを、次のループの繰り返しか関数呼び出しの時点で止めます。WebAssembly の実行も止まります。呼び出しは `context.DeadlineExceeded` を包んだエラーを返します。呼び出しごとの期限には `EvalWithContext` を使います。こちらはコンテキストが終わるとスクリプトを止めます。スクリプトを止めたランタイムはもう使えないので、閉じて新しく作ってください。深い再帰は、プロセスを落とさずに、捕捉できる `RangeError` を投げます。

`MaxExecutionTime` は `New` から数えるので、一度発動したランタイムは使い切りです。以後の呼び出しは、どれもすぐに失敗します。信頼できないコードを実行するたびに、新しいランタイムを作ってください。`EvalWithContext` なら、期限を過ぎるスクリプトが出るまで、同じランタイムを使い続けられます。

### 例：テナントのスクリプトを動かす {#example-run-a-tenants-script}

次の関数は、テナントのスクリプトごとに新しいランタイムを作ります。ネットワークは 1 つのホストにだけ許可し、Go の関数を 1 つ提供し、タイムアウトをわかりやすいエラーに変えます。

```go
func RunTenant(code string) (string, error) {
    rt, err := ramune.New(
        ramune.NodeCompat(),
        // すべてを拒否し、テナントに必要なものだけを許可する。
        ramune.WithPermissions(&ramune.Permissions{
            Read:     ramune.PermDenied,
            Write:    ramune.PermDenied,
            Net:      ramune.PermGranted,
            NetHosts: []string{"api.example.com"},
            Env:      ramune.PermDenied,
            Run:      ramune.PermDenied,
        }),
        ramune.WithResourceLimits(ramune.ResourceLimits{
            MaxExecutionTime: 2 * time.Second, // New から数える
        }),
    )
    if err != nil {
        return "", err
    }
    defer rt.Close()

    // テナントが呼べる Go の関数。入力は自分で確かめる。
    rt.RegisterFunc("lookupPlan", func(args []any) (any, error) {
        id, ok := args[0].(string)
        if !ok {
            return nil, errors.New("lookupPlan: id must be a string")
        }
        return map[string]any{"id": id, "tier": "free"}, nil
    })

    val, err := rt.EvalAsync(code)
    if err != nil {
        if errors.Is(err, context.DeadlineExceeded) {
            return "", errors.New("tenant script ran out of time")
        }
        return "", err
    }
    defer val.Close()
    return val.String(), nil
}
```

実行すると、次のようになります。

```go
RunTenant(`JSON.stringify(lookupPlan("t-42"))`)             // {"id":"t-42","tier":"free"}
RunTenant(`require('fs').readFileSync('/etc/hosts', 'utf8')`) // PermissionDenied: read access to '/etc/hosts'
RunTenant(`(() => { while (true) {} })()`)                   // tenant script ran out of time
```

登録する Go の関数は、どれも悪意のある入力の入り口として扱ってください。Ramune が権限を確かめるのは、Ramune 自身のファイル、ネットワーク、プロセスの関数だけです。あなたの関数がスクリプトに代わって何をするかまでは、Ramune には確かめられません。関数の引数を検証し、関数にできることは必要最小限にとどめてください。

### この構成で防げないもの {#what-this-does-not-protect-against}

- **メモリの上限はありません。** `MaxMemoryBytes`、`MaxStackBytes`、`GCThresholdBytes` は無視されるので、スクリプトはプロセスのメモリが尽きるまで確保を続けられます。それが問題になるなら、悪意のあるコードは専用のプロセスで、OS の制限（cgroups、Docker サンドボックス）の下で動かしてください。
- **メモリの境界はありません。** Ekuma はあなたのプロセスの中で動き、Go のヒープを共有します。WebAssembly のサンドボックスと違って、エンジンとあなたのプログラムのあいだに境界はありません。
- **パスは、確かめてから開きます。** 権限がパスを確かめたあと、システムコールがパスをもう一度たどります。その間にシンボリックリンクを差し替えるスクリプトは（ワーカースレッドや非同期の fs 呼び出しを使って）、許可したパスの外のファイルに届くことがあります。悪意のあるコードは、コンテナが境界になる Docker サンドボックスで動かしてください。
- **プールの公平さはベストエフォートです。** `RuntimePool` ではワーカーが処理の途中で順番を譲らないので、CPU を使い続けるテナントがいると、ほかのテナントが待たされ続けることがあります。

### JavaScriptCore の場合 {#compare-with-javascriptcore}

JavaScriptCore（`-tags jsc`）も権限（第 2 層）は守ります。向いているのは、コードを最初から信頼できる用途です。一方、`ResourceLimits` は無視されます。`EvalWithContext` も、すでに動いているスクリプトは止められません（開始前にコンテキストを確かめるだけです）。また、JIT が RWX のページを使います。一般によく監査されているとはいえ、攻撃対象領域は広くなります。信頼できないコードには Ekuma を使ってください。

## 外壁として Docker を重ねる {#add-docker-as-an-outer-wall}

Docker サンドボックスは、ここまでの層すべての外側にある OS レベルの層です。カーネルレベルの隔離（namespaces、cgroups、seccomp）やメモリの上限が必要なとき、あるいは自分で管理していないバイナリを動かすときに使います。

`SandboxRuntime` は、あなたの Go のバイナリそのものをコンテナの中で起動し直すので、登録した Go の関数がコンテナの中でも使えます。

```go
rt := ramune.NewSandboxRuntime(ramune.NodeCompat())

// Go の関数はコンテナの中でも使える。
rt.RegisterFunc("multiply", func(args []any) (any, error) {
    return args[0].(float64) * args[1].(float64), nil
})

// 最初に呼ぶこと。サンドボックスのワーカーとして再実行されたときの処理を受け持つ。
if ramune.HandleSandboxWorker(rt) {
    return
}

result, err := rt.SandboxRun("script.js", ramune.SandboxConfig{
    Image:     "ubuntu:24.04",
    MemoryMB:  512,
    NoNetwork: true,
    Timeout:   30 * time.Second,
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(result.Stdout)
```

`SandboxEval(code, cfg)` は、ファイルの代わりにコードの文字列を評価します。`ramune.SandboxAvailable()` は、Docker に接続できるかどうかを返します。結果には `ExitCode`、`Stdout`、`Stderr` があります。

`SandboxConfig` のフィールドは次のとおりです。

| フィールド | 意味 |
|------------|------|
| `Image` | Docker イメージ（既定は `ubuntu:24.04`） |
| `Timeout` | 最大実行時間（既定は 60 秒） |
| `MemoryMB` | コンテナのメモリ上限（MB 単位。0 なら無制限） |
| `CPUs` | CPU の上限。たとえば `1.5`（0 なら無制限） |
| `NoNetwork` | ネットワークをすべて遮断する |
| `Network` | 名前付きの Docker ネットワークにつなぎ、ほかのサービスに届くようにする |
| `ExtraHosts` | ホスト名と IP アドレスの対応（`"hostname:ip"`） |
| `Mounts` | 追加のバインドマウント（`"host:container[:ro]"`） |
| `Env` | コンテナに渡す追加の環境変数 |
| `SocketPath` | Docker のソケットのパスを上書きする |

コマンドラインから使う方法は「[信頼できないコードを隔離する](../cli/sandbox.md)」を参照してください。

### JavaScript から Docker を操作する {#drive-docker-from-javascript}

サンドボックスとは別に、`DockerModule()` を使うと、スクリプトから Docker Engine API を操作できます。クライアントは dockerode 形式です。

```go
rt, _ := ramune.New(ramune.NodeCompat(), ramune.DockerModule())
```

```js
const Docker = require('dockerode');
const docker = new Docker();
await docker.ping();

const container = await docker.createContainer({ Image: 'alpine:latest', Cmd: ['echo', 'hello'] });
await container.start();
const { StatusCode } = await container.wait();
```

使える操作は `ping`、`pull`、`createContainer`、`start`、`stop`、`remove`、`wait`、`inspect`、`logs`、`createNetwork`、`removeNetwork` です。モジュールは、最初に `require('dockerode')` したときに読み込まれます。

!!! warning "信頼できないコードには渡さない"
    Docker と通信できるスクリプトはコンテナを起動できるので、ホストの上でほぼ何でもできてしまいます。`DockerModule()` は自分のスクリプトにだけ使ってください。

## 次のステップ {#next-steps}

- [コンソール、GC、制限](config.md)：エンジンごとの `ResourceLimits` の効き方。
- [信頼できないコードを隔離する](../cli/sandbox.md)：同じ権限と Docker サンドボックスを CLI から使う。
- [すべてのコアを使う](pool.md)：プールの公平さについての注意。
- [エンジンを選ぶ](../backends.md)

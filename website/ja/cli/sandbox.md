# 信頼できないコードを隔離する

自分で書いていないスクリプトを、許可したアクセスだけで動かせます。`--sandbox` は、Ramune のプロセスの中で、ファイル、ネットワーク、環境変数、サブプロセスへのアクセスを拒否します。`--docker` は、スクリプトを使い捨てのコンテナの中で動かします。Ramune を組み込んだ Go のプログラムでも同じ制御が使え、実行時間の上限も設けられます。「[信頼できないコードを安全に動かす](../go/security.md)」を参照してください。

## `--sandbox` ですべてを拒否する {#deny-everything-with---sandbox}

```ts title="app.ts"
import { readFileSync } from "node:fs";

for (const file of ["data/greeting.txt", "other.txt"]) {
  try {
    console.log(file, "->", readFileSync(file, "utf8").trim());
  } catch (e) {
    console.log(file, "->", (e as Error).message);
  }
}
```

```console
$ ramune run app.ts
data/greeting.txt -> hello from data
other.txt -> secret
$ ramune run --sandbox app.ts
data/greeting.txt -> PermissionDenied: read access to 'data/greeting.txt'. Use --allow-read to grant
other.txt -> PermissionDenied: read access to 'other.txt'. Use --allow-read to grant
```

`--sandbox` がなければ、Node.js や Bun と同じく、スクリプトは実行したユーザーにできることを何でもできます。`--sandbox` を付けると、ファイル、ネットワーク、環境変数、プロセスへのアクセスは、許可するまですべて失敗します。計算と出力はそのままできます。`ramune serve` の下なら、`env.KV` と `env.DB` も使えます。

## スクリプトに必要なものだけを許可する {#allow-what-the-script-needs}

```console
$ ramune run --sandbox --allow-read=./data app.ts
data/greeting.txt -> hello from data
other.txt -> PermissionDenied: read access to 'other.txt'
```

| フラグ | 許可するもの |
|---|---|
| `--allow-read=<paths>` | これらのファイルと、これらのディレクトリの中にあるものすべての読み込み |
| `--allow-write=<paths>` | これらのファイルと、これらのディレクトリの中にあるものすべてへの書き込み |
| `--allow-net=<hosts>` | これらのホストへの接続と、そのアドレスの名前解決 |
| `--allow-env=<names>` | これらの環境変数の読み取り |
| `--allow-run=<programs>` | これらのプログラムの起動 |

複数の値はカンマで区切ります（`--allow-net=api.example.com,cdn.example.com`）。ある種類のアクセスをすべて許可するには、`true` を指定します（`--allow-read=true`）。

!!! note "`ramune run` では `--allow-*` に `--sandbox` が必要"
    `--sandbox` がなければすべてが許可され、`ramune run` は `--allow-*` フラグを無視します。

### パス {#paths}

- パスを指定すると、そのパス自身と、その下にあるものすべてが許可されます。相対パスは、カレントディレクトリを基準にします。
- Ramune はシンボリックリンクを解決してからパスを比べるので、許可したディレクトリの中にあるリンクを使っても、外のファイルは開けません。まだ存在しないファイルを指すリンクは、そのリンクを通して書き込んだときに作られるファイルまでたどります。新しく作るリンクの相対的なリンク先は、ファイルシステムと同じく、リンクのあるディレクトリを基準に確かめます。
- サンドボックスは、プログラムが import や require で読み込むファイルも確かめます。複数のファイルからなるプログラムには、それらのファイルを読む許可が必要です（`ramune run --sandbox --allow-read=. app.ts`）。

!!! warning "0.24.2 以降を使ってください"
    Ramune 0.24.1 以前には、2 つの問題がありました。まだ存在しないファイルを指すリンクをたどらなかったことと、新しく作る相対リンクのリンク先を、リンクのあるディレクトリではなくカレントディレクトリを基準に確かめていたことです。そのため、サンドボックスの中のプログラムが、こうしたリンクを通して、書き込みを許可したディレクトリの外に書き込めました。0.24.2 で両方とも直っています。

### ホスト {#hosts}

```ts title="net.ts"
for (const url of ["http://127.0.0.1:3999/", "https://example.com/"]) {
  try {
    const res = await fetch(url);
    console.log(url, "->", res.status, (await res.text()).trim());
  } catch (e) {
    console.log(url, "->", (e as Error).message, "|", String((e as Error).cause));
  }
}
```

```console
$ ramune run --sandbox --allow-net=127.0.0.1:3999 net.ts
http://127.0.0.1:3999/ -> 200 local ok
https://example.com/ -> fetch failed | Error: PermissionDenied: network access to 'example.com:443'
```

（ポート 3999 では、ローカルのテスト用サーバーが `local ok` と応答しています。）

- `example.com` を許可すると、`api.example.com` のようなサブドメインも許可されます。
- `host:port` は、そのポートだけを許可します。ポートを書かないホストは、すべてのポートを許可します。
- 許可されていない `fetch()` は、接続する前に `TypeError: fetch failed` で reject されます。理由はエラーの `cause` に入ります。

### 環境変数 {#environment-variables}

```ts title="env.ts"
console.log("REGION:", process.env.REGION);
console.log("TOKEN:", process.env.TOKEN);
```

```console
$ REGION=eu TOKEN=t0k ramune run --sandbox --allow-env=REGION env.ts
REGION: eu
TOKEN: undefined
```

許可していない変数は、設定されていないかのように `undefined` になります。

### プログラム {#programs}

```ts title="run.ts"
import { spawnSync, execSync } from "node:child_process";

try {
  console.log("spawn:", spawnSync("echo", ["hi"]).stdout.toString().trim());
} catch (e) {
  console.log("spawn:", (e as Error).message);
}
try {
  console.log("exec:", execSync("echo hi").toString().trim());
} catch (e) {
  console.log("exec:", (e as Error).message);
}
```

```console
$ ramune run --sandbox --allow-run=echo run.ts
spawn: hi
exec: PermissionDenied: run '/bin/sh'
```

プログラムを許可するかどうかは、スクリプトがそのプログラムを起動するときの名前で決まります。`exec()`、`execSync()`、`shell` オプションは `/bin/sh` を起動するので、`--allow-run=/bin/sh` が必要です。これを許すと、シェルのコマンドは何でも動きます。

## サーバーをサンドボックスで動かす {#sandbox-a-server}

`ramune serve` も同じフラグを受け付けます。

```bash
ramune serve --sandbox --allow-net=api.example.com worker.ts
```

あるいは、`ramune.toml` の `[permissions]` テーブルにポリシーを書きます。

```toml title="ramune.toml"
[permissions]
net_hosts = ["api.example.com"]
read = "denied"
write = "denied"
env = "denied"
run = "denied"
```

- `net`、`read`、`write`、`env`、`run` は、それぞれ `"granted"`（書かなかったキーの既定値）か `"denied"` です。
- `net_hosts`、`read_paths`、`write_paths`、`env_vars`、`run_cmds` は、`--allow-*` フラグと同じく、並べたものだけを許可します。
- `--allow-*` フラグを指定すると、その種類のアクセスについては、テーブルの設定がフラグの指定に置き換わります。
- `--sandbox` を付けると、テーブルは無視されます。すべてが拒否された状態から始まり、許可するのは `--allow-*` フラグだけです。
- `--sandbox` も `[permissions]` テーブルもなければ、すべてが許可され、`--allow-*` フラグは無視されます。

`env.KV`、`env.DB`、`env.SECRETS` は、サンドボックスの中でも使えます。Ramune がスクリプトの権限の外側で、Go から提供しているからです。`ramune.toml` のほかの項目は、「[Workers 形式のハンドラを動かす](serve.md#configure-with-ramunetoml)」にあります。

## サンドボックスが守る範囲 {#know-what-the-sandbox-covers}

- **外へ出る経路は、すべて Go を通ります。** 既定のエンジンの Ekuma は、ファイル、ネットワーク、プロセスの API を自前では持ちません。スクリプトがシステムに触れられるのは、Ramune が登録した Go の関数を通したときだけです。その関数は、動く前に権限を確かめます。WebAssembly のモジュールは wazero のインタプリタで動き、スクリプトが渡したものしか受け取れません。
- **パスは、確かめてから開きます。** Ramune はパスが許可したディレクトリの中にあるかを確かめ、そのあとシステムコールがパスをもう一度たどります。その間にシンボリックリンクを差し替えるスクリプトは、ワーカースレッドや非同期の fs 呼び出しを使うと、許可したディレクトリの外のファイルに届くことがあります。悪意があるかもしれないコードは `--docker` で動かしてください。
- **CLI からは、時間やメモリに上限を設けられません。** スクリプトは、いつまでもループし続けることも、プロセスのメモリが尽きるまで確保し続けることもできます。Go からなら、Ekuma では `WithResourceLimits` で、時間の上限を過ぎたスクリプトを止められます。「[信頼できないコードを安全に動かす](../go/security.md)」を参照してください。
- **プロセスは 1 つです。** スクリプトは Ramune と同じプロセスで動きます。もう 1 つ境界が欲しいなら、`--docker` でコンテナの中で動かしてください。
- **JavaScriptCore**（`-tags jsc`）も同じ権限を確かめます。ただし、JIT があるぶん攻撃対象領域が広く、Go から設定した時間の上限も無視します。信頼できないコードには Ekuma を使ってください。

## `--docker` でスクリプトをコンテナの中で動かす {#run-a-script-in-a-container-with---docker}

```bash
ramune run --docker app.ts                          # ubuntu:24.04 の中で動かす
ramune run --docker --docker-image node:22 app.ts   # 別のイメージで動かす
ramune run --docker --docker-memory 512 app.ts      # メモリの上限を 512 MB にする
ramune run --docker --docker-no-network app.ts      # ネットワークなしで動かす
ramune run --docker --docker-network mynet app.ts   # Docker のネットワークにつなぐ
```

Ramune はイメージからコンテナを起動します（必要ならイメージを pull します）。自分自身を `/usr/local/bin/ramune` に、スクリプトを `/work` の下に、どちらも読み取り専用でマウントし、そこでスクリプトを実行します。コンテナが終了するとスクリプトの出力を表示し、スクリプトの終了ステータスで終了して、コンテナを削除します。10 分を超えて動くスクリプトは止められます。

- 動いている Docker デーモンが必要です。Ramune は `DOCKER_HOST`（`unix://` か `tcp://`）を、設定されていなければ `/var/run/docker.sock` を使ってデーモンにつなぎます。
- スクリプトのファイルが必要で、標準入力（`-`）は使えません。マウントされるのはそのファイルだけで、ほかのローカルのファイルも `node_modules` も入りません。1 つのファイルで完結するスクリプトに使ってください。
- `--sandbox`、`--allow-*`、`-p`、スクリプトの引数は、コンテナの中には反映されません。
- コンテナには、Linux 向けにビルドした Ramune が必要です。Linux では、Ramune は自分のバイナリをマウントします。macOS では、最初に Ramune のソースから Go で Linux のバイナリをビルドし、キャッシュします。そのため、Go と、手元に clone した Ramune のリポジトリが必要です（clone したディレクトリの中で実行してください）。

Go からは、`SandboxRuntime` が同じ方法でスクリプトを動かし、登録した Go の関数をコンテナの中でも使えるようにします。「[信頼できないコードを安全に動かす](../go/security.md)」を参照してください。

## 次のステップ {#next-steps}

- [信頼できないコードを安全に動かす](../go/security.md)：Go から使う権限、時間の上限、テナントごとの `env`。
- [Workers 形式のハンドラを動かす](serve.md)：これらのフラグで守るサーバー。
- [スクリプトを実行する](run.md)：`ramune run` のそのほかの機能。

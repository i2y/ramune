# インストール

ビルド済みのバイナリをダウンロードすれば、1 分ほどで使い始められます。Go のツールチェーンは要りません。JavaScriptCore とその JIT、ほかのビルドタグ、より小さなバイナリが欲しいときは、代わりに `go install` でビルドします。

## ビルド済みのバイナリをインストールする {#install-a-prebuilt-binary}

[リリース](https://github.com/i2y/ramune/releases)ごとに、macOS（Apple シリコン）、Linux（x64 と arm64）、Windows（x64 と arm64）向けのアーカイブがあります。どのアーカイブにも、次の 3 つのファイルが入っています。

`ramune`
:   ランタイムと CLI です。`run`、`serve`、`eval`、`repl`、`test` のほか、パッケージの管理とビルドも受け持ちます。

`ramune-toolchain`
:   `ramune` が仕事を引き渡す開発ツールで、`check`、`fmt`、`lint`、`compile`、`transpile`、`typegen` を受け持ちます。`ramune` と同じディレクトリか、`PATH` の通った場所に置いてください（「[ツールチェーンのバイナリ](#the-toolchain-binary)」を参照）。

`THIRD_PARTY_NOTICES`
:   エンジンが埋め込んでいる Unicode とロケールのデータのライセンス表示です。バイナリを再配布するときは、このファイルも一緒に配布してください。

=== "macOS"

    ```bash
    VERSION=0.29.2
    curl -fsSL "https://github.com/i2y/ramune/releases/download/v$VERSION/ramune-$VERSION-darwin-arm64.tar.gz" | tar -xz
    sudo mv ramune ramune-toolchain /usr/local/bin/
    ```

=== "Linux"

    ```bash
    VERSION=0.29.2
    ARCH=x64   # または arm64
    curl -fsSL "https://github.com/i2y/ramune/releases/download/v$VERSION/ramune-$VERSION-linux-$ARCH.tar.gz" | tar -xz
    sudo mv ramune ramune-toolchain /usr/local/bin/
    ```

    Linux のバイナリは C ライブラリ（glibc）を動的にリンクしているので、glibc を使うシステムが必要です。`ramune compile` で作ったプログラムは静的なので、glibc は要りません。

=== "Windows"

    [リリースのページ](https://github.com/i2y/ramune/releases)から `ramune-0.29.2-win32-x64.zip`（または `ramune-0.29.2-win32-arm64.zip`）をダウンロードして展開し、そのフォルダを `PATH` に追加します。アーカイブには `ramune.exe`、`ramune-toolchain.exe`、`THIRD_PARTY_NOTICES` が入っています。

ビルド済みのバイナリは、どれも既定のエンジンである Ekuma で動きます。システムに JavaScript のライブラリが要らない代わりに、CPU のスループットでは JavaScriptCore に及びません。JavaScriptCore とその JIT を使うなら、[`go install -tags jsc` でインストール](#javascriptcore)してください。2 つのエンジンの比較は「[エンジンを選ぶ](backends.md)」にあります。

## go install でインストールする {#install-with-go-install}

`go install` を使うと、JavaScriptCore とその JIT、既定以外のビルドタグ、より小さなバイナリを選べます。Go の API を自分のプログラムに組み込むときも、こちらを使います。Go 1.27.1 以降が必要です。

### Ekuma（既定） {#ekuma-default}

```bash
go install github.com/i2y/ramune/cmd/ramune@latest
go install github.com/i2y/ramune/cmd/ramune-toolchain@latest  # check / fmt / lint / compile / transpile / typegen に使う
```

これらのコマンドは、既定のエンジンである [Ekuma](https://github.com/hajimehoshi/ekuma) でビルドします。Ekuma は Go だけで書かれた JavaScript エンジンで、ES2026 のほぼすべてを実装したバイトコードインタプリタです。cgo も JavaScript の共有ライブラリも要らないので、Windows、macOS、Linux と、Go のすべてのターゲットに向けてビルドできます。

その代わり、次の制約があります。

- JIT がないので、CPU 負荷の高いコードは JavaScriptCore より遅くなります（「[性能](reference/performance.md)」を参照）。
- `WebAssembly` は wazero のインタプリタで動き、JavaScriptCore より数十倍遅くなります。
- `ResourceLimits` で制限できるのは実行時間だけで、メモリは制限できません。

Ekuma は Unicode のデータを埋め込んでいて、その `Intl` は CLDR のすべてのロケールのデータを埋め込んでいます。配布するバイナリには、Unicode のライセンス表示と、ロケール、照合、暦、単語分割のデータの表示を含めなければなりません。Windows のバイナリには、さらに CLDR のタイムゾーンの表示も必要です（[Ekuma の README](https://github.com/hajimehoshi/ekuma#license)（英語）の License の節を参照）。リリースのアーカイブには、これらがすべて `THIRD_PARTY_NOTICES` として入っています。リポジトリをチェックアウトしてあれば、`scripts/ekuma-notices.sh <goos>` で出力できます。

### JavaScriptCore {#javascriptcore}

=== "macOS"

    JavaScriptCore は macOS に標準で入っているので、ほかにインストールするものはありません。

    ```bash
    go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
    ramune setup-jit   # JIT を有効にする（約 10 倍速くなる。推奨）
    ```

    `setup-jit` については「[macOS で JIT を使う](#use-the-jit-on-macos)」で説明します。

=== "Linux"

    先に JavaScriptCore のライブラリをインストールします。

    ```bash
    sudo apt install libjavascriptcoregtk-4.1-dev   # JavaScriptCore（必須）
    go install -tags jsc github.com/i2y/ramune/cmd/ramune@latest
    ```

    Ramune は起動時に、`/usr/lib` とそのマルチアーキテクチャ用のディレクトリから、`libjavascriptcoregtk` の 6.0、4.1、4.0 を探します。Linux では、JIT の設定は要りません。

1 つのプロセスで複数のランタイムを動かす機能（`RuntimePool`、`worker_threads`）は、cgo なしでそのまま動きます。`ramune-toolchain` にはタグが要らないので、「[Ekuma（既定）](#ekuma-default)」と同じようにインストールしてください。Windows には JavaScriptCore がありません。

### macOS で JIT を使う {#use-the-jit-on-macos}

macOS の JavaScriptCore は、JIT のエンタイトルメントを付けて署名したプログラムでしか JIT を有効にしません。署名がなくても `-tags jsc` のビルドは動きますが、JIT は使われません。`go install` はバイナリを置き換えるので、`go install` のたびに 1 回署名します。

```bash
ramune setup-jit
```

`setup-jit` は `PATH` 上の `ramune` を探し（なければ `$GOPATH/bin`、次に `~/go/bin`）、`com.apple.security.cs.allow-jit` と `com.apple.security.cs.allow-unsigned-executable-memory` のエンタイトルメントを付けて `codesign` で署名します。署名したファイルのパスを表示します。

Linux では設定するものはありません。Ekuma には JIT がありません。Ekuma のビルドで実行すると、次のように表示されます。

```console
$ ramune setup-jit
This ramune runs on Ekuma, which has no JIT. No setup needed.
A ramune built with -tags jsc runs on JavaScriptCore and its JIT.
```

??? info "リポジトリのチェックアウトからビルドする"
    `make build-cli-jsc` は `-tags jsc` で `./ramune-jsc` をビルドし、macOS では JIT のために署名します。`make build-cli` は Ekuma の `./ramune` をビルドします。

## ツールチェーンのバイナリ {#the-toolchain-binary}

`ramune` は起動を速く保つために、`check`、`fmt`、`lint`、`compile`、`transpile`、`typegen` を 2 つ目のバイナリ `ramune-toolchain`（約 150MB）に引き渡します。`ramune-toolchain` には、TypeScript のコンパイラ、リンター、TypeScript から Go へのトランスパイラが入っています。`ramune` はまず自分と同じディレクトリを探し、次に `PATH` を探します。見つからなければ、これらのコマンドは次のメッセージを出して止まります。

```text
ramune-toolchain not found. Install with `go install github.com/i2y/ramune/cmd/ramune-toolchain@latest` or rebuild from source with `make build-cli`.
```

`ramune run`、`serve`、`eval`、`repl`、`test` しか使わないなら、`ramune-toolchain` はまったく要りません。2 つのバイナリは、同じリリースのものをインストールしてください。

!!! note "`ramune compile` には Go も必要"
    `ramune compile` はコードを包む Go のプログラムを作り、`go build` でビルドします。そのため、`PATH` の通った場所に Go 1.27.1 以降が必要です。「[1 つのバイナリにコンパイルする](cli/compile.md)」を参照してください。

## バイナリを小さくする {#a-smaller-binary}

```bash
go install -tags nosqlite -ldflags="-s -w" github.com/i2y/ramune/cmd/ramune@latest
```

本体の `ramune` のバイナリは約 100MB です（`-tags jsc` なら約 90MB）。`-tags nosqlite` は `bun:sqlite` を除き、`-ldflags="-s -w"` はデバッグ情報を取り除きます。両方を使うと、`ramune` は約 70MB になります（`-tags jsc` なら約 60MB）。

SQLite を除くと、`ramune serve` には `env.DB` と `env.KV` を保存する場所がなくなります。`--no-sqlite` を付けて起動してください。

## インストールを確かめる {#check-the-install}

```console
$ ramune version

  ┏━┓┏━┓┏┳┓╻ ╻┏┓╻┏━╸  ○
  ┣┳┛┣━┫┃┃┃┃ ┃┃┗┫┣╸ ○
  ╹┗╸╹ ╹╹ ╹┗━┛╹ ╹┗━╸ 。
  0.29.2 · JS/TS runtime for Go (Ekuma)

```

最後の行に、バージョンとエンジンが表示されます。エンジンは `Ekuma` か、`-tags jsc` のビルドなら `JavaScriptCore` です。`go install` でビルドしたものは、モジュールのバージョン（`v0.29.2`）を表示します。`ramune help` は、すべてのコマンドを一覧にします。

## Agent Skill をインストールする {#install-the-agent-skill}

`ramune skills install` は [Agent Skill](https://agentskills.io/) を追加します。この Skill が、Claude Code や GitHub Copilot などの AI のコーディングエージェントに、Ramune の API と CLI の使い方を教えます。プロジェクトのルートで実行してください。

```console
$ ramune skills install
+ ramune skill installed
  /Users/you/.agents/skills/ramune/SKILL.md
  .claude/skills/ramune/SKILL.md
```

同じ `SKILL.md` を 2 か所に書き込みます。ホームディレクトリの `.agents/skills/ramune/` と、カレントディレクトリの `.claude/skills/ramune/` です。Ramune を更新したら、もう一度実行してファイルを新しくしてください。

## 動作要件 {#requirements}

| | Ekuma（既定） | JavaScriptCore（`-tags jsc`） |
|---|---|---|
| Go（`go install`、組み込み、`ramune compile` に必要） | 1.27.1+ | 1.27.1+ |
| プラットフォーム | macOS、Linux、Windows | macOS、Linux |
| システムへの依存 | なし（Linux の `ramune` CLI は glibc） | macOS：なし。Linux：`apt install libjavascriptcoregtk-4.1-dev` |

ツールはすべて組み込みです。`check`、`fmt`、`lint`、TypeScript のトランスパイルに、ほかのものは要りません。npm パッケージは npm レジストリから直接取得するので、npm や bun の CLI も要りません。

## 次のステップ {#next-steps}

- [クイックスタート](quickstart.md)：初めての TypeScript のファイルを実行し、テストし、コンパイルする。
- [エンジンを選ぶ](backends.md)：Ekuma と JavaScriptCore のどちらにするか。
- [ランタイムを組み込む](go/embed.md)：Ramune を Go のライブラリとして使う。

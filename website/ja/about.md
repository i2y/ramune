# このプロジェクトについて

Ramune は、Go のプログラムで使う JavaScript / TypeScript のランタイムです。選べる 2 つのエンジンと、Go から自然に使える組み込み用の API を中心に作られています。このページでは、プロジェクトそのものについて、コントリビューターの開発のしかた、名前の由来、関連プロジェクト、適用されるライセンスを説明します。

<figure class="ramune-figure" markdown>
![ラムネを飲む Go Gopher](assets/gopher.png)
<figcaption>Ramune のロゴには、もともと <a href="https://reneefrench.blogspot.com/">Renée French</a> がデザインした Go Gopher を使っています。ライセンスは <a href="https://creativecommons.org/licenses/by/4.0/">Creative Commons Attribution 4.0</a> です。</figcaption>
</figure>

## Ramune を開発する {#developing-ramune}

Ramune 自体の開発に使う make のターゲットです（コントリビューター向け）。

| ターゲット | 内容 |
|------------|------|
| `make ci` | Ekuma で fmt、build、vet、test を実行する |
| `make test-jsc` | JavaScriptCore（`-tags jsc`）でテストを実行する |
| `make test-wpt` | WPT の準拠テストを実行する。`test/wpt` のチェックアウトが必要 |
| `make build-cli` | Ekuma の `./ramune` をビルドする |
| `make build-cli-jsc` | JavaScriptCore の `./ramune-jsc` をビルドする。macOS では JIT のエンタイトルメントも付ける |
| `make bench` | `ramune-jsc` で、hyperfine と wrk を使い、Bun、Node と比べる CLI のベンチマークを実行する |
| `make bench-go` | Go に組み込むランタイムの goja、otto と比べる |
| `make sync` | サブモジュールから typescript-go と rslint を同期する |

## 名前の由来 {#about-the-name}

Ramune という名前は、日本の炭酸飲料の[ラムネ](https://en.wikipedia.org/wiki/Ramune)（英語）から取りました。コッド瓶と呼ばれる、口をビー玉でふさいだ瓶に入っていて、そのビー玉を押し込んで開ける、あの飲み物です。Go のバイナリの中にも同じ「シュワッ」を届けたい、というのがこのプロジェクトの願いです。

## 関連プロジェクト {#related-projects}

- **Chinotto**：Ramune の env フレームワークの上に作った、セルフホスト用のプラットフォームです。1 つの Go のバイナリで、KV、SQL、blob、durable workflow、cron のバインディングを備えた `export default { fetch, scheduled }` のモジュールを動かします。Chinotto は、Ramune の `KVBackend` / `BlobBackend` / scheduled ハンドラの各インターフェースに具体的なバックエンド（Pebble の KV、ファイルシステムの blob、Romancy の durable workflow）をつなぎ、その全体をデーモン（HTTP ルーター、サンドボックスのサブプロセス、TOML のマニフェスト、運用のための CLI）で包みます。
- **[Soda](https://github.com/i2y/soda)**：Ramune を使って、PocketBase の JSVM プラグインをそのまま置き換えるものです。PocketBase のフックを、Workers 形式の `export default { fetch }` のモジュールとして書けます。
- **[Dark](https://github.com/i2y/dark)**：`net/http` の上に作った Go の SSR Web フレームワークです（Preact/React のテンプレート、htmx、Islands のハイドレーション）。SSR のために内部で Ramune を使い、WebView と Go↔JS のバインディングで、ネイティブのデスクトップアプリとしても配布できます。

## ライセンス {#license}

Ramune のライセンスは MIT License です。

### サードパーティのライセンス {#third-party-licenses}

Ramune には、次のプロジェクトのコードが含まれています。

| プロジェクト | ライセンス | 用途 | 含め方 |
|--------------|------------|------|--------|
| [microsoft/typescript-go](https://github.com/microsoft/typescript-go) | Apache-2.0 | 型検査器、フォーマッタ、TypeScript→JavaScript のトランスパイラ（TypeScript 7.0、`typescript/v7.0.2`） | ソースのコピー（`internal/tsgo/`） |
| [web-infra-dev/rslint](https://github.com/web-infra-dev/rslint) | MIT | リンター | ソースのコピー（`internal/rslint/`） |
| [hajimehoshi/ekuma](https://github.com/hajimehoshi/ekuma) | 0BSD。Unicode とロケールのデータは Unicode License v3、暦のデータの一部は MIT License | Ekuma エンジン（既定）とその `Intl` | Go モジュールの依存 |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) | BSD-3-Clause | `bun:sqlite` と、Workers 形式の `env.DB` の既定の実装に使う Pure Go の SQLite | Go モジュールの依存 |
| [evanw/esbuild](https://github.com/evanw/esbuild) | MIT | バンドル（`ramune build`、`Ramune.build`、`ramune compile`、npm の依存のキャッシュ）。TS→JS の出力は typescript-go に移った | Go モジュールの依存 |

ソースをコピーしたプロジェクトのライセンス文は、`internal/tsgo/LICENSE`、`internal/rslint/LICENSE`、`internal/rslint/tsgo_pinned/LICENSE` にあります。最後のものは、rslint の shim のバインディングのために、rslint に合わせたバージョンに固定した、別の tsgo のコピーです。

既定のエンジンである Ekuma でビルドしたバイナリ（`-tags jsc` なし）は Unicode のデータを埋め込んでいるので、そのライセンスの表示と、`Intl` のロケール、照合、暦、単語分割のデータの表示を同梱しなければなりません。Windows のビルドには、CLDR のタイムゾーンの表示も必要です。`scripts/ekuma-notices.sh <goos>` は、使っている Ekuma のモジュールからこれらを出力します。リリースのアーカイブには、これらが `THIRD_PARTY_NOTICES` として入っています。

## 次のステップ {#next-steps}

- [概要](index.md)：Ramune の用途。
- [インストール](install.md)：インストールの方法の選び方。
- [動作要件と制限](reference/limitations.md)：エンジンとプラットフォームの境界。
- [GitHub の Ramune](https://github.com/i2y/ramune)（英語）：ソースのリポジトリ。

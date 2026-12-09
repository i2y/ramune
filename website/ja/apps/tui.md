# ターミナル UI

`Ramune.tui` を使うと、ターミナルのアプリを TypeScript で書けます。土台は Charm の Go ライブラリ（[Bubbletea](https://github.com/charmbracelet/bubbletea)、[Lipgloss](https://github.com/charmbracelet/lipgloss)、[bubbles](https://github.com/charmbracelet/bubbles)、[glamour](https://github.com/charmbracelet/glamour)、[wish](https://github.com/charmbracelet/wish)）です。`init`、`update`、`view` を書き、JSX のコンポーネントで描画します。同じアプリを、SSH で誰にでも使ってもらうこともできます。`ramune` の CLI に組み込まれているので、インストールするものはありません。

## 最初のアプリを書く {#write-your-first-app}

```tsx title="counter.tsx"
const { Box, Stack, Text } = Ramune.tui;

type Model = { count: number };
type Msg = { type: string; key?: string };

const init = (): Model => ({ count: 0 });

function update(model: Model, msg: Msg) {
  if (msg.type !== "key") return model;
  switch (msg.key) {
    case "up": case "+": return { count: model.count + 1 };
    case "down": case "-": return { count: model.count - 1 };
    case "q": case "ctrl+c": return Ramune.tui.Cmd.quit(model);
  }
  return model;
}

function view(model: Model): string {
  return (
    <Box border="rounded" padding={[1, 2]}>
      <Stack gap={1}>
        <Text bold fg="12">Counter</Text>
        <Text>count: {model.count}</Text>
        <Text fg="242">up/down to change, q to quit</Text>
      </Stack>
    </Box>
  );
}

Ramune.tui.run({ init, update, view }).then((final: Model) => {
  console.log(`final count: ${final.count}`);
});
```

```bash
ramune run counter.tsx
```

これは、Bubbletea が採用している Elm アーキテクチャです。

- `init()` は、最初のモデル（アプリの状態）を返します。
- `update(model, msg)` は、現在のモデルとメッセージ 1 つ（キー入力、リサイズ、タイマーのティックなど）を受け取り、次のモデルを返します。プログラムを終えるには `Ramune.tui.Cmd.quit(model)` を返します。
- `view(model)` は、モデルをターミナルに表示する文字列に変えます。

`Ramune.tui.run` は Go の中で Bubbletea のプログラムを動かし、イベントのたびにこれらの関数を呼びます。プログラムが終わると、`run` の Promise が最後のモデルで解決され、最後の画面はターミナルに残ります。ただし、代替スクリーン（後で説明する `fullscreen: true`）を使うプログラムでは残りません。`ramune run` で動かす `.tsx` ファイルでは、JSX が自動で `Ramune.tui.h` の呼び出しにコンパイルされます。そのため、コンポーネントは文字列を返す普通の関数です。

!!! note "モデルはただのデータにする"
    モデルは、`update` の呼び出しから次の呼び出しへ JSON として渡ります。オブジェクト、配列、文字列、数値、真偽値を使ってください。モデルに入れた `Map`、`Date`、関数は、元のままでは残りません。

メッセージには `type` があります。

| `type` | フィールド | 届くとき |
|---|---|---|
| `"key"` | `key`（`"a"`、`"up"`、`"enter"`、`"ctrl+c"`、スペースなら `" "` など）、`runes`（入力または貼り付けた文字列）、`runesKey`（文字の入力なら `true`。Alt と一緒に押したキーでは `false`）、`paste`（貼り付けなら `true`）、`alt` | キーが押されたとき、文字を入力または貼り付けたとき |
| `"resize"` | `width`、`height` | ターミナルの大きさが変わったとき |
| `"mouse"` | `x`、`y`、`button`、`alt`、`ctrl`、`shift` | マウスのイベント。`run({ ..., mouse: true })` のとき |
| 独自の型 | 何でもよい | `Ramune.tui.dispatch(msg)` や、後で説明する `Cmd` のヘルパーで送ったとき |

`run` は `fullscreen: true` も受け付けます。指定すると、ターミナルの代替画面（alternate screen）を使います。

## コンポーネントでレイアウトする {#lay-out-with-components}

`Box` と `Stack` は子要素を縦に積み、`Row` は横に並べます。子要素はブロックとして扱われるので、複数行の子要素も正しくそろいます。

```tsx
const { Box, Row, List, Progress } = Ramune.tui;

const items = ["apples", "pears", "plums"];

function view(model: { selected: number }): string {
  return (
    <Row gap={2}>
      <Box border="rounded" padding={[0, 1]}>
        <List items={items} selected={model.selected} />
      </Box>
      <Box border="rounded" padding={[0, 1]}>
        <Progress value={(model.selected + 1) / items.length} width={20} />
      </Box>
    </Row>
  );
}
```

`selected: 2` のとき、表示は次のようになります。

```text
╭──────────╮  ╭──────────────────────╮
│   apples │  │ ███████████████ 100% │
│   pears  │  ╰──────────────────────╯
│ › plums  │
╰──────────╯
```

どのコンポーネントも、スタイルの props を Lipgloss に渡します。

| prop | 値 |
|---|---|
| `fg`、`bg` | ANSI の色番号（`"12"`）か、16 進の色（`"#7D56F4"`） |
| `bold`、`italic`、`underline`、`faint` | `true` |
| `padding`、`margin` | 数値、`[vertical, horizontal]`、`[top, right, bottom, left]` のいずれか |
| `border` | `"rounded"`、`"normal"`、`"thick"`、`"double"`、`"hidden"` |
| `width`、`height` | セル数 |
| `align`（`Box`、`Stack`）、`valign`（`Row`） | `align` は `"left"`、`"center"`、`"right"`。`valign` は `"top"`、`"center"`、`"bottom"` |
| `gap`（`Stack`、`Row`） | 子要素のあいだに入れる空行や空白の数 |

ウィジェットは bubbles と huh にならったもので、状態を持たずに描画だけを行います。状態はモデルが持ち、ヘルパーの関数がそれを更新します。

| コンポーネント | 表示するもの | ヘルパー |
|---|---|---|
| `Text`、`Spacer` | スタイルを付けたテキスト、空行 | |
| `List` | カーソル付きの項目の一覧（`items`、`selected`、`maxRows`、`renderItem`） | |
| `Input`、`Textarea` | 1 行の入力欄、複数行のエディタ | `Ramune.tui.input`、`Ramune.tui.textarea` |
| `Table` | 列、行、並べ替え（`columns`、`rows`、`selected`、`sortColumn`） | |
| `Form` | テキスト、選択、複数選択、確認の各フィールド | `Ramune.tui.form` |
| `Markdown` | glamour で描画した Markdown | |
| `Spinner` | スピナーの 1 コマ（`type`、`frame`） | |
| `Progress` | 0 から 1 までの `value` を表すバー | |
| `Viewport` | 長い内容をスクロールして見せる窓 | |
| `Tabs` | 1 つが選ばれた状態のラベルの並び | |
| `Help` | キーバインド。`keymap(...).helpEntries()` から作る | |
| `Filepicker` | ディレクトリの一覧 | `Ramune.tui.filepicker` |
| `Paginator` | ページを表す点か番号 | `Ramune.tui.paginator` |
| `Stopwatch`、`Timer` | 経過時間と残り時間 | `Ramune.tui.stopwatch`、`Ramune.tui.timer` |

ヘルパーの `handleKey(state, msg)` は、扱うキーなら新しい状態を返し、それ以外のキーなら `null` を返します。そのため、テキストの編集は `update` の中の 1 行で済みます。input、textarea、form のヘルパーは、メッセージの文字列をまとめて挿入するので、貼り付けた文字列も欠けずに入ります。textarea は改行をそのまま保ち、input はタブと改行を空白に変えます。JSX を使わないなら、コンポーネントを関数として呼びます（`Ramune.tui.Box({ border: "rounded" }, [child])`）。

## タイマーと非同期の処理を動かす {#run-timers-and-async-work}

```tsx title="ticks.tsx"
const { Text } = Ramune.tui;

const init = () => ({ ticks: 0 });

function update(model: { ticks: number }, msg: { type: string; key?: string }) {
  if (msg.type === "tick") return { ticks: model.ticks + 1 };
  if (msg.type === "key" && msg.key === "q") return Ramune.tui.Cmd.quit(model);
  return model;
}

const view = (model: { ticks: number }) => <Text bold>ticks: {model.ticks}</Text>;

const ticker = Ramune.tui.Cmd.every(1000, { type: "tick" });
Ramune.tui.run({ init, update, view }).then(() => Ramune.tui.Cmd.cancelEvery(ticker));
```

`Cmd` のヘルパーは、`update` にメッセージを送ります。

| ヘルパー | 動作 |
|---|---|
| `Cmd.every(ms, msg)` | `ms` ミリ秒ごとに `msg` を送る（`msg` はメッセージを返す関数でもよく、毎回呼ばれる）。止めるには `Cmd.cancelEvery(token)` |
| `Cmd.delay(ms, msg)` | `ms` ミリ秒後に `msg`（または関数が返すもの）を 1 回送る。取り消すには `Cmd.cancelDelay(token)` |
| `Cmd.fromPromise(p, onResolve, onReject)` | `p` が決着したら、`onResolve(value)` か `onReject(error)` が返すメッセージを送る |
| `Cmd.quit(model)` | `update` から返す。このモデルでプログラムを終える |
| `Ramune.tui.dispatch(msg)` | `msg` をすぐに送る |
| `Ramune.tui.quit()` | それより前に送ったメッセージを処理してから、プログラムを終える（複数動いていれば、`run` で始めたすべてのプログラム） |

ヘルパーに渡した関数が `null` か `undefined` を返したときは、何も送りません。

送ったメッセージは、送った順に 1 つずつ `update` に届きます。`update` の中から送ったメッセージも同じです。`run` を呼んだ後、プログラムが動き出す前に送ったメッセージは、動き出すまで待ちます。プログラムが動いていないときに送ったメッセージは捨てられ、プログラムが終わる時点でまだ待っていたメッセージも捨てられます。

## キーと連続キーを割り当てる {#bind-keys-and-chords}

```tsx
const keys = Ramune.tui.keymap({
  down: { keys: ["down", "j"], help: { key: "↓/j", desc: "down" } },
  top:  { keys: ["g g"], help: { key: "gg", desc: "top" } },
  quit: { keys: ["q", "ctrl+c"], help: { key: "q", desc: "quit" } },
});

function update(model: { selected: number }, msg: { type: string; key?: string }) {
  switch (keys.match(msg)) {
    case "down": return { selected: Math.min(model.selected + 1, 2) };
    case "top": return { selected: 0 };
    case "quit": return Ramune.tui.Cmd.quit(model);
  }
  return model;
}
```

キーバインドの一覧は `<Help keys={keys.helpEntries()} />` で表示でき、`↓/j down • gg top • q quit` のように描画されます。

`"g g"` のように空白で区切って書いたキーは、連続キー（chord）です。`g` を押してから 800 ms 以内にもう一度 `g` を押すと一致します（この時間は `keymap(bindings, { staleMs })` で変えられます）。`" "` だけを書くと、スペースキーになります。`keys.match(msg)` は、一致したバインドの名前か `null` を返します。`keys.matches(msg, name)` は、1 回のキー入力が `name` のバインドに当たるかを調べます。`keys.setDisabled(name, true)` はバインドを無効にします。

## Markdown を表示する {#render-markdown}

```tsx
<Markdown content={"## Release notes\n\n- Faster startup\n- New widgets"} width={60} />
```

`Ramune.tui.markdown(text, { theme, width })` は、同じ描画結果を文字列で返します。テーマの既定は `"auto"` で、ターミナルに合わせてダークかライトを選びます。`"dark"`、`"light"`、`"notty"`、`"ascii"` も使え、`"dracula"`、`"pink"`、`"tokyo-night"` のような glamour の名前付きスタイルも使えます。幅の既定は 80 です。

## SSH でアプリを公開する {#serve-the-app-over-ssh}

```tsx title="server.tsx"
Ramune.tui.serveSSH({
  addr: "127.0.0.1:2222",
  hostKeyPath: "./host_key",
  init,
  update,
  view,
}).then(() => console.log("server stopped"));
```

```console
$ ramune run server.tsx
```

別のターミナルで次を実行します。

```console
$ ssh -p 2222 anyone@localhost
```

接続ごとに別々のプログラムが、それぞれのモデルで動きます。`init`、`update`、`view` は共有されます。`hostKeyPath` を指定すると、サーバーのホスト鍵をファイルに保存するので（最初の起動で作られます）、再起動した後もクライアントには同じ鍵が見えます。指定しなければ、サーバーは起動するたびに新しい鍵を作ってメモリに置き、ファイルには何も書きません。`addr` の既定は `":2222"` です。コードからサーバーを止めるには、`onStart(id)` オプションで ID を受け取り、`Ramune.tui.stopSSH(id)` を呼びます。

!!! warning "認証はない"
    SSH サーバーは、ユーザー名に関係なく、すべての接続を受け入れます。ポートに届く人すべてにアプリを開くつもりでなければ、`127.0.0.1` で待ち受けてください。

## ターミナルなしでビューをテストする {#test-views-without-a-terminal}

`Ramune.tui.test` は、ターミナルを使わずに、`script` に並べたメッセージを順に流して `init`、`update`、`view` を実行し、すべてのフレームを返します。アプリのロジックは、モジュールに分けておきます。

```ts title="counter.ts"
const { Box, Text } = Ramune.tui;

export type Model = { count: number };

export const init = (): Model => ({ count: 0 });

export function update(m: Model, msg: { type: string; key?: string }) {
  if (msg.type !== "key") return m;
  if (msg.key === "+") return { count: m.count + 1 };
  if (msg.key === "q") return Ramune.tui.Cmd.quit(m);
  return m;
}

export function view(m: Model): string {
  return Box({ border: "rounded", padding: [0, 1] }, [
    Text({ bold: true }, [`count: ${m.count}`]),
  ]);
}
```

```ts title="counter.test.ts"
import { init, update, view } from "./counter";

test("+ increments and q quits", () => {
  const r = Ramune.tui.test({
    init,
    update,
    view,
    script: [
      { type: "key", key: "+" },
      { type: "key", key: "+" },
      { type: "key", key: "q" },
    ],
  });
  expect(r.finalState.count).toBe(2);
  expect(r.quit).toBe(true);
  expect(r.frames[2]).toContain("count: 2");
});
```

```console
$ ramune test
 counter.test.ts
  ✓ + increments and q quits (0ms)

 1 passed (56ms)
```

結果には、`frames`（最初の表示と、その後のメッセージごとの表示）、`states`、`finalState`、`quit` が入ります。

!!! note "import されるファイルの JSX"
    JSX がコンパイルされるのは、実行する `.tsx` ファイルの中だけです。現在のリリースでは、別のファイルから import される `.tsx` ファイルは JSX としてコンパイルされません。また、テストファイルの名前は `.test.ts`、`.spec.ts`、`_test.ts`（または、それぞれの `.js` 版）で終わります。上の `counter.ts` がコンポーネントを関数として呼んでいる（`Box(props, children)`）のは、そのためです。

## 1 つのバイナリにして配布する {#ship-it-as-one-binary}

`ramune compile` は TUI の JSX のファクトリを自動では設定しません。そのため、`.tsx` ファイルの先頭にプラグマを書きます。

```tsx title="counter.tsx"
/** @jsx Ramune.tui.h */
const { Box, Stack, Text } = Ramune.tui;
// ...
```

```bash
ramune compile -o counter counter.tsx
./counter
```

??? info "TUI のファイルを型検査する"
    `ramune check` には、グローバルの `Ramune` と JSX の型宣言が必要です。ファイルの先頭に書きます。`export {}` でファイルがモジュールになるので、`Text` などファイル内の名前が、TypeScript が宣言するブラウザーのグローバルとぶつかりません。

    ```tsx
    export {};
    declare const Ramune: any;
    declare namespace JSX {
      interface IntrinsicElements { [k: string]: any }
      type Element = string;
    }
    ```

## Go のプログラムに Ramune.tui を追加する {#add-ramunetui-to-a-go-program}

TUI は、専用の Go のパッケージ [`github.com/i2y/ramune/tui`](https://pkg.go.dev/github.com/i2y/ramune/tui)（英語）にあります。そのため、TUI を使わずに Ramune を組み込むプログラムは軽いままです。Charm のライブラリも SSH サーバーも入らないので、約 7 MB 小さく、起動も 6 ms 速くなります。TUI を使うには、Node.js 互換を有効にして作ったランタイムに対して `tui.Install` を呼びます。

```go
import (
    "github.com/i2y/ramune"
    "github.com/i2y/ramune/tui"
)

rt, err := ramune.New(ramune.NodeCompat())
if err != nil {
    log.Fatal(err)
}
defer rt.Close()

if err := tui.Install(rt); err != nil {
    log.Fatal(err)
}
// これで rt の JavaScript から Ramune.tui を使える。
```

## サンプル {#examples}

どれも、そのディレクトリで `ramune run <file>` を実行すると動きます。

- [`tui-counter`](https://github.com/i2y/ramune/tree/main/examples/tui-counter)：最小限のアプリ。Lipgloss でスタイルを付けています。
- [`tui-clock`](https://github.com/i2y/ramune/tree/main/examples/tui-clock)：`Cmd.every` で 1 秒ごとのティックを送ります。
- [`tui-todo`](https://github.com/i2y/ramune/tree/main/examples/tui-todo)：`List`、`Input`、`Spinner`、`Cmd.fromPromise`。
- [`tui-pomodoro`](https://github.com/i2y/ramune/tree/main/examples/tui-pomodoro)：`Timer`、`Stopwatch`、`keymap`、`Help`、`Progress`。
- [`tui-issues`](https://github.com/i2y/ramune/tree/main/examples/tui-issues)：`Tabs`、`Viewport`、`Help`、`Textarea` を使った issue ブラウザ。
- [`tui-survey`](https://github.com/i2y/ramune/tree/main/examples/tui-survey)：`Form`、`Markdown` で表示するまとめ、`g g` の連続キー。
- [`tui-ssh`](https://github.com/i2y/ramune/tree/main/examples/tui-ssh)：SSH で公開するアプリ。
- [`tui-themes`](https://github.com/i2y/ramune/tree/main/examples/tui-themes)：`Markdown` で使える glamour のテーマを、すべて表示します。

## 次のステップ {#next-steps}

- [スクリプトを実行する](../cli/run.md)：`ramune run` とそのオプション。
- [1 つのバイナリにコンパイルする](../cli/compile.md)：アプリを 1 つのファイルにして配布する。
- [WebView のウィンドウ](webview.md)：代わりにグラフィカルなアプリを作る。
- [ランタイムを組み込む](../go/embed.md)：Go から Ramune を使う。

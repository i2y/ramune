# Terminal UIs

`Ramune.tui` lets you build terminal apps in TypeScript on Charm's Go libraries ([Bubbletea](https://github.com/charmbracelet/bubbletea), [Lipgloss](https://github.com/charmbracelet/lipgloss), [bubbles](https://github.com/charmbracelet/bubbles), [glamour](https://github.com/charmbracelet/glamour) and [wish](https://github.com/charmbracelet/wish)). You write `init`, `update` and `view`, render with JSX components, and can serve the same app to anyone over SSH. It is built into the `ramune` CLI, so there is nothing to install.

## Write your first app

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

This is the Elm architecture that Bubbletea uses:

- `init()` returns the first model, your app's state.
- `update(model, msg)` gets the current model and one message (a key press, a resize, a tick) and returns the next model. Return `Ramune.tui.Cmd.quit(model)` to end the program.
- `view(model)` turns the model into the string that fills the terminal.

`Ramune.tui.run` runs a Bubbletea program in Go and calls your functions for each event. Its Promise resolves with the final model when the program ends, and the last frame stays in the terminal, unless the program uses the alternate screen (`fullscreen: true`, below). In `.tsx` files that you run with `ramune run`, JSX compiles to `Ramune.tui.h` calls automatically, so components are plain functions that return strings.

!!! note "Keep the model plain data"
    The model travels between `update` calls as JSON. Use objects, arrays, strings, numbers and booleans: a `Map`, a `Date` or a function in the model does not survive the trip.

Messages have a `type`:

| `type` | Fields | When |
|---|---|---|
| `"key"` | `key` (such as `"a"`, `"up"`, `"enter"`, `"ctrl+c"`, `" "` for space), `runes` (the text typed or pasted), `runesKey` (`true` for text, not for a key pressed with Alt), `paste` (`true` for pasted text), `alt` | A key press, or text typed or pasted |
| `"resize"` | `width`, `height` | The terminal changes size |
| `"mouse"` | `x`, `y`, `button`, `alt`, `ctrl`, `shift` | Mouse events, with `run({ ..., mouse: true })` |
| Your own | Anything | `Ramune.tui.dispatch(msg)` and the `Cmd` helpers below |

`run` also takes `fullscreen: true` to use the terminal's alternate screen.

## Lay out with components

`Box` and `Stack` stack their children vertically and `Row` puts them side by side, as real blocks: multi-line children line up correctly.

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

With `selected: 2`, the view is:

```text
╭──────────╮  ╭──────────────────────╮
│   apples │  │ ███████████████ 100% │
│   pears  │  ╰──────────────────────╯
│ › plums  │
╰──────────╯
```

Every component passes its style props to Lipgloss:

| Prop | Values |
|---|---|
| `fg`, `bg` | An ANSI color number (`"12"`) or a hex color (`"#7D56F4"`) |
| `bold`, `italic`, `underline`, `faint` | `true` |
| `padding`, `margin` | A number, `[vertical, horizontal]` or `[top, right, bottom, left]` |
| `border` | `"rounded"`, `"normal"`, `"thick"`, `"double"`, `"hidden"` |
| `width`, `height` | Cells |
| `align` (`Box`, `Stack`), `valign` (`Row`) | `"left"`, `"center"`, `"right"`; `"top"`, `"center"`, `"bottom"` |
| `gap` (`Stack`, `Row`) | Blank lines or spaces between children |

The widgets follow bubbles and huh. They are stateless renderers: your model holds their state, and helper reducers update it.

| Component | Shows | Helper |
|---|---|---|
| `Text`, `Spacer` | Styled text, blank lines | |
| `List` | Items with a cursor (`items`, `selected`, `maxRows`, `renderItem`) | |
| `Input`, `Textarea` | A text field, a multi-line editor | `Ramune.tui.input`, `Ramune.tui.textarea` |
| `Table` | Columns, rows, sorting (`columns`, `rows`, `selected`, `sortColumn`) | |
| `Form` | Text, select, multi-select and confirm fields | `Ramune.tui.form` |
| `Markdown` | Markdown rendered by glamour | |
| `Spinner` | One frame of a spinner (`type`, `frame`) | |
| `Progress` | A bar for a `value` from 0 to 1 | |
| `Viewport` | A scrolling window on long content | |
| `Tabs` | A row of labels with one selected | |
| `Help` | Key bindings, from `keymap(...).helpEntries()` | |
| `Filepicker` | A directory listing | `Ramune.tui.filepicker` |
| `Paginator` | Page dots or numbers | `Ramune.tui.paginator` |
| `Stopwatch`, `Timer` | Elapsed and remaining time | `Ramune.tui.stopwatch`, `Ramune.tui.timer` |

A helper's `handleKey(state, msg)` returns the new state for a key it handles (and `null` for any other key), so text editing stays a one-liner in `update`. The input, textarea and form helpers insert all the text of a message, so pasted text arrives whole: a textarea keeps its line breaks, and an input turns tabs and line breaks into spaces. Without JSX, call a component as a function: `Ramune.tui.Box({ border: "rounded" }, [child])`.

## Run timers and async work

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

The `Cmd` helpers send messages to `update`:

| Helper | Does |
|---|---|
| `Cmd.every(ms, msg)` | Sends `msg` every `ms` milliseconds (`msg` can be a function that returns one, called each time); stop it with `Cmd.cancelEvery(token)` |
| `Cmd.delay(ms, msg)` | Sends `msg` (or what a function returns) once after `ms`; cancel with `Cmd.cancelDelay(token)` |
| `Cmd.fromPromise(p, onResolve, onReject)` | Sends the message that `onResolve(value)` or `onReject(error)` returns when `p` settles |
| `Cmd.quit(model)` | Returned from `update`: ends the program with this model |
| `Ramune.tui.dispatch(msg)` | Sends `msg` now |
| `Ramune.tui.quit()` | Ends the program after the messages sent before it (every program `run` started, if several run) |

When the function given to a helper returns `null` or `undefined`, the helper sends nothing.

The messages you send reach `update` one at a time, in the order you sent them, also when `update` itself sends one. A message sent after `run` has been called waits until the program has started. A message sent while no program runs is dropped, and so are the messages still waiting when the program quits.

## Bind keys and chords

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

Show the bindings with `<Help keys={keys.helpEntries()} />`, which renders `↓/j down • gg top • q quit`.

A key written with a space, such as `"g g"`, is a chord: press `g`, then `g` again within 800 ms (change it with `keymap(bindings, { staleMs })`). `" "` on its own is the space key. `keys.match(msg)` returns the name of the binding that fired, or `null`. `keys.matches(msg, name)` checks a single key press, and `keys.setDisabled(name, true)` turns a binding off.

## Render Markdown

```tsx
<Markdown content={"## Release notes\n\n- Faster startup\n- New widgets"} width={60} />
```

`Ramune.tui.markdown(text, { theme, width })` returns the same rendering as a string. The theme is `"auto"` by default (it picks dark or light from the terminal). `"dark"`, `"light"`, `"notty"` and `"ascii"` work, and so do glamour's named styles such as `"dracula"`, `"pink"` and `"tokyo-night"`. The width defaults to 80.

## Serve the app over SSH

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

In another terminal:

```console
$ ssh -p 2222 anyone@localhost
```

Every connection runs its own program with its own model; `init`, `update` and `view` are shared. `hostKeyPath` keeps the server's host key in a file (created on first start), so clients see the same key after a restart; without it the server makes a new key each time it starts and keeps it in memory, writing no file. `addr` defaults to `":2222"`. To stop the server from code, take its id from the `onStart(id)` option and call `Ramune.tui.stopSSH(id)`.

!!! warning "No authentication"
    The SSH server accepts every connection, whatever the user name. Listen on `127.0.0.1` unless you mean to open the app to everyone who can reach the port.

## Test views without a terminal

`Ramune.tui.test` runs `init`, `update` and `view` over a script of messages, with no terminal, and returns every frame. Put the app's logic in a module:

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

The result holds `frames` (the initial view, then one per message), `states`, `finalState` and `quit`.

!!! note "JSX in imported files"
    JSX compiles in the `.tsx` file you run. A `.tsx` file that another file imports is not compiled as JSX in this release, and test files end in `.test.ts`, `.spec.ts` or `_test.ts` (or the same with `.js`). That is why `counter.ts` above calls the components as functions: `Box(props, children)`.

## Ship it as one binary

`ramune compile` does not set the TUI's JSX factory by itself, so start the `.tsx` file with a pragma:

```tsx title="counter.tsx"
/** @jsx Ramune.tui.h */
const { Box, Stack, Text } = Ramune.tui;
// ...
```

```bash
ramune compile -o counter counter.tsx
./counter
```

??? info "Type-check a TUI file"
    `ramune check` needs declarations for the `Ramune` global and for JSX. Put them at the top of the file. The `export {}` makes the file a module, so its own names, such as `Text`, do not collide with the browser globals TypeScript also declares:

    ```tsx
    export {};
    declare const Ramune: any;
    declare namespace JSX {
      interface IntrinsicElements { [k: string]: any }
      type Element = string;
    }
    ```

## Add Ramune.tui to a Go program

The TUI lives in its own Go package, [`github.com/i2y/ramune/tui`](https://pkg.go.dev/github.com/i2y/ramune/tui), so a program that embeds Ramune without it stays leaner (no Charm libraries or SSH server, about 7 MB smaller and 6 ms faster to start). To turn it on, call `tui.Install` on a runtime created with Node.js compatibility:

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
// JavaScript in rt can now use Ramune.tui.
```

## Examples

Each runs with `ramune run <file>` in its directory:

- [`tui-counter`](https://github.com/i2y/ramune/tree/main/examples/tui-counter): the minimal app, with Lipgloss styling.
- [`tui-clock`](https://github.com/i2y/ramune/tree/main/examples/tui-clock): `Cmd.every` driving a one-second tick.
- [`tui-todo`](https://github.com/i2y/ramune/tree/main/examples/tui-todo): `List`, `Input`, `Spinner` and `Cmd.fromPromise`.
- [`tui-pomodoro`](https://github.com/i2y/ramune/tree/main/examples/tui-pomodoro): `Timer`, `Stopwatch`, `keymap`, `Help` and `Progress`.
- [`tui-issues`](https://github.com/i2y/ramune/tree/main/examples/tui-issues): `Tabs`, `Viewport`, `Help` and `Textarea` in an issue browser.
- [`tui-survey`](https://github.com/i2y/ramune/tree/main/examples/tui-survey): `Form`, a `Markdown` summary and a `g g` chord.
- [`tui-ssh`](https://github.com/i2y/ramune/tree/main/examples/tui-ssh): an app served over SSH.
- [`tui-themes`](https://github.com/i2y/ramune/tree/main/examples/tui-themes): every glamour theme for `Markdown`.

## Next steps

- [Run scripts](../cli/run.md): `ramune run` and its options.
- [Compile to a single binary](../cli/compile.md): ship your app as one file.
- [WebView windows](webview.md): build a graphical app instead.
- [Embed a runtime](../go/embed.md): use Ramune from Go.

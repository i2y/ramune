package tui_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/tui"
	gossh "golang.org/x/crypto/ssh"
)

// sharedNodeCompat returns a process-wide *ramune.Runtime with NodeCompat,
// fetch, and TUI installed — built once, reused across tests for speed.
// Skips the calling test when JSC is unavailable.
var (
	sharedTUIOnce sync.Once
	sharedTUIRT   *ramune.Runtime
)

func sharedNodeCompat(t *testing.T) *ramune.Runtime {
	t.Helper()
	sharedTUIOnce.Do(func() {
		r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
		if err != nil {
			return
		}
		if err := tui.Install(r); err != nil {
			r.Close()
			return
		}
		sharedTUIRT = r
	})
	if sharedTUIRT == nil {
		t.Skip("JSC not available")
	}
	return sharedTUIRT
}

// runTUIScript drives Ramune.tui.test() with a JSON-serialized opts
// blob and returns the captured frames as a slice of strings.
func runTUIScript(t *testing.T, body string) []string {
	t.Helper()
	r := sharedNodeCompat(t)
	out, err := r.Eval(`(function() {
		` + body + `
		var r = Ramune.tui.test(opts);
		return JSON.stringify(r.frames);
	})()`)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	if out == nil {
		t.Fatalf("eval returned nil")
	}
	var frames []string
	if err := json.Unmarshal([]byte(out.String()), &frames); err != nil {
		t.Fatalf("decode frames: %v", err)
	}
	return frames
}

func TestTUI_TestHarness_Counter(t *testing.T) {
	frames := runTUIScript(t, `
		var opts = {
			init: function() { return { count: 0 }; },
			update: function(s, m) {
				if (m.type !== 'key') return s;
				if (m.key === 'up') return { count: s.count + 1 };
				if (m.key === 'q') return Ramune.tui.Cmd.quit(s);
				return s;
			},
			view: function(s) { return '[' + s.count + ']'; },
			script: [
				{ type: 'key', key: 'up' },
				{ type: 'key', key: 'up' },
				{ type: 'key', key: 'up' },
				{ type: 'key', key: 'q' },
				{ type: 'key', key: 'up' },
			],
		};`)
	want := []string{"[0]", "[1]", "[2]", "[3]", "[3]"}
	if len(frames) != len(want) {
		t.Fatalf("frame count: got %d, want %d (%v)", len(frames), len(want), frames)
	}
	for i, w := range want {
		if frames[i] != w {
			t.Errorf("frame %d: got %q, want %q", i, frames[i], w)
		}
	}
}

func TestTUI_Input_HandleKey(t *testing.T) {
	frames := runTUIScript(t, `
		var opts = {
			init: function() { return Ramune.tui.input.init(''); },
			update: function(s, m) {
				if (m.type === 'key' && m.key === 'q') return Ramune.tui.Cmd.quit(s);
				return Ramune.tui.input.handleKey(s, m) || s;
			},
			view: function(s) { return '|' + s.value + '@' + s.cursor + '|'; },
			script: [
				{ type: 'key', key: 'h', runes: 'h' },
				{ type: 'key', key: 'i', runes: 'i' },
				{ type: 'key', key: 'left' },
				{ type: 'key', key: 'a', runes: 'a' },
				{ type: 'key', key: 'q' },
			],
		};`)
	// init "" → "h" → "hi" (cursor 2) → cursor 1 → "hai" (cursor 2) → quit
	want := []string{"|@0|", "|h@1|", "|hi@2|", "|hi@1|", "|hai@2|", "|hai@2|"}
	if len(frames) != len(want) {
		t.Fatalf("frame count: got %d, want %d (%v)", len(frames), len(want), frames)
	}
	for i, w := range want {
		if frames[i] != w {
			t.Errorf("frame %d: got %q, want %q", i, frames[i], w)
		}
	}
}

func TestTUI_Textarea_NewlineSplit(t *testing.T) {
	frames := runTUIScript(t, `
		var opts = {
			init: function() { return Ramune.tui.textarea.init('ab'); },
			update: function(s, m) {
				if (m.type === 'key' && m.key === 'q') return Ramune.tui.Cmd.quit(s);
				return Ramune.tui.textarea.handleKey(s, m) || s;
			},
			view: function(s) { return s.value.replace(/\n/g, '|') + '@' + s.cursor.row + ',' + s.cursor.col; },
			script: [
				{ type: 'key', key: 'home' },
				{ type: 'key', key: 'right' },
				{ type: 'key', key: 'enter' },
				{ type: 'key', key: 'q' },
			],
		};`)
	// init "ab" → cursor row=0,col=2 → home (0,0) → right (0,1) → enter splits → "a|b" (1,0) → quit
	want := []string{"ab@0,2", "ab@0,0", "ab@0,1", "a|b@1,0", "a|b@1,0"}
	if len(frames) != len(want) {
		t.Fatalf("frame count: got %d, want %d (%v)", len(frames), len(want), frames)
	}
	for i, w := range want {
		if frames[i] != w {
			t.Errorf("frame %d: got %q, want %q", i, frames[i], w)
		}
	}
}

// TestTUI_Headless_DispatchAndCapture spins up a real tea.Program with
// no TTY (input piped, output buffered), dispatches a few synthetic
// msgs, then asks it to quit. The Promise resolves with both the final
// state and the captured stdout, letting us assert on rendered frames
// without a terminal.
func TestTUI_Headless_DispatchAndCapture(t *testing.T) {
	// Headless run uses Send across the JSC dispatch channel and the
	// Bun.serve-style tick managers, so we need a fresh runtime — the
	// shared one might already be wedged on another test's program.
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	if err := tui.Install(r); err != nil {
		t.Fatalf("tui.Install: %v", err)
	}
	defer r.Close()

	var (
		mu       sync.Mutex
		captured string
		state    string
	)
	doneCh := make(chan struct{})
	if err := r.RegisterFunc("__tuiTestDone", func(args []any) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(args) >= 1 {
			if s, ok := args[0].(string); ok {
				state = s
			}
		}
		if len(args) >= 2 {
			if s, ok := args[1].(string); ok {
				captured = s
			}
		}
		select {
		case <-doneCh:
		default:
			close(doneCh)
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := r.Exec(`
		var p = Ramune.tui.run({
			init: function() { return { count: 0, msgs: [] }; },
			update: function(s, m) {
				if (m.type === 'bump') return Object.assign({}, s, { count: s.count + 1, msgs: s.msgs.concat(['b']) });
				if (m.type === 'go-quit') return Ramune.tui.Cmd.quit(s);
				return s;
			},
			view: function(s) { return 'count=' + s.count; },
			headless: true,
		});
		p.then(function(env) {
			__tuiTestDone(JSON.stringify(env.state), env.output);
		}, function(e) {
			__tuiTestDone(JSON.stringify({ error: String(e) }), '');
		});
		setTimeout(function() { Ramune.tui.dispatch({ type: 'bump' }); }, 50);
		setTimeout(function() { Ramune.tui.dispatch({ type: 'bump' }); }, 100);
		setTimeout(function() { Ramune.tui.dispatch({ type: 'bump' }); }, 150);
		setTimeout(function() { Ramune.tui.dispatch({ type: 'go-quit' }); }, 250);
	`); err != nil {
		t.Fatal(err)
	}

	// Drain the loop until the JS side resolves the Promise. The
	// JSC engine has its own dedicated thread; calling RunEventLoopFor
	// from a separate goroutine and concurrently waiting on doneCh
	// races the dedicated-thread invariant — drive it synchronously
	// so JSC sees one event-loop driver at a time.
	if err := r.RunEventLoopFor(3 * time.Second); err != nil {
		t.Fatalf("RunEventLoopFor: %v", err)
	}
	select {
	case <-doneCh:
	default:
		t.Fatalf("done callback did not fire before event loop drained")
	}

	mu.Lock()
	finalState := state
	out := captured
	mu.Unlock()

	if !strings.Contains(finalState, `"count":3`) {
		t.Errorf("expected count=3 in finalState, got %q", finalState)
	}
	if !strings.Contains(out, "count=3") {
		t.Errorf("expected count=3 frame in captured output; got %q", out)
	}
}

func TestTUI_Keymap_MatchesAndHelp(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var km = Ramune.tui.keymap({
			up:   { keys: ['up', 'k'], help: { key: '↑/k', desc: 'up' } },
			down: { keys: ['down', 'j'], help: { key: '↓/j', desc: 'down' } },
			gone: { keys: ['z'], help: { key: 'z', desc: 'hidden' }, disabled: true },
		});
		return JSON.stringify({
			upK: km.matches({ type: 'key', key: 'k' }, 'up'),
			downQ: km.matches({ type: 'key', key: 'q' }, 'down'),
			gone: km.matches({ type: 'key', key: 'z' }, 'gone'),
			help: km.helpEntries(),
		});
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	if !strings.Contains(got, `"upK":true`) {
		t.Errorf("up/k should match: %s", got)
	}
	if !strings.Contains(got, `"downQ":false`) {
		t.Errorf("down/q should not match: %s", got)
	}
	if !strings.Contains(got, `"gone":false`) {
		t.Errorf("disabled binding should not match: %s", got)
	}
	if strings.Contains(got, "hidden") {
		t.Errorf("disabled binding should not appear in helpEntries: %s", got)
	}
}

func TestTUI_Stopwatch_Reducer(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.stopwatch.init();
		var paused = s.running === false && s.elapsedMs === 0;
		s = Ramune.tui.stopwatch.toggle(s); // start
		var running = s.running === true && s.anchorAt > 0;
		// simulate a tick by mutating anchor backwards 200ms.
		s.anchorAt = s.anchorAt - 200;
		s = Ramune.tui.stopwatch.tick(s);
		var ticked = s.elapsedMs >= 200 && s.elapsedMs < 400;
		s = Ramune.tui.stopwatch.toggle(s); // pause
		var afterPause = s.running === false && s.anchorAt === 0;
		return JSON.stringify({ paused: paused, running: running, ticked: ticked, afterPause: afterPause, ms: s.elapsedMs });
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	for _, key := range []string{`"paused":true`, `"running":true`, `"ticked":true`, `"afterPause":true`} {
		if !strings.Contains(got, key) {
			t.Errorf("expected %s in %s", key, got)
		}
	}
}

func TestTUI_Timer_ExpiresAtZero(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var t = Ramune.tui.timer.init(500, { running: true });
		// Backdate anchor 600ms so the next tick crosses zero.
		t.anchorAt = t.anchorAt - 600;
		t = Ramune.tui.timer.tick(t);
		return JSON.stringify({ expired: t.expired, remaining: t.remainingMs, running: t.running });
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	if !strings.Contains(got, `"expired":true`) {
		t.Errorf("timer should expire: %s", got)
	}
	if !strings.Contains(got, `"remaining":0`) {
		t.Errorf("remaining should be 0: %s", got)
	}
	if !strings.Contains(got, `"running":false`) {
		t.Errorf("running should be false after expire: %s", got)
	}
}

func TestTUI_Table_RendersHeaderAndRows(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`Ramune.tui.Table({
		columns: [
			{ title: 'Name', width: 8 },
			{ title: 'N', width: 3, align: 'right' },
		],
		rows: [['Alice', '1'], ['Bob', '20'], ['Carol', '300']],
		selected: 1,
		maxRows: 3,
		sortColumn: 1,
		sortDir: 'desc',
	})`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	if !strings.Contains(got, "Name") || !strings.Contains(got, "N ↓") {
		t.Errorf("expected header with sort indicator in %q", got)
	}
	if !strings.Contains(got, "Alice") || !strings.Contains(got, "Bob") || !strings.Contains(got, "Carol") {
		t.Errorf("expected all rows in %q", got)
	}
}

func TestTUI_Paginator_Reducer(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.paginator.init(3, 13);
		var initOK = s.totalPages === 5 && s.page === 0 && s.perPage === 3;
		s = Ramune.tui.paginator.handleKey(s, { type: 'key', key: 'right' }) || s;
		s = Ramune.tui.paginator.handleKey(s, { type: 'key', key: 'right' }) || s;
		var afterTwo = s.page === 2;
		var slice = Ramune.tui.paginator.sliceForPage([0,1,2,3,4,5,6,7,8,9,10,11,12], s);
		s = Ramune.tui.paginator.handleKey(s, { type: 'key', key: 'end' }) || s;
		var afterEnd = s.page === 4;
		s = Ramune.tui.paginator.handleKey(s, { type: 'key', key: 'right' }) || s;
		var clampOK = s.page === 4;
		return JSON.stringify({ initOK: initOK, afterTwo: afterTwo, slice: slice, afterEnd: afterEnd, clampOK: clampOK });
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	for _, key := range []string{`"initOK":true`, `"afterTwo":true`, `"slice":[6,7,8]`, `"afterEnd":true`, `"clampOK":true`} {
		if !strings.Contains(got, key) {
			t.Errorf("missing %s in %s", key, got)
		}
	}
}

func TestTUI_Keymap_Sequences(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var km = Ramune.tui.keymap({
			top:  { keys: ['g g'], help: { key: 'gg', desc: 'top' } },
			bot:  { keys: ['G'], help: { key: 'G', desc: 'bot' } },
			yank: { keys: ['y y'], help: { key: 'yy', desc: 'yank' } },
			quit: { keys: ['q'], help: { key: 'q', desc: 'quit' } },
		});
		function k(key) { return { type: 'key', key: key }; }
		// gg sequence completes
		var gg1 = km.match(k('g'));
		var gg2 = km.match(k('g'));
		// y interrupted by q falls back to single quit
		var y1 = km.match(k('y'));
		var qFallback = km.match(k('q'));
		// fresh y y completes
		var y2 = km.match(k('y'));
		var y3 = km.match(k('y'));
		// single G fires immediately
		var bot = km.match(k('G'));
		return JSON.stringify({ gg1: gg1, gg2: gg2, y1: y1, qFallback: qFallback, y2: y2, y3: y3, bot: bot });
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	for _, want := range []string{`"gg1":null`, `"gg2":"top"`, `"y1":null`, `"qFallback":"quit"`, `"y2":null`, `"y3":"yank"`, `"bot":"bot"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
}

func TestTUI_Form_HandleKey(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.form.init([
			{ name: 'name', type: 'text', label: 'Name', required: true },
			{ name: 'role', type: 'select', label: 'Role', options: ['admin', 'user'], value: 'user' },
		]);
		// Type "Alice" into the name field.
		'Alice'.split('').forEach(function(ch) {
			var n = Ramune.tui.form.handleKey(s, { type: 'key', key: ch, runes: ch });
			if (n) s = n;
		});
		// Tab to role, switch to admin.
		s = Ramune.tui.form.handleKey(s, { type: 'key', key: 'tab' }) || s;
		s = Ramune.tui.form.handleKey(s, { type: 'key', key: 'left' }) || s;
		// Submit.
		s = Ramune.tui.form.handleKey(s, { type: 'key', key: 'enter' }) || s;
		return JSON.stringify({
			values: Ramune.tui.form.values(s),
			submitted: s.submitted,
		});
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	if !strings.Contains(got, `"name":"Alice"`) {
		t.Errorf("expected name=Alice in %s", got)
	}
	if !strings.Contains(got, `"role":"admin"`) {
		t.Errorf("expected role=admin in %s", got)
	}
	if !strings.Contains(got, `"submitted":true`) {
		t.Errorf("expected submitted=true in %s", got)
	}
}

func TestTUI_Markdown_RendersANSI(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`Ramune.tui.markdown('# Hello\n\n**bold**', { theme: 'dark', width: 40 })`)
	if err != nil {
		t.Fatal(err)
	}
	out := v.String()
	if !strings.Contains(out, "Hello") {
		t.Errorf("expected heading text in %q", out)
	}
	// Glamour adds ANSI escape sequences for the dark theme.
	if !strings.Contains(out, "\x1b[") {
		t.Errorf("expected ANSI escape in dark-theme output: %q", out)
	}
}

// TestTUI_Markdown_RendererCached covers the per-(theme,width) cache
// that keeps the theme switcher demo from freezing under repeated
// renders. Calling Ramune.tui.markdown 200 times across 5 themes
// finishes well under a second when the renderer is memoized; without
// the cache, glamour rebuilds the chroma lexer registry per call and
// the loop blows up to multi-seconds.
func TestTUI_Markdown_RendererCached(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var themes = ['dark', 'light', 'dracula', 'tokyo-night', 'pink'];
		var src = '# Hello\n\n**bold** *italic*';
		var t0 = Date.now();
		for (var i = 0; i < 200; i++) {
			Ramune.tui.markdown(src, { theme: themes[i % themes.length], width: 60 });
		}
		return Date.now() - t0;
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := v.Float64()
	if err != nil {
		t.Fatalf("not a number: %v", err)
	}
	// 1 second is generous — typical run is ~50ms. If we ever fall
	// off the cache by accident, this catches it loud.
	if ms > 1000 {
		t.Errorf("200 renders took %vms — renderer cache likely broken", ms)
	}
}

// TestTUI_ServeSSH_Lifecycle binds an SSH server to an ephemeral port,
// dials a TCP connection (which will reject due to wish's SSH handshake
// requirements but proves the listener is up), then stops the server
// from JS via stopSSH(id). The Promise must resolve cleanly.
func TestTUI_ServeSSH_Lifecycle(t *testing.T) {
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	if err := tui.Install(r); err != nil {
		t.Fatalf("tui.Install: %v", err)
	}
	defer r.Close()

	doneCh := make(chan struct{})
	if err := r.RegisterFunc("__tuiSSHResolved", func(args []any) (any, error) {
		select {
		case <-doneCh:
		default:
			close(doneCh)
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.RegisterFunc("__tuiSSHId", func(args []any) (any, error) {
		// no-op — we only need the side effect of grabbing id below
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	hostKey := tmpDir + "/host_key"
	addr := "127.0.0.1:0" // OS picks ephemeral port
	if err := r.Exec(`
		var serverId = null;
		var p = Ramune.tui.serveSSH({
			addr: "` + addr + `",
			hostKeyPath: "` + hostKey + `",
			init: function() { return { ok: true }; },
			update: function(s) { return s; },
			view: function() { return ''; },
			onStart: function(id) { serverId = id; },
		});
		p.then(function() { __tuiSSHResolved(); }, function(e) { __tuiSSHResolved(); });
		setTimeout(function() {
			Ramune.tui.stopSSH(serverId);
		}, 100);
	`); err != nil {
		t.Fatal(err)
	}

	if err := r.RunEventLoopFor(3 * time.Second); err != nil {
		t.Fatalf("RunEventLoopFor: %v", err)
	}
	select {
	case <-doneCh:
	default:
		t.Fatal("server Promise did not resolve")
	}
}

func TestTUI_Style_RoundTrip(t *testing.T) {
	r := sharedNodeCompat(t)
	out, err := r.Eval(`Ramune.tui.style('hi', { bold: true, padding: [0, 1] })`)
	if err != nil {
		t.Fatal(err)
	}
	s := out.String()
	// Padding should add a leading + trailing space; bold is an ANSI
	// escape that may or may not show depending on color profile, so
	// only assert on the padded payload.
	if !strings.Contains(s, " hi ") {
		t.Fatalf("expected padded content in %q", s)
	}
}

func TestTUI_RunesInput_MultiRuneAndPaste(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.input.init('');
		s = Ramune.tui.input.handleKey(s, {type:'key', key:'ab', runes:'ab', runesKey:true}) || s;
		s = Ramune.tui.input.handleKey(s, {type:'key', key:'[x\ny]', runes:'x\ny', runesKey:true, paste:true}) || s;
		return JSON.stringify(s);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); !strings.Contains(got, `"value":"abx y"`) || !strings.Contains(got, `"cursor":5`) {
		t.Fatalf("multi-rune and paste insertion: %s", got)
	}
}

func TestTUI_RunesTextarea_MultiRuneAndPaste(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.textarea.init('');
		s = Ramune.tui.textarea.handleKey(s, {type:'key', key:'ab', runes:'ab', runesKey:true}) || s;
		s = Ramune.tui.textarea.handleKey(s, {type:'key', key:'[x\ny]', runes:'x\ny', runesKey:true, paste:true}) || s;
		return JSON.stringify(s);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); !strings.Contains(got, `"value":"abx\ny"`) || !strings.Contains(got, `"row":1`) || !strings.Contains(got, `"col":1`) {
		t.Fatalf("multi-rune and paste insertion: %s", got)
	}
}

func TestTUI_RunesForm_MultiRuneAndPaste(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var s = Ramune.tui.form.init([
			{name:'name', type:'text'},
			{name:'bio', type:'textarea'},
		]);
		s = Ramune.tui.form.handleKey(s, {type:'key', key:'ab', runes:'ab', runesKey:true}) || s;
		s = Ramune.tui.form.handleKey(s, {type:'key', key:'tab'}) || s;
		s = Ramune.tui.form.handleKey(s, {type:'key', key:'[x\ny]', runes:'x\ny', runesKey:true, paste:true}) || s;
		return JSON.stringify(Ramune.tui.form.values(s));
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	if got := v.String(); !strings.Contains(got, `"name":"ab"`) || !strings.Contains(got, `"bio":"x\ny"`) {
		t.Fatalf("form rune insertion: %s", got)
	}
}

func TestTUI_Keymap_SpaceBinding(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`(function() {
		var km = Ramune.tui.keymap({
			pause: { keys: [' '] },
			top: { keys: ['g g'] },
		});
		var space = km.match({type:'key', key:' '});
		var chord1 = km.match({type:'key', key:'g'});
		var chord2 = km.match({type:'key', key:'g'});
		return JSON.stringify({space:space, chord1:chord1, chord2:chord2});
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	for _, want := range []string{`"space":"pause"`, `"chord1":null`, `"chord2":"top"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
}

func runTUITimerScript(t *testing.T, script string) string {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()
	if err := tui.Install(r); err != nil {
		t.Fatal(err)
	}
	type result struct{ text string }
	ch := make(chan string, 1)
	if err := r.RegisterFunc("__timerDone", func(args []any) (any, error) {
		if len(args) > 0 {
			ch <- fmt.Sprint(args[0])
		} else {
			ch <- ""
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Exec(script); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoopFor(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case out := <-ch:
		return out
	default:
		t.Fatal("timer script did not finish")
		return ""
	}
}

func TestTUI_CmdFactorySemantics(t *testing.T) {
	out := runTUITimerScript(t, `
		var sent = [];
		Ramune.tui.dispatch = function(msg) { sent.push(msg); };
		Ramune.tui.Cmd.delay(5, function() { return {type:'delay'}; });
		Ramune.tui.Cmd.delay(6, function() { return null; });
		var n = 0;
		var everyToken = Ramune.tui.Cmd.every(5, function() {
			n++;
			return n === 1 ? {type:'every'} : undefined;
		});
		Ramune.tui.Cmd.fromPromise(Promise.resolve(3), function(v) { return {type:'resolve', value:v}; });
		Ramune.tui.Cmd.fromPromise(Promise.reject('x'), null, function(v) { return {type:'reject', value:v}; });
		setTimeout(function() {
			Ramune.tui.Cmd.cancelEvery(everyToken);
			__timerDone(JSON.stringify(sent));
		}, 40);
	`)
	for _, want := range []string{`{"type":"delay"}`, `{"type":"every"}`, `{"type":"resolve","value":3}`, `{"type":"reject","value":"x"}`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	if strings.Contains(out, "null") || strings.Count(out, `"type":"every"`) != 1 {
		t.Errorf("undefined/null factory results must not dispatch: %s", out)
	}
}

func runTUIHeadless(t *testing.T, script string) (string, string) {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()
	if err := tui.Install(r); err != nil {
		t.Fatal(err)
	}
	ch := make(chan string, 1)
	if err := r.RegisterFunc("__headlessDone", func(args []any) (any, error) {
		if len(args) > 0 {
			ch <- fmt.Sprint(args[0])
		} else {
			ch <- ""
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Exec(script); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoopFor(3 * time.Second); err != nil {
		t.Fatalf("event loop: %v", err)
	}
	select {
	case out := <-ch:
		var env struct {
			State  json.RawMessage `json:"state"`
			Output string          `json:"output"`
		}
		if err := json.Unmarshal([]byte(out), &env); err != nil {
			t.Fatalf("envelope %q: %v", out, err)
		}
		return string(env.State), env.Output
	default:
		t.Fatal("program promise did not settle")
		return "", ""
	}
}

func TestTUI_Headless_DispatchDoesNotDeadlock(t *testing.T) {
	state, _ := runTUIHeadless(t, `
		var p = Ramune.tui.run({
			init: function() { return {seen: []}; },
			update: function(s, m) {
				if (m.type === 'key') return s;
				s = {seen: s.seen.concat([m.type])};
				if (m.type === 'one') Ramune.tui.dispatch({type:'from-update'});
				if (m.type === 'from-update') return Ramune.tui.Cmd.quit(s);
				return s;
			},
			view: function() { return 'x'; },
			headless: true,
		});
		p.then(function(env) { __headlessDone(JSON.stringify(env)); });
		setTimeout(function() {
			Ramune.tui.dispatch({type:'one'});
			Ramune.tui.dispatch({type:'two'});
		}, 20);
	`)
	one := strings.Index(state, `"one"`)
	fromUpdate := strings.Index(state, `"from-update"`)
	two := strings.Index(state, `"two"`)
	if one < 0 || fromUpdate < 0 || two < 0 || !(one < two && two < fromUpdate) {
		t.Fatalf("dispatches out of order or missing in state %s", state)
	}
}

// Ramune.tui.quit() called from update, while Bubbletea waits for update to
// return, stops the program after the messages dispatched before it.
func TestTUI_Headless_QuitFromUpdateDoesNotDeadlock(t *testing.T) {
	state, _ := runTUIHeadless(t, `
		var p = Ramune.tui.run({
			init: function() { return {seen: []}; },
			update: function(s, m) {
				if (m.type === 'key') return s;
				if (m.type === 'go') {
					Ramune.tui.dispatch({type:'before-quit'});
					Ramune.tui.quit();
					Ramune.tui.dispatch({type:'after-quit'});
				}
				return {seen: s.seen.concat([m.type])};
			},
			view: function() { return 'x'; },
			headless: true,
		});
		p.then(function(env) { __headlessDone(JSON.stringify(env)); });
		setTimeout(function() { Ramune.tui.dispatch({type:'go'}); }, 20);
	`)
	if state != `{"seen":["go","before-quit"]}` {
		t.Fatalf("state = %s", state)
	}
}

func TestTUI_Headless_EveryWhileKeysProcessed(t *testing.T) {
	state, _ := runTUIHeadless(t, `
		var p = Ramune.tui.run({
			init: function() { return {ticks: 0, keys: 0}; },
			update: function(s, m) {
				if (m.type === 'tick') s = {ticks: s.ticks + 1, keys: s.keys};
				if (m.type === 'key') s = {ticks: s.ticks, keys: s.keys + 1};
				if (m.type === 'q') return Ramune.tui.Cmd.quit(s);
				return s;
			},
			view: function() { return 'x'; },
			headless: true,
		});
		p.then(function(env) { __headlessDone(JSON.stringify(env)); });
		var token = Ramune.tui.Cmd.every(1, function() { return {type:'tick'}; });
		setTimeout(function() {
			for (var i = 0; i < 100; i++) Ramune.tui.dispatch({type:'key'});
		}, 20);
		setTimeout(function() {
			Ramune.tui.Cmd.cancelEvery(token);
			Ramune.tui.dispatch({type:'q'});
		}, 220);
	`)
	if !strings.Contains(state, `"keys":100`) {
		t.Fatalf("keys missing in %s", state)
	}
	if !strings.Contains(state, `"ticks":`) || strings.Contains(state, `"ticks":0`) {
		t.Fatalf("timer ticks missing in %s", state)
	}
}

func TestTUI_Headless_FinalFrameSurvivesExit(t *testing.T) {
	_, output := runTUIHeadless(t, `
		var p = Ramune.tui.run({
			init: function() { return {}; },
			update: function(s, m) { return m.type === 'q' ? Ramune.tui.Cmd.quit(s) : s; },
			view: function() { return 'FINAL'; },
			headless: true,
		});
		p.then(function(env) { __headlessDone(JSON.stringify(env)); });
		setTimeout(function() { Ramune.tui.dispatch({type:'q'}); }, 20);
	`)
	if !strings.Contains(output, "FINAL\r\n") {
		t.Fatalf("final frame is not newline-terminated; shutdown erase can wipe it: %q", output)
	}
	if strings.Contains(output, "FINAL\x1b[2K") || strings.Contains(output, "FINAL\r\x1b[2K") {
		t.Fatalf("final frame is erased on exit: %q", output)
	}
}

func TestTUI_Textarea_ExactColumnWidth(t *testing.T) {
	r := sharedNodeCompat(t)
	v, err := r.Eval(`Ramune.tui.Textarea({value:'x', rows:2, cols:6, focused:false})`)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(v.String(), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines in %q", len(lines), v.String())
	}
	for i, line := range lines {
		if len(line) != 6 {
			t.Errorf("line %d length %d, want 6: %q", i, len(line), line)
		}
	}
}

func TestTUI_ServeSSH_EphemeralHostKeyWritesNothing(t *testing.T) {
	if _, err := os.Stat("id_ed25519"); err == nil {
		t.Skip("id_ed25519 already exists in the working directory")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()
	if err := tui.Install(r); err != nil {
		t.Fatal(err)
	}
	doneCh := make(chan struct{})
	if err := r.RegisterFunc("__sshEphemeralDone", func(args []any) (any, error) {
		select {
		case <-doneCh:
		default:
			close(doneCh)
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	script := `
		var serverId = 0;
		var phase = 1;
		function startServer() {
			Ramune.tui.serveSSH({
				addr: '` + addr + `',
				init: function() { return {}; },
				update: function(s) { return s; },
				view: function() { return ''; },
				onStart: function(id) { serverId = id; },
			}).then(function() {
				if (phase === 1) { phase = 2; startServer(); }
				else __sshEphemeralDone();
			}, function() { __sshEphemeralDone(); });
		}
		startServer();
	`
	if err := r.Exec(script); err != nil {
		t.Fatal(err)
	}
	loopErr := make(chan error, 1)
	go func() { loopErr <- r.RunEventLoopFor(8 * time.Second) }()

	hostKey := func() []byte {
		var key []byte
		cfg := &gossh.ClientConfig{
			User: "u",
			Auth: []gossh.AuthMethod{gossh.Password("x")},
			HostKeyCallback: func(_ string, _ net.Addr, remote gossh.PublicKey) error {
				key = append([]byte(nil), remote.Marshal()...)
				return nil
			},
			Timeout: 300 * time.Millisecond,
		}
		conn, err := gossh.Dial("tcp", addr, cfg)
		if conn != nil {
			conn.Close()
		}
		_ = err // authentication is expected to fail after the host key callback
		return key
	}

	var first []byte
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(first) == 0 {
		first = hostKey()
		if len(first) == 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if len(first) == 0 {
		t.Fatal("first SSH host key was not presented")
	}
	if _, err := r.Eval(`Ramune.tui.stopSSH(serverId)`); err != nil {
		t.Fatal(err)
	}

	var second []byte
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		candidate := hostKey()
		if len(candidate) != 0 && !bytes.Equal(candidate, first) {
			second = candidate
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if len(second) == 0 {
		t.Fatal("second server start did not present a different host key")
	}
	if _, err := r.Eval(`Ramune.tui.stopSSH(serverId)`); err != nil {
		t.Fatal(err)
	}

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("server promise chain did not finish")
	}
	if err := <-loopErr; err != nil {
		t.Fatalf("event loop: %v", err)
	}
	for _, name := range []string{"id_ed25519", "id_ed25519.pub"} {
		if _, err := os.Stat(name); err == nil {
			t.Fatalf("%s appeared in the working directory", name)
		}
	}
}

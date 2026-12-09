package ramune_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// navigateStep is the outcome of one Bun.WebView navigate() call.
type navigateStep struct {
	Name    string `json:"name"`
	Result  string `json:"result"`
	MS      int    `json:"ms"`
	Loading bool   `json:"loading"`
	URL     string `json:"url"`
}

// runNavigations creates a Bun.WebView and, right after its constructor,
// navigates to each URL in turn. A navigate() that has not settled after
// limit counts as "pending".
func runNavigations(t *testing.T, r *ramune.Runtime, urls [][2]string, limit time.Duration) (steps []navigateStep, navigated []string, err error) {
	t.Helper()
	list, _ := json.Marshal(urls)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(len(urls)+2)*limit)
	defer cancel()
	v, err := r.EvalAsyncWithContext(ctx, fmt.Sprintf(`(async () => {
		const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
		const navigated = [];
		const wv = new Bun.WebView({ width: 640, height: 480 });
		wv.onNavigated = (url) => navigated.push(url);
		const steps = [];
		try {
			for (const [name, url] of %s) {
				const start = Date.now();
				const result = await Promise.race([
					wv.navigate(url).then(() => "loaded", (e) => "rejected: " + e.message),
					sleep(%d).then(() => "pending"),
				]);
				steps.push({ name, result, ms: Date.now() - start, loading: wv.loading, url: wv.url });
			}
		} finally {
			wv.close();
		}
		return JSON.stringify({ steps, navigated });
	})()`, list, limit.Milliseconds()))
	if err != nil {
		return nil, nil, err
	}
	defer v.Close()
	s, _ := v.GoString()
	var out struct {
		Steps     []navigateStep `json:"steps"`
		Navigated []string       `json:"navigated"`
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("result %q: %v", s, err)
	}
	return out.Steps, out.Navigated, nil
}

// TestCDPNavigateFakeChrome drives Bun.WebView against a scripted DevTools
// endpoint (see fakeDevTools) that answers in the orders headless Chrome
// was seen to use. Each navigate() must settle when its own document has
// loaded, not after the 30 s fallback.
func TestCDPNavigateFakeChrome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Chrome is a shell script")
	}
	base := setupFakeChrome(t, 300*time.Millisecond)
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()

	steps, navigated, err := runNavigations(t, r, [][2]string{
		// The first navigation runs before the renderer has enabled the Page
		// domain, unless the WebView waits for Page.enable's answer.
		{"first navigate", base + "/first"},
		// Same-document: no loader, no load event.
		{"fragment", base + "/first#part"},
		// The new document's events come before the answer to Page.navigate.
		{"events before answer", base + "/events-first"},
		// The previous document's load event comes after the answer.
		{"stale load event", base + "/stale-load"},
	}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range steps {
		t.Logf("%-20s %-8s %5d ms  loading=%v url=%s", s.Name, s.Result, s.MS, s.Loading, strings.TrimPrefix(s.URL, base))
	}
	t.Logf("onNavigated: %q", navigated)
	if len(steps) != 4 {
		t.Fatalf("got %d steps, want 4", len(steps))
	}
	want := []string{"/first", "/first#part", "/events-first", "/stale-load"}
	for i, s := range steps {
		if s.Result != "loaded" || s.Loading || s.URL != base+want[i] {
			t.Errorf("%s: navigate() %s after %d ms, loading=%v, url=%q; want it loaded, loading=false, url=%q",
				s.Name, s.Result, s.MS, s.Loading, s.URL, base+want[i])
		}
	}
	if s := steps[3]; s.MS < 250 {
		t.Errorf("%s: navigate() settled after %d ms, on the previous document's load event; the new document loads after %v",
			s.Name, s.MS, fakeStaleCommitDelay)
	}
	if len(navigated) == 0 || navigated[0] != base+"/first" {
		t.Errorf("onNavigated calls %q: want the first navigation's %q first", navigated, base+"/first")
	}
}

// TestCDPNavigateChrome runs navigate() in headless Chrome: right after the
// constructor, to a fragment of the page, and to another page. It starts
// Chrome, so it runs only when RAMUNE_TEST_CHROME is set.
func TestCDPNavigateChrome(t *testing.T) {
	if os.Getenv("RAMUNE_TEST_CHROME") == "" {
		t.Skip("set RAMUNE_TEST_CHROME=1 to run navigate() in headless Chrome")
	}
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<!doctype html><title>%s</title><p id=part>%s", strings.Trim(req.URL.Path, "/"), req.URL.Path)
	}))
	defer pages.Close()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()

	base := pages.URL
	steps, navigated, err := runNavigations(t, r, [][2]string{
		{"first navigate", base + "/one"},
		{"fragment", base + "/one#part"},
		{"second page", base + "/two"},
	}, 10*time.Second)
	if err != nil {
		if strings.Contains(err.Error(), "Chrome/Chromium not found") {
			t.Skip("Chrome is not installed")
		}
		t.Fatal(err)
	}
	for _, s := range steps {
		t.Logf("%-15s %-8s %5d ms  loading=%v url=%s", s.Name, s.Result, s.MS, s.Loading, strings.TrimPrefix(s.URL, base))
	}
	t.Logf("onNavigated: %q", navigated)
	want := []string{"/one", "/one#part", "/two"}
	if len(steps) != len(want) {
		t.Fatalf("got %d steps, want %d", len(steps), len(want))
	}
	for i, s := range steps {
		if s.Result != "loaded" || s.Loading || s.URL != base+want[i] {
			t.Errorf("%s: navigate() %s after %d ms, loading=%v, url=%q; want it loaded, loading=false, url=%q",
				s.Name, s.Result, s.MS, s.Loading, s.URL, base+want[i])
		}
	}
	if len(navigated) < 2 || navigated[0] != base+"/one" || navigated[len(navigated)-1] != base+"/two" {
		t.Errorf("onNavigated calls %q: want %q first and %q last", navigated, base+"/one", base+"/two")
	}
}

// fakeStaleCommitDelay is how long after a stale load event the fake's
// /stale-load document commits and loads.
const fakeStaleCommitDelay = 300 * time.Millisecond

// A test binary whose RAMUNE_FAKE_CDP_CHROME variable is set acts as the
// fake Chrome. Ramune starts it through CHROME_PATH with the real pipe
// transport: file descriptor 3 carries commands to the fake, descriptor 4
// carries answers and events back, and every JSON message ends in NUL.
func init() {
	if os.Getenv("RAMUNE_CDP_EXIT_CHILD") != "" {
		// The fake Chrome grandchildren must not see this mode variable.
		os.Unsetenv("RAMUNE_CDP_EXIT_CHILD")
		r, err := ramune.New(ramune.NodeCompat())
		if err == nil {
			_ = r.Exec(`var wv = new Bun.WebView(); process.exit(0);`)
			_ = r.RunEventLoopFor(time.Second)
		}
		os.Exit(2)
	}
	if delay := os.Getenv("RAMUNE_FAKE_CDP_CHROME"); delay != "" {
		fakeChromePipeMain(delay)
		os.Exit(0)
	}
}

func setupFakeChrome(t *testing.T, rendererDelay time.Duration) string {
	t.Helper()
	t.Setenv("CHROME_PATH", os.Args[0])
	t.Setenv("RAMUNE_FAKE_CDP_CHROME", rendererDelay.String())
	return "http://fake.test"
}

type fakePipeCommand struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
	SessionID string          `json:"sessionId,omitempty"`
}

type fakePipeState struct {
	mu          sync.Mutex
	out         *bufio.Writer
	pageEnabled bool
	url         string
	loaders     int
	entries     []string
	current     int
}

func fakeChromePipeMain(delayText string) {
	if pidfile := os.Getenv("RAMUNE_FAKE_CDP_PIDFILE"); pidfile != "" {
		_ = os.WriteFile(pidfile, []byte(strconv.Itoa(os.Getpid())), 0o644)
	}
	delay, err := time.ParseDuration(delayText)
	if err != nil {
		delay = 0
	}
	input := os.NewFile(3, "cdp-input")
	output := os.NewFile(4, "cdp-output")
	if input == nil || output == nil {
		os.Exit(2)
	}
	state := &fakePipeState{out: bufio.NewWriter(output), current: -1}
	reader := bufio.NewReader(input)

	renderer := make(chan fakePipeCommand, 64)
	go func() {
		time.Sleep(delay)
		for cmd := range renderer {
			if cmd.Method == "Page.enable" {
				state.mu.Lock()
				state.pageEnabled = true
				state.mu.Unlock()
			}
			result := map[string]any{}
			if cmd.Method == "Page.addScriptToEvaluateOnNewDocument" {
				result["identifier"] = "SCRIPT"
			}
			state.answer(cmd, result)
		}
	}()

	for {
		payload, err := readPipeTestMessage(reader)
		if err != nil {
			return
		}
		var cmd fakePipeCommand
		if json.Unmarshal(payload, &cmd) != nil {
			continue
		}
		switch cmd.Method {
		case "Target.getTargets":
			state.answer(cmd, map[string]any{"targetInfos": []map[string]any{{"targetId": "PAGE", "type": "page"}}})
		case "Target.attachToTarget":
			state.answer(cmd, map[string]any{"sessionId": "SESSION"})
		case "Page.navigate":
			state.navigate(cmd)
		case "Page.getNavigationHistory":
			state.history(cmd)
		case "Page.navigateToHistoryEntry":
			state.historyNavigate(cmd)
		case "Runtime.evaluate":
			state.evaluate(cmd)
		case "Browser.close":
			// Chrome answers, then exits.
			state.answer(cmd, map[string]any{})
			os.Exit(0)
		default:
			renderer <- cmd
		}
	}
}

func readPipeTestMessage(r *bufio.Reader) ([]byte, error) {
	var payload []byte
	for {
		fragment, err := r.ReadSlice(0)
		payload = append(payload, fragment...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(payload) == 0 {
			return nil, io.EOF
		}
		return payload[:len(payload)-1], nil
	}
}

func (f *fakePipeState) send(msgs ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, msg := range msgs {
		data, _ := json.Marshal(msg)
		f.out.Write(data)
		f.out.WriteByte(0)
	}
	f.out.Flush()
}

func (f *fakePipeState) answer(cmd fakePipeCommand, result map[string]any) {
	msg := map[string]any{"id": cmd.ID, "result": result}
	if cmd.SessionID != "" {
		msg["sessionId"] = cmd.SessionID
	}
	f.send(msg)
}

func (f *fakePipeState) event(cmd fakePipeCommand, method string, params map[string]any) map[string]any {
	msg := map[string]any{"method": method, "params": params}
	if cmd.SessionID != "" {
		msg["sessionId"] = cmd.SessionID
	}
	return msg
}

func fakeSameDocument(a, b string) bool {
	ab, _, _ := strings.Cut(a, "#")
	bb, _, _ := strings.Cut(b, "#")
	return ab == bb
}

// remember records a cross-document navigation or a fragment navigation as
// a history entry, closely enough for the history navigation tests.
func (f *fakePipeState) remember(url string) {
	if f.current+1 < len(f.entries) {
		f.entries = f.entries[:f.current+1]
	}
	f.entries = append(f.entries, url)
	f.current = len(f.entries) - 1
}

func (f *fakePipeState) navigate(cmd fakePipeCommand) {
	var params struct {
		URL string `json:"url"`
	}
	json.Unmarshal(cmd.Params, &params)
	f.mu.Lock()
	enabled := f.pageEnabled
	sameDocument := f.url != "" && fakeSameDocument(f.url, params.URL)
	f.url = params.URL
	f.loaders++
	loader := fmt.Sprintf("LOADER%d", f.loaders)
	f.remember(params.URL)
	f.mu.Unlock()

	frame := map[string]any{"id": "FRAME", "loaderId": loader, "url": params.URL}
	committed := f.event(cmd, "Page.frameNavigated", map[string]any{"frame": frame, "type": "Navigation"})
	loaded := f.event(cmd, "Page.loadEventFired", map[string]any{"timestamp": 1})
	answer := map[string]any{"id": cmd.ID, "result": map[string]any{"frameId": "FRAME", "loaderId": loader}}
	if cmd.SessionID != "" {
		answer["sessionId"] = cmd.SessionID
	}
	_, targetPath, _ := strings.Cut(params.URL, "fake.test")
	switch {
	case sameDocument:
		answer["result"] = map[string]any{"frameId": "FRAME"}
		f.send(answer, f.event(cmd, "Page.navigatedWithinDocument", map[string]any{"frameId": "FRAME", "url": params.URL}))
	case !enabled:
		f.send(answer, f.event(cmd, "Page.frameStoppedLoading", map[string]any{"frameId": "FRAME"}))
	case strings.HasSuffix(targetPath, "/events-first"):
		f.send(committed, loaded, answer)
	case strings.HasSuffix(targetPath, "/stale-load"):
		f.send(answer)
		time.Sleep(100 * time.Millisecond)
		f.send(loaded) // the previous document's
		time.Sleep(fakeStaleCommitDelay)
		f.send(committed, loaded)
	default:
		f.send(answer, committed, loaded)
	}
}

func (f *fakePipeState) evaluate(cmd fakePipeCommand) {
	var params struct {
		Expression string `json:"expression"`
	}
	json.Unmarshal(cmd.Params, &params)
	var result map[string]any
	switch {
	case strings.Contains(params.Expression, "TypeError") && strings.Contains(params.Expression, "boom"):
		result = map[string]any{"exceptionDetails": map[string]any{
			"text": "Uncaught",
			"exception": map[string]any{
				"type": "object", "subtype": "error",
				"description": "TypeError: boom\n    at eval (<anonymous>)",
			},
		}}
	case strings.Contains(params.Expression, "throw 42"):
		result = map[string]any{"exceptionDetails": map[string]any{
			"text":      "Uncaught",
			"exception": map[string]any{"type": "number", "value": 42, "description": "42"},
		}}
	default:
		result = map[string]any{"result": map[string]any{"type": "undefined"}}
	}
	f.answer(cmd, result)
}

func (f *fakePipeState) history(cmd fakePipeCommand) {
	f.mu.Lock()
	entries := make([]map[string]any, len(f.entries))
	for i, url := range f.entries {
		entries[i] = map[string]any{"id": i + 1, "url": url, "title": ""}
	}
	current := f.current
	f.mu.Unlock()
	f.answer(cmd, map[string]any{"entries": entries, "currentIndex": current})
}

func (f *fakePipeState) historyNavigate(cmd fakePipeCommand) {
	var params struct {
		EntryID int `json:"entryId"`
	}
	json.Unmarshal(cmd.Params, &params)
	f.mu.Lock()
	index := params.EntryID - 1
	if index < 0 || index >= len(f.entries) {
		f.mu.Unlock()
		f.answer(cmd, map[string]any{})
		return
	}
	url := f.entries[index]
	sameDocument := f.current >= 0 && fakeSameDocument(f.entries[f.current], url)
	f.current = index
	f.url = url
	f.loaders++
	loader := fmt.Sprintf("LOADER%d", f.loaders)
	f.mu.Unlock()

	f.answer(cmd, map[string]any{})
	if sameDocument {
		f.send(f.event(cmd, "Page.navigatedWithinDocument", map[string]any{"frameId": "FRAME", "url": url}))
		return
	}
	frame := map[string]any{"id": "FRAME", "loaderId": loader, "url": url}
	f.send(
		f.event(cmd, "Page.frameNavigated", map[string]any{"frame": frame, "type": "Navigation"}),
		f.event(cmd, "Page.loadEventFired", map[string]any{"timestamp": 1}),
	)
}

func runWebViewScript(t *testing.T, script string) string {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	v, err := r.EvalAsyncWithContext(ctx, script)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	return v.String()
}

func TestCDPEvaluateErrorMessagesFakeChrome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Chrome uses the pipe transport")
	}
	setupFakeChrome(t, 0)
	out := runWebViewScript(t, `(async () => {
		const wv = new Bun.WebView();
		const errors = [];
		for (const source of ['throw new TypeError("boom")', 'throw 42']) {
			try { await wv.evaluate(source); errors.push('missing'); }
			catch (e) { errors.push(e.message); }
		}
		wv.close();
		return JSON.stringify(errors);
	})()`)
	if !strings.Contains(out, "TypeError: boom") {
		t.Errorf("Error object exception must use its first description line: %s", out)
	}
	if !strings.Contains(out, `,"42"`) && !strings.Contains(out, `["42"`) {
		t.Errorf("primitive exception must use its value: %s", out)
	}
	if strings.Contains(out, "Uncaught") {
		t.Errorf("generic exceptionDetails.text leaked into rejection: %s", out)
	}
}

func TestCDPHistoryBackForwardFakeChrome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Chrome uses the pipe transport")
	}
	base := setupFakeChrome(t, 0)
	out := runWebViewScript(t, fmt.Sprintf(`(async () => {
		const wv = new Bun.WebView();
		const seen = [];
		await wv.navigate('%s/one');
		await wv.navigate('%s/two');
		await wv.back();
		seen.push('back:' + wv.url);
		await wv.forward();
		seen.push('forward:' + wv.url);
		await wv.forward();
		seen.push('end:' + wv.url);
		wv.close();

		const sameDoc = new Bun.WebView();
		await sameDoc.navigate('%s/one');
		await sameDoc.navigate('%s/one#part');
		await sameDoc.back();
		seen.push('same-doc:' + sameDoc.url);
		sameDoc.close();
		return JSON.stringify(seen);
	})()`, base, base, base, base))
	for _, want := range []string{"back:http://fake.test/one", "forward:http://fake.test/two", "end:http://fake.test/two", "same-doc:http://fake.test/one"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
}

func TestCDPProcessExitClosesPipeChrome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no pipe transport")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	pidfile := filepath.Join(t.TempDir(), "fake-chrome.pid")
	cmd.Env = append(os.Environ(),
		"RAMUNE_CDP_EXIT_CHILD=1",
		"RAMUNE_FAKE_CDP_CHROME=0s",
		"RAMUNE_FAKE_CDP_PIDFILE="+pidfile,
		"CHROME_PATH="+os.Args[0],
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	pidBytes, err := os.ReadFile(pidfile)
	if err != nil {
		t.Fatalf("fake Chrome did not write its pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatalf("fake Chrome pid %q: %v", pidBytes, err)
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatalf("find fake Chrome process %d: %v", pid, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := process.Signal(syscall.Signal(0)); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pipe Chrome process %d is still alive", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestCDPRealChromeViewportTitleEvaluateAndHistory(t *testing.T) {
	if os.Getenv("RAMUNE_TEST_CHROME") == "" {
		t.Skip("set RAMUNE_TEST_CHROME=1 to run in headless Chrome")
	}
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch req.URL.Path {
		case "/one":
			fmt.Fprint(w, "<!doctype html><title>Hello</title><p>one</p>")
		case "/two":
			fmt.Fprint(w, "<!doctype html><title>Second</title><p>two</p>")
		case "/notitle":
			fmt.Fprint(w, "<!doctype html><p>untitled</p>")
		case "/settitle":
			fmt.Fprint(w, "<!doctype html><script>document.title='Later'</script><p>x</p>")
		}
	}))
	defer pages.Close()
	out := runWebViewScript(t, fmt.Sprintf(`(async () => {
		const wv = new Bun.WebView({width: 800, height: 600});
		const seen = [];
		const navs = [];
		wv.onNavigated = (url, title) => navs.push(url + '|' + title);
		await wv.navigate('%s/one');
		seen.push('inner:' + await wv.evaluate('window.innerWidth + "x" + window.innerHeight'));
		seen.push('title:' + wv.title);
		const png = await wv.screenshot();
		const dv = new DataView(png.buffer, png.byteOffset);
		seen.push('png:' + dv.getUint32(16) + 'x' + dv.getUint32(20));
		try { await wv.evaluate('throw new TypeError("boom")'); seen.push('eval:missing'); }
		catch (e) { seen.push('eval:' + e.message); }
		try { await wv.evaluate('throw 42'); seen.push('prim:missing'); }
		catch (e) { seen.push('prim:' + e.message); }
		await wv.navigate('%s/two');
		await wv.back();
		seen.push('back:' + wv.url);
		await wv.forward();
		seen.push('forward:' + wv.url);
		await wv.navigate('%s/settitle');
		await new Promise((resolve) => setTimeout(resolve, 100));
		seen.push('mutated:' + wv.title);
		await wv.navigate('%s/notitle');
		await new Promise((resolve) => setTimeout(resolve, 100));
		seen.push('empty:' + wv.title);
		seen.push('navs:' + navs.join(','));
		wv.close();
		return JSON.stringify(seen);
	})()`, pages.URL, pages.URL, pages.URL, pages.URL))
	checks := []string{
		"inner:800x600", "png:800x600", "title:Hello", "eval:TypeError: boom", "prim:42",
		"back:" + pages.URL + "/one", "forward:" + pages.URL + "/two",
		"mutated:Later", "empty:",
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	var entries []string
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("decode entries: %v (%s)", err, out)
	}
	emptySeen := false
	navTitleSeen := false
	for _, entry := range entries {
		if entry == "empty:" {
			emptySeen = true
		}
		if strings.Contains(entry, "/one|Hello") {
			navTitleSeen = true
		}
	}
	if !emptySeen {
		t.Errorf("untitled page must produce an empty title: %v", entries)
	}
	if !navTitleSeen {
		t.Errorf("onNavigated must receive document.title: %v", entries)
	}
	if strings.Contains(out, "eval:Uncaught") || strings.Contains(out, "prim:Uncaught") {
		t.Errorf("generic exception text leaked: %s", out)
	}
}

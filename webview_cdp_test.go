package ramune_test

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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
	f := newFakeDevTools(t, 300*time.Millisecond)
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime: %v", err)
	}
	defer r.Close()

	base := f.srv.URL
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

// fakeDevTools is a DevTools endpoint with one page target, and a CHROME_PATH
// script that announces it. It answers the way headless Chrome does when
// its renderer starts late: Page.navigate runs in the browser at once, while
// Page.enable and the other commands wait for the renderer (rendererDelay)
// and then run in order. Chrome reports Page.frameNavigated and
// Page.loadEventFired only for documents that commit after the Page domain
// is enabled; before, only the browser's Page.frameStoppedLoading. A
// navigation to a fragment of the current page answers without a loaderId
// and fires Page.navigatedWithinDocument, as Chrome does. The paths
// /events-first and /stale-load choose other orders of the messages.
type fakeDevTools struct {
	t             *testing.T
	srv           *httptest.Server
	rendererDelay time.Duration

	mu          sync.Mutex // guards the fields below and writes to w
	w           *bufio.Writer
	conns       []net.Conn
	pageEnabled bool
	url         string
	loaders     int
}

func newFakeDevTools(t *testing.T, rendererDelay time.Duration) *fakeDevTools {
	f := &fakeDevTools{t: t, rendererDelay: rendererDelay}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(func() {
		f.mu.Lock()
		for _, c := range f.conns {
			c.Close()
		}
		f.mu.Unlock()
		f.srv.Close()
	})
	host := strings.TrimPrefix(f.srv.URL, "http://")
	script := filepath.Join(t.TempDir(), "chrome")
	body := fmt.Sprintf("#!/bin/sh\necho 'DevTools listening on ws://%s/devtools/browser/fake' >&2\nexec sleep 120\n", host)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHROME_PATH", script)
	return f
}

func (f *fakeDevTools) serveHTTP(w http.ResponseWriter, req *http.Request) {
	switch req.URL.Path {
	case "/json/list":
		fmt.Fprintf(w, `[{"type":"page","webSocketDebuggerUrl":"ws://%s/devtools/page/1"}]`, req.Host)
	case "/devtools/page/1":
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			f.t.Errorf("hijack: %v", err)
			return
		}
		accept := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			base64.StdEncoding.EncodeToString(accept[:]))
		rw.Flush()
		f.mu.Lock()
		f.w = rw.Writer
		f.conns = append(f.conns, conn)
		f.mu.Unlock()
		go f.session(rw.Reader)
	default:
		// The pages themselves: the fake loads nothing.
		http.NotFound(w, req)
	}
}

type fakeCommand struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (f *fakeDevTools) session(r *bufio.Reader) {
	renderer := make(chan fakeCommand, 64)
	defer close(renderer)
	go func() {
		time.Sleep(f.rendererDelay)
		for cmd := range renderer {
			if cmd.Method == "Page.enable" {
				f.mu.Lock()
				f.pageEnabled = true
				f.mu.Unlock()
			}
			f.send(map[string]any{"id": cmd.ID, "result": map[string]any{}})
		}
	}()
	for {
		payload, err := readMaskedFrame(r)
		if err != nil {
			return
		}
		var cmd fakeCommand
		if err := json.Unmarshal(payload, &cmd); err != nil {
			f.t.Errorf("command %q: %v", payload, err)
			return
		}
		if cmd.Method == "Page.navigate" {
			f.navigate(cmd)
		} else {
			renderer <- cmd
		}
	}
}

func (f *fakeDevTools) navigate(cmd fakeCommand) {
	var p struct {
		URL string `json:"url"`
	}
	json.Unmarshal(cmd.Params, &p)
	f.mu.Lock()
	enabled := f.pageEnabled
	before, _, _ := strings.Cut(f.url, "#")
	target, _, hasFragment := strings.Cut(p.URL, "#")
	sameDocument := hasFragment && before == target
	f.url = p.URL
	f.loaders++
	loader := fmt.Sprintf("LOADER%d", f.loaders)
	f.mu.Unlock()

	frame := map[string]any{"id": "FRAME", "loaderId": loader, "url": p.URL}
	committed := map[string]any{"method": "Page.frameNavigated", "params": map[string]any{"frame": frame, "type": "Navigation"}}
	loaded := map[string]any{"method": "Page.loadEventFired", "params": map[string]any{"timestamp": 1}}
	answer := map[string]any{"id": cmd.ID, "result": map[string]any{"frameId": "FRAME", "loaderId": loader}}
	switch {
	case sameDocument:
		answer["result"] = map[string]any{"frameId": "FRAME"}
		f.send(answer, map[string]any{"method": "Page.navigatedWithinDocument", "params": map[string]any{"frameId": "FRAME", "url": p.URL}})
	case !enabled:
		f.send(answer, map[string]any{"method": "Page.frameStoppedLoading", "params": map[string]any{"frameId": "FRAME"}})
	case strings.HasSuffix(target, "/events-first"):
		f.send(committed, loaded, answer)
	case strings.HasSuffix(target, "/stale-load"):
		f.send(answer)
		time.Sleep(100 * time.Millisecond)
		f.send(loaded) // the previous document's
		time.Sleep(fakeStaleCommitDelay)
		f.send(committed, loaded)
	default:
		f.send(answer, committed, loaded)
	}
}

// send writes messages to the client in one flush.
func (f *fakeDevTools) send(msgs ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range msgs {
		data, _ := json.Marshal(m)
		f.w.WriteByte(0x81) // FIN, text
		switch n := len(data); {
		case n <= 125:
			f.w.WriteByte(byte(n))
		case n <= 0xffff:
			f.w.WriteByte(126)
			binary.Write(f.w, binary.BigEndian, uint16(n))
		default:
			f.w.WriteByte(127)
			binary.Write(f.w, binary.BigEndian, uint64(n))
		}
		f.w.Write(data)
	}
	f.w.Flush()
}

// readMaskedFrame reads one message from a WebSocket client.
func readMaskedFrame(r *bufio.Reader) ([]byte, error) {
	var payload []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		var mask [4]byte
		if h[1]&0x80 != 0 {
			if _, err := io.ReadFull(r, mask[:]); err != nil {
				return nil, err
			}
		}
		chunk := make([]byte, n)
		if _, err := io.ReadFull(r, chunk); err != nil {
			return nil, err
		}
		for i := range chunk {
			chunk[i] ^= mask[i%4]
		}
		if h[0]&0x0f == 8 { // close
			return nil, io.EOF
		}
		payload = append(payload, chunk...)
		if h[0]&0x80 != 0 {
			return payload, nil
		}
	}
}

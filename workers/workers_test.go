package workers_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/workers"
)

func newTestRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt
}

func TestIsWorkersStyle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want bool
	}{
		{"export default { fetch() {} }", true},
		{"// comment\nexport default {fetch(){}}", true},
		{"routerAdd('GET','/',()=>{})", false},
		{"", false},
	}
	for _, tc := range cases {
		got := workers.IsWorkersStyle(tc.in)
		if got != tc.want {
			t.Errorf("IsWorkersStyle(%q) = %v; want %v", tc.in, got, tc.want)
		}
	}
}

func TestTranspileModule(t *testing.T) {
	t.Parallel()
	src := `export default { hello: "world" };`
	out, err := workers.TranspileModule("m.ts", src)
	if err != nil {
		t.Fatalf("TranspileModule: %v", err)
	}
	if !strings.Contains(out, "__workers_export") {
		t.Errorf("expected __workers_export in output:\n%s", out)
	}
	if !strings.Contains(out, "world") {
		t.Errorf("expected original value preserved:\n%s", out)
	}
}

func TestRegisterHelloFetch(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  route: "/api/hello",
  async fetch(request) {
    const url = new URL(request.url);
    const name = url.searchParams.get("name") || "world";
    return Response.json({ message: "Hello, " + name + "!", method: request.method });
  },
};
`
	handler, err := workers.Register(rt, "hello.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/api/hello?name=Alice")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"Hello, Alice!"`) {
		t.Errorf("unexpected body: %s", body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Errorf("unexpected content-type: %s", ct)
	}
}

func TestRegisterWaitUntilReturnsFast(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
globalThis.__bgDone = false;
export default {
  route: "/wu",
  async fetch(_req, _env, ctx) {
    ctx.waitUntil(new Promise(resolve => setTimeout(() => {
      globalThis.__bgDone = true;
      resolve();
    }, 600)));
    return new Response("fast", { headers: { "Content-Type": "text/plain" } });
  },
};
`
	handler, err := workers.Register(rt, "wu.ts", module,
		workers.WithWaitUntilTimeout(5*time.Second))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	start := time.Now()
	resp, err := http.Get(srv.URL + "/wu")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	elapsed := time.Since(start)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if string(body) != "fast" {
		t.Errorf("body=%q want \"fast\"", body)
	}
	if elapsed > 500*time.Millisecond {
		t.Errorf("response took %s — waitUntil is blocking the handler", elapsed)
	}

	// Give the background promise up to 2s to finish.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		v, err := rt.Eval("globalThis.__bgDone === true")
		if err == nil && v != nil {
			done, _ := v.Bool()
			v.Close()
			if done {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("background waitUntil promise did not complete within 2s")
}

func TestRegisterStreamingResponse(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  route: "/sse",
  async fetch() {
    const enc = new TextEncoder();
    const stream = new ReadableStream({
      async start(c) {
        for (let i = 0; i < 3; i++) {
          c.enqueue(enc.encode("chunk" + i + "\n"));
          await new Promise(r => setTimeout(r, 40));
        }
        c.close();
      },
    });
    return new Response(stream, { headers: { "Content-Type": "text/plain" } });
  },
};
`
	handler, err := workers.Register(rt, "sse.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/sse", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if want := "chunk0\nchunk1\nchunk2\n"; !bytes.Equal(body, []byte(want)) {
		t.Errorf("streamed body = %q; want %q", body, want)
	}
}

func TestRegisterSecretsEnv(t *testing.T) {
	os.Setenv("RAMUNE_SECRET_HELLO", "world")
	t.Cleanup(func() { os.Unsetenv("RAMUNE_SECRET_HELLO") })

	rt := newTestRuntime(t)

	const module = `
export default {
  route: "/s",
  fetch(_req, env) {
    return Response.json({ hello: env.SECRETS.HELLO, frozen: Object.isFrozen(env.SECRETS) });
  },
};
`
	handler, err := workers.Register(rt, "s.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/s")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	got := string(body)
	if !strings.Contains(got, `"hello":"world"`) || !strings.Contains(got, `"frozen":true`) {
		t.Errorf("unexpected body: %s", got)
	}
}

func TestWithFetchFuncRoutesThroughFn(t *testing.T) {
	rt := newTestRuntime(t)

	var gotURL string
	fetchFn := func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"X-Routed": []string{"yes"}, "Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("from-go")),
		}, nil
	}

	const module = `
export default {
  async fetch(_req, _env) {
    const r = await fetch("https://upstream.example/hello");
    return Response.json({
      body: await r.text(),
      routed: r.headers.get("x-routed"),
      status: r.status,
    });
  },
};
`
	handler, err := workers.Register(rt, "fetch.ts", module, workers.WithFetchFunc(fetchFn))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	got := string(body)

	if gotURL != "https://upstream.example/hello" {
		t.Errorf("fetchFn received URL %q; want upstream.example/hello", gotURL)
	}
	for _, want := range []string{`"body":"from-go"`, `"routed":"yes"`, `"status":200`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in body: %s", want, got)
		}
	}
}

func TestAttachPreparedHandlerIsCloser(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  async fetch(_req, env, ctx) {
    ctx.waitUntil(new Promise(r => setTimeout(r, 50)));
    return new Response("ok");
  },
};
`
	handler, err := workers.Register(rt, "close.ts", module,
		workers.WithWaitUntilTimeout(500*time.Millisecond))
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	closer, ok := handler.(io.Closer)
	if !ok {
		t.Fatalf("handler does not implement io.Closer")
	}

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()

	// Close should wait for the waitUntil timer to settle.
	start := time.Now()
	if err := closer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 40*time.Millisecond {
		t.Errorf("Close returned too fast (%v); expected to wait for the 50ms waitUntil", elapsed)
	}

	// After close, new requests should 503.
	resp2, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET after close: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("after close, got status %d; want %d", resp2.StatusCode, http.StatusServiceUnavailable)
	}

	// Close again should be a no-op.
	if err := closer.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestRegisterMissingExport(t *testing.T) {
	t.Parallel()
	rt := newTestRuntime(t)
	_, err := workers.Register(rt, "nope.ts", "const x = 1;")
	if err == nil {
		t.Fatal("expected error for non-module source")
	}
	if !strings.Contains(err.Error(), "export default") {
		t.Errorf("error does not mention export default: %v", err)
	}
}

// Response headers keep every Set-Cookie value, and byte bodies (buffered or
// streamed) and text bodies reach the client byte for byte.
func TestRegisterHeadersAndBodiesExact(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  async fetch(request) {
    const path = new URL(request.url).pathname;
    if (path === "/cookies") {
      const h = new Headers({ "content-type": "text/plain" });
      h.append("set-cookie", "a=1; Path=/");
      h.append("set-cookie", "b=2; Expires=Wed, 21 Oct 2037 07:28:00 GMT");
      return new Response("ok", { headers: h });
    }
    if (path === "/bytes") return new Response(new Uint8Array([0xff, 0xfe, 0x00, 0x41]));
    if (path === "/stream") {
      return new Response(new ReadableStream({
        start(c) {
          c.enqueue(new Uint8Array([0xff, 0x80]));
          c.enqueue(new Uint8Array([0x00, 0x41]));
          c.close();
        },
      }));
    }
    if (path === "/clone") {
      const r = new Response(new Uint8Array([0xc3, 0xa9, 0x80]));
      const copy = r.clone();
      await r.arrayBuffer();
      return copy;
    }
    return new Response("héllo \u{1F600}");
  },
};
`
	handler, err := workers.Register(rt, "exact.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}

	resp, body := get("/cookies")
	if got := resp.Header.Values("Set-Cookie"); len(got) != 2 || got[0] != "a=1; Path=/" || got[1] != "b=2; Expires=Wed, 21 Oct 2037 07:28:00 GMT" {
		t.Errorf("Set-Cookie = %q", got)
	}
	if string(body) != "ok" {
		t.Errorf("/cookies body = %q", body)
	}
	for path, want := range map[string][]byte{
		"/bytes":  {0xff, 0xfe, 0x00, 0x41},
		"/stream": {0xff, 0x80, 0x00, 0x41},
		"/clone":  {0xc3, 0xa9, 0x80},
		"/text":   []byte("héllo \U0001F600"),
	} {
		if _, body := get(path); !bytes.Equal(body, want) {
			t.Errorf("%s body = % x; want % x", path, body, want)
		}
	}
}

// TestRegisterConcurrentRequests checks that requests running at once on one
// Runtime each get their own response.
func TestRegisterConcurrentRequests(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  async fetch(request) {
    const url = new URL(request.url);
    const delay = Number(url.searchParams.get("delay"));
    await new Promise((resolve) => setTimeout(resolve, delay));
    return new Response("reply " + url.searchParams.get("n"));
  },
};
`
	handler, err := workers.Register(rt, "concurrent.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	type reply struct {
		n    int
		body string
		err  error
	}
	replies := make(chan reply, 8)
	for n := 0; n < 8; n++ {
		go func(n int) {
			resp, err := http.Get(srv.URL + "/?n=" + strconv.Itoa(n) + "&delay=" + strconv.Itoa(10+(7-n)*15))
			if err != nil {
				replies <- reply{n: n, err: err}
				return
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			replies <- reply{n: n, body: string(body), err: err}
		}(n)
	}
	for i := 0; i < 8; i++ {
		r := <-replies
		if r.err != nil {
			t.Errorf("request %d: %v", r.n, r.err)
		} else if want := "reply " + strconv.Itoa(r.n); r.body != want {
			t.Errorf("request %d got %q, want %q", r.n, r.body, want)
		}
	}
}

// TestRegisterClientGoneStopsWaiting checks that the handler of a request
// whose response never comes returns once the client goes away.
func TestRegisterClientGoneStopsWaiting(t *testing.T) {
	rt := newTestRuntime(t)

	const module = `
export default {
  fetch() {
    // The interval keeps the event loop busy; the response never comes.
    globalThis.__keepAlive = setInterval(() => {}, 20);
    return new Promise(() => {});
  },
};
`
	handler, err := workers.Register(rt, "gone.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	returned := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
		close(returned)
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/", nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("the request got a response")
	}
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler still waits 5 s after the client went away")
	}
	if _, err := rt.Eval("clearInterval(globalThis.__keepAlive)"); err != nil {
		t.Fatal(err)
	}
}

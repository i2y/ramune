package workers_test

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/workers"
)

// lockedBuffer is a bytes.Buffer that the engine goroutine writes and the
// test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

const throwingModule = `
export default {
  async fetch(req) {
    const path = new URL(req.url).pathname;
    if (path === "/throw") {
      function deepInside() { throw new Error("boom-in-handler"); }
      deepInside();
    }
    if (path === "/string") throw "plain-string";
    if (path === "/stream") {
      let n = 0;
      return new Response(new ReadableStream({
        pull(controller) {
          if (n++ === 0) { controller.enqueue(new TextEncoder().encode("first-chunk")); return; }
          throw new Error("boom-in-stream");
        },
      }));
    }
    if (path === "/break") {
      delete globalThis.__wkDispatch;
      return new Response("broken");
    }
    return new Response("ok");
  },
};
`

// A fetch handler that throws answers 500 with "Internal Server Error",
// and the error, with its stack, goes to the runtime's console.error;
// under WithErrorStacks the body is the error's stack. A streamed body
// that fails after its status was sent ends the response before its
// end, so the client cannot take it for complete, and its error never
// reaches the body.
func TestFetchHandlerExceptions(t *testing.T) {
	for _, stacks := range []bool{false, true} {
		name := "default"
		if stacks {
			name = "ErrorStacks"
		}
		t.Run(name, func(t *testing.T) {
			var stderr lockedBuffer
			rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch(), ramune.WithStderr(&stderr))
			if err != nil {
				t.Fatalf("ramune.New: %v", err)
			}
			t.Cleanup(func() { rt.Close() })
			var opts []workers.Option
			if stacks {
				opts = append(opts, workers.WithErrorStacks())
			}
			handler, err := workers.Register(rt, "throws.ts", throwingModule, opts...)
			if err != nil {
				t.Fatalf("Register: %v", err)
			}
			srv := httptest.NewServer(handler)
			t.Cleanup(srv.Close)

			get := func(path string) (*http.Response, string, error) {
				t.Helper()
				resp, err := http.Get(srv.URL + path)
				if err != nil {
					t.Fatalf("GET %s: %v", path, err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				return resp, string(body), err
			}

			resp, body, err := get("/throw")
			if err != nil {
				t.Fatalf("/throw body: %v", err)
			}
			if resp.StatusCode != 500 || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
				t.Errorf("/throw = %d %q, want 500 text/plain", resp.StatusCode, resp.Header.Get("Content-Type"))
			}
			if stacks {
				if !strings.HasPrefix(body, "workers: Error: boom-in-handler\n") || !strings.Contains(body, "deepInside") {
					t.Errorf("/throw body = %q, want the error's stack", body)
				}
			} else if body != "Internal Server Error\n" {
				t.Errorf("/throw body = %q, want %q", body, "Internal Server Error\n")
			}
			if out := stderr.String(); !strings.Contains(out, "workers: fetch handler threw: Error: boom-in-handler") || !strings.Contains(out, "deepInside") {
				t.Errorf("console.error got %q, want the error and its stack", out)
			}

			resp, body, err = get("/string")
			if err != nil {
				t.Fatalf("/string body: %v", err)
			}
			want := "Internal Server Error\n"
			if stacks {
				want = "workers: plain-string\n"
			}
			if resp.StatusCode != 500 || body != want {
				t.Errorf("/string = %d %q, want 500 %q", resp.StatusCode, body, want)
			}
			if out := stderr.String(); !strings.Contains(out, "workers: fetch handler threw: plain-string") {
				t.Errorf("console.error got %q, want the thrown string", out)
			}

			resp, body, err = get("/stream")
			if resp.StatusCode != 200 || body != "first-chunk" || err == nil {
				t.Errorf("/stream = %d %q (read error %v), want 200 %q cut short", resp.StatusCode, body, err, "first-chunk")
			}
			if out := stderr.String(); !strings.Contains(out, "boom-in-stream") {
				t.Errorf("console.error got %q, want the stream's error", out)
			}

			// A failure the script cannot answer itself: the runtime
			// answers 500 from Go and logs the error.
			var logged lockedBuffer
			prev := log.Writer()
			log.SetOutput(&logged)
			t.Cleanup(func() { log.SetOutput(prev) })
			if _, body, _ := get("/break"); body != "broken" {
				t.Fatalf("/break body = %q", body)
			}
			resp, body, err = get("/")
			if err != nil {
				t.Fatalf("/ body: %v", err)
			}
			if resp.StatusCode != 500 {
				t.Errorf("/ after /break = %d, want 500", resp.StatusCode)
			}
			if stacks {
				if !strings.HasPrefix(body, "workers: ") || !strings.Contains(body, "__wkDispatch") {
					t.Errorf("/ after /break body = %q, want the error", body)
				}
			} else if body != "Internal Server Error\n" {
				t.Errorf("/ after /break body = %q, want %q", body, "Internal Server Error\n")
			}
			if got := logged.String(); !strings.Contains(got, "workers: ") || !strings.Contains(got, "__wkDispatch") {
				t.Errorf("log got %q, want the error", got)
			}
		})
	}
}

// A client that goes away during a streamed response cancels the body,
// as Workers do, at the next write, and is no error of the handler's.
func TestClientGoneCancelsBody(t *testing.T) {
	var stderr lockedBuffer
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	t.Cleanup(func() { rt.Close() })
	const module = `
let cancelled = false;
export default {
  async fetch(req) {
    if (new URL(req.url).pathname === "/cancelled") {
      // A request with a timer drives the event loop, which runs the
      // abandoned response's script on to its next write.
      await new Promise((resolve) => setTimeout(resolve, 20));
      return new Response(String(cancelled));
    }
    let timer;
    return new Response(new ReadableStream({
      start(controller) {
        timer = setInterval(() => controller.enqueue(new TextEncoder().encode("tick\n")), 5);
      },
      cancel() { clearInterval(timer); cancelled = true; },
    }));
  },
};
`
	handler, err := workers.Register(rt, "gone.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	buf := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "tick\n" {
		t.Fatalf("first chunk = %q, %v", buf, err)
	}
	resp.Body.Close() // before its end: the client closes the connection

	deadline := time.Now().Add(10 * time.Second)
	for {
		r, err := http.Get(srv.URL + "/cancelled")
		if err != nil {
			t.Fatalf("GET /cancelled: %v", err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if string(body) == "true" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the body was not cancelled after its client went away")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if out := stderr.String(); out != "" {
		t.Errorf("console.error got %q, want nothing", out)
	}
}

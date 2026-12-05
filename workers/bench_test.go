package workers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/workers"
)

// BenchmarkRegisterHelloFetch measures the hot Workers request path:
// module dispatch, Request construction, Response construction, and body
// extraction for a small in-memory response.
func BenchmarkRegisterHelloFetch(b *testing.B) {
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		b.Fatalf("ramune.New: %v", err)
	}
	b.Cleanup(func() { rt.Close() })
	const module = `
export default {
  route: "/api/hello",
  fetch(request) {
    return new Response("hello", { headers: { "content-type": "text/plain" } });
  },
};
`
	handler, err := workers.Register(rt, "hello.ts", module)
	if err != nil {
		b.Fatalf("Register: %v", err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	client := srv.Client()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp, err := client.Get(srv.URL + "/api/hello")
		if err != nil {
			b.Fatalf("GET: %v", err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil {
			b.Fatalf("read body: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("status=%d", resp.StatusCode)
		}
	}
}

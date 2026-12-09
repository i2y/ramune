package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// ramune run --workers serves through the same interceptor and handler the
// command installs: an async handler awaiting a timer and a fetch answers
// with its response, binary bodies reach the client unchanged, and a
// rejecting handler answers 500 with the error's text, as the
// single-runtime server does.
func TestPoolServeAsyncBinaryAndRejection(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "upstream-ok")
	}))
	defer upstream.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	script := fmt.Sprintf(`
Ramune.serve({
	port: %d,
	hostname: "127.0.0.1",
	async fetch(req) {
		var path = new URL(req.url).pathname;
		if (path === "/async") {
			await new Promise(function(resolve) { setTimeout(resolve, 15); });
			var upstream = await fetch(%q);
			return new Response("async:" + (await upstream.text()));
		}
		if (path === "/bytes") return new Response(new Uint8Array([0xff, 0, 0x41]));
		if (path === "/reject") throw new Error("rejected-test");
		return new Response("plain");
	}
});
`, port, upstream.URL)

	pool, err := ramune.NewPool(2, ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer pool.Close()

	setup := poolServeInterceptorJS + "\n" + script + "\n" + poolServeHandlerJS
	if err := pool.Broadcast(setup); err != nil {
		t.Fatalf("broadcast: %v", err)
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- pool.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), "")
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitForHTTPServer(t, base+"/plain")

	if body := mustGet(t, base+"/async"); body != "async:upstream-ok" {
		t.Errorf("/async body = %q, want %q", body, "async:upstream-ok")
	}

	resp, err := http.Get(base + "/bytes")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if len(raw) != 3 || raw[0] != 0xff || raw[1] != 0 || raw[2] != 0x41 {
		t.Errorf("/bytes body = %x, want ff0041", raw)
	}

	resp, err = http.Get(base + "/reject")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 500 || string(raw) != "Error: rejected-test" {
		t.Errorf("/reject = status %d body %q, want 500 %q", resp.StatusCode, raw, "Error: rejected-test")
	}

	pool.StopHTTP()
	select {
	case <-serveErr:
	case <-time.After(5 * time.Second):
		t.Error("server did not stop")
	}
}

func waitForHTTPServer(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server at %s did not start", url)
}

func mustGet(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

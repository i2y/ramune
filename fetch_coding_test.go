package ramune_test

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/i2y/ramune"
)

func newFetchRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.WithFetch())
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

// evalFetchJSON runs script, an async function's call that resolves with a
// JSON string, and decodes the result into out.
func evalFetchJSON(t *testing.T, r *ramune.Runtime, script string, out any) {
	t.Helper()
	v, err := r.EvalAsync(script)
	if err != nil {
		t.Fatal(err)
	}
	s, err := v.GoString()
	v.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(s), out); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
}

// TestFetchRequestHeadersForCodingsAndCache checks the headers
// HTTP-network-or-cache fetch adds: Accept-Encoding (identity for a Range
// request, the codings fetch decodes otherwise) and the cache mode's
// Cache-Control and Pragma, none of them over the script's own.
func TestFetchRequestHeadersForCodingsAndCache(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ := json.Marshal([][]string{r.Header.Values("Accept-Encoding"), r.Header.Values("Cache-Control"), r.Header.Values("Pragma")})
		w.Header().Set("X-Seen", string(seen))
	}))
	defer srv.Close()
	r := newFetchRuntime(t)

	cases := []struct{ init, want string }{
		{`{}`, `[["gzip, deflate"],null,null]`},
		{`{method: 'HEAD'}`, `[["gzip, deflate"],null,null]`},
		{`{headers: {'Accept-Encoding': 'br'}}`, `[["br"],null,null]`},
		{`{headers: {Range: 'bytes=0-1'}}`, `[["identity"],null,null]`},
		{`{headers: {Range: 'bytes=0-1', 'Accept-Encoding': 'br'}}`, `[["br, identity"],null,null]`},
		{`{cache: 'no-cache'}`, `[["gzip, deflate"],["max-age=0"],null]`},
		{`{cache: 'no-cache', headers: {'Cache-Control': 'max-age=5'}}`, `[["gzip, deflate"],["max-age=5"],null]`},
		{`{cache: 'no-store'}`, `[["gzip, deflate"],["no-cache"],["no-cache"]]`},
		{`{cache: 'reload', headers: {Pragma: 'x'}}`, `[["gzip, deflate"],["no-cache"],["x"]]`},
		{`{headers: {'If-None-Match': '"v1"'}}`, `[["gzip, deflate"],["no-cache"],["no-cache"]]`},
		{`{cache: 'force-cache', headers: {'If-None-Match': '"v1"'}}`, `[["gzip, deflate"],null,null]`},
	}
	var inits []string
	for _, c := range cases {
		inits = append(inits, c.init)
	}
	var got []string
	evalFetchJSON(t, r, fmt.Sprintf(`(async function() {
		var inits = [%s];
		var seen = [];
		for (var i = 0; i < inits.length; i++) {
			var response = await fetch('%s', inits[i]);
			seen.push(response.headers.get('x-seen'));
		}
		return JSON.stringify(seen);
	})()`, strings.Join(inits, ", "), srv.URL), &got)
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("fetch(url, %s): server got %s, want %s", c.init, got[i], c.want)
		}
	}

	// Ramune keeps no HTTP cache, so every request is a no-store one after
	// the header steps: an only-if-cached request goes to the network,
	// without the headers of no-store.
	var only []string
	evalFetchJSON(t, r, fmt.Sprintf(`fetch('%s', {cache: 'only-if-cached', mode: 'same-origin'}).then(
		function(response) { return JSON.stringify([String(response.status), response.headers.get('x-seen')]); },
		function(e) { return JSON.stringify([e.name, e.message]); })`, srv.URL), &only)
	if want := []string{"200", `[["gzip, deflate"],null,null]`}; fmt.Sprint(only) != fmt.Sprint(want) {
		t.Errorf("only-if-cached: %q, want %q", only, want)
	}
}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func zlibBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func rawDeflateBytes(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func brotliBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := brotli.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// latin1 is b as the string String.fromCharCode gives for its bytes.
func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// TestFetchDecodesContentCodings checks that fetch removes every coding it
// supports from a body, whoever asked for it, in the order the server
// applied them, and leaves the headers as they arrived; that a coding it
// does not support leaves the body alone; that a body that ends early
// decodes as far as it goes and one that does not decode errors with a
// TypeError whose cause is zlib's error; and that a response with more than
// five codings is a network error, all as undici does.
func TestFetchDecodesContentCodings(t *testing.T) {
	plain := []byte(strings.Repeat("hello, content codings. ", 40))
	gz := gzipBytes(plain)
	gzOfZlib := gzipBytes(zlibBytes(plain))
	routes := map[string]struct {
		codings []string // one Content-Encoding field line each
		body    []byte
	}{
		"/gzip":            {[]string{"gzip"}, gz},
		"/x-gzip":          {[]string{"x-gzip"}, gz},
		"/upper":           {[]string{"GZIP"}, gz},
		"/deflate-zlib":    {[]string{"deflate"}, zlibBytes(plain)},
		"/deflate-raw":     {[]string{"deflate"}, rawDeflateBytes(plain)},
		"/br":              {[]string{"br"}, brotliBytes(plain)},
		"/deflate,gzip":    {[]string{"deflate, gzip"}, gzOfZlib},
		"/two-lines":       {[]string{"deflate", "gzip"}, gzOfZlib},
		"/members":         {[]string{"gzip"}, append(append(gzipBytes(plain[:100]), gzipBytes(plain[100:])...), 0, 0)},
		"/compress":        {[]string{"compress"}, gz},
		"/zstd":            {[]string{"zstd"}, gz},
		"/identity":        {[]string{"identity"}, plain},
		"/empty-coding":    {[]string{"gzip,"}, gz},
		"/unknown-outside": {[]string{"gzip, compress"}, gz},
		"/truncated":       {[]string{"gzip"}, gz[:len(gz)-6]},
		"/garbage":         {[]string{"gzip"}, []byte("not gzip at all")},
		"/six":             {[]string{"gzip, gzip, gzip, gzip, gzip, gzip"}, gz},
		"/no-content":      {[]string{"gzip"}, nil},
		"/head":            {[]string{"gzip"}, gz},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := routes[r.URL.Path]
		for _, c := range route.codings {
			w.Header().Add("Content-Encoding", c)
		}
		if r.URL.Path == "/no-content" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write(route.body)
	}))
	defer srv.Close()
	r := newFetchRuntime(t)

	var paths []string
	for path := range routes {
		paths = append(paths, fmt.Sprintf("%q", path))
	}
	var got map[string][]any
	evalFetchJSON(t, r, fmt.Sprintf(`(async function() {
		var paths = [%s];
		var out = {};
		for (var i = 0; i < paths.length; i++) {
			var path = paths[i];
			try {
				var response = await fetch('%s' + path, path === '/head' ? {method: 'HEAD'} : undefined);
				var info = [response.status, response.headers.get('content-encoding')];
				try {
					var bytes = new Uint8Array(await response.arrayBuffer());
					var text = '';
					for (var j = 0; j < bytes.length; j++) text += String.fromCharCode(bytes[j]);
					info.push(text);
				} catch (e) {
					info.push([e.name, e.message, e.cause.code, e.cause.errno, e.cause.message]);
				}
				out[path] = info;
			} catch (e) {
				out[path] = [e.name, e.message, e.cause.message];
			}
		}
		return JSON.stringify(out);
	})()`, strings.Join(paths, ", "), srv.URL), &got)

	decoded := latin1(plain)
	want := map[string]string{
		"/gzip":            fmt.Sprint([]any{200, "gzip", decoded}),
		"/x-gzip":          fmt.Sprint([]any{200, "x-gzip", decoded}),
		"/upper":           fmt.Sprint([]any{200, "GZIP", decoded}),
		"/deflate-zlib":    fmt.Sprint([]any{200, "deflate", decoded}),
		"/deflate-raw":     fmt.Sprint([]any{200, "deflate", decoded}),
		"/br":              fmt.Sprint([]any{200, "br", decoded}),
		"/deflate,gzip":    fmt.Sprint([]any{200, "deflate, gzip", decoded}),
		"/two-lines":       fmt.Sprint([]any{200, "deflate, gzip", decoded}),
		"/members":         fmt.Sprint([]any{200, "gzip", decoded}),
		"/compress":        fmt.Sprint([]any{200, "compress", latin1(gz)}),
		"/zstd":            fmt.Sprint([]any{200, "zstd", latin1(gz)}),
		"/identity":        fmt.Sprint([]any{200, "identity", decoded}),
		"/empty-coding":    fmt.Sprint([]any{200, "gzip,", latin1(gz)}),
		"/unknown-outside": fmt.Sprint([]any{200, "gzip, compress", latin1(gz)}),
		"/truncated":       fmt.Sprint([]any{200, "gzip", decoded}),
		"/garbage":         fmt.Sprint([]any{200, "gzip", []any{"TypeError", "terminated", "Z_DATA_ERROR", -3, "incorrect header check"}}),
		"/six":             fmt.Sprint([]any{"TypeError", "fetch failed", "too many content-encodings in response: 6, maximum allowed is 5"}),
		"/no-content":      fmt.Sprint([]any{204, "gzip", ""}),
		"/head":            fmt.Sprint([]any{200, "gzip", ""}),
	}
	for path, w := range want {
		g := got[path]
		// JSON numbers decode as float64; print them as the ints they are.
		for i, v := range g {
			if f, ok := v.(float64); ok {
				g[i] = int(f)
			}
			if inner, ok := v.([]any); ok {
				for k, x := range inner {
					if f, ok := x.(float64); ok {
						inner[k] = int(f)
					}
				}
			}
		}
		if s := fmt.Sprint(g); s != w {
			t.Errorf("%s:\n got  %.200s\n want %.200s", path, s, w)
		}
	}
}

// TestFetchAbortErrorsBody checks fetch()'s abort steps after the response
// arrived: aborting errors the body with the signal's reason and closes the
// connection, and once the body is done, aborting changes nothing.
func TestFetchAbortErrorsBody(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/done" {
			w.Write([]byte("whole"))
			return
		}
		w.Write([]byte("first"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			closed <- struct{}{}
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	r := newFetchRuntime(t)

	var got []string
	evalFetchJSON(t, r, fmt.Sprintf(`(async function() {
		var controller = new AbortController();
		var response = await fetch('%s/slow', {signal: controller.signal});
		var reader = response.body.getReader();
		var first = await reader.read();
		controller.abort();
		var out = [new TextDecoder().decode(first.value)];
		try {
			await reader.read();
			out.push('read after abort fulfilled');
		} catch (e) {
			out.push(e.name, e.message);
		}
		var done = new AbortController();
		response = await fetch('%s/done', {signal: done.signal});
		var text = await response.text();
		done.abort();
		out.push(text);
		return JSON.stringify(out);
	})()`, srv.URL, srv.URL), &got)
	if want := []string{"first", "AbortError", "This operation was aborted", "whole"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Error("the server's request was not cancelled after the abort")
	}
}

// TestFetchCancelAbortsRequest checks that cancelling a response body
// aborts its fetch, as the body's cancelAlgorithm does: the connection
// closes, though the server has not finished the body.
func TestFetchCancelAbortsRequest(t *testing.T) {
	closed := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("first"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			closed <- struct{}{}
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	r := newFetchRuntime(t)

	var got []string
	evalFetchJSON(t, r, fmt.Sprintf(`(async function() {
		var response = await fetch('%s');
		var reader = response.body.getReader();
		var first = await reader.read();
		await reader.cancel();
		return JSON.stringify([new TextDecoder().decode(first.value)]);
	})()`, srv.URL), &got)
	if want := []string{"first"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Error("the server's request was not cancelled after the body was")
	}
}

// TestFetchBlocksBadPorts checks port blocking: fetch rejects a URL with a
// bad port, and a redirect to one, without connecting, and a WebSocket
// connection, which fetch makes, fails the same way.
func TestFetchBlocksBadPorts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:10080")
	if err != nil {
		t.Skipf("port 10080 is not free: %v", err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 1)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case accepted <- struct{}{}:
			default:
			}
			c.Close()
		}
	}()
	srv := httptest.NewServer(http.RedirectHandler("http://127.0.0.1:10080/", http.StatusFound))
	defer srv.Close()
	r := newFetchRuntime(t)

	var got []string
	evalFetchJSON(t, r, fmt.Sprintf(`(async function() {
		function outcome(promise) {
			return promise.then(function() { return 'fulfilled'; }, function(e) { return e.name + ': ' + e.message + ': ' + e.cause.message; });
		}
		var out = [];
		out.push(await outcome(fetch('http://127.0.0.1:10080/')));
		out.push(await outcome(fetch('%s')));
		var manual = await fetch('%s', {redirect: 'manual'});
		out.push(manual.status + ' ' + manual.headers.get('location'));
		out.push(await new Promise(function(resolve) {
			var events = [];
			var ws = new WebSocket('ws://127.0.0.1:10080/');
			ws.onerror = function() { events.push('error'); };
			ws.onclose = function(e) { events.push('close ' + e.code); resolve(events.join(', ')); };
		}));
		return JSON.stringify(out);
	})()`, srv.URL, srv.URL), &got)
	want := []string{"TypeError: fetch failed: bad port", "TypeError: fetch failed: bad port", "302 http://127.0.0.1:10080/", "error, close 1006"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
	select {
	case <-accepted:
		t.Error("a connection reached the bad port")
	default:
	}
}

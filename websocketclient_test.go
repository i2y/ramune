package ramune

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune/internal/zlib"
)

type wsTestServer struct {
	URL    string
	server *httptest.Server
}

func startWSTestServer(t *testing.T, handler func(net.Conn, *bufio.ReadWriter, *http.Request)) *wsTestServer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Sec-WebSocket-Key")
		if key == "" {
			http.Error(w, "bad request", 400)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", 500)
			return
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n", computeAcceptKey(key))
		if proto := r.Header.Get("Sec-WebSocket-Protocol"); proto != "" {
			first := strings.TrimSpace(strings.Split(proto, ",")[0])
			fmt.Fprintf(rw, "Sec-WebSocket-Protocol: %s\r\n", first)
		}
		if strings.Contains(r.URL.Path, "compress") && strings.Contains(r.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate") {
			rw.WriteString("Sec-WebSocket-Extensions: permessage-deflate\r\n")
		}
		rw.WriteString("\r\n")
		if err := rw.Flush(); err != nil {
			conn.Close()
			return
		}
		go handler(conn, rw, r)
	}))
	ts := &wsTestServer{URL: "ws" + strings.TrimPrefix(srv.URL, "http"), server: srv}
	t.Cleanup(srv.Close)
	return ts
}

type wsTestFrame struct {
	fin     bool
	rsv1    bool
	opcode  byte
	payload []byte
}

func readWSTestFrame(r *bufio.Reader) (wsTestFrame, error) {
	var f wsTestFrame
	h := make([]byte, 2)
	if _, err := io.ReadFull(r, h); err != nil {
		return f, err
	}
	f.fin = h[0]&0x80 != 0
	f.rsv1 = h[0]&0x40 != 0
	f.opcode = h[0] & 15
	masked := h[1]&0x80 != 0
	n := uint64(h[1] & 127)
	if n == 126 {
		x := make([]byte, 2)
		if _, err := io.ReadFull(r, x); err != nil {
			return f, err
		}
		n = uint64(binary.BigEndian.Uint16(x))
	} else if n == 127 {
		x := make([]byte, 8)
		if _, err := io.ReadFull(r, x); err != nil {
			return f, err
		}
		n = binary.BigEndian.Uint64(x)
	}
	var mask [4]byte
	if masked {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return f, err
		}
	}
	if n > 1<<24 {
		return f, fmt.Errorf("too large")
	}
	f.payload = make([]byte, int(n))
	if _, err := io.ReadFull(r, f.payload); err != nil {
		return f, err
	}
	if masked {
		for i := range f.payload {
			f.payload[i] ^= mask[i&3]
		}
	}
	return f, nil
}

func writeWSTestFrame(w *bufio.Writer, opcode byte, payload []byte, rsv1 bool) error {
	first := byte(0x80) | opcode
	if rsv1 {
		first |= 0x40
	}
	if err := w.WriteByte(first); err != nil {
		return err
	}
	n := len(payload)
	switch {
	case n <= 125:
		w.WriteByte(byte(n))
	case n <= 65535:
		w.WriteByte(126)
		var x [2]byte
		binary.BigEndian.PutUint16(x[:], uint16(n))
		w.Write(x[:])
	default:
		w.WriteByte(127)
		var x [8]byte
		binary.BigEndian.PutUint64(x[:], uint64(n))
		w.Write(x[:])
	}
	if len(payload) != 0 {
		w.Write(payload)
	}
	return w.Flush()
}

func echoWSTestFrames(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
	defer conn.Close()
	for {
		f, err := readWSTestFrame(rw.Reader)
		if err != nil {
			return
		}
		switch f.opcode {
		case 1, 2:
			if err := writeWSTestFrame(rw.Writer, f.opcode, f.payload, false); err != nil {
				return
			}
		case 8:
			writeWSTestFrame(rw.Writer, 8, f.payload, false)
			return
		case 9:
			writeWSTestFrame(rw.Writer, 10, f.payload, false)
		}
	}
}

func evalWSJSON(t *testing.T, r *Runtime, script string) string {
	t.Helper()
	v, err := r.EvalAsync(script)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWebSocketClientEcho(t *testing.T) {
	ts := startWSTestServer(t, echoWSTestFrames)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`(function(){
		return new Promise(function(resolve) {
			var out = [];
			var ws = new WebSocket(%q, ['echo']);
			ws.onopen = function() { out.push('open:' + ws.protocol); ws.send('hello'); };
			ws.onmessage = function(e) { out.push('message:' + e.data + ':' + e.origin); ws.close(1000, 'bye'); };
			ws.onerror = function() { out.push('error'); };
			ws.onclose = function(e) { out.push('close:' + e.wasClean + ':' + e.code + ':' + e.reason); resolve(JSON.stringify(out)); };
		});
	})()`, ts.URL))
	wantPrefix := `["open:echo","message:hello:`
	if !strings.HasPrefix(got, wantPrefix) || !strings.HasSuffix(got, `","close:true:1000:bye"]`) {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientRefused(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, `(function(){
		return new Promise(function(resolve) {
			var out = [];
			var ws = new WebSocket('ws://127.0.0.1:1/');
			ws.onerror = function(e) { out.push('error:' + ws.readyState + ':' + e.type); };
			ws.onclose = function(e) { out.push('close:' + e.wasClean + ':' + e.code + ':' + e.reason + ':' + ws.readyState); resolve(JSON.stringify(out)); };
		});
	})()`)
	if got != `["error:3:error","close:false:1006::3"]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientKeepsEventLoopAlive(t *testing.T) {
	ts := startWSTestServer(t, echoWSTestFrames)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(fmt.Sprintf(`var wsKeepAliveTest = new WebSocket(%q);`, ts.URL)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- r.RunEventLoopFor(300 * time.Millisecond) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("event loop returned while the socket was open")
		}
	case <-time.After(120 * time.Millisecond):
		// The connection still keeps the loop alive.
	}
	if err := r.Exec(`wsKeepAliveTest.close()`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("event loop did not finish after close")
	}
}

func deflateWSTestMessage(payload []byte) []byte {
	var stream zlib.Stream
	if ret := stream.DeflateInit2(zlib.DefaultCompression, zlib.Deflated, -15, 8, zlib.DefaultStrategy); ret != zlib.OK {
		panic("deflate init")
	}
	outbuf := make([]byte, len(payload)+128)
	stream.In = payload
	stream.Out = outbuf
	if ret := stream.Deflate(zlib.SyncFlush); ret != zlib.OK && ret != zlib.BufError {
		panic("deflate")
	}
	written := len(outbuf) - len(stream.Out)
	stream.DeflateEnd()
	b := outbuf[:written]
	if len(b) >= 4 && bytes.Equal(b[len(b)-4:], []byte{0, 0, 0xff, 0xff}) {
		b = b[:len(b)-4]
	}
	return append([]byte(nil), b...)
}

func compressionEchoWSTestFrames(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
	defer conn.Close()
	for {
		f, err := readWSTestFrame(rw.Reader)
		if err != nil {
			return
		}
		switch f.opcode {
		case 1, 2:
			if f.rsv1 {
				return
			}
			writeWSTestFrame(rw.Writer, f.opcode, deflateWSTestMessage(f.payload), true)
		case 8:
			writeWSTestFrame(rw.Writer, 8, f.payload, false)
			return
		}
	}
}

func TestWebSocketClientCompression(t *testing.T) {
	ts := startWSTestServer(t, compressionEchoWSTestFrames)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q);
		var data = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa';
		ws.onopen = function() { ws.send(data); };
		ws.onmessage = function(e) { ws.close(); resolve(JSON.stringify([e.data === data, ws.extensions])); };
		ws.onerror = function() { resolve('error'); };
	})`, ts.URL+"/compress"))
	if !strings.HasPrefix(got, `[true,"permessage-deflate`) {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientFragmentation(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		writeWSTestFrameHeader := func(op byte, fin bool, payload []byte) {
			first := op
			if fin {
				first |= 0x80
			}
			rw.Writer.WriteByte(first)
			rw.Writer.WriteByte(byte(len(payload)))
			rw.Writer.Write(payload)
			rw.Writer.Flush()
		}
		writeWSTestFrameHeader(1, false, []byte("he"))
		writeWSTestFrameHeader(0, true, []byte("llo"))
		readWSTestFrame(rw.Reader)
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q);
		ws.onmessage = function(e) { ws.close(); resolve(e.data); };
		ws.onclose = function(e) { resolve('close:' + e.code); };
	})`, ts.URL))
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestWebSocketClientPingPong(t *testing.T) {
	pong := make(chan []byte, 1)
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		writeWSTestFrame(rw.Writer, 9, []byte("ping"), false)
		f, err := readWSTestFrame(rw.Reader)
		if err == nil && f.opcode == 10 {
			pong <- f.payload
		}
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(fmt.Sprintf(`var wsPingTest = new WebSocket(%q);`, ts.URL)); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-pong:
		if string(payload) != "ping" {
			t.Fatalf("pong payload %q", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no pong")
	}
}

func TestWebSocketClientInvalidUTF8(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		writeWSTestFrame(rw.Writer, 1, []byte{0xff}, false)
		time.Sleep(100 * time.Millisecond)
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), out = [];
		ws.onerror = function(e) { out.push(e.error && e.error.message); };
		ws.onclose = function(e) { out.push(e.code); resolve(JSON.stringify(out)); };
	})`, ts.URL))
	if got != `["",1006]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientMaskedServerFrame(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		rw.Writer.WriteByte(0x81)
		rw.Writer.WriteByte(0x80)
		rw.Writer.Write([]byte{1, 2, 3, 4})
		rw.Writer.Flush()
		time.Sleep(100 * time.Millisecond)
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), out = [];
		ws.onerror = function(e) { out.push(e.error && e.error.message); };
		ws.onclose = function(e) { out.push(e.code); resolve(JSON.stringify(out)); };
	})`, ts.URL))
	if got != `["",1006]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientClosingTimeout(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		// Read the client's close frame but never answer it.
		readWSTestFrame(rw.Reader)
		time.Sleep(7 * time.Second)
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	start := time.Now()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q);
		ws.onopen = function() { ws.close(1000); };
		ws.onclose = function(e) { resolve(JSON.stringify([e.wasClean, e.code])); };
	})`, ts.URL))
	if got != `[false,1006]` {
		t.Fatalf("got %s", got)
	}
	if time.Since(start) < 4500*time.Millisecond || time.Since(start) > 7*time.Second {
		t.Fatalf("close timeout timing: %v", time.Since(start))
	}
}

func TestWebSocketClientPermissionDenied(t *testing.T) {
	perms := SandboxPermissions()
	r, err := New(NodeCompat(), WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, `new Promise(function(resolve) {
		var ws = new WebSocket('ws://127.0.0.1:1/'), out = [];
		ws.onerror = function() { out.push('error'); };
		ws.onclose = function(e) { out.push(e.code); resolve(JSON.stringify(out)); };
	})`)
	if got != `["error",1006]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientLargeMessage(t *testing.T) {
	ts := startWSTestServer(t, echoWSTestFrames)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), data = new ArrayBuffer(1024 * 1024), u = new Uint8Array(data);
		for (var i = 0; i < u.length; i++) u[i] = i & 255;
		ws.binaryType = 'arraybuffer';
		ws.onopen = function() { ws.send(data); };
		ws.onmessage = function(e) {
			var v = new Uint8Array(e.data), same = v.length === u.length;
			for (var i = 0; same && i < v.length; i++) same = v[i] === (i & 255);
			ws.close(); resolve(String(same));
		};
		ws.onerror = function() { resolve('error'); };
	})`, ts.URL))
	if got != "true" {
		t.Fatalf("got %q", got)
	}
}

func TestWebSocketClientRuntimeClose(t *testing.T) {
	ts := startWSTestServer(t, echoWSTestFrames)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	if err := r.Exec(fmt.Sprintf(`var wsRuntimeCloseTest = new WebSocket(%q);`, ts.URL)); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err := r.RunEventLoopFor(10 * time.Millisecond); err != ErrAlreadyClosed {
		t.Fatalf("RunEventLoopFor after Close: %v", err)
	}
}

func maskWSTestKey(request string) string {
	lines := strings.Split(request, "\r\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "sec-websocket-key: ") {
			lines[i] = "sec-websocket-key: <key>"
		}
	}
	return strings.Join(lines, "\r\n")
}

func startWSHandshakeCapture(t *testing.T) (int, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	out := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var data []byte
		buf := make([]byte, 4096)
		for !bytes.Contains(data, []byte("\r\n\r\n")) {
			n, err := conn.Read(buf)
			if n > 0 {
				data = append(data, buf[:n]...)
			}
			if err != nil {
				return
			}
		}
		out <- string(data)
	}()
	return ln.Addr().(*net.TCPAddr).Port, out
}

func captureWSHandshake(t *testing.T, script string) string {
	t.Helper()
	port, captured := startWSHandshakeCapture(t)
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(fmt.Sprintf(script, port)); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-captured:
		return maskWSTestKey(got)
	case <-time.After(3 * time.Second):
		t.Fatal("no handshake")
		return ""
	}
}

func TestWebSocketClientHandshakeRequestBytes(t *testing.T) {
	got := captureWSHandshake(t, `new WebSocket('ws://127.0.0.1:%d/p?q=1', ['a', 'b'])`)
	want := "GET /p?q=1 HTTP/1.1\r\n" +
		"host: 127.0.0.1:%d\r\n" +
		"connection: upgrade\r\n" +
		"upgrade: websocket\r\n" +
		"sec-websocket-key: <key>\r\n" +
		"sec-websocket-version: 13\r\n" +
		"sec-websocket-protocol: a, b\r\n" +
		"sec-websocket-extensions: permessage-deflate; client_max_window_bits\r\n" +
		"accept: */*\r\n" +
		"accept-language: *\r\n" +
		"sec-fetch-mode: websocket\r\n" +
		"user-agent: Ramune\r\n" +
		"pragma: no-cache\r\n" +
		"cache-control: no-cache\r\n" +
		"accept-encoding: gzip, deflate\r\n\r\n"
	line := strings.Split(got, "\r\n")[1]
	host := strings.TrimPrefix(line, "host: ")
	want = strings.ReplaceAll(want, "%d", strings.TrimPrefix(host, "127.0.0.1:"))
	if got != want {
		t.Fatalf("handshake mismatch\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestWebSocketClientHandshakeUserHeadersAndAuthorization(t *testing.T) {
	got := captureWSHandshake(t, `new WebSocket('ws://u:p%%40@127.0.0.1:%d/p?q=1', { protocols: ['a'], headers: { 'X-Test': '1', 'User-Agent': 'mine', Accept: 'x/y' } })`)
	host := strings.TrimPrefix(strings.Split(got, "\r\n")[1], "host: ")
	want := fmt.Sprintf("GET /p?q=1 HTTP/1.1\r\n"+
		"host: %s\r\n"+
		"connection: upgrade\r\n"+
		"upgrade: websocket\r\n"+
		"X-Test: 1\r\n"+
		"User-Agent: mine\r\n"+
		"Accept: x/y\r\n"+
		"sec-websocket-key: <key>\r\n"+
		"sec-websocket-version: 13\r\n"+
		"sec-websocket-protocol: a\r\n"+
		"sec-websocket-extensions: permessage-deflate; client_max_window_bits\r\n"+
		"authorization: Basic dTpwQA==\r\n"+
		"accept-language: *\r\n"+
		"sec-fetch-mode: websocket\r\n"+
		"pragma: no-cache\r\n"+
		"cache-control: no-cache\r\n"+
		"accept-encoding: gzip, deflate\r\n\r\n", host)
	if got != want {
		t.Fatalf("handshake mismatch\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestWebSocketClientHandshakeIgnoresOwnedHeaders(t *testing.T) {
	got := captureWSHandshake(t, `new WebSocket('ws://127.0.0.1:%d/', { headers: [
		['Connection', 'close'], ['Upgrade', 'bogus'], ['Sec-WebSocket-Key', 'bogus'],
		['Sec-WebSocket-Version', '12'], ['Sec-WebSocket-Protocol', 'bogus'], ['Sec-WebSocket-Extensions', 'bogus'],
		['Host', 'example.test'], ['X-Test', '1']
	] })`)
	if strings.Contains(got, "bogus") || strings.Contains(got, "close") {
		t.Fatalf("owned handshake headers were sent:\n%s", got)
	}
	if !strings.Contains(got, "host: example.test\r\n") || strings.Contains(got, "Host:") {
		t.Fatalf("user host did not replace the host value:\n%s", got)
	}
	if strings.Count(got, "sec-websocket-key:") != 1 || strings.Count(got, "sec-websocket-version:") != 1 || strings.Count(got, "sec-websocket-extensions:") != 1 {
		t.Fatalf("duplicate handshake fields:\n%s", got)
	}
}

func TestWebSocketClientResponseCheckOrder(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	valid := func() http.Header {
		return http.Header{
			"Upgrade":                {"websocket"},
			"Connection":             {"keep-alive, Upgrade"},
			"Sec-Websocket-Accept":   {computeAcceptKey(key)},
			"Sec-Websocket-Protocol": {"a"},
		}
	}
	cases := []struct {
		name   string
		mutate func(http.Header)
		status int
		want   string
	}{
		{"status first", func(h http.Header) { delete(h, "Sec-Websocket-Protocol") }, 200, "Received network error or non-101 status code."},
		{"protocol second", func(h http.Header) { delete(h, "Sec-Websocket-Protocol"); h["Upgrade"] = []string{"bad"} }, 101, "Server did not respond with sent protocols."},
		{"upgrade third", func(h http.Header) { h["Upgrade"] = []string{"bad"}; h["Connection"] = []string{"bad"} }, 101, "Server did not set Upgrade header to \"websocket\"."},
		{"connection fourth", func(h http.Header) { h["Connection"] = []string{"bad"}; h["Sec-Websocket-Accept"] = []string{"bad"} }, 101, "Server did not set Connection header to \"upgrade\"."},
		{"accept fifth", func(h http.Header) {
			h["Sec-Websocket-Accept"] = []string{"bad"}
			h["Sec-Websocket-Extensions"] = []string{"unknown"}
		}, 101, "Incorrect hash received in Sec-WebSocket-Accept header."},
		{"extensions sixth", func(h http.Header) {
			h["Sec-Websocket-Extensions"] = []string{"unknown"}
			h["Sec-Websocket-Protocol"] = []string{"not-offered"}
		}, 101, "Sec-WebSocket-Extensions header does not match."},
		{"protocol last", func(h http.Header) { h["Sec-Websocket-Protocol"] = []string{"not-offered"} }, 101, "Protocol was not set in the opening handshake."},
	}
	for _, tc := range cases {
		h := valid()
		tc.mutate(h)
		got, _ := validateWSHandshakeResponse(&http.Response{StatusCode: tc.status, Header: h}, key, []string{"a"})
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if !headerContains(valid(), "Connection", "upgrade") {
		t.Fatal("Connection did not use RFC token matching")
	}
}

func TestWebSocketClientFailureCloseFrameAndEmptyError(t *testing.T) {
	closePayload := make(chan []byte, 1)
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		writeWSTestFrame(rw.Writer, 1, []byte{0xff}, false)
		f, err := readWSTestFrame(rw.Reader)
		if err == nil && f.opcode == 8 {
			closePayload <- f.payload
		}
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), out = [];
		ws.onerror = function(e) { out.push([e.message, e.error instanceof TypeError, e.error && e.error.message]); };
		ws.onclose = function(e) { out.push([e.wasClean, e.code, e.reason]); resolve(JSON.stringify(out)); };
	})`, ts.URL))
	if got != `[["",true,""],[false,1006,""]]` {
		t.Fatalf("events: %s", got)
	}
	select {
	case payload := <-closePayload:
		want := append([]byte{0x03, 0xef}, []byte("Received invalid UTF-8 in text frame.")...)
		if !bytes.Equal(payload, want) {
			t.Fatalf("close payload %q want %q", payload, want)
		}
	case <-time.After(time.Second):
		t.Fatal("server received no close frame")
	}
}

func TestWebSocketClientAbruptCloseWhileOpen(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		time.Sleep(30 * time.Millisecond)
		conn.Close()
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), out = [];
		ws.onopen = function() { out.push('open'); };
		ws.onerror = function(e) { out.push('error:' + e.message + ':' + (e.error instanceof TypeError)); };
		ws.onclose = function(e) { out.push('close:' + e.wasClean + ':' + e.code); resolve(JSON.stringify(out)); };
	})`, ts.URL))
	if got != `["open","error::true","close:false:1006"]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientAbruptCloseWhileClosing(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		readWSTestFrame(rw.Reader)
		conn.Close()
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q), out = [];
		ws.onopen = function() { ws.close(1000); };
		ws.onerror = function(e) { out.push('error:' + e.message + ':' + (e.error instanceof TypeError)); };
		ws.onclose = function(e) { out.push('close:' + e.wasClean + ':' + e.code); resolve(JSON.stringify(out)); };
	})`, ts.URL))
	if got != `["error::true","close:false:1006"]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientWaitsForServerTCPClose(t *testing.T) {
	stayedOpen := make(chan bool, 1)
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		f, err := readWSTestFrame(rw.Reader)
		if err != nil || f.opcode != 8 {
			conn.Close()
			return
		}
		writeWSTestFrame(rw.Writer, 8, f.payload, false)
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		one := make([]byte, 1)
		_, err = conn.Read(one)
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			stayedOpen <- true
		} else {
			stayedOpen <- false
		}
		conn.Close()
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q);
		ws.onopen = function() { ws.close(1000, 'bye'); };
		ws.onclose = function(e) { resolve(JSON.stringify([e.wasClean, e.code, e.reason])); };
	})`, ts.URL))
	if got != `[true,1000,"bye"]` {
		t.Fatalf("got %s", got)
	}
	if !<-stayedOpen {
		t.Fatal("client closed TCP before waiting for the server")
	}
}

func TestWebSocketClientCloseReasonKeepsBOM(t *testing.T) {
	ts := startWSTestServer(t, func(conn net.Conn, rw *bufio.ReadWriter, r *http.Request) {
		defer conn.Close()
		payload := append([]byte{0x03, 0xe8, 0xef, 0xbb, 0xbf}, []byte("ok")...)
		writeWSTestFrame(rw.Writer, 8, payload, false)
		readWSTestFrame(rw.Reader)
	})
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket(%q);
		ws.onclose = function(e) { resolve(JSON.stringify([e.reason.charCodeAt(0), e.reason.slice(1), e.wasClean, e.code])); };
	})`, ts.URL))
	if got != `[65279,"ok",true,1000]` {
		t.Fatalf("got %s", got)
	}
}

func TestWebSocketClientRuntimeCloseDuringHandshake(t *testing.T) {
	accepted := make(chan net.Conn, 1)
	eof := make(chan bool, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	if err := r.Exec(fmt.Sprintf(`new WebSocket('ws://127.0.0.1:%d/')`, ln.Addr().(*net.TCPAddr).Port)); err != nil {
		t.Fatal(err)
	}
	conn := <-accepted
	go func() {
		buf := make([]byte, 1024)
		for {
			_, err := conn.Read(buf)
			if err != nil {
				eof <- true
				conn.Close()
				return
			}
		}
	}()
	before := runtime.NumGoroutine()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-eof:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not see EOF when Close cancelled the handshake")
	}
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("goroutines outlived Runtime.Close: before %d after %d", before, runtime.NumGoroutine())
	}
}

func TestWebSocketClientIPv6Loopback(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback")
	}
	ln.Close()
	ln, err = net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback")
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, _ := w.(http.Hijacker)
		conn, rw, err := hj.Hijack()
		if err != nil {
			return
		}
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", computeAcceptKey(r.Header.Get("Sec-WebSocket-Key")))
		rw.Flush()
		go echoWSTestFrames(conn, rw, r)
	}))
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	defer srv.Close()
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	got := evalWSJSON(t, r, fmt.Sprintf(`new Promise(function(resolve) {
		var ws = new WebSocket('ws://[::1]:%d/');
		ws.onopen = function() { ws.send('x'); };
		ws.onmessage = function(e) { ws.close(); resolve(e.data); };
		ws.onerror = function() { resolve('error'); };
	})`, ln.Addr().(*net.TCPAddr).Port))
	if got != "x" {
		t.Fatalf("got %q", got)
	}
}

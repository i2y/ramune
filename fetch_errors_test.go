package ramune

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"reflect"
	"runtime"
	"syscall"
	"testing"
	"time"
)

// TestFetchCause checks the causes of network errors against the shapes
// Node's fetch (undici) gives them.
func TestFetchCause(t *testing.T) {
	refused, ok := uvErrorValue("ECONNREFUSED")
	if !ok {
		t.Skip("no libuv error table for this platform")
	}
	reset, _ := uvErrorValue("ECONNRESET")
	notFound, _ := uvErrorValue("EAI_NONAME")
	again, _ := uvErrorValue("EAI_AGAIN")
	// What http.Client.Do returns: the error in a url.Error.
	do := func(err error) error { return &url.Error{Op: "Get", URL: "http://example.test/", Err: err} }
	// The system errors of a refused connection and of a reset one, as Go's
	// net package returns them: Winsock's on Windows, whose syscall
	// ECONNREFUSED and ECONNRESET are values Go invents.
	connRefused, connReset := syscall.ECONNREFUSED, syscall.ECONNRESET
	if runtime.GOOS == "windows" {
		connRefused, connReset = syscall.Errno(10061), syscall.Errno(10054) // WSAECONNREFUSED, WSAECONNRESET
	}
	for _, c := range []struct {
		name string
		err  error
		want *fetchCause
	}{
		{"bad port", errFetchBadPort, &fetchCause{Message: "bad port"}},
		{"bad port of a redirect", do(errFetchBadPort), &fetchCause{Message: "bad port"}},
		{"redirect count", do(errFetchRedirectCount), &fetchCause{Message: "redirect count exceeded"}},
		{"redirect: error", do(errFetchUnexpectedRedirect), &fetchCause{Message: "unexpected redirect"}},
		{"redirect scheme", do(errFetchRedirectScheme), &fetchCause{Message: "URL scheme must be a HTTP(S) scheme"}},
		{"refused", do(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8}, Err: &os.SyscallError{Syscall: "connect", Err: connRefused}}),
			&fetchCause{Message: "connect ECONNREFUSED 127.0.0.1:8", Props: [][2]any{{"errno", refused}, {"code", "ECONNREFUSED"}, {"syscall", "connect"}, {"address", "127.0.0.1"}, {"port", 8}}}},
		{"refused over IPv6", do(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv6loopback, Port: 8}, Err: &os.SyscallError{Syscall: "connect", Err: connRefused}}),
			&fetchCause{Message: "connect ECONNREFUSED ::1:8", Props: [][2]any{{"errno", refused}, {"code", "ECONNREFUSED"}, {"syscall", "connect"}, {"address", "::1"}, {"port", 8}}}},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: connReset}},
			&fetchCause{Message: "read ECONNRESET", Props: [][2]any{{"errno", reset}, {"code", "ECONNRESET"}, {"syscall", "read"}}}},
		{"name not found", do(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "nonexistent.invalid", IsNotFound: true}}),
			&fetchCause{Message: "getaddrinfo ENOTFOUND nonexistent.invalid", Props: [][2]any{{"errno", notFound}, {"code", "ENOTFOUND"}, {"syscall", "getaddrinfo"}, {"hostname", "nonexistent.invalid"}}}},
		{"temporary resolver failure", do(&net.DNSError{Err: "server misbehaving", Name: "example.test", IsTemporary: true}),
			&fetchCause{Message: "getaddrinfo EAI_AGAIN example.test", Props: [][2]any{{"errno", again}, {"code", "EAI_AGAIN"}, {"syscall", "getaddrinfo"}, {"hostname", "example.test"}}}},
		{"closed before the response", do(io.EOF),
			&fetchCause{Class: "SocketError", Message: "other side closed", Props: [][2]any{{"name", "SocketError"}, {"code", "UND_ERR_SOCKET"}}}},
		{"body cut short", &fetchBodyError{io.ErrUnexpectedEOF},
			&fetchCause{Class: "SocketError", Message: "other side closed", Props: [][2]any{{"name", "SocketError"}, {"code", "UND_ERR_SOCKET"}}}},
		{"another error", do(errors.New("malformed HTTP response")), &fetchCause{Message: "malformed HTTP response"}},
		{"headers timeout", do(errFetchHeadersTimeout),
			&fetchCause{Class: "HeadersTimeoutError", Props: [][2]any{{"name", "HeadersTimeoutError"}, {"code", "UND_ERR_HEADERS_TIMEOUT"}, {"message", "Headers Timeout Error"}}}},
		{"body timeout", &fetchBodyError{errFetchBodyTimeout},
			&fetchCause{Class: "BodyTimeoutError", Props: [][2]any{{"name", "BodyTimeoutError"}, {"code", "UND_ERR_BODY_TIMEOUT"}, {"message", "Body Timeout Error"}}}},
		{"connect timeout", do(&fetchTimeoutError{class: "ConnectTimeoutError", code: "UND_ERR_CONNECT_TIMEOUT", message: "Connect Timeout Error (attempted address: example.test:443, timeout: 10000ms)"}),
			&fetchCause{Class: "ConnectTimeoutError", Message: "Connect Timeout Error (attempted address: example.test:443, timeout: 10000ms)", Props: [][2]any{{"name", "ConnectTimeoutError"}, {"code", "UND_ERR_CONNECT_TIMEOUT"}}}},
	} {
		if got := newFetchCause(c.err); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// rawFetchServer accepts connections on a loopback port and runs serve on
// each after reading its request's head.
func rawFetchServer(t *testing.T, serve func(c *net.TCPConn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
					return
				}
				serve(c.(*net.TCPConn))
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

// TestFetchNetworkErrors checks what fetch rejects with, and what a body
// errors with, when the connection fails: the TypeError of the fetch
// standard, with undici's message and cause.
func TestFetchNetworkErrors(t *testing.T) {
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	refusedErrno, ok := uvErrorValue("ECONNREFUSED")
	if !ok {
		t.Skip("no libuv error table for this platform")
	}
	resetErrno, _ := uvErrorValue("ECONNRESET")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	closedEarly := rawFetchServer(t, func(c *net.TCPConn) {})
	head := "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nfirst"
	closedMidBody := rawFetchServer(t, func(c *net.TCPConn) {
		c.Write([]byte(head))
	})
	// The connection is reset once the script has the response, so that
	// the reset reaches the body and not the response.
	resetNow := make(chan struct{}, 1)
	if err := r.RegisterFunc("__testResetNow", func([]any) (any, error) {
		resetNow <- struct{}{}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	resetMidBody := rawFetchServer(t, func(c *net.TCPConn) {
		c.Write([]byte(head))
		<-resetNow
		c.SetLinger(0)
	})

	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		function cause(e) {
			var c = e.cause, own = {};
			Object.getOwnPropertyNames(c).forEach(function(k) {
				if (k !== 'stack' && k !== 'line' && k !== 'column' && k !== 'sourceURL') own[k] = c[k];
			});
			return [e.name, e.message, c.constructor.name, c instanceof Error, own];
		}
		async function rejection(url) {
			try { await fetch(url); return 'fulfilled'; } catch (e) { return cause(e); }
		}
		async function bodyError(url, reset) {
			var response = await fetch(url);
			if (reset) __testResetNow();
			try { await response.text(); return 'read'; } catch (e) { return cause(e); }
		}
		return JSON.stringify([
			await rejection('http://127.0.0.1:%d/'),
			await rejection(%q),
			await bodyError(%q, false),
			await bodyError(%q, true)
		]);
	})()`, freePort, closedEarly, closedMidBody, resetMidBody))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	text, _ := v.GoString()
	var got []any
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	socketError := []any{"SocketError", "other side closed", "SocketError", true, map[string]any{"message": "other side closed", "name": "SocketError", "code": "UND_ERR_SOCKET"}}
	want := []any{
		[]any{"TypeError", "fetch failed", "Error", true, map[string]any{
			"message": fmt.Sprintf("connect ECONNREFUSED 127.0.0.1:%d", freePort),
			"errno":   float64(refusedErrno), "code": "ECONNREFUSED", "syscall": "connect", "address": "127.0.0.1", "port": float64(freePort)}},
		append([]any{"TypeError", "fetch failed"}, socketError[2:]...),
		append([]any{"TypeError", "terminated"}, socketError[2:]...),
		[]any{"TypeError", "terminated", "Error", true, map[string]any{"message": "read ECONNRESET", "errno": float64(resetErrno), "code": "ECONNRESET", "syscall": "read"}},
	}
	for i := range want {
		if i >= len(got) || !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("case %d: got %v, want %v", i, got[min(i, len(got)-1)], want[i])
		}
	}
}

// TestFetchConnectTimeoutMessage checks the addresses ConnectTimeoutError
// names: the host and port, or the addresses attempted when the host
// resolved to more than one, as lib/net.js lists them.
func TestFetchConnectTimeoutMessage(t *testing.T) {
	timers := &fetchTimers{cancel: func(error) {}, connectTimeout: time.Hour}
	trace := timers.trace()
	trace.GetConn("example.test:443")
	trace.DNSDone(httptrace.DNSDoneInfo{Addrs: []net.IPAddr{{IP: net.ParseIP("192.0.2.1")}}})
	trace.ConnectStart("tcp", "192.0.2.1:443")
	if got, want := timers.connectError(10*time.Second).Error(), "Connect Timeout Error (attempted address: example.test:443, timeout: 10000ms)"; got != want {
		t.Errorf("one address: %q, want %q", got, want)
	}
	trace.GetConn("localhost:8080")
	trace.DNSDone(httptrace.DNSDoneInfo{Addrs: []net.IPAddr{{IP: net.IPv6loopback}, {IP: net.IPv4(127, 0, 0, 1)}, {IP: net.IPv6loopback}}})
	trace.ConnectStart("tcp", "[::1]:8080")
	trace.ConnectStart("tcp", "127.0.0.1:8080")
	if got, want := timers.connectError(300*time.Millisecond).Error(), "Connect Timeout Error (attempted addresses: ::1:8080, 127.0.0.1:8080, timeout: 300ms)"; got != want {
		t.Errorf("two addresses: %q, want %q", got, want)
	}
	timers.disarm()
}

// TestFetchTimeouts checks undici's timeouts, shortened: connecting (here
// the TLS handshake), the response's head and a read of the body each fail
// with their errors, while a body nobody reads for longer stays whole.
func TestFetchTimeouts(t *testing.T) {
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	const timeout = 200 * time.Millisecond
	r.fetchMgr.connectTimeout = timeout
	r.fetchMgr.headersTimeout = timeout
	r.fetchMgr.bodyTimeout = timeout

	held := make(chan struct{})
	defer close(held)
	silentHead := rawFetchServer(t, func(c *net.TCPConn) { <-held })
	silentBody := rawFetchServer(t, func(c *net.TCPConn) {
		c.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nfirst"))
		<-held
	})
	big := 4 << 20
	unread := rawFetchServer(t, func(c *net.TCPConn) {
		c.Write([]byte(fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", big)))
		c.Write(make([]byte, big))
	})
	// A TLS server that never answers the handshake.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				<-held
			}()
		}
	}()
	tlsPort := ln.Addr().(*net.TCPAddr).Port

	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		function cause(e) {
			var c = e.cause, keys = [], values = {};
			Object.getOwnPropertyNames(c).forEach(function(k) {
				if (k === 'stack' || k === 'line' || k === 'column' || k === 'sourceURL') return;
				keys.push(k);
				values[k] = c[k];
			});
			return [e.name, e.message, c.constructor.name, c instanceof Error, keys, values];
		}
		async function rejection(url) {
			try { await fetch(url); return 'fulfilled'; } catch (e) { return cause(e); }
		}
		async function bodyError(url) {
			var response = await fetch(url);
			try { await response.text(); return 'read'; } catch (e) { return cause(e); }
		}
		var response = await fetch(%q);
		await new Promise(function(resolve) { setTimeout(resolve, %d); });
		var length = (await response.arrayBuffer()).byteLength;
		return JSON.stringify([
			await rejection('https://127.0.0.1:%d/'),
			await rejection(%q),
			await bodyError(%q),
			length
		]);
	})()`, unread, 3*timeout.Milliseconds(), tlsPort, silentHead, silentBody))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	text, _ := v.GoString()
	var got []any
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	connectMessage := fmt.Sprintf("Connect Timeout Error (attempted address: 127.0.0.1:%d, timeout: 200ms)", tlsPort)
	want := []any{
		[]any{"TypeError", "fetch failed", "ConnectTimeoutError", true, []any{"message", "name", "code"},
			map[string]any{"message": connectMessage, "name": "ConnectTimeoutError", "code": "UND_ERR_CONNECT_TIMEOUT"}},
		[]any{"TypeError", "fetch failed", "HeadersTimeoutError", true, []any{"name", "code", "message"},
			map[string]any{"message": "Headers Timeout Error", "name": "HeadersTimeoutError", "code": "UND_ERR_HEADERS_TIMEOUT"}},
		[]any{"TypeError", "terminated", "BodyTimeoutError", true, []any{"name", "code", "message"},
			map[string]any{"message": "Body Timeout Error", "name": "BodyTimeoutError", "code": "UND_ERR_BODY_TIMEOUT"}},
		float64(big),
	}
	for i := range want {
		if i >= len(got) || !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("case %d: got %v, want %v", i, got[min(i, len(got)-1)], want[i])
		}
	}
}

// TestFetchConnectAttempts checks that a fetch of a host that resolves to
// more than one address, each of which refuses the connection, rejects with
// Node's AggregateError of the attempts' errors (lib/net.js's
// internalConnectMultiple).
func TestFetchConnectAttempts(t *testing.T) {
	addrs, err := net.LookupHost("localhost")
	distinct := map[string]bool{}
	for _, a := range addrs {
		distinct[a] = true
	}
	if err != nil || len(distinct) < 2 {
		t.Skipf("localhost resolves to %v (%v)", addrs, err)
	}
	refusedErrno, ok := uvErrorValue("ECONNREFUSED")
	if !ok {
		t.Skip("no libuv error table for this platform")
	}
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	v, err := r.EvalAsync(fmt.Sprintf(`fetch('http://localhost:%d/').then(function() { return '"resolved"'; }, function(e) {
		var cause = e.cause;
		return JSON.stringify([e.message, cause instanceof AggregateError, cause.constructor === AggregateError, cause.name,
			Object.prototype.hasOwnProperty.call(cause, 'message'), cause.message, cause.code, Object.keys(cause),
			cause.errors.map(function(x) { return [x.message, x.errno, x.code, x.syscall, x.address, x.port, Object.keys(x)]; })]);
	})`, port))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	var parts []json.RawMessage
	if err := json.Unmarshal([]byte(got), &parts); err != nil || len(parts) != 9 {
		t.Fatalf("got %s", got)
	}
	head, _ := json.Marshal(parts[:8])
	if want := `["fetch failed",true,true,"AggregateError",false,"","ECONNREFUSED",["code"]]`; string(head) != want {
		t.Errorf("the cause is %s, want %s", head, want)
	}
	var attempts [][]any
	if err := json.Unmarshal(parts[8], &attempts); err != nil {
		t.Fatal(err)
	}
	if len(attempts) != len(distinct) {
		t.Errorf("%d attempts, want one for each of %v", len(attempts), addrs)
	}
	for _, attempt := range attempts {
		address, _ := attempt[4].(string)
		if !distinct[address] {
			t.Errorf("an attempt at %v", attempt)
			continue
		}
		delete(distinct, address)
		entry, _ := json.Marshal(attempt)
		want := fmt.Sprintf(`["connect ECONNREFUSED %s:%d",%d,"ECONNREFUSED","connect","%s",%d,["errno","code","syscall","address","port"]]`, address, port, refusedErrno, address, port)
		if string(entry) != want {
			t.Errorf("attempt %s, want %s", entry, want)
		}
	}
}

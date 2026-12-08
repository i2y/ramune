package ramune

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"syscall"
	"testing"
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
		{"refused", do(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8}, Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}),
			&fetchCause{Message: "connect ECONNREFUSED 127.0.0.1:8", Props: [][2]any{{"errno", refused}, {"code", "ECONNREFUSED"}, {"syscall", "connect"}, {"address", "127.0.0.1"}, {"port", 8}}}},
		{"refused over IPv6", do(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv6loopback, Port: 8}, Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}),
			&fetchCause{Message: "connect ECONNREFUSED ::1:8", Props: [][2]any{{"errno", refused}, {"code", "ECONNREFUSED"}, {"syscall", "connect"}, {"address", "::1"}, {"port", 8}}}},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}},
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

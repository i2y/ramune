package ramune

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	stdruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newSocketsRuntime(t *testing.T, opts ...Option) *Runtime {
	t.Helper()
	all := append([]Option{NodeCompat()}, opts...)
	r, err := New(all...)
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func evalAsyncJSON(t *testing.T, r *Runtime, expr string) map[string]any {
	t.Helper()
	v, err := r.EvalAsync(expr)
	if err != nil {
		t.Fatalf("EvalAsync: %v", err)
	}
	defer v.Close()
	var out map[string]any
	if err := json.Unmarshal([]byte(v.String()), &out); err != nil {
		t.Fatalf("result %q is not JSON: %v", v.String(), err)
	}
	return out
}

type socketTestListener struct {
	ln     net.Listener
	accept chan net.Conn
	done   chan struct{}
}

func startSocketListener(t *testing.T, handle func(net.Conn)) *socketTestListener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &socketTestListener{ln: ln, accept: make(chan net.Conn, 8), done: make(chan struct{})}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if handle != nil {
				go handle(c)
			} else {
				l.accept <- c
			}
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		select {
		case c := <-l.accept:
			c.Close()
		default:
		}
	})
	return l
}

func echoConn(c net.Conn) {
	defer c.Close()
	buf := make([]byte, 4096)
	for {
		n, err := c.Read(buf)
		if n > 0 {
			if _, werr := c.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func startEchoListener(t *testing.T) *socketTestListener {
	return startSocketListener(t, echoConn)
}

func socketAddr(l *socketTestListener) string {
	return l.ln.Addr().String()
}

func TestSocketsEchoAndSocketInfo(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	addr := socketAddr(listener)
	host, port, _ := net.SplitHostPort(addr)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var decoder = new TextDecoder();
		async function echoOnce(socket) {
			var writer = socket.writable.getWriter();
			var reader = socket.readable.getReader();
			var info = await socket.opened;
			await writer.write('a');
			await writer.write(new Uint8Array([98]));
			await writer.write(new Uint8Array([99]).buffer);
			await writer.write(new DataView(new Uint8Array([100]).buffer));
			var text = '';
			while (text.length < 4) {
				var part = await reader.read();
				if (part.done) break;
				text += decoder.decode(part.value, {stream: true});
			}
			await socket.close();
			return { text: text, info: info };
		}
		var first = await echoOnce(connect(`+strconv.Quote(addr)+`));
		var second = await echoOnce(connect({ hostname: `+strconv.Quote(host)+`, port: `+port+` }));
		var bad = connect(`+strconv.Quote(addr)+`);
		var badWriter = bad.writable.getWriter();
		var badType = '';
		try { await badWriter.write({}); } catch (e) { badType = e instanceof TypeError ? 'TypeError' : typeof e; }
		await bad.close();
		return JSON.stringify({ first: first, second: second, badType: badType });
	})()`)
	for _, name := range []string{"first", "second"} {
		one, _ := result[name].(map[string]any)
		if one == nil || one["text"] != "abcd" {
			t.Fatalf("%s echo: %#v", name, result[name])
		}
		info, _ := one["info"].(map[string]any)
		if info["remoteAddress"] != addr {
			t.Fatalf("%s remoteAddress = %#v, want %q", name, info["remoteAddress"], addr)
		}
		if info["alpn"] != nil {
			t.Fatalf("%s alpn = %#v, want null", name, info["alpn"])
		}
		local, _ := info["localAddress"].(string)
		lf, lp, err := net.SplitHostPort(local)
		if err != nil || lf != "127.0.0.1" || lp == "0" || lp == port {
			t.Fatalf("%s localAddress = %q", name, local)
		}
	}
	if result["badType"] != "TypeError" {
		t.Fatalf("non-BufferSource write rejection type = %#v", result["badType"])
	}
}

func TestSocketsAllowHalfOpenFalse(t *testing.T) {
	serverEOF := make(chan error, 1)
	listener := startSocketListener(t, func(c net.Conn) {
		defer c.Close()
		if tcp, ok := c.(*net.TCPConn); ok {
			tcp.CloseWrite()
		}
		buf := make([]byte, 16)
		_, err := c.Read(buf)
		serverEOF <- err
	})
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(socketAddr(listener))+`);
		var reader = socket.readable.getReader();
		for (;;) {
			var part = await reader.read();
			if (part.done) break;
		}
		await socket.closed;
		return JSON.stringify({ closed: true });
	})()`)
	if result["closed"] != true {
		t.Fatalf("closed result: %#v", result)
	}
	select {
	case err := <-serverEOF:
		if !errors.Is(err, os.ErrClosed) && err != nil && !errors.Is(err, net.ErrClosed) && err.Error() != "EOF" {
			t.Fatalf("server read error = %v, want EOF", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not see EOF from the client")
	}
}

func TestSocketsAllowHalfOpenTrue(t *testing.T) {
	gotWrite := make(chan byte, 1)
	listener := startSocketListener(t, func(c net.Conn) {
		defer c.Close()
		if tcp, ok := c.(*net.TCPConn); ok {
			tcp.CloseWrite()
		}
		buf := make([]byte, 1)
		for {
			n, err := c.Read(buf)
			if n > 0 {
				gotWrite <- buf[0]
				return
			}
			if err != nil {
				return
			}
		}
	})
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(socketAddr(listener))+`, { allowHalfOpen: true });
		var early = false;
		socket.closed.then(function() { early = true; }, function() { early = true; });
		var reader = socket.readable.getReader();
		for (;;) {
			var part = await reader.read();
			if (part.done) break;
		}
		var writer = socket.writable.getWriter();
		await writer.write('x');
		await null;
		var beforeClose = early;
		await socket.close();
		await socket.closed;
		return JSON.stringify({ beforeClose: beforeClose, afterClose: early });
	})()`)
	if result["beforeClose"] != false || result["afterClose"] != true {
		t.Fatalf("closed settled too early or not by close: %#v", result)
	}
	select {
	case b := <-gotWrite:
		if b != 'x' {
			t.Fatalf("server received %q, want x", b)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive the half-open write")
	}
}

func TestSocketsCloseWithLockedStreamsAndPendingOpen(t *testing.T) {
	listener := startSocketListener(t, func(c net.Conn) {
		defer c.Close()
		buf := make([]byte, 16)
		c.Read(buf)
	})
	r := newSocketsRuntime(t)
	addr := socketAddr(listener)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(addr)+`);
		await socket.opened;
		var reader = socket.readable.getReader();
		var writer = socket.writable.getWriter();
		var pending = reader.read();
		var reason = new Error('stop now');
		var returned = socket.close(reason);
		var readResult = await pending;
		var writerReason = null, writerIsReason = false;
		try { await writer.closed; } catch (e) { writerReason = e; writerIsReason = e === reason; }
		var closedResult = await returned;
		var pendingSocket = connect(`+strconv.Quote(addr)+`);
		var pendingReason = new Error('never opened');
		var pendingClose = pendingSocket.close(pendingReason);
		var openedReason = null, openedIsReason = false;
		try { await pendingSocket.opened; } catch (e) { openedReason = e; openedIsReason = e === pendingReason; }
		await pendingClose;
		return JSON.stringify({
			done: readResult.done, samePromise: returned === socket.closed,
			writerIsReason: writerIsReason, closedUndefined: closedResult === undefined,
			openedIsReason: openedIsReason, pendingCloseSame: pendingClose === pendingSocket.closed
		});
	})()`)
	for key, want := range map[string]bool{"done": true, "samePromise": true, "writerIsReason": true, "closedUndefined": true, "openedIsReason": true, "pendingCloseSame": true} {
		if result[key] != want {
			t.Fatalf("%s = %#v, want %v (all %#v)", key, result[key], want, result)
		}
	}
}

func TestSocketsConnectionRefusedError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var inspect = require('util').inspect;
		var socket = connect(`+strconv.Quote(addr)+`);
		var openedError, closedError;
		try { await socket.opened; } catch (e) { openedError = e; }
		try { await socket.closed; } catch (e) { closedError = e; }
		var reports = 0;
		function count() { reports++; }
		process.on('unhandledRejection', count);
		connect(`+strconv.Quote(addr)+`);
		await new Promise(function(resolve) { setTimeout(resolve, 20); });
		process.removeListener('unhandledRejection', count);
		return JSON.stringify({
			same: openedError === closedError,
			typeError: openedError instanceof TypeError,
			prefix: typeof openedError.message === 'string' && openedError.message.indexOf('SocketError: ') === 0,
			refused: openedError.message.indexOf('ECONNREFUSED') >= 0,
			inspect: inspect(openedError),
			reports: reports
		});
	})()`)
	if result["same"] != true || result["typeError"] != true || result["prefix"] != true || result["refused"] != true {
		t.Fatalf("refused connection error: %#v", result)
	}
	if text, _ := result["inspect"].(string); !strings.HasPrefix(text, "SocketError [TypeError]: SocketError: ") {
		t.Fatalf("inspect = %q", text)
	}
	if result["reports"] != float64(0) {
		t.Fatalf("unhandled rejection reports = %#v", result["reports"])
	}
}

func TestSocketsValidation(t *testing.T) {
	r := newSocketsRuntime(t)
	v, err := r.Eval(`(function() {
		var connect = require('ramune:sockets').connect;
		function capture(fn) {
			try { fn(); return 'no throw'; } catch (e) { return (e instanceof TypeError ? 'T' : '?') + '|' + e.message; }
		}
		var out = {};
		out.parse = capture(function() { connect('bad host:2'); });
		out.nohost = capture(function() { connect(':80'); });
		out.noport = capture(function() { connect('example.com'); });
		out.dictmissing = capture(function() { connect({}); });
		out.dictempty = capture(function() { connect({ hostname: '', port: 80 }); });
		out.invalid = capture(function() { connect('bad_host!:80'); });
		out.long = capture(function() { connect(Array(257).join('a') + ':80'); });
		out.snioff = capture(function() { connect('example.com:80', { sni: 'x' }); });
		out.alpnoff = capture(function() { connect('example.com:80', { alpn: ['x'] }); });
		out.securebad = capture(function() { connect('example.com:80', { secureTransport: 'bad' }); });
		var thrown = new Error('getter failed');
		out.getter = capture(function() { connect('example.com:80', { get allowHalfOpen() { throw thrown; } }); });
		out.getterSame = '';
		try { connect('example.com:80', { get allowHalfOpen() { throw thrown; } }); } catch (e) { out.getterSame = e === thrown ? 'yes' : 'no'; }
		return JSON.stringify(out);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var got map[string]string
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"parse":       "T|SocketError: Specified address could not be parsed.",
		"nohost":      "T|SocketError: Specified address could not be parsed.",
		"noport":      "T|SocketError: Specified address is missing port.",
		"dictmissing": "T|SocketError: Specified address is missing hostname.",
		"dictempty":   "T|SocketError: Specified address is missing hostname.",
		"invalid":     "T|SocketError: Specified address is empty string, contains unsupported characters or is too long.",
		"long":        "T|SocketError: Specified address is empty string, contains unsupported characters or is too long.",
		"snioff":      "T|SocketError: The sni and alpn options can only be used when secureTransport is 'on' or 'starttls'.",
		"alpnoff":     "T|SocketError: The sni and alpn options can only be used when secureTransport is 'on' or 'starttls'.",
		"getterSame":  "yes",
	}
	for key, expected := range want {
		if got[key] != expected {
			t.Errorf("%s = %q, want %q", key, got[key], expected)
		}
	}
	if !strings.HasPrefix(got["securebad"], "T|") {
		t.Errorf("invalid secureTransport is not a TypeError: %q", got["securebad"])
	}
	if !strings.HasSuffix(got["getter"], "|getter failed") {
		t.Errorf("throwing getter did not propagate: %q", got["getter"])
	}
}

func socketsTestCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return cert, pool
}

func TestSocketsTLSAndALPN(t *testing.T) {
	cert, pool := socketsTestCertificate(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"test-proto"}, MinVersion: tls.VersionTLS12})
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
			go echoConn(c)
		}
	}()
	old := socketsTestRootCAs
	socketsTestRootCAs = pool
	defer func() { socketsTestRootCAs = old }()
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(ln.Addr().String())+`, { secureTransport: 'on', alpn: ['test-proto'] });
		var info = await socket.opened;
		var writer = socket.writable.getWriter();
		var reader = socket.readable.getReader();
		await writer.write('tls');
		var got = '';
		var decoder = new TextDecoder();
		while (got.length < 3) got += decoder.decode((await reader.read()).value, {stream: true});
		await socket.close();
		return JSON.stringify({ alpn: info.alpn, got: got });
	})()`)
	if result["alpn"] != "test-proto" || result["got"] != "tls" {
		t.Fatalf("TLS result: %#v", result)
	}
}

func TestSocketsStartTLS(t *testing.T) {
	cert, pool := socketsTestCertificate(t)
	serverErr := make(chan error, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 256)
		readLine := func(rd io.Reader) ([]byte, error) {
			for i := 0; i < len(buf); i++ {
				if _, err := rd.Read(buf[i : i+1]); err != nil {
					return nil, err
				}
				if buf[i] == '\n' {
					return buf[:i+1], nil
				}
			}
			return nil, errors.New("line too long")
		}
		if _, err := readLine(c); err != nil {
			serverErr <- err
			return
		}
		if _, err := c.Write([]byte("plain\n")); err != nil {
			serverErr <- err
			return
		}
		if _, err := readLine(c); err != nil {
			serverErr <- err
			return
		}
		tlsConn := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if err := tlsConn.Handshake(); err != nil {
			serverErr <- err
			return
		}
		line, err := readLine(tlsConn)
		if err != nil {
			serverErr <- err
			return
		}
		if string(line) == "secure\n" {
			_, err = tlsConn.Write([]byte("secure-answer\n"))
			serverErr <- err
		} else {
			serverErr <- errors.New("wrong TLS line")
		}
	}()
	old := socketsTestRootCAs
	socketsTestRootCAs = pool
	defer func() { socketsTestRootCAs = old }()
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(ln.Addr().String())+`, { secureTransport: 'starttls' });
		var writer = socket.writable.getWriter();
		var reader = socket.readable.getReader();
		var decoder = new TextDecoder();
		async function readLine(rd) {
			var s = '';
			while (s.indexOf('\n') < 0) {
				var part = await rd.read();
				if (part.done) return s;
				s += decoder.decode(part.value, {stream: true});
			}
			return s;
		}
		await socket.opened;
		await writer.write('hello\n');
		var plain = await readLine(reader);
		await writer.write('start\n');
		var upgradedSocket = socket.startTls();
		var upgradedFlag = socket.upgraded;
		await socket.closed;
		var secondError = '';
		try { socket.startTls(); } catch (e) { secondError = e.message; }
		var tlsSocket = upgradedSocket;
		var tlsWriter = tlsSocket.writable.getWriter();
		var tlsReader = tlsSocket.readable.getReader();
		var written = tlsWriter.write('secure\n');
		var info = await tlsSocket.opened;
		await written;
		var secure = await readLine(tlsReader);
		await tlsSocket.close();
		var off = connect(`+strconv.Quote(ln.Addr().String())+`);
		var offError = '';
		try { off.startTls(); } catch (e) { offError = e.message; }
		await off.close();
		return JSON.stringify({ plain: plain, secure: secure, upgraded: upgradedFlag, alpn: info.alpn, secondError: secondError, offError: offError });
	})()`)
	if result["plain"] != "plain\n" || result["secure"] != "secure-answer\n" || result["upgraded"] != true || result["alpn"] != nil {
		t.Fatalf("startTls result: %#v", result)
	}
	if result["secondError"] != "SocketError: startTls() can only be called once." {
		t.Fatalf("second startTls error: %#v", result["secondError"])
	}
	if result["offError"] != "SocketError: The `secureTransport` socket option must be set to 'starttls' for startTls to be used." {
		t.Fatalf("off startTls error: %#v", result["offError"])
	}
	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("server: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not finish")
	}

	r2 := newSocketsRuntime(t)
	v, err := r2.Eval(`(function() {
		var connect = require('cloudflare:sockets').connect;
		var socket = connect('127.0.0.1:9', { secureTransport: 'on' });
		try { socket.startTls(); return 'no throw'; } catch (e) { return e.message; }
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got, want := v.String(), "SocketError: Cannot startTls on a TLS socket."; got != want {
		t.Fatalf("TLS startTls error = %q, want %q", got, want)
	}
}

func TestSocketsPermissionDenied(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	perms := &Permissions{Net: PermDenied}
	r := newSocketsRuntime(t, WithPermissions(perms))
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect(`+strconv.Quote(ln.Addr().String())+`);
		var opened, closed;
		try { await socket.opened; } catch (e) { opened = e; }
		try { await socket.closed; } catch (e) { closed = e; }
		return JSON.stringify({ same: opened === closed, typeError: opened instanceof TypeError, permission: opened.message.indexOf('PermissionDenied') >= 0, prefix: opened.message.indexOf('SocketError: ') === 0 });
	})()`)
	if result["same"] != true || result["typeError"] != true || result["permission"] != true || result["prefix"] != true {
		t.Fatalf("permission rejection: %#v", result)
	}
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond))
	if c, err := ln.Accept(); err == nil {
		c.Close()
		t.Fatal("a connection reached the listener despite the permission denial")
	}
}

func TestSocketsModuleNamesAndImports(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	v, err := r.Eval(`require('ramune:sockets') === require('cloudflare:sockets')`)
	if err != nil {
		t.Fatal(err)
	}
	same, berr := v.Bool()
	v.Close()
	if berr != nil || !same {
		t.Fatal("require('ramune:sockets') !== require('cloudflare:sockets')")
	}

	dir := t.TempDir()
	addr := socketAddr(listener)
	dynamic := filepath.Join(dir, "dynamic.cjs")
	code := `(async function() {
		var a = await import('ramune:sockets');
		var b = await import('cloudflare:sockets');
		globalThis.__socketImportResult = String(typeof a.connect === 'function' && a.connect === b.connect);
	})();`
	if err := os.WriteFile(dynamic, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RunFile(r, dynamic, RunFileOptions{}); err != nil {
		t.Fatalf("dynamic import RunFile: %v", err)
	}
	if got := evalString(t, r, "globalThis.__socketImportResult"); got != "true" {
		t.Fatalf("dynamic imports: %q", got)
	}

	entry := filepath.Join(dir, "entry.mjs")
	entryCode := `import { connect } from 'cloudflare:sockets';
(async function() {
	var socket = connect(` + strconv.Quote(addr) + `);
	var writer = socket.writable.getWriter();
	var reader = socket.readable.getReader();
	await socket.opened;
	await writer.write('mjs');
	var part = await reader.read();
	globalThis.__socketStaticResult = new TextDecoder().decode(part.value);
	await socket.close();
})();`
	if err := os.WriteFile(entry, []byte(entryCode), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RunFile(r, entry, RunFileOptions{}); err != nil {
		t.Fatalf("static import RunFile: %v", err)
	}
	if got := evalString(t, r, "globalThis.__socketStaticResult"); got != "mjs" {
		t.Fatalf("static import echo: %q", got)
	}
}

func TestSocketsCancelAndWritableCloseDoNotResolveClosed(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		// Cancelling the readable does not resolve closed.
		var s1 = connect(`+strconv.Quote(socketAddr(listener))+`);
		await s1.opened;
		var settled1 = false;
		s1.closed.then(function() { settled1 = true; }, function() { settled1 = true; });
		var reader = s1.readable.getReader();
		await reader.cancel('done reading');
		await null;
		await null;
		var afterCancel = settled1;
		await s1.close();
		// Closing the writable does not resolve closed either.
		var s2 = connect(`+strconv.Quote(socketAddr(listener))+`);
		await s2.opened;
		var settled2 = false;
		s2.closed.then(function() { settled2 = true; }, function() { settled2 = true; });
		var writer = s2.writable.getWriter();
		await writer.write('x');
		await writer.close();
		await null;
		await null;
		var afterClose = settled2;
		await s2.close();
		return JSON.stringify({ afterCancel: afterCancel, afterClose: afterClose });
	})()`)
	if result["afterCancel"] != false || result["afterClose"] != false {
		t.Fatalf("closed resolved without close: %#v", result)
	}
}

func TestSocketsDictionaryPortConversion(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	host, port, _ := net.SplitHostPort(socketAddr(listener))
	p, _ := strconv.Atoi(port)
	// The unsigned short conversion is modulo 65536 without EnforceRange.
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect({ hostname: `+strconv.Quote(host)+`, port: `+strconv.Itoa(p+65536)+` });
		var info = await socket.opened;
		await socket.close();
		return JSON.stringify({ remote: info.remoteAddress });
	})()`)
	if result["remote"] != socketAddr(listener) {
		t.Fatalf("port conversion: %#v, want %q", result, socketAddr(listener))
	}
}

func TestSocketsRuntimeCloseStopsGoroutines(t *testing.T) {
	for _, open := range []bool{false, true} {
		t.Run(fmt.Sprint("open", open), func(t *testing.T) {
			before := stdruntime.NumGoroutine()
			listener := startEchoListener(t)
			r := newSocketsRuntime(t)
			addr := socketAddr(listener)
			if open {
				result := evalAsyncJSON(t, r, `(async function() {
					var socket = require('ramune:sockets').connect(`+strconv.Quote(addr)+`);
					await socket.opened;
					globalThis.__leakSocket = socket;
					return JSON.stringify({open:true});
				})()`)
				if result["open"] != true {
					t.Fatalf("open result: %#v", result)
				}
			} else {
				if _, err := r.Eval(`require('ramune:sockets').connect(` + strconv.Quote(addr) + `)`); err != nil {
					t.Fatal(err)
				}
			}
			r.Close()
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if stdruntime.NumGoroutine() <= before+1 {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("goroutines did not stop: before %d, now %d", before, stdruntime.NumGoroutine())
		})
	}
}

func TestSocketsConstructorAndToStringTag(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	addr := socketAddr(listener)
	if got := evalString(t, r, `(function(){try{require('ramune:sockets').connect();return 'no'}catch(e){return e.message}})()`); got != "SocketError: Specified address is missing hostname." {
		t.Fatalf("connect() = %q", got)
	}
	result := evalAsyncJSON(t, r, `(async function() {
		var socket = require('ramune:sockets').connect(`+strconv.Quote(addr)+`);
		var tag = Object.prototype.toString.call(socket);
		var ctorThrew = false;
		try { new socket.constructor(); } catch (e) { ctorThrew = e instanceof TypeError; }
		await socket.close();
		return JSON.stringify({ tag: tag, ctorThrew: ctorThrew });
	})()`)
	if result["tag"] != "[object Socket]" {
		t.Fatalf("toStringTag: %#v", result)
	}
	if result["ctorThrew"] != true {
		t.Fatalf("constructor did not throw: %#v", result)
	}
}

func TestSocketsLargeWrites(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	big := evalAsyncJSON(t, r, `(async function() {
		var socket = require('ramune:sockets').connect(`+strconv.Quote(socketAddr(listener))+`);
		await socket.opened;
		var writer = socket.writable.getWriter();
		var reader = socket.readable.getReader();
		var chunk = new Uint8Array(65536);
		for (var i = 0; i < chunk.length; i++) chunk[i] = i % 251;
		var total = 0, correct = true;
		for (var k = 0; k < 8; k++) await writer.write(chunk);
		var pos = 0;
		while (total < 8 * 65536) {
			var part = await reader.read();
			if (part.done) break;
			for (var j = 0; j < part.value.length; j++) {
				if (correct && part.value[j] !== ((pos + j) % 65536) % 251) correct = false;
			}
			pos += part.value.length;
			total += part.value.length;
		}
		await socket.close();
		return JSON.stringify({ total: total, correct: correct });
	})()`)
	if big["total"] != float64(8*65536) || big["correct"] != true {
		t.Fatalf("big write: %#v", big)
	}
}

func TestSocketsIPv6BracketAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback unavailable")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go echoConn(c)
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var socket = connect('[::1]:`+port+`');
		var info = await socket.opened;
		var writer = socket.writable.getWriter();
		var reader = socket.readable.getReader();
		await writer.write('v6');
		var part = await reader.read();
		await socket.close();
		return JSON.stringify({ remote: info.remoteAddress, got: new TextDecoder().decode(part.value) });
	})()`)
	if result["got"] != "v6" {
		t.Fatalf("ipv6 echo: %#v", result)
	}
	remote, _ := result["remote"].(string)
	if !strings.HasPrefix(remote, "[::1]:") {
		t.Fatalf("ipv6 remoteAddress = %q, want bracketed [::1]:port", remote)
	}
}

func TestSocketsWritesBeforeOpenKeepOrder(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var socket = require('ramune:sockets').connect(`+strconv.Quote(socketAddr(listener))+`);
		var writer = socket.writable.getWriter();
		var reader = socket.readable.getReader();
		writer.write('a');
		writer.write('b');
		writer.write('c');
		var text = '';
		var decoder = new TextDecoder();
		while (text.length < 3) {
			var part = await reader.read();
			if (part.done) break;
			text += decoder.decode(part.value, {stream:true});
		}
		await socket.close();
		return JSON.stringify({ text: text });
	})()`)
	if result["text"] != "abc" {
		t.Fatalf("queued writes: %#v", result)
	}
	if got := evalString(t, r, `(function(){try{require('ramune:sockets').connect('x.com:80', 5);return 'no'}catch(e){return (e instanceof TypeError) ? 'TypeError' : 'other'}})()`); got != "TypeError" {
		t.Fatalf("options primitive: %q", got)
	}
	if got := evalString(t, r, `(function(){
		var order = [];
		try {
			require('ramune:sockets').connect('x.com:80', {
				get allowHalfOpen() { order.push('allowHalfOpen'); return false; },
				get alpn() { order.push('alpn'); return []; },
				get secureTransport() { order.push('secureTransport'); return 'on'; },
				get sni() { order.push('sni'); return null; }
			});
		} catch (e) {}
		return order.join(',');
	})()`); got != "allowHalfOpen,alpn,secureTransport,sni" {
		t.Fatalf("member order: %q", got)
	}
}

func TestSocketsWebIDLConformance(t *testing.T) {
	listener := startEchoListener(t)
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var out = {};
		var socket = connect(`+strconv.Quote(socketAddr(listener))+`);
		var proto = Object.getPrototypeOf(socket);
		function desc(name) {
			var d = Object.getOwnPropertyDescriptor(proto, name);
			if (!d) return 'missing';
			var parts = [];
			if (d.get) parts.push('get:' + d.get.name + '/' + d.get.length);
			if (typeof d.value === 'function') parts.push('value:' + d.value.name + '/' + d.value.length);
			parts.push('enum:' + d.enumerable, 'conf:' + d.configurable);
			if ('writable' in d) parts.push('write:' + d.writable);
			return parts.join(' ');
		}
		out.readable = desc('readable');
		out.writable = desc('writable');
		out.opened = desc('opened');
		out.closed = desc('closed');
		out.upgraded = desc('upgraded');
		out.close = desc('close');
		out.startTls = desc('startTls');
		out.tag = Object.getOwnPropertyDescriptor(proto, Symbol.toStringTag).value;
		var illegal = '';
		try { proto.readable; } catch (e) { illegal = (e instanceof TypeError) ? 'TypeError' : 'other'; }
		out.illegalGetter = illegal;
		try { proto.close.call({}); } catch (e) { illegal = (e instanceof TypeError) ? 'TypeError' : 'other'; }
		out.illegalMethod = illegal;
		await socket.close();

		function syncError(fn) {
			try { fn(); return 'no throw'; } catch (e) {
				if (e instanceof TypeError) return 'TypeError: ' + e.message;
				return 'other: ' + e.message;
			}
		}
		out.addrSymbol = syncError(function() { connect(Symbol('x')); });
		out.hostSymbol = syncError(function() { connect({ hostname: Symbol('x'), port: 1 }); });
		out.portSymbol = syncError(function() { connect({ hostname: 'h', port: Symbol('x') }); });
		out.portBigInt = syncError(function() { connect({ hostname: 'h', port: 1n }); });
		out.stSymbol = syncError(function() { connect('h:1', { secureTransport: Symbol('on') }); });
		out.sniSymbol = syncError(function() { connect('h:1', { secureTransport: 'on', sni: Symbol('x') }); });
		out.alpnSymbol = syncError(function() { connect('h:1', { secureTransport: 'on', alpn: [Symbol('x')] }); });

		// A null hostname converts to the string "null", so "null:1" is a
		// valid hostport and no synchronous validation error is thrown.
		var nullErr = syncError(function() {
			var s = connect({ hostname: null, port: 1 });
			s.close();
		});
		out.hostNull = nullErr;
		var undefErr = syncError(function() { connect({ hostname: undefined, port: 1 }); });
		out.hostUndefined = undefErr;
		return JSON.stringify(out);
	})()`)
	for _, attr := range []string{"readable", "writable", "opened", "closed", "upgraded"} {
		want := "get:get " + attr + "/0 enum:true conf:true"
		if result[attr] != want {
			t.Errorf("%s descriptor = %q, want %q", attr, result[attr], want)
		}
	}
	if got, want := result["close"], "value:close/0 enum:true conf:true write:true"; got != want {
		t.Errorf("close descriptor = %q, want %q", got, want)
	}
	if got, want := result["startTls"], "value:startTls/0 enum:true conf:true write:true"; got != want {
		t.Errorf("startTls descriptor = %q, want %q", got, want)
	}
	if result["tag"] != "Socket" {
		t.Errorf("toStringTag = %#v", result["tag"])
	}
	if result["illegalGetter"] != "TypeError" || result["illegalMethod"] != "TypeError" {
		t.Errorf("illegal invocation: %#v %#v", result["illegalGetter"], result["illegalMethod"])
	}
	for _, key := range []string{"addrSymbol", "hostSymbol", "portSymbol", "portBigInt", "stSymbol", "sniSymbol", "alpnSymbol"} {
		got, _ := result[key].(string)
		if !strings.HasPrefix(got, "TypeError:") {
			t.Errorf("%s = %q, want a TypeError", key, got)
		}
	}
	if result["hostNull"] != "no throw" {
		t.Errorf("hostname null: %q, want no synchronous validation error", result["hostNull"])
	}
	if got, _ := result["hostUndefined"].(string); !strings.HasPrefix(got, "TypeError:") || !strings.Contains(got, "missing hostname") {
		t.Errorf("hostname undefined = %q, want missing hostname SocketError", got)
	}
}

func TestSocketsEntriesReleased(t *testing.T) {
	cert, pool := socketsTestCertificate(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The server speaks plaintext echo, closes the write side right after
	// the echo when it reads "bye", and answers a starttls upgrade when it
	// reads "tls".
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				n, err := c.Read(buf)
				if err != nil {
					return
				}
				msg := string(buf[:n])
				if msg == "tls" {
					if _, err := c.Write([]byte("plain")); err != nil {
						return
					}
					tlsConn := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
					if err := tlsConn.Handshake(); err != nil {
						return
					}
					io.Copy(tlsConn, tlsConn)
					return
				}
				if _, err := c.Write(buf[:n]); err != nil {
					return
				}
				if msg == "bye" {
					if tc, ok := c.(*net.TCPConn); ok {
						tc.CloseWrite()
					}
					io.Copy(io.Discard, c)
					return
				}
				io.Copy(c, c)
			}(c)
		}
	}()
	// A closed listener gives a refused port.
	refusedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refusedAddr := refusedLn.Addr().String()
	refusedLn.Close()

	old := socketsTestRootCAs
	socketsTestRootCAs = pool
	defer func() { socketsTestRootCAs = old }()

	r := newSocketsRuntime(t)
	addr := socketAddr(&socketTestListener{ln: ln})
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var jobs = [];
		// 20 sockets closed by close() after one echo.
		for (var i = 0; i < 20; i++) {
			jobs.push((async function() {
				var s = connect(`+strconv.Quote(addr)+`);
				await s.opened;
				var w = s.writable.getWriter();
				await w.write('x');
				await s.close();
			})());
		}
		// 20 sockets closed by the peer, allowHalfOpen false, read to end.
		for (var j = 0; j < 20; j++) {
			jobs.push((async function() {
				var s = connect(`+strconv.Quote(addr)+`);
				await s.opened;
				var w = s.writable.getWriter();
				var rd = s.readable.getReader();
				await w.write('bye');
				while (!(await rd.read()).done) {}
				await s.closed;
			})());
		}
		// 8 sockets the script never even opens fully: close() at once.
		for (var k = 0; k < 8; k++) {
			jobs.push((async function() {
				var s = connect(`+strconv.Quote(addr)+`);
				await s.close();
			})());
		}
		// One refused connection.
		jobs.push((async function() {
			var s = connect(`+strconv.Quote(refusedAddr)+`);
			try { await s.opened; } catch (e) {}
		})());
		// One upgraded with startTls; both sockets end closed.
		jobs.push((async function() {
			var s = connect(`+strconv.Quote(addr)+`, { secureTransport: 'starttls' });
			await s.opened;
			var w = s.writable.getWriter();
			var rd = s.readable.getReader();
			await w.write('tls');
			await rd.read();
			var ts = s.startTls();
			await ts.opened;
			await s.closed;
			await ts.close();
		})());
		await Promise.all(jobs);
		return JSON.stringify({ done: true });
	})()`)
	if result["done"] != true {
		t.Fatalf("scenario did not finish: %#v", result)
	}
	// The release events are queued as the operations finish; running the
	// event loop once more delivers every one of them.
	r.RunEventLoop()
	r.winterSockMgr.mu.Lock()
	left := len(r.winterSockMgr.sockets)
	r.winterSockMgr.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d socket entries left in the manager", left)
	}
}

func TestSocketsEOFBeforeFirstRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		// The data and the FIN go out before the client reads anything.
		if _, err := c.Write([]byte("abcdef")); err != nil {
			return
		}
		if tc, ok := c.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
		io.Copy(io.Discard, c)
	}()
	r := newSocketsRuntime(t)
	result := evalAsyncJSON(t, r, `(async function() {
		var connect = require('ramune:sockets').connect;
		var s = connect(`+strconv.Quote(ln.Addr().String())+`);
		await s.opened;
		// Give the FIN time to arrive before the first read, so the eof
		// event comes while nothing has disturbed the readable yet. The
		// ordering only decides which close path the test exercises; both
		// must resolve closed.
		await new Promise(function(res) { setTimeout(res, 200); });
		var rd = s.readable.getReader();
		var got = '';
		var dec = new TextDecoder();
		for (;;) {
			var part = await rd.read();
			if (part.done) break;
			got += dec.decode(part.value, {stream: true});
		}
		var closedRace = await Promise.race([
			s.closed.then(function() { return 'closed'; }, function(e) { return 'rejected'; }),
			new Promise(function(res) { setTimeout(function() { res('timeout'); }, 500); })
		]);
		return JSON.stringify({ got: got, closedRace: closedRace });
	})()`)
	if result["got"] != "abcdef" {
		t.Fatalf("read %q, want abcdef", result["got"])
	}
	if result["closedRace"] != "closed" {
		t.Fatalf("closed did not resolve after the end was read: %#v", result)
	}
}

//go:build darwin || linux

package ramune

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func runNetBackendScript(t *testing.T, script string, opts ...Option) string {
	t.Helper()
	out, err := runNetBackendScriptFor(t, script, 0, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// runNetBackendScriptFor runs script until its event loop ends, failing
// when that takes longer than limit (if it is not 0).
func runNetBackendScriptFor(t *testing.T, script string, limit time.Duration, opts ...Option) (string, error) {
	t.Helper()
	var stdout syncBuffer
	r, err := New(append([]Option{NodeCompat(), WithStdout(&stdout), WithStderr(io.Discard)}, opts...)...)
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(script); err != nil {
		return "", fmt.Errorf("exec: %v", err)
	}
	if limit == 0 {
		if err := r.RunEventLoop(); err != nil {
			return "", fmt.Errorf("event loop: %v", err)
		}
		return stdout.String(), nil
	}
	done := make(chan error, 1)
	go func() { done <- r.RunEventLoop() }()
	select {
	case err := <-done:
		if err != nil {
			return "", fmt.Errorf("event loop: %v", err)
		}
		return stdout.String(), nil
	case <-time.After(limit):
		return "", fmt.Errorf("the event loop still runs after %v; output %q", limit, stdout.String())
	}
}

// syncBuffer is a bytes.Buffer that a test may read while the runtime
// writes it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// goPeer is a TCP server of the test's that writes hi to each connection
// and keeps them open until the test ends.
func goPeer(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			c.Write([]byte("hi"))
		}
	}()
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return l.Addr().(*net.TCPAddr).Port
}

// A handle keeps the event loop running as libuv's do: a socket that does
// not read and has nothing to write does not, nor does an unreferenced
// server or reading socket; a referenced reading socket does.
func TestNodeNetBackendInactiveHandlesLetLoopEnd(t *testing.T) {
	port := strconv.Itoa(goPeer(t))
	for _, tc := range []struct {
		name, script string
		ends         bool
	}{
		{"paused", `
const c = require('net').connect(` + port + `, '127.0.0.1', () => { c.pause(); console.log('connected'); });`, true},
		{"unref server", `
const server = require('net').createServer();
server.listen(0, '127.0.0.1', () => { server.unref(); console.log('connected'); });`, true},
		{"unref reading", `
const c = require('net').connect(` + port + `, '127.0.0.1', () => { c.unref(); console.log('connected'); });
c.on('data', () => {});`, true},
		{"reading", `
const c = require('net').connect(` + port + `, '127.0.0.1', () => console.log('connected'));
c.on('data', () => {});`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runNetBackendScriptFor(t, tc.script, 2*time.Second)
			if tc.ends {
				if err != nil {
					t.Fatal(err)
				}
				if out != "connected\n" {
					t.Fatalf("output %q", out)
				}
			} else if err == nil {
				t.Fatalf("the event loop ended with a reading socket; output %q", out)
			}
		})
	}
}

// The network permission denies bind by throwing, and connect by the
// socket's error, as Node's permission model does, with the runtime's
// message. A listen without a host binds at once; one with a host binds
// after its lookup, so its exception is uncaught.
func TestNodeNetBackendPermissionDenied(t *testing.T) {
	port := strconv.Itoa(goPeer(t))
	perms := AllPermissions()
	perms.Net = PermDenied
	out := runNetBackendScript(t, `
const net = require('net');
const show = (e) => console.log(JSON.stringify([e.code, e.permission, e.resource, e.message]));
process.on('uncaughtException', (e) => { console.log('uncaught'); show(e); });
try { net.createServer().listen(0); console.log('listened'); } catch (e) { show(e); }
try { net.createServer().listen('/tmp/ramune-denied.sock'); console.log('listened'); } catch (e) { show(e); }
try { net.createServer().listen(0, '127.0.0.1'); console.log('listening with a host'); } catch (e) { show(e); }
const c = net.connect(`+port+`, '127.0.0.1');
c.on('error', (e) => { console.log(JSON.stringify([e.code, e.syscall, e.address, e.port === `+port+`, e.errno.code, e.errno.resource, e.message])); });
c.on('close', (h) => console.log('close ' + h));
`, WithPermissions(perms))
	want := `["ERR_ACCESS_DENIED","Net","","PermissionDenied: network access to '[::]:0'. Use --allow-net to grant"]
["ERR_ACCESS_DENIED","Net","/tmp/ramune-denied.sock","PermissionDenied: network access to '/tmp/ramune-denied.sock'. Use --allow-net to grant"]
listening with a host
uncaught
["ERR_ACCESS_DENIED","Net","","PermissionDenied: network access to '127.0.0.1:0'. Use --allow-net to grant"]
["ERR_ACCESS_DENIED","connect","127.0.0.1",true,"ERR_ACCESS_DENIED","127.0.0.1","connect ERR_ACCESS_DENIED PermissionDenied: network access to '127.0.0.1:` + port + `'. Use --allow-net to grant"]
close true
`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// A pipe's name may fill sun_path, which holds no NUL then, as libuv's
// uv_pipe_bind2 and uv_pipe_connect2 allow; one byte more is EINVAL.
func TestNodeNetBackendFullLengthPipeName(t *testing.T) {
	dir, err := os.MkdirTemp("", "rn-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	size := len(unix.RawSockaddrUnix{}.Path)
	name := dir + "/" + strings.Repeat("p", size-len(dir)-1)
	if len(name) != size {
		t.Skipf("the temporary directory's name is too long: %s", dir)
	}
	out := runNetBackendScript(t, `
const net = require('net');
const name = `+strconv.Quote(name)+`;
const server = net.createServer((s) => s.end('ok ' + (server.address() === name)));
server.listen(name, () => {
  const c = net.connect(name);
  c.setEncoding('utf8');
  c.on('data', (d) => console.log(d));
  c.on('close', () => server.close(() => {
    const long = net.createServer();
    long.on('error', (e) => console.log(e.code + ' ' + e.syscall));
    long.listen(name + 'x');
  }));
});
`)
	if out != "ok true\nEINVAL listen\n" {
		t.Fatalf("output %q", out)
	}
}

func TestNodeNetBackendWriteQueueAndShutdown(t *testing.T) {
	out := runNetBackendScript(t, `
const net = require('net');
const chunkCount = 32, chunkSize = 32768;
const chunks = [];
let expected = 5381;
for (let c = 0; c < chunkCount; c++) {
  const b = Buffer.alloc(chunkSize);
  for (let i = 0; i < b.length; i++) b[i] = (c * 31 + i) & 255;
  for (let i = 0; i < b.length; i++) expected = ((expected * 33) + b[i]) >>> 0;
  chunks.push(b);
}
const server = net.createServer((s) => {
  s.pause();
  setTimeout(() => s.resume(), 30);
  s.on('data', (d) => s.write(d));
});
server.listen(0, '127.0.0.1', () => {
  const c = net.connect(server.address().port, '127.0.0.1');
  const bufs = [];
  c.on('connect', () => {
    for (const b of chunks) c.write(b);
    c.end();
  });
  c.on('data', (d) => bufs.push(Buffer.from(d)));
  c.on('end', () => {
    const all = Buffer.concat(bufs);
    let actual = 5381;
    for (let i = 0; i < all.length; i++) actual = ((actual * 33) + all[i]) >>> 0;
    console.log(JSON.stringify({ length: all.length, actual, expected, bytesWritten: c.bytesWritten }));
    server.close(() => {});
  });
  c.on('error', (e) => console.log('error ' + e.code));
});
`)
	if !strings.Contains(out, `"length":1048576`) || !strings.Contains(out, `"bytesWritten":1048576`) {
		t.Fatalf("large echo did not complete in order: %s", out)
	}
	line := strings.TrimSpace(out)
	var result struct {
		Actual   uint32 `json:"actual"`
		Expected uint32 `json:"expected"`
	}
	if err := json.Unmarshal([]byte(line), &result); err != nil {
		t.Fatalf("result is not JSON: %v: %q", err, line)
	}
	if result.Actual != result.Expected {
		t.Fatalf("write queue reordered bytes: actual %x, expected %x", result.Actual, result.Expected)
	}
}

func closedTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// A connect the peer refuses ends with ECONNREFUSED however soon its status
// is read. The status is the socket's error once the socket is writable, as
// libuv's POLLOUT watcher reads it; on macOS getpeername fails with EINVAL,
// not ENOTCONN, once a refused socket is torn down, so it cannot tell a
// connect in progress from one that ended.
func TestNodeNetConnectStatusRefused(t *testing.T) {
	sa := &unix.SockaddrInet4{Port: closedTCPPort(t), Addr: [4]byte{127, 0, 0, 1}}
	for i := 0; i < 1000; i++ {
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.SetNonblock(fd, true); err != nil {
			unix.Close(fd)
			t.Fatal(err)
		}
		status := int64(0)
		switch err := unix.Connect(fd, sa); err {
		case unix.ECONNREFUSED:
			status = -int64(unix.ECONNREFUSED)
		case unix.EINPROGRESS:
			for {
				s, pending := nodeNetConnectStatus(fd)
				if !pending {
					status = s
					break
				}
				if _, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}, 5000); err != nil && err != unix.EINTR {
					unix.Close(fd)
					t.Fatal(err)
				}
			}
		default:
			unix.Close(fd)
			t.Fatalf("connect %d: %v", i, err)
		}
		unix.Close(fd)
		if status != -int64(unix.ECONNREFUSED) {
			t.Fatalf("connect %d ended with %d, want ECONNREFUSED (%d)", i, status, -int64(unix.ECONNREFUSED))
		}
	}
}

func TestNodeNetBackendConnectErrorAndReadStop(t *testing.T) {
	out := runNetBackendScript(t, `
const net = require('net');
const refused = net.connect(`+strconv.Itoa(closedTCPPort(t))+`, '127.0.0.1');
refused.on('error', (e) => {
  console.log('refused ' + e.code + ' ' + e.syscall);
  const server = net.createServer((s) => { s.write('abc'); });
  server.listen(0, '127.0.0.1', () => {
    const c = net.connect(server.address().port, '127.0.0.1');
    let data = '';
    c.setEncoding('utf8');
    c.on('connect', () => {
      c.pause();
      setTimeout(() => {
        console.log('paused ' + data.length);
        c.resume();
      }, 30);
    });
    c.on('data', (d) => {
      data += d;
      c.destroy();
      server.close(() => console.log('resumed ' + data));
    });
  });
});
`)
	if !strings.Contains(out, "refused ECONNREFUSED connect") {
		t.Fatalf("connect error mismatch: %q", out)
	}
	if !strings.Contains(out, "paused 0") || !strings.Contains(out, "resumed abc") {
		t.Fatalf("readStop/readStart mismatch: %q", out)
	}
}

func TestNodeNetBackendRuntimeCloseWithOpenHandles(t *testing.T) {
	r, err := New(NodeCompat(), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	if err := r.Exec(`
const net = require('net');
const server = net.createServer((s) => {});
server.listen(0, '127.0.0.1', () => {
  net.connect(server.address().port, '127.0.0.1');
});
`); err != nil {
		_ = r.Close()
		t.Fatalf("exec: %v", err)
	}
	done := make(chan struct{})
	go func() {
		r.RunEventLoopFor(20 * time.Millisecond)
		_ = r.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Runtime.Close hung with open net handles")
	}
}

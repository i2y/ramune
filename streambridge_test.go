package ramune

import (
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// bigBodyServer answers each request with a body of size bytes, written in
// 64 KiB pieces, and counts the bytes the connection took.
func bigBodyServer(t *testing.T, size int, written *atomic.Int64) string {
	t.Helper()
	return rawFetchServer(t, func(c *net.TCPConn) {
		c.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err := fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n", size); err != nil {
			return
		}
		piece := make([]byte, 64<<10)
		for sent := 0; sent < size; sent += len(piece) {
			n, err := c.Write(piece[:min(len(piece), size-sent)])
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	})
}

// TestFetchBodyBackpressure checks that a response body is read as the
// script reads it: while the script reads nothing, the server cannot send
// much more than the read-ahead and the sockets' buffers hold.
func TestFetchBodyBackpressure(t *testing.T) {
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	const size = 64 << 20
	var written, whilePaused atomic.Int64
	url := bigBodyServer(t, size, &written)
	if err := r.RegisterFunc("__testMark", func([]any) (any, error) {
		whilePaused.Store(written.Load())
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		var response = await fetch(%q);
		var reader = response.body.getReader();
		var total = (await reader.read()).value.byteLength;
		await new Promise(function(resolve) { setTimeout(resolve, 300); });
		__testMark();
		for (;;) {
			var result = await reader.read();
			if (result.done) return total;
			total += result.value.byteLength;
		}
	})()`, url))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if total, err := v.Float64(); err != nil || total != size {
		t.Errorf("read %v bytes (%v), want %d", total, err, size)
	}
	if paused := whilePaused.Load(); paused > size/2 {
		t.Errorf("the server sent %d bytes while the script read none, want far fewer than %d", paused, size)
	}
}

// TestFetchUnreadBodyEndsEventLoop checks that a body nobody reads does not
// keep the event loop running, as in Node. The response stays reachable, so
// that collecting it does not end the body either.
func TestFetchUnreadBodyEndsEventLoop(t *testing.T) {
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	var written atomic.Int64
	url := bigBodyServer(t, 64<<20, &written)
	if err := r.Exec(fmt.Sprintf(`fetch(%q).then(function(response) { globalThis.__response = response; globalThis.__status = response.status; })`, url)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := r.RunEventLoopFor(20 * time.Second); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("the event loop ran %v with the body unread", elapsed)
	}
	status, err := r.Eval("globalThis.__status")
	if err != nil {
		t.Fatal(err)
	}
	defer status.Close()
	if got, err := status.Float64(); err != nil || got != 200 {
		t.Errorf("status %v (%v)", got, err)
	}
}

// TestFetchBodyBYOB checks that a response body is a byte stream: a BYOB
// reader reads it into the script's buffers.
func TestFetchBodyBYOB(t *testing.T) {
	r, err := New(WithFetch())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	body := strings.Repeat("0123456789", 10000)
	url := rawFetchServer(t, func(c *net.TCPConn) {
		fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	})
	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		var reader = (await fetch(%q)).body.getReader({ mode: 'byob' });
		var text = '', reads = 0, buffer = new ArrayBuffer(1000);
		for (;;) {
			var result = await reader.read(new Uint8Array(buffer));
			if (result.done) break;
			reads++;
			text += String.fromCharCode.apply(null, result.value);
			buffer = result.value.buffer;
		}
		return JSON.stringify([text.length, text === %q, reads >= 100]);
	})()`, url, body))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got, _ := v.GoString(); got != fmt.Sprintf("[%d,true,true]", len(body)) {
		t.Errorf("got %s", got)
	}
}

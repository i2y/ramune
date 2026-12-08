package ramune_test

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

var binaryIOPayload = []byte{0x00, 0x41, 0x80, 0xff, 0xc2, 0x42, 0xfe}

func binaryIOCSV() string {
	return "0,65,128,255,194,66,254"
}

func binaryIOQuoted(path string) string {
	return strconv.Quote(path)
}

func evalBinaryIO(t *testing.T, r *ramune.Runtime, source string) string {
	t.Helper()
	v, err := r.EvalAsync(source)
	if err != nil {
		t.Fatalf("eval async: %v", err)
	}
	defer v.Close()
	return v.String()
}

func TestBinaryIOFSReadFileCallback(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "small.bin")
	if err := os.WriteFile(path, binaryIOPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			require('fs').readFile(%s, function(err, data) {
				if (err) { reject(err); return; }
				resolve(Array.prototype.join.call(data, ','));
			});
		})
	`, binaryIOQuoted(path)))
	if got != binaryIOCSV() {
		t.Fatalf("callback readFile bytes: got %q, want %q", got, binaryIOCSV())
	}
}

func TestBinaryIOFSReadFilePromiseLarge(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "large.bin")
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte((i*31 + 7) & 0xff)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := 0
	for i, b := range data {
		sum = (sum + (i+1)*int(b)) % 1000000007
	}
	want := fmt.Sprintf("%d:%d", len(data), sum)
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		require('fs').promises.readFile(%s).then(function(data) {
			var h = 0;
			for (var i = 0; i < data.length; i++) {
				h = (h + (i + 1) * data[i]) %% 1000000007;
			}
			return data.length + ':' + h;
		})
	`, binaryIOQuoted(path)))
	if got != want {
		t.Fatalf("promise readFile 1 MiB digest: got %q, want %q", got, want)
	}
}

func TestBinaryIOFSWriteFilePromise(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "written.bin")
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		require('fs').promises.writeFile(%s, Buffer.from([0,65,128,255,194,66,254])).then(function() { return 'done'; })
	`, binaryIOQuoted(path)))
	if got != "done" {
		t.Fatalf("writeFile promise: got %q", got)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(written) != string(binaryIOPayload) {
		t.Fatalf("written bytes: got %v, want %v", written, binaryIOPayload)
	}
}

func TestBinaryIOSpawnSync(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	got := evalBinaryIO(t, r, `
		(function() {
			var cp = require('child_process');
			var print = cp.spawnSync('sh', ['-c', "printf '\\000A\\200\\377\\302B\\376'"]);
			var echo = cp.spawnSync('cat', [], { input: Buffer.from([0,65,128,255,194,66,254]) });
			function csv(b) { return Array.prototype.join.call(b, ','); }
			return csv(print.stdout) + '|' + csv(echo.stdout) + '|' + (typeof print.stdout.trim) + '|' + (Buffer.isBuffer(print.stdout) && Buffer.isBuffer(print.stderr));
		})()
	`)
	want := binaryIOCSV() + "|" + binaryIOCSV() + "|undefined|true"
	if got != want {
		t.Fatalf("spawnSync binary result: got %q, want %q", got, want)
	}
}

func TestBinaryIOSpawnSyncStderr(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	got := evalBinaryIO(t, r, `
		(function() {
			var result = require('child_process').spawnSync('sh', ['-c', "printf '\\000A\\200\\377\\302B\\376' 1>&2"]);
			return Array.prototype.join.call(result.stderr, ',');
		})()
	`)
	if got != binaryIOCSV() {
		t.Fatalf("spawnSync stderr bytes: got %q, want %q", got, binaryIOCSV())
	}
}

func TestBinaryIOAsyncSpawn(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	got := evalBinaryIO(t, r, `
		new Promise(function(resolve, reject) {
			var child = require('child_process').spawn('cat', []);
			var chunks = [];
			child.stdout.on('data', function(chunk) { chunks.push(chunk); });
			child.on('error', reject);
			child.on('close', function() {
				resolve(Array.prototype.join.call(Buffer.concat(chunks), ','));
			});
			child.stdin.write(Buffer.from([0,65,128,255,194,66,254]));
			child.stdin.end();
		})
	`)
	if got != binaryIOCSV() {
		t.Fatalf("async spawn round trip: got %q, want %q", got, binaryIOCSV())
	}
}

func TestBinaryIONetSocketRoundTrip(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		defer conn.Close()
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err == nil {
			_, err = conn.Write(buf[:n])
		}
		acceptErr <- err
	}()

	r := newNodeCompatOrSkip(t)
	defer r.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			var client = require('net').createConnection(%d, '127.0.0.1', function() {
				client.write(Buffer.from([0,65,128,255,194,66,254]));
			});
			var chunks = [];
			client.on('data', function(chunk) {
				chunks.push(chunk);
				resolve(Array.prototype.join.call(Buffer.concat(chunks), ','));
				client.destroy();
			});
			client.on('error', reject);
		})
	`, port))
	if got != binaryIOCSV() {
		t.Fatalf("net round trip: got %q, want %q", got, binaryIOCSV())
	}
	if err := <-acceptErr; err != nil {
		t.Fatalf("echo server: %v", err)
	}
}

// The server listens on 127.0.0.1, the address the client dials. Listening
// on the unspecified address, as listen(0) does, can share the port with
// another process's listener on 127.0.0.1, which then takes the
// connections.
func TestBinaryIOHTTPServerRoundTrip(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	err := r.Exec(`
		var http = require('http');
		var server = http.createServer(function(req, res) {
			var chunks = [];
			req.on('data', function(c) { chunks.push(c); });
			req.on('end', function() {
				res.write(Buffer.concat(chunks));
				res.end();
			});
		});
		var listening = new Promise(function(resolve) {
			server.listen(0, '127.0.0.1', function() { resolve(server.address().port); });
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := r.EvalAsync(`listening`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	portF, _ := v.Float64()
	done := make(chan error, 1)
	go func() { done <- r.RunEventLoopFor(3 * time.Second) }()
	time.Sleep(100 * time.Millisecond)
	resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/", int(portF)), "application/octet-stream", bytes.NewReader(binaryIOPayload))
	if err != nil {
		t.Fatalf("HTTP request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	r.Exec("server.close()")
	<-done
	if string(body) != string(binaryIOPayload) {
		t.Fatalf("HTTP server round trip: got %v, want %v", body, binaryIOPayload)
	}
}

func TestBinaryIOHTTPClientRoundTrip(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		w.Write(body)
	}))
	defer server.Close()
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		new Promise(function(resolve, reject) {
			var req = require('http').request(%q, { method: 'POST' }, function(res) {
				var chunks = [];
				res.on('data', function(c) { chunks.push(c); });
				res.on('end', function() { resolve(Array.prototype.join.call(Buffer.concat(chunks), ',')); });
			});
			req.on('error', reject);
			req.write(Buffer.from([0,65,128,255,194,66,254]));
			req.end();
		})
	`, server.URL))
	if got != binaryIOCSV() {
		t.Fatalf("HTTP client round trip: got %q, want %q", got, binaryIOCSV())
	}
}

func TestBinaryIOBunFileAndWrite(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "bun.bin")
	got := evalBinaryIO(t, r, fmt.Sprintf(`
		Bun.write(%s, new Uint8Array([0,65,128,255,194,66,254])).then(function() {
			return Bun.file(%s).bytes();
		}).then(function(bytes) {
			return Array.prototype.join.call(bytes, ',');
		})
	`, binaryIOQuoted(path), binaryIOQuoted(path)))
	if got != binaryIOCSV() {
		t.Fatalf("Bun file round trip: got %q, want %q", got, binaryIOCSV())
	}
}

func TestBinaryIOReadableLateEndListener(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	got := evalBinaryIO(t, r, `
		new Promise(function(resolve) {
			var Readable = require('stream').Readable;
			var s = new Readable();
			s.push('x');
			s.push(null);
			setTimeout(function() {
				var order = [];
				s.on('data', function() { order.push('data'); });
				s.on('end', function() {
					order.push('end');
					resolve(order.join(','));
				});
				s.resume();
			}, 10);
		})
	`)
	if got != "data,end" {
		t.Fatalf("late end listener order: got %q", got)
	}
}

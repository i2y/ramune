//go:build darwin || linux

package ramune_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/i2y/ramune"
)

// fdOf is f's descriptor, which stays in the mode it is in.
func fdOf(t *testing.T, f *os.File) int {
	t.Helper()
	rc, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	fd := -1
	rc.Control(func(s uintptr) { fd = int(s) })
	return fd
}

// withStdin makes f the process's standard input for the test.
func withStdin(t *testing.T, f *os.File) {
	t.Helper()
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old })
}

// runStdinProgram runs main.js with RunFile in a NodeCompat Runtime and
// returns the value of expr afterwards.
func runStdinProgram(t *testing.T, source, expr string) string {
	t.Helper()
	probe := newOrSkip(t)
	if err := probe.Close(); err != nil {
		t.Fatalf("closing availability probe: %v", err)
	}
	var stderr bytes.Buffer
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{"main.js": source})
	errc := make(chan error, 1)
	go func() { errc <- ramune.RunFile(rt, filepath.Join(dir, "main.js"), ramune.RunFileOptions{}) }()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("RunFile: %v (stderr %q)", err, stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the program did not end (stderr %q)", stderr.String())
	}
	return evalRunFileString(t, rt, expr)
}

// A pipe on standard input is a Socket that reads it to its end, as Node's
// getStdin makes it.
func TestStdinPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	withStdin(t, r)
	go func() {
		w.Write([]byte("hello\n"))
		time.Sleep(50 * time.Millisecond)
		w.Write([]byte("world\n"))
		w.Close()
	}()
	got := runStdinProgram(t, `globalThis.__log = [];
const s = process.stdin;
__log.push(s.constructor.name, s.fd, s.isTTY, s.writable, s.readableHighWaterMark);
let text = '';
s.setEncoding('utf8');
s.on('data', (d) => { text += d; });
s.on('end', () => __log.push('end', JSON.stringify(text)));
s.on('close', (hadError) => __log.push('close', hadError));
`, "__log.join()")
	want := "Socket," + strconv.Itoa(fdOf(t, r)) + `,,false,65536,end,"hello\nworld\n",close,false`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// readline reads lines from standard input, and the program ends at its end.
func TestStdinReadline(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	withStdin(t, r)
	go func() {
		w.Write([]byte("one\ntwo\r\nthree"))
		w.Close()
	}()
	got := runStdinProgram(t, `globalThis.__lines = [];
const rl = require('readline').createInterface({ input: process.stdin });
rl.on('line', (line) => __lines.push(line));
rl.on('close', () => __lines.push('closed'));
`, "JSON.stringify(__lines)")
	if want := `["one","two","three","closed"]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// Destroying standard input's stream closes its handle, so the program ends
// while the writer still has the pipe open.
func TestStdinDestroyEndsProgram(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	withStdin(t, r)
	w.Write([]byte("first"))
	got := runStdinProgram(t, `globalThis.__log = [];
process.stdin.once('data', (d) => {
	__log.push(String(d));
	process.stdin.destroy();
});
process.stdin.on('close', () => __log.push('close'));
`, "__log.join()")
	if want := "first,close"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A regular file on standard input is read by an fs.ReadStream.
func TestStdinFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "in.txt")
	if err := os.WriteFile(path, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	withStdin(t, f)
	got := runStdinProgram(t, `globalThis.__log = [];
const s = process.stdin;
__log.push(s.constructor.name, s.fd);
let text = '';
s.on('data', (d) => { text += d; });
s.on('end', () => __log.push(text));
`, "__log.join()")
	if want := "ReadStream," + strconv.Itoa(fdOf(t, f)) + ",from a file"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// tty.ReadStream takes terminals only, and tty.isatty integers only.
func TestTTYReadStreamRejectsFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := runStdinProgram(t, `const fs = require('fs'), tty = require('tty');
const fd = fs.openSync(`+"`"+path+"`"+`, 'r');
globalThis.__log = [tty.isatty(fd), tty.isatty(-1), tty.isatty(1.5)];
try { new tty.ReadStream(fd); } catch (e) { __log.push(e.code, e.info.code, e.info.syscall, e.message); }
try { new tty.ReadStream(-1); } catch (e) { __log.push(e.code); }
fs.closeSync(fd);
`, "JSON.stringify(__log)")
	want := `[false,false,false,"ERR_TTY_INIT_FAILED","EINVAL","uv_tty_init","TTY initialization failed: uv_tty_init returned EINVAL (invalid argument)","ERR_INVALID_FD"]`
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

// termiosOf returns the terminal attributes of f.
func termiosOf(t *testing.T, f *os.File) unix.Termios {
	t.Helper()
	var attrs *unix.Termios
	rc, err := f.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var ioErr error
	rc.Control(func(fd uintptr) { attrs, ioErr = unix.IoctlGetTermios(int(fd), getTermiosReq) })
	if ioErr != nil {
		t.Fatalf("tcgetattr: %v", ioErr)
	}
	return *attrs
}

// waitFor polls cond until it holds, for up to five seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// readTTY reads what the terminal name has for its readers, through a
// description of its own, for up to two seconds.
func readTTY(t *testing.T, name string) string {
	t.Helper()
	fd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	f.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 100)
	n, err := f.Read(buf)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(buf[:n])
}

// A terminal on standard input is a tty.ReadStream: setRawMode sets libuv's
// raw mode and back, and a paused stream stops reading, so what is typed
// afterwards stays in the terminal for its other readers (a child process
// that inherits it, say). The handle's close gives the terminal back the
// mode it had.
func TestStdinTTY(t *testing.T) {
	master, slave, name := openPTY(t)
	defer master.Close()
	defer slave.Close()
	// The terminal's output drains as a terminal emulator reads it: the
	// modes are set once the output has drained (TCSADRAIN).
	go io.Copy(io.Discard, master)
	withStdin(t, slave)
	before := termiosOf(t, slave)

	probe := newOrSkip(t)
	probe.Close()
	var stderr bytes.Buffer
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithStderr(&stderr))
	if err != nil {
		t.Fatalf("ramune.New: %v", err)
	}
	defer rt.Close()
	dir := writeRunFileFixtures(t, map[string]string{"main.js": `globalThis.__log = [];
const s = process.stdin;
__log.push(s.constructor.name, s.isTTY, s.isRaw, s.rawMode, s.readableHighWaterMark);
s.setRawMode(true);
__log.push(s.isRaw, s.rawMode);
s.once('data', (d) => {
	__log.push(JSON.stringify(String(d)));
	s.setRawMode(false);
	__log.push(s.isRaw, s.rawMode);
	s.pause();
});
`})
	errc := make(chan error, 1)
	go func() { errc <- ramune.RunFile(rt, filepath.Join(dir, "main.js"), ramune.RunFileOptions{}) }()

	var raw unix.Termios
	waitFor(t, "raw mode", func() bool {
		select {
		case err := <-errc:
			t.Fatalf("the program ended: %v (stderr %q)", err, stderr.String())
		default:
		}
		raw = termiosOf(t, slave)
		return raw.Lflag&unix.ICANON == 0
	})
	if raw.Lflag&(unix.ECHO|unix.ISIG|unix.IEXTEN) != 0 || raw.Iflag&(unix.ICRNL|unix.IXON) != 0 || raw.Cc[unix.VMIN] != 1 || raw.Cc[unix.VTIME] != 0 {
		t.Errorf("raw mode attributes: lflag %#x iflag %#x vmin %d vtime %d", raw.Lflag, raw.Iflag, raw.Cc[unix.VMIN], raw.Cc[unix.VTIME])
	}
	if raw.Oflag&unix.OPOST == 0 {
		t.Errorf("raw mode turned off output processing (oflag %#x): libuv's raw mode keeps it", raw.Oflag)
	}
	master.Write([]byte("k"))
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("RunFile: %v (stderr %q)", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the program did not end after pause (stderr %q)", stderr.String())
	}
	if got, want := evalRunFileString(t, rt, "__log.join()"), `ReadStream,true,false,false,0,true,raw,"k",false,false`; got != want {
		t.Errorf("log %q, want %q", got, want)
	}
	if after := termiosOf(t, slave); after != before {
		t.Errorf("setRawMode(false) left the attributes %+v, want %+v", after, before)
	}
	master.Write([]byte("typed later\n"))
	if got := readTTY(t, name); got != "typed later\n" {
		t.Errorf("the terminal's other readers got %q", got)
	}

	// A mode the program leaves set lasts until the handle closes.
	if err := rt.Exec(`process.stdin.setRawMode('io');`); err != nil {
		t.Fatal(err)
	}
	if io := termiosOf(t, slave); io.Oflag&unix.OPOST != 0 || io.Lflag&unix.ICANON != 0 {
		t.Errorf("io mode attributes: oflag %#x lflag %#x", io.Oflag, io.Lflag)
	}
	rt.Close()
	if after := termiosOf(t, slave); after != before {
		t.Errorf("closing the Runtime left the attributes %+v, want %+v", after, before)
	}
}

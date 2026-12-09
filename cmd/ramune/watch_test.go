package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// buildTestCLI builds the ramune command once for the subprocess tests.
func buildTestCLI(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, ".cache", "bin", "ramune-watchtest")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/ramune")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false", "GOPROXY=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building ramune: %v\n%s", err, out)
	}
	return bin
}

// ramune run --watch starts watching when the program starts: a server,
// which never finishes, restarts when a file of its directory changes, and
// the new code answers on the same port.
func TestRunWatchRestartsServer(t *testing.T) {
	bin := buildTestCLI(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	dir := t.TempDir()
	entry := filepath.Join(dir, "server.js")
	writeServer := func(version string) {
		src := fmt.Sprintf(`
Ramune.serve({
	port: %d,
	hostname: "127.0.0.1",
	fetch(req) { return new Response(%q); }
});
`, port, version)
		if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeServer("version-one")

	cmd := exec.Command(bin, "run", "--watch", entry)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		// SIGTERM, not Kill: the watcher forwards it to the child, so no
		// server process outlives the test holding the port.
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitForHTTPServer(t, base+"/")

	if body := mustGet(t, base+"/"); body != "version-one" {
		t.Fatalf("before change: body %q, want %q", body, "version-one")
	}

	writeServer("version-two")

	// The new code answers on the same port once the restart lands.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/")
		if err == nil {
			bodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if string(bodyBytes) == "version-two" {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("server did not restart with the new code")
}

// A program that ends itself with process.exit does not end the watcher:
// the watcher reports the failure and restarts it on the next change, as
// Node's watch mode does.
func TestRunWatchRestartsAfterProcessExit(t *testing.T) {
	bin := buildTestCLI(t)

	dir := t.TempDir()
	entry := filepath.Join(dir, "exiter.js")
	writeProg := func(tag string) {
		src := fmt.Sprintf("console.log(%q);\nprocess.exit(3);\n", tag)
		if err := os.WriteFile(entry, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeProg("run-one")

	cmd := exec.Command(bin, "run", "--watch", entry)
	outFile := filepath.Join(dir, "watch.out")
	out, err := os.Create(outFile)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
	}()

	readOut := func() string {
		data, _ := os.ReadFile(outFile)
		return string(data)
	}
	waitFor := func(what string, timeout time.Duration) bool {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if strings.Contains(readOut(), what) {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}

	if !waitFor("Failed running", 10*time.Second) {
		t.Fatalf("no Failed running line; output:\n%s", readOut())
	}

	writeProg("run-two")

	// The restart runs the new code: its output and a second failure line.
	if !waitFor("run-two", 10*time.Second) {
		t.Fatalf("program did not restart after the change; output:\n%s", readOut())
	}
	if !strings.Contains(readOut(), "Restarting '") {
		t.Errorf("no Restarting line; output:\n%s", readOut())
	}
}

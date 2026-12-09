//go:build unix

package ramune_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// userCPUSeconds reads the process's user CPU time, as Getrusage reports
// it on darwin and linux.
func userCPUSeconds(t *testing.T) float64 {
	t.Helper()
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Skipf("getrusage: %v", err)
	}
	return float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6
}

// A handler awaiting a slow upstream's response waits for I/O, not for a
// timer: the wait must not spin a core. The user CPU the process burns
// across such a request stays far below the wall time the request takes.
func TestServeAwaitDoesNotSpinCPU(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, "slow-ok")
	}))
	defer upstream.Close()

	testCPU := func(t *testing.T, start func(port int) (stop func())) {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		ln.Close()

		stop := start(port)
		defer stop()

		client := &http.Client{Timeout: 10 * time.Second}
		base := fmt.Sprintf("http://127.0.0.1:%d", port)
		deadline := time.Now().Add(10 * time.Second)
		up := false
		for time.Now().Before(deadline) {
			if resp, err := client.Get(base + "/"); err == nil {
				resp.Body.Close()
				up = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !up {
			t.Fatal("server never came up")
		}

		before := userCPUSeconds(t)
		wallStart := time.Now()
		resp, err := client.Get(base + "/")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		wall := time.Since(wallStart)
		used := userCPUSeconds(t) - before

		if string(body) != "slow-ok" {
			t.Fatalf("body %q, want %q", body, "slow-ok")
		}
		// The request takes the upstream's 300 ms in wall time; a spinning
		// wait would burn about one core, the whole wall time, in user CPU.
		if limit := wall.Seconds() / 3; used > limit {
			t.Errorf("user CPU %.3fs over %.3fs wall (limit %.3fs): the wait spins", used, wall.Seconds(), limit)
		}
	}

	t.Run("single runtime", func(t *testing.T) {
		r := newNodeCompatOrSkip(t)
		defer r.Close()
		testCPU(t, func(port int) func() {
			// The server starts before the event loop: a loop started with
			// no work pending would exit at once.
			script := fmt.Sprintf(`
				globalThis.__cpuServer = Ramune.serve({
					hostname: "127.0.0.1",
					port: %d,
					fetch: async function(req) {
						var upstream = await fetch(%q);
						return new Response(await upstream.text());
					}
				});
			`, port, upstream.URL)
			if err := r.Exec(script); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- r.RunEventLoop() }()
			return func() {
				r.Exec(`__cpuServer.stop()`)
				<-done
			}
		})
	})

	t.Run("pool", func(t *testing.T) {
		testCPU(t, func(port int) func() {
			pool, err := ramune.NewPool(2, ramune.NodeCompat())
			if err != nil {
				t.Skipf("engine not available: %v", err)
			}
			handler := fmt.Sprintf(`
			globalThis.__poolHandle = function(req) {
				return (async function() {
					var upstream = await fetch(%q);
					return new Response(await upstream.text());
				})();
			};
			`, upstream.URL)
			serveErr := make(chan error, 1)
			go func() {
				serveErr <- pool.ListenAndServe(fmt.Sprintf("127.0.0.1:%d", port), handler)
			}()
			return func() {
				pool.StopHTTP()
				pool.Close()
				<-serveErr
			}
		})
	})
}

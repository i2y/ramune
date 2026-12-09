//go:build jsc

package ramune

import (
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// gcIntervalScript defines leaveGarbage, which registers objects with a
// FinalizationRegistry and drops them: a collection after it calls
// __frNotify.
const gcIntervalScript = `
	const gcRegistry = new FinalizationRegistry(() => __frNotify());
	function leaveGarbage() {
		for (let i = 0; i < 100; i++) gcRegistry.register({ i }, i);
	}
`

// notifyFunc returns a GoFunc for __frNotify and the channel it signals.
func notifyFunc() (GoFunc, chan struct{}) {
	notified := make(chan struct{}, 1)
	return func(args []any) (any, error) {
		select {
		case notified <- struct{}{}:
		default:
		}
		return nil, nil
	}, notified
}

// awaitCollection waits for the collection GCInterval asks for: well within
// the time the Runtime would have to be idle to collect on its own.
func awaitCollection(t *testing.T, notified <-chan struct{}) {
	t.Helper()
	select {
	case <-notified:
	case <-time.After(idleCollectMinDelay / 2):
		t.Fatal("no collection after the request")
	}
}

// GCConfig.GCInterval runs a full collection every N requests a RuntimePool
// serves.
func TestGCIntervalCollectsInPool(t *testing.T) {
	pool, err := NewPool(1, WithGC(GCConfig{GCInterval: 1}), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer pool.Close()
	notify, notified := notifyFunc()
	if err := pool.workers[0].RegisterFunc("__frNotify", notify); err != nil {
		t.Fatal(err)
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- pool.ListenAndServe("127.0.0.1:0", gcIntervalScript+`
			globalThis.__poolHandle = function(req) {
				leaveGarbage();
				return { status: 200, headers: {}, body: "ok" };
			};
		`)
	}()
	var addr string
	for i := 0; i < 250 && addr == ""; i++ {
		select {
		case err := <-errCh:
			t.Fatalf("server failed to start: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		addr = pool.Addr()
	}
	if addr == "" {
		t.Fatal("server did not start in time")
	}
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	awaitCollection(t, notified)
}

// GCConfig.GCInterval runs a full collection every N requests Ramune.serve
// handles.
func TestGCIntervalCollectsInServe(t *testing.T) {
	r, err := New(NodeCompat(), WithGC(GCConfig{GCInterval: 1}), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	notify, notified := notifyFunc()
	if err := r.RegisterFunc("__frNotify", notify); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(gcIntervalScript + `
		globalThis.gcServer = Ramune.serve({
			port: 0, hostname: "127.0.0.1",
			fetch(req) {
				leaveGarbage();
				return new Response("ok");
			},
		});
		gcServer.port;
	`)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := v.Float64()
	v.Close()
	done := make(chan error, 1)
	go func() { done <- r.RunEventLoopFor(5 * time.Second) }()
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", int(port)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	awaitCollection(t, notified)
	if err := r.Exec(`gcServer.stop()`); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

package workers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/ramune/workers"
)

// get answers path from handler, for a test.
func get(t *testing.T, handler http.Handler, path string) (int, string) {
	t.Helper()
	status, body, err := getErr(handler, path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return status, body
}

// getErr is get for a goroutine other than the test's.
func getErr(handler http.Handler, path string) (int, string, error) {
	srv := httptest.NewServer(handler)
	defer srv.Close()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body), err
}

// throwingSource throws from a function its fetch calls, with types
// before the lines that throw. (The call in fetch is not a tail call,
// which strict code runs in place of its caller's frame on both engines.)
const throwingSource = `interface Env { greeting: string }
type Reply = string;
function deepInside(): never {
  throw new Error("boom-at-source");
}
export default {
  fetch(req: Request, env: Env): Response {
    const reply: Reply = deepInside();
    return new Response(reply);
  },
};
`

// checkThrowingSourceStack checks the stack of throwingSource's error,
// the body of a response under WithErrorStacks, of the module file: its
// frames name the file, and on Ekuma they show the positions of the
// source, those Node shows, and the stack ends with the handler's frames,
// as a Workers runtime's does, whose dispatcher is native code.
func checkThrowingSourceStack(t *testing.T, file string, status int, body string) {
	t.Helper()
	if status != 500 || !strings.HasPrefix(body, "workers: Error: boom-at-source\n") {
		t.Fatalf("GET / = %d %q, want 500 with the error's stack", status, body)
	}
	if ekumaBackend {
		want := "workers: Error: boom-at-source\n" +
			"    at deepInside (" + file + ":4:9)\n" +
			"    at Object.fetch (" + file + ":8:26)\n"
		if body != want {
			t.Errorf("stack %q, want %q", body, want)
		}
		return
	}
	if !strings.Contains(body, file+":") {
		t.Errorf("stack %q lacks %q", body, file+":")
	}
}

// A module runs as a script named after its file. On Ekuma its frames
// show the positions of its source, as a program's do, its types taken
// out; JavaScriptCore's show the positions of the transpiled code.
func TestModuleStackPositions(t *testing.T) {
	rt := newTestRuntime(t)
	const file = "/srv/app/worker.ts"
	handler, err := workers.Register(rt, file, throwingSource, workers.WithErrorStacks())
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	status, body := get(t, handler, "/")
	checkThrowingSourceStack(t, file, status, body)
}

// The runtimes that a prepared module is attached to map its frames with
// the source map the module makes once for them all.
func TestPreparedModuleStackPositions(t *testing.T) {
	const file = "worker.ts"
	p, err := workers.Prepare(file, throwingSource)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	handlers := make([]http.Handler, 3)
	for i := range handlers {
		if handlers[i], err = workers.AttachPrepared(newTestRuntime(t), p, workers.WithErrorStacks()); err != nil {
			t.Fatalf("AttachPrepared: %v", err)
		}
	}
	statuses := make([]int, len(handlers))
	bodies := make([]string, len(handlers))
	errs := make([]error, len(handlers))
	var wg sync.WaitGroup
	for i, h := range handlers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i], bodies[i], errs[i] = getErr(h, "/")
		}()
	}
	wg.Wait()
	for i := range handlers {
		if errs[i] != nil {
			t.Fatalf("GET /: %v", errs[i])
		}
		checkThrowingSourceStack(t, file, statuses[i], bodies[i])
	}
}

// A module is strict code, as an ES module is: its top level and a
// function called without a receiver have this undefined, and assigning
// an undeclared name throws. A hashbang line is a comment.
func TestModuleIsStrict(t *testing.T) {
	rt := newTestRuntime(t)
	const module = "#!/usr/bin/env ramune\n" + `const top = this;
export default {
  fetch(): Response {
    const self = (function () { return this; })();
    let assigned = "created a global";
    try { undeclaredName = 1; } catch (e) { assigned = e.name; }
    return new Response([top === undefined, self === undefined, assigned].join(" "));
  },
};
`
	handler, err := workers.Register(rt, "strict.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if status, body := get(t, handler, "/"); status != 200 || body != "true true ReferenceError" {
		t.Errorf("GET / = %d %q, want 200 %q", status, body, "true true ReferenceError")
	}
}

package workers_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/i2y/ramune/workers"
)

func TestInspectLazyFirstUseInWorkersFetch(t *testing.T) {
	rt := newTestRuntime(t)
	const module = `
export default {
  route: "/inspect",
  async fetch() {
    return new Response(require('util').inspect({ a: 1 }));
  },
};
`
	handler, err := workers.Register(rt, "inspect.ts", module)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	loadedBefore, err := rt.Eval(`globalThis.__ramuneUtil.isLoaded()`)
	if err != nil {
		t.Fatalf("isLoaded before: %v", err)
	}
	if before, _ := loadedBefore.Bool(); before {
		t.Fatal("Workers registration evaluated the inspect module")
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/inspect")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "{ a: 1 }" {
		t.Fatalf("body=%q", body)
	}
	loadedAfter, err := rt.Eval(`globalThis.__ramuneUtil.isLoaded()`)
	if err != nil {
		t.Fatalf("isLoaded after: %v", err)
	}
	if after, _ := loadedAfter.Bool(); !after {
		t.Fatal("Workers fetch did not load the inspect module")
	}
}

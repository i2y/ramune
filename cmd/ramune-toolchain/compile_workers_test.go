package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A Workers-style module compiled with ramune compile serves the way
// ramune serve serves it, from a binary that needs none of its files: the
// module imports another file of its own; env.KV is over the working
// directory's SQLite, where a ramune.toml adds a KV binding;
// ctx.waitUntil runs after the response; and the module's cron fires
// scheduled on an idle server. The cron format's resolution is the
// minute, so the scheduled check waits for the next minute boundary
// (skipped with -short); the other checks run while it is pending.
func TestCompileWorkersStyleModuleServes(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not in PATH")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "greet.ts"), []byte(`export function greet(name: string): string {
	return "compiled-" + name;
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "worker.ts")
	if err := os.WriteFile(entry, []byte(`import { greet } from "./greet.ts";

export default {
	cron: "* * * * *",
	async fetch(req: Request, env: any, ctx: any): Promise<Response> {
		const url = new URL(req.url);
		if (url.pathname === "/kv") {
			await env.KV.put("greeting", "hello-kv");
			return new Response("kv:" + (await env.KV.get("greeting")));
		}
		if (url.pathname === "/binding") {
			await env.SESSIONS.put("abc", "logged-in");
			return new Response("binding:" + (await env.SESSIONS.get("abc")));
		}
		if (url.pathname === "/waituntil") {
			ctx.waitUntil((async () => { await env.KV.put("waited", "done"); })());
			return new Response("queued");
		}
		if (url.pathname === "/waited") {
			return new Response("waited:" + (await env.KV.get("waited")));
		}
		if (url.pathname === "/cron") {
			return new Response("cron:" + (await env.KV.get("cron-fired")));
		}
		return new Response(greet("worker"));
	},
	async scheduled(event: any, env: any, ctx: any): Promise<void> {
		await env.KV.put("cron-fired", event.cron);
	}
};
`), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "worker-bin")
	compileCmd([]string{entry, "-o", output})
	if _, err := os.Stat(output); err != nil {
		t.Fatalf("compiled binary missing: %v", err)
	}
	// The module's files go away: the binary carries the bundle.
	for _, name := range []string{"greet.ts", "worker.ts"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}

	// The binary runs in a directory of its own, where ramune.toml adds a
	// KV binding and .ramune/data.db lands.
	runDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(runDir, "ramune.toml"), []byte(`[[kv_namespaces]]
binding = "SESSIONS"
namespace = "sessions"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	cmd := exec.Command(output)
	cmd.Dir = runDir
	cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	get := func(path string) (string, error) {
		resp, err := http.Get(base + path)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	// waitBody polls path until the body is exactly want.
	waitBody := func(path, want string, timeout time.Duration) error {
		deadline := time.Now().Add(timeout)
		var last string
		for time.Now().Before(deadline) {
			body, err := get(path)
			if err == nil {
				last = body
				if body == want {
					return nil
				}
			}
			time.Sleep(200 * time.Millisecond)
		}
		return fmt.Errorf("%s never answered %q (last %q)", path, want, last)
	}

	// The binary keeps running and answers requests, as ramune serve does,
	// with the imported file's code.
	if err := waitBody("/", "compiled-worker", 20*time.Second); err != nil {
		t.Fatal(err)
	}

	// env.KV writes and reads back over the working directory's SQLite,
	// and so does the binding ramune.toml adds.
	if err := waitBody("/kv", "kv:hello-kv", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := waitBody("/binding", "binding:logged-in", 5*time.Second); err != nil {
		t.Fatal(err)
	}

	// ctx.waitUntil runs the promise after the response went out.
	if body, err := get("/waituntil"); err != nil || body != "queued" {
		t.Fatalf("/waituntil: body %q, err %v", body, err)
	}
	if err := waitBody("/waited", "waited:done", 10*time.Second); err != nil {
		t.Fatal(err)
	}

	// The module's cron fires scheduled on the idle server, at the next
	// minute boundary at the latest (plus the dispatch's slack).
	if testing.Short() {
		return
	}
	if err := waitBody("/cron", "cron:* * * * *", 75*time.Second); err != nil {
		t.Fatal(err)
	}
}

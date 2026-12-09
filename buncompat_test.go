package ramune_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Ramune.serve listens on the hostname option and reports the address and
// port it bound. IPv6 literals work, with their brackets in server.url.
func TestBunServeHostname(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`
		globalThis.hostServer = Ramune.serve({
			hostname: '127.0.0.1',
			port: 0,
			fetch: function() { return new Response('bound'); }
		});
		JSON.stringify([hostServer.hostname, hostServer.port > 0, hostServer.url.href]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	got := v.String()
	v.Close()
	var parts []any
	if err := json.Unmarshal([]byte(got), &parts); err != nil {
		t.Fatal(err)
	}
	if len(parts) != 3 || parts[0] != "127.0.0.1" || parts[1] != true {
		t.Fatalf("server properties: %s", got)
	}
	url, _ := parts[2].(string)
	done := make(chan error, 1)
	go func() { done <- r.RunEventLoopFor(2 * time.Second) }()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "bound" {
		t.Fatalf("body %q", body)
	}
	if err := r.Exec(`hostServer.stop()`); err != nil {
		t.Fatal(err)
	}
	<-done

	if ln, err := net.Listen("tcp", "[::1]:0"); err == nil {
		ln.Close()
		v, err := r.Eval(`
			globalThis.v6Server = Ramune.serve({
				hostname: '::1', port: 0,
				fetch: function() { return new Response('v6'); }
			});
			JSON.stringify([v6Server.hostname, v6Server.url.hostname, v6Server.url.href]);
		`)
		if err != nil {
			t.Fatal(err)
		}
		got := v.String()
		v.Close()
		if wantPrefix := `["::1","[::1]","http://[::1]:`; !strings.HasPrefix(got, wantPrefix) {
			t.Fatalf("IPv6 server properties: got %s, want prefix %s", got, wantPrefix)
		}
		if err := r.Exec(`v6Server.stop()`); err != nil {
			t.Fatal(err)
		}
	}
}

// Without a hostname the server listens on every interface and, as Bun's,
// reports localhost; server.port is the bound port when port 0 is given.
func TestBunServeDefaultHostname(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	v, err := r.Eval(`
		globalThis.defaultServer = Ramune.serve({ port: 0, fetch: function() { return new Response('x'); } });
		var out = JSON.stringify([defaultServer.hostname, defaultServer.port > 0, defaultServer.url.href === 'http://localhost:' + defaultServer.port + '/']);
		defaultServer.stop();
		out;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if got := v.String(); got != `["localhost",true,true]` {
		t.Fatalf("got %s", got)
	}
}

// An async handler that rejects, or a handler that throws, answers 500
// with the error, and the server goes on serving: the rejection is the
// server's to handle, not an unhandled one that ends the program. A
// handler's result arriving after its request timed out does not answer
// the next request.
func TestBunServeRejectedHandlerKeepsServing(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	v, err := r.Eval(`
		globalThis.rejectServer = Ramune.serve({ port: 0, hostname: '127.0.0.1', async fetch(req) {
			var path = new URL(req.url).pathname;
			if (path === '/throw') throw new Error('sync boom');
			if (path === '/reject') { await new Promise(function(r) { setTimeout(r, 5); }); throw new Error('async boom'); }
			return new Response('ok ' + path);
		} });
		String(rejectServer.port);
	`)
	if err != nil {
		t.Fatal(err)
	}
	port := v.String()
	v.Close()
	go func() {
		for _, step := range []struct{ path, want string }{
			{"/throw", "500 Error: sync boom"},
			{"/reject", "500 Error: async boom"},
			{"/after", "200 ok /after"},
		} {
			resp, err := http.Get("http://127.0.0.1:" + port + step.path)
			if err != nil {
				t.Errorf("GET %s: %v", step.path, err)
				break
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if got := fmt.Sprintf("%d %s", resp.StatusCode, body); got != step.want {
				t.Errorf("GET %s: got %q, want %q", step.path, got, step.want)
			}
		}
		r.Exec(`rejectServer.stop()`)
	}()
	if err := r.RunEventLoop(); err != nil {
		t.Fatalf("the event loop ended with %v", err)
	}
}

func TestBunFileReadWrite(t *testing.T) {
	r := sharedNodeCompat(t)
	file := filepath.Join(t.TempDir(), "ramune_bun_test.txt")
	quoted := strconv.Quote(file)

	v, err := r.Eval(`
		Bun.write(` + quoted + `, "bun compat test");
		var f = Bun.file(` + quoted + `);
		var result = {
			name: f.name,
			exists: f.exists()
		};
		JSON.stringify(result);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	want, _ := json.Marshal(struct {
		Name   string `json:"name"`
		Exists bool   `json:"exists"`
	}{file, true})
	if s != string(want) {
		t.Fatalf("got %s, want %s", s, want)
	}

	r.Exec(`require('fs').rmSync(` + quoted + `)`)
}

func TestBunVersion(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`typeof Bun.serve === 'function' && typeof Bun.file === 'function'`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	b, _ := v.Bool()
	if !b {
		t.Fatal("Bun.serve or Bun.file not available")
	}
}

func TestBunBuild(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.js")
	os.WriteFile(entry, []byte(`export const hello = "world";`), 0644)
	outdir := filepath.Join(dir, "out")

	v, err := r.EvalAsync(`
		Bun.build({
			entrypoints: [` + strconv.Quote(entry) + `],
			outdir: ` + strconv.Quote(outdir) + `
		}).then(function(result) {
			return JSON.stringify({success: result.success, count: result.outputs.length});
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	got := v.String()
	if got != `{"success":true,"count":1}` {
		t.Fatalf("got %s", got)
	}

	entries, _ := os.ReadDir(outdir)
	if len(entries) == 0 {
		t.Fatal("no output files")
	}
}

func TestBunBuildMinify(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.js")
	os.WriteFile(entry, []byte(`export function longFunctionName() { return 42; }`), 0644)
	outdir := filepath.Join(dir, "out")

	v, err := r.EvalAsync(`
		Bun.build({
			entrypoints: [` + strconv.Quote(entry) + `],
			outdir: ` + strconv.Quote(outdir) + `,
			minify: true
		}).then(function(result) {
			return JSON.stringify({success: result.success});
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	if got := v.String(); got != `{"success":true}` {
		t.Fatalf("got %s", got)
	}
}

func TestBunBuildErrors(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.EvalAsync(`
		Bun.build({
			entrypoints: ["/nonexistent/file.js"]
		}).then(function(result) {
			return JSON.stringify({success: result.success, hasLogs: result.logs.length > 0});
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	if got := v.String(); got != `{"success":false,"hasLogs":true}` {
		t.Fatalf("got %s", got)
	}
}

func TestBunMarkdown(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var html = Bun.markdown.html('# Hello\n\nThis is **bold**.');
		html;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	expected := "<h1>Hello</h1>\n<p>This is <strong>bold</strong>.</p>\n"
	if s != expected {
		t.Fatalf("got %q, expected %q", s, expected)
	}
}

func TestBunArchiveTarUntar(t *testing.T) {
	r := sharedNodeCompat(t)

	dir := t.TempDir()
	outDir := t.TempDir()
	v, err := r.Eval(`
		(function() {
			var fs = require('fs');
			var dir = ` + strconv.Quote(dir) + `;
			fs.writeFileSync(dir + '/a.txt', 'hello');
			fs.writeFileSync(dir + '/b.txt', 'world');
			var b64 = Bun.Archive.tar({ files: ['a.txt', 'b.txt'], cwd: dir, gzip: true });
			var outDir = ` + strconv.Quote(outDir) + `;
			var files = Bun.Archive.untar({ output: outDir, gzip: true }, b64);
			var a = fs.readFileSync(outDir + '/a.txt', 'utf8');
			var b = fs.readFileSync(outDir + '/b.txt', 'utf8');
			return JSON.stringify({ files: files, a: a, b: b });
		})()
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"files":["a.txt","b.txt"],"a":"hello","b":"world"}` {
		t.Fatalf("got %s", s)
	}
}

func TestBunCSRF(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var token = Bun.CSRF.generate('my-secret');
		var valid = Bun.CSRF.verify('my-secret', token);
		var invalid = Bun.CSRF.verify('wrong-secret', token);
		var tampered = Bun.CSRF.verify('my-secret', token + 'x');
		JSON.stringify({ valid: valid, invalid: invalid, tampered: tampered });
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"valid":true,"invalid":false,"tampered":false}` {
		t.Fatalf("got %s", s)
	}
}

func TestURLPatternBasic(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var p = new URLPattern({ pathname: '/users/:id' });
		var result = p.exec('http://example.com/users/42');
		JSON.stringify({
			matched: result !== null,
			id: result.pathname.groups.id
		});
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != `{"matched":true,"id":"42"}` {
		t.Fatalf("got %s", s)
	}
}

func TestURLPatternTest(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var p = new URLPattern({ pathname: '/api/*' });
		JSON.stringify([
			p.test('http://localhost/api/users'),
			p.test('http://localhost/other')
		]);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "[true,false]" {
		t.Fatalf("got %s", s)
	}
}

func TestBunJSONCParse(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var result = Bun.JSONC.parse('{\n  // comment\n  "name": "test",\n  "value": 42 /* inline */\n}');
		JSON.stringify(result);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	if s != `{"name":"test","value":42}` {
		t.Fatalf("got %s", s)
	}
}

// Regression test for Headers constructor accepting iterable Headers-like shims
// (e.g. Hono's HeaderRecord) rather than storing them by reference. Prior
// behaviour dropped Content-Type from Hono responses.
func TestHeadersConstructorShapes(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.Eval(`
		var results = {};

		// 1. Plain record
		var h1 = new Headers({ "Content-Type": "application/json", "X-Foo": "bar" });
		results.plain = [h1.get("content-type"), h1.get("x-foo")];

		// 2. Headers instance copy — must be independent
		var h2 = new Headers(h1);
		h2.set("x-foo", "changed");
		results.copy = [h2.get("content-type"), h2.get("x-foo"), h1.get("x-foo") === "bar" && h1 !== h2];

		// 3. Iterable of [name, value] pairs
		var h3 = new Headers([["content-type", "text/html"], ["x-foo", "baz"]]);
		results.pairs = [h3.get("content-type"), h3.get("x-foo")];

		// 4. Headers-like iterable shim exposing entries() (matches Hono's HeaderRecord).
		class FakeHeaders {
			constructor(dict) { this._h = dict; }
			get(n) { return this._h[n.toLowerCase()] ?? null; }
			forEach(cb) { for (var k in this._h) cb(this._h[k], k); }
			*entries() { for (var k in this._h) yield [k, this._h[k]]; }
			[Symbol.iterator]() { return this.entries(); }
		}
		var fake = new FakeHeaders({ "content-type": "text/html; charset=UTF-8" });
		var resp = new Response("hi", { headers: fake });
		results.shim = [resp.headers.get("content-type"), resp.headers !== fake];

		// 5. A record value is converted to a ByteString, so an array gives its
		// toString(), as in other runtimes (several Set-Cookie values need append).
		var h5 = new Headers({ "set-cookie": ["a=1", "b=2"] });
		results.array = h5.get("set-cookie");

		// 6. no init / undefined init are empty; null is not a valid init per the standard
		var h6 = new Headers();
		var h8 = new Headers(undefined);
		var nullThrew = false;
		try { new Headers(null); } catch (e) { nullThrew = e instanceof TypeError; }
		results.empty = [h6.get("x") === null, nullThrew, h8.get("x") === null];

		JSON.stringify(results);
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	want := `{"plain":["application/json","bar"],"copy":["application/json","changed",true],"pairs":["text/html","baz"],"shim":["text/html; charset=UTF-8",true],"array":"a=1,b=2","empty":[true,true,true]}`
	if s != want {
		t.Fatalf("got  %s\nwant %s", s, want)
	}
}

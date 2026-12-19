package ramune_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/ramune"
)

func TestSandboxDenyRead(t *testing.T) {
	rt, err := ramune.New(
		ramune.NodeCompat(),
		ramune.WithPermissions(ramune.SandboxPermissions()),
	)
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer rt.Close()

	_, err = rt.Eval(`require('fs').readFileSync('/etc/passwd', 'utf8')`)
	if err == nil {
		t.Fatal("expected PermissionDenied")
	}
	if !strings.Contains(err.Error(), "PermissionDenied") {
		t.Fatalf("expected PermissionDenied, got: %v", err)
	}
}

func TestSandboxAllowReadPath(t *testing.T) {
	rt, err := ramune.New(
		ramune.NodeCompat(),
		ramune.WithPermissions(&ramune.Permissions{
			Read:      ramune.PermGranted,
			ReadPaths: []string{"/tmp"},
			Write:     ramune.PermDenied,
			Net:       ramune.PermDenied,
			Env:       ramune.PermDenied,
			Run:       ramune.PermDenied,
		}),
	)
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer rt.Close()

	// /tmp should be allowed.
	rt.Exec(`require('fs').writeFileSync('/tmp/ramune_perm_test.txt', 'test')`)
	// writeFileSync will fail (write denied), but readFileSync for /etc should fail.
	_, err = rt.Eval(`require('fs').readFileSync('/etc/passwd', 'utf8')`)
	if err == nil {
		t.Fatal("expected PermissionDenied for /etc")
	}
	if !strings.Contains(err.Error(), "PermissionDenied") {
		t.Fatalf("got: %v", err)
	}
}

func TestSandboxDenyWrite(t *testing.T) {
	rt, err := ramune.New(
		ramune.NodeCompat(),
		ramune.WithPermissions(&ramune.Permissions{
			Read:  ramune.PermGranted,
			Write: ramune.PermDenied,
			Net:   ramune.PermGranted,
			Env:   ramune.PermGranted,
			Run:   ramune.PermGranted,
		}),
	)
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer rt.Close()

	_, err = rt.Eval(`require('fs').writeFileSync('/tmp/ramune_perm_deny.txt', 'test')`)
	if err == nil {
		t.Fatal("expected PermissionDenied for write")
	}
	if !strings.Contains(err.Error(), "PermissionDenied") {
		t.Fatalf("got: %v", err)
	}
}

func TestSandboxDenyRun(t *testing.T) {
	rt, err := ramune.New(
		ramune.NodeCompat(),
		ramune.WithPermissions(&ramune.Permissions{
			Read:  ramune.PermGranted,
			Write: ramune.PermGranted,
			Net:   ramune.PermGranted,
			Env:   ramune.PermGranted,
			Run:   ramune.PermDenied,
		}),
	)
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer rt.Close()

	_, err = rt.Eval(`require('child_process').execSync('echo hi')`)
	if err == nil {
		t.Fatal("expected PermissionDenied for run")
	}
	if !strings.Contains(err.Error(), "PermissionDenied") {
		t.Fatalf("got: %v", err)
	}
}

func TestAllPermissionsDefault(t *testing.T) {
	// Default permissions should allow everything.
	rt, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("JSC not available: %v", err)
	}
	defer rt.Close()

	file := filepath.Join(t.TempDir(), "ramune_perm_all.txt")
	quoted := strconv.Quote(file)
	v, err := rt.Eval(`
		require('fs').writeFileSync(` + quoted + `, 'ok');
		var content = require('fs').readFileSync(` + quoted + `, 'utf8');
		require('fs').rmSync(` + quoted + `);
		content;
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "ok" {
		t.Fatalf("got %q", s)
	}
}

// CheckNet allows every host when no hosts are listed and the permission is
// granted, and otherwise only the listed hosts, their subdomains, and the
// port a host names.
func TestCheckNet(t *testing.T) {
	listed := &ramune.Permissions{Net: ramune.PermGranted, NetHosts: []string{"example.com", "api.test:8443", "[::1]"}}
	cases := []struct {
		perms   *ramune.Permissions
		address string
		allowed bool
	}{
		{nil, "example.com:443", true},
		{ramune.AllPermissions(), "example.com:443", true},
		{ramune.SandboxPermissions(), "example.com:443", false},
		{listed, "example.com:443", true},
		{listed, "EXAMPLE.com:80", true},
		{listed, "www.example.com:443", true},
		{listed, "badexample.com:443", false},
		{listed, "example.org:443", false},
		{listed, "api.test:8443", true},
		{listed, "api.test:443", false},
		{listed, "[::1]:3000", true},
		{&ramune.Permissions{Net: ramune.PermDenied, NetHosts: []string{"example.com"}}, "example.com:443", true},
	}
	for _, c := range cases {
		err := c.perms.CheckNet(c.address)
		if (err == nil) != c.allowed {
			t.Errorf("CheckNet(%q) with %+v: got %v, want allowed=%v", c.address, c.perms, err, c.allowed)
		}
	}
}

// fetch() reaches only the hosts the Runtime's Permissions allow, redirects
// included, and so does the synchronous request behind http.request.
func TestFetchHonorsNetPermissions(t *testing.T) {
	// /redirect sends the client to localhost, another host than the
	// server's 127.0.0.1, on the same port.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/redirect" {
			_, port, _ := net.SplitHostPort(req.Host)
			http.Redirect(w, req, "http://localhost:"+port+"/", http.StatusFound)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port := u.Port()
	redirectURL := srv.URL + "/redirect"

	fetchText := func(perms *ramune.Permissions, target string) string {
		t.Helper()
		r, err := ramune.New(ramune.WithWinterTC(), ramune.WithPermissions(perms))
		if err != nil {
			t.Skipf("runtime not available: %v", err)
		}
		defer r.Close()
		// A refused fetch is a network error: TypeError("fetch failed"),
		// whose cause says why.
		v, err := r.EvalAsync(fmt.Sprintf(`fetch(%q).then(function(r) { return r.text(); },
			function(e) { return e.name + ': ' + e.message + (e.cause ? ': ' + e.cause.message : ''); })`, target))
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		s, _ := v.GoString()
		return s
	}
	only := func(hosts ...string) *ramune.Permissions {
		return &ramune.Permissions{Net: ramune.PermGranted, NetHosts: hosts}
	}
	denied := "TypeError: fetch failed: PermissionDenied: network access to '127.0.0.1:" + port + "'"
	cases := []struct {
		name   string
		perms  *ramune.Permissions
		target string
		want   string
	}{
		{"no policy", nil, srv.URL, "ok"},
		{"denied", ramune.SandboxPermissions(), srv.URL, denied + ". Use --allow-net to grant"},
		{"listed host", only("127.0.0.1"), srv.URL, "ok"},
		{"listed host and port", only("127.0.0.1:" + port), srv.URL, "ok"},
		{"another port", only("127.0.0.1:1"), srv.URL, denied},
		{"redirect to an allowed host", only("127.0.0.1", "localhost"), redirectURL, "ok"},
	}
	for _, c := range cases {
		if got := fetchText(c.perms, c.target); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	got := fetchText(only("127.0.0.1"), redirectURL)
	if !strings.HasPrefix(got, "TypeError: fetch failed: ") || !strings.Contains(got, "PermissionDenied: network access to 'localhost:"+port+"'") {
		t.Errorf("redirect to a host not listed: got %q", got)
	}

	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(only("localhost")))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.EvalAsync(fmt.Sprintf(`new Promise(function(resolve) {
		var req = require('http').request({ hostname: '127.0.0.1', port: %s, path: '/' }, function(res) { resolve('response'); });
		req.on('error', function(e) { resolve(String(e.message || e)); });
		req.end();
	})`, port))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); !strings.Contains(s, "PermissionDenied: network access to '127.0.0.1:"+port+"'") {
		t.Errorf("http.request: got %q", s)
	}
}

// A policy holds for every API that reaches the filesystem, the environment
// or other programs: async fs, Bun's file APIs, fs.watch and the sync calls
// that create, move, link or change files, as well as process.env and spawn.
func TestSandboxCoversEveryFileAPI(t *testing.T) {
	secretDir, allowedDir := t.TempDir(), t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "allowed.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{allowedDir}
	perms.WritePaths = []string{allowedDir}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()

	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		var fs = require('fs'), secretDir = %q, secret = %q, allowedDir = %q;
		var results = [];
		async function denied(name, fn) {
			try {
				await fn();
				results.push(name + ': allowed');
			} catch (e) {
				var message = String(e && e.message || e);
				if (message.indexOf('PermissionDenied') < 0) results.push(name + ': ' + message);
			}
		}
		function callback(fn) {
			return new Promise(function(resolve, reject) { fn(function(e, v) { e ? reject(e) : resolve(v); }); });
		}
		await denied('fs.promises.readFile', function() { return fs.promises.readFile(secret, 'utf8'); });
		await denied('fs.readFile', function() { return callback(function(cb) { fs.readFile(secret, 'utf8', cb); }); });
		await denied('fs.promises.writeFile', function() { return fs.promises.writeFile(secretDir + '/new.txt', 'x'); });
		await denied('fs.stat', function() { return callback(function(cb) { fs.stat(secret, cb); }); });
		await denied('fs.readdir', function() { return callback(function(cb) { fs.readdir(secretDir, cb); }); });
		await denied('fs.mkdirSync', function() { fs.mkdirSync(secretDir + '/sub'); });
		await denied('fs.renameSync', function() { fs.renameSync(secret, allowedDir + '/stolen.txt'); });
		await denied('fs.cpSync', function() { fs.cpSync(secretDir, allowedDir + '/copy'); });
		await denied('fs.chmodSync', function() { fs.chmodSync(secret, 438); });
		await denied('fs.symlinkSync', function() { fs.symlinkSync(secret, allowedDir + '/link'); });
		await denied('fs.readlinkSync', function() { fs.readlinkSync(secret); });
		await denied('fs.watch', function() { fs.watch(secretDir); });
		await denied('Bun.file', function() { return Bun.file(secret).text(); });
		await denied('Bun.write', function() { return Bun.write(secretDir + '/bun.txt', 'x'); });
		await denied('__go_stream_file', function() { return __go_stream_file(secret); });
		await denied('__go_stream_file of a missing file', function() { return __go_stream_file(secretDir + '/missing'); });
		await denied('child_process.spawn', function() { require('child_process').spawn('echo', ['hi']); });
		var code = await fs.promises.readFile(secret).then(function() { return 'read'; }, function(e) { return e.code; });
		if (code !== 'ERR_ACCESS_DENIED') results.push('error code: ' + code);
		// existsSync throws for a path it may not read, as Node's permission
		// model has it.
		var existsCode = (function() { try { fs.existsSync(secret); return 'no error'; } catch (e) { return e.code; } })();
		if (existsCode !== 'ERR_ACCESS_DENIED') results.push('existsSync of a file it may not read: ' + existsCode);
		if (!fs.existsSync(allowedDir + '/allowed.txt')) results.push('existsSync misses an allowed file');
		if (await fs.promises.readFile(allowedDir + '/allowed.txt', 'utf8') !== 'ok') results.push('allowed read failed');
		var streamed = '';
		for await (var chunk of __streamCreateReadable(__go_stream_file(allowedDir + '/allowed.txt'))) streamed += new TextDecoder().decode(chunk);
		if (streamed !== 'ok') results.push('allowed stream: ' + streamed);
		if (Object.keys(process.env).length !== 0) results.push('process.env lists variables');
		return results.join('\n');
	})()`, secretDir, secret, allowedDir))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); s != "" {
		t.Errorf("not denied as expected:\n%s", s)
	}
	for _, p := range []string{"new.txt", "sub", "bun.txt"} {
		if _, err := os.Lstat(filepath.Join(secretDir, p)); err == nil {
			t.Errorf("%s was created", p)
		}
	}
	for _, p := range []string{"stolen.txt", "copy", "link"} {
		if _, err := os.Lstat(filepath.Join(allowedDir, p)); err == nil {
			t.Errorf("%s was created", p)
		}
	}
	info, err := os.Stat(secret)
	data, readErr := os.ReadFile(secret)
	if err != nil || readErr != nil || info.Size() != int64(len("secret")) || string(data) != "secret" || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("secret changed: %v %v %v", info, err, readErr)
	}
}

// sandboxWithLinks makes a directory that scripts may read and write, with
// links that lead out of it to a file they may not read, and a Runtime with
// that policy that may reach 127.0.0.1.
func sandboxWithLinks(t *testing.T) (r *ramune.Runtime, allowedDir, secretDir string) {
	t.Helper()
	allowedDir, secretDir = t.TempDir(), t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("top secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "allowed.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, site := range []string{"site", "linked"} {
		if err := os.Mkdir(filepath.Join(allowedDir, site), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "site", "index.html"), []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"link.txt":                            secret,
		filepath.Join("linked", "index.html"): secret,
		"dir":                                 secretDir,
	} {
		if err := os.Symlink(target, filepath.Join(allowedDir, link)); err != nil {
			t.Skipf("symbolic links: %v", err)
		}
	}
	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{allowedDir}
	perms.WritePaths = []string{allowedDir}
	perms.NetHosts = []string{"127.0.0.1"}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r, allowedDir, secretDir
}

// fetch() sends a Bun.file() only when the policy lets scripts read it, and
// a refusal does not tell whether the file exists.
func TestFetchBodyFileHonorsReadPermission(t *testing.T) {
	var mu sync.Mutex
	var received []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		received = append(received, string(body))
		mu.Unlock()
		fmt.Fprint(w, "received "+string(body))
	}))
	defer srv.Close()
	r, allowedDir, secretDir := sandboxWithLinks(t)
	for _, c := range []struct{ path, want string }{
		{filepath.Join(secretDir, "secret.txt"), "TypeError: fetch failed: PermissionDenied: read access to '%s'"},
		{filepath.Join(secretDir, "missing.txt"), "TypeError: fetch failed: PermissionDenied: read access to '%s'"},
		{filepath.Join(allowedDir, "link.txt"), "TypeError: fetch failed: PermissionDenied: read access to '%s'"},
		{filepath.Join(allowedDir, "allowed.txt"), "received ok"},
	} {
		want := strings.Replace(c.want, "%s", c.path, 1)
		v, err := r.EvalAsync(fmt.Sprintf(`fetch(%q, { method: 'POST', body: Bun.file(%q) }).then(function(r) { return r.text(); },
			function(e) { return e.name + ': ' + e.message + (e.cause ? ': ' + e.cause.message : ''); })`, srv.URL, c.path))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := v.GoString(); got != want {
			t.Errorf("%s: got %q, want %q", c.path, got, want)
		}
		v.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(received, []string{"ok"}) {
		t.Errorf("the server received %q, want only the allowed file", received)
	}
}

// Listing names in EnvVars or RunCmds allows only those names, also when
// the permission is granted, as the CLI's --allow-env=NAME and
// --allow-run=NAME grant it.
func TestAllowListsRestrictGrantedPermissions(t *testing.T) {
	t.Setenv("RAMUNE_TEST_ALLOWED", "yes")
	t.Setenv("RAMUNE_TEST_SECRET", "no")
	perms := ramune.AllPermissions()
	perms.EnvVars = []string{"RAMUNE_TEST_ALLOWED"}
	perms.RunCmds = []string{"echo"}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(`
		var results = [];
		if (Object.keys(process.env).join() !== 'RAMUNE_TEST_ALLOWED') results.push('keys: ' + Object.keys(process.env).join());
		if (process.env.RAMUNE_TEST_ALLOWED !== 'yes') results.push('allowed variable: ' + process.env.RAMUNE_TEST_ALLOWED);
		if (process.env.RAMUNE_TEST_SECRET !== undefined) results.push('other variable: ' + process.env.RAMUNE_TEST_SECRET);
		var cp = require('child_process');
		if (String(cp.spawnSync('echo', ['hi']).stdout).trim() !== 'hi') results.push('listed command did not run');
		try { cp.spawnSync('ls', ['/']); results.push('unlisted command ran'); } catch (e) {
			if (String(e).indexOf('PermissionDenied') < 0) results.push('unlisted command: ' + String(e));
		}
		results.join('\n');
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); s != "" {
		t.Errorf("%s", s)
	}
}

// A worker runs under its parent's policy.
func TestWorkerInheritsPermissions(t *testing.T) {
	scriptDir, secretDir := t.TempDir(), t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(scriptDir, "worker.js")
	if err := os.WriteFile(script, []byte(fmt.Sprintf(`
		var parentPort = require('worker_threads').parentPort;
		try { require('fs').readFileSync(%q, 'utf8'); parentPort.postMessage('read the secret'); }
		catch (e) { parentPort.postMessage(String(e && e.message || e)); }
	`, secret)), 0o600); err != nil {
		t.Fatal(err)
	}
	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{scriptDir}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.EvalAsync(fmt.Sprintf(`new Promise(function(resolve) {
		var Worker = require('worker_threads').Worker;
		var denied = new Worker(%q);
		denied.on('message', function() { resolve('started a worker from a file it may not read'); });
		denied.on('error', function(e) {
			if (String(e).indexOf('PermissionDenied') < 0) { resolve('unexpected error: ' + String(e)); return; }
			var w = new Worker(%q);
			w.on('message', function(message) { w.terminate(); resolve(message); });
		});
	})`, secret, script))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); !strings.Contains(s, "PermissionDenied: read access to '"+secret+"'") {
		t.Errorf("got %q", s)
	}
}

// The network permission holds for sockets, servers, UDP, DNS, HTTP/2 and
// Bun.serve, and the run permission for the Docker daemon. A WebView needs
// unrestricted read and network access.
func TestSandboxCoversNetworkAPIs(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port

	run := func(perms *ramune.Permissions, script string) string {
		t.Helper()
		r, err := ramune.New(ramune.NodeCompat(), ramune.DockerModule(), ramune.WithPermissions(perms))
		if err != nil {
			t.Skipf("runtime not available: %v", err)
		}
		defer r.Close()
		v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
			var port = %d, results = [];
			function message(e) { return String(e && e.message || e); }
			// Resolves with '' when creating the object or its first event
			// is refused by the policy.
			function denied(name, create) {
				return new Promise(function(resolve) {
					var settled = false;
					function done(result) { if (!settled) { settled = true; resolve(result); } }
					function refused(e) { done(message(e).indexOf('PermissionDenied') >= 0 ? '' : name + ': ' + message(e)); }
					try {
						var emitter = create(refused);
						if (emitter && typeof emitter.on === 'function') {
							emitter.on('error', refused);
							emitter.on('connect', function() { done(name + ': connected'); });
							emitter.on('listening', function() { done(name + ': listening'); });
						} else if (emitter && typeof emitter.then === 'function') {
							emitter.then(function() { done(name + ': allowed'); }, refused);
						} else {
							done(name + ': allowed');
						}
					} catch (e) { refused(e); }
				}).then(function(result) { if (result) results.push(result); });
			}
			%s
			return results.join('\n');
		})()`, port, script))
		if err != nil {
			t.Fatal(err)
		}
		defer v.Close()
		s, _ := v.GoString()
		return s
	}

	sandboxed := run(ramune.SandboxPermissions(), `
		await denied('net.connect', function() { return require('net').connect({ host: '127.0.0.1', port: port }); });
		await denied('server.listen', function() { return require('net').createServer().listen(0); });
		// With a host, Node's listen binds after dns.lookup, so the refusal
		// is an exception nothing catches.
		await denied('server.listen with a host', function(refused) {
			process.once('uncaughtException', refused);
			return require('net').createServer().listen(0, '127.0.0.1');
		});
		await denied('dgram bind', function() { return require('dgram').createSocket('udp4').bind(0); });
		await denied('dgram send', function(refused) {
			require('dgram').createSocket('udp4').send('x', 9, '127.0.0.1', function(e) { if (e) refused(e); });
		});
		await denied('dns.lookup', function(refused) {
			return new Promise(function(resolve, reject) {
				require('dns').lookup('localhost', function(e) { e ? reject(e) : resolve(); });
			});
		});
		await denied('http2.connect', function() { return require('http2').connect('http://127.0.0.1:' + port); });
		await denied('http2 server', function() { return require('http2').createServer().listen(0); });
		await denied('Bun.serve', function() { Bun.serve({ port: 0, fetch: function() { return new Response('x'); } }); });
		await denied('dockerode', function() { var Docker = require('dockerode'); new Docker(); });
	`)
	if sandboxed != "" {
		t.Errorf("not denied as expected:\n%s", sandboxed)
	}

	only := ramune.SandboxPermissions()
	only.NetHosts = []string{"127.0.0.1:" + strconv.Itoa(port)}
	allowed := run(only, `
		await new Promise(function(resolve) {
			var socket = require('net').connect({ host: '127.0.0.1', port: port });
			socket.on('connect', function() { socket.destroy(); resolve(); });
			socket.on('error', function(e) { results.push('listed host: ' + message(e)); resolve(); });
		});
		await denied('another port', function() { return require('net').connect({ host: '127.0.0.1', port: port + 1 }); });
	`)
	if allowed != "" {
		t.Errorf("listed host:\n%s", allowed)
	}

	var p *ramune.Permissions
	if err := p.CheckNet("example.com"); err != nil {
		t.Errorf("no policy: %v", err)
	}
	if err := (&ramune.Permissions{Net: ramune.PermDenied, NetHosts: []string{"example.com:443"}}).CheckNet("example.com"); err != nil {
		t.Errorf("a lookup of a listed host: %v", err)
	}
}

// Under a policy that restricts files, Bun.build reads only files scripts
// may read and writes only into an outdir they may write.
func TestBunBuildHonorsFilePermissions(t *testing.T) {
	secretDir, allowedDir := t.TempDir(), t.TempDir()
	secret := filepath.Join(secretDir, "secret.js")
	if err := os.WriteFile(secret, []byte(`export const secret = "secret";`), 0o600); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(allowedDir, "entry.js")
	if err := os.WriteFile(entry, []byte(fmt.Sprintf(`export { secret } from %q;`, secret)), 0o600); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(allowedDir, "plain.js")
	if err := os.WriteFile(plain, []byte(`export const plain = 1;`), 0o600); err != nil {
		t.Fatal(err)
	}
	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{allowedDir}
	perms.WritePaths = []string{allowedDir}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.EvalAsync(fmt.Sprintf(`(async function() {
		var results = [];
		var imported = await Bun.build({ entrypoints: [%q] });
		if (imported.success || JSON.stringify(imported.logs).indexOf('PermissionDenied') < 0) {
			results.push('import of a file it may not read: ' + JSON.stringify(imported.logs));
		}
		try { await Bun.build({ entrypoints: [%q], outdir: %q }); results.push('wrote into an outdir it may not write'); }
		catch (e) { if (String(e && e.message || e).indexOf('PermissionDenied') < 0) results.push('outdir: ' + String(e && e.message || e)); }
		var allowed = await Bun.build({ entrypoints: [%q], outdir: %q });
		if (!allowed.success) results.push('allowed build: ' + JSON.stringify(allowed.logs));
		return results.join('\n');
	})()`, entry, plain, filepath.Join(secretDir, "out"), plain, filepath.Join(allowedDir, "out")))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); s != "" {
		t.Errorf("%s", s)
	}
	if _, err := os.Stat(filepath.Join(secretDir, "out")); err == nil {
		t.Error("Bun.build wrote into the denied outdir")
	}
}

// Paths are compared as the file system resolves them: a symbolic link in
// an allowed directory does not open the file it points to elsewhere, nor
// does "..", taken after the link before it.
func TestPermissionsResolveSymbolicLinks(t *testing.T) {
	secretDir, allowedDir := t.TempDir(), t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(allowedDir, "link.txt")); err != nil {
		t.Skipf("symbolic links: %v", err)
	}
	if err := os.Symlink(secretDir, filepath.Join(allowedDir, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	perms := &ramune.Permissions{Read: ramune.PermDenied, ReadPaths: []string{allowedDir}, Write: ramune.PermDenied, WritePaths: []string{allowedDir}}
	sep := string(filepath.Separator)
	for _, path := range []string{
		filepath.Join(allowedDir, "link.txt"),
		filepath.Join(allowedDir, "dir", "secret.txt"),
		// Built by hand: filepath.Join would drop the ".." the file system
		// takes after the link.
		allowedDir + sep + "dir" + sep + ".." + sep + filepath.Base(secretDir) + sep + "secret.txt",
	} {
		if err := perms.CheckRead(path); err == nil {
			t.Errorf("read %s allowed", path)
		}
	}
	if err := perms.CheckWrite(filepath.Join(allowedDir, "dir", "new.txt")); err == nil {
		t.Error("write through a link to another directory allowed")
	}
	if err := perms.CheckRead(filepath.Join(allowedDir, "ok.txt")); err != nil {
		t.Errorf("allowed file: %v", err)
	}
	if err := perms.CheckWrite(filepath.Join(allowedDir, "new", "file.txt")); err != nil {
		t.Errorf("new file in an allowed directory: %v", err)
	}
	// The same directory under another name, such as /var and /private/var
	// on macOS, is allowed too.
	if real, err := filepath.EvalSymlinks(allowedDir); err == nil {
		if err := perms.CheckRead(filepath.Join(real, "ok.txt")); err != nil {
			t.Errorf("allowed directory by its resolved name: %v", err)
		}
	}
}

// A link whose target does not exist yet reaches that target when a file is
// written through it, and a relative target is relative to the link's
// directory: both are checked where the file system would put the file. A
// chain of links is followed to its end; a loop is not allowed.
func TestPermissionsFollowDanglingLinks(t *testing.T) {
	root := t.TempDir()
	allowedDir, outsideDir := filepath.Join(root, "allowed"), filepath.Join(root, "outside")
	for _, dir := range []string{allowedDir, outsideDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{
		"absolute": filepath.Join(outsideDir, "missing.txt"),
		"relative": filepath.Join("..", "outside", "missing.txt"),
		"first":    "second",
		"second":   filepath.Join(outsideDir, "missing.txt"),
		"loop":     "loop",
		"inside":   "new.txt",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(allowedDir, name)); err != nil {
			t.Skipf("symbolic links: %v", err)
		}
	}
	perms := &ramune.Permissions{Read: ramune.PermDenied, ReadPaths: []string{allowedDir}, Write: ramune.PermDenied, WritePaths: []string{allowedDir}}
	for _, name := range []string{"absolute", "relative", "first", "loop"} {
		path := filepath.Join(allowedDir, name)
		if err := perms.CheckWrite(path); err == nil {
			t.Errorf("write through %s allowed", name)
		}
		if err := perms.CheckRead(path); err == nil {
			t.Errorf("read through %s allowed", name)
		}
	}
	if err := perms.CheckWrite(filepath.Join(allowedDir, "inside")); err != nil {
		t.Errorf("write through a link to a new file in the allowed directory: %v", err)
	}
}

// fs.symlink checks a relative target where the file system resolves it,
// below the link's real directory: through a link to the allowed directory
// itself, "../outside" leaves it, though it reads as inside. Writing
// through a link to a file that does not exist yet is checked where the
// file would be created.
func TestSandboxSymlinkTargets(t *testing.T) {
	root := t.TempDir()
	allowedDir, outsideDir := filepath.Join(root, "allowed"), filepath.Join(root, "outside")
	for _, dir := range []string{allowedDir, outsideDir} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outsideDir, "planted.txt"), filepath.Join(allowedDir, "planted")); err != nil {
		t.Skipf("symbolic links: %v", err)
	}
	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{allowedDir}
	perms.WritePaths = []string{allowedDir}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()

	v, err := r.Eval(fmt.Sprintf(`(function() {
		var fs = require('fs'), path = require('path'), allowed = %q;
		var results = [];
		function attempt(name, fn) {
			try {
				fn();
				results.push(name + ': allowed');
			} catch (e) {
				results.push(name + ': ' + (e.code || e.message));
			}
		}
		attempt('link to the allowed directory', function() { fs.symlinkSync(allowed, path.join(allowed, 'S')); });
		attempt('relative target through it', function() { fs.symlinkSync('../outside/x', path.join(allowed, 'S', 'L')); });
		attempt('relative target inside', function() { fs.symlinkSync('new.txt', path.join(allowed, 'S', 'N')); });
		attempt('write through a dangling link', function() { fs.writeFileSync(path.join(allowed, 'planted'), 'escaped'); });
		return results.join('\n');
	})()`, allowedDir))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := strings.Join([]string{
		"link to the allowed directory: allowed",
		"relative target through it: ERR_ACCESS_DENIED",
		"relative target inside: allowed",
		"write through a dangling link: ERR_ACCESS_DENIED",
	}, "\n")
	if got := v.String(); got != want {
		t.Errorf("results:\n%s\nwant:\n%s", got, want)
	}
	for _, name := range []string{"x", "planted.txt"} {
		if _, err := os.Lstat(filepath.Join(outsideDir, name)); err == nil {
			t.Errorf("%s was created outside the allowed directory", name)
		}
	}
}

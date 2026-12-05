package ramune_test

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

	v, err := rt.Eval(`
		require('fs').writeFileSync('/tmp/ramune_perm_all.txt', 'ok');
		var content = require('fs').readFileSync('/tmp/ramune_perm_all.txt', 'utf8');
		require('fs').rmSync('/tmp/ramune_perm_all.txt');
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
		v, err := r.EvalAsync(fmt.Sprintf(`fetch(%q).then(function(r) { return r.text(); },
			function(e) { return e.name + ': ' + e.message; })`, target))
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
	denied := "TypeError: PermissionDenied: network access to '127.0.0.1:" + port + "'"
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
	if !strings.HasPrefix(got, "TypeError: ") || !strings.Contains(got, "PermissionDenied: network access to 'localhost:"+port+"'") {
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

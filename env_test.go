package ramune_test

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/i2y/ramune"
)

// newEnvRuntime is a NodeCompat Runtime with perms, or all permissions.
func newEnvRuntime(t *testing.T, perms *ramune.Permissions) *ramune.Runtime {
	t.Helper()
	opts := []ramune.Option{ramune.NodeCompat()}
	if perms != nil {
		opts = append(opts, ramune.WithPermissions(perms))
	}
	r, err := ramune.New(opts...)
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func evalString(t *testing.T, r *ramune.Runtime, code string) string {
	t.Helper()
	v, err := r.Eval(code)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A Runtime's writes to process.env are its own: the process's environment
// and another Runtime do not see them, and its reads see the process's
// environment as it changes.
func TestProcessEnvIsTheRuntimes(t *testing.T) {
	t.Setenv("RMN_ENV_SHARED", "from the process")
	a := newEnvRuntime(t, nil)
	b := newEnvRuntime(t, nil)
	got := evalString(t, a, `
		process.env.RMN_ENV_OWN = 'a';
		process.env.RMN_ENV_SHARED = 'changed by a';
		delete process.env.RMN_ENV_NONE;
		[process.env.RMN_ENV_OWN, process.env.RMN_ENV_SHARED].join();
	`)
	if got != "a,changed by a" {
		t.Fatalf("a reads %q", got)
	}
	if got := evalString(t, b, `[process.env.RMN_ENV_OWN, process.env.RMN_ENV_SHARED].join()`); got != ",from the process" {
		t.Errorf("b reads %q", got)
	}
	if v, ok := os.LookupEnv("RMN_ENV_OWN"); ok {
		t.Errorf("the process got RMN_ENV_OWN=%q", v)
	}
	if v := os.Getenv("RMN_ENV_SHARED"); v != "from the process" {
		t.Errorf("the process's RMN_ENV_SHARED became %q", v)
	}
	t.Setenv("RMN_ENV_LATER", "set by Go")
	if got := evalString(t, a, `[process.env.RMN_ENV_LATER, Object.keys(process.env).includes('RMN_ENV_LATER')].join()`); got != "set by Go,true" {
		t.Errorf("a reads a variable the process set later as %q", got)
	}
	if got := evalString(t, a, `delete process.env.RMN_ENV_LATER; [process.env.RMN_ENV_LATER, Object.keys(process.env).includes('RMN_ENV_LATER')].join()`); got != ",false" {
		t.Errorf("a's delete of a process variable reads %q", got)
	}
	if v := os.Getenv("RMN_ENV_LATER"); v != "set by Go" {
		t.Errorf("a's delete changed the process's variable to %q", v)
	}
}

// A script reads only the variables its permissions allow, may set or
// delete no other, and its child processes get only those it may read.
func TestProcessEnvPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses /usr/bin/env")
	}
	t.Setenv("RMN_ENV_ALLOWED", "yes")
	t.Setenv("RMN_ENV_SECRET", "no")
	t.Setenv("TMPDIR", "/rmn/env/secret-tmp")
	perms := ramune.AllPermissions()
	perms.EnvVars = []string{"RMN_ENV_ALLOWED", "RMN_ENV_WRITABLE", "PATH"}
	r := newEnvRuntime(t, perms)
	got := evalString(t, r, `
		var results = [];
		var keys = Object.keys(process.env).filter(function(k) { return k.indexOf('RMN_ENV_') === 0; });
		if (keys.join() !== 'RMN_ENV_ALLOWED') results.push('keys: ' + keys.join());
		if (process.env.RMN_ENV_SECRET !== undefined || 'RMN_ENV_SECRET' in process.env) results.push('reads RMN_ENV_SECRET');
		if (Object.getOwnPropertyDescriptor(process.env, 'RMN_ENV_SECRET') !== undefined) results.push('RMN_ENV_SECRET has a descriptor');
		function denied(name, fn) {
			try { fn(); results.push(name + ': allowed'); } catch (e) {
				if (String(e && e.message || e).indexOf('PermissionDenied') < 0) results.push(name + ': ' + e);
			}
		}
		denied('set', function() { process.env.RMN_ENV_SECRET = 'x'; });
		denied('delete', function() { delete process.env.RMN_ENV_SECRET; });
		denied('define', function() { Object.defineProperty(process.env, 'RMN_ENV_SECRET', { value: 'x', writable: true, enumerable: true, configurable: true }); });
		denied('homedir', function() { require('os').homedir(); });
		process.env.RMN_ENV_WRITABLE = 'w';
		if (process.env.RMN_ENV_WRITABLE !== 'w') results.push('RMN_ENV_WRITABLE reads ' + process.env.RMN_ENV_WRITABLE);
		// os.tmpdir() reads the environment as process.env does.
		if (require('os').tmpdir() !== '/tmp') results.push('tmpdir: ' + require('os').tmpdir());
		var child = String(require('child_process').execFileSync('/usr/bin/env')).split('\n').filter(Boolean)
			.map(function(line) { return line.slice(0, line.indexOf('=')); }).sort();
		if (child.join() !== 'PATH,RMN_ENV_ALLOWED,RMN_ENV_WRITABLE') results.push('child: ' + child.join());
		results.join('\n');
	`)
	if got != "" {
		t.Errorf("%s", got)
	}
	if v := os.Getenv("RMN_ENV_SECRET"); v != "no" {
		t.Errorf("RMN_ENV_SECRET became %q", v)
	}
}

// TestProcessLoadEnvFilePermission checks process.loadEnvFile as Node's
// LoadEnvFile runs it: the permission check first, so a file it may not
// read throws ERR_ACCESS_DENIED for FileSystemRead (not the ENOENT of a
// file that cannot be read), and a file it may read loads, an empty one
// too.
func TestProcessLoadEnvFilePermission(t *testing.T) {
	allowed, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	denied, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"allowed": filepath.Join(allowed, ".env"),
		"empty":   filepath.Join(allowed, "empty.env"),
		"denied":  filepath.Join(denied, ".env"),
	}
	for name, content := range map[string]string{"allowed": "RMN_LOADENV_ALLOWED=yes\n", "empty": "", "denied": "RMN_LOADENV_DENIED=yes\n"} {
		if err := os.WriteFile(files[name], []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	filesJSON, _ := json.Marshal(files)
	r := newEnvRuntime(t, &ramune.Permissions{Read: ramune.PermDenied, ReadPaths: []string{allowed}})
	got := evalString(t, r, `(function(files) {
		function load(file) {
			try {
				process.loadEnvFile(file);
				return 'loaded';
			} catch (e) {
				// Node gives the path it checked as the resource, namespaced
				// (\\?\C:\...) on win32.
				return [e.code, e.permission, process.platform === 'win32' || e.resource === file].join(' ');
			}
		}
		return JSON.stringify([
			load(files.denied), process.env.RMN_LOADENV_DENIED === undefined,
			load(files.allowed), process.env.RMN_LOADENV_ALLOWED,
			load(files.empty),
		]);
	})(`+string(filesJSON)+`)`)
	if want := `["ERR_ACCESS_DENIED FileSystemRead true",true,"loaded","yes","loaded"]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// os.homedir() is HOME, or the user database's home directory.
func TestOSHomedirFallsBackToTheUserDatabase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("USERPROFILE")
	}
	u, err := user.Current()
	if err != nil {
		t.Skipf("no user database entry: %v", err)
	}
	r := newEnvRuntime(t, nil)
	got := evalString(t, r, `
		var os = require('os');
		process.env.HOME = '/rmn/env/home';
		var set = os.homedir();
		delete process.env.HOME;
		JSON.stringify([set, os.homedir()]);
	`)
	home, _ := json.Marshal(u.HomeDir)
	if want := `["/rmn/env/home",` + string(home) + `]`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

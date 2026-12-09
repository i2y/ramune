//go:build windows

package ramune_test

import (
	"path/filepath"
	"testing"

	"github.com/i2y/ramune"
)

// The legacy fs Windows uses shapes a permission refusal as Node's
// ERR_ACCESS_DENIED in synchronous calls, asynchronous callbacks and
// existsSync.
func TestWindowsFSPolyfillPermissionErrors(t *testing.T) {
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.txt")
	perms := ramune.SandboxPermissions()
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.EvalAsync(`new Promise(function(resolve) {
		var fs = require('fs');
		var path = ` + strconvJSON(secret) + `;
		var out = [];
		try { fs.readFileSync(path); out.push('sync allowed'); } catch (e) {
			out.push([e.code, e.permission, e.resource === path].join(','));
		}
		try { fs.existsSync(path); out.push('exists allowed'); } catch (e) {
			out.push(e.code);
		}
		fs.readFile(path, function(err) {
			out.push([err && err.code, err && err.permission, err && err.resource === path].join(','));
			resolve(out.join('|'));
		});
	})`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := "ERR_ACCESS_DENIED,FileSystemRead,true|ERR_ACCESS_DENIED|ERR_ACCESS_DENIED,FileSystemRead,true"
	if got, _ := v.GoString(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

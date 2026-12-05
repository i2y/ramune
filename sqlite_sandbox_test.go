//go:build !nosqlite

package ramune_test

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/i2y/ramune"
)

// Under a policy that restricts files, bun:sqlite opens and attaches only
// files the policy lets scripts read and write, and takes no URI file names
// or driver parameters, which would reach others.
func TestSQLiteHonorsFilePermissions(t *testing.T) {
	secretDir, allowedDir := t.TempDir(), t.TempDir()
	secretDB := filepath.Join(secretDir, "secret.db")
	db, err := sql.Open("sqlite", secretDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE t (x TEXT); INSERT INTO t VALUES ('secret')"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	perms := ramune.SandboxPermissions()
	perms.ReadPaths = []string{allowedDir}
	perms.WritePaths = []string{allowedDir}
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithPermissions(perms))
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(fmt.Sprintf(`
		var Database = require('bun:sqlite').Database;
		var secretDir = %q, secretDB = %q, allowedDir = %q, results = [];
		function denied(name, fn) {
			try { fn(); results.push(name + ': allowed'); } catch (e) {
				var message = String(e && e.message || e);
				if (!/PermissionDenied|not authorized|authorization denied/.test(message)) results.push(name + ': ' + message);
			}
		}
		denied('open', function() { new Database(secretDB); });
		denied('URI file name', function() { new Database('file:' + secretDB); });
		denied('driver parameters', function() { new Database(allowedDir + '/p.db?_pragma=query_only(1)'); });
		var db = new Database(allowedDir + '/ok.db');
		db.run("CREATE TABLE ok (x TEXT)");
		denied('ATTACH', function() { db.run("ATTACH DATABASE '" + secretDB + "' AS s"); });
		denied('VACUUM INTO', function() { db.run("VACUUM INTO '" + secretDir + "/copy.db'"); });
		var memory = new Database(':memory:');
		denied('ATTACH from memory', function() { memory.run("ATTACH DATABASE '" + secretDB + "' AS s"); });
		denied('ATTACH a parameter', function() { memory.run("ATTACH DATABASE ? AS s", [secretDB]); });
		db.run("ATTACH DATABASE '" + allowedDir + "/other.db' AS other");
		db.run("CREATE TABLE other.t (x TEXT)");
		db.run("ATTACH DATABASE ':memory:' AS scratch");
		results.join('\n');
	`, secretDir, secretDB, allowedDir))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if s, _ := v.GoString(); s != "" {
		t.Errorf("not denied as expected:\n%s", s)
	}
	if _, err := os.Stat(filepath.Join(secretDir, "copy.db")); err == nil {
		t.Error("VACUUM INTO wrote a copy")
	}
}

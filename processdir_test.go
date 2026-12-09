package ramune

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestProcessNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "process", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "process", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

// restoreWorkingDirectory changes the working directory back once t ends.
func restoreWorkingDirectory(t *testing.T) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(dir); err != nil {
			t.Errorf("restore the working directory: %v", err)
		}
	})
}

// evalString evaluates expr in r and returns its string.
func evalString(t *testing.T, r *Runtime, expr string) string {
	t.Helper()
	v, err := r.Eval(expr)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	defer v.Close()
	return v.String()
}

// process.chdir asks the read permission of the directory, as Node's
// permission model does.
func TestProcessChdirPermission(t *testing.T) {
	allowed, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	denied, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restoreWorkingDirectory(t)
	r, err := New(NodeCompat(), WithPermissions(&Permissions{Read: PermDenied, ReadPaths: []string{allowed}}))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	before := evalString(t, r, "process.cwd()")
	got := evalString(t, r, `(function() {
		try {
			process.chdir(`+strconv.Quote(denied)+`);
			return 'changed';
		} catch (e) {
			return [e.code, e.permission, e.resource === `+strconv.Quote(denied)+`].join(' ');
		}
	})()`)
	if want := "ERR_ACCESS_DENIED FileSystemRead true"; got != want {
		t.Fatalf("chdir to a directory it may not read: got %q, want %q", got, want)
	}
	if got := evalString(t, r, "process.cwd()"); got != before {
		t.Fatalf("the refused chdir changed the directory to %q", got)
	}
	if got := evalString(t, r, "process.chdir("+strconv.Quote(allowed)+"), process.cwd()"); got != allowed {
		t.Fatalf("chdir to a directory it may read: cwd %q, want %q", got, allowed)
	}
}

// The working directory and the mask are the process's: one Runtime's
// chdir is every Runtime's, and a Runtime reads the directory again after
// it.
func TestProcessChdirAcrossRuntimes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	restoreWorkingDirectory(t)
	a, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer a.Close()
	b, err := New(NodeCompat())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	start := evalString(t, a, "process.cwd()")
	if got := evalString(t, b, "process.chdir("+strconv.Quote(dir)+"), process.cwd()"); got != dir {
		t.Fatalf("cwd after chdir: got %q, want %q", got, dir)
	}
	if got := evalString(t, a, "process.cwd()"); got != dir {
		t.Fatalf("the other Runtime's cwd after the chdir: got %q, want %q (it was %q)", got, dir, start)
	}
	if got, err := os.Getwd(); err != nil || got != dir {
		t.Fatalf("the process's directory after the chdir: %q, %v; want %q", got, err, dir)
	}
	// On Windows the C library's _umask, which Node's process.umask calls
	// there, keeps _S_IREAD and _S_IWRITE (0o600) only.
	mask, want := "0o27", "23"
	if runtime.GOOS == "windows" {
		mask, want = "0o227", "128"
	}
	old := evalString(t, a, "String(process.umask("+mask+"))")
	got := evalString(t, b, "String(process.umask())")
	evalString(t, a, "String(process.umask("+old+"))")
	if got != want {
		t.Fatalf("the other Runtime's umask after umask(%s): got %s, want %s", mask, got, want)
	}
}

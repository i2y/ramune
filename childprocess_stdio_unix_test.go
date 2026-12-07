//go:build unix

package ramune

import (
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// captureStandardFDs points the test process's descriptors 1 and 2 at pipes
// while fn runs, then restores them. 'inherit' and execSync's stderr
// passthrough write to descriptors, not to the writers WithStdout and
// Withstderr install, so only descriptor redirection observes them.
func captureStandardFDs(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	oldOut, err := unix.Dup(1)
	if err != nil {
		t.Fatal(err)
	}
	oldErr, err := unix.Dup(2)
	if err != nil {
		_ = unix.Close(oldOut)
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_ = unix.Close(oldOut)
		_ = unix.Close(oldErr)
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_ = unix.Close(oldOut)
		_ = unix.Close(oldErr)
		_ = outR.Close()
		_ = outW.Close()
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		_ = unix.Dup2(oldOut, 1)
		_ = unix.Dup2(oldErr, 2)
		_ = unix.Close(oldOut)
		_ = unix.Close(oldErr)
	}
	if err := unix.Dup2(int(outW.Fd()), 1); err != nil {
		restore()
		t.Fatal(err)
	}
	if err := unix.Dup2(int(errW.Fd()), 2); err != nil {
		restore()
		t.Fatal(err)
	}
	_ = outW.Close()
	_ = errW.Close()
	defer restore()
	fn()
	// Restore before reading: the duplicated descriptor is itself a
	// writer of the pipes, so EOF cannot arrive while it is open.
	restore()
	outBytes, err := io.ReadAll(outR)
	if err != nil {
		t.Fatal(err)
	}
	errBytes, err := io.ReadAll(errR)
	if err != nil {
		t.Fatal(err)
	}
	_ = outR.Close()
	_ = errR.Close()
	return string(outBytes), string(errBytes)
}

func runChildProcessScript(t *testing.T, script string) {
	t.Helper()
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(script); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
}

func TestChildProcessAsyncSpawnInheritStdio(t *testing.T) {
	stdout, stderr := captureStandardFDs(t, func() {
		runChildProcessScript(t, `
			const cp = require('child_process');
			cp.spawn('/bin/sh', ['-c', 'printf asyncinout; printf asyncinerr >&2'], { stdio: 'inherit' });
		`)
	})
	if stdout != "asyncinout" {
		t.Fatalf("inherited stdout %q, want %q", stdout, "asyncinout")
	}
	if stderr != "asyncinerr" {
		t.Fatalf("inherited stderr %q, want %q", stderr, "asyncinerr")
	}
}

func TestChildProcessSpawnSyncInheritStdio(t *testing.T) {
	stdout, stderr := captureStandardFDs(t, func() {
		runChildProcessScript(t, `
			const cp = require('child_process');
			cp.spawnSync('/bin/sh', ['-c', 'printf syncinout; printf syncinerr >&2'], { stdio: 'inherit' });
		`)
	})
	if stdout != "syncinout" {
		t.Fatalf("inherited stdout %q, want %q", stdout, "syncinout")
	}
	if stderr != "syncinerr" {
		t.Fatalf("inherited stderr %q, want %q", stderr, "syncinerr")
	}
}

func TestChildProcessExecSyncWritesStderrToParent(t *testing.T) {
	stdout, stderr := captureStandardFDs(t, func() {
		runChildProcessScript(t, `
			const cp = require('child_process');
			const out = cp.execSync('printf childout; printf childerr >&2');
			if (String(out) !== 'childout') throw new Error('execSync stdout: ' + String(out));
		`)
	})
	if stdout != "" {
		t.Fatalf("execSync stdout reached the parent stdout %q", stdout)
	}
	if stderr != "childerr" {
		t.Fatalf("execSync stderr passthrough %q, want %q", stderr, "childerr")
	}
}

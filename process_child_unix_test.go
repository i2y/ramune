//go:build unix

package ramune

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestProcessAbortChild(t *testing.T) {
	if os.Getenv("RAMUNE_PROCESS_CHILD") != "abort" {
		return
	}
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	_ = r.Exec("process.abort()")
}

func TestProcessAbortSignal(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcessAbortChild$")
	cmd.Env = append(os.Environ(), "RAMUNE_PROCESS_CHILD=abort")
	err = cmd.Run()
	if err == nil {
		t.Fatal("aborting child exited successfully")
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("child error = %T %v", err, err)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGABRT {
		t.Fatalf("child status = %#v, want SIGABRT", exit.Sys())
	}
}

func TestProcessExecveChild(t *testing.T) {
	if os.Getenv("RAMUNE_PROCESS_CHILD") != "execve" {
		return
	}
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	if err := r.Exec(`process.execve('/bin/echo', ['/bin/echo', 'ramune-execve-ok'], { RAMUNE_EXECVE_CHILD: '1' })`); err != nil {
		t.Fatal(err)
	}
	t.Fatal("execve returned")
}

func TestProcessExecveReplacesProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcessExecveChild$")
	cmd.Env = append(os.Environ(), "RAMUNE_PROCESS_CHILD=execve")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("execve child: %v, output %q", err, out)
	}
	if strings.TrimSpace(string(out)) != "ramune-execve-ok" {
		t.Fatalf("execve child output = %q", out)
	}
}

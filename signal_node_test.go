//go:build darwin || linux

package ramune

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i2y/ramune/internal/runmain"
)

// A process of the test binary whose environment names a script runs it as
// the ramune command runs a program (runmain.Run), and exits with its exit
// code: the program of TestSignalExitOfProgram's processes.
func init() {
	path := os.Getenv("RAMUNE_TEST_SIGNAL_PROGRAM")
	if path == "" {
		return
	}
	// The program may end by SIGQUIT, whose default action writes a core.
	_ = syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{})
	code, err := os.ReadFile(path)
	if err != nil {
		os.Exit(100)
	}
	r, err := New(NodeCompat())
	if err != nil {
		os.Exit(101)
	}
	exitCode, err := runmain.Run(r, path, string(code), runmain.Main, false)
	if err != nil {
		os.Exit(102)
	}
	r.Close()
	os.Exit(exitCode)
}

func TestSignalNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "signals", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "signals", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

// A Runtime that closes stops watching the signals its scripts listened
// for: the process no longer catches them, and the count of watches that
// processKill and SignalExit read goes back.
func TestSignalWatchesStopOnClose(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer r.Close()
	signum := int(syscall.SIGUSR2)
	if hasSignalJSHandler(signum) {
		t.Fatal("SIGUSR2 is watched before the script listens")
	}
	if err := r.Exec("process.on('SIGUSR2', () => {});"); err != nil {
		t.Fatal(err)
	}
	if !hasSignalJSHandler(signum) {
		t.Fatal("SIGUSR2 is not watched while the script listens")
	}
	r.Close()
	if hasSignalJSHandler(signum) {
		t.Fatal("SIGUSR2 is still watched after Close")
	}
}

// The program the ramune command runs ends as Node's process does on a
// signal no script listens for: by the signal, at once, even while
// JavaScript runs (SignalExit, and the default action of the signals Go's
// runtime would ignore). A script's own kill of its process ends it before
// kill returns.
func TestSignalExitOfProgram(t *testing.T) {
	probe, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	probe.Close()
	program := signalProgram
	dir := t.TempDir()
	write := func(name, code string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	busy := write("busy.js", "console.log('ready'); const t = Date.now(); while (Date.now() - t < 20000) {} console.log('loop done');")
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR2, syscall.SIGQUIT} {
		t.Run(sig.String(), func(t *testing.T) {
			cmd := program(busy)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ready := make([]byte, len("ready\n"))
			if _, err := stdout.Read(ready); err != nil {
				t.Fatalf("read: %v", err)
			}
			start := time.Now()
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			if elapsed := time.Since(start); elapsed > 10*time.Second {
				t.Fatalf("the program ended %v after the signal", elapsed)
			}
			status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != sig {
				t.Fatalf("the program ended with %v (%v), not by %v", cmd.ProcessState, err, sig)
			}
		})
	}

	selfKill := write("self.js", "process.on('exit', () => console.log('exit event')); process.kill(process.pid, 'SIGTERM'); console.log('after kill');")
	out, err := program(selfKill).Output()
	if status, ok := exitStatus(err); !ok || !status.Signaled() || status.Signal() != syscall.SIGTERM {
		t.Fatalf("a program that sends itself SIGTERM ended with %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("the program ran on after its kill: %q", out)
	}

	// A program that listens for a signal gets it and goes on; its watch
	// does not keep it running.
	listening := write("listen.js", strings.Join([]string{
		"process.on('SIGTERM', (name, signum) => { console.log('got', name, signum === require('os').constants.signals.SIGTERM); process.exitCode = 3; });",
		"process.kill(process.pid, 'SIGTERM');",
		"setTimeout(() => console.log('still running'), 50);",
	}, "\n"))
	out, err = program(listening).Output()
	if status, ok := exitStatus(err); !ok || status.Signaled() || status.ExitStatus() != 3 {
		t.Fatalf("a program that listens for SIGTERM ended with %v", err)
	}
	if got := string(out); got != "got SIGTERM true\nstill running\n" {
		t.Fatalf("output %q", got)
	}
	idle := write("idle.js", "process.on('SIGINT', () => {}); console.log('done');")
	start := time.Now()
	out, err = program(idle).Output()
	if err != nil || string(out) != "done\n" || time.Since(start) > 10*time.Second {
		t.Fatalf("a program whose only handle watches SIGINT: %q, %v after %v", out, err, time.Since(start))
	}
}

// A program that listens for SIGUSR1 gets the SIGUSR1 it sends itself and
// one from another process. JavaScriptCore on Linux took SIGUSR1 for its
// garbage collector and crashed on either; it now gets a signal Ramune
// chooses (jscgc_jsc_linux.go), and writes nothing to stderr about it: no
// warning about the handler it replaces, and no error about a JSC_* variable
// that is not one of its options.
func TestSignalUSR1ReachesListener(t *testing.T) {
	probe, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	probe.Close()
	path := filepath.Join(t.TempDir(), "usr1.js")
	code := strings.Join([]string{
		"let count = 0;",
		"process.on('SIGUSR1', (name) => { console.log('got', name); if (++count === 2) process.exit(0); });",
		"process.kill(process.pid, 'SIGUSR1');",
		"setTimeout(() => {}, 20000);",
	}, "\n")
	if err := os.WriteFile(path, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := signalProgram(path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewReader(stdout)
	first, err := out.ReadString('\n')
	if first != "got SIGUSR1\n" {
		cmd.Wait()
		t.Fatalf("the SIGUSR1 the program sent itself: output %q (%v), %v, stderr %q", first, err, cmd.ProcessState, stderr.String())
	}
	if err := cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(out)
	if err := cmd.Wait(); err != nil || string(rest) != "got SIGUSR1\n" {
		t.Fatalf("a SIGUSR1 from another process: output %q, %v, stderr %q", rest, err, stderr.String())
	}
	if !jscVarsSet() && stderr.Len() != 0 {
		t.Fatalf("stderr %q", stderr.String())
	}
}

// jscVarsSet reports whether the environment has a JSC_* variable, which
// JavaScriptCore reads as one of its options and may write about to stderr.
func jscVarsSet() bool {
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "JSC_") {
			return true
		}
	}
	return false
}

// signalProgram is a process of the test binary that runs the program at
// path as the ramune command runs a program (the init function above).
func signalProgram(path string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "RAMUNE_TEST_SIGNAL_PROGRAM="+path)
	return cmd
}

func exitStatus(err error) (syscall.WaitStatus, bool) {
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		return 0, false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	return status, ok
}

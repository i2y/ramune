package ramune_test

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestAsyncSpawnStdout(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var cp = require('child_process');
			var proc = cp.spawn('echo', ['hello']);
			var out = '';
			proc.stdout.on('data', function(data) { out += data; });
			proc.on('close', function() { resolve(out.trim()); });
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	if s != "hello" {
		t.Fatalf("stdout at close: got %q", s)
	}
}

// A child that writes and exits at once loses none of its output, even
// when its exit is seen before its output is read, and 'close' follows
// 'exit' and the end of the outputs, as Node's ChildProcess emits them.
func TestAsyncSpawnOutputOfQuickExit(t *testing.T) {
	r := sharedNodeCompat(t)
	// One thread for Go code: a reader that has not run yet when the exit
	// is seen then loses its output if the pipe is closed at exit (most of
	// 100 children's outputs before the fix).
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var cp = require('child_process');
			var pending = 100;
			var problems = [];
			for (var i = 0; i < 100; i++) (function(i) {
				var proc = cp.spawn('printf', ['%s', 'out' + i]);
				var out = '';
				var order = [];
				proc.stdout.on('data', function(data) { out += data; });
				proc.stdout.on('end', function() { order.push('end'); });
				proc.on('exit', function() { order.push('exit'); });
				proc.on('close', function() {
					order.push('close');
					if (out !== 'out' + i) problems.push(i + ': output ' + JSON.stringify(out));
					if (order.join() !== 'exit,end,close') problems.push(i + ': events ' + order.join());
					if (--pending === 0) resolve(problems.join('\n'));
				});
			})(i);
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	s, _ := v.GoString()
	if s != "" {
		t.Fatal(s)
	}
}

func TestAsyncSpawnExitCode(t *testing.T) {
	r := sharedNodeCompat(t)

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var cp = require('child_process');
			var proc = cp.spawn('sh', ['-c', 'exit 42']);
			proc.on('exit', function(code) { resolve(code); });
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	f, _ := v.Float64()
	if f != 42.0 {
		t.Fatalf("expected exit code 42, got %f", f)
	}
}

// A file that cannot be exec'd is the ChildProcess's runtime error: 'error'
// with Node's ErrnoException fields, no 'exit', then 'close' with libuv's
// error as its code.
func TestAsyncSpawnErrorEvent(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var cp = require('child_process');
			var child = cp.spawn('ramune-cp-missing-4f871f2d', ['x']);
			var events = [];
			child.on('error', function(e) {
				events.push(['error', e.message, e.code, e.errno, e.syscall, e.path, e.spawnargs]);
			});
			child.on('exit', function(code, signal) { events.push(['exit', code, signal]); });
			child.on('close', function(code, signal) {
				events.push(['close', code, signal]);
				resolve(JSON.stringify({ events: events, pidUndefined: child.pid === undefined, exitCode: child.exitCode }));
			});
		})
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	errno := -2
	if runtime.GOOS == "windows" {
		errno = -4058
	}
	want := fmt.Sprintf(`{"events":[["error","spawn ramune-cp-missing-4f871f2d ENOENT","ENOENT",%d,"spawn ramune-cp-missing-4f871f2d","ramune-cp-missing-4f871f2d",["x"]],["close",%d,null]],"pidUndefined":true,"exitCode":%d}`, errno, errno, errno)
	if got := v.String(); got != want {
		t.Fatalf("spawn error events:\n got %s\nwant %s", got, want)
	}
}

// exec's timeout destroys the child's output pipes before it kills the
// shell. The command list keeps the shell separate from its sleep, and the
// close event then does not wait for the sleep that inherited the pipes, as
// Node's ChildProcess does not wait for it.
func TestAsyncSpawnTimeoutClosesOutput(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	start := time.Now()
	v, err := r.EvalAsync(`
		new Promise(function(resolve) {
			var helper = ` + strconv.Quote(os.Args[0]) + `;
			var env = Object.assign({}, process.env, { RAMUNE_TEST_CHILD_HELPER: 'sleep-parent' });
			require('child_process').exec('"' + helper + '"', { timeout: 100, env: env }, function(err, stdout, stderr) {
				resolve(JSON.stringify({
					signal: err && err.signal,
					killed: err && err.killed,
					timedOut: err && err.timedOut,
					stdout: stdout,
					stderr: stderr
				}));
			});
		})
	`)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()

	want := `{"signal":"SIGTERM","killed":true,"timedOut":true,"stdout":"","stderr":""}`
	if got := v.String(); got != want {
		t.Fatalf("timeout result:\n got %s\nwant %s", got, want)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("close waited for the descendant keeping the pipes open: %v", elapsed)
	}
}

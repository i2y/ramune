package ramune_test

import (
	"runtime"
	"testing"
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

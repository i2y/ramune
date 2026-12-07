package ramune

import (
	"strings"
	"testing"
)

// evalNodeEventsJSON runs a script that returns a JSON string in a runtime
// with the Node.js compatibility layer.
func evalNodeEventsJSON(t *testing.T, r *Runtime, script string) string {
	t.Helper()
	v, err := r.Eval(script)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	s, _ := v.GoString()
	return s
}

// TestNodeEventsLoadedOnFirstUse checks that New loads neither Node's events
// nor its stream module, that process's EventEmitter methods work before
// then for one listener per event, and that the first require of events
// makes process an EventEmitter with the listeners it had.
func TestNodeEventsLoadedOnFirstUse(t *testing.T) {
	// The default 'warning' listener is one of process's listeners.
	t.Setenv("NODE_NO_WARNINGS", "")
	r, _ := bufferTestRuntime(t, true)
	defer r.Close()
	got := evalNodeEventsJSON(t, r, `(function() {
		var util = globalThis.__ramuneUtil;
		function loaded() { return [util.isNodeLoaded('events'), util.isNodeLoaded('stream')].join(); }
		var startup = loaded();
		var seen = [];
		process.on('ramune-a', function(x, y) { seen.push('a ' + x + ' ' + y + ' ' + (this === process)); });
		var emitted = process.emit('ramune-a', 1, 2);
		var unheard = process.emit('ramune-none');
		var afterSingle = loaded();
		var EventEmitter = require('events');
		var afterRequire = loaded();
		process.emit('ramune-a', 3, 4);
		return JSON.stringify({
			startup: startup,
			emitted: emitted,
			unheard: unheard,
			afterSingle: afterSingle,
			afterRequire: afterRequire,
			seen: seen,
			instance: process instanceof EventEmitter,
			proto: Object.getPrototypeOf(Object.getPrototypeOf(process)) === EventEmitter.prototype,
			on: process.on === EventEmitter.prototype.on,
			count: process.listenerCount('ramune-a'),
			warning: process.listenerCount('warning'),
			eventsCount: process._eventsCount
		});
	})()`)
	// process's events are Node's: the newListener and removeListener
	// listeners of its signals (lib/internal/process/signal.js), the
	// default 'warning' listener, and the script's.
	want := `{"startup":"false,false","emitted":true,"unheard":false,"afterSingle":"false,false","afterRequire":"true,false",` +
		`"seen":["a 1 2 true","a 3 4 true"],"instance":true,"proto":true,"on":true,"count":1,"warning":1,"eventsCount":4}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// TestNodeEventsProcessBeforeLoad checks what loads Node's events module
// before a require of it: a second listener for an event, once, a listener
// lookup and an 'error' event nobody listens to, each of which behaves as
// EventEmitter's own method.
func TestNodeEventsProcessBeforeLoad(t *testing.T) {
	cases := []struct {
		name, script, want string
	}{
		{"second listener", `
			var log = [];
			process.on('ramune-b', function() { log.push(1); });
			process.on('ramune-b', function() { log.push(2); });
			var loaded = globalThis.__ramuneUtil.isNodeLoaded('events');
			process.emit('ramune-b');
			JSON.stringify([loaded, log, process.listenerCount('ramune-b')]);`,
			`[true,[1,2],2]`},
		{"prepend", `
			var log = [];
			process.on('ramune-c', function() { log.push('on'); });
			process.prependListener('ramune-c', function() { log.push('prepended'); });
			process.emit('ramune-c');
			JSON.stringify(log);`,
			`["prepended","on"]`},
		{"once", `
			var log = [];
			process.once('ramune-d', function(x) { log.push(x); });
			process.emit('ramune-d', 1);
			process.emit('ramune-d', 2);
			JSON.stringify([log, process.listenerCount('ramune-d')]);`,
			`[[1],0]`},
		{"unhandled error", `
			var thrown;
			try { process.emit('error', new Error('boom')); } catch (e) { thrown = e.message; }
			var text;
			try { process.emit('error', 'text'); } catch (e) { text = e.code; }
			JSON.stringify([thrown, text]);`,
			`["boom","ERR_UNHANDLED_ERROR"]`},
		{"newListener", `
			var log = [];
			process.on('newListener', function(name) { log.push(String(name)); });
			process.on('ramune-e', function() {});
			JSON.stringify(log);`,
			`["ramune-e"]`},
		{"remove", `
			var f = function() {};
			process.on('ramune-f', f);
			process.removeListener('ramune-f', f);
			JSON.stringify([process.listenerCount('ramune-f'), process.emit('ramune-f')]);`,
			`[0,false]`},
		{"invalid listener", `
			var code;
			try { process.on('ramune-g', 'nope'); } catch (e) { code = e.code; }
			JSON.stringify(code);`,
			`"ERR_INVALID_ARG_TYPE"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, _ := bufferTestRuntime(t, true)
			defer r.Close()
			if got := evalNodeEventsJSON(t, r, c.script); got != c.want {
				t.Fatalf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// TestNodeStdio checks process.stdout, process.stderr and process.stdin:
// accessors that build Node stream objects on first use, and stdout writes
// that reach the runtime's stdout.
func TestNodeStdio(t *testing.T) {
	r, stdout := bufferTestRuntime(t, true)
	defer r.Close()
	got := evalNodeEventsJSON(t, r, `(function() {
		var util = globalThis.__ramuneUtil;
		var before = util.isNodeLoaded('stream');
		var d = Object.getOwnPropertyDescriptor(process, 'stdout');
		var stream = require('stream');
		var out = process.stdout;
		var wrote = out.write('to stdout\n');
		return JSON.stringify({
			before: before,
			accessor: typeof d.get === 'function' && d.set === undefined && d.enumerable && d.configurable,
			stdout: out instanceof stream.Writable && out.fd === 1 && out === process.stdout,
			stderr: process.stderr instanceof stream.Writable && process.stderr.fd === 2,
			stdin: process.stdin instanceof stream.Readable && process.stdin.fd === 0,
			wrote: wrote
		});
	})()`)
	want := `{"before":false,"accessor":true,"stdout":true,"stderr":true,"stdin":true,"wrote":true}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if !strings.Contains(stdout.String(), "to stdout\n") {
		t.Fatalf("stdout got %q", stdout.String())
	}
}

// TestNodeStdoutOpenAfterPipe checks that a stream piped into process.stdout
// leaves it open when the stream ends, as Readable's pipe() does in Node.js.
// It looks from the stream's end listener: once an ended process.stdout
// finishes, its destroy() reopens it (dummyDestroy in Node's
// is_main_thread.js).
func TestNodeStdoutOpenAfterPipe(t *testing.T) {
	r, stdout := bufferTestRuntime(t, true)
	defer r.Close()
	err := r.Exec(`
		const { Readable } = require('stream');
		globalThis.result = 'pending';
		const source = Readable.from(['piped\n']);
		source.pipe(process.stdout);
		source.on('end', () => {
			result = String(process.stdout.writableEnded);
			process.stdout.write('after\n');
		});
	`)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatalf("RunEventLoop: %v", err)
	}
	if got := evalNodeEventsJSON(t, r, `result`); got != "false" {
		t.Fatalf("process.stdout.writableEnded after the piped stream ended: %s", got)
	}
	if got := stdout.String(); got != "piped\nafter\n" {
		t.Fatalf("stdout got %q", got)
	}
}

// TestStreamNodeCorpus1 compares events and stream with Node v26.14.0's.
func TestStreamNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "streams", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "streams", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

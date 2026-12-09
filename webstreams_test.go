package ramune_test

import (
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

func newWebStreamsRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("JS runtime not available: %v", err)
	}
	return r
}

func evalStreamScenario(t *testing.T, body string) string {
	t.Helper()
	r := newWebStreamsRuntime(t)
	defer r.Close()
	v, err := r.EvalAsync(`(async function() {
		var timeout = new Promise(function(resolve) { setTimeout(function() { resolve('TIMEOUT'); }, 5000); });
		var scenario = (async function() {
			try {
				return (await (async function() { ` + body + ` })());
			} catch (e) {
				return 'THROW:' + (e && e.name) + ':' + (e && e.message);
			}
		})();
		return await Promise.race([scenario, timeout]);
	})()`)
	if err != nil {
		t.Fatalf("EvalAsync: %v", err)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatalf("result string: %v", err)
	}
	return s
}

func requireStreamResult(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWebStreamsBackpressure(t *testing.T) {
	got := evalStreamScenario(t, `
		var pulls = 0;
		var controller;
		var rs = new ReadableStream({
			start: function(c) { controller = c; },
			pull: function(c) { pulls++; }
		}, { highWaterMark: 2 });
		await Promise.resolve();
		var reader = rs.getReader();
		var initial = controller.desiredSize + '/' + pulls;
		controller.enqueue('a');
		var afterEnqueue = controller.desiredSize;
		var first = await reader.read();
		controller.enqueue('b');
		controller.enqueue('c');
		var fullSize = controller.desiredSize;
		await reader.read();
		await Promise.resolve();
		var afterReads = controller.desiredSize;
		await reader.cancel();

		var writeResolve;
		var writes = 0;
		var ws = new WritableStream({
			write: function() { writes++; return new Promise(function(resolve) { writeResolve = resolve; }); }
		}, { highWaterMark: 1 });
		var writer = ws.getWriter();
		var readyBefore = writer.desiredSize;
		var readyResolved = false;
		writer.ready.then(function() { readyResolved = true; });
		var writePromise = writer.write('x');
		await Promise.resolve();
		var duringWrite = writer.desiredSize + '/' + readyResolved;
		writeResolve();
		await writePromise;
		await writer.ready;
		var afterWrite = writer.desiredSize + '/' + readyResolved;
		return [initial, afterEnqueue, first.value, fullSize, afterReads, readyBefore, duringWrite, afterWrite, writes].join('|');
	`)
	requireStreamResult(t, got, "2/1|1|a|0|1|1|0/true|1/true|1")
}

func TestWebStreamsPipePropagationAndAbort(t *testing.T) {
	got := evalStreamScenario(t, `
		var events = [];
		var sourceError = new Error('source failed');
		var rs = new ReadableStream({
			pull: function(c) { c.error(sourceError); },
			cancel: function(reason) { events.push('cancel:' + reason); }
		});
		var sinkError = new Error('sink failed');
		var ws = new WritableStream({
			write: function() { throw sinkError; },
			abort: function(reason) { events.push('abort:' + reason.message); }
		});
		var pipeError = await rs.pipeTo(ws).then(function() { return 'resolved'; }, function(e) { return e && e.message; });
		events.push('pipe1:' + pipeError);

		var cancelReasons = [];
		var rs2 = new ReadableStream({
			pull: function(c) { c.enqueue('x'); },
			cancel: function(reason) { cancelReasons.push(reason && reason.message); }
		});
		var ws2 = new WritableStream({
			write: function() { throw new Error('write failed'); }
		});
		var pipeError2 = await rs2.pipeTo(ws2).then(function() { return 'resolved'; }, function(e) { return e && e.message; });
		events.push('pipe2:' + pipeError2 + '/' + cancelReasons.join(','));

		var ac = new AbortController();
		var rs3 = new ReadableStream({ cancel: function(reason) { events.push('abortCancel:' + (reason && reason.name)); } });
		var ws3 = new WritableStream({ abort: function(reason) { events.push('abortAbort:' + (reason && reason.name)); } });
		var pipe3 = rs3.pipeTo(ws3, { signal: ac.signal });
		ac.abort();
		var pipeError3 = await pipe3.then(function() { return 'resolved'; }, function(e) { return e && e.name; });
		events.push('pipe3:' + pipeError3);
		return events.join('|');
	`)
	requireStreamResult(t, got, "abort:source failed|pipe1:source failed|pipe2:write failed/write failed|abortAbort:AbortError|abortCancel:AbortError|pipe3:AbortError")
}

func TestWebStreamsByteTeeClonesChunks(t *testing.T) {
	got := evalStreamScenario(t, `
		var rs = new ReadableStream({
			type: 'bytes',
			start: function(c) {
				c.enqueue(new Uint8Array([1, 2, 3]));
				c.close();
			}
		});
		var branches = rs.tee();
		var a = branches[0].getReader();
		var b = branches[1].getReader();
		var ar = await a.read();
		var br = await b.read();
		ar.value[0] = 99;
		return [ar.value[0], br.value[0], br.value[1], ar.done, br.done].join('|');
	`)
	requireStreamResult(t, got, "99|1|2|false|false")
}

func TestWebStreamsBYOBReadMin(t *testing.T) {
	got := evalStreamScenario(t, `
		var controller;
		var rs = new ReadableStream({
			type: 'bytes',
			start: function(c) { controller = c; }
		});
		var reader = rs.getReader({ mode: 'byob' });
		var view = new Uint8Array(6);
		var settled = false;
		var readPromise = reader.read(view, { min: 4 }).then(function(result) {
			settled = true;
			return result;
		});
		controller.enqueue(new Uint8Array([1, 2]));
		await Promise.resolve();
		await Promise.resolve();
		var beforeMore = settled;
		controller.enqueue(new Uint8Array([3, 4]));
		var result = await readPromise;
		return [beforeMore, result.value.length, Array.prototype.join.call(result.value, ','), view.buffer.byteLength].join('|');
	`)
	requireStreamResult(t, got, "false|4|1,2,3,4|0")
}

func TestWebStreamsAsyncIteratorReturn(t *testing.T) {
	got := evalStreamScenario(t, `
		var cancelReasons = [];
		var rs = new ReadableStream({
			pull: function(c) { c.enqueue('chunk'); },
			cancel: function(reason) { cancelReasons.push(String(reason)); }
		});
		var count = 0;
		for await (var chunk of rs) {
			count++;
			if (count === 2) break;
		}
		await Promise.resolve();
		return [count, cancelReasons.join(',')].join('|');
	`)
	requireStreamResult(t, got, "2|undefined")
}

func TestWebStreamsReadableStreamFrom(t *testing.T) {
	got := evalStreamScenario(t, `
		var rs = ReadableStream.from((async function*() {
			yield 'a';
			yield 'b';
		})());
		var reader = rs.getReader();
		var one = await reader.read();
		var two = await reader.read();
		var three = await reader.read();
		return [one.value, two.value, three.done].join('|');
	`)
	requireStreamResult(t, got, "a|b|true")
}

// TestWebStreamsReadableStreamFromConversion checks the conversion of
// from()'s argument to an async_sequence<any>: a value that is not an
// object throws a TypeError, strings included, and an object is opened
// through its async iterator method, else its iterator method.
func TestWebStreamsReadableStreamFromConversion(t *testing.T) {
	got := evalStreamScenario(t, `
		var out = [];
		['abc', 1, true, null, undefined, Symbol('s'), {}].forEach(function(value) {
			try {
				ReadableStream.from(value);
				out.push('ok');
			} catch (e) {
				out.push(e.name);
			}
		});
		var lookups = [];
		var iterable = {};
		Object.defineProperty(iterable, Symbol.asyncIterator, { get: function() { lookups.push('async'); return undefined; } });
		Object.defineProperty(iterable, Symbol.iterator, { get: function() { lookups.push('sync'); return undefined; } });
		try { ReadableStream.from(iterable); } catch (e) { out.push(e.name); }
		var source = new ReadableStream({ start: function(c) { c.enqueue('x'); c.close(); } });
		var reader = ReadableStream.from(source).getReader();
		var first = await reader.read();
		var stringObject = ReadableStream.from(new String('hi')).getReader();
		var h = await stringObject.read();
		return out.join(',') + '|' + lookups.join(',') + '|' + first.value + '|' + h.value;
	`)
	requireStreamResult(t, got, "TypeError,TypeError,TypeError,TypeError,TypeError,TypeError,TypeError,TypeError|async,sync|x|h")
}

func TestWebStreamsTransformCancelHook(t *testing.T) {
	got := evalStreamScenario(t, `
		var reason = new Error('stop');
		var seen = [];
		var ts = new TransformStream({
			cancel: function(r) { seen.push(r === reason ? 'same' : String(r)); }
		});
		var writer = ts.writable.getWriter();
		await ts.readable.cancel(reason);
		await writer.closed.then(function() { seen.push('writerClosed'); }, function(e) { seen.push('writerRejected:' + (e === reason)); });
		return seen.join('|');
	`)
	requireStreamResult(t, got, "same|writerRejected:true")
}

func TestWebStreamsIDLShape(t *testing.T) {
	got := evalStreamScenario(t, `
		function desc(obj, prop) { return Object.getOwnPropertyDescriptor(obj, prop); }
		function tag(fn) { return Object.prototype.toString.call(fn); }
		var results = [];
		results.push(ReadableStream.name);
		results.push(ReadableStream.length);
		results.push(desc(globalThis, 'ReadableStream').enumerable);
		results.push(desc(ReadableStream.prototype, Symbol.toStringTag).enumerable);
		results.push(tag(new ReadableStream()));
		results.push(desc(ReadableStream.prototype, 'locked').get === undefined);
		try { ReadableStream(); results.push('noThrow'); } catch (e) { results.push(e.name); }
		try { new ReadableStreamDefaultController(); results.push('controllerNoThrow'); } catch (e) { results.push(e.name); }
		results.push(typeof ReadableStream.prototype.cancel);
		results.push(ReadableStream.prototype.cancel.length);
		results.push(ReadableStream.prototype.cancel.name);
		results.push(desc(WritableStreamDefaultWriter.prototype, 'closed') !== undefined);
		results.push(desc(WritableStreamDefaultController.prototype, 'signal') !== undefined);
		var countSize = new CountQueuingStrategy({ highWaterMark: 1 }).size;
		results.push(countSize.length);
		results.push(countSize.name);
		return results.join('|');
	`)
	wantPrefix := "ReadableStream|0|false|false|[object ReadableStream]|false|TypeError|TypeError|function|0|cancel|true|true|0|size"
	if got != wantPrefix {
		if !strings.HasPrefix(got, "THROW:") && got != "TIMEOUT" {
			t.Fatalf("got %q, want %q", got, wantPrefix)
		}
		t.Fatalf("scenario did not complete: %q", got)
	}
}

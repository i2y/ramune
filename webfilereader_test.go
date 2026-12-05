package ramune_test

import (
	"testing"

	"github.com/i2y/ramune"
)

func TestFileReader(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []ramune.Option
	}{
		{"NodeCompat", []ramune.Option{ramune.NodeCompat()}},
		{"WithWinterTC", []ramune.Option{ramune.WithWinterTC()}},
		// fetch alone installs no btoa: FileReader encodes data URLs itself.
		{"WithFetch", []ramune.Option{ramune.WithFetch()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newWebEventsRuntime(t, tc.opts...)
			defer r.Close()
			runWebEventsScript(t, r, `
				function bytes() { return new Uint8Array(Array.prototype.slice.call(arguments)); }
				function read(method, blob, encoding) {
					return new Promise(function(resolve) {
						var reader = new FileReader();
						var events = [];
						['loadstart', 'progress', 'load', 'error', 'abort', 'loadend'].forEach(function(type) {
							reader.addEventListener(type, function(e) {
								events.push(type + ' ' + e.loaded + '/' + e.total);
								if (type === 'loadend') resolve({ reader: reader, events: events.join(', ') });
							});
						});
						if (encoding === undefined) reader[method](blob); else reader[method](blob, encoding);
						checkEq(reader.readyState, FileReader.LOADING, method + ': readyState while reading');
						checkEq(reader.result, null, method + ': result while reading');
					});
				}
				var latin1 = new Blob([bytes(0x63, 0x61, 0x66, 0xE9)], { type: 'text/plain;charset=iso-8859-1' });
				Promise.all([
					read('readAsText', latin1).then(function(r) {
						checkEq(r.reader.result, 'caf' + String.fromCharCode(0xE9), 'readAsText: the charset of the type');
						checkEq(r.events, 'loadstart 0/4, progress 4/4, load 4/4, loadend 4/4', 'readAsText: events');
						checkEq(r.reader.readyState, FileReader.DONE, 'readAsText: readyState after reading');
					}),
					read('readAsText', latin1, 'utf-8').then(function(r) {
						checkEq(r.reader.result, 'caf' + String.fromCharCode(0xFFFD), 'readAsText: the encoding argument');
					}),
					read('readAsText', new Blob([bytes(0xFF, 0xFE, 0x68, 0x00)], { type: 'text/plain;charset=utf-8' })).then(function(r) {
						checkEq(r.reader.result, 'h', 'readAsText: a byte order mark');
					}),
					read('readAsDataURL', new Blob(['hi'])).then(function(r) {
						checkEq(r.reader.result, 'data:application/octet-stream;base64,aGk=', 'readAsDataURL without a type');
					}),
					read('readAsDataURL', new Blob(['hello'], { type: 'text/plain' })).then(function(r) {
						checkEq(r.reader.result, 'data:text/plain;base64,aGVsbG8=', 'readAsDataURL with a type');
					}),
					read('readAsDataURL', new Blob([])).then(function(r) {
						checkEq(r.reader.result, 'data:application/octet-stream;base64,', 'readAsDataURL of an empty Blob');
						checkEq(r.events, 'loadstart 0/0, load 0/0, loadend 0/0', 'an empty Blob: no progress event');
					}),
					read('readAsArrayBuffer', new Blob([bytes(1, 2, 3)])).then(function(r) {
						check(r.reader.result instanceof ArrayBuffer, 'readAsArrayBuffer: an ArrayBuffer');
						checkEq(Array.prototype.join.call(new Uint8Array(r.reader.result)), '1,2,3', 'readAsArrayBuffer: the bytes');
					}),
					read('readAsBinaryString', new Blob([bytes(0, 0x80, 0xFF)])).then(function(r) {
						checkEq(r.reader.result, String.fromCharCode(0, 0x80, 0xFF), 'readAsBinaryString');
					}),
					new Promise(function(resolve) {
						var reader = new FileReader();
						var events = [];
						reader.onload = function() { events.push('load'); };
						reader.onabort = function(e) { events.push('abort ' + reader.readyState); };
						reader.onloadend = function() { events.push('loadend'); };
						reader.readAsText(new Blob(['abc']));
						var threw = null;
						try { reader.readAsText(new Blob(['abc'])); } catch (e) { threw = e; }
						check(threw instanceof DOMException && threw.name === 'InvalidStateError', 'a second read while loading throws InvalidStateError');
						reader.abort();
						checkEq(events.join(', '), 'abort 2, loadend', 'abort() fires abort and loadend at once');
						checkEq(reader.result, null, 'result after abort()');
						setTimeout(function() {
							checkEq(events.join(', '), 'abort 2, loadend', 'an aborted read fires no more events');
							resolve();
						}, 10);
					}),
					new Promise(function(resolve) {
						var reader = new FileReader();
						var order = [];
						reader.onloadstart = function() {
							order.push('loadstart');
							Promise.resolve().then(function() { order.push('microtask'); });
						};
						reader.onprogress = function() { order.push('progress'); };
						reader.onloadend = function() {
							checkEq(order.join(', '), 'loadstart, microtask, progress', 'microtasks run between the read tasks');
							resolve();
						};
						reader.readAsArrayBuffer(new Blob(['x']));
					})
				]).then(function() { globalThis.__fileReaderDone = true; });
			`)
			if got := mustEvalString(t, r, "String(globalThis.__fileReaderDone)"); got != "true" {
				t.Fatal("the FileReader scenarios did not finish")
			}
		})
	}
}

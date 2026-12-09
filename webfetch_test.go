package ramune_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

func newWebFetchRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	return r
}

func runWebFetchScript(t *testing.T, r *ramune.Runtime, script string) {
	t.Helper()
	wrapped := `(async function() {
		var __errors = [];
		function check(cond, msg) { if (!cond) __errors.push(msg); }
		function checkEq(actual, expected, msg) {
			if (!Object.is(actual, expected)) __errors.push(msg + ': expected ' + String(expected) + ', got ' + String(actual));
		}
		function checkThrows(cls, fn, msg) {
			try { fn(); __errors.push(msg + ': did not throw'); }
			catch (e) { if (!(e instanceof cls)) __errors.push(msg + ': wrong exception ' + e); }
		}
		async function checkRejects(cls, promise, msg) {
			try { await promise; __errors.push(msg + ': did not reject'); }
			catch (e) { if (!(e instanceof cls)) __errors.push(msg + ': wrong rejection ' + e); }
		}
		try {
` + script + `
		} catch (e) {
			__errors.push('uncaught exception: ' + e + (e && e.stack ? '\n' + e.stack : ''));
		}
		return __errors.join("\n");
	})()`
	v, err := r.EvalAsync(wrapped)
	if err != nil {
		t.Fatalf("eval async: %v", err)
	}
	defer v.Close()
	s, _ := v.GoString()
	if s != "" {
		t.Fatalf("JS assertions failed:\n%s", s)
	}
}

func TestWebHeadersConformance(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var h = new Headers([
			['xylophone-header', '1'], ['best-header', '2'], ['set-cookie', '3'],
			['a-cool-header', '4'], ['set-cookie', '5'], ['a-cool-header', '6'], ['best-header', '7']
		]);
		checkEq(JSON.stringify(Array.from(h)), JSON.stringify([
			['a-cool-header', '4, 6'], ['best-header', '2, 7'], ['set-cookie', '3'], ['set-cookie', '5'], ['xylophone-header', '1']
		]), 'headers iterate sorted with set-cookie uncombined');
		checkEq(h.get('best-header'), '2, 7', 'get combines values');
		checkEq(JSON.stringify(h.getSetCookie()), JSON.stringify(['3', '5']), 'getSetCookie');

		var live = new Headers({'foo': '2', 'baz': '1', 'BAR': '0', 'quux': '3'});
		var keys = [];
		for (var pair of live) {
			keys.push(pair[0]);
			if (pair[0] === 'baz') live.append('abc', '-1');
		}
		checkEq(keys.join(','), 'bar,baz,baz,foo,quux', 'iteration remains live');

		checkThrows(TypeError, function() { h.append('bad name', 'x'); }, 'invalid header name rejected');
		checkThrows(TypeError, function() { h.append('x', 'a\nb'); }, 'invalid header value rejected');
		h.append('x-trim', ' \t\r\nvalue\r\n\t ');
		checkEq(h.get('x-trim'), 'value', 'header values normalized');

		var imm = Response.error().headers;
		checkThrows(TypeError, function() { imm.set('x', 'y'); }, 'immutable guard set');
		checkThrows(TypeError, function() { imm.append('x', 'y'); }, 'immutable guard append');
		checkThrows(TypeError, function() { imm.delete('x'); }, 'immutable guard delete');

		var nc = new Request('https://example.com/', {mode: 'no-cors'}).headers;
		nc.set('content-type', 'text/plain');
		checkEq(nc.get('content-type'), 'text/plain', 'no-cors safelisted content-type');
		nc.set('x-unsafe', '1');
		checkEq(nc.get('x-unsafe'), null, 'no-cors rejects unsafelisted name');
		nc.set('content-type', 'text/html');
		checkEq(nc.get('content-type'), 'text/plain', 'no-cors rejects unsafelisted content type');
	`)
}

func TestWebRequestConformance(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var req = new Request('https://example.com/path?q=1');
		checkEq(req.method, 'GET', 'default method');
		checkEq(req.url, 'https://example.com/path?q=1', 'default url');
		checkEq(req.destination, '', 'default destination');
		checkEq(req.referrer, 'about:client', 'default referrer');
		checkEq(req.referrerPolicy, '', 'default referrerPolicy');
		checkEq(req.mode, 'cors', 'default mode');
		checkEq(req.credentials, 'same-origin', 'default credentials');
		checkEq(req.cache, 'default', 'default cache');
		checkEq(req.redirect, 'follow', 'default redirect');
		checkEq(req.integrity, '', 'default integrity');
		checkEq(req.keepalive, false, 'default keepalive');
		checkEq(req.duplex, 'half', 'default duplex');
		check(req.signal instanceof AbortSignal, 'signal is AbortSignal');

		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'TRACE'}); }, 'forbidden method');
		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'IN VALID'}); }, 'invalid method token');
		checkEq(new Request('https://example.com/', {method: 'delete'}).method, 'DELETE', 'method normalized');
		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'GET', body: 'x'}); }, 'GET body rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'HEAD', body: 'x'}); }, 'HEAD body rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {mode: 'navigate'}); }, 'navigate rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {window: {}}); }, 'non-null window rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {cache: 'only-if-cached', mode: 'cors'}); }, 'only-if-cached mode rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {priority: 'bad'}); }, 'bad priority rejected');
		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'POST', body: new ReadableStream()}); }, 'stream requires duplex');
		checkThrows(TypeError, function() { new Request('https://example.com/', {method: 'POST', body: new ReadableStream(), duplex: 'full'}); }, 'bad duplex rejected');

		var ctrl = new AbortController();
		var followed = new Request('https://example.com/', {signal: ctrl.signal});
		check(!followed.signal.aborted, 'dependent signal initially unaborted');
		ctrl.abort('stop');
		check(followed.signal.aborted, 'dependent signal follows init signal');
		checkEq(followed.signal.reason, 'stop', 'dependent signal preserves reason');

		var original = new Request('https://example.com/', {method: 'POST', body: 'one'});
		var copy = new Request(original);
		check(original.bodyUsed, 'input request disturbed by copying constructor');
		var clone = copy.clone();
		checkEq(await copy.text(), 'one', 'request constructor copies body');
		checkEq(await clone.text(), 'one', 'request clone body');
	`)
}

func TestWebResponseConformance(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		checkThrows(RangeError, function() { new Response('', {status: 199}); }, 'status low range');
		checkThrows(RangeError, function() { new Response('', {status: 600}); }, 'status high range');
		checkThrows(TypeError, function() { new Response('', {statusText: 'bad\n'}); }, 'statusText validation');
		[204, 205, 304].forEach(function(status) {
			checkThrows(TypeError, function() { new Response('x', {status: status}); }, 'null body status ' + status);
		});
		var plain = new Response('x', {status: 418, statusText: 'Fine'});
		checkEq(plain.type, 'default', 'default type');
		checkEq(plain.url, '', 'default url');
		checkEq(plain.redirected, false, 'default redirected');
		checkEq(plain.status, 418, 'status');
		checkEq(plain.ok, false, 'ok false outside 2xx');
		checkEq(plain.statusText, 'Fine', 'statusText');

		var err = Response.error();
		checkEq(err.type, 'error', 'error type');
		checkEq(err.status, 0, 'error status');
		checkEq(err.body, null, 'error body null');
		var red = Response.redirect('https://example.com/next', 307);
		checkEq(red.status, 307, 'redirect status');
		checkEq(red.headers.get('location'), 'https://example.com/next', 'redirect location');
		checkEq(red.body, null, 'redirect body null');
		checkThrows(RangeError, function() { Response.redirect('https://example.com/', 200); }, 'bad redirect status');
		var js = Response.json({a: 1}, {status: 202});
		checkEq(js.status, 202, 'json status');
		checkEq(js.headers.get('content-type'), 'application/json', 'json content type');
		checkEq((await js.json()).a, 1, 'json body');

		var source = new Response('clone me');
		var clone = source.clone();
		checkEq(await source.text(), 'clone me', 'clone original body');
		checkEq(await clone.text(), 'clone me', 'clone cloned body');
	`)
}

func TestWebBodyConformance(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var res = new Response('abc');
		check(res.body instanceof ReadableStream, 'body is a ReadableStream');
		checkEq(res.bodyUsed, false, 'initial bodyUsed');
		checkEq(await res.text(), 'abc', 'text body');
		checkEq(res.bodyUsed, true, 'bodyUsed after text');
		await checkRejects(TypeError, res.arrayBuffer(), 'consuming used body');

		var locked = new Response('abc');
		locked.body.getReader();
		await checkRejects(TypeError, locked.text(), 'consuming locked body');
		checkEq(locked.bodyUsed, false, 'bodyUsed remains false when merely locked');

		var bytes = new Uint8Array([0xff, 0, 65]);
		var bin = new Response(bytes);
		var out = new Uint8Array(await bin.arrayBuffer());
		checkEq(JSON.stringify(Array.from(out)), JSON.stringify([0xff, 0, 65]), 'binary body preserved');
		var asBytes = await new Response(bytes).bytes();
		check(asBytes instanceof Uint8Array, 'bytes returns Uint8Array');
		checkEq(JSON.stringify(Array.from(asBytes)), JSON.stringify([0xff, 0, 65]), 'bytes body preserved');

		var url = new Response('a=1&a=2&b=x+y', {headers: {'content-type': 'application/x-www-form-urlencoded;charset=UTF-8'}});
		var fd1 = await url.formData();
		checkEq(fd1.getAll('a').join(','), '1,2', 'urlencoded formData repeated');
		checkEq(fd1.get('b'), 'x y', 'urlencoded formData decoding');

		var fdIn = new FormData();
		fdIn.append('name', 'value');
		fdIn.append('file', new Blob(['abc'], {type: 'text/plain'}), 'a.txt');
		var multipart = new Response(fdIn);
		check((multipart.headers.get('content-type') || '').indexOf('multipart/form-data; boundary=') === 0, 'multipart content type');
		var fdOut = await multipart.formData();
		checkEq(fdOut.get('name'), 'value', 'multipart string entry');
		var file = fdOut.get('file');
		check(file instanceof File, 'multipart file entry is File');
		checkEq(file.name, 'a.txt', 'multipart filename');
		checkEq(await file.text(), 'abc', 'multipart file bytes');
		await checkRejects(TypeError, new Response('x', {headers: {'content-type': 'text/plain'}}).formData(), 'formData wrong type');

		var typed = new Response(new Blob(['x'], {type: 'text/custom'}));
		checkEq(typed.headers.get('content-type'), 'text/custom', 'blob body content type extracted');
		var asBlob = await typed.blob();
		checkEq(asBlob.type, 'text/custom', 'blob() type from content-type');
	`)
}

// TestWebBodyBufferSources covers each kind of BufferSource as a body: the
// body is a copy of the bytes the source covers, a view on a
// SharedArrayBuffer is not a BufferSource, and a SharedArrayBuffer itself
// is not one either, so it becomes a string.
func TestWebBodyBufferSources(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		function list(u8) { return JSON.stringify(Array.from(u8)); }
		var backing = new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]);
		var sources = [
			['Uint8Array subarray', backing.subarray(2, 5), [3, 4, 5]],
			['Int16Array', new Int16Array(backing.buffer, 2, 2), [3, 4, 5, 6]],
			['DataView', new DataView(backing.buffer, 1, 3), [2, 3, 4]],
			['ArrayBuffer', backing.buffer.slice(4), [5, 6, 7, 8]],
			['empty view', new Uint8Array(0), []]
		];
		for (var i = 0; i < sources.length; i++) {
			var name = sources[i][0], source = sources[i][1], expected = JSON.stringify(sources[i][2]);
			var response = new Response(source);
			var request = new Request('http://example.com/', { method: 'POST', body: source });
			checkEq(response.headers.get('content-type'), null, name + ': no content type');
			checkEq(list(await response.bytes()), expected, name + ': Response body');
			checkEq(list(await request.bytes()), expected, name + ': Request body');
		}

		var source = new Uint8Array([10, 20, 30]);
		var copied = new Response(source);
		source[0] = 99;
		checkEq(list(await copied.bytes()), '[10,20,30]', 'the body is a copy');

		if (typeof ArrayBuffer.prototype.transfer === 'function') {
			var detachedBuffer = new ArrayBuffer(4);
			var view = new Uint8Array(detachedBuffer);
			detachedBuffer.transfer();
			checkEq(list(await new Response(detachedBuffer).bytes()), '[]', 'detached ArrayBuffer');
			checkEq(list(await new Response(view).bytes()), '[]', 'view on a detached ArrayBuffer');
		}

		checkEq(await new Response({}).text(), '[object Object]', 'an object that is no BodyInit becomes a string');

		var nativeShared = typeof SharedArrayBuffer === 'function' &&
			(Object.getOwnPropertyDescriptor(SharedArrayBuffer.prototype, 'byteLength') || {}).get;
		if (nativeShared) {
			var shared = new SharedArrayBuffer(4);
			checkThrows(TypeError, function() { new Response(new Uint8Array(shared)); }, 'view on a SharedArrayBuffer');
			checkThrows(TypeError, function() { new Response(new DataView(shared)); }, 'DataView on a SharedArrayBuffer');
			checkEq(await new Response(shared).text(), '[object SharedArrayBuffer]', 'a SharedArrayBuffer becomes a string');
		}
	`)
}

func TestWebBlobFileFormDataConformance(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var invalid = new Blob([new Uint8Array([0xff])]);
		var invalidBytes = new Uint8Array(await invalid.arrayBuffer());
		checkEq(invalidBytes[0], 0xff, 'Blob preserves non-UTF8 byte');
		checkEq(invalid.size, 1, 'Blob byte size');

		var combo = new Blob(['ab', new Uint8Array([0, 255]), new Blob(['cd'])]);
		checkEq(combo.size, 6, 'combined Blob size');
		checkEq(JSON.stringify(Array.from(await combo.bytes())), JSON.stringify([97,98,0,255,99,100]), 'combined Blob bytes');

		var sliceBase = new Blob(['abcdef']);
		checkEq(await sliceBase.slice(-3).text(), 'def', 'negative slice start');
		checkEq(await sliceBase.slice(1, 99).text(), 'bcdef', 'out-of-range slice end');
		checkEq(await sliceBase.slice(4, 2).text(), '', 'reversed slice empty');
		checkEq(new Blob([], {type: 'Text/PLAIN'}).type, 'text/plain', 'type lowercased');
		checkEq(new Blob([], {type: 'text/plain\u0100'}).type, '', 'out-of-range type empty');
		checkEq(sliceBase.slice(0, 2, 'TEXT/X').type, 'text/x', 'slice type normalized');

		var fileBits = new File(['abc'], 'name.txt', {type: 'text/plain', lastModified: 123});
		check(fileBits instanceof Blob, 'File extends Blob');
		checkEq(fileBits.name, 'name.txt', 'File name');
		checkEq(fileBits.lastModified, 123, 'File lastModified');
		checkEq(await fileBits.text(), 'abc', 'File contents');

		var fd = new FormData();
		fd.append('b', new Blob(['x'], {type: 'text/plain'}));
		fd.append('b', 'tail');
		fd.set('a', 'first');
		var converted = fd.getAll('b')[0];
		check(converted instanceof File, 'append converts Blob to File');
		checkEq(converted.name, 'blob', 'default blob filename');
		checkEq(converted.type, 'text/plain', 'converted file type');
		fd.append('named', new Blob(['y']), 'x.bin');
		checkEq(fd.get('named').name, 'x.bin', 'explicit blob filename');
		checkEq(fd.getAll('b').length, 2, 'getAll ordering length');
		fd.delete('a');
		checkEq(fd.has('a'), false, 'delete/has');
		checkEq(Array.from(fd.keys()).join(','), 'b,b,named', 'FormData iteration order');

		// A filename makes a new File over the same bytes that keeps a
		// File's type and last modified time.
		var original = new File(['z'], 'name', {type: 'text/x', lastModified: 123});
		fd.set('renamed', original, 'custom name');
		var renamed = fd.get('renamed');
		check(renamed !== original, 'filename makes a new File');
		checkEq(renamed.name, 'custom name', 'renamed File name');
		checkEq(renamed.type, 'text/x', 'renamed File type');
		checkEq(renamed.lastModified, 123, 'renamed File lastModified');
		checkEq(await renamed.text(), 'z', 'renamed File contents');
		fd.set('kept', original);
		check(fd.get('kept') === original, 'a File without filename is kept');
	`)
}

func TestWebIDLShapeFetchAndFile(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		['Headers', 'Request', 'Response', 'Blob', 'File', 'FormData'].forEach(function(name) {
			var ctor = globalThis[name];
			checkEq(ctor.name, name, name + ' constructor name');
			checkThrows(TypeError, function() { ctor(); }, name + ' without new');
			checkEq(Object.prototype.toString.call(ctor.prototype), '[object ' + name + ']', name + ' prototype class string');
			var d = Object.getOwnPropertyDescriptor(globalThis, name);
			check(d && !d.enumerable && d.writable && d.configurable, name + ' global property descriptor');
		});
		checkEq(Object.getOwnPropertyDescriptor(Blob.prototype, 'size').get instanceof Function, true, 'Blob size on prototype');
		checkThrows(TypeError, function() { Headers.prototype.get.call({}, 'x'); }, 'Headers method wrong this');
		checkThrows(TypeError, function() { Object.getOwnPropertyDescriptor(Blob.prototype, 'size').get.call({}); }, 'Blob getter wrong this');
		await checkRejects(TypeError, Response.prototype.text.call({}), 'Body method wrong this');
	`)
}

func TestWebFetchTransportConformance(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Test", "fetch")
		w.Write(body)
	}))
	defer srv.Close()

	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, fmt.Sprintf(`
		var response = await fetch(%q, {method: 'POST', body: new Uint8Array([0xff, 0, 65])});
		checkEq(response.type, 'basic', 'fetch response type');
		checkEq(response.url, %q, 'fetch response url');
		checkEq(response.headers.get('x-test'), 'fetch', 'fetch response header');
		checkThrows(TypeError, function() { response.headers.append('x', 'y'); }, 'fetch response headers immutable');
		// The clone copies the immutable header list as is.
		var clone = response.clone();
		checkEq(clone.headers.get('x-test'), 'fetch', 'clone header');
		checkThrows(TypeError, function() { clone.headers.append('x', 'y'); }, 'clone headers immutable');
		var bytes = await response.bytes();
		checkEq(JSON.stringify(Array.from(bytes)), JSON.stringify([0xff, 0, 65]), 'fetch binary round trip');
		checkEq(JSON.stringify(Array.from(await clone.bytes())), JSON.stringify([0xff, 0, 65]), 'clone body');
	`, srv.URL, srv.URL+"/"))
}

// fetch() sends text, bytes and streamed bodies byte for byte, keeps every
// Set-Cookie field of the response, reports the reason phrase as statusText,
// reads large bodies to the end, and rejects with the signal's abort reason.
func TestWebFetchTransportBodiesAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/large":
			big := make([]byte, 4<<20)
			for i := range big {
				big[i] = byte(i % 251)
			}
			w.Write(big)
		case "/cookies":
			w.Header().Add("Set-Cookie", "a=1")
			w.Header().Add("Set-Cookie", "b=2")
			w.Header().Add("X-Multi", "x")
			w.Header().Add("X-Multi", "y")
			w.WriteHeader(201)
		default:
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Request-Header", r.Header.Get("X-Test"))
			w.Write(body)
		}
	}))
	defer srv.Close()

	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, fmt.Sprintf(`
		var base = %q;
		function hex(bytes) { return Array.from(bytes, function(b) { return b.toString(16).padStart(2, '0'); }).join(''); }

		var text = await fetch(base + '/echo', { method: 'POST', body: 'h\u00E9llo', headers: { 'x-test': 'yes' } });
		checkEq(hex(await text.bytes()), '68c3a96c6c6f', 'text body as UTF-8');
		checkEq(text.headers.get('x-request-header'), 'yes', 'request header');
		checkEq(text.statusText, 'OK', 'statusText is the reason phrase');

		var bytes = await fetch(base + '/echo', { method: 'POST', body: new Uint8Array([0xff, 0x00, 0x80]) });
		checkEq(hex(await bytes.bytes()), 'ff0080', 'byte body');

		var stream = new ReadableStream({
			start: function(c) {
				c.enqueue(new Uint8Array([0xff, 0xfe]));
				c.enqueue(new Uint8Array([0x00, 0x41]));
				c.close();
			}
		});
		var streamed = await fetch(base + '/echo', { method: 'POST', body: stream, duplex: 'half' });
		checkEq(hex(await streamed.bytes()), 'fffe0041', 'streamed body');

		var input = new Request(base + '/echo', { method: 'POST', body: 'from a request' });
		var viaRequest = await fetch(input);
		checkEq(await viaRequest.text(), 'from a request', 'body of a Request input');
		checkEq(input.bodyUsed, true, 'fetch uses the input request body');

		var cookies = await fetch(base + '/cookies');
		checkEq(cookies.status, 201, 'status');
		checkEq(cookies.statusText, 'Created', 'statusText');
		checkEq(JSON.stringify(cookies.headers.getSetCookie()), '["a=1","b=2"]', 'getSetCookie');
		checkEq(cookies.headers.get('x-multi'), 'x, y', 'combined header');

		var large = await fetch(base + '/large');
		var largeBytes = await large.bytes();
		checkEq(largeBytes.length, 4 * 1024 * 1024, 'large body length');
		var largeOK = true;
		for (var i = 0; i < largeBytes.length; i += 4093) if (largeBytes[i] !== i %% 251) largeOK = false;
		check(largeOK, 'large body content');

		var controller = new AbortController();
		var reason = new Error('stop');
		controller.abort(reason);
		try { await fetch(base + '/echo', { signal: controller.signal }); check(false, 'aborted fetch resolved'); }
		catch (e) { checkEq(e, reason, 'rejects with the abort reason'); }
	`, srv.URL))
}

// Buffered bodies follow the UTF-8 decode and JSON rules, clone() clones the
// chunks of the second branch, and new Request(url, request) proxies the
// input body.
func TestWebBodyAlgorithms(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		checkEq(await new Response('\uFEFFabc').text(), 'abc', 'text() drops one BOM');
		checkEq(await new Response('\uFEFF\uFEFFabc').text(), '\uFEFFabc', 'text() drops only one BOM');
		checkEq((await new Response('\uFEFF{"a":1}').json()).a, 1, 'json() drops the BOM');
		checkEq(await new Response('a\uD800b').text(), 'a\uFFFDb', 'a lone surrogate becomes U+FFFD');
		checkEq((await new Response('\uFEFFx').bytes()).length, 4, 'bytes() keep the BOM');

		var r1 = new Response('x', null);
		checkEq(r1.status, 200, 'a null ResponseInit is the default');
		checkThrows(RangeError, function() { new Response('x', { status: Infinity }); }, 'status Infinity');
		checkThrows(TypeError, function() { new Response('x', { statusText: 'a\u0001b' }); }, 'statusText with a control character');
		checkEq(new Response('x', { statusText: 'tab\there \u00FF' }).statusText, 'tab\there \u00FF', 'statusText reason-phrase');

		function* headerPairs() { yield ['x-one', '1']; }
		var json = Response.json({ ok: true }, { headers: headerPairs() });
		checkEq(json.headers.get('x-one'), '1', 'Response.json reads one-shot headers once');
		checkEq(json.headers.get('content-type'), 'application/json', 'Response.json content type');
		checkEq(await json.text(), '{"ok":true}', 'Response.json body');
		checkThrows(TypeError, function() { Response.json(undefined); }, 'Response.json of undefined');
		checkThrows(TypeError, function() { Response.json(1, { status: 204 }); }, 'Response.json with a null body status');

		checkEq(new Headers({ 'set-cookie': ['a=1', 'b=2'] }).get('set-cookie'), 'a=1,b=2', 'record values are ByteStrings');

		var objectChunk = { n: 1 };
		var source = new Response(new ReadableStream({
			start: function(c) { c.enqueue(new Uint8Array([1, 2])); c.close(); }
		}));
		var copy = source.clone();
		checkEq(JSON.stringify(Array.from(await source.bytes())), '[1,2]', 'clone source');
		checkEq(JSON.stringify(Array.from(await copy.bytes())), '[1,2]', 'clone copy');

		var tee = __ramuneWebInternal.streams.tee(new ReadableStream({
			start: function(c) { c.enqueue(objectChunk); c.close(); }
		}), true);
		var first = await tee[0].getReader().read();
		var second = await tee[1].getReader().read();
		check(first.value === objectChunk, 'branch 1 gets the chunk');
		check(second.value !== objectChunk && second.value.n === 1, 'branch 2 gets a structured clone');

		var input = new Request('http://example.test/', {
			method: 'POST', duplex: 'half',
			body: new ReadableStream({ start: function(c) { c.enqueue(new Uint8Array([104, 105])); c.close(); } })
		});
		var proxied = new Request(input, { headers: { 'x-a': '1' } });
		checkEq(input.bodyUsed, true, 'the input body is disturbed');
		checkEq(input.body.locked, true, 'the input stream is locked');
		checkEq(await proxied.text(), 'hi', 'the proxy carries the body');
		checkThrows(TypeError, function() { new Request(input); }, 'an unusable input body');
		var buffered = new Request('http://example.test/', { method: 'POST', body: 'text' });
		var fromBuffered = new Request(buffered);
		checkEq(buffered.bodyUsed, true, 'a buffered input body is disturbed');
		checkEq(await fromBuffered.text(), 'text', 'a buffered input body moves');
		checkThrows(TypeError, function() {
			new Request('http://example.test/', { method: 'POST', body: new ReadableStream() });
		}, 'a stream body needs duplex');
		checkThrows(TypeError, function() {
			new Request(new Request('http://example.test/'), { method: 'POST', body: new ReadableStream() });
		}, 'a stream body needs duplex with a Request input too');
		await checkRejects(TypeError, new Response(new ReadableStream({
			start: function(c) { c.enqueue(new ArrayBuffer(2)); c.close(); }
		})).arrayBuffer(), 'only Uint8Array chunks');
	`)
}

// WithWinterTC alone provides the Fetch and File API classes on a single set
// of Web Streams.
func TestWinterTCHasFetchClasses(t *testing.T) {
	r, err := ramune.New(ramune.WithWinterTC(), ramune.WithFetch())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	runWebFetchScript(t, r, `
		check(typeof Blob === 'function' && typeof File === 'function' && typeof FormData === 'function', 'File API');
		check(typeof Headers === 'function' && typeof Request === 'function' && typeof Response === 'function', 'Fetch API');
		check(new Response('x').body instanceof ReadableStream, 'one ReadableStream class');
		var gz = new Response('hello').body.pipeThrough(new CompressionStream('gzip'));
		var back = await new Response(gz.pipeThrough(new DecompressionStream('gzip'))).text();
		checkEq(back, 'hello', 'Fetch bodies and compression streams interoperate');
	`)

	w, err := ramune.New(ramune.WithWinterTC())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer w.Close()
	runWebFetchScript(t, w, `
		check(typeof Headers === 'function' && typeof Response === 'function' && typeof Blob === 'function', 'WinterTC classes without fetch');
		checkEq(await new Blob(['a', new Uint8Array([0x62])]).text(), 'ab', 'Blob');
	`)
}

// Bun.serve keeps every Set-Cookie value and sends text, byte and streamed
// bodies byte for byte.
func TestBunServeHeadersAndBodiesExact(t *testing.T) {
	r, err := ramune.New(ramune.NodeCompat())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(`
		var server = Bun.serve({
			port: 0,
			hostname: "127.0.0.1",
			fetch: function(req) {
				var path = new URL(req.url).pathname;
				if (path === '/cookies') {
					var h = new Headers({ 'content-type': 'text/plain' });
					h.append('set-cookie', 'a=1; Path=/');
					h.append('set-cookie', 'b=2; Expires=Wed, 21 Oct 2037 07:28:00 GMT');
					return new Response('ok', { headers: h });
				}
				if (path === '/bytes') return new Response(new Uint8Array([0xff, 0xfe, 0x00, 0x41]));
				if (path === '/stream') {
					return new Response(new ReadableStream({
						start: function(c) {
							c.enqueue(new Uint8Array([0xff, 0x80]));
							c.enqueue(new Uint8Array([0x00, 0x41]));
							c.close();
						}
					}));
				}
				if (path === '/async') return Promise.resolve(new Response('later', { status: 202 }));
				if (path === '/echo') {
					return Response.json({
						url: req.url, method: req.method, isRequest: req instanceof Request,
						host: req.headers.get('host') === null ? 'missing' : 'present',
						multi: req.headers.get('x-multi')
					});
				}
				return new Response('h\u00E9llo');
			}
		});
		server.port;
	`)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := v.Float64()
	v.Close()

	done := make(chan error, 1)
	go func() { done <- r.RunEventLoopFor(3 * time.Second) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", int(port))
	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}

	resp, body := get("/cookies")
	if got := resp.Header.Values("Set-Cookie"); len(got) != 2 || got[0] != "a=1; Path=/" || got[1] != "b=2; Expires=Wed, 21 Oct 2037 07:28:00 GMT" {
		t.Errorf("Set-Cookie = %q", got)
	}
	if string(body) != "ok" || resp.Header.Get("Content-Type") != "text/plain" {
		t.Errorf("/cookies: %q, content-type %q", body, resp.Header.Get("Content-Type"))
	}
	resp, body = get("/async")
	if resp.StatusCode != 202 || string(body) != "later" {
		t.Errorf("/async: %d %q", resp.StatusCode, body)
	}
	// The handler's Request has the URL the URL parser makes of the target
	// (a special URL's query encodes '), every value of a repeated header,
	// and Host.
	echo, err := http.NewRequest("GET", base+"/echo?q='x'", nil)
	if err != nil {
		t.Fatal(err)
	}
	echo.Header.Add("X-Multi", "a")
	echo.Header.Add("X-Multi", "b")
	if resp, err := http.DefaultClient.Do(echo); err != nil {
		t.Errorf("GET /echo: %v", err)
	} else {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want := `{"url":"http://localhost/echo?q=%27x%27","method":"GET","isRequest":true,"host":"present","multi":"a, b"}`
		if string(body) != want {
			t.Errorf("/echo: %s\nwant   %s", body, want)
		}
	}
	for path, want := range map[string]string{
		"/bytes":  "\xff\xfe\x00\x41",
		"/stream": "\xff\x80\x00\x41",
		"/text":   "h\xc3\xa9llo",
	} {
		if _, body := get(path); string(body) != want {
			t.Errorf("%s body = % x; want % x", path, body, want)
		}
	}
	<-done
}

// structuredClone makes a Blob or File of the platform interface over the
// same bytes; a subclass instance clones to its interface, and an object
// that only inherits from Blob.prototype is an ordinary object.
func TestStructuredCloneBlobAndFile(t *testing.T) {
	for name, opts := range map[string][]ramune.Option{
		"node":     {ramune.NodeCompat()},
		"wintertc": {ramune.WithWinterTC()},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := ramune.New(opts...)
			if err != nil {
				t.Skipf("runtime not available: %v", err)
			}
			defer r.Close()
			v, err := r.EvalAsync(`(async function() {
				var out = [];
				var b = new Blob(['ab', new Uint8Array([0xff])], { type: 'text/x' });
				var c = structuredClone(b);
				out.push(c !== b, Object.getPrototypeOf(c) === Blob.prototype, c.size, c.type, (await c.bytes()).join(','));
				var f = new File(['x'], 'n.txt', { type: 'a/b', lastModified: 42 });
				var g = structuredClone(f);
				out.push(Object.getPrototypeOf(g) === File.prototype, g.name, g.lastModified, g.type, await g.text());
				class Sub extends Blob {}
				var s = structuredClone(new Sub(['z']));
				out.push(Object.getPrototypeOf(s) === Blob.prototype, await s.text());
				out.push(Object.getPrototypeOf(structuredClone(Object.create(Blob.prototype))) === Object.prototype);
				var both = structuredClone([b, b]);
				out.push(both[0] === both[1]);
				return out.join('|');
			})()`)
			if err != nil {
				t.Fatal(err)
			}
			defer v.Close()
			got, _ := v.GoString()
			if want := "true|true|3|text/x|97,98,255|true|n.txt|42|a/b|x|true|z|true|true"; got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// Body consumption follows the Fetch Standard's algorithms: read all bytes
// through read requests, the MIME type of the header list, and the
// urlencoded and multipart/form-data parsers and serializer.
func TestWebBodyConsumptionAlgorithms(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var BOM = String.fromCharCode(0xFEFF), CR = String.fromCharCode(13), LF = String.fromCharCode(10);
		var urlencoded = { 'content-type': 'application/x-www-form-urlencoded' };

		// The urlencoded parser decodes without dropping a BOM.
		var fd = await new Response(BOM + 'test=' + BOM, { headers: urlencoded }).formData();
		checkEq(JSON.stringify(Array.from(fd)), JSON.stringify([[BOM + 'test', BOM]]), 'urlencoded keeps a BOM');
		fd = await new Response('a+b=%2B%41&&c&=d&%zz=%C3%A9', { headers: urlencoded }).formData();
		checkEq(JSON.stringify(Array.from(fd)), JSON.stringify([['a b', '+A'], ['c', ''], ['', 'd'], ['%zz', 'h'.replace('h', String.fromCharCode(0xE9))]]), 'urlencoded parser');

		// No read result passes through a promise, so Object.prototype.then
		// cannot intercept the bytes.
		var stream = new ReadableStream({ start: function(c) { c.enqueue(new TextEncoder().encode('hello')); c.close(); } });
		var resp = new Response(stream);
		Object.prototype.then = function(onFulfilled) { delete Object.prototype.then; onFulfilled({ done: false, value: new TextEncoder().encode('bye') }); };
		var text = await resp.text();
		delete Object.prototype.then;
		checkEq(text, 'hello', 'Object.prototype.then does not inject chunks');

		// A BYOB read of a buffered body or a Blob stream ends.
		async function readBYOB(rs) {
			var reader = rs.getReader({ mode: 'byob' }), out = [];
			while (true) {
				var result = await reader.read(new Uint8Array(3));
				if (result.done) return out.join(',');
				for (var i = 0; i < result.value.length; i++) out.push(result.value[i]);
			}
		}
		checkEq(await readBYOB(new Response(new Uint8Array([1, 2, 3, 4, 5])).body), '1,2,3,4,5', 'BYOB read of a body');
		checkEq(await readBYOB(new Blob([new Uint8Array([9, 8, 7, 6])]).stream()), '9,8,7,6', 'BYOB read of a Blob');

		// blob() types: the serialized MIME type of the header list.
		async function blobType(headers) { return (await new Response('', { headers: headers }).blob()).type; }
		checkEq(await blobType({ 'content-type': 'multipart/form-data; boundary=ABCdef' }), 'multipart/form-data;boundary=ABCdef', 'parameter values keep their case');
		checkEq(await blobType({ 'content-type': 'Text/HTML;Charset="utf-8"' }), 'text/html;charset=utf-8', 'type, subtype and names lowercase; tokens unquote');
		checkEq(await blobType({ 'content-type': 'text/plain;a="b c";d=' }), 'text/plain;a="b c"', 'a non-token value stays quoted, an empty one goes');
		checkEq(await blobType([['content-type', 'text/plain;charset=gbk'], ['content-type', 'text/plain']]), 'text/plain;charset=gbk', 'a charset carries over to the same essence');
		checkEq(await blobType([['content-type', 'text/plain;charset=gbk'], ['content-type', 'text/html']]), 'text/html', 'a new essence drops the charset');
		checkEq(await blobType([['content-type', 'text/html'], ['content-type', '*/*']]), 'text/html', '*/* is skipped');
		checkEq(await blobType({ 'content-type': 'nonsense' }), '', 'an invalid type is no type');
		checkEq(await blobType({ 'content-type': 'text/plain;a="x,y"' }), 'text/plain;a="x,y"', 'a quoted comma does not split the value');

		// multipart/form-data round trips, with escapes and line breaks.
		var form = new FormData();
		form.append('a' + LF + 'b', 'x' + CR + 'y' + CR + LF + 'z');
		form.append('quote"semi;colon', 'v');
		form.append('file', new File([new Uint8Array([0, 255, 13, 10])], 'n"a' + LF + 'me.bin', { type: 'application/x-thing' }));
		form.append('blob', new Blob(['b']));
		var multipart = new Response(form);
		var contentType = multipart.headers.get('content-type');
		check(/^multipart\/form-data; boundary=----RamuneFormBoundary[A-Za-z0-9]{24}$/.test(contentType), 'boundary: ' + contentType);
		var back = await multipart.formData();
		var entries = Array.from(back);
		checkEq(entries.length, 4, 'entry count');
		checkEq(entries[0][0], 'a' + CR + LF + 'b', 'a name gets CRLF');
		checkEq(entries[0][1], 'x' + CR + LF + 'y' + CR + LF + 'z', 'a value gets CRLF');
		checkEq(entries[1][0], 'quote"semi;colon', 'quote and semicolon in a name');
		checkEq(entries[2][1].name, 'n"a' + LF + 'me.bin', 'a filename round trips');
		checkEq(entries[2][1].type, 'application/x-thing', 'a file type');
		checkEq((await entries[2][1].bytes()).join(','), '0,255,13,10', 'file bytes');
		checkEq(entries[3][1].name, 'blob', 'a Blob becomes the file blob');
		checkEq(entries[3][1].type, 'application/octet-stream', 'a typeless file is sent as application/octet-stream');

		var empty = new Response(new FormData());
		checkEq(Array.from(await empty.formData()).length, 0, 'an empty FormData round trips');

		function multipartResponse(body) {
			return new Response(body, { headers: { 'content-type': 'multipart/form-data; boundary=XyZ' } });
		}
		var crlf = CR + LF;
		var lenient = 'preamble' + crlf + '--XyZ  ' + crlf + 'Content-Disposition: Form-Data;name=tok; filename*=x' + crlf + crlf + 'v' + crlf + '--XyZ--';
		fd = await multipartResponse(lenient).formData();
		checkEq(JSON.stringify(Array.from(fd)), JSON.stringify([['tok', 'v']]), 'preamble, padding, token name and no final CRLF');
		fd = await multipartResponse('--XyZ' + crlf + 'Content-Disposition: form-data; name="f"; filename="t.txt"' + crlf + crlf + 'v' + crlf + '--XyZ--' + crlf).formData();
		checkEq(fd.get('f').type, 'text/plain', 'a file part without Content-Type is text/plain');
		await checkRejects(TypeError, multipartResponse('--XyZ' + crlf + 'Content-Disposition: form-data' + crlf + crlf + 'v' + crlf + '--XyZ--').formData(), 'a part without a name');
		await checkRejects(TypeError, multipartResponse('--XyZ' + crlf + 'Content-Disposition: form-data; name="a"' + crlf + crlf + 'v').formData(), 'a part without a delimiter');
		await checkRejects(TypeError, new Response(null, { headers: { 'content-type': 'multipart/form-data; boundary=XyZ' } }).formData(), 'a null multipart body');
		checkEq(Array.from(await new Response(null, { headers: urlencoded }).formData()).length, 0, 'a null urlencoded body');
		await checkRejects(TypeError, new Response('a=b', { headers: { 'content-type': 'text/plain' } }).formData(), 'other types');
	`)
}

// fetch() answers a data: URL itself, by the Fetch Standard's data: URL
// processor: the MIME type before the comma (base64 and ";" rules, US-ASCII
// text when it does not parse), the percent-decoded body, no fragment, and
// a TypeError for a URL without a comma or with bad base64.
func TestFetchDataURL(t *testing.T) {
	r, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	v, err := r.EvalAsync(`(async function() {
		async function f(url, init) {
			try {
				var res = await fetch(url, init);
				var bytes = new Uint8Array(await res.arrayBuffer());
				return [res.status, res.statusText, res.type, res.url, res.headers.get('content-type'), Array.from(bytes).join(',')].join(' ');
			} catch (e) { return e.name; }
		}
		var out = [];
		out.push(await f('data:,hello'));
		out.push(await f('data:text/html;base64,PGI+'));
		out.push(await f('data:;base64,AA=='));
		out.push(await f('data:text/plain ; base64 ,AA'));
		out.push(await f('data:text/plain%20,X'));
		out.push(await f('data:,a%20b%FF#frag'));
		out.push(await f('data:text/plain;charset=UTF-8,%E2%82%AC'));
		out.push(await f('data:,x', { method: 'POST', body: 'ignored' }));
		out.push(await f('data:text/plain;base64,%'));
		out.push(await f('data:text/plain'));
		var res = await fetch('data:,z');
		try { res.headers.append('x', 'y'); out.push('mutable'); } catch (e) { out.push(e.name); }
		return out.join('|');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := strings.Join([]string{
		"200 OK basic data:,hello text/plain;charset=US-ASCII 104,101,108,108,111",
		"200 OK basic data:text/html;base64,PGI+ text/html 60,98,62",
		"200 OK basic data:;base64,AA== text/plain;charset=US-ASCII 0",
		"200 OK basic data:text/plain ; base64 ,AA text/plain 0",
		"200 OK basic data:text/plain%20,X text/plain%20 88",
		"200 OK basic data:,a%20b%FF text/plain;charset=US-ASCII 97,32,98,255",
		"200 OK basic data:text/plain;charset=UTF-8,%E2%82%AC text/plain;charset=UTF-8 226,130,172",
		"200 OK basic data:,x text/plain;charset=US-ASCII 120",
		"TypeError", "TypeError", "TypeError",
	}, "|")
	if got := v.String(); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestFetchBlobURL(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var blob = new Blob(['hello'], { type: 'text/plain' });
		var url = URL.createObjectURL(blob);
		check(/^blob:null\/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(url), 'URL format: ' + url);
		checkEq(new URL(url).origin, 'null', 'the origin of a blob URL of an environment without one');
		check(URL.createObjectURL(blob) !== url, 'each call makes a new URL');
		check(URL.createObjectURL(new File(['x'], 'f.txt')).indexOf('blob:') === 0, 'a File has a blob URL too');
		checkThrows(TypeError, function() { URL.createObjectURL({}); }, 'createObjectURL of a non-Blob');
		checkThrows(TypeError, function() { URL.createObjectURL(); }, 'createObjectURL with no argument');
		checkThrows(TypeError, function() { URL.revokeObjectURL(); }, 'revokeObjectURL with no argument');
		URL.revokeObjectURL('not a URL');
		URL.revokeObjectURL('https://example.com/');

		var res = await fetch(url);
		checkEq([res.status, res.statusText, res.type, res.url].join(' '), '200 OK basic ' + url, 'response');
		checkEq(res.headers.get('content-type') + ' ' + res.headers.get('content-length'), 'text/plain 5', 'headers');
		var buffer = await res.arrayBuffer();
		new Uint8Array(buffer)[0] = 0x4A;
		checkEq(await blob.text(), 'hello', 'the body is a copy of the Blob');
		res = await fetch(url + '#fragment');
		checkEq(res.url + ' ' + await res.text(), url + ' hello', 'a fragment does not change what the URL names');
		var reader = (await fetch(url)).body.getReader();
		var chunk = await reader.read();
		chunk.value[0] = 0x4A;
		checkEq(await (await fetch(url)).text(), 'hello', 'a body chunk is a copy');
		var empty = await fetch(URL.createObjectURL(new Blob([])));
		checkEq(JSON.stringify([empty.headers.get('content-type'), empty.headers.get('content-length'), await empty.text()]), '["","0",""]', 'an empty Blob without a type');

		await checkRejects(TypeError, fetch(url, { method: 'POST', body: 'x' }), 'POST');
		await checkRejects(TypeError, fetch(url, { method: 'HEAD' }), 'HEAD');
		await checkRejects(TypeError, fetch(url + '?query'), 'a query names no Blob');
		await checkRejects(TypeError, fetch(url + '/path'), 'a path names no Blob');

		async function range(value) {
			try {
				var r = await fetch(url, { headers: { Range: value } });
				return [r.status, r.statusText, r.headers.get('content-range'), r.headers.get('content-length'), await r.text()].join('|');
			} catch (e) { return e.name; }
		}
		checkEq(await range('bytes=1-3'), '206|Partial Content|bytes 1-3/5|3|ell', 'bytes=1-3');
		checkEq(await range('bytes = 3 -'), '206|Partial Content|bytes 3-4/5|2|lo', 'whitespace and no end');
		checkEq(await range('bytes=2-100'), '206|Partial Content|bytes 2-4/5|3|llo', 'an end past the Blob');
		checkEq(await range('bytes=-2'), '206|Partial Content|bytes 3-4/5|2|lo', 'a suffix');
		checkEq(await range('bytes=-10'), '206|Partial Content|bytes 0-4/5|5|hello', 'a suffix longer than the Blob');
		['bytes=-0', 'bytes=5-', 'bytes=2-1', 'bytes=0-1,3-4', 'bytes=-', 'Bytes=0-1', 'bytes=x-1', ''].forEach(function(value) {
			range(value).then(function(result) { checkEq(result, 'TypeError', 'Range: ' + JSON.stringify(value)); });
		});
		await new Promise(function(resolve) { setTimeout(resolve, 0); });

		var other = URL.createObjectURL(new Blob(['kept']));
		var request = new Request(other);
		URL.revokeObjectURL(other + '#fragment');
		checkEq(await (await fetch(other)).text(), 'kept', 'only the URL itself revokes it');
		URL.revokeObjectURL(other);
		await checkRejects(TypeError, fetch(other), 'a revoked URL');
		checkEq(await (await fetch(request)).text(), 'kept', 'a Request keeps the Blob its URL named');
		checkEq(await (await fetch(new Request(request).clone())).text(), 'kept', 'and so do its copies');
	`)
}

// TestWebTextStream covers Body's and Blob's textStream(): the bytes piped
// through a UTF-8 TextDecoderStream, whatever the Content-Type or the Blob
// type says, a closed stream for a null body, a TypeError for a body in
// use, and a stream that errors on a chunk that is not a BufferSource. It
// does not depend on the globals user code can replace.
func TestWebTextStream(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		async function readAll(stream) {
			var reader = stream.getReader(), chunks = [];
			for (;;) {
				var item = await reader.read();
				if (item.done) return chunks;
				chunks.push(item.value);
			}
		}
		var saved = { TransformStream: TransformStream, TextDecoder: TextDecoder, TextDecoderStream: TextDecoderStream };
		globalThis.TransformStream = globalThis.TextDecoder = globalThis.TextDecoderStream = function() { throw new Error('replaced'); };
		try {
			var bytes = [0xef, 0xbb, 0xbf, 0x68, 0xc3, 0xa9, 0x6c, 0x6c, 0x6f];
			var res = new Response(new Uint8Array(bytes), { headers: { 'content-type': 'text/plain; charset=utf-16le' } });
			var stream = res.textStream();
			check(stream instanceof ReadableStream, 'Response.textStream() is a ReadableStream');
			// Piping the body disturbs it (ReadableStreamPipeTo).
			checkEq(res.bodyUsed, true, 'bodyUsed once textStream() pipes the body');
			checkEq((await readAll(stream)).join(''), 'héllo', 'UTF-8 whatever the charset, BOM removed');
			checkThrows(TypeError, function() { res.textStream(); }, 'textStream() of a used body');

			var split = new ReadableStream({ start: function(c) {
				c.enqueue(new Uint8Array([0x61, 0xe2]));
				c.enqueue(new Uint8Array([0x82]));
				c.enqueue(new Uint8Array([0xac, 0xf0]));
				c.close();
			} });
			var chunks = await readAll(new Response(split).textStream());
			checkEq(chunks.join(''), 'a€�', 'characters split across chunks, an incomplete one at the end');
			check(chunks.every(function(c) { return typeof c === 'string' && c !== ''; }), 'chunks are non-empty strings');

			var empty = await readAll(new Response(null).textStream());
			checkEq(empty.length, 0, 'null body: a closed stream');
			var request = new Request('https://example.com/', { method: 'POST', body: 'réq' });
			checkEq((await readAll(request.textStream())).join(''), 'réq', 'Request.textStream()');
			var locked = new Response('x');
			locked.body.getReader();
			checkThrows(TypeError, function() { locked.textStream(); }, 'textStream() of a locked body');

			var strings = new ReadableStream({ start: function(c) { c.enqueue('not bytes'); c.close(); } });
			try {
				await readAll(new Response(strings).textStream());
				check(false, 'a chunk that is not a BufferSource errors the stream');
			} catch (e) {
				check(e instanceof TypeError, 'the error is a TypeError: ' + e);
			}

			var blob = new Blob(['\ufeffa', new Uint8Array([0xc3]), new Uint8Array([0xa9])], { type: 'text/plain;charset=iso-8859-1' });
			checkEq((await readAll(blob.textStream())).join(''), 'aé', 'Blob.textStream()');
			checkEq((await readAll(blob.textStream())).join(''), 'aé', 'Blob.textStream() again');
			checkEq((await readAll(new Blob([]).textStream())).length, 0, 'empty Blob');
			checkThrows(TypeError, function() { Blob.prototype.textStream.call({}); }, 'Blob.textStream() brand check');
		} finally {
			Object.assign(globalThis, saved);
		}
		checkEq(Object.keys(Blob.prototype).join(), 'size,type,slice,stream,text,arrayBuffer,textStream,bytes', 'Blob members in IDL order');
		checkEq(Response.prototype.textStream.length, 0, 'textStream.length');
	`)

	// Without NodeCompat or WinterTC there is no TextDecoderStream global,
	// and textStream() works the same.
	bare, err := ramune.New(ramune.WithFetch())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer bare.Close()
	runWebFetchScript(t, bare, `
		checkEq(typeof TextDecoderStream, 'undefined', 'no TextDecoderStream global');
		var reader = new Response('été').textStream().getReader(), text = '';
		for (;;) {
			var item = await reader.read();
			if (item.done) break;
			text += item.value;
		}
		checkEq(text, 'été', 'textStream() without TextDecoderStream');
	`)
}

// TestWebBlobDetachedBufferParts checks that a part whose buffer is
// detached adds no bytes, as getting a copy of the bytes held by a buffer
// source returns none for a detached buffer.
func TestWebBlobDetachedBufferParts(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var buffer = new ArrayBuffer(8);
		var view = new Uint8Array(buffer, 2, 4);
		var data = new DataView(buffer);
		structuredClone(buffer, { transfer: [buffer] });
		checkEq(new Blob([buffer]).size, 0, 'detached ArrayBuffer');
		checkEq(new Blob([view]).size, 0, 'view of a detached buffer');
		checkEq(new Blob([data]).size, 0, 'DataView of a detached buffer');
		var mixed = new Blob(['a', view, 'b']);
		checkEq(await mixed.text(), 'ab', 'the detached part adds nothing');
	`)
}

// TestWebRequestFromRequestWithInitBody checks the Request constructor's
// body steps: an init body replaces the input request's body without
// creating a proxy for it, so the input stays unused and keeps its body,
// even an input already used; without an init body the input body is
// proxied, which uses it, and a used input throws.
func TestWebRequestFromRequestWithInitBody(t *testing.T) {
	r := newWebFetchRuntime(t)
	defer r.Close()
	runWebFetchScript(t, r, `
		var original = new Request('http://example.com/', { method: 'POST', body: 'original' });
		var originalBody = original.body;
		var replaced = new Request(original, { body: 'init body' });
		checkEq(original.bodyUsed, false, 'an init body leaves the input unused');
		checkEq(original.body === originalBody, true, 'the input keeps its body');
		checkEq(replaced.body === originalBody, false, 'the new request has a body of its own');
		checkEq(await replaced.text(), 'init body', 'the new request reads the init body');
		checkEq(await original.text(), 'original', 'the input still reads its body');
		var used = new Request('http://example.com/', { method: 'POST', body: 'x' });
		await used.text();
		checkEq(await new Request(used, { body: 'y' }).text(), 'y', 'a used input with an init body');
		var inherited = new Request('http://example.com/', { method: 'POST', body: 'z' });
		var copy = new Request(inherited);
		checkEq(inherited.bodyUsed, true, 'without an init body the input body is proxied');
		checkEq(await copy.text(), 'z', 'the copy reads the input body');
		var threw = false;
		try { new Request(inherited); } catch (e) { threw = e instanceof TypeError; }
		checkEq(threw, true, 'a used input without an init body throws');
	`)
}

package ramune_test

import "testing"

// compressJS defines compress(format, text), which resolves to the bytes a
// CompressionStream makes of text.
const compressJS = `
	async function compress(format, text) {
		var cs = new CompressionStream(format);
		var writer = cs.writable.getWriter();
		writer.write(new TextEncoder().encode(text));
		writer.close();
		var reader = cs.readable.getReader(), parts = [], length = 0, r;
		while (!(r = await reader.read()).done) {
			parts.push(r.value);
			length += r.value.length;
		}
		var out = new Uint8Array(length), offset = 0;
		for (var part of parts) {
			out.set(part, offset);
			offset += part.length;
		}
		return out;
	}
`

func TestCompressionRoundTripAndCorruptInput(t *testing.T) {
	got := evalStreamScenario(t, `
		var formats = ['gzip', 'deflate', 'deflate-raw', 'brotli'];
		var input = new TextEncoder().encode('compression round trip');
		var parts = [];
		for (var i = 0; i < formats.length; i++) {
			var format = formats[i];
			var compressed = [];
			var cs = new CompressionStream(format);
			var csw = cs.writable.getWriter();
			csw.write(input);
			csw.close();
			for await (var chunk of cs.readable) compressed.push(chunk);
			var ds = new DecompressionStream(format);
			var dsw = ds.writable.getWriter();
			for (var j = 0; j < compressed.length; j++) dsw.write(compressed[j]);
			dsw.close();
			var bytes = [];
			for await (var plain of ds.readable) {
				for (var k = 0; k < plain.length; k++) bytes.push(plain[k]);
			}
			parts.push(format + ':' + new TextDecoder().decode(new Uint8Array(bytes)));
		}
		var bad = new DecompressionStream('gzip');
		var bw = bad.writable.getWriter();
		var br = bad.readable.getReader();
		bw.write(new Uint8Array([0, 139, 8, 0, 0, 0, 0, 0, 0, 3, 75, 173, 40, 72, 77, 46, 73, 77, 81, 200, 47, 45, 41, 40, 45, 1, 0, 176, 1, 57, 179, 15, 0, 0, 0])).catch(function() {});
		bw.close().catch(function() {});
		var badResult = await br.read().then(function() { return 'resolved'; }, function(e) { return e && e.name; });
		parts.push('bad:' + badResult);
		return parts.join('|');
	`)
	requireStreamResult(t, got, "gzip:compression round trip|deflate:compression round trip|deflate-raw:compression round trip|brotli:compression round trip|bad:TypeError")
}

// Compression Standard, "decompress and enqueue a chunk": the output comes
// first, then input after the end of the compressed stream is a TypeError.
func TestDecompressionTrailingInput(t *testing.T) {
	got := evalStreamScenario(t, compressJS+`
		var compressed = await compress('gzip', 'abc');
		var results = [];
		for (var split of [false, true]) {
			var ds = new DecompressionStream('gzip');
			var writer = ds.writable.getWriter();
			var reader = ds.readable.getReader();
			if (split) {
				writer.write(compressed).catch(function() {});
				writer.write(new Uint8Array([0])).catch(function() {});
			} else {
				var padded = new Uint8Array(compressed.length + 1);
				padded.set(compressed);
				writer.write(padded).catch(function() {});
			}
			var first = await reader.read();
			var second = await reader.read().then(function() { return 'resolved'; }, function(e) { return e.name; });
			results.push(new TextDecoder().decode(first.value) + ':' + second);
		}
		return results.join('|');
	`)
	requireStreamResult(t, got, "abc:TypeError|abc:TypeError")
}

func TestDecompressionTruncatedInput(t *testing.T) {
	got := evalStreamScenario(t, compressJS+`
		var compressed = await compress('deflate', 'abcdef');
		var ds = new DecompressionStream('deflate');
		var writer = ds.writable.getWriter();
		writer.write(compressed.subarray(0, compressed.length - 2)).catch(function() {});
		var closed = writer.close().then(function() { return 'closed'; }, function(e) { return e.name; });
		var text = '';
		var error = 'none';
		try {
			for await (var chunk of ds.readable) text += new TextDecoder().decode(chunk);
		} catch (e) {
			error = e.name;
		}
		return error + ':' + (await closed);
	`)
	requireStreamResult(t, got, "TypeError:TypeError")
}

// Chunks are BufferSources: anything else, and buffers that are shared,
// error the stream with a TypeError. (Where JavaScriptCore runs without
// SharedArrayBuffer, a shared WebAssembly memory has an ordinary ArrayBuffer.)
func TestCompressionChunkTypes(t *testing.T) {
	got := evalStreamScenario(t, `
		var chunks = [undefined, null, 3.14, {}, [65], 'abc'];
		if (typeof WebAssembly === 'object') {
			var shared = new WebAssembly.Memory({ shared: true, initial: 1, maximum: 1 }).buffer;
			if (Object.prototype.toString.call(shared) === '[object SharedArrayBuffer]') chunks.push(shared, new Uint8Array(shared));
		}
		var results = [];
		for (var name of ['CompressionStream', 'DecompressionStream']) {
			for (var chunk of chunks) {
				var stream = new globalThis[name]('gzip');
				var writer = stream.writable.getWriter();
				writer.write(chunk).catch(function() {});
				results.push(await stream.readable.getReader().read().then(function() { return 'resolved'; }, function(e) { return e.name; }));
			}
		}
		var accepted = [new ArrayBuffer(2), new DataView(new ArrayBuffer(4), 1, 2), new Float64Array(1)];
		for (var ok of accepted) {
			var cs = new CompressionStream('deflate');
			var w = cs.writable.getWriter();
			w.write(ok);
			w.close();
			var reader = cs.readable.getReader();
			while (!(await reader.read()).done) {}
		}
		return results.every(function(r) { return r === 'TypeError'; }) ? 'ok' : results.join(',');
	`)
	requireStreamResult(t, got, "ok")
}

func TestCompressionStreamInterface(t *testing.T) {
	got := evalStreamScenario(t, `
		var results = [];
		for (var name of ['CompressionStream', 'DecompressionStream']) {
			var Ctor = globalThis[name];
			var stream = new Ctor('deflate-raw');
			var readable = Object.getOwnPropertyDescriptor(Ctor.prototype, 'readable');
			var errors = [];
			for (var make of [function() { return new Ctor(); }, function() { return new Ctor('zip'); }, function() { return new Ctor(Symbol()); }, function() { return Ctor('gzip'); }, function() { return readable.get.call({}); }]) {
				try { make(); errors.push('none'); } catch (e) { errors.push(e.name); }
			}
			results.push([
				Ctor.length, Reflect.ownKeys(stream).length, readable.enumerable, typeof readable.set,
				Object.prototype.toString.call(stream), stream.readable instanceof ReadableStream,
				stream.writable instanceof WritableStream, stream.readable === stream.readable,
				Object.getOwnPropertyDescriptor(globalThis, name).enumerable, errors.join(',')
			].join(' '));
		}
		return results.join('|');
	`)
	requireStreamResult(t, got, "1 0 true undefined [object CompressionStream] true true true false TypeError,TypeError,TypeError,TypeError,TypeError|"+
		"1 0 true undefined [object DecompressionStream] true true true false TypeError,TypeError,TypeError,TypeError,TypeError")
}

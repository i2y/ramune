package ramune_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/ramune"
)

func newEncodingRuntime(t *testing.T, opts ...ramune.Option) *ramune.Runtime {
	t.Helper()
	r, err := ramune.New(opts...)
	if err != nil {
		t.Skipf("engine unavailable: %v", err)
	}
	return r
}

func mustEvalString(t *testing.T, r *ramune.Runtime, code string) string {
	t.Helper()
	v, err := r.Eval(code)
	if err != nil {
		t.Fatalf("Eval failed: %v\ncode: %s", err, code)
	}
	defer v.Close()
	s, err := v.GoString()
	if err != nil {
		t.Fatalf("GoString failed: %v", err)
	}
	return s
}

func mustEvalTrue(t *testing.T, r *ramune.Runtime, code string) {
	t.Helper()
	if got := mustEvalString(t, r, "String(!!("+code+"))"); got != "true" {
		t.Fatalf("expected true, got %q\ncode: %s", got, code)
	}
}

func TestWebEncodingConformance(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	// Labels are ASCII-case-insensitive, trimmed, and exposed canonically.
	mustEvalTrue(t, r, `new TextDecoder().encoding === 'utf-8'`)
	mustEvalTrue(t, r, `new TextDecoder('  Shift_JIS\t').encoding === 'shift_jis'`)
	mustEvalTrue(t, r, `new TextDecoder('unicode').encoding === 'utf-16le'`)
	mustEvalTrue(t, r, `new TextDecoder('iso-8859-1').encoding === 'windows-1252'`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder('not-an-encoding');return false}catch(e){return e instanceof RangeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder('replacement');return false}catch(e){return e instanceof RangeError}})()`)

	// fatal and ignoreBOM are prototype accessors and affect decoding.
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder('utf-8',{fatal:true});try{d.decode(new Uint8Array([0xc0]));return false}catch(e){return e instanceof TypeError}})()`)
	if got := mustEvalString(t, r, `new TextDecoder('utf-8').decode(new Uint8Array([0xc0]))`); got != "\ufffd" {
		t.Fatalf("non-fatal decode = %q", got)
	}
	mustEvalTrue(t, r, `new TextDecoder('utf-8').decode(new Uint8Array([0xef,0xbb,0xbf,65])) === 'A'`)
	mustEvalTrue(t, r, `new TextDecoder('utf-8',{ignoreBOM:true}).decode(new Uint8Array([0xef,0xbb,0xbf,65])) === '\ufeffA'`)

	// Streaming UTF-8 across a four-byte character boundary.
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder();var a=d.decode(new Uint8Array([0xf0,0x9f]),{stream:true});var b=d.decode(new Uint8Array([0x92,0xa9]));return a===''&&b==='\u{1f4a9}'})()`)
	// Streaming UTF-16LE across odd-byte and surrogate boundaries.
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder('utf-16le');var a=d.decode(new Uint8Array([0x3d]),{stream:true});var b=d.decode(new Uint8Array([0xd8,0x00]),{stream:true});var c=d.decode(new Uint8Array([0xde]));return a===''&&b===''&&c.length===2&&c.charCodeAt(0)===0xd83d&&c.charCodeAt(1)===0xde00})()`)
	// Shift_JIS and gb18030 multi-byte sequences split between chunks.
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder('shift_jis');return d.decode(new Uint8Array([0x81]),{stream:true})+d.decode(new Uint8Array([0x87]))==='\u221e'})()`)
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder('utf-8',{ignoreBOM:true});var a=d.decode(new Uint8Array([0xf0,0x9f,0x92]),{stream:true});var b=d.decode(new Uint8Array([0xa9]));return a===''&&b==='\u{1f4a9}'})()`)
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder('gb18030');return d.decode(new Uint8Array([0x81,0x35]),{stream:true})+d.decode(new Uint8Array([0xf4,0x37]))==='\ue7c7'})()`)

	// A legacy single-byte encoding and a legacy multi-byte encoding.
	mustEvalTrue(t, r, `new TextDecoder('windows-1252').decode(new Uint8Array([0x80]))==='\u20ac'`)
	mustEvalTrue(t, r, `new TextDecoder('euc-kr').decode(new Uint8Array([0x81,0x41]))==='\uac02'`)
	mustEvalTrue(t, r, `new TextDecoder('x-user-defined').decode(new Uint8Array([0x80]))==='\uf780'`)

	// TextEncoder is UTF-8-only, performs USVString conversion, and implements encodeInto.
	mustEvalTrue(t, r, `new TextEncoder().encoding === 'utf-8'`)
	mustEvalTrue(t, r, `Array.from(new TextEncoder().encode('a\u{1f499}')).join(',')==='97,240,159,146,153'`)
	mustEvalTrue(t, r, `Array.from(new TextEncoder().encode('\ud800')).join(',')==='239,191,189'`)
	mustEvalTrue(t, r, `(function(){var d=new Uint8Array(3);var r=new TextEncoder().encodeInto('\u{1f499}A',d);return r.read===0&&r.written===0})()`)
	mustEvalTrue(t, r, `(function(){var d=new Uint8Array(4);var r=new TextEncoder().encodeInto('\u{1f499}A',d);return r.read===2&&r.written===4&&d[0]===240&&d[3]===153})()`)
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encodeInto('x',new DataView(new ArrayBuffer(2)));return false}catch(e){return e instanceof TypeError}})()`)

	// WebIDL surface shape and util re-export.
	mustEvalTrue(t, r, `TextDecoder.name==='TextDecoder'&&TextEncoder.name==='TextEncoder'`)
	mustEvalTrue(t, r, `Object.prototype.toString.call(TextDecoder.prototype)==='[object TextDecoder]'`)
	mustEvalTrue(t, r, `Object.prototype.toString.call(TextEncoder.prototype)==='[object TextEncoder]'`)
	mustEvalTrue(t, r, `(function(){try{TextDecoder();return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `require('util').TextDecoder===TextDecoder&&require('util').TextEncoder===TextEncoder`)
}

func TestWebEncodingLegacyDecoderBugs(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	t.Run("shift_jis user-defined pointers", func(t *testing.T) {
		// Shift_JIS pointers 8836..10715 are the user-defined characters starting at U+E000.
		mustEvalTrue(t, r, `new TextDecoder('shift_jis').decode(new Uint8Array([0xf0,0x40]))==='\ue000'`)
		mustEvalTrue(t, r, `new TextDecoder('shift_jis').decode(new Uint8Array([0xf9,0xfc]))==='\ue757'`)
	})

	t.Run("euc-jp jis x 0212 trail error", func(t *testing.T) {
		// A bad JIS X 0212 trail byte is part of the same error unless it is ASCII.
		if got := mustEvalString(t, r, `new TextDecoder('euc-jp').decode(new Uint8Array([0x8f,0xa1,0x80]))`); got != "\ufffd" {
			t.Fatalf("8f a1 80 decoded as %q", got)
		}
		if got := mustEvalString(t, r, `new TextDecoder('euc-jp').decode(new Uint8Array([0x8f,0xa1,0x41]))`); got != "\ufffdA" {
			t.Fatalf("8f a1 41 decoded as %q", got)
		}
	})

	t.Run("big5 combining mark pointers", func(t *testing.T) {
		// Four Big5 pointers decode to two-code-point letter-plus-combining-mark sequences.
		mustEvalTrue(t, r, `new TextDecoder('big5').decode(new Uint8Array([0x88,0x62]))==='\u00ca\u0304'`)
		mustEvalTrue(t, r, `new TextDecoder('big5').decode(new Uint8Array([0x88,0x64]))==='\u00ca\u030c'`)
		mustEvalTrue(t, r, `new TextDecoder('big5').decode(new Uint8Array([0x88,0xa3]))==='\u00ea\u0304'`)
		mustEvalTrue(t, r, `new TextDecoder('big5').decode(new Uint8Array([0x88,0xa5]))==='\u00ea\u030c'`)
	})
}

type webEncodingDiffResult struct {
	Cases      int      `json:"cases"`
	Mismatches int      `json:"mismatches"`
	Samples    []string `json:"samples"`
}

func loadWebEncodingReferenceDecoders(t *testing.T, r *ramune.Runtime) {
	t.Helper()
	if _, err := os.Stat(wptDir); err != nil {
		t.Skip("WPT checkout not found")
	}
	files := []string{
		"encoding/legacy-mb-japanese/shift_jis/jis0208_index.js",
		"encoding/legacy-mb-japanese/euc-jp/jis0212_index.js",
		"encoding/legacy-mb-korean/euc-kr/euckr_index.js",
		"encoding/legacy-mb-tchinese/big5/big5_index.js",
		"encoding/legacy-mb-japanese/shift_jis/sjis-decoder.js",
		"encoding/legacy-mb-japanese/euc-jp/eucjp-decoder.js",
		"encoding/legacy-mb-japanese/iso-2022-jp/iso2022jp-decoder.js",
		"encoding/legacy-mb-korean/euc-kr/euckr-decoder.js",
		"encoding/legacy-mb-tchinese/big5/big5-decoder.js",
	}
	var script strings.Builder
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(wptDir, filepath.FromSlash(name)))
		if err != nil {
			t.Skipf("WPT encoding reference %s unavailable: %v", name, err)
		}
		script.Write(data)
		script.WriteByte('\n')
	}
	script.WriteString(`
globalThis.__webencDiffRun = function(label, reference, include0212, includeISO) {
	var hex = [];
	for (var i = 0; i < 256; i++) hex[i] = (i < 16 ? '0' : '') + i.toString(16);
	function units(s) {
		var out = [];
		for (var i = 0; i < s.length; i++) out.push(s.charCodeAt(i).toString(16));
		return out.join(' ');
	}
	var decoder = new TextDecoder(label);
	var one = new Uint8Array(1), two = new Uint8Array(2), three = new Uint8Array(3), five = new Uint8Array(5);
	var cases = 0, mismatchCount = 0, samples = [];
	function check(hexText, bytes) {
		cases++;
		var expected = reference(hexText);
		var actual = decoder.decode(bytes);
		if (actual !== expected) {
			mismatchCount++;
			if (samples.length < 12) samples.push(hexText + ': reference ' + units(expected) + ', got ' + units(actual));
		}
	}
	for (var a = 0; a < 256; a++) {
		one[0] = a;
		check(hex[a], one);
	}
	for (var a = 0; a < 256; a++) {
		two[0] = a;
		for (var b = 0; b < 256; b++) {
			two[1] = b;
			check(hex[a] + ' ' + hex[b], two);
		}
	}
	if (include0212) {
		var bounds = [0x00, 0x21, 0x40, 0x41, 0x7e, 0x7f, 0x80, 0x8e, 0x8f, 0xa0, 0xa1, 0xdf, 0xe0, 0xfe, 0xff];
		three[0] = 0x8f;
		for (var x = 0; x < bounds.length; x++) {
			three[1] = bounds[x];
			for (var y = 0; y < bounds.length; y++) {
				three[2] = bounds[y];
				check('8f ' + hex[bounds[x]] + ' ' + hex[bounds[y]], three);
			}
		}
	}
	if (includeISO) {
		var escapes = [
			[0x1b, 0x24, 0x40], [0x1b, 0x24, 0x42],
			[0x1b, 0x28, 0x42], [0x1b, 0x28, 0x4a], [0x1b, 0x28, 0x49]
		];
		for (var e = 0; e < escapes.length; e++) {
			var esc = escapes[e], escHex = hex[esc[0]] + ' ' + hex[esc[1]] + ' ' + hex[esc[2]];
			five[0] = esc[0]; five[1] = esc[1]; five[2] = esc[2];
			check(escHex, five.subarray(0, 3));
			for (var a = 0; a < 256; a++) {
				five[3] = a;
				check(escHex + ' ' + hex[a], five.subarray(0, 4));
			}
			for (var a = 0; a < 256; a++) {
				five[3] = a;
				for (var b = 0; b < 256; b++) {
					five[4] = b;
					check(escHex + ' ' + hex[a] + ' ' + hex[b], five.subarray(0, 5));
				}
			}
		}
	}
	return JSON.stringify({ cases: cases, mismatches: mismatchCount, samples: samples });
};
`)
	if err := r.Exec(script.String()); err != nil {
		t.Fatalf("loading WPT reference decoders: %v", err)
	}
}

func runWebEncodingDiff(t *testing.T, r *ramune.Runtime, label, reference string, include0212, includeISO bool) webEncodingDiffResult {
	t.Helper()
	code := fmt.Sprintf(`__webencDiffRun(%q, %s, %t, %t)`, label, reference, include0212, includeISO)
	v, err := r.Eval(code)
	if err != nil {
		t.Fatalf("differential evaluation failed for %s: %v", label, err)
	}
	defer v.Close()
	text, err := v.GoString()
	if err != nil {
		t.Fatalf("differential result for %s: %v", label, err)
	}
	var result webEncodingDiffResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("differential result JSON for %s: %v (%q)", label, err, text)
	}
	if result.Mismatches != 0 {
		t.Fatalf("%s: %d/%d differential mismatches; first cases: %s", label, result.Mismatches, result.Cases, strings.Join(result.Samples, "; "))
	}
	return result
}

func TestWebEncodingDifferentialDecoders(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	loadWebEncodingReferenceDecoders(t, r)

	for _, tc := range []struct {
		name        string
		label       string
		reference   string
		include0212 bool
		includeISO  bool
		wantCases   int
	}{
		{"shift_jis", "shift_jis", "sjisDecoder", false, false, 65792},
		{"euc-jp", "euc-jp", "eucjpDecoder", true, false, 66017},
		{"iso-2022-jp", "iso-2022-jp", "iso2022jpDecoder", false, true, 394757},
		{"euc-kr", "euc-kr", "euckrDecoder", false, false, 65792},
		{"big5", "big5", "big5Decoder", false, false, 65792},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := runWebEncodingDiff(t, r, tc.label, tc.reference, tc.include0212, tc.includeISO)
			if result.Cases != tc.wantCases {
				t.Fatalf("%s: ran %d cases, want %d", tc.label, result.Cases, tc.wantCases)
			}
			t.Logf("%s: %d one-byte, two-byte and boundary cases match", tc.label, result.Cases)
		})
	}
}

func TestWebEncodingWebIDLShape(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	// Internal state lives in class private fields, not own properties.
	mustEvalTrue(t, r, `Reflect.ownKeys(new TextDecoder()).length===0`)
	mustEvalTrue(t, r, `Reflect.ownKeys(new TextEncoder()).length===0`)
	mustEvalTrue(t, r, `Reflect.ownKeys(new TextDecoderStream()).length===0`)
	mustEvalTrue(t, r, `Reflect.ownKeys(new TextEncoderStream()).length===0`)

	// WebIDL interface members are enumerable and have their required lengths.
	mustEvalTrue(t, r, `TextDecoder.length===0&&TextDecoder.prototype.decode.length===0`)
	mustEvalTrue(t, r, `TextEncoder.length===0&&TextEncoder.prototype.encode.length===0&&TextEncoder.prototype.encodeInto.length===2`)
	mustEvalTrue(t, r, `TextDecoderStream.length===0&&TextEncoderStream.length===0`)
	mustEvalTrue(t, r, `['encoding','fatal','ignoreBOM','decode'].every(function(k){return Object.propertyIsEnumerable.call(TextDecoder.prototype,k)})`)
	mustEvalTrue(t, r, `['encoding','encode','encodeInto'].every(function(k){return Object.propertyIsEnumerable.call(TextEncoder.prototype,k)})`)
	mustEvalTrue(t, r, `['encoding','fatal','ignoreBOM','readable','writable'].every(function(k){return Object.propertyIsEnumerable.call(TextDecoderStream.prototype,k)})`)
	mustEvalTrue(t, r, `['encoding','readable','writable'].every(function(k){return Object.propertyIsEnumerable.call(TextEncoderStream.prototype,k)})`)

	// Private-field brand checks reject incompatible receivers.
	mustEvalTrue(t, r, `(function(){try{Object.getOwnPropertyDescriptor(TextDecoder.prototype,'encoding').get.call({});return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{TextEncoder.prototype.encode.call({},'x');return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{Object.getOwnPropertyDescriptor(TextDecoderStream.prototype,'readable').get.call({});return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{Object.getOwnPropertyDescriptor(TextEncoderStream.prototype,'writable').get.call({});return false}catch(e){return e instanceof TypeError}})()`)
}

func TestWebEncodingWebIDLArgumentConversion(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	// DOMString and USVString conversions reject Symbols even though String(Symbol()) does not.
	mustEvalTrue(t, r, `(function(){try{new TextDecoder(Symbol());return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encode(Symbol());return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encodeInto(Symbol(),new Uint8Array(1));return false}catch(e){return e instanceof TypeError}})()`)

	// Dictionary arguments accept undefined, null and objects (including functions), and reject primitives.
	mustEvalTrue(t, r, `new TextDecoder('utf-8',null).fatal===false`)
	mustEvalTrue(t, r, `new TextDecoder('utf-8',function(){}).fatal===false`)
	mustEvalTrue(t, r, `new TextDecoder().decode(undefined,null)===''`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder('utf-8',1);return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder().decode(new Uint8Array(0),'x');return false}catch(e){return e instanceof TypeError}})()`)

	// BufferSource conversion accepts ArrayBuffer and views, but rejects everything else.
	mustEvalTrue(t, r, `new TextDecoder().decode(new ArrayBuffer(0))===''`)
	mustEvalTrue(t, r, `new TextDecoder().decode(new DataView(new ArrayBuffer(0)))===''`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder().decode(null);return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder().decode({});return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextDecoder().decode(1);return false}catch(e){return e instanceof TypeError}})()`)

	// encodeInto's two arguments are required, and its destination must be a Uint8Array.
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encodeInto();return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encodeInto('x');return false}catch(e){return e instanceof TypeError}})()`)
	mustEvalTrue(t, r, `(function(){try{new TextEncoder().encodeInto('x',new ArrayBuffer(1));return false}catch(e){return e instanceof TypeError}})()`)
}

func TestWebEncodingStreamsConformance(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	mustEvalTrue(t, r, `typeof TextDecoderStream==='function'&&typeof TextEncoderStream==='function'`)
	mustEvalTrue(t, r, `(function(){var s=new TextDecoderStream('shift_jis',{fatal:false,ignoreBOM:true});return s.encoding==='shift_jis'&&s.fatal===false&&s.ignoreBOM===true&&s.readable&&s.writable})()`)
	mustEvalTrue(t, r, `Object.prototype.toString.call(TextDecoderStream.prototype)==='[object TextDecoderStream]'`)
	mustEvalTrue(t, r, `Object.prototype.toString.call(TextEncoderStream.prototype)==='[object TextEncoderStream]'`)

	v, err := r.EvalAsync(`(async function(){
		var ts = new TextEncoderStream();
		var writer = ts.writable.getWriter();
		var reader = ts.readable.getReader();
		var astral = '\u{1f499}';
		writer.write(astral[0]);
		writer.write(astral[1]);
		writer.close();
		var first = await reader.read();
		return Array.from(first.value).join(',');
	})()`)
	if err != nil {
		t.Fatalf("encoder split-surrogate stream failed: %v", err)
	}
	defer v.Close()
	got, err := v.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if got != "240,159,146,153" {
		t.Fatalf("split surrogate encoded as %q", got)
	}

	v2, err := r.EvalAsync(`(async function(){
		var ts = new TextDecoderStream('utf-8');
		var writer = ts.writable.getWriter();
		var reader = ts.readable.getReader();
		writer.write(new Uint8Array([0xf0,0x9f]));
		writer.write(new Uint8Array([0x92,0xa9]));
		writer.close();
		var first = await reader.read();
		return first.value;
	})()`)
	if err != nil {
		t.Fatalf("decoder split-character stream failed: %v", err)
	}
	defer v2.Close()
	got, err = v2.GoString()
	if err != nil {
		t.Fatal(err)
	}
	if got != "\U0001f4a9" {
		t.Fatalf("split character decoded as %q", got)
	}
}

func TestWinterTCExposesWebEncoding(t *testing.T) {
	r := newEncodingRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	mustEvalTrue(t, r, `typeof TextEncoder==='function'&&typeof TextDecoder==='function'&&typeof TextEncoderStream==='function'&&typeof TextDecoderStream==='function'`)
	mustEvalTrue(t, r, `new TextDecoder('utf-16le').decode(new Uint8Array([65,0]))==='A'`)
}

func TestFetchExposesWebEncoding(t *testing.T) {
	r := newEncodingRuntime(t, ramune.WithFetch())
	defer r.Close()
	mustEvalTrue(t, r, `typeof TextEncoder==='function'&&typeof TextDecoder==='function'`)
	mustEvalTrue(t, r, `typeof TextEncoderStream==='undefined'&&typeof TextDecoderStream==='undefined'`)
	mustEvalTrue(t, r, `new TextDecoder('euc-kr').decode(new Uint8Array([0x81,0x41]))==='\uac02'`)
}

func TestWebEncodingNoGoStateLeakShape(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	// Streaming state is per instance in a class private field: it is neither an
	// own property nor an entry in a process-wide Go map.
	mustEvalTrue(t, r, `(function(){var d=new TextDecoder();d.decode(new Uint8Array([0xf0]),{stream:true});return Reflect.ownKeys(d).length===0})()`)
	if strings.Contains(mustEvalString(t, r, `String(typeof __go_webenc_decode)`), "undefined") {
		t.Fatal("stateless Go decoder entry point is not installed")
	}
}

// Decoding byte by byte with {stream: true} gives the same text as decoding
// the whole input at once, for every decoder whose state spans bytes: split
// sequences, escape sequences and byte order marks carry over between calls.
func TestWebEncodingStreamingMatchesWholeInput(t *testing.T) {
	r := newEncodingRuntime(t, ramune.WithWinterTC())
	defer r.Close()
	got := mustEvalString(t, r, `(function() {
		var labels = ['utf-8', 'utf-16le', 'utf-16be', 'gb18030', 'gbk', 'big5', 'shift_jis', 'euc-jp', 'euc-kr', 'iso-2022-jp'];
		// Inputs are made of escape sequences, byte order marks, valid and
		// truncated multibyte sequences of these encodings, and single bytes.
		var tokens = [
			[0x1b, 0x24, 0x40], [0x1b, 0x24, 0x42], [0x1b, 0x28, 0x42], [0x1b, 0x28, 0x4a], [0x1b, 0x28, 0x49], [0x1b], [0x1b, 0x24], [0x1b, 0x28],
			[0x24, 0x22], [0x30, 0x21], [0x21], [0x5c], [0x7e], [0x0e], [0x0a], [0x41],
			[0xef, 0xbb, 0xbf], [0xff, 0xfe], [0xfe, 0xff], [0xe3, 0x81, 0x82], [0xf0, 0x9f, 0x98, 0x80], [0xc3, 0xa9], [0xe3, 0x81], [0xf0, 0x9f],
			[0x3d, 0xd8, 0x00, 0xde], [0xd8, 0x3d, 0xde, 0x00], [0x00, 0xd8], [0xd8, 0x00], [0x41, 0x00], [0x00, 0x41],
			[0x81, 0x30, 0x81, 0x30], [0x84, 0x31, 0xa4, 0x39], [0x81, 0x35, 0xf4, 0x37], [0x81, 0x40], [0x81, 0x30],
			[0x88, 0x62], [0xa4, 0x40], [0x82, 0xa0], [0x81, 0x87], [0xf0, 0x40], [0x8e, 0xa1], [0x8f, 0xa1, 0xa1], [0x8f, 0xa1], [0xa4, 0xa2], [0xb0, 0xa1],
			[0x80], [0x8e], [0x8f], [0xa1], [0xdf], [0xfe], [0xff], [0x00]
		];
		var seed = 1;
		function random(n) {
			seed = (seed * 1103515245 + 12345) % 2147483648;
			return seed % n;
		}
		var failures = [], cases = 0;
		for (var l = 0; l < labels.length; l++) {
			for (var ignoreBOM of [false, true]) {
				for (var n = 0; n < 400; n++) {
					var list = [];
					for (var k = 1 + random(6); k > 0; k--) list.push.apply(list, tokens[random(tokens.length)]);
					var bytes = new Uint8Array(list);
					var options = { ignoreBOM: ignoreBOM };
					var whole = new TextDecoder(labels[l], options).decode(bytes);
					var decoder = new TextDecoder(labels[l], options), streamed = '';
					for (var j = 0; j < bytes.length; j++) streamed += decoder.decode(bytes.subarray(j, j + 1), { stream: true });
					streamed += decoder.decode();
					cases++;
					if (streamed !== whole && failures.length < 10) {
						failures.push(labels[l] + (ignoreBOM ? ' ignoreBOM' : '') + ' [' + Array.from(bytes, function(b) { return b.toString(16); }).join(' ') + ']: ' +
							JSON.stringify(whole) + ' vs ' + JSON.stringify(streamed));
					}
				}
			}
		}
		return failures.length ? failures.join('\n') : 'ok ' + cases;
	})()`)
	if got != "ok 8000" {
		t.Fatal(got)
	}
}

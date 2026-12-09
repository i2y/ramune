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
	// A decode() that throws resets the decoder: the next call starts anew,
	// with BOM seen false, as one that is not streaming does.
	for _, c := range []struct{ label, bom, bad, a string }{
		{"utf-8", "0xef,0xbb,0xbf", "0xff", "0x41"},
		{"utf-16le", "0xff,0xfe", "0x00,0xd8,0x00,0x00", "0x41,0x00"},
		{"utf-16be", "0xfe,0xff", "0xd8,0x00,0x00,0x00", "0x00,0x41"},
	} {
		code := `(function(){var d=new TextDecoder('` + c.label + `',{fatal:true});var out=d.decode(new Uint8Array([` + c.bom + `,` + c.a + `]),{stream:true});` +
			`try{d.decode(new Uint8Array([` + c.bad + `]),{stream:true});return 'no error'}catch(e){}` +
			`return out+'|'+d.decode(new Uint8Array([` + c.bom + `,` + c.a + `]))})()`
		if got := mustEvalString(t, r, code); got != "A|A" {
			t.Fatalf("%s: decode after a fatal error = %q, want %q", c.label, got, "A|A")
		}
	}
	if got := mustEvalString(t, r, `(function(){var d=new TextDecoder('iso-2022-jp',{fatal:true});try{d.decode(new Uint8Array([0x1b,0x28,0x4a,0xff]),{stream:true})}catch(e){}return d.decode(new Uint8Array([0x7e]))})()`); got != "~" {
		t.Fatalf("iso-2022-jp after a fatal error = %q, want the ASCII state's %q", got, "~")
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

// TestWebEncodingUTF8DifferentialDecode compares the JavaScript UTF-8 fast
// path with the stateless Go decoder, call by call, while both decoders thread
// exactly the same packed streaming state through split sequences, byte order
// marks, errors, fatal resets and ignoreBOM.
func TestWebEncodingUTF8DifferentialDecode(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	if r.Engine() == "ekuma" {
		t.Skip("Ekuma decodes UTF-8 in Go, the reference itself")
	}
	got := mustEvalString(t, r, `(function() {
		var boundary = [0x00,0x7f,0x80,0x8f,0x90,0x9f,0xa0,0xbf,0xc0,0xc1,0xc2,0xdf,0xe0,0xe1,0xec,0xed,0xee,0xef,0xf0,0xf1,0xf3,0xf4,0xf5,0xff,0xbb];
		var seed = 1;
		function random(n) {
			seed = (seed * 1103515245 + 12345) % 2147483648;
			return seed % n;
		}
		function bytes(list) {
			var out = new Uint8Array(list.length);
			for (var i = 0; i < list.length; i++) out[i] = list[i];
			return out;
		}
		var inputs = [
			[],
			[0xef], [0xef,0xbb], [0xef,0xbb,0xbf], [0xef,0xbb,0xbf,0x41], [0x41,0xef,0xbb,0xbf],
			[0xef,0xbb,0xbf,0xef,0xbb,0xbf,0x41], [0xef,0x41], [0xef,0xbb,0x41],
			[0xc2], [0xc2,0x80], [0xc2,0xbf], [0xdf,0xbf],
			[0xe0], [0xe0,0xa0], [0xe0,0xa0,0x80], [0xe0,0x80,0x80], [0xe0,0x9f,0xbf],
			[0xe1,0x80,0x80], [0xec,0xbf,0xbf], [0xed,0x80,0x80], [0xed,0x9f,0xbf], [0xed,0xa0,0x80], [0xed,0xbf,0xbf],
			[0xee,0x80,0x80], [0xef,0xbf,0xbd],
			[0xf0], [0xf0,0x90], [0xf0,0x90,0x80], [0xf0,0x90,0x80,0x80], [0xf0,0x8f,0xbf,0xbf],
			[0xf1,0x80,0x80,0x80], [0xf3,0xbf,0xbf,0xbf], [0xf4,0x80,0x80,0x80], [0xf4,0x8f,0xbf,0xbf], [0xf4,0x90,0x80,0x80],
			[0xf5], [0xf5,0x80,0x80,0x80], [0xff], [0x80], [0xbf], [0xc0,0x80], [0xc1,0xbf],
			[0xe2,0x82,0x41], [0xe2,0x41,0x82], [0xf0,0x9f,0x41], [0xf0,0x9f,0x92,0x41],
			[0x41,0xf0,0x9f,0x92,0xa9,0x42], [0xf0,0x9f,0x92], [0xf0,0x9f]
		];
		for (var ri = 0; ri < 36; ri++) {
			var len = random(13), list = [];
			for (var j = 0; j < len; j++) list.push(boundary[random(boundary.length)]);
			inputs.push(list);
		}
		var longInputs = [];
		for (var li = 0; li < 16; li++) {
			var longLen = 20 + random(90), longList = [];
			for (var lj = 0; lj < longLen; lj++) longList.push(boundary[random(boundary.length)]);
			longInputs.push(longList);
		}

		var empty = new Uint8Array(0);
		function makeReference(fatal, ignoreBOM) {
			return { state: 0, fatal: fatal, ignoreBOM: ignoreBOM };
		}
		function referenceDecode(ref, input, stream) {
			var stateIn = ref.state;
			if (ref.ignoreBOM && stateIn % 16 < 8) stateIn += 8;
			var packed = __go_webenc_decode('utf-8', input === undefined ? empty : input, !stream, stateIn, ref.fatal);
			var errored = packed.charCodeAt(0) === 49;
			var newState = parseInt(packed.slice(1, 9), 16);
			if (!stream) ref.state = 0;
			else ref.state = newState;
			if (errored && ref.fatal) throw new TypeError('The encoded data was not valid');
			return packed.slice(9);
		}
		function hex(input) {
			var parts = [];
			for (var i = 0; i < input.length; i++) parts.push(input[i].toString(16));
			return parts.join(' ');
		}
		function units(s) {
			if (s === null) return '<throw>';
			var parts = [];
			for (var i = 0; i < s.length && i < 30; i++) parts.push(s.charCodeAt(i).toString(16));
			return parts.join(' ');
		}

		var sequences = 0, calls = 0, mismatches = 0, samples = [];
		function compareCall(decoder, ref, input, stream, context) {
			calls++;
			var actualText = null, expectedText = null, actualThrew = false, expectedThrew = false;
			try {
				if (input === undefined) actualText = decoder.decode();
				else actualText = decoder.decode(input, stream ? { stream: true } : undefined);
			} catch (actualError) {
				actualThrew = true;
			}
			try {
				expectedText = referenceDecode(ref, input, stream);
			} catch (expectedError) {
				expectedThrew = true;
			}
			if (actualThrew !== expectedThrew || (!actualThrew && actualText !== expectedText)) {
				mismatches++;
				if (samples.length < 8) {
					samples.push(context + ' input[' + (input === undefined ? 'flush' : hex(input)) + '] stream=' + stream +
						': actual ' + (actualThrew ? 'throw' : units(actualText)) + ', reference ' + (expectedThrew ? 'throw' : units(expectedText)));
				}
				return false;
			}
			return true;
		}
		function runChunks(list, chunks, fatal, ignoreBOM, context) {
			sequences++;
			var decoder = new TextDecoder('utf-8', { fatal: fatal, ignoreBOM: ignoreBOM });
			var ref = makeReference(fatal, ignoreBOM);
			for (var i = 0; i < chunks.length; i++) compareCall(decoder, ref, chunks[i], true, context + ' chunk ' + i);
			compareCall(decoder, ref, undefined, false, context + ' final');
		}
		function runWhole(list, fatal, ignoreBOM, context) {
			sequences++;
			var input = bytes(list);
			var decoder = new TextDecoder('utf-8', { fatal: fatal, ignoreBOM: ignoreBOM });
			var ref = makeReference(fatal, ignoreBOM);
			compareCall(decoder, ref, input, false, context + ' whole');
		}
		function runOptions(list, callback) {
			for (var fatal of [false, true]) {
				for (var ignoreBOM of [false, true]) callback(fatal, ignoreBOM);
			}
		}

		for (var ii = 0; ii < inputs.length; ii++) {
			(function(list, index) {
				var input = bytes(list);
				runOptions(list, function(fatal, ignoreBOM) {
					var context = 'input ' + index + ' fatal=' + fatal + ' ignoreBOM=' + ignoreBOM;
					runWhole(list, fatal, ignoreBOM, context);
					for (var cut = 0; cut <= input.length; cut++) {
						runChunks(list, [input.subarray(0, cut), input.subarray(cut)], fatal, ignoreBOM, context + ' split ' + cut);
					}
				});
			})(inputs[ii], ii);
		}
		for (var wi = 0; wi < longInputs.length; wi++) {
			(function(list, index) {
				var input = bytes(list);
				runOptions(list, function(fatal, ignoreBOM) {
					var chunks = [], pos = 0;
					while (pos < input.length) {
						var step = 1 + random(9);
						chunks.push(input.subarray(pos, Math.min(input.length, pos + step)));
						pos += step;
					}
					runChunks(list, chunks, fatal, ignoreBOM, 'long input ' + index + ' fatal=' + fatal + ' ignoreBOM=' + ignoreBOM);
				});
			})(longInputs[wi], wi);
		}
		// Long ASCII runs, which the decoder copies with the built-in set, and
		// inputs past the 8192 code units of its scratch, with sequences across
		// that boundary, whole and in chunks.
		function repeat(list, n) {
			var out = [];
			for (var k = 0; k < n; k++) for (var m = 0; m < list.length; m++) out.push(list[m]);
			return out;
		}
		var ascii = function(n) { return repeat([0x61], n); };
		var bigInputs = [
			ascii(63).concat([0xe2,0x82,0xac]), ascii(64).concat([0xe2,0x82,0xac]), ascii(65).concat([0xc3]),
			[0xc3,0xa9].concat(ascii(200), [0xf0,0x9f,0x92,0xa9], ascii(100)),
			ascii(8191).concat([0xf0,0x9f,0x92,0xa9], ascii(10)), ascii(8190).concat([0xf0,0x9f,0x92,0xa9]),
			ascii(8192).concat([0xe2,0x82]), ascii(8191).concat([0xff], ascii(3)), ascii(20000),
			[0xef,0xbb,0xbf].concat(ascii(9000)), repeat([0x61,0xc3,0xa9,0xe2,0x82,0xac,0xf0,0x9f,0x92,0xa9], 3000),
			repeat([0x61,0xed,0xa0,0x80,0x62,0xf4,0x90,0x80,0x80], 2500)
		];
		for (var bi = 0; bi < bigInputs.length; bi++) {
			(function(list, index) {
				var input = bytes(list);
				runOptions(list, function(fatal, ignoreBOM) {
					var context = 'big input ' + index + ' fatal=' + fatal + ' ignoreBOM=' + ignoreBOM;
					runWhole(list, fatal, ignoreBOM, context);
					var chunks = [], pos = 0;
					while (pos < input.length) {
						var step = 1 + random(3000);
						chunks.push(input.subarray(pos, Math.min(input.length, pos + step)));
						pos += step;
					}
					runChunks(list, chunks, fatal, ignoreBOM, context + ' chunked');
				});
			})(bigInputs[bi], bi);
		}
		return mismatches === 0 ? 'ok sequences=' + sequences + ' calls=' + calls : mismatches + ' mismatches in ' + calls + ' calls\n' + samples.join('\n');
	})()`)
	if !strings.HasPrefix(got, "ok ") {
		t.Fatal(got)
	}
	t.Log(got)
}

// TestWebEncodingUTF8DifferentialEncode compares encode and encodeInto with
// the Go encoder. The reference performs its own USVString conversion so lone
// surrogates exercise both the JavaScript conversion and the byte encoder.
func TestWebEncodingUTF8DifferentialEncode(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	got := mustEvalString(t, r, `(function() {
		var seed = 7;
		function random(n) {
			seed = (seed * 1103515245 + 12345) % 2147483648;
			return seed % n;
		}
		function usv(value) {
			var s = String(value), out = null;
			for (var i = 0; i < s.length; i++) {
				var c = s.charCodeAt(i);
				if (c >= 0xd800 && c <= 0xdbff) {
					if (i + 1 < s.length) {
						var d = s.charCodeAt(i + 1);
						if (d >= 0xdc00 && d <= 0xdfff) {
							if (out !== null) out += s[i] + s[i + 1];
							i++;
							continue;
						}
					}
					if (out === null) out = s.slice(0, i);
					out += '\ufffd';
					continue;
				}
				if (c >= 0xdc00 && c <= 0xdfff) {
					if (out === null) out = s.slice(0, i);
					out += '\ufffd';
					continue;
				}
				if (out !== null) out += s[i];
			}
			return out === null ? s : out;
		}
		function sameBytes(a, b) {
			if (a.length !== b.length) return false;
			for (var i = 0; i < a.length; i++) if (a[i] !== b[i]) return false;
			return true;
		}
		function byteList(a) {
			var out = [];
			for (var i = 0; i < a.length && i < 40; i++) out.push(a[i].toString(16));
			return out.join(' ');
		}
		function unitList(s) {
			var out = [];
			for (var i = 0; i < s.length && i < 40; i++) out.push(s.charCodeAt(i).toString(16));
			return out.join(' ');
		}
		function referenceEncodeInto(text, destination) {
			var packed = __go_webenc_encodeinto(usv(text), destination.length);
			var read = ((packed[0] << 24) | (packed[1] << 16) | (packed[2] << 8) | packed[3]) >>> 0;
			var written = ((packed[4] << 24) | (packed[5] << 16) | (packed[6] << 8) | packed[7]) >>> 0;
			if (written > 0) destination.set(new Uint8Array(packed.buffer, 8, written));
			return { read: read, written: written };
		}

		var strings = [
			'', 'A', 'abcdefg', 'abcdefgh', '\u00e9', '\u20ac', '\u3042', '\u{1f499}',
			'\ud800', '\udc00', 'A\ud800', '\ud800A', 'A\udc00', '\udc00A',
			'\ud800\ud800\udc00', '\ud800A\udc00', 'abcdef\ud800', 'abcde\ud800f',
			'A\u00e9\u3042\u{1f499}', '\u{1f499}A', 'A\u{1f499}', '\u{1f499}\u{1f499}\u{1f499}'
		];
		for (var si = 0; si < 42; si++) {
			var target = random(25), text = '';
			while (text.length < target) {
				var kind = random(12);
				if (kind < 4) text += String.fromCharCode(0x20 + random(0x5f));
				else if (kind < 6) text += String.fromCharCode(0x80 + random(0x780));
				else if (kind < 8) text += String.fromCharCode(0x800 + random(0xf000));
				else if (kind < 10 && text.length + 1 < target) text += String.fromCharCode(0xd800 + random(0x400), 0xdc00 + random(0x400));
				else text += random(2) ? String.fromCharCode(0xd800 + random(0x400)) : String.fromCharCode(0xdc00 + random(0x400));
			}
			strings.push(text);
		}
		var mixedUnit = 'a\u00e9\u3042\u{1f499}';
		var largeMixed = mixedUnit;
		while (largeMixed.length < 1100) largeMixed += mixedUnit;
		var largeASCII = 'abcdefghijklmnopqrstuvwxyz';
		while (largeASCII.length < 1100) largeASCII += largeASCII;
		strings.push(largeASCII.slice(0, 1024), largeMixed.slice(0, 1024));
		// Past the encoder's scratch of 3 * 8192 bytes, and non-ASCII only at
		// the end, after the ASCII prefix the encoder writes first.
		var huge = largeASCII;
		while (huge.length < 9000) huge += largeASCII;
		strings.push(huge + '\u20ac', huge + '\ud800', largeMixed + largeMixed + largeMixed + largeMixed + largeMixed + largeMixed + largeMixed + largeMixed);
		// Three bytes per code unit, the most there is: 8192 code units fill
		// the scratch exactly, more need a larger one.
		strings.push('\u3042'.repeat(8192), '\u3042'.repeat(8193), '\u3042'.repeat(9000), 'a' + '\u3042'.repeat(12000) + '\udc00');

		var encoder = new TextEncoder();
		var encodeCases = 0, intoCases = 0, mismatches = 0, samples = [];
		function mismatch(context, detail) {
			mismatches++;
			if (samples.length < 8) samples.push(context + ': ' + detail);
		}
		for (var ti = 0; ti < strings.length; ti++) {
			var text = strings[ti];
			encodeCases++;
			var expected = __go_webenc_encode(usv(text));
			var actual = encoder.encode(text);
			if (!sameBytes(actual, expected)) {
				mismatch('encode string ' + ti + ' units[' + unitList(text) + ']', 'actual [' + byteList(actual) + '] reference [' + byteList(expected) + ']');
			}
			if (actual.buffer.byteLength !== actual.length) {
				mismatch('encode string ' + ti, 'result buffer byteLength ' + actual.buffer.byteLength + ' != length ' + actual.length);
			}
			if (expected.buffer.byteLength !== expected.length) {
				mismatch('encode string ' + ti, 'Go reference buffer byteLength ' + expected.buffer.byteLength + ' != length ' + expected.length);
			}

			var exhaustive = expected.length <= 80;
			var firstCap = 0, lastCap = exhaustive ? expected.length + 3 : -1;
			var caps = [];
			if (exhaustive) {
				for (var cap = firstCap; cap <= lastCap; cap++) caps.push(cap);
			} else {
				caps = [0, 1, 2, 3, 4, 7, 8, expected.length - 1, expected.length, expected.length + 3];
			}
			for (var ci = 0; ci < caps.length; ci++) {
				var capacity = caps[ci];
				if (capacity < 0) continue;
				intoCases++;
				var actualDest = new Uint8Array(capacity);
				var expectedDest = new Uint8Array(capacity);
				for (var di = 0; di < capacity; di++) {
					actualDest[di] = 0xee;
					expectedDest[di] = 0xee;
				}
				var actualResult = encoder.encodeInto(text, actualDest);
				var expectedResult = referenceEncodeInto(text, expectedDest);
				if (actualResult.read !== expectedResult.read || actualResult.written !== expectedResult.written || !sameBytes(actualDest, expectedDest)) {
					mismatch('encodeInto string ' + ti + ' capacity ' + capacity + ' units[' + unitList(text) + ']',
						'actual read/write ' + actualResult.read + '/' + actualResult.written + ' bytes[' + byteList(actualDest) + '] reference ' +
						expectedResult.read + '/' + expectedResult.written + ' bytes[' + byteList(expectedDest) + ']');
				}
			}
		}
		return mismatches === 0 ? 'ok encodeCases=' + encodeCases + ' encodeIntoCases=' + intoCases : mismatches + ' mismatches\n' + samples.join('\n');
	})()`)
	if !strings.HasPrefix(got, "ok ") {
		t.Fatal(got)
	}
	t.Log(got)
}

// TestWebEncodingIntrinsicRobustness replaces the built-ins TextDecoder and
// TextEncoder use, and the accessors their fast paths read through, with
// functions that throw; every result must stay the same.
func TestWebEncodingIntrinsicRobustness(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	got := mustEvalString(t, r, `(function() {
		var defineProperty = Object.defineProperty, getOwnPropertyDescriptor = Object.getOwnPropertyDescriptor;
		var source = 'A\u00e9\u{1f600}';
		var long = 'x'.repeat(100) + source + 'y'.repeat(9000) + source;
		var encoder = new TextEncoder();
		var sourceBytes = encoder.encode(source), longBytes = encoder.encode(long);
		var sourceBuffer = sourceBytes.slice().buffer, sourceView = new DataView(sourceBytes.slice().buffer);
		var chunks = [sourceBytes.subarray(0, 1), sourceBytes.subarray(1, 2), sourceBytes.subarray(2, 4), sourceBytes.subarray(4, 5), sourceBytes.subarray(5)];
		var invalidBytes = new Uint8Array([0x41, 0xff]), legacyBytes = new Uint8Array([0x80, 0x41]);
		var destinations = [[new Uint8Array(7), new Uint8Array(150)], [new Uint8Array(7), new Uint8Array(150)]];

		// Results go into an object under string keys: once Array.prototype
		// has an index setter, the test cannot fill arrays either.
		function run(destination) {
			var res = {}, n = 0;
			function put(v) { res['k' + (n++)] = v; }
			put(new TextDecoder('\tUTF-8 ').encoding);
			put(new TextDecoder('Latin1').encoding);
			var decoder = new TextDecoder();
			put(decoder.decode(sourceBytes));
			put(decoder.decode(sourceBuffer));
			put(decoder.decode(sourceView));
			put(decoder.decode(longBytes));
			var streaming = new TextDecoder(), text = '';
			for (var i = 0; i < 5; i++) text += streaming.decode(chunks[i], { stream: true });
			put(text + streaming.decode());
			try {
				new TextDecoder('utf-8', { fatal: true }).decode(invalidBytes);
				put('no error');
			} catch (error) {
				put(error instanceof TypeError);
			}
			put(new TextDecoder('windows-1252').decode(legacyBytes));
			put(encoder.encode(source));
			put(encoder.encode('\ud800'));
			put(encoder.encode(long));
			put(encoder.encode(''));
			put(encoder.encodeInto(source, destination[0]));
			put(encoder.encodeInto(long, destination[1]));
			res.count = n;
			return res;
		}
		function serialize(res, destination) {
			var parts = [];
			for (var i = 0; i < res.count; i++) {
				var v = res['k' + i];
				parts.push(v instanceof Uint8Array ? 'bytes ' + Array.from(v).join(',') + ' buffer ' + v.buffer.byteLength : JSON.stringify(v));
			}
			parts.push(Array.from(destination[0]).join(','), Array.from(destination[1]).join(','));
			return parts.join('\n');
		}

		var before = serialize(run(destinations[0]), destinations[0]);

		var saved = [];
		function patch(object, name, descriptor) {
			saved.push([object, name, getOwnPropertyDescriptor(object, name)]);
			descriptor.configurable = true;
			defineProperty(object, name, descriptor);
		}
		var thrower = function() { throw new Error('replaced built-in was used'); };
		var typedArrayPrototype = Object.getPrototypeOf(Uint8Array.prototype);
		var accessors = [
			[typedArrayPrototype, ['length', 'buffer', 'byteOffset', 'byteLength', Symbol.toStringTag]],
			[Uint8Array.prototype, ['length']], [Uint16Array.prototype, ['length']],
			[DataView.prototype, ['buffer', 'byteOffset', 'byteLength']], [ArrayBuffer.prototype, ['byteLength']],
			[Array.prototype, ['0', '1', '2', '3']]
		];
		var values = [
			[String.prototype, ['charCodeAt', 'isWellFormed', 'toWellFormed', 'slice']], [String, ['fromCharCode']],
			[Function.prototype, ['apply', 'call', 'bind']], [Object.prototype, ['__lookupGetter__']],
			[typedArrayPrototype, ['set', 'subarray']], [ArrayBuffer, ['isView']],
			[globalThis, ['String', 'parseInt', 'Uint8Array', 'Uint16Array']]
		];
		for (var a = 0; a < accessors.length; a++) {
			for (var an = 0; an < accessors[a][1].length; an++) patch(accessors[a][0], accessors[a][1][an], { get: thrower, set: thrower });
		}
		for (var v = 0; v < values.length; v++) {
			for (var vn = 0; vn < values[v][1].length; vn++) patch(values[v][0], values[v][1][vn], { value: thrower, writable: true });
		}
		var patched, failure = null;
		try {
			patched = run(destinations[1]);
		} catch (error) {
			failure = error;
		}
		for (var si = saved.length - 1; si >= 0; si--) {
			if (saved[si][2]) defineProperty(saved[si][0], saved[si][1], saved[si][2]);
			else delete saved[si][0][saved[si][1]];
		}
		if (failure !== null) return 'threw with replaced built-ins: ' + failure;
		var after = serialize(patched, destinations[1]);
		if (after !== before) return 'results changed:\n' + before + '\n---\n' + after;
		if (patched.k2 !== source || patched.k3 !== source || patched.k4 !== source || patched.k5 !== long ||
			patched.k6 !== source || patched.k7 !== true || patched.k8 !== '\u20acA') {
			return 'wrong results: ' + after;
		}
		return 'ok';
	})()`)
	if got != "ok" {
		t.Fatal(got)
	}
}

// TestWebEncodingTypedArrayLengthReplaced replaces the length accessor of one
// typed array prototype at a time, as a script can: the decoder reads
// lengths through prototypes only while they are the built-in accessor.
func TestWebEncodingTypedArrayLengthReplaced(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	got := mustEvalString(t, r, `(function() {
		var source = 'x'.repeat(100) + 'A\u00e9\u{1f600}' + 'y'.repeat(9000) + 'z'.repeat(10);
		var bytes = new TextEncoder().encode(source);
		var prototypes = [['Uint8Array', Uint8Array.prototype], ['Uint16Array', Uint16Array.prototype],
			['%TypedArray%', Object.getPrototypeOf(Uint8Array.prototype)]];
		for (var i = 0; i < prototypes.length; i++) {
			var prototype = prototypes[i][1], saved = Object.getOwnPropertyDescriptor(prototype, 'length');
			Object.defineProperty(prototype, 'length', { get: function() { return 1; }, configurable: true });
			var text, streamed = '';
			try {
				text = new TextDecoder().decode(bytes);
				var decoder = new TextDecoder();
				for (var at = 0; at < bytes.byteLength; at += 4000) streamed += decoder.decode(bytes.subarray(at, at + 4000), { stream: true });
				streamed += decoder.decode();
			} finally {
				if (saved) Object.defineProperty(prototype, 'length', saved);
				else delete prototype.length;
			}
			if (text !== source || streamed !== source) return prototypes[i][0] + '.prototype.length replaced: wrong text';
		}
		return 'ok';
	})()`)
	if got != "ok" {
		t.Fatal(got)
	}
}

func TestWebEncodingUTF8LabelResolutionStaysInJS(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()

	// The six UTF-8 labels are trimmed and ASCII-lowercased. U+212A is not
	// ASCII-lowercase folding: it must not become k and turn the Kelvin sign
	// into the "ksc5601" label.
	mustEvalTrue(t, r, `(function() {
		var labels = ['unicode-1-1-utf-8', 'unicode11utf8', 'unicode20utf8', 'utf-8', 'utf8', 'x-unicode20utf8'];
		for (var i = 0; i < labels.length; i++) {
			if (new TextDecoder('\t\n\f\r ' + labels[i].toUpperCase() + '\t\n\f\r ').encoding !== 'utf-8') return false;
		}
		var invalidLabels = ['\u212aSC5601', 'utf -8', 'utf8\u0000', '\u00a0utf-8', 'utf-8\u000b'];
		for (var j = 0; j < invalidLabels.length; j++) {
			try {
				new TextDecoder(invalidLabels[j]);
				return false;
			} catch (invalid) {
				if (!(invalid instanceof RangeError)) return false;
			}
		}
		return true;
	})()`)

	// No label, and the usual spellings, resolve without the Go resolver. With
	// the JavaScript UTF-8 path (JavaScriptCore) every UTF-8 label does;
	// Ekuma resolves the others in Go, which is faster there.
	labels := `['utf-8', 'utf8']`
	if r.Engine() != "ekuma" {
		labels = `['utf-8', 'utf8', '  UTF8\n', '\tUnicode-1-1-UTF-8 ', 'x-unicode20utf8']`
	}
	mustEvalTrue(t, r, `(function() {
		var labels = `+labels+`;
		var original = __go_webenc_label;
		var called = false;
		__go_webenc_label = function() {
			called = true;
			throw new Error('Go label resolver called');
		};
		try {
			if (new TextDecoder().encoding !== 'utf-8') return false;
			for (var i = 0; i < labels.length; i++) {
				if (new TextDecoder(labels[i]).encoding !== 'utf-8') return false;
			}
			if (called) return false;
			try {
				new TextDecoder('shift_jis');
			} catch (expected) {
				if (expected.message !== 'Go label resolver called') return false;
			}
			return called;
		} finally {
			__go_webenc_label = original;
		}
	})()`)
}

func TestWebEncodingUTF8BufferSourceForms(t *testing.T) {
	r := newEncodingRuntime(t, ramune.NodeCompat())
	defer r.Close()
	mustEvalTrue(t, r, `(function() {
		var expected = 'A\u00e9\u{1f600}';
		var bytes = [0x41,0xc3,0xa9,0xf0,0x9f,0x98,0x80];
		var backing = new ArrayBuffer(bytes.length + 5);
		var all = new Uint8Array(backing);
		for (var i = 0; i < bytes.length; i++) all[3 + i] = bytes[i];
		var forms = [
			new Uint8Array(backing, 3, bytes.length),
			new DataView(backing, 3, bytes.length),
			backing.slice(3, 3 + bytes.length)
		];
		for (var f = 0; f < forms.length; f++) {
			if (new TextDecoder().decode(forms[f]) !== expected) return false;
		}
		// A wider typed array is decoded as the bytes it covers, not as its elements.
		if (new TextDecoder().decode(new Uint16Array(backing, 2, 4)) !== '\u0000' + expected) return false;
		var detached = new Uint8Array(bytes);
		var decoder = new TextDecoder();
		var text = decoder.decode(detached, {
			get stream() {
				detached.buffer.transfer(0);
				return false;
			}
		});
		if (text !== '') return false;
		// Views a resizable buffer no longer covers have no bytes.
		var resizable = new ArrayBuffer(8, { maxByteLength: 16 });
		new Uint8Array(resizable).set([0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68]);
		var tracking = new Uint8Array(resizable, 2), fixed = new Uint8Array(resizable, 4, 4), dataView = new DataView(resizable, 4, 4);
		if (decoder.decode(tracking) !== 'cdefgh' || decoder.decode(fixed) !== 'efgh' || decoder.decode(dataView) !== 'efgh') return false;
		resizable.resize(6);
		return decoder.decode(tracking) === 'cdef' && decoder.decode(fixed) === '' && decoder.decode(dataView) === '' &&
			decoder.decode(resizable) === 'abcdef';
	})()`)
}

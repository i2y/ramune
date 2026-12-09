package ramune

import (
	"encoding/json"
	"testing"
	"uuid"
)

// uuidV7Parts returns the timestamp and the counter of a version 7 UUID that
// goBunUUIDv7 made, and checks its version and variant.
func uuidV7Parts(t *testing.T, ms float64) (int64, int) {
	t.Helper()
	v, err := goBunUUIDv7([]any{ms})
	if err != nil {
		t.Fatal(err)
	}
	u, err := uuid.Parse(v.(string))
	if err != nil {
		t.Fatalf("%q: %v", v, err)
	}
	if u[6]>>4 != 7 || u[8]>>6 != 2 {
		t.Fatalf("%s: version %d, variant bits %b", u, u[6]>>4, u[8]>>6)
	}
	var ts int64
	for _, b := range u[0:6] {
		ts = ts<<8 | int64(b)
	}
	return ts, int(u[6]&0x0f)<<8 | int(u[7])
}

// Bun.randomUUIDv7's counter, as Bun 1.4.5 keeps it: a fresh timestamp
// starts it at a random value up to 0x7ff, the same timestamp counts up,
// and past 0xfff the UUIDs carry the next millisecond with a fresh
// counter. Any other timestamp, a smaller one too, starts afresh.
func TestBunUUIDv7Counter(t *testing.T) {
	ts, first := uuidV7Parts(t, 1000)
	if ts != 1000 || first > 0x7ff {
		t.Fatalf("fresh timestamp: ts %d, counter %#x", ts, first)
	}
	if ts, next := uuidV7Parts(t, 1000); ts != 1000 || next != first+1 {
		t.Fatalf("same timestamp: ts %d, counter %#x after %#x", ts, next, first)
	}
	counter := first + 1
	for counter < 0xfff {
		ts, counter = uuidV7Parts(t, 1000)
		if ts != 1000 {
			t.Fatalf("ts %d before the counter passed 0xfff (counter %#x)", ts, counter)
		}
	}
	ts, counter = uuidV7Parts(t, 1000)
	if ts != 1001 || counter > 0x7ff {
		t.Fatalf("past 0xfff: ts %d, counter %#x", ts, counter)
	}
	if ts2, next := uuidV7Parts(t, 1000); ts2 != 1001 || next != counter+1 {
		t.Fatalf("after the carry: ts %d, counter %#x after %#x", ts2, next, counter)
	}
	if ts, _ := uuidV7Parts(t, 1001); ts != 1001 {
		t.Fatalf("new timestamp 1001: ts %d", ts)
	}
	if ts, _ := uuidV7Parts(t, 1000); ts != 1000 {
		t.Fatalf("smaller timestamp 1000: ts %d", ts)
	}
	if ts, _ := uuidV7Parts(t, 281474976710655); ts != 281474976710655 {
		t.Fatalf("largest timestamp: ts %d", ts)
	}
}

// Bun.randomUUIDv7's arguments, results and errors, as Bun 1.4.5 gives them
// (a UTF-8 decoding of random bytes has no fixed length, in Bun either).
// Without a Buffer constructor, the function decodes the bytes itself.
func TestBunRandomUUIDv7(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()
	v, err := r.Eval(`(function() {
			var out = {};
			function show(label, f) {
				try {
					var v = f();
					out[label] = v instanceof Uint8Array ? 'bytes ' + v.length : typeof v + ' ' + String(v);
				} catch (e) {
					var p = Object.getPrototypeOf(e);
					out[label] = 'throws ' + String(e) + ' | ' + e.name + ' ' + e.code + ' own code ' + Object.prototype.hasOwnProperty.call(e, 'code') +
						' | ' + (Object.getPrototypeOf(p) === TypeError.prototype ? 'TypeError' : Object.getPrototypeOf(p) === RangeError.prototype ? 'RangeError' : '?') +
						' ' + Object.keys(p).join(',');
				}
			}
			show('null,5', function() { return Bun.randomUUIDv7(null, 5).slice(0, 13); });
			show('5,base64', function() { return Bun.randomUUIDv7(5, 'base64'); });
			show('date', function() { return Bun.randomUUIDv7('hex', new Date(5)).slice(0, 13); });
			show('true', function() { return Bun.randomUUIDv7(true); });
			show('hex,null', function() { return Bun.randomUUIDv7('hex', null); });
			show('null', function() { return Bun.randomUUIDv7(null); });
			show('object', function() { return Bun.randomUUIDv7({}); });
			show('bigint', function() { return Bun.randomUUIDv7('hex', 5n); });
			show('symbol', function() { return Bun.randomUUIDv7('hex', Symbol('x')); });
			show('function', function() { return Bun.randomUUIDv7('hex', function() {}); });
			show('NaN', function() { return Bun.randomUUIDv7('hex', NaN); });
			show('1e21', function() { return Bun.randomUUIDv7('hex', 1e21); });
			show('max+1', function() { return Bun.randomUUIDv7('hex', 281474976710656); });
			show('-1', function() { return Bun.randomUUIDv7('hex', -1); });
			show('-0', function() { return Bun.randomUUIDv7('hex', -0).slice(0, 13); });
			show('1.5', function() { return Bun.randomUUIDv7('hex', 1.5); });
			show('invalid date', function() { return Bun.randomUUIDv7('hex', new Date(NaN)); });
			show('max', function() { return Bun.randomUUIDv7('hex', 281474976710655).slice(0, 13); });
			show('string object', function() { return Bun.randomUUIDv7(new String('HEX'), 7).slice(0, 13); });
			show('empty', function() { return Bun.randomUUIDv7('', 5); });
			show('nope,x', function() { return Bun.randomUUIDv7('nope', 'x'); });
			['utf8', 'UTF-8', 'latin1', 'binary', 'ascii', 'ucs2', 'Ucs-2', 'utf16le', 'utf-16le', 'base64', 'base64url', 'hex ', 'buffer', 'BUFFER'].forEach(function(e) {
				show('enc ' + e, function() { var v = Bun.randomUUIDv7(e, 5); return typeof v !== 'string' ? (Buffer.isBuffer(v) ? 'Buffer ' + v.length : v) : /^utf-?8$/i.test(e) ? 'text' : v.length; });
			});
			var b64 = Bun.randomUUIDv7('base64', 5), b64url = Bun.randomUUIDv7('base64url', 5);
			out.base64 = b64.slice(0, 8) + ' ' + b64.slice(-2) + ' ' + /^[A-Za-z0-9+\/]{22}==$/.test(b64);
			out.base64url = b64url.slice(0, 8) + ' ' + /^[A-Za-z0-9_-]{22}$/.test(b64url);
			var hex = Bun.randomUUIDv7();
			out.hex = /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(hex);
			var t0 = Date.now(), u = Bun.randomUUIDv7(), t1 = Date.now();
			var ts = parseInt(u.slice(0, 8) + u.slice(9, 13), 16);
			out.now = t0 <= ts && ts <= t1;
			var d = Object.getOwnPropertyDescriptor(Bun, 'randomUUIDv7');
			out.descriptor = [typeof d.value, d.writable, d.enumerable, d.configurable].join(' ');
			out.ramune = Ramune.randomUUIDv7 === Bun.randomUUIDv7;
			out.shape = Bun.randomUUIDv7.length + ' ' + Bun.randomUUIDv7.name + ' ' + Object.prototype.hasOwnProperty.call(Bun.randomUUIDv7, 'prototype');
			show('new', function() { return new Bun.randomUUIDv7(); });
			out.new = out.new.slice(0, 16);
			Object.defineProperty(globalThis, 'Buffer', { value: undefined, writable: true, configurable: true });
			['buffer', 'latin1', 'ascii', 'ucs2'].forEach(function(e) {
				show('no Buffer ' + e, function() { var v = Bun.randomUUIDv7(e, 5); return typeof v === 'string' ? v.length : v; });
			});
			var latin1 = Bun.randomUUIDv7('latin1', 5), ascii = Bun.randomUUIDv7('ascii', 5);
			out['no Buffer bytes'] = latin1.charCodeAt(5) + ' ' + (latin1.charCodeAt(6) >> 4) + ' ' + (ascii.charCodeAt(8) < 0x80);
			show('no Buffer utf8', function() { return typeof Bun.randomUUIDv7('utf8', 5); });
			return JSON.stringify(out);
		})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	var got map[string]any
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatalf("result %s: %v", v.String(), err)
	}
	typeError := func(code, message string) string {
		return "throws TypeError [" + code + "]: " + message + " | TypeError " + code + " own code false | TypeError name,code,toString"
	}
	number := func(received string) string {
		return typeError("ERR_INVALID_ARG_TYPE", `The "timestamp" property must be of type number. Received `+received)
	}
	rangeError := func(received string) string {
		return "throws RangeError [ERR_OUT_OF_RANGE]: The value of \"timestamp\" is out of range. It must be >= 0 and <= 281474976710655. Received " + received +
			" | RangeError ERR_OUT_OF_RANGE own code false | RangeError name,code,toString"
	}
	encoding := typeError("ERR_UNKNOWN_ENCODING", "Encoding must be one of base64, base64url, hex, or buffer")
	want := map[string]any{
		"null,5":           "string 00000000-0005",
		"5,base64":         number("string"),
		"date":             "string 00000000-0005",
		"true":             number("boolean"),
		"hex,null":         number("object"),
		"null":             number("object"),
		"object":           number("object"),
		"bigint":           number("bigint"),
		"symbol":           number("symbol"),
		"function":         number("function"),
		"NaN":              rangeError("NaN"),
		"1e21":             rangeError("1e+21"),
		"max+1":            rangeError("281474976710656"),
		"-1":               rangeError("-1"),
		"-0":               "string 00000000-0000",
		"1.5":              typeError("ERR_INVALID_ARG_TYPE", `The "timestamp" property must be of type integer. Received number`),
		"invalid date":     rangeError("NaN"),
		"max":              "string ffffffff-ffff",
		"string object":    "string 00000000-0007",
		"empty":            encoding,
		"nope,x":           encoding,
		"enc utf8":         "string text",
		"enc UTF-8":        "string text",
		"enc latin1":       "number 16",
		"enc binary":       "number 16",
		"enc ascii":        "number 16",
		"enc ucs2":         "number 8",
		"enc Ucs-2":        "number 8",
		"enc utf16le":      "number 8",
		"enc utf-16le":     encoding,
		"enc base64":       "number 24",
		"enc base64url":    "number 22",
		"enc hex ":         encoding,
		"enc buffer":       "string Buffer 16",
		"enc BUFFER":       "string Buffer 16",
		"base64":           "AAAAAAAF == true",
		"base64url":        "AAAAAAAF true",
		"hex":              true,
		"now":              true,
		"descriptor":       "function true true false",
		"ramune":           true,
		"shape":            "2 randomUUIDv7 false",
		"new":              "throws TypeError",
		"no Buffer buffer": "bytes 16",
		"no Buffer latin1": "number 16",
		"no Buffer ascii":  "number 16",
		"no Buffer ucs2":   "number 8",
		"no Buffer bytes":  "5 7 true",
		"no Buffer utf8":   "string string",
	}
	for k, w := range want {
		if g, ok := got[k]; !ok || g != w {
			t.Errorf("%s = %v, want %v", k, g, w)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected %s = %v", k, got[k])
		}
	}
}

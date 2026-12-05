package ramune_test

import (
	"strings"
	"testing"
)

// getRandomValues must fill every byte of the view, not one byte per element.
func TestGetRandomValuesFillsEveryByte(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	v, err := r.Eval(`(function() {
		var out = [];
		// 64 random 32-bit values all below 256 has probability 2^-1536.
		var a = crypto.getRandomValues(new Uint32Array(64)), big = false;
		for (var i = 0; i < a.length; i++) if (a[i] > 255) big = true;
		out.push(big);
		var b = crypto.getRandomValues(new BigUint64Array(16)), wide = false;
		for (var i = 0; i < b.length; i++) if (b[i] > 0xffffffffn) wide = true;
		out.push(wide);
		var view = new Uint8Array(16);
		var sub = new Uint16Array(view.buffer, 4, 2);
		crypto.getRandomValues(sub);
		out.push(view[0] === 0 && view[1] === 0 && view[2] === 0 && view[3] === 0 && view[8] === 0);
		out.push(crypto.getRandomValues(new Uint8Array(0)).length);
		function err(f) { try { f(); return 'no error'; } catch (e) { return e.name; } }
		out.push(err(function() { crypto.getRandomValues(new Float32Array(4)); }));
		out.push(err(function() { crypto.getRandomValues(new DataView(new ArrayBuffer(4))); }));
		out.push(err(function() { crypto.getRandomValues(new Uint8Array(65537)); }));
		out.push(err(function() { crypto.getRandomValues([1, 2]); }));
		return out.join(',');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	want := "true,true,true,0,TypeMismatchError,TypeMismatchError,QuotaExceededError,TypeError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A deriveBits length that is zero, negative or not a whole number of bytes
// must fail; it used to panic in Go and take the process down.
func TestDeriveBitsRejectsBadLength(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.__derive = [];
		(async function() {
			var key = await crypto.subtle.importKey('raw', new TextEncoder().encode('password'), 'PBKDF2', false, ['deriveBits']);
			var alg = { name: 'PBKDF2', hash: 'SHA-256', salt: new Uint8Array(16), iterations: 1000 };
			for (var len of [0, -8, 12, 256]) {
				try {
					var bits = await crypto.subtle.deriveBits(alg, key, len);
					__derive.push(len + ':' + bits.byteLength);
				} catch (e) {
					__derive.push(len + ':error');
				}
			}
		})();
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`__derive.join(',')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	if want := "0:error,-8:error,12:error,256:32"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if strings.Contains(got, "panic") {
		t.Fatal(got)
	}
}

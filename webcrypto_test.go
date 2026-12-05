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

// AES checks that used to be missing: GCM authenticated no additional data
// and only took 12-byte IVs, a wrong CBC IV or counter length panicked in Go,
// AES-CTR ignored the counter length, a view IV used its whole buffer, and
// failures were synchronous throws instead of rejected promises.
func TestSubtleAESParameters(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()

	if err := r.Exec(`
		globalThis.__aes = [];
		(async function() {
			var s = crypto.subtle, out = __aes;
			function name(p) { return p.then(function() { return 'ok'; }, function(e) { return e.name; }); }
			function hex(b) { return Array.from(new Uint8Array(b)).map(function(x) { return x.toString(16).padStart(2, '0'); }).join(''); }
			var raw = new Uint8Array(16).fill(7), data = new TextEncoder().encode('attack at dawn, attack at dusk!!');
			var gcm = await s.importKey('raw', raw, 'AES-GCM', false, ['encrypt', 'decrypt']);
			var iv = new Uint8Array(12).fill(1), aad = new TextEncoder().encode('header');
			var ct = await s.encrypt({ name: 'AES-GCM', iv: iv, additionalData: aad }, gcm, data);
			out.push(new TextDecoder().decode(await s.decrypt({ name: 'AES-GCM', iv: iv, additionalData: aad }, gcm, ct)).length);
			out.push(await name(s.decrypt({ name: 'AES-GCM', iv: iv, additionalData: new TextEncoder().encode('Header') }, gcm, ct)));
			out.push(await name(s.decrypt({ name: 'AES-GCM', iv: iv }, gcm, ct)));
			var ct96 = await s.encrypt({ name: 'AES-GCM', iv: new Uint8Array(7), tagLength: 96 }, gcm, data);
			out.push(ct96.byteLength - data.length);
			out.push((await s.decrypt({ name: 'AES-GCM', iv: new Uint8Array(7), tagLength: 96 }, gcm, ct96)).byteLength);
			var bad = new Uint8Array(ct96); bad[bad.length - 1] ^= 1;
			out.push(await name(s.decrypt({ name: 'AES-GCM', iv: new Uint8Array(7), tagLength: 96 }, gcm, bad)));
			out.push(await name(s.encrypt({ name: 'AES-GCM', iv: iv, tagLength: 100 }, gcm, data)));

			var cbc = await s.importKey('raw', raw, 'AES-CBC', false, ['encrypt', 'decrypt']);
			out.push(await name(s.encrypt({ name: 'AES-CBC', iv: new Uint8Array(15) }, cbc, data)));
			out.push(await name(s.decrypt({ name: 'AES-CBC', iv: new Uint8Array(16) }, cbc, new Uint8Array(20))));
			out.push(await name(s.decrypt({ name: 'AES-CBC', iv: new Uint8Array(16) }, cbc, new Uint8Array(16))));

			var ctr = await s.importKey('raw', raw, 'AES-CTR', false, ['encrypt']);
			out.push(await name(s.encrypt({ name: 'AES-CTR', counter: new Uint8Array(8), length: 64 }, ctr, data)));
			out.push(await name(s.encrypt({ name: 'AES-CTR', counter: new Uint8Array(16), length: 0 }, ctr, data)));
			var c0 = new Uint8Array(16).fill(0xff), c1 = new Uint8Array(16).fill(0xff); c1[15] = 0;
			var both = hex(await s.encrypt({ name: 'AES-CTR', counter: c0, length: 8 }, ctr, data));
			var second = hex(await s.encrypt({ name: 'AES-CTR', counter: c1, length: 8 }, ctr, data.slice(16)));
			out.push(both.slice(32) === second);
			var wide = hex(await s.encrypt({ name: 'AES-CTR', counter: c0, length: 128 }, ctr, data));
			out.push(wide.slice(32) === second);

			var buf = new Uint8Array(32); buf.set(iv, 4);
			var viaView = hex(await s.encrypt({ name: 'AES-GCM', iv: new Uint8Array(buf.buffer, 4, 12) }, gcm, data));
			out.push(viaView === hex(await s.encrypt({ name: 'AES-GCM', iv: iv }, gcm, data)));

			var p = s.encrypt({ name: 'AES-GCM', iv: iv }, {}, data);
			out.push(p instanceof Promise, await name(p));
			out.push(await name(s.encrypt({ name: 'AES-CBC', iv: new Uint8Array(16) }, gcm, data)));
			var pb = await s.importKey('raw', raw, 'PBKDF2', false, ['deriveBits']);
			out.push(await name(s.deriveBits({ name: 'PBKDF2', salt: raw, hash: 'SHA-256', iterations: 0 }, pb, 128)));
			out.push(await name(s.deriveBits({ name: 'PBKDF2', salt: raw, hash: 'SHA256', iterations: 1 }, pb, 128)));
			out.push(await name(s.deriveKey({ name: 'PBKDF2', salt: raw, hash: 'SHA-256', iterations: 1 }, pb, { name: 'AES-GCM', length: 128 }, false, ['encrypt'])));
		})().catch(function(e) { __aes.push('threw ' + e); });
	`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`__aes.join(',')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	want := "32,OperationError,OperationError,12,32,OperationError,OperationError," +
		"OperationError,OperationError,OperationError," +
		"OperationError,OperationError,true,false," +
		"true," +
		"true,TypeError,InvalidAccessError,OperationError,NotSupportedError,InvalidAccessError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

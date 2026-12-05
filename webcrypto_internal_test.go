package ramune

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func evalWebcryptoAsync(t *testing.T, r *Runtime, script string) string {
	t.Helper()
	if err := r.Exec(`globalThis.__result = undefined; (async function() {` + script + `})().then(
		function(v) { globalThis.__result = String(v); },
		function(e) { globalThis.__result = 'threw ' + e.name + ': ' + e.message; });`); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`__result`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	return s
}

// A CryptoKey keeps its own material, and Go keeps only a bounded cache of
// parsed keys: using thousands of keys leaves no more than the cache holds.
func TestWebCryptoKeyCacheIsBounded(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()

	const n = 1000
	type signedKey struct {
		SPKI, Signature string
	}
	keys := make([]signedKey, n)
	message := []byte("message")
	digest := sha256.Sum256(message)
	for i := range keys {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		rr, ss, err := ecdsa.Sign(rand.Reader, k, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 64)
		rr.FillBytes(sig[:32])
		ss.FillBytes(sig[32:])
		keys[i] = signedKey{base64.StdEncoding.EncodeToString(spki), base64.StdEncoding.EncodeToString(sig)}
	}
	data, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	got := evalWebcryptoAsync(t, r, `
		var s = crypto.subtle;
		function bytes(b64) { return Uint8Array.from(atob(b64), function(c) { return c.charCodeAt(0); }); }
		var keys = `+string(data)+`, message = new TextEncoder().encode('message');
		var verified = 0, signed = 0;
		for (var i = 0; i < keys.length; i++) {
			var pub = await s.importKey('spki', bytes(keys[i].SPKI), { name: 'ECDSA', namedCurve: 'P-256' }, false,
				['verify']);
			if (await s.verify({ name: 'ECDSA', hash: 'SHA-256' }, pub, bytes(keys[i].Signature), message)) verified++;
			var raw = new Uint8Array(32);
			raw[0] = i & 0xff;
			raw[1] = i >> 8;
			var hmac = await s.importKey('raw', raw, { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
			if ((await s.sign('HMAC', hmac, message)).byteLength === 32) signed++;
		}
		return verified + ' ' + signed;
	`)
	if got != "1000 1000" {
		t.Fatalf("got %q, want 1000 verified and 1000 signed", got)
	}
	if size := r.webcryptoKeys.len(); size > webcryptoKeyCacheSize {
		t.Fatalf("the cache holds %d keys, more than its capacity %d", size, webcryptoKeyCacheSize)
	}
}

// A key that left the cache is parsed again from its material.
func TestWebCryptoKeysWorkAfterEviction(t *testing.T) {
	r, err := New(NodeCompat())
	if err != nil {
		t.Skipf("runtime not available: %v", err)
	}
	defer r.Close()
	r.webcryptoKeys.setCapacity(2)

	got := evalWebcryptoAsync(t, r, `
		var s = crypto.subtle, message = new TextEncoder().encode('message');
		var params = { name: 'ECDSA', namedCurve: 'P-256' }, hash = { name: 'ECDSA', hash: 'SHA-256' };
		var a = await s.generateKey(params, false, ['sign', 'verify']);
		var b = await s.generateKey(params, false, ['sign', 'verify']);
		var c = await s.generateKey(params, false, ['sign', 'verify']);
		var first = await s.sign(hash, a.privateKey, message);
		var others = [await s.sign(hash, b.privateKey, message), await s.sign(hash, c.privateKey, message)];
		var again = await s.sign(hash, a.privateKey, message);
		var results = [
			await s.verify(hash, a.publicKey, first, message),
			await s.verify(hash, b.publicKey, others[0], message),
			await s.verify(hash, c.publicKey, others[1], message),
			await s.verify(hash, a.publicKey, again, message),
			await s.verify(hash, b.publicKey, first, message)
		];
		var clone = structuredClone(a.privateKey);
		results.push(await s.verify(hash, a.publicKey, await s.sign(hash, clone, message), message));
		return results.join(',');
	`)
	if want := "true,true,true,true,false,true"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if size := r.webcryptoKeys.len(); size > 2 {
		t.Fatalf("the cache holds %d keys, more than its capacity 2", size)
	}
}

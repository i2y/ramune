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

// A zero deriveBits length yields empty output (the WebCrypto length rule).
// Negative or non-byte-multiple lengths fail; non-byte input used to panic
// in Go and take the process down.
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
	if want := "0:0,-8:error,12:error,256:32"; got != want {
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

func evalWebcryptoStrings(t *testing.T, script string) string {
	t.Helper()
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	if err := r.Exec(script); err != nil {
		t.Fatal(err)
	}
	if err := r.RunEventLoop(); err != nil {
		t.Fatal(err)
	}
	v, err := r.Eval(`__wc.join('|')`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	s, _ := v.GoString()
	return s
}

func TestWebCryptoKeySecrecyShapeAndClone(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			let pair=await s.generateKey({name:'ECDSA',namedCurve:'P-256'},true,['sign','verify']);
			let k=await s.generateKey({name:'AES-GCM',length:128},true,['encrypt','decrypt']);
			for (let x of [pair.privateKey,pair.publicKey,k]) out.push(Reflect.ownKeys(x).length,JSON.stringify(x),x.constructor===CryptoKey);
			out.push(pair.privateKey.type,pair.publicKey.type,pair.publicKey.extractable,pair.privateKey.extractable);
			out.push(pair.privateKey.algorithm===pair.privateKey.algorithm,pair.privateKey.usages===pair.privateKey.usages);
			let err='';try{await s.exportKey('pkcs8',pair.publicKey)}catch(e){err=e.name};out.push(err);
			let c=structuredClone(k);out.push(c instanceof CryptoKey,c!==k,Reflect.ownKeys(c).length,c.algorithm.name,c.usages.join(','));
			let data=new Uint8Array(16),iv=new Uint8Array(12);
			let ct=await s.encrypt({name:'AES-GCM',iv},c,data);
			out.push((await s.decrypt({name:'AES-GCM',iv},k,ct)).byteLength);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "0|{}|true|0|{}|true|0|{}|true|private|public|true|true|true|true|InvalidAccessError|true|true|0|AES-GCM|encrypt,decrypt|16"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestWebCryptoRejectsInsteadOfThrowing(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			function testp(p){return p instanceof Promise ? p.then(()=> 'resolved',e=>e.name) : 'not promise'}
			out.push(await testp(s.digest('NO-SUCH-ALGORITHM',new Uint8Array(0))));
			out.push(await testp(s.digest({},new Uint8Array(0))));
			out.push(await testp(s.encrypt({name:'AES-GCM'}, {}, new Uint8Array(0))));
			out.push(await testp(s.importKey('jwk',{kty:'oct',k:'AAAAAAAAAAAAAAAAAAAAAA'},'AES-GCM',true,[])));
		})().catch(e=>__wc.push('threw',e.name));
	`)
	want := "NotSupportedError|TypeError|TypeError|SyntaxError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestWebCryptoKnownAnswers(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc,hex=b=>Array.from(new Uint8Array(b)).map(x=>x.toString(16).padStart(2,'0')).join(''),unh=h=>new Uint8Array(h.match(/../g).map(x=>parseInt(x,16)));
			let hk=await s.importKey('raw',unh('0b'.repeat(20)),{name:'HMAC',hash:'SHA-256'},false,['sign']);
			out.push(hex(await s.sign('HMAC',hk,new TextEncoder().encode('Hi There'))));
			let pb=await s.importKey('raw',unh('0b'.repeat(22)),'HKDF',false,['deriveBits']);
			out.push(hex(await s.deriveBits({name:'HKDF',hash:'SHA-256',salt:unh('000102030405060708090a0b0c'),info:unh('f0f1f2f3f4f5f6f7f8f9')},pb,42*8)));
			let ek=await s.importKey('jwk',{kty:'OKP',crv:'Ed25519',d:'88j0xI34eBRujNO_bfTlDjibpwdOFcI1Lc1dMI1MqB8',x:'2OGJY9gJ1IfZVJrMrsZ0Ln7rok2KDTsUt-PK6gaJPcw',ext:true,key_ops:['sign']},'Ed25519',true,['sign']);
			out.push(hex(await s.sign('Ed25519',ek,unh('2b7ed0bc7795694ab4acd35903fe8cd7d80f6a1c8688a6c3414409457514a1457855bbb219e30a1beea8fe869082d99fc8282f9050d024e59eaf0730ba9db70a'))));
			let ak=await s.importKey('raw',new Uint8Array(16),'AES-GCM',false,['encrypt']);
			out.push(hex(await s.encrypt({name:'AES-GCM',iv:new Uint8Array(12)},ak,new Uint8Array(16))));
			let xp=await s.importKey('jwk',{kty:'OKP',crv:'X25519',d:'dwdtCnMYpX08FsFyUbJmRd9ML4frwJkqsXf7pR25LCo',x:'hSDwCYkwp1R0i33ctD73Wg2_Og0mOBr066SpjqqbTmo',ext:true,key_ops:['deriveBits']},'X25519',true,['deriveBits']);
			let xq=await s.importKey('raw',unh('de9edb7d7b7dc1b4d35b61c2ece435373f8343c85b78674dadfc7e146f882b4f'),'X25519',false,[]);
			out.push(hex(await s.deriveBits({name:'X25519',public:xq},xp)));
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	parts := strings.Split(got, "|")
	if len(parts) != 5 {
		t.Fatalf("got %q", got)
	}
	want := []string{
		"b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7",
		"3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865",
		"3d90de5e5743dfc28225bfadb341b116cbf8a3f1ceedbf4adc350ef5d3471843a418614dcb6e614862614cf7af1496f9340b3c844ea4dceab1d3d155eb7ecc00",
		"0388dace60b6a392f328c2b971b2fe78ab6e47d42cec13bdf53a67b21257bddf",
		"4a5d9d5ba4ce2de1728e3bf480350f25e07e21c947d19e3376f09b3c1e161742",
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Errorf("part %d got  %s\nwant %s", i, parts[i], want[i])
		}
	}
}

func TestWebCryptoImportExportRoundTrips(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			async function rt(key,formats){let r=[];for(let f of formats){try{let x=await s.exportKey(f,key);let usages=Array.prototype.slice.call(key.usages);let k2=await s.importKey(f,x,key.algorithm,true,usages);r.push(k2 instanceof CryptoKey)}catch(e){r.push(e.name)}}return r.join(',')}
			let aes=await s.generateKey({name:'AES-GCM',length:128},true,['encrypt']);out.push(await rt(aes,['raw','jwk']));
			let hm=await s.generateKey({name:'HMAC',hash:'SHA-256'},true,['sign']);out.push(await rt(hm,['raw','jwk']));
			let rsa=await s.generateKey({name:'RSASSA-PKCS1-v1_5',modulusLength:1024,publicExponent:new Uint8Array([1,0,1]),hash:'SHA-256'},true,['sign','verify']);
			out.push((await rt(rsa.privateKey,['pkcs8','jwk']))+'/'+(await rt(rsa.publicKey,['spki','jwk'])));
			let ec=await s.generateKey({name:'ECDSA',namedCurve:'P-256'},true,['sign','verify']);
			out.push((await rt(ec.privateKey,['pkcs8','jwk']))+'/'+(await rt(ec.publicKey,['raw','spki','jwk'])));
			let ed=await s.generateKey({name:'Ed25519'},true,['sign','verify']);
			out.push((await rt(ed.privateKey,['pkcs8','jwk']))+'/'+(await rt(ed.publicKey,['raw','spki','jwk'])));
			let x=await s.generateKey({name:'X25519'},true,['deriveBits']);
			out.push((await rt(x.privateKey,['pkcs8','jwk']))+'/'+(await rt(x.publicKey,['raw','spki','jwk'])));
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "true,true|true,true|true,true/true,true|true,true/true,true,true|true,true/true,true,true|true,true/true,true,true"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// RSA-PSS: an empty salt signs deterministically through the blinded private
// operation, the salt length is checked exactly, and a signature plus the
// modulus (the same value modulo n) does not verify.
func TestWebCryptoRSAPSSSignatures(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			let toBig=bytes=>bytes.reduce((acc,x)=>(acc<<8n)|BigInt(x),0n);
			let fromB64url=v=>Uint8Array.from(atob(v.replace(/-/g,'+').replace(/_/g,'/')),c=>c.charCodeAt(0));
			// Below 3/4 of 2^1024, s + n fits in 128 bytes for a third or
			// more of all signatures s.
			let pair,n=0n;
			for (let i=0;i<64;i++) {
				pair=await s.generateKey({name:'RSA-PSS',modulusLength:1024,publicExponent:new Uint8Array([1,0,1]),hash:'SHA-256'},true,['sign','verify']);
				n=toBig(fromB64url((await s.exportKey('jwk',pair.publicKey)).n));
				if (n<(3n<<1022n)) break;
			}
			let msg=new TextEncoder().encode('message');
			let a=new Uint8Array(await s.sign({name:'RSA-PSS',saltLength:0},pair.privateKey,msg));
			let b=new Uint8Array(await s.sign({name:'RSA-PSS',saltLength:0},pair.privateKey,msg));
			out.push(a.join()===b.join());
			out.push(await s.verify({name:'RSA-PSS',saltLength:0},pair.publicKey,a,msg));
			out.push(await s.verify({name:'RSA-PSS',saltLength:32},pair.publicKey,a,msg));
			let c=new Uint8Array(await s.sign({name:'RSA-PSS',saltLength:32},pair.privateKey,msg));
			out.push(await s.verify({name:'RSA-PSS',saltLength:32},pair.publicKey,c,msg));
			out.push(await s.verify({name:'RSA-PSS',saltLength:0},pair.publicKey,c,msg));
			let malleable='no signature left room for s + n';
			for (let i=0;i<256;i++) {
				let m=new TextEncoder().encode('m'+i);
				let sum=toBig(new Uint8Array(await s.sign({name:'RSA-PSS',saltLength:0},pair.privateKey,m)))+n;
				if (sum>=(1n<<1024n)) continue;
				let bytes=new Uint8Array(128);
				for (let j=127;j>=0;j--) { bytes[j]=Number(sum&255n); sum>>=8n; }
				malleable=String(await s.verify({name:'RSA-PSS',saltLength:0},pair.publicKey,bytes,m));
				break;
			}
			out.push(malleable);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	if want := "true|true|false|true|false|false"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A 2049-bit modulus has an encoded message one byte shorter than the
// signature. A signature of n or more, or one whose representative s^e mod n
// does not fit in that byte, is invalid, and verify reports false for it.
func TestWebCryptoRSAPSSOddModulus(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			let toBig=bytes=>bytes.reduce((acc,x)=>(acc<<8n)|BigInt(x),0n);
			let fromB64url=v=>Uint8Array.from(atob(v.replace(/-/g,'+').replace(/_/g,'/')),c=>c.charCodeAt(0));
			let modPow=(b,e,m)=>{ let r=1n; b%=m; while (e>0n) { if (e&1n) r=r*b%m; b=b*b%m; e>>=1n; } return r; };
			let pair=await s.generateKey({name:'RSA-PSS',modulusLength:2049,publicExponent:new Uint8Array([1,0,1]),hash:'SHA-256'},true,['sign','verify']);
			let n=toBig(fromB64url((await s.exportKey('jwk',pair.publicKey)).n));
			let msg=new Uint8Array([1,2,3]);
			let sig=new Uint8Array(await s.sign({name:'RSA-PSS',saltLength:20},pair.privateKey,msg));
			out.push(sig.length,await s.verify({name:'RSA-PSS',saltLength:20},pair.publicKey,sig,msg));
			let ones=new Uint8Array(sig.length); ones[0]=1; for (let i=1;i<ones.length;i++) ones[i]=255;
			out.push(await s.verify({name:'RSA-PSS',saltLength:20},pair.publicKey,ones,msg));
			// Below 2^2048, so below n; n is 9/8 of 2^2048 or more, so one
			// in nine representatives or more is 2^2048 or more.
			let large=0,verified=0,errors=0;
			for (let i=0;i<256;i++) {
				let r=crypto.getRandomValues(new Uint8Array(257)); r[0]=0;
				if (modPow(toBig(r),65537n,n)>=(1n<<2048n)) large++;
				try { if (await s.verify({name:'RSA-PSS',saltLength:20},pair.publicKey,r,msg)) verified++; } catch (e) { errors++; }
			}
			out.push(large>0,verified,errors);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	if want := "257|true|false|true|0|0"; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Parameter and key checks the Web Cryptography API requires.
func TestWebCryptoParameterChecks(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			async function name(p){ try { await p; return 'ok'; } catch(e) { return e.name; } }
			let rsa={name:'RSASSA-PKCS1-v1_5',hash:'SHA-256'};
			out.push(await name(s.generateKey({...rsa,modulusLength:65536,publicExponent:new Uint8Array([1,0,1])},false,['sign'])));
			out.push(await name(s.generateKey({...rsa,modulusLength:2048,publicExponent:new Uint8Array([1,0,0,0,0,0,0,0,0,0,1,0,1])},false,['sign'])));
			let e3=await s.generateKey({...rsa,modulusLength:1024,publicExponent:new Uint8Array([3])},true,['sign','verify']);
			out.push(e3.publicKey.algorithm.modulusLength,e3.publicKey.algorithm.publicExponent.join());
			let k32=new Uint8Array(32);
			out.push(await name(s.importKey('raw',k32,{name:'HMAC',hash:'SHA-256',length:32},false,['sign'])));
			out.push(await name(s.importKey('raw',k32,{name:'HMAC',hash:'SHA-256',length:0},false,['sign'])));
			out.push(await name(s.importKey('raw',new Uint8Array(0),{name:'HMAC',hash:'SHA-256'},false,['sign'])));
			out.push((await s.importKey('raw',k32,{name:'HMAC',hash:'SHA-256',length:250},false,['sign'])).algorithm.length);
			out.push(await name(s.generateKey({name:'HMAC',hash:'SHA-256',length:0},false,['sign'])));
			let h250=await s.generateKey({name:'HMAC',hash:'SHA-256',length:250},true,['sign']);
			let raw250=new Uint8Array(await s.exportKey('raw',h250));
			out.push(h250.algorithm.length+':'+raw250.length+':'+(raw250[31]&3));
			let aes=await s.generateKey({name:'AES-GCM',length:128},false,['encrypt']);
			out.push(await name(s.encrypt({name:'AES-GCM',iv:new Uint8Array(12),tagLength:0},aes,new Uint8Array(1))));
			let pbkdf2=await s.importKey('raw',new Uint8Array(8),'PBKDF2',false,['deriveBits']);
			out.push(await name(s.deriveBits({name:'PBKDF2',hash:'SHA-256',salt:new Uint8Array(8),iterations:0},pbkdf2,0)));
			out.push(await name(s.importKey('raw',new Uint8Array(8),'HKDF',true,['deriveBits'])));
			let hkdf=await s.importKey('raw',new Uint8Array(8),'HKDF',false,['deriveKey']);
			out.push(await name(s.exportKey('raw',hkdf)));
			let b64=v=>btoa(String.fromCharCode(...v)).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');
			let jwkFor=(n,e)=>({kty:'RSA',n:b64(n),e:b64(e)});
			let n=new Uint8Array(128); n[0]=0xc0; n[127]=1;
			out.push(await name(s.importKey('jwk',jwkFor(n,[1]),rsa,true,['verify'])));
			out.push(await name(s.importKey('jwk',jwkFor(n,[1,0,0]),rsa,true,['verify'])));
			let even=n.slice(); even[127]=2;
			out.push(await name(s.importKey('jwk',jwkFor(even,[1,0,1]),rsa,true,['verify'])));
			// d = n + 1 names the same point as d = 1, the generator.
			let hex=h=>Uint8Array.from(h.match(/../g),x=>parseInt(x,16));
			let ec={kty:'EC',crv:'P-256',
				x:b64(hex('6b17d1f2e12c4247f8bce6e563a440f277037d812deb33a0f4a13945d898c296')),
				y:b64(hex('4fe342e2fe1a7f9b8ee7eb4a7c0f9e162bce33576b315ececbb6406837bf51f5')),
				d:b64(hex('ffffffff00000000ffffffffffffffffbce6faada7179e84f3b9cac2fc632552'))};
			out.push(await name(s.importKey('jwk',ec,{name:'ECDSA',namedCurve:'P-256'},true,['sign'])));
			ec.d=b64(hex('0000000000000000000000000000000000000000000000000000000000000001'));
			out.push(await name(s.importKey('jwk',ec,{name:'ECDSA',namedCurve:'P-256'},true,['sign'])));
			// X25519 into an HKDF key: HKDF has no key length, so all 256 bits.
			let x=await s.generateKey({name:'X25519'},false,['deriveKey']);
			let derived=await s.deriveKey({name:'X25519',public:x.publicKey},x.privateKey,'HKDF',false,['deriveBits']);
			out.push(derived.algorithm.name,new Uint8Array(await s.deriveBits({name:'HKDF',hash:'SHA-256',salt:new Uint8Array(0),info:new Uint8Array(0)},derived,256)).length);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := strings.Join([]string{
		"OperationError", "OperationError", "1024", "3",
		"DataError", "DataError", "DataError", "250", "OperationError", "250:32:0", "OperationError",
		"OperationError", "SyntaxError", "NotSupportedError",
		"DataError", "DataError", "DataError", "DataError", "ok",
		"HKDF", "32",
	}, "|")
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

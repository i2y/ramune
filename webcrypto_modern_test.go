package ramune_test

import "testing"

func TestWebCryptoModernSmoke(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc;
			let hex=b=>Array.from(new Uint8Array(b)).map(x=>x.toString(16).padStart(2,'0')).join('');
			let data=new TextEncoder().encode('message');
			out.push(hex(await s.digest('SHA3-256',data)));
			out.push((await s.digest({name:'cSHAKE128',outputLength:256,customization:new TextEncoder().encode('Email Signature')},data)).byteLength);
			out.push((await s.digest({name:'TurboSHAKE128',outputLength:256},data)).byteLength);
			out.push((await s.digest({name:'KT128',outputLength:256},data)).byteLength);
			let kmac=await s.generateKey({name:'KMAC128',length:256},true,['sign','verify']);
			let mac=await s.sign({name:'KMAC128',outputLength:256},kmac,data);
			out.push(mac.byteLength,await s.verify({name:'KMAC128',outputLength:256},kmac,mac,data));
			let ocb=await s.generateKey({name:'AES-OCB',length:128},true,['encrypt','decrypt']);
			let iv=new Uint8Array(12).fill(3),ct=await s.encrypt({name:'AES-OCB',iv,tagLength:128},ocb,data);
			out.push(ct.byteLength,new TextDecoder().decode(await s.decrypt({name:'AES-OCB',iv,tagLength:128},ocb,ct)));
			let ch=await s.generateKey({name:'ChaCha20-Poly1305'},true,['encrypt','decrypt']);
			ct=await s.encrypt({name:'ChaCha20-Poly1305',iv},ch,data);
			out.push(new TextDecoder().decode(await s.decrypt({name:'ChaCha20-Poly1305',iv},ch,ct)));
			let md=await s.generateKey('ML-DSA-44',true,['sign','verify']);
			let sig=await s.sign({name:'ML-DSA-44',context:new TextEncoder().encode('ctx')},md.privateKey,data);
			out.push(sig.byteLength,await s.verify({name:'ML-DSA-44',context:new TextEncoder().encode('ctx')},md.publicKey,sig,data));
			let kem=await s.generateKey('ML-KEM-768',true,['encapsulateBits','decapsulateBits']);
			let enc=await s.encapsulateBits('ML-KEM-768',kem.publicKey);
			let dec=await s.decapsulateBits('ML-KEM-768',kem.privateKey,enc.ciphertext);
			out.push(hex(enc.sharedKey)===hex(dec),enc.ciphertext.byteLength);
			let hk=await s.generateKey('MLKEM768-P256',true,['encapsulateBits','decapsulateBits']);
			enc=await s.encapsulateBits('MLKEM768-P256',hk.publicKey);
			dec=await s.decapsulateBits('MLKEM768-P256',hk.privateKey,enc.ciphertext);
			out.push(hex(enc.sharedKey)===hex(dec),enc.ciphertext.byteLength);
			let argon=await s.importKey('raw-secret',new Uint8Array(32).fill(1),'Argon2id',false,['deriveBits']);
			let bits=await s.deriveBits({name:'Argon2id',nonce:new Uint8Array(16).fill(2),passes:3,memory:32,parallelism:4,secretValue:new Uint8Array(8).fill(3),associatedData:new Uint8Array(12).fill(4)},argon,256);
			out.push(hex(bits));
			let pub=await s.getPublicKey(md.privateKey,['verify']);
			out.push(pub.type,pub.extractable,await s.verify({name:'ML-DSA-44',context:new TextEncoder().encode('ctx')},pub,sig,data));
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "7f4a23d90de90d100754f82d6c14073b7fb466f76fd1f61b187b9f39c3ffd895|32|32|32|32|true|23|message|message|2420|true|true|1088|true|1153|0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659|public|true|true"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// TestWebCryptoModernSpecEdges pins the Modern Algorithms draft's rules that
// WPT does not test: KMAC's recommended lengths (in generateKey and in
// deriveKey's get key length), its empty keys, the NotSupportedError of a
// byte-oriented implementation for a partial byte, "raw" being no format of
// the draft's algorithms, the XOFs' output lengths, and the Argon2 parameter
// checks, which come before any memory is allocated.
func TestWebCryptoModernSpecEdges(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc,k16=new Uint8Array(16).fill(7),k32=new Uint8Array(32).fill(9);
			let r=async f=>{try{out.push(String(await f()))}catch(e){out.push(e.name)}};
			await r(async()=>(await s.generateKey({name:'KMAC128'},true,['sign'])).algorithm.length);
			await r(async()=>(await s.generateKey({name:'KMAC256'},true,['sign'])).algorithm.length);
			await r(async()=>(await s.generateKey({name:'KMAC128',length:0},true,['sign'])).algorithm.length);
			await r(async()=>(await s.generateKey({name:'KMAC128',length:100},true,['sign'])).algorithm.length);
			await r(async()=>(await s.importKey('raw-secret',new Uint8Array(0),{name:'KMAC128'},true,['sign'])).algorithm.length);
			await r(async()=>(await s.importKey('raw-secret',k16,{name:'KMAC128',length:124},true,['sign'])).algorithm.length);
			await r(async()=>(await s.importKey('raw-secret',k16,{name:'KMAC128',length:120},true,['sign'])).algorithm.length);
			let hk=await s.importKey('raw',k32,'HKDF',false,['deriveKey']),hp={name:'HKDF',hash:'SHA-256',salt:k16,info:k16};
			await r(async()=>(await s.deriveKey(hp,hk,{name:'KMAC128'},true,['sign'])).algorithm.length);
			await r(async()=>(await s.deriveKey(hp,hk,{name:'KMAC256'},true,['sign'])).algorithm.length);
			await r(async()=>(await s.deriveKey(hp,hk,{name:'AES-OCB',length:128},true,['encrypt'])).algorithm.length);
			let km=await s.importKey('raw-secret',k16,'KMAC128',true,['sign']);
			await r(async()=>(await s.sign({name:'KMAC128',outputLength:12},km,k16)).byteLength);
			await r(async()=>(await s.sign({name:'KMAC128',outputLength:0},km,k16)).byteLength);
			for(let a of ['AES-OCB','ChaCha20-Poly1305','KMAC128','Argon2id'])
				await r(async()=>(await s.importKey('raw',a==='AES-OCB'?k16:k32,a,false,a==='Argon2id'?['deriveBits']:a.startsWith('KMAC')?['sign']:['encrypt'])).type);
			await r(()=>s.exportKey('raw',km));
			await r(async()=>(await s.importKey('raw-secret',k32,'Argon2id',true,['deriveBits'])).type);
			await r(async()=>(await s.digest({name:'cSHAKE128',outputLength:12},k16)).byteLength);
			await r(async()=>(await s.digest({name:'cSHAKE128',outputLength:0},k16)).byteLength);
			await r(async()=>(await s.digest({name:'TurboSHAKE128',outputLength:0},k16)).byteLength);
			await r(async()=>(await s.digest({name:'KT256',outputLength:0},k16)).byteLength);
			let ak=await s.importKey('raw-secret',k32,'Argon2id',false,['deriveBits','deriveKey']);
			let ap=o=>Object.assign({name:'Argon2id',nonce:k16,parallelism:1,memory:8,passes:1},o);
			for(let [o,len] of [[{},24],[{},36],[{version:0},256],[{version:0x10},256],[{parallelism:0},256],
				[{parallelism:2**24,memory:2**27},256],[{parallelism:2,memory:15},256],[{passes:0},256]])
				await r(async()=>(await s.deriveBits(ap(o),ak,len)).byteLength);
			await r(async()=>(await s.deriveBits(ap({nonce:new Uint8Array(0),version:0x13}),ak,256)).byteLength);
			await r(async()=>(await s.deriveKey(ap({}),ak,{name:'AES-GCM',length:256},false,['encrypt'])).algorithm.length);
			await r(async()=>(await s.deriveKey(hp,hk,'Argon2id',false,['deriveBits'])).type);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "128|256|0|NotSupportedError|0|NotSupportedError|DataError|128|256|128|NotSupportedError|0|" +
		"NotSupportedError|NotSupportedError|NotSupportedError|NotSupportedError|NotSupportedError|SyntaxError|" +
		"NotSupportedError|0|OperationError|OperationError|" +
		"OperationError|OperationError|OperationError|OperationError|OperationError|OperationError|OperationError|OperationError|" +
		"32|256|OperationError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

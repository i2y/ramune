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

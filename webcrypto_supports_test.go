package ramune_test

import (
	"os"
	"strings"
	"testing"
)

// TestSubtleCryptoSupports checks SubtleCrypto.supports() of the Modern
// Algorithms draft: WebIDL's overloads, the operations' parameter steps, the
// additional algorithm of deriveKey, wrapKey, unwrapKey, encapsulateKey and
// decapsulateKey, and this implementation's limits, which make supports()
// false where the operation would fail. Each case prints only when supports()
// does not give the expected answer.
func TestSubtleCryptoSupports(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc,S=SubtleCrypto.supports;
			let u16=new Uint8Array(16),u12=new Uint8Array(12);
			let hkdf={name:'HKDF',hash:'SHA-256',salt:u16,info:u16};
			let pbkdf2={name:'PBKDF2',hash:'SHA-256',salt:u16,iterations:1};
			let argon={name:'Argon2id',nonce:u16,parallelism:1,memory:8,passes:1};
			let rsa=(bits,e,hash)=>({name:'RSA-PSS',modulusLength:bits,publicExponent:Uint8Array.from(e),hash:hash||'SHA-256'});
			let p256=await s.generateKey({name:'ECDH',namedCurve:'P-256'},false,['deriveBits']);
			let p521=await s.generateKey({name:'ECDH',namedCurve:'P-521'},false,['deriveBits']);
			let x25519=await s.generateKey('X25519',false,['deriveBits']);
			let cases=[
				// The operations, and algorithms that have them or not.
				[true,'digest','SHA-256'],[true,'digest','SHA3-512'],[true,'sign','HMAC'],[true,'sign','Ed25519'],
				[false,'encrypt','HMAC'],[false,'digest','HMAC'],[false,'digest','sha-256x'],[false,'bogus','SHA-256'],
				[false,'','SHA-256'],[false,'GENERATEKEY',{name:'AES-GCM',length:128}],[false,'get key length','HKDF'],
				[false,'encapsulate','ML-KEM-768'],[true,'encapsulateBits','ML-KEM-768'],[true,'decapsulateBits','MLKEM768-X25519'],
				[false,'encapsulateBits','AES-GCM'],[false,'digest',{}],[false,'digest',256],
				[true,'generateKey',{name:'AES-KW',length:256}],[true,'importKey','AES-KW'],[false,'encrypt','AES-KW'],
				[true,'wrapKey','AES-KW'],[true,'unwrapKey','AES-KW'],
				// exportKey and getPublicKey.
				[true,'exportKey','AES-GCM'],[true,'exportKey','ML-KEM-512'],[false,'exportKey','HKDF'],[false,'exportKey','PBKDF2'],
				[false,'exportKey','Argon2id'],[true,'getPublicKey','RSA-OAEP'],[true,'getPublicKey','X25519'],
				[true,'getPublicKey','ML-DSA-44'],[true,'getPublicKey','MLKEM1024-P384'],[false,'getPublicKey','HMAC'],
				[false,'getPublicKey','AES-GCM'],
				// Generate key.
				[true,'generateKey',{name:'AES-GCM',length:192}],[false,'generateKey',{name:'AES-GCM',length:100}],
				[true,'generateKey',{name:'HMAC',hash:'SHA-1'}],[false,'generateKey',{name:'HMAC',hash:'SHA-25'}],
				[false,'generateKey',{name:'HMAC',hash:'SHA-256',length:0}],[true,'generateKey',{name:'HMAC',hash:'SHA-256',length:7}],
				[true,'generateKey',{name:'HMAC',hash:'SHA3-384'}],
				[false,'generateKey',{name:'HMAC',hash:{name:'cSHAKE128',outputLength:256}}],
				[false,'generateKey',{name:'ECDH',namedCurve:'P-51'}],[true,'generateKey',{name:'ECDSA',namedCurve:'P-521'}],
				[true,'generateKey',rsa(2048,[1,0,1])],[true,'generateKey',rsa(2048,[0,0,3])],[false,'generateKey',rsa(2048,[1])],
				[false,'generateKey',rsa(2048,[4])],[false,'generateKey',rsa(3,[1,0,1])],[false,'generateKey',rsa(256,[1,0,1])],
				[true,'generateKey',rsa(16384,[1,0,1])],[false,'generateKey',rsa(16385,[1,0,1])],
				[false,'generateKey',rsa(2048,[0x80,0,0,1])],[false,'generateKey',rsa(2048,new Array(256).fill(255))],
				[true,'generateKey',rsa(2048,[1,0,1],'SHA3-256')],[false,'generateKey',rsa(2048,[1,0,1],'SHA-56')],
				[true,'generateKey',{name:'KMAC128',length:0}],[false,'generateKey',{name:'KMAC256',length:100}],
				// Import key.
				[false,'importKey',{name:'HMAC',hash:'SHA-256',length:0}],[true,'importKey',{name:'HMAC',hash:'SHA3-256'}],
				[false,'importKey',{name:'ECDSA',namedCurve:'not-a-curve'}],[false,'importKey',{name:'ECDH',namedCurve:'P-1'}],
				[true,'importKey',{name:'RSA-OAEP',hash:'SHA3-512'}],
				[false,'importKey',{name:'RSA-OAEP',hash:{name:'TurboSHAKE128',outputLength:256}}],
				[false,'importKey',{name:'KMAC128',length:12}],[true,'importKey',{name:'KMAC128',length:16}],
				// Encrypt and decrypt.
				[true,'encrypt',{name:'AES-CBC',iv:u16}],[false,'encrypt',{name:'AES-CBC',iv:new Uint8Array(10)}],
				[true,'encrypt',{name:'AES-CTR',counter:u16,length:64}],[false,'encrypt',{name:'AES-CTR',counter:new Uint8Array(10),length:64}],
				[false,'encrypt',{name:'AES-CTR',counter:u16,length:0}],[false,'decrypt',{name:'AES-CTR',counter:u16,length:129}],
				[true,'encrypt',{name:'AES-GCM',iv:u12,tagLength:32}],[false,'encrypt',{name:'AES-GCM',iv:u12,tagLength:100}],
				[false,'decrypt',{name:'AES-GCM',iv:u12,tagLength:100}],[false,'encrypt',{name:'AES-GCM',iv:new Uint8Array(0)}],
				[true,'encrypt',{name:'AES-OCB',iv:new Uint8Array(15)}],[false,'encrypt',{name:'AES-OCB',iv:u16}],
				[false,'encrypt',{name:'AES-OCB',iv:new Uint8Array(0)}],[false,'decrypt',{name:'AES-OCB',iv:u12,tagLength:32}],
				[true,'encrypt',{name:'ChaCha20-Poly1305',iv:u12,tagLength:128}],
				[false,'encrypt',{name:'ChaCha20-Poly1305',iv:u12,tagLength:100}],
				[false,'decrypt',{name:'ChaCha20-Poly1305',iv:new Uint8Array(10)}],[true,'encrypt',{name:'RSA-OAEP',label:u16}],
				// Sign, verify and digest.
				[true,'sign',{name:'ECDSA',hash:'SHA3-256'}],[false,'sign',{name:'ECDSA',hash:{name:'cSHAKE128',outputLength:256}}],
				[true,'verify',{name:'ML-DSA-65',context:new Uint8Array(255)}],[false,'sign',{name:'ML-DSA-65',context:new Uint8Array(256)}],
				[true,'sign',{name:'KMAC128',outputLength:256}],[false,'verify',{name:'KMAC128',outputLength:100}],
				[true,'digest',{name:'cSHAKE256',outputLength:0}],[false,'digest',{name:'cSHAKE128',outputLength:100}],
				[false,'digest',{name:'TurboSHAKE128',outputLength:0}],[false,'digest',{name:'TurboSHAKE256',outputLength:256,domainSeparation:0x80}],
				[true,'digest',{name:'TurboSHAKE256',outputLength:256,domainSeparation:0x7f}],[false,'digest',{name:'KT128',outputLength:12}],
				// Derive bits.
				[true,'deriveBits',hkdf,256],[false,'deriveBits',hkdf],[false,'deriveBits',hkdf,null],[false,'deriveBits',hkdf,11],
				[true,'deriveBits',hkdf,255*256],[false,'deriveBits',hkdf,255*256+8],[true,'deriveBits',{...hkdf,hash:'SHA3-512'},255*512],
				[false,'deriveBits',{...hkdf,hash:'SHA-25'},256],[true,'deriveBits',pbkdf2,0],[false,'deriveBits',{...pbkdf2,iterations:0},256],
				[true,'deriveBits',pbkdf2,65536*8],[false,'deriveBits',pbkdf2,65536*8+8],[true,'deriveBits',argon,256],
				[false,'deriveBits',argon,24],[false,'deriveBits',{...argon,version:16},256],[false,'deriveBits',{...argon,parallelism:2},256],
				[false,'deriveBits',{...argon,passes:0},256],[true,'deriveBits',{...argon,nonce:new Uint8Array(4)},256],
				[true,'deriveBits',{name:'ECDH',public:p256.publicKey}],[true,'deriveBits',{name:'ECDH',public:p256.publicKey},256],
				[false,'deriveBits',{name:'ECDH',public:p256.publicKey},257],[true,'deriveBits',{name:'ECDH',public:p521.publicKey},528],
				[false,'deriveBits',{name:'ECDH',public:p521.publicKey},529],[false,'deriveBits',{name:'ECDH',public:p256.privateKey},128],
				[false,'deriveBits',{name:'ECDH',public:x25519.publicKey},128],[true,'deriveBits',{name:'X25519',public:x25519.publicKey},256],
				[false,'deriveBits',{name:'X25519',public:x25519.publicKey},257],
				// The additional algorithm.
				[true,'deriveKey',hkdf,{name:'AES-GCM',length:256}],[false,'deriveKey',hkdf,{name:'AES-GCM',length:100}],
				[true,'deriveKey',hkdf,{name:'HMAC',hash:'SHA-256'}],[false,'deriveKey',hkdf,{name:'HMAC',hash:'SHA-256',length:65288}],
				[true,'deriveKey',pbkdf2,{name:'HMAC',hash:'SHA3-256'}],[false,'deriveKey',hkdf,'HKDF'],[true,'deriveKey',hkdf,'KMAC128'],
				[true,'deriveKey',argon,'ChaCha20-Poly1305'],[false,'deriveKey',hkdf,'Ed25519'],[false,'deriveKey',hkdf],
				[false,'deriveKey',{name:'ECDH',public:p256.publicKey},{name:'HMAC',hash:'SHA-256'}],
				[true,'deriveKey',{name:'ECDH',public:p521.publicKey},{name:'HMAC',hash:'SHA-256'}],
				[true,'deriveKey',{name:'X25519',public:x25519.publicKey},{name:'AES-GCM',length:256}],
				[false,'deriveKey',{name:'X25519',public:x25519.publicKey},{name:'HMAC',hash:'SHA-256'}],
				[true,'wrapKey','AES-KW','AES-GCM'],[false,'wrapKey','AES-KW','HKDF'],[true,'unwrapKey','AES-KW','PBKDF2'],
				[true,'unwrapKey','AES-KW','AES-GCM'],[true,'wrapKey',{name:'AES-GCM',iv:u12},{name:'HMAC',hash:'SHA-256'}],
				[true,'wrapKey',{name:'AES-OCB',iv:u12},'AES-KW'],[false,'wrapKey',{name:'AES-OCB',iv:u16},'AES-KW'],
				[true,'unwrapKey',{name:'ChaCha20-Poly1305',iv:u12},'AES-KW'],[true,'wrapKey','RSA-OAEP',{name:'HMAC',hash:'SHA-256'}],
				[false,'wrapKey','Ed25519','AES-KW'],
				[true,'encapsulateKey','ML-KEM-768',{name:'HMAC',hash:'SHA-256',length:256}],
				[true,'decapsulateKey','ML-KEM-768',{name:'HMAC',hash:'SHA-256',length:256}],
				[false,'encapsulateKey','ML-KEM-768',{name:'HMAC',hash:'SHA-256',length:128}],
				[false,'encapsulateKey','ML-KEM-768',{name:'HMAC',hash:'SHA-256',length:512}],
				[true,'decapsulateKey','ML-KEM-1024',{name:'HMAC',hash:'SHA-512'}],[false,'encapsulateKey','ML-KEM-768','Ed25519'],
				[true,'encapsulateKey','MLKEM768-P256',{name:'AES-GCM'}],[true,'encapsulateKey','ML-KEM-512','AES-KW'],
				[true,'encapsulateKey','MLKEM768-X25519','ChaCha20-Poly1305'],[true,'encapsulateKey','ML-KEM-768','HKDF'],
				[true,'encapsulateKey','ML-KEM-768',{name:'KMAC128',length:256}],[false,'encapsulateKey','ML-KEM-768',{name:'KMAC128',length:128}],
				[false,'encapsulateKey','AES-GCM','AES-GCM'],[true,'encapsulateBits','ML-KEM-768','AES-GCM'],
				// WebIDL's overloads: undefined, null and numbers are lengths,
				// other values algorithms.
				[false,'deriveBits','HKDF',true],[false,'deriveBits',hkdf,'256'],[false,'deriveBits',hkdf,undefined],
			];
			let n=0;
			for(let [want,...args] of cases){
				n++;
				let got;
				try{got=S(...args)}catch(e){got=e.name}
				if(got!==want)out.push('case '+n+' '+args[0]+' '+JSON.stringify(args.slice(1))+': got '+got+', want '+want);
			}
			let throws=(label,f)=>{try{f();out.push(label+' did not throw')}catch(e){if(e.name!=='TypeError')out.push(label+' threw '+e.name)}};
			throws('no arguments',()=>S());
			throws('one argument',()=>S('digest'));
			throws('a Symbol operation',()=>S(Symbol(),'SHA-256'));
			throws('a Symbol algorithm',()=>S('digest',Symbol()));
			throws('a NaN length',()=>S('deriveBits',hkdf,NaN));
			throws('a negative length',()=>S('deriveBits',hkdf,-1));
			throws('a length of 2^32',()=>S('deriveBits',hkdf,2**32));
			throws('new',()=>new S('digest','SHA-256'));
			let order=[];
			S({toString(){order.push('operation');return 'digest'}},{get name(){order.push('algorithm');return 'SHA-256'}});
			// Normalizing reads the name again; the operation comes first.
			if(order.slice(0,2).join()!=='operation,algorithm')out.push('conversion order '+order.join());
			let d=Object.getOwnPropertyDescriptor(SubtleCrypto,'supports');
			if(!d.writable||!d.enumerable||!d.configurable||S.length!==2||S.name!=='supports'||'supports' in SubtleCrypto.prototype){
				out.push('shape '+JSON.stringify([d.writable,d.enumerable,d.configurable,S.length,S.name,'supports' in SubtleCrypto.prototype]));
			}
			out.push('ran '+n);
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	if got != "ran 163" {
		t.Fatalf("%s", strings.ReplaceAll(got, "|", "\n"))
	}
}

// TestWebCryptoParameterStepOrder checks that the operations run the steps
// that read only their parameters first, in the specifications' order, so
// they reject where supports() says false, with the error the steps throw.
func TestWebCryptoParameterStepOrder(t *testing.T) {
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		(async()=>{
			let s=crypto.subtle,out=__wc,u16=new Uint8Array(16);
			let r=async(label,f)=>{try{await f();out.push(label+' resolved')}catch(e){out.push(label+' '+e.name)}};
			let a=await s.generateKey({name:'ECDH',namedCurve:'P-256'},false,['deriveBits']);
			let b=await s.generateKey({name:'ECDH',namedCurve:'P-384'},false,['deriveBits']);
			// The length is checked against the public key's curve before
			// the curves are compared.
			await r('ecdh-length',()=>s.deriveBits({name:'ECDH',public:b.publicKey},a.privateKey,400));
			await r('ecdh-curve',()=>s.deriveBits({name:'ECDH',public:b.publicKey},a.privateKey,300));
			await r('ecdh-private-public',()=>s.deriveBits({name:'ECDH',public:b.privateKey},a.privateKey,1000));
			await r('ecdh-257',()=>s.deriveBits({name:'ECDH',public:a.publicKey},a.privateKey,257));
			let x=await s.generateKey('X25519',false,['deriveBits']);
			await r('x25519-257',()=>s.deriveBits({name:'X25519',public:x.publicKey},x.privateKey,257));
			await r('ecdh-x25519',()=>s.deriveBits({name:'ECDH',public:x.publicKey},a.privateKey,1000));
			// HMAC's zero length comes before its usages, and the curve
			// before the key data.
			await r('hmac-import-zero',()=>s.importKey('raw',u16,{name:'HMAC',hash:'SHA-256',length:0},true,['encrypt']));
			await r('ec-import-curve',()=>s.importKey('raw',new Uint8Array(3),{name:'ECDSA',namedCurve:'P-1'},true,['verify']));
			await r('hmac-generate-zero',()=>s.generateKey({name:'HMAC',hash:'SHA-256',length:0},true,['sign']));
			await r('rsa-generate-exponent',()=>s.generateKey({name:'RSA-OAEP',modulusLength:2048,publicExponent:new Uint8Array([4]),hash:'SHA-256'},true,['encrypt']));
			let k=await s.importKey('raw',u16,'HKDF',false,['deriveBits']);
			await r('hkdf-max',async()=>out.push((await s.deriveBits({name:'HKDF',hash:'SHA-256',salt:u16,info:u16},k,255*256)).byteLength));
			await r('hkdf-over',()=>s.deriveBits({name:'HKDF',hash:'SHA-256',salt:u16,info:u16},k,255*256+8));
			let md=await s.generateKey('ML-DSA-44',false,['sign','verify']);
			await r('mldsa-context',()=>s.sign({name:'ML-DSA-44',context:new Uint8Array(256)},md.privateKey,u16));
			let gcm=await s.generateKey({name:'AES-GCM',length:128},false,['encrypt','decrypt']);
			await r('gcm-empty-iv',()=>s.encrypt({name:'AES-GCM',iv:new Uint8Array(0)},gcm,u16));
			await r('ocb-empty-iv',async()=>s.encrypt({name:'AES-OCB',iv:new Uint8Array(0)},await s.generateKey({name:'AES-OCB',length:128},false,['encrypt']),u16));
			// AES-OCB wraps keys with its encrypt operation.
			let w=await s.generateKey({name:'AES-OCB',length:128},false,['wrapKey']);
			let wrapped=await s.generateKey({name:'AES-GCM',length:128},true,['encrypt']);
			await r('ocb-wrap',async()=>out.push((await s.wrapKey('raw',wrapped,w,{name:'AES-OCB',iv:new Uint8Array(12)})).byteLength));
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "ecdh-length OperationError|ecdh-curve InvalidAccessError|ecdh-private-public InvalidAccessError|ecdh-257 OperationError|" +
		"x25519-257 OperationError|ecdh-x25519 InvalidAccessError|hmac-import-zero DataError|ec-import-curve NotSupportedError|" +
		"hmac-generate-zero OperationError|rsa-generate-exponent OperationError|8160|hkdf-max resolved|hkdf-over OperationError|" +
		"mldsa-context OperationError|gcm-empty-iv OperationError|ocb-empty-iv OperationError|" +
		"32|ocb-wrap resolved"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// TestWebCryptoSHA3KeyedAlgorithms checks the keyed algorithms with SHA-3
// hashes against node's (OpenSSL's) results in testdata/webcrypto/sha3.json,
// HMAC's default key lengths (the hashes' block sizes, as WebCrypto's
// editor's draft gives them), the JSON Web Keys of such keys, which have no
// JOSE alg, and the extendable-output functions, which no keyed algorithm
// takes.
func TestWebCryptoSHA3KeyedAlgorithms(t *testing.T) {
	fixture, err := os.ReadFile("testdata/webcrypto/sha3.json")
	if err != nil {
		t.Fatal(err)
	}
	got := evalWebcryptoStrings(t, `
		globalThis.__wc=[];
		const node=`+string(fixture)+`;
		(async()=>{
			let s=crypto.subtle,out=__wc;
			let hex=b=>Array.from(new Uint8Array(b)).map(x=>x.toString(16).padStart(2,'0')).join('');
			let unhex=h=>Uint8Array.from(h.match(/../g),x=>parseInt(x,16));
			let unb64=b=>Uint8Array.from(atob(b),c=>c.charCodeAt(0));
			let check=(label,a,b)=>out.push(label+(a===b?' ok':' differs: '+a));
			let data=new TextEncoder().encode(node.data),key32=Uint8Array.from({length:32},(_,i)=>i);
			for(let hash of ['SHA3-256','SHA3-384','SHA3-512']){
				let k=await s.importKey('raw',key32,{name:'HMAC',hash},false,['sign']);
				check('hmac '+hash,hex(await s.sign('HMAC',k,data)),node.hmac[hash]);
			}
			let ikm=await s.importKey('raw',new Uint8Array(22).fill(11),'HKDF',false,['deriveBits']);
			check('hkdf',hex(await s.deriveBits({name:'HKDF',hash:'SHA3-256',salt:Uint8Array.from({length:13},(_,i)=>i),info:Uint8Array.from({length:10},(_,i)=>0xf0+i)},ikm,336)),node.hkdf);
			let pw=await s.importKey('raw',new TextEncoder().encode('password'),'PBKDF2',false,['deriveBits']);
			check('pbkdf2',hex(await s.deriveBits({name:'PBKDF2',hash:'SHA3-512',salt:new TextEncoder().encode('salt'),iterations:2},pw,512)),node.pbkdf2);
			let pkcs8=unb64(node.rsaPKCS8),spki=unb64(node.rsaSPKI);
			let pkcs1=await s.importKey('pkcs8',pkcs8,{name:'RSASSA-PKCS1-v1_5',hash:'SHA3-256'},false,['sign']);
			check('rsassa',hex(await s.sign('RSASSA-PKCS1-v1_5',pkcs1,data)),node.rsassa);
			let pss=await s.importKey('spki',spki,{name:'RSA-PSS',hash:'SHA3-384'},false,['verify']);
			out.push('pss '+await s.verify({name:'RSA-PSS',saltLength:32},pss,unhex(node.pss),data));
			let oaep=await s.importKey('pkcs8',pkcs8,{name:'RSA-OAEP',hash:'SHA3-512'},false,['decrypt']);
			out.push('oaep '+new TextDecoder().decode(await s.decrypt({name:'RSA-OAEP',label:new TextEncoder().encode('label')},oaep,unhex(node.oaep))));
			let ec=await s.importKey('spki',unb64(node.ecSPKI),{name:'ECDSA',namedCurve:'P-384'},false,['verify']);
			out.push('ecdsa '+await s.verify({name:'ECDSA',hash:'SHA3-384'},ec,unhex(node.ecdsa),data));
			// HMAC keys' default lengths and their JSON Web Keys.
			for(let hash of ['SHA3-256','SHA3-384','SHA3-512']){
				let k=await s.generateKey({name:'HMAC',hash},true,['sign']);
				let jwk=await s.exportKey('jwk',k);
				out.push(hash+' '+k.algorithm.length+' '+(new Uint8Array(await s.exportKey('raw',k)).length*8)+' '+('alg' in jwk));
			}
			let h=await s.importKey('raw',key32,{name:'HMAC',hash:'SHA3-256'},true,['sign']);
			let hjwk=await s.exportKey('jwk',h);
			let back=await s.importKey('jwk',{...hjwk,alg:'HS256'},{name:'HMAC',hash:'SHA3-256'},false,['sign']);
			out.push('hmac jwk '+back.algorithm.hash.name);
			// An RSA key whose hash has no JOSE alg exports no JSON Web Key,
			// and takes one only without an alg.
			let r=async(label,f)=>{try{await f();out.push(label+' resolved')}catch(e){out.push(label+' '+e.name)}};
			let rsaKey=await s.importKey('spki',spki,{name:'RSA-OAEP',hash:'SHA3-256'},true,['encrypt']);
			await r('rsa jwk export',()=>s.exportKey('jwk',rsaKey));
			let sha256Key=await s.importKey('spki',spki,{name:'RSA-OAEP',hash:'SHA-256'},true,['encrypt']);
			let rjwk=await s.exportKey('jwk',sha256Key);
			await r('rsa jwk alg',()=>s.importKey('jwk',rjwk,{name:'RSA-OAEP',hash:'SHA3-256'},false,['encrypt']));
			let {alg,...noAlg}=rjwk;
			await r('rsa jwk no alg',()=>s.importKey('jwk',noAlg,{name:'RSA-OAEP',hash:'SHA3-256'},false,['encrypt']));
			// Extendable-output functions are digests only.
			let xof={name:'cSHAKE128',outputLength:256};
			await r('hmac xof',()=>s.generateKey({name:'HMAC',hash:xof},false,['sign']));
			await r('rsa xof',()=>s.importKey('spki',spki,{name:'RSA-PSS',hash:{name:'TurboSHAKE256',outputLength:512}},false,['verify']));
			await r('ecdsa xof',()=>s.verify({name:'ECDSA',hash:{name:'KT128',outputLength:256}},ec,unhex(node.ecdsa),data));
			await r('hkdf xof',()=>s.deriveBits({name:'HKDF',hash:xof,salt:data,info:data},ikm,256));
		})().catch(e=>__wc.push('threw',e.name,e.message));
	`)
	want := "hmac SHA3-256 ok|hmac SHA3-384 ok|hmac SHA3-512 ok|hkdf ok|pbkdf2 ok|rsassa ok|pss true|oaep abc|ecdsa true|" +
		"SHA3-256 1088 1088 false|SHA3-384 832 832 false|SHA3-512 576 576 false|hmac jwk SHA3-256|" +
		"rsa jwk export NotSupportedError|rsa jwk alg DataError|rsa jwk no alg resolved|" +
		"hmac xof NotSupportedError|rsa xof NotSupportedError|ecdsa xof NotSupportedError|hkdf xof NotSupportedError"
	if got != want {
		t.Fatalf("got  %s\nwant %s", strings.ReplaceAll(got, "|", "\n"), want)
	}
}

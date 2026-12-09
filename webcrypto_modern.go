package ramune

import (
	gocrypto "crypto"
	"crypto/aes"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"fmt"

	"github.com/i2y/ramune/internal/argon2"
	"github.com/i2y/ramune/internal/ocb"
	"github.com/i2y/ramune/internal/turboshake"
	"golang.org/x/crypto/chacha20poly1305"
)

func modernWebcryptoAlgorithm(alg string) bool {
	switch alg {
	case "SHA3-256", "SHA3-384", "SHA3-512", "cSHAKE128", "cSHAKE256", "TurboSHAKE128", "TurboSHAKE256", "KT128", "KT256", "KMAC128", "KMAC256", "AES-OCB", "ChaCha20-Poly1305", "ML-DSA-44", "ML-DSA-65", "ML-DSA-87", "ML-KEM-768", "ML-KEM-1024", "MLKEM768-P256", "MLKEM768-X25519", "MLKEM1024-P384", "Argon2d", "Argon2i", "Argon2id":
		return true
	}
	return false
}

func isMLDSA(alg string) bool { return alg == "ML-DSA-44" || alg == "ML-DSA-65" || alg == "ML-DSA-87" }
func isMLKEM(alg string) bool { return alg == "ML-KEM-768" || alg == "ML-KEM-1024" }
func isHybridKEM(alg string) bool {
	return alg == "MLKEM768-P256" || alg == "MLKEM768-X25519" || alg == "MLKEM1024-P384"
}
func isKEM(alg string) bool { return isMLKEM(alg) || isHybridKEM(alg) }

func mldsaParameters(alg string) mldsa.Parameters {
	switch alg {
	case "ML-DSA-44":
		return mldsa.MLDSA44()
	case "ML-DSA-65":
		return mldsa.MLDSA65()
	}
	return mldsa.MLDSA87()
}

type modernPublic struct{ raw []byte }
type modernPrivate struct{ seed []byte }

// modernWebcryptoMaterial returns the material of a key of the draft's
// algorithms (see webcryptoMaterial): a secret key's bytes, and as for the
// other asymmetric keys, the SubjectPublicKeyInfo or PKCS #8 encoding of an
// ML-DSA or ML-KEM key, which KeyObject.from reads. A hybrid KEM key has no
// such encoding: its material is its public key or its seed (see
// hybridKEMComponentKeys for its KeyObject handles).
func modernWebcryptoMaterial(typ, alg string, k *webcryptoKey) ([]byte, error) {
	if typ == "secret" {
		return append([]byte(nil), k.secret...), nil
	}
	switch x := k.modern.(type) {
	case modernPublic:
		if isHybridKEM(alg) {
			return append([]byte(nil), x.raw...), nil
		}
		return modernSPKI(alg, x.raw)
	case modernPrivate:
		if isHybridKEM(alg) {
			return append([]byte(nil), x.seed...), nil
		}
		return modernPKCS8(alg, x.seed)
	}
	return nil, wcOpError("the key cannot be represented")
}

// parseModernWebcryptoMaterial is the key of material that
// modernWebcryptoMaterial returned.
func parseModernWebcryptoMaterial(typ, alg string, material []byte) (*webcryptoKey, error) {
	if typ == "secret" {
		return &webcryptoKey{secret: append([]byte(nil), material...)}, nil
	}
	if isHybridKEM(alg) {
		body := append([]byte(nil), material...)
		if typ == "public" {
			return &webcryptoKey{modern: modernPublic{raw: body}}, nil
		}
		return &webcryptoKey{modern: modernPrivate{seed: body}}, nil
	}
	format := "spki"
	if typ == "private" {
		format = "pkcs8"
	}
	res, _, err := importModern(format, material, alg)
	if err != nil {
		return nil, err
	}
	return res["key"].(*webcryptoKey), nil
}

// modernSPKI is the SubjectPublicKeyInfo of an ML-DSA or ML-KEM public key.
func modernSPKI(alg string, raw []byte) ([]byte, error) {
	if isMLDSA(alg) {
		p, err := mldsa.NewPublicKey(mldsaParameters(alg), raw)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return x509.MarshalPKIXPublicKey(p)
	}
	return marshalMLKEMSPKI(alg, raw)
}

// modernPKCS8 is the PKCS #8 PrivateKeyInfo of an ML-DSA or ML-KEM private
// key, in the seed form the draft exports.
func modernPKCS8(alg string, seed []byte) ([]byte, error) {
	if isMLDSA(alg) {
		p, err := mldsa.NewPrivateKey(mldsaParameters(alg), seed)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return x509.MarshalPKCS8PrivateKey(p)
	}
	return marshalMLKEMPKCS8(alg, seed)
}

// hybridKEMComponentKeys returns the DER encodings of the two keys a hybrid
// KEM key is made of, as Node's CryptoKey of such a key holds them in its
// handle and its secondary handle: the ML-KEM key, then the elliptic curve
// key (PKCS #8 for a private key, SubjectPublicKeyInfo for a public one).
// material is the key's (see modernWebcryptoMaterial).
func hybridKEMComponentKeys(private bool, alg string, material []byte) ([]byte, []byte, error) {
	pqAlg := "ML-KEM-768"
	if hybridParams(alg).mlkem1024 {
		pqAlg = "ML-KEM-1024"
	}
	if private {
		pq, t, err := hybridKeysFromSeed(alg, material)
		if err != nil {
			return nil, nil, err
		}
		var seed []byte
		switch k := pq.(type) {
		case *mlkem.DecapsulationKey768:
			seed = k.Bytes()
		case *mlkem.DecapsulationKey1024:
			seed = k.Bytes()
		}
		a, err := marshalMLKEMPKCS8(pqAlg, seed)
		if err != nil {
			return nil, nil, err
		}
		b, err := x509.MarshalPKCS8PrivateKey(t)
		return a, b, err
	}
	pq, t, err := hybridPublic(alg, material)
	if err != nil {
		return nil, nil, err
	}
	var raw []byte
	switch k := pq.(type) {
	case *mlkem.EncapsulationKey768:
		raw = k.Bytes()
	case *mlkem.EncapsulationKey1024:
		raw = k.Bytes()
	}
	a, err := marshalMLKEMSPKI(pqAlg, raw)
	if err != nil {
		return nil, nil, err
	}
	b, err := x509.MarshalPKIXPublicKey(t)
	return a, b, err
}

func encodeWebcryptoMaterial(b []byte) string { return b64uEncode(b) }

func modernDigest(alg string, data, functionName, customization []byte, outputLength, domain int) ([]byte, bool, error) {
	n := outputLength / 8
	switch alg {
	case "cSHAKE128", "cSHAKE256":
		// Go's cSHAKE is byte-oriented: the draft has such an
		// implementation reject a partial byte with a NotSupportedError.
		if outputLength%8 != 0 {
			return nil, true, fmt.Errorf("NotSupportedError: the cSHAKE outputLength must be a multiple of 8")
		}
	case "TurboSHAKE128", "TurboSHAKE256", "KT128", "KT256":
		if outputLength == 0 || outputLength%8 != 0 {
			return nil, true, wcOpError("outputLength must be a positive multiple of 8")
		}
	}
	switch alg {
	case "SHA3-256":
		x := sha3.Sum256(data)
		return x[:], true, nil
	case "SHA3-384":
		x := sha3.Sum384(data)
		return x[:], true, nil
	case "SHA3-512":
		x := sha3.Sum512(data)
		return x[:], true, nil
	case "cSHAKE128", "cSHAKE256":
		var h *sha3.SHAKE
		if alg == "cSHAKE128" {
			h = sha3.NewCSHAKE128(functionName, customization)
		} else {
			h = sha3.NewCSHAKE256(functionName, customization)
		}
		h.Write(data)
		out := make([]byte, n)
		h.Read(out)
		return out, true, nil
	case "TurboSHAKE128", "TurboSHAKE256":
		// RFC 9861: the domain separation byte is from 0x01 to 0x7F.
		if domain < 0x01 || domain > 0x7f {
			return nil, true, wcOpError("domainSeparation must be from 0x01 to 0x7F")
		}
		if alg == "TurboSHAKE128" {
			return turboshake.Sum128(data, byte(domain), n), true, nil
		}
		return turboshake.Sum256(data, byte(domain), n), true, nil
	case "KT128":
		return turboshake.KangarooTwelve(128, data, customization, n), true, nil
	case "KT256":
		return turboshake.KangarooTwelve(256, data, customization, n), true, nil
	}
	return nil, false, nil
}

func spLeftEncode(x uint64) []byte {
	n := 1
	for v := x; v > 255; v >>= 8 {
		n++
	}
	out := make([]byte, n+1)
	out[0] = byte(n)
	for i := n; i > 0; i-- {
		out[i] = byte(x)
		x >>= 8
	}
	return out
}
func spRightEncode(x uint64) []byte {
	n := 1
	for v := x; v > 255; v >>= 8 {
		n++
	}
	out := make([]byte, n+1)
	for i := n - 1; i >= 0; i-- {
		out[i] = byte(x)
		x >>= 8
	}
	out[n] = byte(n)
	return out
}
func spEncodeString(s []byte) []byte { return append(spLeftEncode(uint64(len(s))*8), s...) }
func spBytePad(s []byte, w int) []byte {
	out := append(spLeftEncode(uint64(w)), s...)
	for len(out)%w != 0 {
		out = append(out, 0)
	}
	return out
}

func kmac(alg string, key, data, custom []byte, bits int) []byte {
	var h *sha3.SHAKE
	if alg == "KMAC128" {
		h = sha3.NewCSHAKE128([]byte("KMAC"), custom)
	} else {
		h = sha3.NewCSHAKE256([]byte("KMAC"), custom)
	}
	h.Write(spBytePad(spEncodeString(key), h.BlockSize()))
	h.Write(data)
	h.Write(spRightEncode(uint64(bits)))
	out := make([]byte, bits/8)
	h.Read(out)
	return out
}

func generateModernKey(alg string, length int) (map[string]any, bool, error) {
	switch {
	case alg == "KMAC128" || alg == "KMAC256":
		// The draft's recommended lengths. A key may be empty (SP 800-185
		// allows a key of any length); this byte-oriented KMAC rejects a
		// partial byte with a NotSupportedError, as the draft has it.
		if length < 0 {
			length = 128
			if alg == "KMAC256" {
				length = 256
			}
		}
		if length%8 != 0 {
			return nil, true, fmt.Errorf("NotSupportedError: the KMAC key length must be a multiple of 8")
		}
		b := make([]byte, length/8)
		if _, e := rand.Read(b); e != nil {
			return nil, true, e
		}
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: b}, "length": float64(length)}, true, nil
	case alg == "AES-OCB":
		if length != 128 && length != 192 && length != 256 {
			return nil, true, wcOpError("AES key length must be 128, 192 or 256")
		}
		b := make([]byte, length/8)
		if _, e := rand.Read(b); e != nil {
			return nil, true, e
		}
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: b}, "length": float64(length)}, true, nil
	case alg == "ChaCha20-Poly1305":
		if length != -1 && length != 256 {
			return nil, true, wcOpError("ChaCha20-Poly1305 key length must be 256")
		}
		b := make([]byte, 32)
		if _, e := rand.Read(b); e != nil {
			return nil, true, e
		}
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: b}}, true, nil
	case isMLDSA(alg):
		k, e := mldsa.GenerateKey(mldsaParameters(alg))
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		return map[string]any{"publicKey": &webcryptoKey{modern: modernPublic{raw: k.PublicKey().Bytes()}}, "privateKey": &webcryptoKey{modern: modernPrivate{seed: k.Bytes()}}}, true, nil
	case alg == "ML-KEM-768":
		k, e := mlkem.GenerateKey768()
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		return map[string]any{"publicKey": &webcryptoKey{modern: modernPublic{raw: k.EncapsulationKey().Bytes()}}, "privateKey": &webcryptoKey{modern: modernPrivate{seed: k.Bytes()}}}, true, nil
	case alg == "ML-KEM-1024":
		k, e := mlkem.GenerateKey1024()
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		return map[string]any{"publicKey": &webcryptoKey{modern: modernPublic{raw: k.EncapsulationKey().Bytes()}}, "privateKey": &webcryptoKey{modern: modernPrivate{seed: k.Bytes()}}}, true, nil
	case isHybridKEM(alg):
		kem := hybridKEMGo(alg)
		priv, e := kem.GenerateKey()
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		seed, e := priv.Bytes()
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		return map[string]any{"publicKey": &webcryptoKey{modern: modernPublic{raw: priv.PublicKey().Bytes()}}, "privateKey": &webcryptoKey{modern: modernPrivate{seed: seed}}}, true, nil
	}
	return nil, false, nil
}

func hybridKEMGo(alg string) hpke.KEM {
	if alg == "MLKEM768-P256" {
		return hpke.MLKEM768P256()
	}
	if alg == "MLKEM768-X25519" {
		return hpke.MLKEM768X25519()
	}
	return hpke.MLKEM1024P384()
}

type hybridInfo struct {
	curve                                ecdh.Curve
	label                                string
	pqSize, ctSize, pointSize, curveSeed int
	mlkem1024                            bool
}

func hybridParams(alg string) hybridInfo {
	if alg == "MLKEM768-X25519" {
		return hybridInfo{ecdh.X25519(), "\\./" + "/^\\", 1184, 1088, 32, 32, false}
	}
	if alg == "MLKEM768-P256" {
		return hybridInfo{ecdh.P256(), "MLKEM768-P256", 1184, 1088, 65, 32, false}
	}
	return hybridInfo{ecdh.P384(), "MLKEM1024-P384", 1568, 1568, 97, 48, true}
}
func hybridKeysFromSeed(alg string, seed []byte) (gocrypto.Decapsulator, ecdh.KeyExchanger, error) {
	h := hybridParams(alg)
	if len(seed) != 32 {
		return nil, nil, wcDataError("invalid hybrid KEM seed length")
	}
	x := sha3.NewSHAKE256()
	x.Write(seed)
	pqseed := make([]byte, 64)
	x.Read(pqseed)
	var pq gocrypto.Decapsulator
	var err error
	if h.mlkem1024 {
		pq, err = mlkem.NewDecapsulationKey1024(pqseed)
	} else {
		pq, err = mlkem.NewDecapsulationKey768(pqseed)
	}
	if err != nil {
		return nil, nil, err
	}
	// The curve's private key is the first candidate the curve accepts
	// (rejection sampling; any 32 bytes for X25519).
	cs := make([]byte, h.curveSeed)
	for {
		x.Read(cs)
		if k, e := h.curve.NewPrivateKey(cs); e == nil {
			return pq, k, nil
		}
	}
}
func hybridPublic(alg string, raw []byte) (gocrypto.Encapsulator, *ecdh.PublicKey, error) {
	h := hybridParams(alg)
	if len(raw) != h.pqSize+h.pointSize {
		return nil, nil, wcDataError("invalid hybrid KEM public key length")
	}
	var pq gocrypto.Encapsulator
	var err error
	if h.mlkem1024 {
		pq, err = mlkem.NewEncapsulationKey1024(raw[:h.pqSize])
	} else {
		pq, err = mlkem.NewEncapsulationKey768(raw[:h.pqSize])
	}
	if err != nil {
		return nil, nil, wcDataError("invalid ML-KEM encapsulation key")
	}
	t, e := h.curve.NewPublicKey(raw[h.pqSize:])
	if e != nil {
		return nil, nil, wcDataError("invalid ECDH public key")
	}
	return pq, t, nil
}
func hybridEncap(alg string, raw []byte) ([]byte, []byte, error) {
	h := hybridParams(alg)
	pq, t, e := hybridPublic(alg, raw)
	if e != nil {
		return nil, nil, e
	}
	ssq, ctq := pq.Encapsulate()
	eph, e2 := h.curve.GenerateKey(rand.Reader)
	if e2 != nil {
		return nil, nil, e2
	}
	sst, e2 := eph.ECDH(t)
	if e2 != nil {
		return nil, nil, e2
	}
	ctt := eph.PublicKey().Bytes()
	hh := sha3.New256()
	hh.Write(ssq)
	hh.Write(sst)
	hh.Write(ctt)
	hh.Write(t.Bytes())
	hh.Write([]byte(h.label))
	ss := hh.Sum(nil)
	return ss, append(ctq, ctt...), nil
}
func hybridDecap(alg string, seed, ct []byte) ([]byte, error) {
	h := hybridParams(alg)
	if len(ct) != h.ctSize+h.pointSize {
		return nil, wcOpError("invalid ciphertext length")
	}
	pq, t, e := hybridKeysFromSeed(alg, seed)
	if e != nil {
		return nil, e
	}
	ssq, e := pq.Decapsulate(ct[:h.ctSize])
	if e != nil {
		return nil, wcOpError("decapsulation failed")
	}
	ep, e := h.curve.NewPublicKey(ct[h.ctSize:])
	if e != nil {
		return nil, wcOpError("invalid ciphertext")
	}
	sst, e := t.ECDH(ep)
	if e != nil {
		return nil, wcOpError("decapsulation failed")
	}
	hh := sha3.New256()
	hh.Write(ssq)
	hh.Write(sst)
	hh.Write(ct[h.ctSize:])
	hh.Write(t.PublicKey().Bytes())
	hh.Write([]byte(h.label))
	return hh.Sum(nil), nil
}

func signModern(k *webcryptoKey, alg string, data, custom, context []byte, outlen int) ([]byte, bool, error) {
	if alg == "KMAC128" || alg == "KMAC256" {
		if outlen%8 != 0 {
			return nil, true, fmt.Errorf("NotSupportedError: the KMAC outputLength must be a multiple of 8")
		}
		return kmac(alg, k.secret, data, custom, outlen), true, nil
	}
	if isMLDSA(alg) {
		p, ok := k.modern.(modernPrivate)
		if !ok {
			return nil, true, wcOpError("not an ML-DSA private key")
		}
		key, e := mldsa.NewPrivateKey(mldsaParameters(alg), p.seed)
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		sig, e := key.Sign(rand.Reader, data, &mldsa.Options{Context: string(context)})
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		return sig, true, nil
	}
	return nil, false, nil
}
func verifyModern(k *webcryptoKey, alg string, sig, data, custom, context []byte, outlen int) (bool, bool, error) {
	if alg == "KMAC128" || alg == "KMAC256" {
		want, _, err := signModern(k, alg, data, custom, context, outlen)
		if err != nil {
			return false, true, err
		}
		return subtle.ConstantTimeCompare(sig, want) == 1, true, nil
	}
	if isMLDSA(alg) {
		p, ok := k.modern.(modernPublic)
		if !ok {
			return false, true, wcOpError("not an ML-DSA public key")
		}
		key, e := mldsa.NewPublicKey(mldsaParameters(alg), p.raw)
		if e != nil {
			return false, true, nil
		}
		return mldsa.Verify(key, data, sig, &mldsa.Options{Context: string(context)}) == nil, true, nil
	}
	return false, false, nil
}

func cryptModern(k *webcryptoKey, alg string, data, iv, aad []byte, tagBits int, enc bool) ([]byte, bool, error) {
	if alg == "ChaCha20-Poly1305" {
		if tagBits != 128 {
			return nil, true, wcOpError("tagLength must be 128")
		}
		if len(iv) != 12 {
			return nil, true, wcOpError("iv must be 12 bytes")
		}
		x, e := chacha20poly1305.New(k.secret)
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		if enc {
			return x.Seal(nil, iv, data, aad), true, nil
		}
		out, e := x.Open(nil, iv, data, aad)
		if e != nil {
			return nil, true, wcOpError("authentication failed")
		}
		return out, true, nil
	}
	if alg == "AES-OCB" {
		if tagBits != 64 && tagBits != 96 && tagBits != 128 {
			return nil, true, wcOpError("invalid tagLength")
		}
		if len(iv) < 1 || len(iv) > 15 {
			return nil, true, wcOpError("iv must be 1 to 15 bytes")
		}
		b, e := aes.NewCipher(k.secret)
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		x, e := ocb.New(b)
		if e != nil {
			return nil, true, wcOpError(e.Error())
		}
		if enc {
			out, e := x.Seal(iv, aad, data, tagBits/8)
			if e != nil {
				return nil, true, wcOpError(e.Error())
			}
			return out, true, nil
		}
		out, e := x.Open(iv, aad, data, tagBits/8)
		if e != nil {
			return nil, true, wcOpError("authentication failed")
		}
		return out, true, nil
	}
	return nil, false, nil
}

func kemEncap(alg string, k *webcryptoKey) ([]byte, []byte, error) {
	p, ok := k.modern.(modernPublic)
	if !ok {
		return nil, nil, wcOpError("not a KEM public key")
	}
	if isHybridKEM(alg) {
		return hybridEncap(alg, p.raw)
	}
	if alg == "ML-KEM-768" {
		x, e := mlkem.NewEncapsulationKey768(p.raw)
		if e != nil {
			return nil, nil, wcOpError("invalid encapsulation key")
		}
		ss, ct := x.Encapsulate()
		return ss, ct, nil
	}
	x, e := mlkem.NewEncapsulationKey1024(p.raw)
	if e != nil {
		return nil, nil, wcOpError("invalid encapsulation key")
	}
	ss, ct := x.Encapsulate()
	return ss, ct, nil
}
func kemDecap(alg string, k *webcryptoKey, ct []byte) ([]byte, error) {
	p, ok := k.modern.(modernPrivate)
	if !ok {
		return nil, wcOpError("not a KEM private key")
	}
	if isHybridKEM(alg) {
		return hybridDecap(alg, p.seed, ct)
	}
	var ss []byte
	var e error
	if alg == "ML-KEM-768" {
		x, xerr := mlkem.NewDecapsulationKey768(p.seed)
		if xerr != nil {
			return nil, wcOpError("invalid decapsulation key")
		}
		ss, e = x.Decapsulate(ct)
	} else {
		x, xerr := mlkem.NewDecapsulationKey1024(p.seed)
		if xerr != nil {
			return nil, wcOpError("invalid decapsulation key")
		}
		ss, e = x.Decapsulate(ct)
	}
	if e != nil {
		return nil, wcOpError("decapsulation failed")
	}
	return ss, nil
}

type wcSPKI struct {
	Algo      pkix.AlgorithmIdentifier
	PublicKey asn1.BitString
}
type wcPKCS8 struct {
	Version    int
	Algo       pkix.AlgorithmIdentifier
	PrivateKey []byte
}

func mlkemOID(alg string) asn1.ObjectIdentifier {
	if alg == "ML-KEM-1024" {
		return oidMLKEM1024
	}
	return oidMLKEM768
}
func marshalMLKEMSPKI(alg string, raw []byte) ([]byte, error) {
	return asn1.Marshal(wcSPKI{pkix.AlgorithmIdentifier{Algorithm: mlkemOID(alg)}, asn1.BitString{Bytes: raw, BitLength: len(raw) * 8}})
}
func marshalMLKEMPKCS8(alg string, seed []byte) ([]byte, error) {
	inner := append([]byte{0x80, byte(len(seed))}, seed...)
	return asn1.Marshal(wcPKCS8{0, pkix.AlgorithmIdentifier{Algorithm: mlkemOID(alg)}, inner})
}

func importModern(format string, data any, alg string) (map[string]any, bool, error) {
	if !isMLDSA(alg) && !isKEM(alg) {
		return nil, false, nil
	}
	var raw []byte
	if format == "jwk" {
		j, ok := data.(map[string]any)
		if !ok {
			return nil, true, wcDataError("keyData is not a JsonWebKey")
		}
		kty, _ := jwkString(j, "kty")
		if kty != "AKP" {
			return nil, true, wcDataError("JWK kty does not match the key type")
		}
		av, _ := jwkString(j, "alg")
		if av != alg {
			return nil, true, wcDataError("JWK alg does not match the algorithm")
		}
		pub, e := jwkRequiredBytes(j, "pub")
		if e != nil {
			return nil, true, e
		}
		if pv, has := j["priv"]; has {
			ps, _ := pv.(string)
			seed, ok := b64uDecode(ps)
			if !ok {
				return nil, true, wcDataError("invalid base64url in JWK member priv")
			}
			return importModernRaw(alg, pub, seed, true)
		}
		return importModernRaw(alg, pub, nil, false)
	}
	b, e := wcBytes(data)
	if e != nil {
		return nil, true, e
	}
	raw = b
	switch format {
	case "raw-public":
		return importModernRaw(alg, raw, nil, false)
	case "raw-seed":
		return importModernRaw(alg, nil, raw, true)
	case "spki":
		if isMLDSA(alg) {
			x, e := x509.ParsePKIXPublicKey(raw)
			if e != nil {
				return nil, true, wcDataError("invalid SubjectPublicKeyInfo")
			}
			p, ok := x.(*mldsa.PublicKey)
			if !ok || p.Parameters() != mldsaParameters(alg) {
				return nil, true, wcDataError("key type does not match the algorithm")
			}
			return importModernRaw(alg, p.Bytes(), nil, false)
		}
		if isMLKEM(alg) {
			var s wcSPKI
			if rest, e := asn1.Unmarshal(raw, &s); e != nil || len(rest) != 0 || !s.Algo.Algorithm.Equal(mlkemOID(alg)) || len(s.PublicKey.Bytes) == 0 {
				return nil, true, wcDataError("invalid SubjectPublicKeyInfo")
			}
			return importModernRaw(alg, s.PublicKey.Bytes, nil, false)
		}
	case "pkcs8":
		if isMLDSA(alg) {
			x, e := x509.ParsePKCS8PrivateKey(raw)
			if e != nil {
				return nil, true, wcDataError("invalid PKCS8 private key")
			}
			p, ok := x.(*mldsa.PrivateKey)
			if !ok || p.PublicKey().Parameters() != mldsaParameters(alg) {
				return nil, true, wcDataError("key type does not match the algorithm")
			}
			return importModernRaw(alg, nil, p.Bytes(), true)
		}
		if isMLKEM(alg) {
			var p wcPKCS8
			if rest, e := asn1.Unmarshal(raw, &p); e != nil || len(rest) != 0 || !p.Algo.Algorithm.Equal(mlkemOID(alg)) || len(p.PrivateKey) != 66 || p.PrivateKey[0] != 0x80 || p.PrivateKey[1] != 64 {
				return nil, true, wcDataError("invalid PKCS8 private key")
			}
			return importModernRaw(alg, nil, p.PrivateKey[2:], true)
		}
	}
	return nil, true, fmt.Errorf("NotSupportedError: key format is not supported")
}
func importModernRaw(alg string, pub, seed []byte, private bool) (map[string]any, bool, error) {
	if private {
		want := 32
		if isMLKEM(alg) {
			want = 64
		}
		if len(seed) != want {
			return nil, true, wcDataError("invalid private seed length")
		}
		if isMLDSA(alg) {
			k, e := mldsa.NewPrivateKey(mldsaParameters(alg), seed)
			if e != nil {
				return nil, true, wcDataError("invalid ML-DSA seed")
			}
			if len(pub) > 0 && string(k.PublicKey().Bytes()) != string(pub) {
				return nil, true, wcDataError("private key does not match public key")
			}
		}
		if isMLKEM(alg) {
			var ek []byte
			if alg == "ML-KEM-768" {
				k, e := mlkem.NewDecapsulationKey768(seed)
				if e != nil {
					return nil, true, wcDataError("invalid ML-KEM seed")
				}
				ek = k.EncapsulationKey().Bytes()
			} else {
				k, e := mlkem.NewDecapsulationKey1024(seed)
				if e != nil {
					return nil, true, wcDataError("invalid ML-KEM seed")
				}
				ek = k.EncapsulationKey().Bytes()
			}
			if len(pub) > 0 && string(ek) != string(pub) {
				return nil, true, wcDataError("private key does not match public key")
			}
		}
		if isHybridKEM(alg) {
			pq, t, e := hybridKeysFromSeed(alg, seed)
			if e != nil {
				return nil, true, e
			}
			raw := append(pq.Encapsulator().Bytes(), t.PublicKey().Bytes()...)
			if len(pub) > 0 && string(raw) != string(pub) {
				return nil, true, wcDataError("private key does not match public key")
			}
		}
		return map[string]any{"type": "private", "key": &webcryptoKey{modern: modernPrivate{seed: append([]byte(nil), seed...)}}}, true, nil
	}
	if isMLDSA(alg) {
		if _, e := mldsa.NewPublicKey(mldsaParameters(alg), pub); e != nil {
			return nil, true, wcDataError("invalid ML-DSA public key")
		}
	}
	if isMLKEM(alg) {
		var e error
		if alg == "ML-KEM-768" {
			_, e = mlkem.NewEncapsulationKey768(pub)
		} else {
			_, e = mlkem.NewEncapsulationKey1024(pub)
		}
		if e != nil {
			return nil, true, wcDataError("invalid ML-KEM public key")
		}
	}
	if isHybridKEM(alg) {
		if _, _, e := hybridPublic(alg, pub); e != nil {
			return nil, true, e
		}
	}
	return map[string]any{"type": "public", "key": &webcryptoKey{modern: modernPublic{raw: append([]byte(nil), pub...)}}}, true, nil
}

func exportModern(typ string, k *webcryptoKey, format, alg, usages string) (any, bool, error) {
	if !isMLDSA(alg) && !isKEM(alg) {
		return nil, false, nil
	}
	switch x := k.modern.(type) {
	case modernPublic:
		if format == "raw-public" {
			return append([]byte(nil), x.raw...), true, nil
		}
		if format == "spki" && !isHybridKEM(alg) {
			out, e := modernSPKI(alg, x.raw)
			return out, true, e
		}
		if format == "jwk" {
			return map[string]any{"ext": true, "key_ops": jwkOps(usages), "kty": "AKP", "alg": alg, "pub": b64uEncode(x.raw)}, true, nil
		}
	case modernPrivate:
		if format == "raw-seed" {
			return append([]byte(nil), x.seed...), true, nil
		}
		if format == "pkcs8" && !isHybridKEM(alg) {
			out, e := modernPKCS8(alg, x.seed)
			return out, true, e
		}
		if format == "jwk" {
			pub, e := publicRawModern(alg, x.seed)
			if e != nil {
				return nil, true, e
			}
			return map[string]any{"ext": true, "key_ops": jwkOps(usages), "kty": "AKP", "alg": alg, "pub": b64uEncode(pub), "priv": b64uEncode(x.seed)}, true, nil
		}
	}
	return nil, true, fmt.Errorf("NotSupportedError: the key cannot be exported to %s", format)
}
func publicRawModern(alg string, seed []byte) ([]byte, error) {
	if isMLDSA(alg) {
		k, e := mldsa.NewPrivateKey(mldsaParameters(alg), seed)
		if e != nil {
			return nil, e
		}
		return k.PublicKey().Bytes(), nil
	}
	if alg == "ML-KEM-768" {
		k, e := mlkem.NewDecapsulationKey768(seed)
		if e != nil {
			return nil, e
		}
		return k.EncapsulationKey().Bytes(), nil
	}
	if alg == "ML-KEM-1024" {
		k, e := mlkem.NewDecapsulationKey1024(seed)
		if e != nil {
			return nil, e
		}
		return k.EncapsulationKey().Bytes(), nil
	}
	if isHybridKEM(alg) {
		pq, t, e := hybridKeysFromSeed(alg, seed)
		if e != nil {
			return nil, e
		}
		return append(pq.Encapsulator().Bytes(), t.PublicKey().Bytes()...), nil
	}
	return nil, wcOpError("not a modern private key")
}

// deriveArgon is the derive bits operation of Argon2d, Argon2i and Argon2id
// (the Modern Algorithms draft, over RFC 9106). version is -1 when the
// parameters have none.
func deriveArgon(alg string, password, nonce, secret, data []byte, bits, parallelism, memory, passes, version int) ([]byte, error) {
	if bits < 32 || bits%8 != 0 {
		return nil, wcOpError("the length must be a multiple of 8 of at least 32")
	}
	if version != -1 && version != 0x13 {
		return nil, wcOpError("the Argon2 version must be 19 (0x13)")
	}
	if parallelism == 0 || parallelism > 1<<24-1 {
		return nil, wcOpError("the parallelism must be from 1 to 16777215")
	}
	if memory < 8*parallelism {
		return nil, wcOpError("the memory must be at least 8 times the parallelism")
	}
	if passes == 0 {
		return nil, wcOpError("the passes must not be zero")
	}
	mode := argon2.ModeD
	if alg == "Argon2i" {
		mode = argon2.ModeI
	} else if alg == "Argon2id" {
		mode = argon2.ModeID
	}
	return argon2.Derive(mode, password, nonce, secret, data, uint32(passes), uint32(memory), uint32(parallelism), uint32(bits/8)), nil
}

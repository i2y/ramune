package ramune

import (
	gocrypto "crypto"
	"crypto/aes"
	gocipher "crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"fmt"
	"hash"
	"math/big"
	"strings"
)

func wcHashNew(name string) (func() hash.Hash, gocrypto.Hash, error) {
	switch strings.ToUpper(name) {
	case "SHA-1":
		return sha1.New, gocrypto.SHA1, nil
	case "SHA-256":
		return sha256.New, gocrypto.SHA256, nil
	case "SHA-384":
		return sha512.New384, gocrypto.SHA384, nil
	case "SHA-512":
		return sha512.New, gocrypto.SHA512, nil
	case "SHA3-256":
		return func() hash.Hash { return sha3.New256() }, gocrypto.SHA3_256, nil
	case "SHA3-384":
		return func() hash.Hash { return sha3.New384() }, gocrypto.SHA3_384, nil
	case "SHA3-512":
		return func() hash.Hash { return sha3.New512() }, gocrypto.SHA3_512, nil
	}
	return nil, 0, fmt.Errorf("NotSupportedError: unsupported hash algorithm")
}

func wcHashDigest(name string, data []byte) ([]byte, gocrypto.Hash, error) {
	nf, ch, err := wcHashNew(name)
	if err != nil {
		return nil, 0, err
	}
	h := nf()
	h.Write(data)
	return h.Sum(nil), ch, nil
}

func goWCDigest(args []any) (any, error) {
	data, err := wcBytes(args[1])
	if err != nil {
		return nil, err
	}
	if len(args) >= 6 {
		fn, _ := wcBytes(args[2])
		custom, _ := wcBytes(args[3])
		if out, modern, err := modernDigest(wcString(args[0]), data, fn, custom, int(wcNumber(args[4])), int(wcNumber(args[5]))); modern {
			return out, err
		}
	}
	out, _, err := wcHashDigest(wcString(args[0]), data)
	return out, err
}

// generateWebcryptoKey makes a key for alg: "key" (of type "type"), or
// "publicKey" and "privateKey", with the parameters of the algorithm the key
// determines.
func generateWebcryptoKey(alg string, length, bits int, expb []byte, hashName, curveName string) (map[string]any,
	error) {
	if res, modern, err := generateModernKey(alg, length); modern {
		return res, err
	}
	switch alg {
	case "AES-CTR", "AES-CBC", "AES-GCM", "AES-KW":
		if length != 128 && length != 192 && length != 256 {
			return nil, wcOpError("AES key length must be 128, 192 or 256")
		}
		b := make([]byte, length/8)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: b}, "length": float64(length)}, nil
	case "HMAC":
		// The script passes the length: the parameters', else the hash's
		// block size (hmacKeyGenParameters in webcrypto.go).
		if length <= 0 {
			return nil, wcOpError("the HMAC key length must be positive")
		}
		// A length that is not a whole number of bytes leaves the last
		// bits of the key zero, as importKey does.
		b := make([]byte, (length+7)/8)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		key := &webcryptoKey{secret: truncateHMACKey(b, length)}
		return map[string]any{"type": "secret", "key": key, "length": float64(length)}, nil
	case "RSASSA-PKCS1-v1_5", "RSA-PSS", "RSA-OAEP":
		exponent := new(big.Int).SetBytes(expb)
		if !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64()%2 == 0 || exponent.Int64() > 0x7fffffff {
			return nil, wcOpError("algorithm.publicExponent must be at least 3")
		}
		// Node accepts RSA keys of 512 bits or more; above 16384 bits the
		// prime search would hold the engine thread for minutes or hours.
		if bits < 512 {
			return nil, wcOpError("algorithm.modulusLength must be at least 512")
		}
		if bits > 16384 {
			return nil, wcOpError("modulusLength must be from 512 to 16384")
		}
		k, err := generateRSAKey(bits, int(exponent.Int64()))
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return map[string]any{
			"publicKey":  &webcryptoKey{rsaPub: &k.PublicKey},
			"privateKey": &webcryptoKey{rsaPriv: k},
		}, nil
	case "ECDSA":
		c := curveByName(curveName)
		if c == nil {
			return nil, fmt.Errorf("NotSupportedError: unsupported named curve")
		}
		k, err := ecdsa.GenerateKey(c, rand.Reader)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return map[string]any{
			"publicKey":  &webcryptoKey{ecdsaPub: &k.PublicKey},
			"privateKey": &webcryptoKey{ecdsaPriv: k},
		}, nil
	case "ECDH":
		c := ecdhCurveByName(curveName)
		if c == nil || curveName == "X25519" {
			return nil, fmt.Errorf("NotSupportedError: unsupported named curve")
		}
		k, err := c.GenerateKey(rand.Reader)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return map[string]any{
			"publicKey":  &webcryptoKey{ecdhPub: k.PublicKey()},
			"privateKey": &webcryptoKey{ecdhPriv: k},
		}, nil
	case "Ed25519":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return map[string]any{
			"publicKey":  newEd25519PublicKey(pub),
			"privateKey": &webcryptoKey{edPriv: priv},
		}, nil
	case "X25519":
		k, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return map[string]any{
			"publicKey":  &webcryptoKey{ecdhPub: k.PublicKey()},
			"privateKey": &webcryptoKey{ecdhPriv: k},
		}, nil
	}
	return nil, fmt.Errorf("NotSupportedError: unsupported algorithm")
}

// rsaSignPSSWebcrypto signs with RSASSA-PSS (RFC 8017 section 8.1) and a
// salt of exactly saltLen bytes.
func rsaSignPSSWebcrypto(priv *rsa.PrivateKey, hashName string, digest []byte, saltLen int) ([]byte, error) {
	_, ch, err := wcHashNew(hashName)
	if err != nil {
		return nil, err
	}
	sig, err := rsaSignPSS(rand.Reader, priv, ch, digest, saltLen)
	if err != nil {
		return nil, wcOpError("The operation failed for an operation-specific reason")
	}
	return sig, nil
}

// rsaVerifyPSSWebcrypto verifies an RSASSA-PSS signature with exactly
// saltLen bytes of salt (RFC 8017 sections 8.1.2 and 9.1.2). It reports
// false, never an error, for any signature.
func rsaVerifyPSSWebcrypto(pub *rsa.PublicKey, hashName string, digest, sig []byte, saltLen int) bool {
	_, ch, err := wcHashNew(hashName)
	if err != nil || saltLen < 0 {
		return false
	}
	return rsaVerifyPSS(pub, ch, digest, sig, saltLen) == nil
}

// generateRSAKey makes an RSA key of exactly bits bits with public exponent
// e: crypto/rsa for 65537, which is the only exponent it makes, and the same
// construction with the given exponent otherwise.
func generateRSAKey(bits, e int) (*rsa.PrivateKey, error) {
	if e < 3 || e%2 == 0 {
		return nil, rsaOpenSSLError("020000B2", "ERR_OSSL_RSA_PUB_EXPONENT_OUT_OF_RANGE", "pub exponent out of range")
	}
	if e == 65537 {
		return rsaGenerateKey(rand.Reader, bits)
	}
	one := big.NewInt(1)
	exponent := big.NewInt(int64(e))
	// prime returns a prime of size bits for which e is invertible modulo
	// prime-1. rand.Prime sets the top two bits, so the product of two
	// such primes has exactly the sum of their sizes.
	prime := func(size int) (*big.Int, error) {
		for {
			p, err := rand.Prime(rand.Reader, size)
			if err != nil {
				return nil, err
			}
			if new(big.Int).GCD(nil, nil, exponent, new(big.Int).Sub(p, one)).Cmp(one) == 0 {
				return p, nil
			}
		}
	}
	for {
		p, err := prime(bits / 2)
		if err != nil {
			return nil, err
		}
		q, err := prime(bits - bits/2)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).Mul(p, q)
		if p.Cmp(q) == 0 || n.BitLen() != bits {
			continue
		}
		phi := new(big.Int).Mul(new(big.Int).Sub(p, one), new(big.Int).Sub(q, one))
		d := new(big.Int).ModInverse(exponent, phi)
		if d == nil {
			continue
		}
		k := &rsa.PrivateKey{PublicKey: rsa.PublicKey{N: n, E: e}, D: d, Primes: []*big.Int{p, q}}
		k.Precompute()
		if err := k.Validate(); err != nil {
			return nil, err
		}
		return k, nil
	}
}

// validateRSAPublic checks an imported RSA public key as crypto/rsa uses it:
// a positive odd modulus, and an odd exponent from 3 to 2^31-1 below it.
func validateRSAPublic(n, e *big.Int) (int, error) {
	if n.Sign() <= 0 || n.Bit(0) == 0 {
		return 0, wcDataError("the RSA modulus is not valid")
	}
	if e.BitLen() > 31 || e.Int64() < 3 || e.Bit(0) == 0 || e.Cmp(n) >= 0 {
		return 0, wcDataError("the RSA public exponent is not valid")
	}
	return int(e.Int64()), nil
}

func signWebcrypto(k *webcryptoKey, alg string, data []byte, hashName string, saltLen int) ([]byte, error) {
	return signWebcryptoModern(k, alg, data, hashName, saltLen, 0, nil, nil)
}

func signWebcryptoModern(k *webcryptoKey, alg string, data []byte, hashName string, saltLen, outputLength int, customization, context []byte) ([]byte, error) {
	if out, modern, err := signModern(k, alg, data, customization, context, outputLength); modern {
		return out, err
	}
	switch alg {
	case "HMAC":
		nf, _, err := wcHashNew(hashName)
		if err != nil {
			return nil, err
		}
		m := hmac.New(nf, k.secret)
		m.Write(data)
		return m.Sum(nil), nil
	case "RSASSA-PKCS1-v1_5":
		if k.rsaPriv == nil {
			return nil, wcOpError("not an RSA private key")
		}
		d, ch, err := wcHashDigest(hashName, data)
		if err != nil {
			return nil, err
		}
		return rsaSignPKCS1v15(rand.Reader, k.rsaPriv, ch, d)
	case "RSA-PSS":
		if k.rsaPriv == nil {
			return nil, wcOpError("not an RSA private key")
		}
		d, _, err := wcHashDigest(hashName, data)
		if err != nil {
			return nil, err
		}
		return rsaSignPSSWebcrypto(k.rsaPriv, hashName, d, saltLen)
	case "ECDSA":
		if k.ecdsaPriv == nil {
			return nil, wcOpError("not an ECDSA private key")
		}
		d, _, err := wcHashDigest(hashName, data)
		if err != nil {
			return nil, err
		}
		r, s, err := ecdsa.Sign(rand.Reader, k.ecdsaPriv, d)
		if err != nil {
			return nil, err
		}
		n := (k.ecdsaPriv.Curve.Params().BitSize + 7) / 8
		out := make([]byte, 2*n)
		copy(out[n-len(r.Bytes()):n], r.Bytes())
		copy(out[2*n-len(s.Bytes()):], s.Bytes())
		return out, nil
	case "Ed25519":
		if len(k.edPriv) == 0 {
			return nil, wcOpError("not an Ed25519 private key")
		}
		return ed25519.Sign(k.edPriv, data), nil
	}
	return nil, fmt.Errorf("NotSupportedError: unsupported sign algorithm")
}

func verifyWebcrypto(k *webcryptoKey, alg string, sig, data []byte, hashName string, saltLen int) (bool, error) {
	return verifyWebcryptoModern(k, alg, sig, data, hashName, saltLen, 0, nil, nil)
}

func verifyWebcryptoModern(k *webcryptoKey, alg string, sig, data []byte, hashName string, saltLen, outputLength int, customization, context []byte) (bool, error) {
	if ok, modern, err := verifyModern(k, alg, sig, data, customization, context, outputLength); modern {
		return ok, err
	}
	switch alg {
	case "HMAC":
		want, err := signWebcrypto(k, alg, data, hashName, saltLen)
		return err == nil && hmac.Equal(sig, want), err
	case "RSASSA-PKCS1-v1_5":
		d, ch, err := wcHashDigest(hashName, data)
		if err != nil {
			return false, err
		}
		return rsaVerifyPKCS1v15(k.rsaPub, ch, d, sig) == nil, nil
	case "RSA-PSS":
		d, _, err := wcHashDigest(hashName, data)
		if err != nil {
			return false, err
		}
		return rsaVerifyPSSWebcrypto(k.rsaPub, hashName, d, sig, saltLen), nil
	case "ECDSA":
		d, _, err := wcHashDigest(hashName, data)
		if err != nil {
			return false, err
		}
		n := (k.ecdsaPub.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*n {
			return false, nil
		}
		return ecdsa.Verify(k.ecdsaPub, d, new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:])), nil
	case "Ed25519":
		if len(sig) != ed25519.SignatureSize || !k.edPubValid || !validEd25519PublicPoint(sig[:32]) {
			return false, nil
		}
		return ed25519.Verify(k.edPub, data, sig), nil
	}
	return false, fmt.Errorf("NotSupportedError: unsupported verify algorithm")
}

func aesCipher(secret []byte) (gocipher.Block, error) {
	b, e := aes.NewCipher(secret)
	if e != nil {
		return nil, wcOpError(e.Error())
	}
	return b, nil
}

func aesGCM(block gocipher.Block, iv, aad, data []byte, tagBits int, enc bool) ([]byte, error) {
	if len(iv) == 0 {
		return nil, wcOpError("iv must not be empty")
	}
	switch tagBits {
	case 32, 64, 96, 104, 112, 120, 128:
	default:
		return nil, wcOpError("invalid tagLength")
	}
	tagLen := tagBits / 8
	aead, err := gocipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, wcOpError(err.Error())
	}
	if enc {
		return aead.Seal(nil, iv, data, aad)[:len(data)+tagLen], nil
	}
	if len(data) < tagLen {
		return nil, wcOpError("data shorter than tag")
	}
	if tagLen == 16 {
		x, e := aead.Open(nil, iv, data, aad)
		if e != nil {
			return nil, wcOpError("authentication failed")
		}
		return x, nil
	}
	ct, tag := data[:len(data)-tagLen], data[len(data)-tagLen:]
	plain := aead.Seal(nil, iv, ct, nil)[:len(ct)]
	full := aead.Seal(nil, iv, plain, aad)
	if subtle.ConstantTimeCompare(full[len(plain):len(plain)+tagLen], tag) != 1 {
		return nil, wcOpError("authentication failed")
	}
	return plain, nil
}

func aesCBC(block gocipher.Block, iv, data []byte, enc bool) ([]byte, error) {
	if len(iv) != 16 {
		return nil, wcOpError("iv must be 16 bytes")
	}
	if enc {
		p := 16 - len(data)%16
		in := make([]byte, len(data)+p)
		copy(in, data)
		for i := len(data); i < len(in); i++ {
			in[i] = byte(p)
		}
		out := make([]byte, len(in))
		gocipher.NewCBCEncrypter(block, iv).CryptBlocks(out, in)
		return out, nil
	}
	if len(data) == 0 || len(data)%16 != 0 {
		return nil, wcOpError("data is not a whole number of blocks")
	}
	out := make([]byte, len(data))
	gocipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	p := int(out[len(out)-1])
	if p == 0 || p > 16 {
		return nil, wcOpError("invalid padding")
	}
	for _, b := range out[len(out)-p:] {
		if int(b) != p {
			return nil, wcOpError("invalid padding")
		}
	}
	return out[:len(out)-p], nil
}

func incCTR(counter []byte, bits int) {
	for i := len(counter) - 1; i >= 0 && bits > 0; i-- {
		mask := byte(0xff)
		if bits < 8 {
			mask = byte(1)<<bits - 1
		}
		v := (counter[i]&mask + 1) & mask
		counter[i] = counter[i]&^mask | v
		if v != 0 {
			return
		}
		bits -= 8
	}
}

func aesCTR(block gocipher.Block, counter, data []byte, bits int) ([]byte, error) {
	if len(counter) != 16 {
		return nil, wcOpError("counter must be 16 bytes")
	}
	if bits < 1 || bits > 128 {
		return nil, wcOpError("length must be between 1 and 128")
	}
	out := make([]byte, len(data))
	c := append([]byte(nil), counter...)
	ks := make([]byte, 16)
	for off := 0; off < len(data); off += 16 {
		block.Encrypt(ks, c)
		for i := 0; i < 16 && off+i < len(data); i++ {
			out[off+i] = data[off+i] ^ ks[i]
		}
		incCTR(c, bits)
	}
	return out, nil
}

func aesKeyWrap(kek, plain []byte) ([]byte, error) {
	if len(plain) < 16 || len(plain)%8 != 0 {
		return nil, wcOpError("plaintext length is invalid for AES-KW")
	}
	block, e := aesCipher(kek)
	if e != nil {
		return nil, e
	}
	n := len(plain) / 8
	a := []byte{0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6}
	r := make([][]byte, n)
	for i := 0; i < n; i++ {
		r[i] = append([]byte(nil), plain[i*8:(i+1)*8]...)
	}
	buf := make([]byte, 16)
	for j := 0; j < 6; j++ {
		for i := 0; i < n; i++ {
			copy(buf[:8], a)
			copy(buf[8:], r[i])
			block.Encrypt(buf, buf)
			t := uint64(n*j + i + 1)
			copy(a, buf[:8])
			for x := 0; x < 8; x++ {
				a[7-x] ^= byte(t >> (8 * x))
			}
			copy(r[i], buf[8:])
		}
	}
	out := append([]byte(nil), a...)
	for i := 0; i < n; i++ {
		out = append(out, r[i]...)
	}
	return out, nil
}

func aesKeyUnwrap(kek, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < 24 || len(ciphertext)%8 != 0 {
		return nil, wcOpError("ciphertext length is invalid for AES-KW")
	}
	block, e := aesCipher(kek)
	if e != nil {
		return nil, e
	}
	n := len(ciphertext)/8 - 1
	a := append([]byte(nil), ciphertext[:8]...)
	r := make([][]byte, n)
	for i := 0; i < n; i++ {
		r[i] = append([]byte(nil), ciphertext[(i+1)*8:(i+2)*8]...)
	}
	buf := make([]byte, 16)
	for j := 5; j >= 0; j-- {
		for i := n - 1; i >= 0; i-- {
			t := uint64(n*j + i + 1)
			copy(buf[:8], a)
			for x := 0; x < 8; x++ {
				buf[7-x] ^= byte(t >> (8 * x))
			}
			copy(buf[8:], r[i])
			block.Decrypt(buf, buf)
			copy(a, buf[:8])
			copy(r[i], buf[8:])
		}
	}
	if subtle.ConstantTimeCompare(a, []byte{0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6, 0xa6}) != 1 {
		return nil, wcOpError("integrity check failed")
	}
	out := make([]byte, 0, n*8)
	for i := 0; i < n; i++ {
		out = append(out, r[i]...)
	}
	return out, nil
}

func cryptWebcrypto(k *webcryptoKey, alg string, data, p1, p2 []byte, length, tagLen int, enc bool) ([]byte, error) {
	block, e := aesCipher(k.secret)
	if e != nil {
		return nil, e
	}
	if out, modern, err := cryptModern(k, alg, data, p1, p2, tagLen, enc); modern {
		return out, err
	}
	switch alg {
	case "AES-GCM":
		return aesGCM(block, p1, p2, data, tagLen, enc)
	case "AES-CBC":
		return aesCBC(block, p1, data, enc)
	case "AES-CTR":
		return aesCTR(block, p1, data, length)
	case "AES-KW":
		if enc {
			return aesKeyWrap(k.secret, data)
		}
		return aesKeyUnwrap(k.secret, data)
	}
	return nil, fmt.Errorf("NotSupportedError: unsupported encryption algorithm")
}

func rsaOAEPWebcrypto(k *webcryptoKey, data, label []byte, hashName string, enc bool) ([]byte, error) {
	_, ch, err := wcHashNew(hashName)
	if err != nil {
		return nil, err
	}
	if enc {
		if k.rsaPub == nil {
			return nil, wcOpError("not an RSA public key")
		}
		out, e := rsaEncryptOAEP(rand.Reader, k.rsaPub, data, &rsa.OAEPOptions{Hash: ch, Label: label})
		if e != nil {
			return nil, wcOpError("The operation failed for an operation-specific reason")
		}
		return out, nil
	}
	if k.rsaPriv == nil {
		return nil, wcOpError("not an RSA private key")
	}
	out, e := rsaDecryptOAEP(k.rsaPriv, data, &rsa.OAEPOptions{Hash: ch, Label: label})
	if e != nil {
		return nil, wcOpError("The operation failed for an operation-specific reason")
	}
	return out, nil
}

func truncateBits(b []byte, bits int) []byte {
	n := (bits + 7) / 8
	out := append([]byte(nil), b[:n]...)
	if rem := bits % 8; rem != 0 && n > 0 {
		out[n-1] &= byte(0xff << (8 - rem))
	}
	return out
}

// webcryptoMaxPBKDF2Bytes is the most PBKDF2 derives. The algorithm has no
// practical bound, and WebIDL turns a negative deriveBits length into one of
// almost 2^32 bits, which would hold the thread for many minutes. The
// bound is that of getRandomValues, four times what HKDF can derive.
const webcryptoMaxPBKDF2Bytes = 65536

// deriveWebcrypto derives length bits (-1: all) from k; pub is the peer's
// public key for ECDH and X25519.
func deriveWebcrypto(k *webcryptoKey, alg string, length int, hashName string, salt, info []byte, iterations int,
	pub *webcryptoKey) ([]byte, error) {
	return deriveWebcryptoParams(k, alg, length, hashName, salt, info, iterations, pub, nil, nil, 0, 0, 0, 0)
}

func deriveWebcryptoParams(k *webcryptoKey, alg string, length int, hashName string, salt, info []byte, iterations int,
	pub *webcryptoKey, secretValue, associatedData []byte, parallelism, memory, passes, version int) ([]byte, error) {
	if alg == "Argon2d" || alg == "Argon2i" || alg == "Argon2id" {
		return deriveArgon(alg, k.secret, salt, secretValue, associatedData, length, parallelism, memory, passes, version)
	}
	switch alg {
	case "HKDF", "PBKDF2":
		if length < 0 || length%8 != 0 {
			return nil, wcOpError("invalid length")
		}
		if alg == "PBKDF2" && iterations <= 0 {
			return nil, wcOpError("iterations must be positive")
		}
		if length == 0 {
			return []byte{}, nil
		}
		nf, _, err := wcHashNew(hashName)
		if err != nil {
			return nil, err
		}
		var out []byte
		if alg == "HKDF" {
			out, err = hkdf.Key[hash.Hash](nf, k.secret, salt, string(info), length/8)
		} else {
			if length/8 > webcryptoMaxPBKDF2Bytes {
				return nil, wcOpError(fmt.Sprintf("PBKDF2 derives at most %d bytes", webcryptoMaxPBKDF2Bytes))
			}
			out, err = pbkdf2.Key[hash.Hash](nf, string(k.secret), salt, iterations, length/8)
		}
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		return out, nil
	case "ECDH", "X25519":
		if pub == nil || k.ecdhPriv == nil || pub.ecdhPub == nil {
			return nil, wcOpError("invalid ECDH keys")
		}
		secret, err := k.ecdhPriv.ECDH(pub.ecdhPub)
		if err != nil {
			return nil, wcOpError(err.Error())
		}
		maxbits := len(secret) * 8
		if length < 0 {
			length = maxbits
		}
		if length > maxbits {
			return nil, wcOpError("length is too large")
		}
		return truncateBits(secret, length), nil
	}
	return nil, fmt.Errorf("NotSupportedError: unsupported derivation algorithm")
}

func truncateHMACKey(key []byte, bits int) []byte {
	n := (bits + 7) / 8
	if n > len(key) {
		return nil
	}
	out := append([]byte(nil), key[:n]...)
	if rem := bits % 8; rem != 0 && n > 0 {
		out[n-1] &= byte(0xff << (8 - rem))
	}
	return out
}

func ecdhToECDSAPublic(k *ecdh.PublicKey) (*ecdsa.PublicKey, error) {
	name := ecCurveNameFromECDH(k.Curve())
	curve := curveByName(name)
	if curve == nil {
		return nil, wcDataError("unsupported ECDH curve")
	}
	return ecParsePublic(curve, k.Bytes())
}

// secretKeyResult is an imported secret key of length bits.
func secretKeyResult(raw []byte, length int) map[string]any {
	k := &webcryptoKey{secret: append([]byte(nil), raw...)}
	return map[string]any{"type": "secret", "key": k, "length": float64(length)}
}

func importSecretKey(alg string, raw []byte, hmacLen int) (map[string]any, error) {
	if alg == "KMAC128" || alg == "KMAC256" {
		l := len(raw) * 8
		if hmacLen >= 0 {
			if hmacLen > l || hmacLen <= l-8 {
				return nil, wcDataError("the KMAC length does not match the key data")
			}
			// This byte-oriented KMAC rejects a partial byte with a
			// NotSupportedError, as the draft has it.
			if hmacLen%8 != 0 {
				return nil, fmt.Errorf("NotSupportedError: the KMAC key length must be a multiple of 8")
			}
		}
		return secretKeyResult(raw, l), nil
	}
	if alg == "AES-OCB" {
		l := len(raw) * 8
		if l != 128 && l != 192 && l != 256 {
			return nil, wcDataError("invalid AES key length")
		}
		return secretKeyResult(raw, l), nil
	}
	if alg == "ChaCha20-Poly1305" {
		if len(raw) != 32 {
			return nil, wcDataError("invalid ChaCha20-Poly1305 key length")
		}
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: append([]byte(nil), raw...)}}, nil
	}
	if alg == "Argon2d" || alg == "Argon2i" || alg == "Argon2id" {
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: append([]byte(nil), raw...)}}, nil
	}
	switch alg {
	case "AES-CTR", "AES-CBC", "AES-GCM", "AES-KW":
		l := len(raw) * 8
		if l != 128 && l != 192 && l != 256 {
			return nil, wcDataError("invalid AES key length")
		}
		return secretKeyResult(raw, l), nil
	case "HMAC":
		// hmacLen is -1 when the algorithm has no length.
		l := len(raw) * 8
		if l == 0 {
			return nil, wcDataError("the HMAC key data is empty")
		}
		if hmacLen >= 0 {
			if hmacLen > l || hmacLen <= l-8 {
				return nil, wcDataError("the HMAC length does not match the key data")
			}
			l = hmacLen
			raw = truncateHMACKey(raw, l)
		}
		return secretKeyResult(raw, l), nil
	case "HKDF", "PBKDF2":
		return map[string]any{"type": "secret", "key": &webcryptoKey{secret: append([]byte(nil), raw...)}}, nil
	}
	return nil, fmt.Errorf("NotSupportedError: algorithm does not support raw secret import")
}

func importECPublic(alg, curveName string, pub *ecdsa.PublicKey) (map[string]any, error) {
	if ecCurveName(pub.Curve) != curveName {
		return nil, wcDataError("key curve does not match namedCurve")
	}
	if alg == "ECDH" {
		dh, e := ecdsaToECDHPublic(pub)
		if e != nil {
			return nil, wcDataError(e.Error())
		}
		return map[string]any{"type": "public", "key": &webcryptoKey{ecdhPub: dh}}, nil
	}
	return map[string]any{"type": "public", "key": &webcryptoKey{ecdsaPub: pub}}, nil
}

func importECPrivate(alg, curveName string, priv *ecdsa.PrivateKey) (map[string]any, error) {
	if ecCurveName(priv.Curve) != curveName {
		return nil, wcDataError("key curve does not match namedCurve")
	}
	if !priv.Curve.IsOnCurve(priv.X, priv.Y) {
		return nil, wcDataError("private key public point is invalid")
	}
	if alg == "ECDH" {
		dh, e := ecdsaToECDHPrivate(priv)
		if e != nil {
			return nil, wcDataError(e.Error())
		}
		return map[string]any{"type": "private", "key": &webcryptoKey{ecdhPriv: dh}}, nil
	}
	return map[string]any{"type": "private", "key": &webcryptoKey{ecdsaPriv: priv}}, nil
}

// rsaKeyResult is an imported RSA key with the parameters of its algorithm.
func rsaKeyResult(typ string, k *webcryptoKey, pub *rsa.PublicKey) map[string]any {
	return map[string]any{
		"type":           typ,
		"key":            k,
		"modulusLength":  float64(pub.N.BitLen()),
		"publicExponent": rsaPublicExponentArray(pub.E),
	}
}

func importRSAJWK(j map[string]any) (map[string]any, error) {
	nb, e1 := jwkRequiredBytes(j, "n")
	if e1 != nil {
		return nil, e1
	}
	eb, e1 := jwkRequiredBytes(j, "e")
	if e1 != nil {
		return nil, e1
	}
	n := new(big.Int).SetBytes(nb)
	e, err := validateRSAPublic(n, new(big.Int).SetBytes(eb))
	if err != nil {
		return nil, err
	}
	pub := &rsa.PublicKey{N: n, E: e}
	var priv *rsa.PrivateKey
	if _, hasd := j["d"]; hasd {
		vals := []*big.Int{}
		for _, name := range []string{"d", "p", "q", "dp", "dq", "qi"} {
			b, e := jwkRequiredBytes(j, name)
			if e != nil {
				return nil, e
			}
			vals = append(vals, new(big.Int).SetBytes(b))
		}
		p, q := vals[1], vals[2]
		priv = &rsa.PrivateKey{PublicKey: *pub, D: vals[0], Primes: []*big.Int{p, q}}
		priv.Precompute()
		if priv.Validate() != nil || priv.Precomputed.Dp.Cmp(vals[3]) != 0 || priv.Precomputed.Dq.Cmp(vals[4]) != 0 ||
			priv.Precomputed.Qinv.Cmp(vals[5]) != 0 {
			return nil, wcDataError("inconsistent RSA private key")
		}
	}
	if priv != nil {
		return rsaKeyResult("private", &webcryptoKey{rsaPriv: priv}, &priv.PublicKey), nil
	}
	return rsaKeyResult("public", &webcryptoKey{rsaPub: pub}, pub), nil
}

func importECJWK(alg, curveName string, j map[string]any) (map[string]any, error) {
	crv, ok := jwkString(j, "crv")
	if !ok || crv == "" {
		return nil, wcDataError("missing required JWK member crv")
	}
	if crv != curveName {
		return nil, wcDataError("JWK crv does not match namedCurve")
	}
	c := curveByName(curveName)
	size := curveSize(curveName)
	xb, e := jwkRequiredBytes(j, "x")
	if e != nil {
		return nil, e
	}
	yb, e := jwkRequiredBytes(j, "y")
	if e != nil {
		return nil, e
	}
	if len(xb) != size || len(yb) != size {
		return nil, wcDataError("invalid EC coordinate length")
	}
	x, y := new(big.Int).SetBytes(xb), new(big.Int).SetBytes(yb)
	if !c.IsOnCurve(x, y) {
		return nil, wcDataError("point is not on the curve")
	}
	pub := &ecdsa.PublicKey{Curve: c, X: x, Y: y}
	if _, hasd := j["d"]; hasd {
		db, e := jwkRequiredBytes(j, "d")
		if e != nil {
			return nil, e
		}
		if len(db) != size {
			return nil, wcDataError("invalid EC private key length")
		}
		d := new(big.Int).SetBytes(db)
		if d.Sign() == 0 || d.Cmp(c.Params().N) >= 0 {
			return nil, wcDataError("the EC private key is out of range")
		}
		px, py := c.ScalarBaseMult(db)
		if px.Cmp(x) != 0 || py.Cmp(y) != 0 {
			return nil, wcDataError("EC private key does not match public key")
		}
		return importECPrivate(alg, curveName, &ecdsa.PrivateKey{PublicKey: *pub, D: d})
	}
	return importECPublic(alg, curveName, pub)
}

func importOKP(alg string, publicRaw, privateRaw []byte, private bool) (map[string]any, error) {
	if alg == "Ed25519" {
		if private {
			if len(privateRaw) != 32 {
				return nil, wcDataError("invalid Ed25519 private key length")
			}
			p := ed25519.NewKeyFromSeed(privateRaw)
			if len(publicRaw) > 0 && !equalBytes(p.Public().(ed25519.PublicKey), publicRaw) {
				return nil, wcDataError("Ed25519 private key does not match public key")
			}
			return map[string]any{"type": "private", "key": &webcryptoKey{edPriv: p}}, nil
		}
		if len(publicRaw) != 32 {
			return nil, wcDataError("invalid Ed25519 public key length")
		}
		pub := newEd25519PublicKey(ed25519.PublicKey(append([]byte(nil), publicRaw...)))
		return map[string]any{"type": "public", "key": pub}, nil
	}
	c := ecdh.X25519()
	if private {
		if len(privateRaw) != 32 {
			return nil, wcDataError("invalid X25519 private key length")
		}
		k, e := c.NewPrivateKey(privateRaw)
		if e != nil {
			return nil, wcDataError(e.Error())
		}
		if len(publicRaw) > 0 && !equalBytes(k.PublicKey().Bytes(), publicRaw) {
			return nil, wcDataError("X25519 private key does not match public key")
		}
		return map[string]any{"type": "private", "key": &webcryptoKey{ecdhPriv: k}}, nil
	}
	if len(publicRaw) != 32 {
		return nil, wcDataError("invalid X25519 public key length")
	}
	k, e := c.NewPublicKey(publicRaw)
	if e != nil {
		return nil, wcDataError(e.Error())
	}
	return map[string]any{"type": "public", "key": &webcryptoKey{ecdhPub: k}}, nil
}

func equalBytes(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

func importOKPJWK(alg string, j map[string]any) (map[string]any, error) {
	crv, ok := jwkString(j, "crv")
	if !ok || crv != alg {
		return nil, wcDataError("JWK crv does not match the algorithm")
	}
	x, e := jwkRequiredBytes(j, "x")
	if e != nil {
		return nil, e
	}
	if _, has := j["d"]; has {
		d, e := jwkRequiredBytes(j, "d")
		if e != nil {
			return nil, e
		}
		return importOKP(alg, x, d, true)
	}
	return importOKP(alg, x, nil, false)
}

func importWebcrypto(format string, keyData any, alg, hashName, curveName string, hmacLen int, extractable bool,
	usagesCSV string) (map[string]any, error) {
	if res, modern, err := importModern(format, keyData, alg); modern {
		if err != nil {
			return nil, err
		}
		return res, nil
	}
	if (alg == "ECDSA" || alg == "ECDH") && curveByName(curveName) == nil {
		return nil, wcDataError("the namedCurve is not a supported named curve")
	}
	if format == "jwk" {
		j, ok := keyData.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("TypeError: keyData is not a JsonWebKey")
		}
		var res map[string]any
		var err error
		kty, _ := jwkString(j, "kty")
		switch kty {
		case "oct":
			if err = checkJWKCommon(j, "oct", extractable, usagesCSV); err != nil {
				return nil, err
			}
			raw, e := jwkRequiredBytes(j, "k")
			if e != nil {
				return nil, e
			}
			bits := len(raw) * 8
			if alg == "HMAC" {
				// The standard checks alg for SHA-1 and SHA-2 only: no
				// specification gives HMAC with another hash an alg.
				want := hmacAlgExpected(hashName)
				if av, _ := jwkString(j, "alg"); want != "" && av != "" && av != want {
					return nil, wcDataError("JWK alg does not match the algorithm")
				}
			} else if strings.HasPrefix(alg, "AES") || alg == "ChaCha20-Poly1305" || alg == "KMAC128" || alg == "KMAC256" {
				if av, _ := jwkString(j, "alg"); av != "" && av != symmetricJWKAlgExpected(alg, bits) {
					return nil, wcDataError("JWK alg does not match the algorithm")
				}
			}
			res, err = importSecretKey(alg, raw, hmacLen)
		case "RSA":
			if alg != "RSASSA-PKCS1-v1_5" && alg != "RSA-PSS" && alg != "RSA-OAEP" {
				return nil, wcDataError("RSA JWK does not match the algorithm")
			}
			if err = checkJWKCommon(j, "RSA", extractable, usagesCSV); err != nil {
				return nil, err
			}
			if av, _ := jwkString(j, "alg"); av != "" && av != rsaAlgExpected(alg, hashName) {
				return nil, wcDataError("JWK alg does not match the algorithm")
			}
			res, err = importRSAJWK(j)
			if err == nil {
				if av := rsaAlgExpected(alg, hashName); av != "" {
					res["hash"] = hashName
				}
			}
		case "EC":
			if alg != "ECDSA" && alg != "ECDH" {
				return nil, wcDataError("EC JWK does not match the algorithm")
			}
			if err = checkJWKCommon(j, "EC", extractable, usagesCSV); err != nil {
				return nil, err
			}
			res, err = importECJWK(alg, curveName, j)
		case "OKP":
			if alg != "Ed25519" && alg != "X25519" {
				return nil, wcDataError("OKP JWK does not match the algorithm")
			}
			if err = checkJWKCommon(j, "OKP", extractable, usagesCSV); err != nil {
				return nil, err
			}
			if alg == "Ed25519" {
				if av, _ := jwkString(j, "alg"); av != "" && av != "Ed25519" && av != "EdDSA" {
					return nil, wcDataError("JWK alg does not match the algorithm")
				}
			}
			res, err = importOKPJWK(alg, j)
		default:
			return nil, wcDataError("missing or unsupported JWK kty")
		}
		return res, err
	}
	raw, err := wcBytes(keyData)
	if err != nil {
		return nil, err
	}
	switch format {
	case "raw", "raw-secret", "raw-public", "raw-seed", "raw-private":
		if alg == "ECDSA" || alg == "ECDH" {
			pub, e := ecParsePublic(curveByName(curveName), raw)
			if e != nil {
				return nil, e
			}
			return importECPublic(alg, curveName, pub)
		}
		if alg == "Ed25519" || alg == "X25519" {
			return importOKP(alg, raw, nil, false)
		}
		return importSecretKey(alg, raw, hmacLen)
	case "spki":
		pub, err := x509.ParsePKIXPublicKey(raw)
		if err != nil {
			return nil, wcDataError("invalid SubjectPublicKeyInfo")
		}
		switch p := pub.(type) {
		case *rsa.PublicKey:
			if alg != "RSASSA-PKCS1-v1_5" && alg != "RSA-PSS" && alg != "RSA-OAEP" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			if _, err := validateRSAPublic(p.N, big.NewInt(int64(p.E))); err != nil {
				return nil, err
			}
			return rsaKeyResult("public", &webcryptoKey{rsaPub: p}, p), nil
		case *ecdsa.PublicKey:
			if alg != "ECDSA" && alg != "ECDH" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return importECPublic(alg, curveName, p)
		case ed25519.PublicKey:
			if alg != "Ed25519" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return importOKP(alg, p, nil, false)
		case *ecdh.PublicKey:
			if alg != "X25519" || ecCurveNameFromECDH(p.Curve()) != "X25519" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return map[string]any{"type": "public", "key": &webcryptoKey{ecdhPub: p}}, nil
		}
		return nil, wcDataError("unsupported public key type")
	case "pkcs8":
		key, err := x509.ParsePKCS8PrivateKey(raw)
		if err != nil {
			return nil, wcDataError("invalid PKCS8 private key")
		}
		switch k := key.(type) {
		case *rsa.PrivateKey:
			if alg != "RSASSA-PKCS1-v1_5" && alg != "RSA-PSS" && alg != "RSA-OAEP" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			if _, err := validateRSAPublic(k.N, big.NewInt(int64(k.E))); err != nil {
				return nil, err
			}
			return rsaKeyResult("private", &webcryptoKey{rsaPriv: k}, &k.PublicKey), nil
		case *ecdsa.PrivateKey:
			if alg != "ECDSA" && alg != "ECDH" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return importECPrivate(alg, curveName, k)
		case ed25519.PrivateKey:
			if alg != "Ed25519" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return map[string]any{"type": "private", "key": &webcryptoKey{edPriv: k}}, nil
		case *ecdh.PrivateKey:
			if alg != "X25519" || ecCurveNameFromECDH(k.Curve()) != "X25519" {
				return nil, wcDataError("key type does not match the algorithm")
			}
			return map[string]any{"type": "private", "key": &webcryptoKey{ecdhPriv: k}}, nil
		}
		return nil, wcDataError("unsupported private key type")
	}
	return nil, fmt.Errorf("TypeError: unsupported key format")
}

func jwkOps(usagesCSV string) []any {
	if usagesCSV == "" {
		return []any{}
	}
	parts := strings.Split(usagesCSV, ",")
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out
}

// exportWebcrypto exports k, a key of type typ, as raw bytes (secret keys and
// the public keys of curves) or as a JWK. The spki and pkcs8 exports are the
// material of a public and a private key (see webcryptoGoCallbacks).
func exportWebcrypto(typ string, k *webcryptoKey, format, alg, hashName, curveName, usagesCSV string) (any, error) {
	if out, modern, err := exportModern(typ, k, format, alg, usagesCSV); modern {
		return out, err
	}
	switch format {
	case "raw", "raw-secret", "raw-public":
		return exportRawKey(typ, k)
	case "jwk":
		return exportJWK(typ, k, alg, hashName, curveName, usagesCSV)
	}
	return nil, fmt.Errorf("NotSupportedError: the key cannot be exported to %s", format)
}

func exportRawKey(typ string, k *webcryptoKey) ([]byte, error) {
	switch {
	case typ == "secret":
		return append([]byte(nil), k.secret...), nil
	case k.ecdsaPub != nil:
		return ecPointUncompressed(k.ecdsaPub.Curve, k.ecdsaPub.X, k.ecdsaPub.Y), nil
	case k.ecdhPub != nil:
		// The uncompressed point of a NIST curve, or the X25519 u-coordinate.
		return append([]byte(nil), k.ecdhPub.Bytes()...), nil
	case k.edPub != nil:
		return append([]byte(nil), k.edPub...), nil
	}
	return nil, fmt.Errorf("NotSupportedError: the key cannot be exported to raw")
}

// exportJWK exports k, a key of type typ, as a JSON Web Key.
func exportJWK(typ string, k *webcryptoKey, alg, hashName, curveName, usagesCSV string) (map[string]any, error) {
	j := map[string]any{"ext": true, "key_ops": jwkOps(usagesCSV)}
	switch {
	case typ == "secret":
		j["kty"] = "oct"
		j["k"] = b64uEncode(k.secret)
		if alg == "HMAC" {
			// HMAC with a hash that has no alg (SHA-3) exports none.
			if av := hmacAlgExpected(hashName); av != "" {
				j["alg"] = av
			}
		} else {
			j["alg"] = symmetricJWKAlgExpected(alg, len(k.secret)*8)
		}
	case k.rsaPub != nil || k.rsaPriv != nil:
		pub := k.rsaPub
		if k.rsaPriv != nil {
			pub = &k.rsaPriv.PublicKey
		}
		j["kty"] = "RSA"
		// No specification gives RSA with SHA-3 an alg, and the standard
		// has the export fail then.
		av := rsaAlgExpected(alg, hashName)
		if av == "" {
			return nil, fmt.Errorf("NotSupportedError: an %s key whose hash is %s has no JSON Web Key alg", alg, hashName)
		}
		j["alg"] = av
		j["n"] = b64uEncode(bigIntBytes(pub.N))
		j["e"] = b64uEncode(rsaPublicExponentBytes(pub.E))
		if priv := k.rsaPriv; priv != nil {
			if len(priv.Primes) != 2 {
				return nil, wcOpError("only RSA keys of two primes can be exported")
			}
			priv.Precompute()
			j["d"] = b64uEncode(bigIntBytes(priv.D))
			j["p"] = b64uEncode(bigIntBytes(priv.Primes[0]))
			j["q"] = b64uEncode(bigIntBytes(priv.Primes[1]))
			j["dp"] = b64uEncode(bigIntBytes(priv.Precomputed.Dp))
			j["dq"] = b64uEncode(bigIntBytes(priv.Precomputed.Dq))
			j["qi"] = b64uEncode(bigIntBytes(priv.Precomputed.Qinv))
		}
	case len(k.edPub) != 0 || len(k.edPriv) != 0:
		j["kty"] = "OKP"
		j["crv"] = "Ed25519"
		j["alg"] = "Ed25519"
		if len(k.edPriv) != 0 {
			j["x"] = b64uEncode(k.edPriv.Public().(ed25519.PublicKey))
			j["d"] = b64uEncode(k.edPriv.Seed())
		} else {
			j["x"] = b64uEncode(k.edPub)
		}
	case k.ecdhPriv != nil && k.ecdhPriv.Curve() == ecdh.X25519():
		j["kty"] = "OKP"
		j["crv"] = "X25519"
		j["x"] = b64uEncode(k.ecdhPriv.PublicKey().Bytes())
		j["d"] = b64uEncode(k.ecdhPriv.Bytes())
	case k.ecdhPub != nil && k.ecdhPub.Curve() == ecdh.X25519():
		j["kty"] = "OKP"
		j["crv"] = "X25519"
		j["x"] = b64uEncode(k.ecdhPub.Bytes())
	default:
		pub, d, err := ecKeyCoordinates(k)
		if err != nil {
			return nil, err
		}
		size := curveSize(curveName)
		j["kty"] = "EC"
		j["crv"] = curveName
		j["x"] = b64uEncode(fixedBytes(pub.X, size))
		j["y"] = b64uEncode(fixedBytes(pub.Y, size))
		if d != nil {
			j["d"] = b64uEncode(fixedBytes(d, size))
		}
	}
	return j, nil
}

// ecKeyCoordinates returns the public point of k, a key on a NIST curve, and
// its private scalar when k is a private key.
func ecKeyCoordinates(k *webcryptoKey) (*ecdsa.PublicKey, *big.Int, error) {
	switch {
	case k.ecdsaPub != nil:
		return k.ecdsaPub, nil, nil
	case k.ecdsaPriv != nil:
		return &k.ecdsaPriv.PublicKey, k.ecdsaPriv.D, nil
	case k.ecdhPub != nil:
		pub, err := ecdhToECDSAPublic(k.ecdhPub)
		if err != nil {
			return nil, nil, wcOpError(err.Error())
		}
		return pub, nil, nil
	case k.ecdhPriv != nil:
		priv, err := ecdhToECDSAPrivate(k.ecdhPriv)
		if err != nil {
			return nil, nil, wcOpError(err.Error())
		}
		return &priv.PublicKey, priv.D, nil
	}
	return nil, nil, fmt.Errorf("NotSupportedError: the key cannot be exported as a JWK")
}

// webcryptoGoCallbacks registers the Go side of crypto.subtle. A key is
// passed as its type and material (see webcryptoMaterial) and parsed through
// the Runtime's key cache.
func webcryptoGoCallbacks(r *Runtime) error {
	cache := newWebcryptoKeyCache(webcryptoKeyCacheSize)
	r.webcryptoKeys = cache
	// key parses the key whose type and material are a[i] and a[i+1].
	key := func(a []any, i int, alg string) (*webcryptoKey, error) {
		return cache.key(wcString(a[i]), alg, wcString(a[i+1]))
	}
	reg := func(name string, fn func([]any) (any, error)) error {
		return r.registerFuncLocked(name, subtleSafe(name, fn))
	}
	// digest(name, data)
	if err := reg("__go_wc_digest", goWCDigest); err != nil {
		return err
	}
	// generate(name, length, modulusLength, publicExponent, hash, namedCurve)
	if err := reg("__go_wc_generate", func(a []any) (any, error) {
		alg := wcString(a[0])
		exponent, _ := wcBytes(a[3])
		res, err := generateWebcryptoKey(alg, int(wcNumber(a[1])), int(wcNumber(a[2])), exponent, wcString(a[4]),
			wcString(a[5]))
		if err != nil {
			return nil, err
		}
		return cache.withMaterial(alg, res)
	}); err != nil {
		return err
	}
	// sign(name, type, material, data, hash, saltLength)
	if err := reg("__go_wc_sign", func(a []any) (any, error) {
		alg := wcString(a[0])
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		data, err := wcBytes(a[3])
		if err != nil {
			return nil, err
		}
		custom, _ := wcBytes(a[6])
		context, _ := wcBytes(a[7])
		return signWebcryptoModern(k, alg, data, wcString(a[4]), int(wcNumber(a[5])), int(wcNumber(a[8])), custom, context)
	}); err != nil {
		return err
	}
	// verify(name, type, material, signature, data, hash, saltLength)
	if err := reg("__go_wc_verify", func(a []any) (any, error) {
		alg := wcString(a[0])
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		sig, err := wcBytes(a[3])
		if err != nil {
			return nil, err
		}
		data, err := wcBytes(a[4])
		if err != nil {
			return nil, err
		}
		custom, _ := wcBytes(a[7])
		context, _ := wcBytes(a[8])
		return verifyWebcryptoModern(k, alg, sig, data, wcString(a[5]), int(wcNumber(a[6])), int(wcNumber(a[9])), custom, context)
	}); err != nil {
		return err
	}
	// encrypt and decrypt with AES(name, material, data, iv or counter,
	// additionalData, length, tagLength)
	crypt := func(enc bool) func([]any) (any, error) {
		return func(a []any) (any, error) {
			secret, err := decodeWebcryptoMaterial(wcString(a[1]))
			if err != nil {
				return nil, err
			}
			data, err := wcBytes(a[2])
			if err != nil {
				return nil, err
			}
			p1, _ := wcBytes(a[3])
			p2, _ := wcBytes(a[4])
			k := &webcryptoKey{secret: secret}
			return cryptWebcrypto(k, wcString(a[0]), data, p1, p2, int(wcNumber(a[5])), int(wcNumber(a[6])), enc)
		}
	}
	if err := reg("__go_wc_encrypt", crypt(true)); err != nil {
		return err
	}
	if err := reg("__go_wc_decrypt", crypt(false)); err != nil {
		return err
	}
	// encrypt and decrypt with RSA-OAEP(type, material, data, label, hash)
	rsaop := func(enc bool) func([]any) (any, error) {
		return func(a []any) (any, error) {
			k, err := key(a, 0, "RSA-OAEP")
			if err != nil {
				return nil, err
			}
			data, err := wcBytes(a[2])
			if err != nil {
				return nil, err
			}
			label, _ := wcBytes(a[3])
			return rsaOAEPWebcrypto(k, data, label, wcString(a[4]), enc)
		}
	}
	if err := reg("__go_wc_rsa_encrypt", rsaop(true)); err != nil {
		return err
	}
	if err := reg("__go_wc_rsa_decrypt", rsaop(false)); err != nil {
		return err
	}
	// derive(name, type, material, length, hash, salt, info, iterations,
	// public material)
	if err := reg("__go_wc_derive", func(a []any) (any, error) {
		alg := wcString(a[0])
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		salt, _ := wcBytes(a[5])
		info, _ := wcBytes(a[6])
		var pub *webcryptoKey
		if material, ok := a[8].(string); ok {
			if pub, err = cache.key("public", alg, material); err != nil {
				return nil, err
			}
		}
		var secretValue, associatedData []byte
		parallelism, memory, passes, version := 0, 0, 0, -1
		if len(a) > 14 {
			secretValue, _ = wcBytes(a[9])
			associatedData, _ = wcBytes(a[10])
			parallelism, memory, passes, version = int(wcNumber(a[11])), int(wcNumber(a[12])), int(wcNumber(a[13])), int(wcNumber(a[14]))
		}
		return deriveWebcryptoParams(k, alg, int(wcNumber(a[3])), wcString(a[4]), salt, info, int(wcNumber(a[7])), pub, secretValue, associatedData, parallelism, memory, passes, version)
	}); err != nil {
		return err
	}
	// import(format, keyData, name, hash, namedCurve, length, extractable,
	// usages)
	if err := reg("__go_wc_import", func(a []any) (any, error) {
		alg := wcString(a[2])
		res, err := importWebcrypto(wcString(a[0]), a[1], alg, wcString(a[3]), wcString(a[4]), int(wcNumber(a[5])),
			wcBool(a[6]), wcString(a[7]))
		if err != nil {
			return nil, err
		}
		return cache.withMaterial(alg, res)
	}); err != nil {
		return err
	}
	// export(format, type, material, name, hash, namedCurve, usages)
	if err := reg("__go_wc_export", func(a []any) (any, error) {
		format, typ, alg := wcString(a[0]), wcString(a[1]), wcString(a[3])
		// The material of a public key is its SubjectPublicKeyInfo, and
		// that of a private key its PKCS #8 PrivateKeyInfo. Modern
		// algorithms have their own opaque material, so they always go
		// through exportWebcrypto.
		if !modernWebcryptoAlgorithm(alg) && ((format == "spki" && typ == "public") || (format == "pkcs8" && typ == "private")) {
			return decodeWebcryptoMaterial(wcString(a[2]))
		}
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		return exportWebcrypto(typ, k, format, alg, wcString(a[4]), wcString(a[5]), wcString(a[6]))
	}); err != nil {
		return err
	}

	// encapsulate(name, type, material); decapsulate(name, type, material,
	// ciphertext); publicMaterial(name, material).
	if err := reg("__go_wc_encapsulate", func(a []any) (any, error) {
		alg := wcString(a[0])
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		shared, ciphertext, err := kemEncap(alg, k)
		if err != nil {
			return nil, err
		}
		return jsArray{shared, ciphertext}, nil
	}); err != nil {
		return err
	}
	if err := reg("__go_wc_decapsulate", func(a []any) (any, error) {
		alg := wcString(a[0])
		k, err := key(a, 1, alg)
		if err != nil {
			return nil, err
		}
		ciphertext, err := wcBytes(a[3])
		if err != nil {
			return nil, err
		}
		return kemDecap(alg, k, ciphertext)
	}); err != nil {
		return err
	}
	if err := reg("__go_wc_public_material", func(a []any) (any, error) {
		alg := wcString(a[0])
		material, err := decodeWebcryptoMaterial(wcString(a[1]))
		if err != nil {
			return nil, err
		}
		k, err := parseWebcryptoMaterial("private", alg, material)
		if err != nil {
			return nil, err
		}
		var pub *webcryptoKey
		if modern, ok := k.modern.(modernPrivate); ok && (isMLDSA(alg) || isKEM(alg)) {
			raw, err := publicRawModern(alg, modern.seed)
			if err != nil {
				return nil, wcOpError(err.Error())
			}
			pub = &webcryptoKey{modern: modernPublic{raw: raw}}
		} else {
			switch {
			case k.rsaPriv != nil:
				pub = &webcryptoKey{rsaPub: &k.rsaPriv.PublicKey}
			case k.ecdsaPriv != nil:
				pub = &webcryptoKey{ecdsaPub: &k.ecdsaPriv.PublicKey}
			case k.ecdhPriv != nil:
				pub = &webcryptoKey{ecdhPub: k.ecdhPriv.PublicKey()}
			case len(k.edPriv) != 0:
				pub = &webcryptoKey{edPub: k.edPriv.Public().(ed25519.PublicKey)}
			default:
				return nil, fmt.Errorf("NotSupportedError: the key does not have a public key")
			}
		}
		return cache.materialOf("public", alg, pub)
	}); err != nil {
		return err
	}
	return r.registerFuncLocked("__go_crypto_random_fill", goCryptoRandomFill)
}

var (
	edP, _  = new(big.Int).SetString("57896044618658097711785492504343953926634992332820282019728792003956564819949", 10)
	edD, _  = new(big.Int).SetString("37095705934669439343138083508754565189542113879843219016388785533085940283555", 10)
	edI, _  = new(big.Int).SetString("19681161376707505956807079304988542015446066515923890162744021073123829784752", 10)
	edOne   = big.NewInt(1)
	edZeroP = &edwardsPoint{x: big.NewInt(0), y: big.NewInt(1)}
)

type edwardsPoint struct{ x, y *big.Int }

func edMod(x *big.Int) *big.Int       { return new(big.Int).Mod(x, edP) }
func edMul(a, b *big.Int) *big.Int    { return edMod(new(big.Int).Mul(a, b)) }
func edAddBig(a, b *big.Int) *big.Int { return edMod(new(big.Int).Add(a, b)) }
func edSubBig(a, b *big.Int) *big.Int { return edMod(new(big.Int).Sub(a, b)) }
func edInv(a *big.Int) *big.Int       { return new(big.Int).ModInverse(a, edP) }

func edwardsAdd(p, q *edwardsPoint) *edwardsPoint {
	x1x2 := edMul(p.x, q.x)
	y1y2 := edMul(p.y, q.y)
	x1y2 := edMul(p.x, q.y)
	x2y1 := edMul(q.x, p.y)
	xyxy := edMul(x1x2, y1y2)
	dxy := edMul(edD, xyxy)
	xden := edInv(edAddBig(edOne, dxy))
	yden := edInv(edSubBig(edOne, dxy))
	if xden == nil || yden == nil {
		return edZeroP
	}
	return &edwardsPoint{x: edMul(edAddBig(x1y2, x2y1), xden), y: edMul(edAddBig(y1y2, x1x2), yden)}
}

func edwardsDouble(p *edwardsPoint) *edwardsPoint { return edwardsAdd(p, p) }

func edwardsIsIdentity(p *edwardsPoint) bool { return p.x.Sign() == 0 && p.y.Cmp(edOne) == 0 }

func decodeEdwardsStrict(enc []byte) (*edwardsPoint, bool) {
	if len(enc) != 32 {
		return nil, false
	}
	ycap := append([]byte(nil), enc...)
	ycap = append([]byte(nil), ycap...)
	for i, n := 0, len(ycap)/2; i < n; i++ {
		ycap[i], ycap[len(ycap)-1-i] = ycap[len(ycap)-1-i], ycap[i]
	}
	sign := (ycap[0] >> 7) & 1
	ycap[0] &= 0x7f
	y := new(big.Int).SetBytes(ycap)
	if y.Cmp(edP) >= 0 {
		return nil, false
	}
	y2 := edMul(y, y)
	u := edSubBig(y2, edOne)
	v := edAddBig(edMul(edD, y2), edOne)
	// x = (u/v)^((p+3)/8), corrected by sqrt(-1), as p is 5 mod 8.
	vi := edInv(v)
	if vi == nil {
		return nil, false
	}
	a := edMul(u, vi)
	exponent := new(big.Int).Rsh(new(big.Int).Add(edP, big.NewInt(3)), 3)
	x := new(big.Int).Exp(a, exponent, edP)
	if edMul(x, x).Cmp(a) != 0 {
		x = edMul(x, edI)
		if edMul(x, x).Cmp(a) != 0 {
			return nil, false
		}
	}
	if x.Sign() == 0 && sign != 0 {
		return nil, false
	}
	if byte(x.Bit(0)) != sign {
		x = edMod(new(big.Int).Neg(x))
	}
	return &edwardsPoint{x: x, y: y}, true
}

func edwardsSmallOrder(p *edwardsPoint) bool {
	q := p
	for i := 0; i < 3; i++ {
		q = edwardsDouble(q)
	}
	return edwardsIsIdentity(q)
}

func validEd25519PublicPoint(enc []byte) bool {
	p, ok := decodeEdwardsStrict(enc)
	return ok && !edwardsSmallOrder(p)
}

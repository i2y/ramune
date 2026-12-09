package ramune

import (
	"bytes"
	"crypto"
	"crypto/dsa"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/mldsa"
	"crypto/mlkem"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math/big"
	"math/bits"

	"golang.org/x/crypto/sha3"

	"github.com/i2y/ramune/internal/bigmod"
	"github.com/i2y/ramune/internal/rsact"
)

// Asymmetric operations: key generation, signatures, RSA encryption and
// Diffie-Hellman/ECDH. As with KeyObjectHandle, JavaScript owns all key
// material as DER and every native job parses the bytes it receives.

func generatedNodeKey(k *nodeAsymKey) jsArray {
	return jsArray{k.typ, k.publicDER, k.privateDER}
}

func nodeKeyGenResult(k *nodeAsymKey, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return generatedNodeKey(k), nil
}

func rsaHashDigest(name string, data []byte) (crypto.Hash, []byte, error) {
	n := canonicalDigestName(name)
	var h crypto.Hash
	switch n {
	case "sha1":
		h = crypto.SHA1
	case "sha224":
		h = crypto.SHA224
	case "sha256":
		h = crypto.SHA256
	case "sha384":
		h = crypto.SHA384
	case "sha512":
		h = crypto.SHA512
	case "sha512-224":
		h = crypto.SHA512_224
	case "sha512-256":
		h = crypto.SHA512_256
	case "md5":
		h = crypto.MD5
	case "ripemd160":
		h = crypto.RIPEMD160
	case "sha3-224":
		h = crypto.SHA3_224
	case "sha3-256":
		h = crypto.SHA3_256
	case "sha3-384":
		h = crypto.SHA3_384
	case "sha3-512":
		h = crypto.SHA3_512
	case "sm3":
		// crypto.Hash has no SM3 value. rsaHashDigest still returns the
		// digest; the PKCS #1 v1.5 caller supplies OpenSSL's DigestInfo
		// prefix itself.
		h = 0
	default:
		return 0, nil, cryptoErr("Invalid digest: "+name, "ERR_CRYPTO_INVALID_DIGEST", "", "")
	}
	factory, _, _, err := cryptoHashFactory(name)
	if err != nil {
		return 0, nil, err
	}
	hh := factory.newFn()
	hh.Write(data)
	return h, hh.Sum(nil), nil
}

var rsaSM3DigestInfoPrefix = []byte{
	0x30, 0x30, 0x30, 0x0c, 0x06, 0x08, 0x2a, 0x81, 0x1c, 0xcf,
	0x55, 0x01, 0x83, 0x11, 0x05, 0x00, 0x04, 0x20,
}

func rsaSignPKCS1v15Named(random io.Reader, priv *rsa.PrivateKey, algorithm string, h crypto.Hash, digest []byte) ([]byte, error) {
	if canonicalDigestName(algorithm) == "sm3" {
		return rsaSignPKCS1v15(random, priv, 0, append(append([]byte(nil), rsaSM3DigestInfoPrefix...), digest...))
	}
	return rsaSignPKCS1v15(random, priv, h, digest)
}

func rsaVerifyPKCS1v15Named(pub *rsa.PublicKey, algorithm string, h crypto.Hash, digest, sig []byte) error {
	if canonicalDigestName(algorithm) == "sm3" {
		return rsaVerifyPKCS1v15(pub, 0, append(append([]byte(nil), rsaSM3DigestInfoPrefix...), digest...), sig)
	}
	return rsaVerifyPKCS1v15(pub, h, digest, sig)
}

func digestBytes(name string, data []byte) ([]byte, error) {
	factory, _, _, err := cryptoHashFactory(name)
	if err != nil {
		return nil, err
	}
	h := factory.newFn()
	h.Write(data)
	return h.Sum(nil), nil
}

func generateNodeRSA(variant, bits, exponent int, hashName, mgfName string, salt int, saltSpecified bool) (*nodeAsymKey, error) {
	if bits < 512 {
		return nil, providerRSAError("1C8000AB", "ERR_OSSL_KEY_SIZE_TOO_SMALL", "key size too small")
	}
	priv, err := generateRSAKey(bits, exponent)
	if err != nil {
		if _, ok := err.(*cryptoError); ok {
			return nil, err
		}
		return nil, keyOperationError("key generation failed")
	}
	if variant == 0 {
		return makeRSAKey(priv, nil)
	}
	if !saltSpecified && hashName == "" && mgfName == "" {
		return makeRSAPSSKey(priv, nil, nil)
	}
	if hashName == "" {
		hashName = "sha1"
	}
	if mgfName == "" {
		mgfName = hashName
	}
	if !saltSpecified {
		_, _, size, _ := cryptoHashFactory(hashName)
		salt = size
	}
	params, err := marshalPSSAlgorithmParameters(hashName, mgfName, salt)
	if err != nil {
		return nil, err
	}
	return makeRSAPSSKey(priv, nil, params)
}

func generateDSAParameters(rand io.Reader, L, N int) (*dsa.Parameters, error) {
	// FIPS 186-4 A.1.1.2 style generation, parameterized on (L, N); the
	// values produced are public parameters, so math/big is fine here.
	qBytes := make([]byte, N/8)
	pBytes := make([]byte, L/8)
	q, p, rem, one := new(big.Int), new(big.Int), new(big.Int), big.NewInt(1)
	params := new(dsa.Parameters)
GeneratePrimes:
	for {
		if _, err := io.ReadFull(rand, qBytes); err != nil {
			return nil, err
		}
		qBytes[len(qBytes)-1] |= 1
		qBytes[0] |= 0x80
		q.SetBytes(qBytes)
		if !q.ProbablyPrime(64) {
			continue
		}
		for i := 0; i < 4*L; i++ {
			if _, err := io.ReadFull(rand, pBytes); err != nil {
				return nil, err
			}
			pBytes[len(pBytes)-1] |= 1
			pBytes[0] |= 0x80
			p.SetBytes(pBytes)
			rem.Mod(p, q)
			rem.Sub(rem, one)
			p.Sub(p, rem)
			if p.BitLen() < L || !p.ProbablyPrime(64) {
				continue
			}
			params.P, params.Q = new(big.Int).Set(p), new(big.Int).Set(q)
			break GeneratePrimes
		}
	}
	h := big.NewInt(2)
	g := new(big.Int)
	pm1 := new(big.Int).Sub(p, one)
	e := new(big.Int).Div(pm1, q)
	for {
		g.Exp(h, e, p)
		if g.Cmp(one) != 0 {
			params.G = new(big.Int).Set(g)
			return params, nil
		}
		h.Add(h, one)
	}
}

func generateNodeDSA(bits, divisor int) (*nodeAsymKey, error) {
	// OpenSSL rounds the requested modulus length up to a whole number of
	// bytes, so 1023 produces a 1024-bit key.
	bits = (bits + 7) / 8 * 8
	if divisor < 0 {
		divisor = 224
	}
	valid := (bits == 1024 && (divisor == 160 || divisor == 224)) ||
		(bits == 2048 && (divisor == 224 || divisor == 256)) ||
		(bits == 3072 && divisor == 256)
	if !valid {
		return nil, cryptoErr("error:05000072:dsa routines::bad ffc parameters", "ERR_OSSL_DSA_BAD_FFC_PARAMETERS", "dsa routines", "bad ffc parameters")
	}
	params, err := generateDSAParameters(crand.Reader, bits, divisor)
	if err != nil {
		return nil, keyOperationError("key generation failed")
	}
	priv := new(dsa.PrivateKey)
	priv.Parameters = *params
	if err := dsa.GenerateKey(priv, crand.Reader); err != nil {
		return nil, keyOperationError("key generation failed")
	}
	return makeDSAKey(priv)
}

func generateNodeEC(curveName string) (*nodeAsymKey, error) {
	curve, _, _, err := curveForName(curveName)
	if err != nil {
		return nil, err
	}
	priv, err := ecdsa.GenerateKey(curve, crand.Reader)
	if err != nil {
		return nil, keyOperationError("key generation failed")
	}
	return makeECKey(priv, nil)
}

func generateNodeNamed(name string) (*nodeAsymKey, error) {
	switch name {
	case "ed25519":
		_, priv, err := ed25519.GenerateKey(crand.Reader)
		if err != nil {
			return nil, err
		}
		return makeSimplePrivateKey(priv, oidEd25519)
	case "x25519":
		priv, err := ecdh.X25519().GenerateKey(crand.Reader)
		if err != nil {
			return nil, err
		}
		return makeSimplePrivateKey(priv, oidX25519)
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87":
		var params mldsa.Parameters
		if name == "ml-dsa-44" {
			params = mldsa.MLDSA44()
		} else if name == "ml-dsa-65" {
			params = mldsa.MLDSA65()
		} else {
			params = mldsa.MLDSA87()
		}
		priv, err := mldsa.GenerateKey(params)
		if err != nil {
			return nil, err
		}
		return makeSimplePrivateKey(priv, oidSimpleType(name))
	case "ml-kem-768":
		priv, err := mlkem.GenerateKey768()
		if err != nil {
			return nil, err
		}
		return makeMLKEMPrivate(oidMLKEM768, priv.Bytes())
	case "ml-kem-1024":
		priv, err := mlkem.GenerateKey1024()
		if err != nil {
			return nil, err
		}
		return makeMLKEMPrivate(oidMLKEM1024, priv.Bytes())
	case "ed448", "x448", "ml-kem-512":
		return nil, unsupportedKeyFeature(name)
	default:
		if len(name) >= 7 && name[:7] == "slh-dsa" {
			return nil, unsupportedKeyFeature(name)
		}
		return nil, cryptoErr("Unsupported named key type", "ERR_CRYPTO_INVALID_KEYTYPE", "", "")
	}
}

func randomIntegerBelow(limit *big.Int) (*big.Int, error) {
	if limit.Sign() <= 0 {
		return nil, errors.New("invalid exponent range")
	}
	return crand.Int(crand.Reader, limit)
}

// natFromBigEndian converts bytes to a Nat with a length depending only on
// the input length. SetBits is the exported construction hook bigmod provides;
// resetToBytes is internal to the FIPS package.
func natFromBigEndian(b []byte) *bigmod.Nat {
	wordBytes := bits.UintSize / 8
	limbs := make([]uint, (len(b)+wordBytes-1)/wordBytes)
	for i := range limbs {
		var v uint
		for j := 0; j < wordBytes; j++ {
			idx := len(b) - 1 - (i*wordBytes + j)
			if idx >= 0 {
				v |= uint(b[idx]) << (8 * j)
			}
		}
		limbs[i] = v
	}
	return bigmod.NewNat().SetBits(limbs)
}

func ctModulus(mod *big.Int) (*bigmod.Modulus, error) {
	if mod == nil || mod.Sign() <= 0 {
		return nil, errors.New("invalid modulus")
	}
	if mod.Bit(0) == 0 {
		return nil, errors.New("even modulus")
	}
	return bigmod.NewModulus(mod.Bytes())
}

func ctNatFromBytesMod(b []byte, m *bigmod.Modulus) *bigmod.Nat {
	// Mod's output keeps the input's announced length; the arithmetic
	// requires operands sized for the modulus.
	return bigmod.NewNat().Mod(natFromBigEndian(b), m).ExpandFor(m)
}

func ctExpFixed(base, exponent, modulus *big.Int) ([]byte, error) {
	m, err := ctModulus(modulus)
	if err != nil {
		return nil, err
	}
	x := ctNatFromBytesMod(base.Bytes(), m)
	e := leftPadBytes(exponent.Bytes(), m.Size())
	return bigmod.NewNat().Exp(x, e, m).Bytes(m), nil
}

func ctModFixed(input, modulus *big.Int) ([]byte, error) {
	m, err := ctModulus(modulus)
	if err != nil {
		return nil, err
	}
	return ctNatFromBytesMod(input.Bytes(), m).Bytes(m), nil
}

func ctMulModFixed(a, b, modulus *big.Int) ([]byte, error) {
	m, err := ctModulus(modulus)
	if err != nil {
		return nil, err
	}
	x := ctNatFromBytesMod(a.Bytes(), m)
	y := ctNatFromBytesMod(b.Bytes(), m)
	return x.Mul(y, m).Bytes(m), nil
}

func ctAddModFixed(a, b, modulus *big.Int) ([]byte, error) {
	m, err := ctModulus(modulus)
	if err != nil {
		return nil, err
	}
	x := ctNatFromBytesMod(a.Bytes(), m)
	y := ctNatFromBytesMod(b.Bytes(), m)
	return x.Add(y, m).Bytes(m), nil
}

func trimLeftZero(b []byte) []byte {
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

func generateDHValues(p, g *big.Int) (x, y *big.Int, err error) {
	limit := new(big.Int).Sub(p, big.NewInt(2))
	for {
		x, err = randomIntegerBelow(limit)
		if err != nil {
			return nil, nil, err
		}
		if x.Sign() > 0 {
			break
		}
	}
	x.Add(x, big.NewInt(1))
	yb, expErr := ctExpFixed(g, x, p)
	if expErr != nil {
		return nil, nil, expErr
	}
	y = new(big.Int).SetBytes(yb)
	return x, y, nil
}

func generateNodeDH(group string, prime []byte, generator, primeLength int) (*nodeAsymKey, error) {
	var p *big.Int
	if group != "" {
		p = new(big.Int).SetBytes(nodeDHGroupPrime(group))
		if p.Sign() == 0 {
			return nil, cryptoErr("Unknown DH group", "ERR_CRYPTO_UNKNOWN_DH_GROUP", "", "")
		}
	} else if len(prime) != 0 {
		p = new(big.Int).SetBytes(prime)
	} else {
		// New parameters for the generator. Given a prime, OpenSSL takes
		// any generator.
		var err error
		p, err = generateDHPrime(primeLength, generator)
		if err != nil {
			return nil, err
		}
	}
	if p.BitLen() < 512 {
		return nil, cryptoErr("error:0280007E:Diffie-Hellman routines::modulus too small", "ERR_OSSL_DH_MODULUS_TOO_SMALL", "Diffie-Hellman routines", "modulus too small")
	}
	g := big.NewInt(int64(generator))
	x, y, err := generateDHValues(p, g)
	if err != nil {
		return nil, err
	}
	return makeDHKey(p, g, nil, x, y)
}

type ecdsaSignature struct {
	R, S *big.Int
}

func fixedIntBytes(x *big.Int, size int) []byte {
	b := x.Bytes()
	if len(b) >= size {
		return b[len(b)-size:]
	}
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out
}

func decodeDERSignature(sig []byte) (r, s *big.Int, err error) {
	var v ecdsaSignature
	rest, err := asn1.Unmarshal(sig, &v)
	if err != nil || len(rest) != 0 {
		return nil, nil, errors.New("invalid signature")
	}
	return v.R, v.S, nil
}

func signatureToP1363(r, s *big.Int, size int) []byte {
	out := make([]byte, size*2)
	copy(out[size-len(fixedIntBytes(r, size)):size], fixedIntBytes(r, size))
	copy(out[2*size-len(fixedIntBytes(s, size)):], fixedIntBytes(s, size))
	return out
}

func signatureFromP1363(sig []byte) (r, s *big.Int) {
	n := len(sig) / 2
	return new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:])
}

func pssMaxSalt(pub *rsa.PublicKey, h crypto.Hash) int {
	return (pub.N.BitLen()-1+7)/8 - h.Size() - 2
}

func pssSaltForKey(k *nodeAsymKey, salt int, h crypto.Hash, signing bool, pub *rsa.PublicKey) (int, error) {
	if salt == -999 {
		if k.typ == "rsa-pss" && len(k.pssParamsDER) != 0 {
			salt = k.pssSalt
		} else {
			salt = -3
		}
	}
	if signing && k.typ == "rsa-pss" && len(k.pssParamsDER) != 0 {
		if k.pssHash != "" && canonicalDigestName(k.pssHash) != canonicalDigestName(h.String()) {
			return 0, providerRSAError("1C8000AE", "ERR_OSSL_DIGEST_NOT_ALLOWED", "digest not allowed")
		}
		if salt >= 0 && salt < k.pssSalt {
			return 0, providerRSAError("1C8000AC", "ERR_OSSL_PSS_SALTLEN_TOO_SMALL", "pss saltlen too small")
		}
	}
	switch salt {
	case -1:
		return h.Size(), nil
	case -2, -3, -4:
		if signing {
			return pssMaxSalt(pub, h), nil
		}
		return rsaPSSSaltAuto, nil
	}
	if salt < 0 {
		return 0, providerRSAError("1C8000A8", "ERR_OSSL_INVALID_PADDING_MODE", "invalid padding mode")
	}
	return salt, nil
}

// dsaVerifyFIPS verifies with the digest truncated to q's bit length as
// FIPS 186-4 requires (crypto/dsa's Verify skips the truncation, which
// disagrees with OpenSSL for digests longer than q). All operands here are
// public, so math/big is fine.
func dsaVerifyFIPS(pub *dsa.PublicKey, digest []byte, r, s *big.Int) bool {
	if pub.P.Sign() == 0 || r.Sign() < 1 || r.Cmp(pub.Q) >= 0 || s.Sign() < 1 || s.Cmp(pub.Q) >= 0 {
		return false
	}
	w := new(big.Int).ModInverse(s, pub.Q)
	if w == nil {
		return false
	}
	z := new(big.Int).SetBytes(digest)
	if excess := len(digest)*8 - pub.Q.BitLen(); excess > 0 {
		z.Rsh(z, uint(excess))
	}
	u1 := new(big.Int).Mod(new(big.Int).Mul(z, w), pub.Q)
	u2 := new(big.Int).Mod(new(big.Int).Mul(r, w), pub.Q)
	v1 := new(big.Int).Exp(pub.G, u1, pub.P)
	v2 := new(big.Int).Exp(pub.Y, u2, pub.P)
	v := new(big.Int).Mod(new(big.Int).Mod(new(big.Int).Mul(v1, v2), pub.P), pub.Q)
	return v.Cmp(r) == 0
}

func dsaSignConstantTime(priv *dsa.PrivateKey, digest []byte) (r, s *big.Int, err error) {
	p, q, g, x := priv.P, priv.Q, priv.G, priv.X
	if p == nil || q == nil || g == nil || x == nil || q.Sign() <= 0 {
		return nil, nil, errors.New("invalid DSA key")
	}
	// FIPS 186-4 truncates the digest to the leftmost N bits of q.
	h := new(big.Int).SetBytes(digest)
	if excess := len(digest)*8 - q.BitLen(); excess > 0 {
		h.Rsh(h, uint(excess))
	}
	qMinusOne := new(big.Int).Sub(q, big.NewInt(1))
	qMinusTwo := new(big.Int).Sub(q, big.NewInt(2))
	for {
		k, err := crand.Int(crand.Reader, qMinusOne)
		if err != nil {
			return nil, nil, err
		}
		k.Add(k, big.NewInt(1))
		rpow, err := ctExpFixed(g, k, p)
		if err != nil {
			return nil, nil, err
		}
		rBytes, err := ctModFixed(new(big.Int).SetBytes(rpow), q)
		if err != nil {
			return nil, nil, err
		}
		r = new(big.Int).SetBytes(rBytes)
		kInvBytes, err := ctExpFixed(k, qMinusTwo, q)
		if err != nil {
			return nil, nil, err
		}
		xr, err := ctMulModFixed(x, r, q)
		if err != nil {
			return nil, nil, err
		}
		sum, err := ctAddModFixed(h, new(big.Int).SetBytes(xr), q)
		if err != nil {
			return nil, nil, err
		}
		sBytes, err := ctMulModFixed(new(big.Int).SetBytes(kInvBytes), new(big.Int).SetBytes(sum), q)
		if err != nil {
			return nil, nil, err
		}
		s = new(big.Int).SetBytes(sBytes)
		if r.Sign() != 0 && s.Sign() != 0 {
			return r, s, nil
		}
	}
}

func nodeSignOrVerify(signing bool, k *nodeAsymKey, data, sig []byte, algorithm string, saltLength, padding, dsaEncoding int, context []byte) (any, error) {
	typ := k.typ
	if padding == 0 {
		if typ == "rsa-pss" {
			padding = 6
		} else {
			padding = 1
		}
	}
	if typ == "ed25519" {
		if algorithm != "" {
			return nil, cryptoErr("error:1C80007A:Provider routines::invalid digest", "ERR_OSSL_INVALID_DIGEST", "Provider routines", "invalid digest")
		}
		priv, ok := k.priv.(ed25519.PrivateKey)
		if signing {
			if !ok {
				return nil, keyOperationError("The key is not a private key")
			}
			return ed25519.Sign(priv, data), nil
		}
		pub, ok := k.pub.(ed25519.PublicKey)
		if !ok && priv != nil {
			pub = priv.Public().(ed25519.PublicKey)
			ok = true
		}
		if !ok {
			return nil, keyOperationError("The key is not a public key")
		}
		return ed25519.Verify(pub, data, sig), nil
	}
	if typ == "ml-dsa-44" || typ == "ml-dsa-65" || typ == "ml-dsa-87" {
		opts := &mldsa.Options{Context: string(context)}
		if signing {
			priv, ok := k.priv.(*mldsa.PrivateKey)
			if !ok {
				return nil, keyOperationError("The key is not a private key")
			}
			return priv.Sign(crand.Reader, data, opts)
		}
		pub, ok := k.pub.(*mldsa.PublicKey)
		if !ok {
			if priv, yes := k.priv.(*mldsa.PrivateKey); yes {
				pub = priv.PublicKey()
				ok = true
			}
		}
		if !ok {
			return nil, keyOperationError("The key is not a public key")
		}
		return mldsa.Verify(pub, data, sig, opts) == nil, nil
	}
	if typ == "x25519" {
		return nil, cryptoErr("error:03000096:digital envelope routines::operation not supported for this keytype", "ERR_OSSL_EVP_OPERATION_NOT_SUPPORTED_FOR_THIS_KEYTYPE", "digital envelope routines", "operation not supported for this keytype")
	}
	if algorithm == "" {
		algorithm = "sha256"
	}
	if padding != 1 && padding != 6 {
		if padding == 3 {
			return nil, providerRSAError("1C8000A8", "ERR_OSSL_INVALID_PADDING_MODE", "invalid padding mode")
		}
		return nil, illegalPaddingMode()
	}
	if canonicalDigestName(algorithm) == "shake128" || canonicalDigestName(algorithm) == "shake256" {
		if typ == "rsa" || typ == "rsa-pss" {
			return nil, providerRSAError("1C8000AE", "ERR_OSSL_DIGEST_NOT_ALLOWED", "digest not allowed")
		}
		return nil, providerRSAError("1C80007A", "ERR_OSSL_INVALID_DIGEST", "invalid digest")
	}
	h, digest, err := rsaHashDigest(algorithm, data)
	if err != nil {
		return nil, err
	}
	switch typ {
	case "rsa", "rsa-pss":
		var pub *rsa.PublicKey
		var priv *rsa.PrivateKey
		if k.pub != nil {
			pub, _ = k.pub.(*rsa.PublicKey)
		}
		if k.priv != nil {
			priv, _ = k.priv.(*rsa.PrivateKey)
			if priv != nil {
				pub = &priv.PublicKey
			}
		}
		if padding == 6 && canonicalDigestName(algorithm) == "sm3" {
			return nil, providerRSAError("1C8000AE", "ERR_OSSL_DIGEST_NOT_ALLOWED", "digest not allowed")
		}
		if signing {
			if priv == nil {
				return nil, keyOperationError("The key is not a private key")
			}
			if padding == 6 {
				salt, err := pssSaltForKey(k, saltLength, h, true, &priv.PublicKey)
				if err != nil {
					return nil, err
				}
				sig, err := rsaSignPSS(crand.Reader, priv, h, digest, salt)
				if err != nil {
					return nil, rsaDataTooLargeForKey()
				}
				return sig, nil
			}
			sig, err := rsaSignPKCS1v15Named(crand.Reader, priv, algorithm, h, digest)
			if errors.Is(err, rsact.ErrMessageTooLong) {
				return nil, rsaOpenSSLError("02000070", "ERR_OSSL_RSA_DIGEST_TOO_BIG_FOR_RSA_KEY", "digest too big for rsa key")
			}
			return sig, err
		}
		if pub == nil {
			return nil, keyOperationError("The key is not a public key")
		}
		if padding == 6 {
			salt, err := pssSaltForKey(k, saltLength, h, false, pub)
			if err != nil {
				return nil, err
			}
			return rsaVerifyPSS(pub, h, digest, sig, salt) == nil, nil
		}
		return rsaVerifyPKCS1v15Named(pub, algorithm, h, digest, sig) == nil, nil
	case "ec":
		var priv *ecdsa.PrivateKey
		var pub *ecdsa.PublicKey
		if k.priv != nil {
			priv, _ = k.priv.(*ecdsa.PrivateKey)
			if priv != nil {
				pub = &priv.PublicKey
			}
		}
		if k.pub != nil {
			pub, _ = k.pub.(*ecdsa.PublicKey)
		}
		if pub == nil || pub.Curve == nil {
			return nil, keyOperationError("The key is not a public key")
		}
		size := (pub.Curve.Params().BitSize + 7) / 8
		if signing {
			if priv == nil {
				return nil, keyOperationError("The key is not a private key")
			}
			r, s, err := ecdsa.Sign(crand.Reader, priv, digest)
			if err != nil {
				return nil, err
			}
			if dsaEncoding == 1 {
				return signatureToP1363(r, s, size), nil
			}
			return asn1.Marshal(ecdsaSignature{R: r, S: s})
		}
		if pub == nil {
			return nil, keyOperationError("The key is not a public key")
		}
		var r, s *big.Int
		if dsaEncoding == 1 {
			if len(sig)%2 != 0 {
				return false, nil
			}
			r, s = signatureFromP1363(sig)
		} else {
			var err error
			r, s, err = decodeDERSignature(sig)
			if err != nil {
				return false, nil
			}
		}
		return ecdsa.Verify(pub, digest, r, s), nil
	case "dsa":
		var priv *dsa.PrivateKey
		var pub *dsa.PublicKey
		if k.priv != nil {
			priv, _ = k.priv.(*dsa.PrivateKey)
			if priv != nil {
				pub = &priv.PublicKey
			}
		}
		if k.pub != nil {
			pub, _ = k.pub.(*dsa.PublicKey)
		}
		size := (pub.Q.BitLen() + 7) / 8
		if signing {
			if priv == nil {
				return nil, keyOperationError("The key is not a private key")
			}
			r, s, err := dsaSignConstantTime(priv, digest)
			if err != nil {
				return nil, err
			}
			if dsaEncoding == 1 {
				return signatureToP1363(r, s, size), nil
			}
			return asn1.Marshal(ecdsaSignature{R: r, S: s})
		}
		if pub == nil {
			return nil, keyOperationError("The key is not a public key")
		}
		var r, s *big.Int
		if dsaEncoding == 1 {
			if len(sig)%2 != 0 {
				return false, nil
			}
			r, s = signatureFromP1363(sig)
		} else {
			var err error
			r, s, err = decodeDERSignature(sig)
			if err != nil {
				return false, nil
			}
		}
		return dsaVerifyFIPS(pub, digest, r, s), nil
	}
	if typ == "x25519" {
		return nil, cryptoErr("error:03000096:digital envelope routines::operation not supported for this keytype", "ERR_OSSL_EVP_OPERATION_NOT_SUPPORTED_FOR_THIS_KEYTYPE", "digital envelope routines", "operation not supported for this keytype")
	}
	return nil, cryptoErr("error:03000096:digital envelope routines::operation not supported for this keytype", "ERR_OSSL_EVP_OPERATION_NOT_SUPPORTED_FOR_THIS_KEYTYPE", "digital envelope routines", "operation not supported for this keytype")
}

func rsaConstantTimePrivateKey(priv *rsa.PrivateKey) (*rsact.PrivateKey, error) {
	if priv == nil || priv.N == nil {
		return nil, errors.New("crypto/rsa: missing public modulus")
	}
	if priv.D == nil {
		return nil, errors.New("crypto/rsa: missing private exponent")
	}
	n := priv.N.Bytes()
	d := priv.D.Bytes()
	if len(priv.Primes) == 2 {
		if priv.Primes[0] == nil || priv.Primes[1] == nil {
			return nil, errors.New("crypto/rsa: prime factor is nil")
		}
		p := priv.Primes[0].Bytes()
		q := priv.Primes[1].Bytes()
		if priv.Precomputed.Dp != nil && priv.Precomputed.Dq != nil && priv.Precomputed.Qinv != nil {
			return rsact.NewPrivateKeyWithPrecomputation(n, priv.E, d, p, q,
				priv.Precomputed.Dp.Bytes(), priv.Precomputed.Dq.Bytes(), priv.Precomputed.Qinv.Bytes())
		}
		return rsact.NewPrivateKey(n, priv.E, d, p, q)
	}
	return rsact.NewPrivateKeyWithoutCRT(n, priv.E, d)
}

func rsaCryptPrimitive(pub *rsa.PublicKey, priv *rsa.PrivateKey, input []byte, decryptPrivate bool) ([]byte, error) {
	if decryptPrivate {
		if priv == nil {
			return nil, keyOperationError("The key is not a private key")
		}
		key, err := rsaConstantTimePrivateKey(priv)
		if err != nil {
			return nil, err
		}
		return rsact.DecryptWithCheck(key, input)
	}
	if pub == nil {
		return nil, keyOperationError("The key is not a public key")
	}
	key, err := rsact.NewPublicKey(pub.N.Bytes(), pub.E)
	if err != nil {
		return nil, err
	}
	return rsact.Encrypt(key, input)
}

func rsaPrivatePadPKCS1(data []byte, size int) ([]byte, error) {
	if len(data) > size-11 {
		return nil, keyOperationError("data too large for key size")
	}
	out := make([]byte, size)
	out[0] = 0
	out[1] = 1
	for i := 2; i < size-len(data)-1; i++ {
		out[i] = 0xff
	}
	copy(out[size-len(data):], data)
	return out, nil
}

func rsaPrivateUnpadPKCS1(data []byte) ([]byte, error) {
	if len(data) < 11 || data[0] != 0 || data[1] != 1 {
		return nil, keyOperationError("decryption error")
	}
	i := 2
	for i < len(data) && data[i] == 0xff {
		i++
	}
	if i >= len(data) || data[i] != 0 || i < 10 {
		return nil, keyOperationError("decryption error")
	}
	return data[i+1:], nil
}

func rsaCryptKey(k *nodeAsymKey) (*rsa.PublicKey, *rsa.PrivateKey) {
	var pub *rsa.PublicKey
	var priv *rsa.PrivateKey
	if k.pub != nil {
		pub, _ = k.pub.(*rsa.PublicKey)
	}
	if k.priv != nil {
		priv, _ = k.priv.(*rsa.PrivateKey)
		if priv != nil {
			pub = &priv.PublicKey
		}
	}
	return pub, priv
}

func cryptoHashForDigest(name string) (crypto.Hash, error) {
	switch canonicalDigestName(name) {
	case "", "sha1":
		return crypto.SHA1, nil
	case "sha224":
		return crypto.SHA224, nil
	case "sha256":
		return crypto.SHA256, nil
	case "sha384":
		return crypto.SHA384, nil
	case "sha512":
		return crypto.SHA512, nil
	case "sha512-224":
		return crypto.SHA512_224, nil
	case "sha512-256":
		return crypto.SHA512_256, nil
	case "md5":
		return crypto.MD5, nil
	case "ripemd160":
		return crypto.RIPEMD160, nil
	case "sha3-224":
		return crypto.SHA3_224, nil
	case "sha3-256":
		return crypto.SHA3_256, nil
	case "sha3-384":
		return crypto.SHA3_384, nil
	case "sha3-512":
		return crypto.SHA3_512, nil
	}
	return 0, cryptoErr("Invalid digest used", "ERR_OSSL_EVP_INVALID_DIGEST", "", "")
}

func rsaDataTooLargeForKey() error {
	e := rsaOpenSSLError("0200006E", "ERR_OSSL_RSA_DATA_TOO_LARGE_FOR_KEY_SIZE", "data too large for key size")
	e.noStack = true
	return e
}

func rsaDataTooSmallForKey() error {
	return rsaOpenSSLError("0200007A", "ERR_OSSL_RSA_DATA_TOO_SMALL_FOR_KEY_SIZE", "data too small for key size")
}

func rsaUnknownPadding() error {
	return rsaOpenSSLError("02000076", "ERR_OSSL_RSA_UNKNOWN_PADDING_TYPE", "unknown padding type")
}

func providerRSAError(hexcode, code, reason string) error {
	return cryptoErr("error:"+hexcode+":Provider routines::"+reason, code, "Provider routines", reason)
}

func illegalPaddingMode() error {
	return providerRSAError("1C8000A5", "ERR_OSSL_ILLEGAL_OR_UNSUPPORTED_PADDING_MODE", "illegal or unsupported padding mode")
}

func zeroRSAError() error {
	return cryptoErr("error:00000000:lib(0)::reason(0)", "", "", "")
}

func nodeRSACrypt(privateOperation, encrypt bool, k *nodeAsymKey, data []byte, padding int, oaepHash string, oaepLabel []byte, mgf1Hash string) ([]byte, error) {
	if k.typ != "rsa" && k.typ != "rsa-pss" {
		return nil, cryptoErr("error:0308010C:digital envelope routines::unsupported", "ERR_OSSL_EVP_UNSUPPORTED", "digital envelope routines", "unsupported")
	}
	pub, priv := rsaCryptKey(k)
	if padding == 0 {
		if encrypt && !privateOperation {
			padding = 4
		} else if privateOperation && !encrypt {
			padding = 4
		} else {
			padding = 1
		}
	}
	key := pub
	if privateOperation {
		if priv == nil {
			return nil, keyOperationError("The key is not a private key")
		}
		key = &priv.PublicKey
	}
	if key == nil {
		return nil, keyOperationError("The key is not a public key")
	}
	num := (key.N.BitLen() + 7) / 8

	// Padding 6 is a signature padding, not an encryption padding. OpenSSL's
	// provider fails in these two peculiarly early ways.
	if padding == 6 {
		if privateOperation && encrypt {
			return nil, providerRSAError("1C8000A6", "ERR_OSSL_INVALID_DIGEST_LENGTH", "invalid digest length")
		}
		if !privateOperation && !encrypt {
			return nil, illegalPaddingMode()
		}
		return nil, zeroRSAError()
	}

	// Private decryption checks the public ciphertext length and value before
	// it looks at the padding type.
	if privateOperation && !encrypt {
		if err := rsaCheckCiphertextValue(priv, data); err != nil {
			return nil, err
		}
	}

	switch {
	case privateOperation && encrypt:
		if padding != 1 && padding != 3 {
			if padding == 5 {
				return nil, providerRSAError("1C8000AA", "ERR_OSSL_INVALID_X931_DIGEST", "invalid x931 digest")
			}
			return nil, illegalPaddingMode()
		}
	case !privateOperation && !encrypt:
		if padding != 1 && padding != 3 {
			if padding == 5 {
				return nil, providerRSAError("1C8000AA", "ERR_OSSL_INVALID_X931_DIGEST", "invalid x931 digest")
			}
			return nil, illegalPaddingMode()
		}
	case !privateOperation && encrypt:
		if padding != 1 && padding != 3 && padding != 4 {
			return nil, rsaUnknownPadding()
		}
	case privateOperation && !encrypt:
		if padding != 1 && padding != 3 && padding != 4 {
			return nil, rsaUnknownPadding()
		}
	}

	switch padding {
	case 1:
		if encrypt {
			if len(data) > num-11 {
				return nil, rsaDataTooLargeForKey()
			}
			if privateOperation {
				return rsaSignPKCS1v15(nil, priv, 0, data)
			}
			return rsaEncryptPKCS1v15(crand.Reader, pub, data)
		}
		if privateOperation {
			return rsaImplicitRejectOpenSSL(priv, data)
		}
		raw, err := rsaCryptPrimitive(pub, nil, data, false)
		if err != nil {
			return nil, rsaOpenSSLError("0200008A", "ERR_OSSL_RSA_INVALID_PADDING", "invalid padding")
		}
		out, err := rsaPrivateUnpadPKCS1(raw)
		if err != nil {
			return nil, rsaOpenSSLError("0200008A", "ERR_OSSL_RSA_INVALID_PADDING", "invalid padding")
		}
		return out, nil
	case 3:
		if encrypt {
			if len(data) < num {
				return nil, rsaDataTooSmallForKey()
			}
			if len(data) > num {
				return nil, rsaDataTooLargeForKey()
			}
			if new(big.Int).SetBytes(data).Cmp(key.N) >= 0 {
				return nil, rsaOpenSSLError("02000084", "ERR_OSSL_RSA_DATA_TOO_LARGE_FOR_MODULUS", "data too large for modulus")
			}
		}
		return rsaCryptPrimitive(pub, priv, data, privateOperation)
	case 4:
		if privateOperation && encrypt || !privateOperation && !encrypt {
			return nil, illegalPaddingMode()
		}
		if canonicalDigestName(oaepHash) == "shake128" || canonicalDigestName(oaepHash) == "shake256" {
			return nil, rsaOpenSSLError("020000B5", "ERR_OSSL_RSA_INVALID_LENGTH", "invalid length")
		}
		hid, err := cryptoHashForDigest(oaepHash)
		if err != nil {
			return nil, err
		}
		mgfName := mgf1Hash
		if mgfName == "" {
			mgfName = oaepHash
		}
		mgfID, err := cryptoHashForDigest(mgfName)
		if err != nil {
			return nil, err
		}
		opts := &rsa.OAEPOptions{Hash: hid, MGFHash: mgfID, Label: oaepLabel}
		if encrypt {
			if len(data) > num-2*hid.Size()-2 {
				return nil, rsaDataTooLargeForKey()
			}
			return rsaEncryptOAEP(crand.Reader, pub, data, opts)
		}
		out, err := rsaDecryptOAEP(priv, data, opts)
		if err != nil {
			e := rsaOpenSSLError("02000079", "ERR_OSSL_RSA_OAEP_DECODING_ERROR", "oaep decoding error")
			e.noStack = true
			return nil, e
		}
		return out, nil
	}
	return nil, rsaUnknownPadding()
}

func (m *cryptoNodeManager) keyFromStoredArgs(a []any, offset int, needPrivate bool) (*nodeAsymKey, error) {
	publicDER := cryptoBytes(a, offset)
	privateDER := cryptoBytes(a, offset+1)
	return m.keyCache.key(publicDER, privateDER, needPrivate)
}

func (m *cryptoNodeManager) cryptoKeyGenJobNative(kind string, a []any) (any, error) {
	mode := cryptoInt(a, 0)
	var gen func() (any, error)
	switch kind {
	case "rsa":
		variant, bits, exponent := cryptoInt(a, 1), cryptoInt(a, 2), cryptoInt(a, 3)
		hashName, mgfName := cryptoString(a, 4), cryptoString(a, 5)
		salt, specified := cryptoInt(a, 6), cryptoBool(a, 7)
		gen = func() (any, error) {
			return nodeKeyGenResult(generateNodeRSA(variant, bits, exponent, hashName, mgfName, salt, specified))
		}
	case "dsa":
		bits, divisor := cryptoInt(a, 1), cryptoInt(a, 2)
		gen = func() (any, error) { return nodeKeyGenResult(generateNodeDSA(bits, divisor)) }
	case "ec":
		curve := cryptoString(a, 1)
		gen = func() (any, error) { return nodeKeyGenResult(generateNodeEC(curve)) }
	case "named":
		name := cryptoString(a, 1)
		gen = func() (any, error) { return nodeKeyGenResult(generateNodeNamed(name)) }
	case "dh":
		group, prime := cryptoString(a, 1), cryptoBytes(a, 2)
		generator, primeLength := cryptoInt(a, 3), cryptoInt(a, 4)
		gen = func() (any, error) { return nodeKeyGenResult(generateNodeDH(group, prime, generator, primeLength)) }
	case "secret":
		bits := cryptoInt(a, 1)
		gen = func() (any, error) {
			out := make([]byte, bits/8)
			_, err := crand.Read(out)
			return out, err
		}
	default:
		return nil, errors.New("unknown key generation kind")
	}
	return m.runJob(mode, gen)
}

func nodeECDHCurve(name string) (ecdh.Curve, error) {
	switch name {
	case "prime256v1", "secp256r1", "P-256":
		return ecdh.P256(), nil
	case "secp384r1", "P-384":
		return ecdh.P384(), nil
	case "secp521r1", "P-521":
		return ecdh.P521(), nil
	case "x25519":
		return ecdh.X25519(), nil
	case "secp256k1", "x448":
		return nil, unsupportedKeyFeature(name)
	}
	return nil, cryptoErr("Invalid EC curve name", "ERR_CRYPTO_INVALID_CURVE", "", "")
}

func ellipticToECDHCurve(c elliptic.Curve) ecdh.Curve {
	switch c {
	case elliptic.P256():
		return ecdh.P256()
	case elliptic.P384():
		return ecdh.P384()
	case elliptic.P521():
		return ecdh.P521()
	}
	return nil
}

func marshalECPoint(curve elliptic.Curve, x, y *big.Int, compressed bool) []byte {
	if compressed {
		return elliptic.MarshalCompressed(curve, x, y)
	}
	return elliptic.Marshal(curve, x, y)
}

func dhComputeSecret(p, g, x, y *big.Int) ([]byte, error) {
	if y.Cmp(big.NewInt(2)) < 0 {
		return nil, cryptoErr("Supplied key is too small", "ERR_CRYPTO_INVALID_KEYLEN", "", "")
	}
	if y.Cmp(new(big.Int).Sub(p, big.NewInt(2))) > 0 {
		return nil, cryptoErr("Supplied key is too large", "ERR_CRYPTO_INVALID_KEYLEN", "", "")
	}
	z, err := ctExpFixed(y, x, p)
	if err != nil {
		return nil, err
	}
	return z, nil
}

func bytesComparePad(a, b []byte) bool {
	return len(a) == len(b) && bytes.Equal(a, b)
}

func (m *cryptoNodeManager) nodeSignNativeCommon(a []any, offset int) (any, error) {
	signing := cryptoBool(a, offset+10)
	k, err := m.keyFromStoredArgs(a, offset+1, signing)
	if err != nil {
		return nil, err
	}
	data := cryptoBytes(a, offset+3)
	algorithm := cryptoString(a, offset+4)
	saltLength := cryptoInt(a, offset+5)
	padding := cryptoInt(a, offset+6)
	dsaEncoding := cryptoInt(a, offset+7)
	context := cryptoBytes(a, offset+8)
	sig := cryptoBytes(a, offset+9)
	return nodeSignOrVerify(signing, k, data, sig, algorithm, saltLength, padding, dsaEncoding, context)
}

func (m *cryptoNodeManager) cryptoSignJobNative(a []any) (any, error) {
	mode := cryptoInt(a, 0)
	return m.runJob(mode, func() (any, error) { return m.nodeSignNativeCommon(a, 1) })
}

func (m *cryptoNodeManager) cryptoSignOnceNative(a []any) (any, error) {
	out, err := m.nodeSignNativeCommon(a, 0)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func rsaFinalError(message, code, reason string) error {
	e := cryptoErr(message, code, "rsa routines", reason)
	e.noStack = true
	return e
}

func (m *cryptoNodeManager) nodeRSACryptNative(a []any) (any, error) {
	k, err := m.keyFromStoredArgs(a, 3, cryptoBool(a, 0))
	if err != nil {
		return cryptoBad(err), nil
	}
	padding := cryptoInt(a, 6)
	out, err := nodeRSACrypt(cryptoBool(a, 0), cryptoBool(a, 1), k, cryptoBytes(a, 5), padding, cryptoString(a, 7), cryptoBytes(a, 8), cryptoString(a, 9))
	if err != nil {
		_, alreadyShaped := err.(*cryptoError)
		if !alreadyShaped && padding == 4 && !cryptoBool(a, 1) {
			err = rsaFinalError("error:02000079:rsa routines::oaep decoding error", "ERR_OSSL_RSA_OAEP_DECODING_ERROR", "oaep decoding error")
		} else if !alreadyShaped && cryptoBool(a, 1) {
			err = rsaFinalError("error:0200006E:rsa routines::data too large for key size", "ERR_OSSL_RSA_DATA_TOO_LARGE_FOR_KEY_SIZE", "data too large for key size")
		}
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func cryptoDHGenerateNative(a []any) (any, error) {
	p := new(big.Int).SetBytes(cryptoBytes(a, 0))
	g := new(big.Int).SetBytes(cryptoBytes(a, 1))
	x, y, err := generateDHValues(p, g)
	if err != nil {
		return cryptoBad(keyOperationError("Key generation failed")), nil
	}
	return cryptoOK(jsArray{x.Bytes(), y.Bytes()}), nil
}

func cryptoDHComputeNative(a []any) (any, error) {
	p := new(big.Int).SetBytes(cryptoBytes(a, 0))
	x := new(big.Int).SetBytes(cryptoBytes(a, 1))
	y := new(big.Int).SetBytes(cryptoBytes(a, 2))
	out, err := dhComputeSecret(p, nil, x, y)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func cryptoDHCheckNative(a []any) (any, error) {
	p := new(big.Int).SetBytes(cryptoBytes(a, 0))
	g := new(big.Int).SetBytes(cryptoBytes(a, 1))
	if g.Cmp(big.NewInt(2)) < 0 {
		return cryptoBad(cryptoErr("error:02800065:Diffie-Hellman routines::bad generator", "ERR_OSSL_DH_BAD_GENERATOR", "Diffie-Hellman routines", "bad generator")), nil
	}
	// OpenSSL's DH_check returns at once for the parameters of a group it
	// names, which it recognizes by their numbers; testing an 8192-bit
	// prime takes seconds.
	if isOpenSSLNamedDHGroup(p, g) {
		return cryptoOK(float64(0)), nil
	}
	bits := 0
	if !p.ProbablyPrime(16) {
		bits |= 1
	} else if !new(big.Int).Rsh(new(big.Int).Sub(p, big.NewInt(1)), 1).ProbablyPrime(16) {
		bits |= 2
	}
	return cryptoOK(float64(bits)), nil
}

func cryptoECDHGenerateNative(a []any) (any, error) {
	name := cryptoString(a, 0)
	if name == "x25519" {
		priv, err := ecdh.X25519().GenerateKey(crand.Reader)
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(jsArray{priv.Bytes(), priv.PublicKey().Bytes()}), nil
	}
	curve, err := ecCurveForName(name)
	if err != nil {
		return cryptoBad(err), nil
	}
	priv, pub, err := ecGeneratePair(curve)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(jsArray{priv, pub}), nil
}

func cryptoECDHPublicNative(a []any) (any, error) {
	name := cryptoString(a, 0)
	privBytes := cryptoBytes(a, 1)
	form := cryptoInt(a, 2)
	if name == "x25519" {
		priv, err := ecdh.X25519().NewPrivateKey(privBytes)
		if err != nil {
			return cryptoBad(keyOperationError("invalid private key")), nil
		}
		return cryptoOK(priv.PublicKey().Bytes()), nil
	}
	curve, err := ecCurveForName(name)
	if err != nil {
		return cryptoBad(err), nil
	}
	pub, err := ecPublicFromPrivate(curve, privBytes)
	if err != nil {
		return cryptoBad(err), nil
	}
	x, y, err := unmarshalECPoint(curve, pub)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(marshalECPointForm(curve, x, y, form)), nil
}

func ecdhPointToECDSA(curve ecdh.Curve, point []byte) (*ecdsa.PublicKey, error) {
	var ec elliptic.Curve
	switch curve {
	case ecdh.P256():
		ec = elliptic.P256()
	case ecdh.P384():
		ec = elliptic.P384()
	case ecdh.P521():
		ec = elliptic.P521()
	default:
		return nil, keyOperationError("not an elliptic curve key")
	}
	x, y := elliptic.Unmarshal(ec, point)
	if x == nil {
		return nil, keyOperationError("invalid public key")
	}
	return &ecdsa.PublicKey{Curve: ec, X: x, Y: y}, nil
}

func cryptoECDHComputeNative(a []any) (any, error) {
	name := cryptoString(a, 0)
	privBytes, pubBytes := cryptoBytes(a, 1), cryptoBytes(a, 2)
	if name == "x25519" {
		priv, err := ecdh.X25519().NewPrivateKey(privBytes)
		if err != nil {
			return cryptoBad(keyOperationError("invalid private key")), nil
		}
		pub, err := ecdh.X25519().NewPublicKey(pubBytes)
		if err != nil {
			return cryptoBad(keyOperationError("invalid public key")), nil
		}
		out, err := priv.ECDH(pub)
		if err != nil {
			return cryptoBad(keyOperationError("ECDH failed")), nil
		}
		return cryptoOK(out), nil
	}
	curve, err := ecCurveForName(name)
	if err != nil {
		return cryptoBad(err), nil
	}
	out, err := ecSharedSecret(curve, privBytes, pubBytes)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func cryptoECDHConvertNative(a []any) (any, error) {
	name := cryptoString(a, 0)
	input := cryptoBytes(a, 1)
	form := cryptoInt(a, 2)
	if name == "x25519" {
		if _, err := ecdh.X25519().NewPublicKey(input); err != nil {
			return cryptoBad(keyOperationError("invalid public key")), nil
		}
		return cryptoOK(append([]byte(nil), input...)), nil
	}
	curve, err := ecCurveForName(name)
	if err != nil {
		return cryptoBad(err), nil
	}
	x, y, err := unmarshalECPoint(curve, input)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(marshalECPointForm(curve, x, y, form)), nil
}

func ecCurveForName(name string) (elliptic.Curve, error) {
	switch name {
	case "prime256v1", "secp256r1", "P-256":
		return elliptic.P256(), nil
	case "secp224r1", "P-224":
		return elliptic.P224(), nil
	case "secp384r1", "P-384":
		return elliptic.P384(), nil
	case "secp521r1", "P-521":
		return elliptic.P521(), nil
	case "secp256k1", "SM2":
		return nil, unsupportedKeyFeature(name)
	}
	if len(name) >= 9 && name[:9] == "brainpool" {
		return nil, unsupportedKeyFeature(name)
	}
	return nil, cryptoErr("Invalid EC curve name", "ERR_CRYPTO_INVALID_CURVE", "", "")
}

func ecFieldBytes(curve elliptic.Curve) int {
	return (curve.Params().BitSize + 7) / 8
}

func unmarshalECPoint(curve elliptic.Curve, data []byte) (x, y *big.Int, err error) {
	if len(data) == 0 {
		return nil, nil, keyOperationError("invalid public key")
	}
	switch data[0] {
	case 0x04:
		x, y = elliptic.Unmarshal(curve, data)
	case 0x02, 0x03:
		x, y = elliptic.UnmarshalCompressed(curve, data)
	case 0x06, 0x07:
		if len(data) != 1+2*ecFieldBytes(curve) {
			return nil, nil, keyOperationError("invalid public key")
		}
		plain := append([]byte{0x04}, data[1:]...)
		x, y = elliptic.Unmarshal(curve, plain)
		if x != nil && uint(data[0]&1) != y.Bit(0) {
			x, y = nil, nil
		}
	default:
		return nil, nil, keyOperationError("invalid public key")
	}
	if x == nil {
		return nil, nil, keyOperationError("invalid public key")
	}
	return x, y, nil
}

func marshalECPointForm(curve elliptic.Curve, x, y *big.Int, form int) []byte {
	if form == 2 {
		return elliptic.MarshalCompressed(curve, x, y)
	}
	if form == 6 {
		size := ecFieldBytes(curve)
		out := make([]byte, 1+2*size)
		out[0] = byte(6 + y.Bit(0))
		copy(out[1+size-len(x.Bytes()):1+size], x.Bytes())
		copy(out[1+2*size-len(y.Bytes()):], y.Bytes())
		return out
	}
	return elliptic.Marshal(curve, x, y)
}

func ecGeneratePair(curve elliptic.Curve) (priv, pub []byte, err error) {
	priv, x, y, err := elliptic.GenerateKey(curve, crand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return priv, elliptic.Marshal(curve, x, y), nil
}

func ecNormalizePrivateScalar(curve elliptic.Curve, priv []byte) ([]byte, error) {
	if len(priv) == 0 {
		return nil, cryptoErr("Private key is not valid for specified curve.", "ERR_CRYPTO_INVALID_KEYTYPE", "", "")
	}
	n := curve.Params().N
	k := new(big.Int).SetBytes(priv)
	if k.Sign() == 0 || k.Cmp(n) >= 0 {
		return nil, cryptoErr("Private key is not valid for specified curve.", "ERR_CRYPTO_INVALID_KEYTYPE", "", "")
	}
	size := ecFieldBytes(curve)
	return leftPadBytes(k.Bytes(), size), nil
}

func ecPublicFromPrivate(curve elliptic.Curve, priv []byte) ([]byte, error) {
	scalar, err := ecNormalizePrivateScalar(curve, priv)
	if err != nil {
		return nil, err
	}
	x, y := curve.ScalarBaseMult(scalar)
	if x == nil {
		return nil, cryptoErr("Private key is not valid for specified curve.", "ERR_CRYPTO_INVALID_KEYTYPE", "", "")
	}
	return elliptic.Marshal(curve, x, y), nil
}

func ecSharedSecret(curve elliptic.Curve, priv, pubBytes []byte) ([]byte, error) {
	size := ecFieldBytes(curve)
	priv, err := ecNormalizePrivateScalar(curve, priv)
	if err != nil {
		return nil, err
	}
	if len(pubBytes) == 1 && pubBytes[0] == 0 {
		return nil, keyOperationError("Failed to compute ECDH key")
	}
	x, y, err := unmarshalECPoint(curve, pubBytes)
	if err != nil {
		return nil, cryptoErr("Public key is not valid for specified curve", "ERR_CRYPTO_ECDH_INVALID_PUBLIC_KEY", "", "")
	}
	zx, _ := curve.ScalarMult(x, y, priv)
	if zx == nil {
		return nil, keyOperationError("Failed to compute ECDH key")
	}
	out := zx.Bytes()
	if len(out) < size {
		out = append(make([]byte, size-len(out)), out...)
	}
	return out, nil
}

func ecdsaPrivateToECDH(priv *ecdsa.PrivateKey) (*ecdh.PrivateKey, error) {
	curve := ellipticToECDHCurve(priv.Curve)
	if curve == nil {
		return nil, unsupportedKeyFeature("curve " + curveName(priv.Curve))
	}
	return curve.NewPrivateKey(fixedIntBytes(priv.D, (priv.Curve.Params().BitSize+7)/8))
}

func ecdsaPublicToECDH(pub *ecdsa.PublicKey) (*ecdh.PublicKey, error) {
	curve := ellipticToECDHCurve(pub.Curve)
	if curve == nil {
		return nil, unsupportedKeyFeature("curve " + curveName(pub.Curve))
	}
	return curve.NewPublicKey(elliptic.Marshal(pub.Curve, pub.X, pub.Y))
}

func diffieHellmanKeys(privK, pubK *nodeAsymKey) ([]byte, error) {
	if privK.typ == "dh" && pubK.typ == "dh" {
		pp := privK.priv.([]*big.Int)
		qp := pubK.pub.([]*big.Int)
		if pp[0].Cmp(qp[0]) != 0 || pp[1].Cmp(qp[1]) != 0 {
			return nil, cryptoErr("error:1C8000CB:Provider routines::mismatching domain parameters", "ERR_OSSL_MISMATCHING_DOMAIN_PARAMETERS", "Provider routines", "mismatching domain parameters")
		}
		return dhComputeSecret(pp[0], pp[1], pp[3], qp[3])
	}
	if privK.typ == "x25519" && pubK.typ == "x25519" {
		priv := privK.priv.(*ecdh.PrivateKey)
		pub := pubK.pub.(*ecdh.PublicKey)
		out, err := priv.ECDH(pub)
		if err != nil {
			return nil, providerRSAError("1C8000A4", "ERR_OSSL_FAILED_DURING_DERIVATION", "failed during derivation")
		}
		return out, nil
	}
	if privK.typ == "ec" && pubK.typ == "ec" {
		priv := privK.priv.(*ecdsa.PrivateKey)
		pub := pubK.pub.(*ecdsa.PublicKey)
		if priv.Curve != pub.Curve {
			return nil, cryptoErr("error:1C8000CB:Provider routines::mismatching domain parameters", "ERR_OSSL_MISMATCHING_DOMAIN_PARAMETERS", "Provider routines", "mismatching domain parameters")
		}
		return ecSharedSecret(priv.Curve, fixedIntBytes(priv.D, ecFieldBytes(priv.Curve)), elliptic.Marshal(pub.Curve, pub.X, pub.Y))
	}
	return nil, cryptoErr("The key types are incompatible with the operation", "ERR_CRYPTO_INCOMPATIBLE_KEY", "", "")
}

func (m *cryptoNodeManager) cryptoDHBitsJobNative(a []any) (any, error) {
	mode := cryptoInt(a, 0)
	return m.runJob(mode, func() (any, error) {
		privK, err := m.keyFromStoredArgs(a, 2, true)
		if err != nil {
			return nil, err
		}
		pubK, err := m.keyFromStoredArgs(a, 5, false)
		if err != nil {
			return nil, err
		}
		return diffieHellmanKeys(privK, pubK)
	})
}

func cryptoDHPublicNative(a []any) (any, error) {
	p := new(big.Int).SetBytes(cryptoBytes(a, 0))
	g := new(big.Int).SetBytes(cryptoBytes(a, 1))
	x := new(big.Int).SetBytes(cryptoBytes(a, 2))
	y, err := ctExpFixed(g, x, p)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(trimLeftZero(y)), nil
}

func oaepHashFactory(name string) (func() hash.Hash, error) {
	switch canonicalDigestName(name) {
	case "", "sha1":
		return sha1.New, nil
	case "sha224":
		return sha256.New224, nil
	case "sha256":
		return sha256.New, nil
	case "sha384":
		return sha512.New384, nil
	case "sha512":
		return sha512.New, nil
	case "sha512-224":
		return sha512.New512_224, nil
	case "sha512-256":
		return sha512.New512_256, nil
	case "sha3-224":
		return sha3.New224, nil
	case "sha3-256":
		return sha3.New256, nil
	case "sha3-384":
		return sha3.New384, nil
	case "sha3-512":
		return sha3.New512, nil
	}
	return nil, cryptoErr("Unknown digest", "ERR_CRYPTO_INVALID_DIGEST", "", "")
}

func leftPadBytes(b []byte, size int) []byte {
	if len(b) >= size {
		return append([]byte(nil), b[len(b)-size:]...)
	}
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out
}

func rsaOpenSSLError(hexcode, code, reason string) *cryptoError {
	return cryptoErr("error:"+hexcode+":rsa routines::"+reason, code, "rsa routines", reason)
}

func rsaCheckCiphertextValue(priv *rsa.PrivateKey, ciphertext []byte) error {
	num := (priv.N.BitLen() + 7) / 8
	if len(ciphertext) > num {
		return rsaOpenSSLError("0200006C", "ERR_OSSL_RSA_DATA_GREATER_THAN_MOD_LEN", "data greater than mod len")
	}
	if len(ciphertext) == 0 {
		return rsaOpenSSLError("0200006F", "ERR_OSSL_RSA_DATA_TOO_SMALL", "data too small")
	}
	if new(big.Int).SetBytes(ciphertext).Cmp(priv.N) >= 0 {
		return rsaOpenSSLError("02000084", "ERR_OSSL_RSA_DATA_TOO_LARGE_FOR_MODULUS", "data too large for modulus")
	}
	return nil
}

func rsaImplicitKDK(priv *rsa.PrivateKey, ciphertext []byte, num int) []byte {
	digestKey := sha256.Sum256(leftPadBytes(priv.D.Bytes(), num))
	message := make([]byte, num)
	copy(message[num-len(ciphertext):], ciphertext)
	h := hmac.New(sha256.New, digestKey[:])
	h.Write(message)
	return h.Sum(nil)
}

func rsaImplicitPRF(kdk []byte, label string, outBytes int) []byte {
	out := make([]byte, 0, outBytes+sha256.Size)
	for i := 0; len(out) < outBytes; i++ {
		var prefix [4]byte
		binary.BigEndian.PutUint16(prefix[0:2], uint16(i))
		binary.BigEndian.PutUint16(prefix[2:4], uint16(outBytes*8))
		h := hmac.New(sha256.New, kdk)
		h.Write(prefix[0:2])
		h.Write([]byte(label))
		h.Write(prefix[2:4])
		out = append(out, h.Sum(nil)...)
	}
	return out[:outBytes]
}

func ctSelectInt(cond, a, b int) int {
	mask := -cond
	return (a & mask) | (b &^ mask)
}

func ctLessThan(x, y int) int {
	return int((uint(x) - uint(y)) >> (bits.UintSize - 1))
}

// rsaImplicitRejectOpenSSL implements OpenSSL 3.2's deterministic PKCS #1
// v1.5 implicit rejection, after draft-irtf-cfrg-rsa-guidance. The padding
// result is selected without branching on whether the padding was valid.
func rsaImplicitRejectOpenSSL(priv *rsa.PrivateKey, ciphertext []byte) ([]byte, error) {
	num := (priv.N.BitLen() + 7) / 8
	if err := rsaCheckCiphertextValue(priv, ciphertext); err != nil {
		return nil, err
	}
	kdk := rsaImplicitKDK(priv, ciphertext, num)
	synthetic := rsaImplicitPRF(kdk, "message", num)
	candidates := rsaImplicitPRF(kdk, "length", 256)

	maxSepOffset := num - 2 - 8
	mask := maxSepOffset
	for shift := 1; shift < bits.UintSize; shift <<= 1 {
		mask |= mask >> uint(shift)
	}
	syntheticLength := 0
	for i := 0; i+1 < len(candidates); i += 2 {
		c := int(binary.BigEndian.Uint16(candidates[i:]))
		c &= mask
		take := ctLessThan(c, maxSepOffset)
		syntheticLength = ctSelectInt(take, c, syntheticLength)
	}

	key, err := rsaConstantTimePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	em, err := rsact.DecryptWithCheck(key, ciphertext)
	if err != nil {
		return nil, err
	}

	good := subtle.ConstantTimeByteEq(em[0], 0) & subtle.ConstantTimeByteEq(em[1], 2)
	zeroIndex := 0
	foundZero := 0
	for i := 2; i < num; i++ {
		isZero := subtle.ConstantTimeByteEq(em[i], 0)
		take := isZero & (1 ^ foundZero)
		zeroIndex = ctSelectInt(take, i, zeroIndex)
		foundZero |= isZero
	}
	good &= 1 ^ ctLessThan(zeroIndex, 10)
	msgIndex := ctSelectInt(good, zeroIndex+1, num-syntheticLength)
	out := make([]byte, num-msgIndex)
	for j := range out {
		idx := msgIndex + j
		out[j] = byte(ctSelectInt(good, int(em[idx]), int(synthetic[idx])))
	}
	return out, nil
}

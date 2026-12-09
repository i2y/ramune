package ramune

import (
	"crypto"
	"crypto/rsa"
	"errors"
	"hash"
	"io"
	"math/big"

	"github.com/i2y/ramune/internal/rsact"
)

// rsaSmallKey reports whether pub is below crypto/rsa's 1024-bit minimum.
// Those keys go through internal/rsact; larger keys keep using crypto/rsa.
func rsaSmallKey(pub *rsa.PublicKey) bool {
	return pub != nil && pub.N != nil && pub.N.BitLen() < 1024
}

func rsaPublicCT(pub *rsa.PublicKey) (*rsact.PublicKey, error) {
	if pub == nil || pub.N == nil {
		return nil, errors.New("crypto/rsa: missing public modulus")
	}
	return rsact.NewPublicKey(pub.N.Bytes(), pub.E)
}

func rsaPrivateFromCT(k *rsact.PrivateKey) *rsa.PrivateKey {
	n, e, d, p, q, dP, dQ, qInv := k.Export()
	priv := &rsa.PrivateKey{
		PublicKey: rsa.PublicKey{N: new(big.Int).SetBytes(n), E: e},
		D:         new(big.Int).SetBytes(d),
		Primes:    []*big.Int{new(big.Int).SetBytes(p), new(big.Int).SetBytes(q)},
	}
	priv.Precomputed.Dp = new(big.Int).SetBytes(dP)
	priv.Precomputed.Dq = new(big.Int).SetBytes(dQ)
	priv.Precomputed.Qinv = new(big.Int).SetBytes(qInv)
	priv.Precomputed.CRTValues = make([]rsa.CRTValue, 0)
	return priv
}

func rsaGenerateKey(random io.Reader, bits int) (*rsa.PrivateKey, error) {
	if bits < 1024 {
		k, err := rsact.GenerateKey(random, bits)
		if err != nil {
			return nil, err
		}
		return rsaPrivateFromCT(k), nil
	}
	return rsa.GenerateKey(random, bits)
}

func rsaPKCS1v15HashName(hash crypto.Hash, hashed []byte) (string, error) {
	if hash == 0 {
		return "", nil
	}
	if len(hashed) != hash.Size() {
		return "", errors.New("crypto/rsa: input must be hashed message")
	}
	return hash.String(), nil
}

func rsaSignPKCS1v15(random io.Reader, priv *rsa.PrivateKey, hash crypto.Hash, hashed []byte) ([]byte, error) {
	if !rsaSmallKey(&priv.PublicKey) {
		return rsa.SignPKCS1v15(random, priv, hash, hashed)
	}
	hashName, err := rsaPKCS1v15HashName(hash, hashed)
	if err != nil {
		return nil, err
	}
	k, err := rsaConstantTimePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return rsact.SignPKCS1v15(k, hashName, hashed)
}

func rsaVerifyPKCS1v15(pub *rsa.PublicKey, hash crypto.Hash, hashed []byte, sig []byte) error {
	if !rsaSmallKey(pub) {
		return rsa.VerifyPKCS1v15(pub, hash, hashed, sig)
	}
	hashName, err := rsaPKCS1v15HashName(hash, hashed)
	if err != nil {
		return err
	}
	k, err := rsaPublicCT(pub)
	if err != nil {
		return err
	}
	return rsact.VerifyPKCS1v15(k, hashName, hashed, sig)
}

// rsaPSSSaltAuto is the salt length with which rsaVerifyPSS detects the
// salt's length from the signature (OpenSSL's RSA_PSS_SALTLEN_AUTO). Every
// other salt length of rsaSignPSS and rsaVerifyPSS is exact, an empty salt
// included, as OpenSSL's are. crypto/rsa's PSSOptions spends zero on its
// automatic mode and so can neither make nor require an empty salt: those
// operations go through rsact whatever the key's size.
const rsaPSSSaltAuto = -2

// rsaHashFunc returns a new hash of h, or an error where crypto.Hash.New
// would panic.
func rsaHashFunc(h crypto.Hash) (hash.Hash, error) {
	if !h.Available() {
		return nil, errors.New("crypto/rsa: requested hash function unavailable: " + h.String())
	}
	return h.New(), nil
}

// rsaSignPSS signs digest, a digest of h, with RSASSA-PSS and a salt of
// exactly saltLength bytes.
func rsaSignPSS(random io.Reader, priv *rsa.PrivateKey, h crypto.Hash, digest []byte, saltLength int) ([]byte, error) {
	if saltLength < 0 {
		return nil, errors.New("crypto/rsa: invalid PSS salt length")
	}
	if saltLength > 0 && !rsaSmallKey(&priv.PublicKey) {
		return rsa.SignPSS(random, priv, h, digest, &rsa.PSSOptions{SaltLength: saltLength, Hash: h})
	}
	hf, err := rsaHashFunc(h)
	if err != nil {
		return nil, err
	}
	k, err := rsaConstantTimePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return rsact.SignPSS(random, k, hf, digest, saltLength)
}

// rsaVerifyPSS verifies an RSASSA-PSS signature of digest, a digest of h,
// whose salt is exactly saltLength bytes, or of any length for
// rsaPSSSaltAuto.
func rsaVerifyPSS(pub *rsa.PublicKey, h crypto.Hash, digest, sig []byte, saltLength int) error {
	if saltLength < 0 && saltLength != rsaPSSSaltAuto {
		return errors.New("crypto/rsa: invalid PSS salt length")
	}
	if saltLength != 0 && !rsaSmallKey(pub) {
		opts := &rsa.PSSOptions{SaltLength: saltLength, Hash: h}
		if saltLength == rsaPSSSaltAuto {
			opts.SaltLength = rsa.PSSSaltLengthAuto
		}
		return rsa.VerifyPSS(pub, h, digest, sig, opts)
	}
	hf, err := rsaHashFunc(h)
	if err != nil {
		return err
	}
	k, err := rsaPublicCT(pub)
	if err != nil {
		return err
	}
	if saltLength == rsaPSSSaltAuto {
		return rsact.VerifyPSS(k, hf, digest, sig)
	}
	return rsact.VerifyPSSWithSaltLength(k, hf, digest, sig, saltLength)
}

func rsaOAEPHashes(opts *rsa.OAEPOptions) (hash.Hash, hash.Hash, error) {
	mgf := opts.MGFHash
	if mgf == 0 {
		mgf = opts.Hash
	}
	h, err := rsaHashFunc(opts.Hash)
	if err != nil {
		return nil, nil, err
	}
	mgfHash, err := rsaHashFunc(mgf)
	if err != nil {
		return nil, nil, err
	}
	return h, mgfHash, nil
}

func rsaEncryptOAEP(random io.Reader, pub *rsa.PublicKey, msg []byte, opts *rsa.OAEPOptions) ([]byte, error) {
	if !rsaSmallKey(pub) {
		return rsa.EncryptOAEPWithOptions(random, pub, msg, opts)
	}
	h, mgf, err := rsaOAEPHashes(opts)
	if err != nil {
		return nil, err
	}
	k, err := rsaPublicCT(pub)
	if err != nil {
		return nil, err
	}
	return rsact.EncryptOAEP(h, mgf, random, k, msg, opts.Label)
}

func rsaDecryptOAEP(priv *rsa.PrivateKey, ciphertext []byte, opts *rsa.OAEPOptions) ([]byte, error) {
	if !rsaSmallKey(&priv.PublicKey) {
		return priv.Decrypt(nil, ciphertext, opts)
	}
	h, mgf, err := rsaOAEPHashes(opts)
	if err != nil {
		return nil, err
	}
	k, err := rsaConstantTimePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	return rsact.DecryptOAEP(h, mgf, k, ciphertext, opts.Label)
}

func nonZeroRandomBytes(s []byte, random io.Reader) error {
	if _, err := io.ReadFull(random, s); err != nil {
		return err
	}
	for i := range s {
		for s[i] == 0 {
			if _, err := io.ReadFull(random, s[i:i+1]); err != nil {
				return err
			}
		}
	}
	return nil
}

func rsaEncryptPKCS1v15(random io.Reader, pub *rsa.PublicKey, msg []byte) ([]byte, error) {
	if !rsaSmallKey(pub) {
		return rsa.EncryptPKCS1v15(random, pub, msg)
	}
	k := pub.Size()
	if len(msg) > k-11 {
		return nil, rsa.ErrMessageTooLong
	}
	em := make([]byte, k)
	em[1] = 2
	ps, mm := em[2:len(em)-len(msg)-1], em[len(em)-len(msg):]
	if err := nonZeroRandomBytes(ps, random); err != nil {
		return nil, err
	}
	em[len(em)-len(msg)-1] = 0
	copy(mm, msg)
	ctpub, err := rsaPublicCT(pub)
	if err != nil {
		return nil, err
	}
	return rsact.Encrypt(ctpub, em)
}

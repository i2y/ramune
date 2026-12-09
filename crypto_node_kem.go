package ramune

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/mlkem"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"math/big"
)

func kemOperationError(message string) error {
	return cryptoErr(message, "ERR_CRYPTO_OPERATION_FAILED", "", "")
}

func kemEncapsulationFailed() error { return kemOperationError("Encapsulation failed") }
func kemDecapsulationFailed() error { return kemOperationError("Decapsulation failed") }

// HPKE's DHKEM is RFC 9180's KEM for the EC and X25519 keys OpenSSL exposes
// through crypto.encapsulate. The KEM id and hash are the suite's, and the
// output length is its Nsecret.
func hpkeLabeledExtract(h func() hash.Hash, suiteID, label string, ikm []byte) []byte {
	input := make([]byte, 0, 7+len(suiteID)+len(label)+len(ikm))
	input = append(input, "HPKE-v1"...)
	input = append(input, suiteID...)
	input = append(input, label...)
	input = append(input, ikm...)
	out, err := hkdf.Extract(h, input, nil)
	if err != nil {
		panic(err)
	}
	return out
}

func hpkeLabeledExpand(h func() hash.Hash, prk []byte, suiteID, label string, info []byte, length int) ([]byte, error) {
	prefix := make([]byte, 0, 2+7+len(suiteID)+len(label)+len(info))
	prefix = append(prefix, byte(length>>8), byte(length))
	prefix = append(prefix, "HPKE-v1"...)
	prefix = append(prefix, suiteID...)
	prefix = append(prefix, label...)
	prefix = append(prefix, info...)
	return hkdf.Expand(h, prk, string(prefix), length)
}

func hpkeDHKEMShared(id int, h func() hash.Hash, dh, enc, pkrm []byte, length int) ([]byte, error) {
	suiteID := string([]byte{'K', 'E', 'M', byte(id >> 8), byte(id)})
	context := make([]byte, 0, len(enc)+len(pkrm))
	context = append(context, enc...)
	context = append(context, pkrm...)
	prk := hpkeLabeledExtract(h, suiteID, "eae_prk", dh)
	return hpkeLabeledExpand(h, prk, suiteID, "shared_secret", context, length)
}

type kemCurveSpec struct {
	id        int
	hash      func() hash.Hash
	secretLen int
	scalarLen int
}

func kemSpecForECDHCurve(curve ecdh.Curve) (kemCurveSpec, bool) {
	switch curve {
	case ecdh.P256():
		return kemCurveSpec{0x0010, sha256.New, 32, 32}, true
	case ecdh.P384():
		return kemCurveSpec{0x0011, sha512.New384, 48, 48}, true
	case ecdh.P521():
		return kemCurveSpec{0x0012, sha512.New, 64, 66}, true
	case ecdh.X25519():
		return kemCurveSpec{0x0020, sha256.New, 32, 32}, true
	}
	return kemCurveSpec{}, false
}

func kemECDHKeysFromNodeKey(k *nodeAsymKey, needPrivate bool) (ecdh.Curve, *ecdh.PublicKey, *ecdh.PrivateKey, int, error) {
	var curve ecdh.Curve
	var scalarLen int
	switch pub := k.pub.(type) {
	case *ecdsa.PublicKey:
		curve = ellipticToECDHCurve(pub.Curve)
		if curve == nil {
			return nil, nil, nil, 0, kemEncapsulationFailed()
		}
		spec, _ := kemSpecForECDHCurve(curve)
		scalarLen = spec.scalarLen
		raw := marshalECPoint(pub.Curve, pub.X, pub.Y, false)
		ek, err := curve.NewPublicKey(raw)
		if err != nil {
			return nil, nil, nil, 0, kemEncapsulationFailed()
		}
		if !needPrivate {
			return curve, ek, nil, scalarLen, nil
		}
		priv, ok := k.priv.(*ecdsa.PrivateKey)
		if !ok || priv.D == nil {
			return nil, nil, nil, 0, kemDecapsulationFailed()
		}
		// crypto/ecdh validates the scalar as part of NewPrivateKey. The
		// fixed-width encoding is the RFC 9180 serialization too.
		scalar := make([]byte, scalarLen)
		priv.D.FillBytes(scalar)
		dk, err := curve.NewPrivateKey(scalar)
		if err != nil {
			return nil, nil, nil, 0, kemDecapsulationFailed()
		}
		return curve, ek, dk, scalarLen, nil
	case *ecdh.PublicKey:
		spec, ok := kemSpecForECDHCurve(pub.Curve())
		if !ok {
			if needPrivate {
				return nil, nil, nil, 0, kemDecapsulationFailed()
			}
			return nil, nil, nil, 0, kemEncapsulationFailed()
		}
		if !needPrivate {
			return pub.Curve(), pub, nil, spec.scalarLen, nil
		}
		priv, ok := k.priv.(*ecdh.PrivateKey)
		if !ok {
			return nil, nil, nil, 0, kemDecapsulationFailed()
		}
		return pub.Curve(), pub, priv, spec.scalarLen, nil
	}
	if needPrivate {
		return nil, nil, nil, 0, kemDecapsulationFailed()
	}
	return nil, nil, nil, 0, kemEncapsulationFailed()
}

func kemEncapsulateECDH(k *nodeAsymKey) ([]byte, []byte, error) {
	curve, recipient, _, _, err := kemECDHKeysFromNodeKey(k, false)
	if err != nil {
		return nil, nil, err
	}
	spec, ok := kemSpecForECDHCurve(curve)
	if !ok {
		return nil, nil, kemEncapsulationFailed()
	}
	ephemeral, err := curve.GenerateKey(crand.Reader)
	if err != nil {
		return nil, nil, kemEncapsulationFailed()
	}
	dh, err := ephemeral.ECDH(recipient)
	if err != nil {
		return nil, nil, kemEncapsulationFailed()
	}
	enc := ephemeral.PublicKey().Bytes()
	pkrm := recipient.Bytes()
	shared, err := hpkeDHKEMShared(spec.id, spec.hash, dh, enc, pkrm, spec.secretLen)
	if err != nil {
		return nil, nil, kemEncapsulationFailed()
	}
	return shared, enc, nil
}

func kemDecapsulateECDH(k *nodeAsymKey, ciphertext []byte) ([]byte, error) {
	curve, _, priv, _, err := kemECDHKeysFromNodeKey(k, true)
	if err != nil {
		return nil, err
	}
	spec, ok := kemSpecForECDHCurve(curve)
	if !ok {
		return nil, kemDecapsulationFailed()
	}
	ephemeral, err := curve.NewPublicKey(ciphertext)
	if err != nil {
		return nil, kemDecapsulationFailed()
	}
	dh, err := priv.ECDH(ephemeral)
	if err != nil {
		return nil, kemDecapsulationFailed()
	}
	pkrm := priv.PublicKey().Bytes()
	shared, err := hpkeDHKEMShared(spec.id, spec.hash, dh, ciphertext, pkrm, spec.secretLen)
	if err != nil {
		return nil, kemDecapsulationFailed()
	}
	return shared, nil
}

// kemEncapsulateRSA is RSASVE's generate operation (NIST SP 800-56B Rev. 2,
// 7.2.1.2) as OpenSSL's RSA KEM runs it: the secret z is uniform in
// [2, n-2], so it is never 0, 1 or n-1, the values that encrypt to
// themselves, and the ciphertext is z^e mod n, both n's length in bytes.
func kemEncapsulateRSA(pub *rsa.PublicKey) ([]byte, []byte, error) {
	if pub == nil || pub.N == nil {
		return nil, nil, kemEncapsulationFailed()
	}
	size := (pub.N.BitLen() + 7) / 8
	nMinus3 := new(big.Int).Sub(pub.N, big.NewInt(3))
	if nMinus3.Sign() <= 0 {
		return nil, nil, kemEncapsulationFailed()
	}
	zbig, err := crand.Int(crand.Reader, nMinus3)
	if err != nil {
		return nil, nil, kemEncapsulationFailed()
	}
	zbig.Add(zbig, big.NewInt(2))
	z := make([]byte, size)
	zbig.FillBytes(z)
	ct, err := rsaCryptPrimitive(pub, nil, z, false)
	if err != nil {
		return nil, nil, kemEncapsulationFailed()
	}
	return z, ct, nil
}

func kemDecapsulateRSA(priv *rsa.PrivateKey, ciphertext []byte) ([]byte, error) {
	if priv == nil || priv.N == nil {
		return nil, kemDecapsulationFailed()
	}
	size := (priv.N.BitLen() + 7) / 8
	if len(ciphertext) != size {
		return nil, kemDecapsulationFailed()
	}
	z, err := rsaCryptPrimitive(nil, priv, ciphertext, true)
	if err != nil {
		return nil, kemDecapsulationFailed()
	}
	return z, nil
}

func nodeKEMEncapsulate(k *nodeAsymKey) (any, error) {
	switch k.typ {
	case "ml-kem-768":
		pub, ok := k.pub.(*mlkem.EncapsulationKey768)
		if !ok {
			return nil, kemEncapsulationFailed()
		}
		shared, ct := pub.Encapsulate()
		return jsArray{shared, ct}, nil
	case "ml-kem-1024":
		pub, ok := k.pub.(*mlkem.EncapsulationKey1024)
		if !ok {
			return nil, kemEncapsulationFailed()
		}
		shared, ct := pub.Encapsulate()
		return jsArray{shared, ct}, nil
	case "rsa":
		pub, ok := k.pub.(*rsa.PublicKey)
		if !ok {
			return nil, kemEncapsulationFailed()
		}
		shared, ct, err := kemEncapsulateRSA(pub)
		if err != nil {
			return nil, err
		}
		return jsArray{shared, ct}, nil
	case "ec", "x25519":
		shared, ct, err := kemEncapsulateECDH(k)
		if err != nil {
			return nil, err
		}
		return jsArray{shared, ct}, nil
	}
	return nil, kemEncapsulationFailed()
}

func nodeKEMDecapsulate(k *nodeAsymKey, ciphertext []byte) (any, error) {
	switch k.typ {
	case "ml-kem-768":
		priv, ok := k.priv.(*mlkem.DecapsulationKey768)
		if !ok {
			return nil, kemDecapsulationFailed()
		}
		shared, err := priv.Decapsulate(ciphertext)
		if err != nil {
			return nil, kemDecapsulationFailed()
		}
		return shared, nil
	case "ml-kem-1024":
		priv, ok := k.priv.(*mlkem.DecapsulationKey1024)
		if !ok {
			return nil, kemDecapsulationFailed()
		}
		shared, err := priv.Decapsulate(ciphertext)
		if err != nil {
			return nil, kemDecapsulationFailed()
		}
		return shared, nil
	case "rsa":
		priv, ok := k.priv.(*rsa.PrivateKey)
		if !ok {
			return nil, kemDecapsulationFailed()
		}
		return kemDecapsulateRSA(priv, ciphertext)
	case "ec", "x25519":
		return kemDecapsulateECDH(k, ciphertext)
	}
	return nil, kemDecapsulationFailed()
}

func (m *cryptoNodeManager) cryptoKEMEncapsulateJobNative(a []any) (any, error) {
	mode := cryptoInt(a, 0)
	return m.runJob(mode, func() (any, error) {
		k, err := m.keyFromStoredArgs(a, 2, false)
		if err != nil {
			return nil, kemEncapsulationFailed()
		}
		return nodeKEMEncapsulate(k)
	})
}

func (m *cryptoNodeManager) cryptoKEMDecapsulateJobNative(a []any) (any, error) {
	mode := cryptoInt(a, 0)
	return m.runJob(mode, func() (any, error) {
		k, err := m.keyFromStoredArgs(a, 2, true)
		if err != nil {
			return nil, kemDecapsulationFailed()
		}
		return nodeKEMDecapsulate(k, cryptoBytes(a, 4))
	})
}

package ramune

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
)

// This file is the native boundary for Node's asymmetric KeyObjectHandle.
// JavaScript owns the canonical key bytes. Every operation receives the
// public SPKI DER and, for a private key, the PKCS #8 DER, parses what it
// needs, and returns bytes or scalar metadata. There is no handle table for
// keys in Go.

const (
	nodeKeyTypeSecret  = 0
	nodeKeyTypePublic  = 1
	nodeKeyTypePrivate = 2

	nodeKeyFormatPEM        = 0
	nodeKeyFormatDER        = 1
	nodeKeyFormatJWK        = 2
	nodeKeyFormatRawPublic  = 3
	nodeKeyFormatRawPrivate = 4
	nodeKeyFormatRawSeed    = 5

	nodeKeyEncodingPKCS1 = 0
	nodeKeyEncodingPKCS8 = 1
	nodeKeyEncodingSPKI  = 2
	nodeKeyEncodingSEC1  = 3
)

func nodeKeyUnsupportedError() error {
	return cryptoErr("error:1E08010C:DECODER routines::unsupported", "ERR_OSSL_UNSUPPORTED", "DECODER routines", "unsupported")
}

func keyOperationError(message string) error {
	return cryptoErr(message, "ERR_CRYPTO_OPERATION_FAILED", "", "")
}

func incompatibleKeyEncodingError() error {
	return cryptoErr("The selected key encoding is incompatible with the key type", "ERR_CRYPTO_INCOMPATIBLE_KEY_OPTIONS", "", "")
}

func optionalCryptoInt(args []any, i int, fallback int) int {
	if i >= len(args) || cryptoArg(args, i) == nil {
		return fallback
	}
	return cryptoInt(args, i)
}

func publicOnlyNodeKey(k *nodeAsymKey) *nodeAsymKey {
	out := *k
	out.priv = nil
	out.privateDER = nil
	return &out
}

// parsePrivateDER parses the private-key encodings Node accepts. PKCS #1 is
// RSA's traditional private-key form here; its public-key form is rejected by
// the caller when a private key is required.
func parsePrivateDERNodeKey(der []byte, encoding int) (*nodeAsymKey, error) {
	var k *nodeAsymKey
	var err error
	switch encoding {
	case nodeKeyEncodingPKCS1:
		var priv *rsa.PrivateKey
		priv, err = x509.ParsePKCS1PrivateKey(der)
		if err == nil {
			k, err = makeRSAKey(priv, nil)
		}
	case nodeKeyEncodingPKCS8:
		k, err = parsePKCS8NodeKey(der)
	case nodeKeyEncodingSEC1:
		var priv *ecdsa.PrivateKey
		priv, err = x509.ParseECPrivateKey(der)
		if err == nil {
			k, err = makeECKey(priv, nil)
		}
	default:
		err = errors.New("unsupported private key encoding")
	}
	if err != nil {
		if _, ok := err.(*cryptoError); ok {
			return nil, err
		}
		return nil, cryptoErr("error:06800079:asn1 encoding routines::field missing", "ERR_OSSL_ASN1_FIELD_MISSING", "asn1 encoding routines", "field missing")
	}
	if k == nil || k.priv == nil {
		return nil, nodeKeyUnsupportedError()
	}
	return k, nil
}

func parsePublicOrPrivateDERNodeKey(der []byte, encoding int) (*nodeAsymKey, error) {
	switch encoding {
	case nodeKeyEncodingSPKI:
		k, err := parseSPKINodeKey(der)
		if err == nil && k != nil {
			return publicOnlyNodeKey(k), nil
		}
	case nodeKeyEncodingPKCS1:
		if pub, err := x509.ParsePKCS1PublicKey(der); err == nil {
			k, err := makeRSAKey(nil, pub)
			if err == nil {
				return k, nil
			}
		}
		if priv, err := x509.ParsePKCS1PrivateKey(der); err == nil {
			k, err := makeRSAKey(priv, nil)
			if err == nil {
				return publicOnlyNodeKey(k), nil
			}
		}
	case nodeKeyEncodingPKCS8, nodeKeyEncodingSEC1:
		if k, err := parsePrivateDERNodeKey(der, encoding); err == nil {
			return publicOnlyNodeKey(k), nil
		}
	}
	if encoding == nodeKeyEncodingSPKI {
		if _, err := parseSPKI(der); err != nil {
			return nil, cryptoErr("Failed to read asymmetric key", "ERR_OSSL_ASN1_TOO_LONG", "asn1 encoding routines", "too long")
		}
	}
	return nil, nodeKeyUnsupportedError()
}

func parsePEMAsymmetricKey(data, pass []byte, wantPrivate bool) (*nodeAsymKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, nodeKeyUnsupportedError()
	}
	der := block.Bytes
	if block.Headers["DEK-Info"] != "" {
		var err error
		der, err = decryptLegacyPEM(block, pass)
		if err != nil {
			return nil, err
		}
	}
	var k *nodeAsymKey
	var err error
	switch block.Type {
	case "PUBLIC KEY":
		if wantPrivate {
			return nil, nodeKeyUnsupportedError()
		}
		k, err = parseSPKINodeKey(der)
	case "RSA PUBLIC KEY":
		if wantPrivate {
			return nil, nodeKeyUnsupportedError()
		}
		var pub *rsa.PublicKey
		pub, err = x509.ParsePKCS1PublicKey(der)
		if err == nil {
			k, err = makeRSAKey(nil, pub)
		}
	case "PRIVATE KEY":
		k, err = parsePrivateDERNodeKey(der, nodeKeyEncodingPKCS8)
	case "ENCRYPTED PRIVATE KEY":
		var plain []byte
		plain, err = decryptPKCS8(der, pass)
		if err != nil {
			return nil, err
		}
		if err == nil {
			k, err = parsePrivateDERNodeKey(plain, nodeKeyEncodingPKCS8)
		}
	case "RSA PRIVATE KEY":
		k, err = parsePrivateDERNodeKey(der, nodeKeyEncodingPKCS1)
	case "EC PRIVATE KEY":
		k, err = parsePrivateDERNodeKey(der, nodeKeyEncodingSEC1)
	case "DSA PRIVATE KEY":
		k, err = parseDSATraditional(der, true)
	default:
		return nil, nodeKeyUnsupportedError()
	}
	if err != nil || k == nil {
		return nil, nodeKeyUnsupportedError()
	}
	if wantPrivate {
		if k.priv == nil {
			return nil, nodeKeyUnsupportedError()
		}
		return k, nil
	}
	return publicOnlyNodeKey(k), nil
}

func parseInputNodeKey(data []byte, format, encoding int, rawType, namedCurve string, pass []byte, wantPrivate bool) (*nodeAsymKey, error) {
	var k *nodeAsymKey
	var err error
	switch format {
	case nodeKeyFormatJWK:
		k, err = parseJWKNodeKeyV2(data, wantPrivate)
	case nodeKeyFormatRawPublic:
		k, err = makeRawPublicNodeKey(rawType, namedCurve, data)
	case nodeKeyFormatRawPrivate:
		k, err = makeRawPrivateNodeKey(rawType, namedCurve, data, false)
	case nodeKeyFormatRawSeed:
		k, err = makeRawPrivateNodeKey(rawType, namedCurve, data, true)
	case nodeKeyFormatDER:
		if wantPrivate {
			input := data
			if encoding == nodeKeyEncodingPKCS8 {
				var epki encryptedPrivateKeyInfo
				if _, e := asn1.Unmarshal(data, &epki); e == nil && epki.Algo.Algorithm.Equal(oidPBES2) {
					input, err = decryptPKCS8(data, pass)
					if err != nil {
						return nil, err
					}
				}
			}
			k, err = parsePrivateDERNodeKey(input, encoding)
		} else {
			k, err = parsePublicOrPrivateDERNodeKey(data, encoding)
		}
	default:
		k, err = parsePEMAsymmetricKey(data, pass, wantPrivate)
	}
	if err != nil {
		if _, ok := err.(*cryptoError); ok {
			return nil, err
		}
		// No raw Go error text (asn1, x509, ...) may reach JavaScript.
		switch format {
		case nodeKeyFormatDER:
			return nil, cryptoErr("error:06800079:asn1 encoding routines::field missing", "ERR_OSSL_ASN1_FIELD_MISSING", "asn1 encoding routines", "field missing")
		case nodeKeyFormatJWK:
			return nil, cryptoErr("Invalid JWK", "ERR_CRYPTO_INVALID_JWK", "", "")
		default:
			return nil, nodeKeyUnsupportedError()
		}
	}
	if wantPrivate {
		if k.priv == nil {
			return nil, cryptoErr("JWK does not contain private key material", "ERR_CRYPTO_INVALID_JWK", "", "")
		}
		return k, nil
	}
	return publicOnlyNodeKey(k), nil
}

// cryptoKeyImportNative parses one asymmetric key input and returns the
// canonical representation JavaScript stores: the actual key type, the
// asymmetric type name, public SPKI DER and private PKCS #8 DER.
func cryptoKeyImportNative(args []any) (any, error) {
	keyType := cryptoInt(args, 0)
	data := cryptoBytes(args, 1)
	format := optionalCryptoInt(args, 2, nodeKeyFormatPEM)
	encoding := optionalCryptoInt(args, 3, -1)
	rawType := cryptoString(args, 3)
	pass := cryptoBytes(args, 4)
	namedCurve := cryptoString(args, 5)
	wantPrivate := keyType == nodeKeyTypePrivate
	k, err := parseInputNodeKey(data, format, encoding, rawType, namedCurve, pass, wantPrivate)
	if err != nil {
		return cryptoBad(err), nil
	}
	actual := nodeKeyTypePublic
	if k.priv != nil {
		actual = nodeKeyTypePrivate
	}
	if keyType == nodeKeyTypePublic {
		k = publicOnlyNodeKey(k)
		actual = nodeKeyTypePublic
	}
	return cryptoOK(jsArray{float64(actual), k.typ, k.publicDER, k.privateDER}), nil
}

func (m *cryptoNodeManager) storedNodeKey(args []any, offset int, needPrivate bool) (*nodeAsymKey, error) {
	publicDER := cryptoBytes(args, offset+1)
	privateDER := cryptoBytes(args, offset+2)
	return m.keyCache.key(publicDER, privateDER, needPrivate)
}

func (m *cryptoNodeManager) cryptoKeyExportNative(args []any) (any, error) {
	private := cryptoBool(args, 0)
	k, err := m.storedNodeKey(args, 1, private)
	if err != nil {
		return cryptoBad(err), nil
	}
	format := optionalCryptoInt(args, 4, nodeKeyFormatPEM)
	encoding := optionalCryptoInt(args, 5, -1)
	if encoding < 0 {
		if private {
			encoding = nodeKeyEncodingPKCS8
		} else {
			encoding = nodeKeyEncodingSPKI
		}
	}
	pass := cryptoBytes(args, 7)
	out, err := exportNodeKey(k, private, format, encoding, cryptoString(args, 6), pass)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func (m *cryptoNodeManager) cryptoKeyDetailsNative(args []any) (any, error) {
	k, err := m.storedNodeKey(args, 0, len(cryptoBytes(args, 2)) != 0)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(nodeKeyDetails(k)), nil
}

func cryptoKeyEqualsNative(args []any) (any, error) {
	typ1, typ2 := cryptoString(args, 0), cryptoString(args, 4)
	if typ1 != typ2 {
		return cryptoOK(false), nil
	}
	private := len(cryptoBytes(args, 2)) != 0 || len(cryptoBytes(args, 6)) != 0
	var aDER, bDER []byte
	if private {
		aDER, bDER = cryptoBytes(args, 2), cryptoBytes(args, 6)
	} else {
		aDER, bDER = cryptoBytes(args, 1), cryptoBytes(args, 5)
	}
	return cryptoOK(len(aDER) == len(bDER) && subtle.ConstantTimeCompare(aDER, bDER) == 1), nil
}

func ecPointBytes(curve elliptic.Curve, x, y *big.Int, form int) []byte {
	size := (curve.Params().BitSize + 7) / 8
	xb := fixedBytes(x, size)
	yb := fixedBytes(y, size)
	switch form {
	case 2: // compressed
		out := make([]byte, 1+size)
		out[0] = 2
		if y.Bit(0) != 0 {
			out[0] = 3
		}
		copy(out[1:], xb)
		return out
	case 6: // hybrid
		out := make([]byte, 1+2*size)
		out[0] = 6
		if y.Bit(0) != 0 {
			out[0] = 7
		}
		copy(out[1:], xb)
		copy(out[1+size:], yb)
		return out
	default: // uncompressed
		out := make([]byte, 1+2*size)
		out[0] = 4
		copy(out[1:], xb)
		copy(out[1+size:], yb)
		return out
	}
}

func nodeRawPublic(k *nodeAsymKey, form int) ([]byte, error) {
	switch k.typ {
	case "ec":
		var pub *ecdsa.PublicKey
		if k.pub != nil {
			pub = k.pub.(*ecdsa.PublicKey)
		} else {
			pub = &k.priv.(*ecdsa.PrivateKey).PublicKey
		}
		return ecPointBytes(pub.Curve, pub.X, pub.Y, form), nil
	case "ed25519":
		if pub, ok := k.pub.(ed25519.PublicKey); ok {
			return append([]byte(nil), pub...), nil
		}
	case "x25519":
		if pub, ok := k.pub.(*ecdh.PublicKey); ok {
			return append([]byte(nil), pub.Bytes()...), nil
		}
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87":
		if pub, ok := k.pub.(*mldsa.PublicKey); ok {
			return pub.Bytes(), nil
		}
	case "ml-kem-768":
		if pub, ok := k.pub.(*mlkem.EncapsulationKey768); ok {
			return pub.Bytes(), nil
		}
	case "ml-kem-1024":
		if pub, ok := k.pub.(*mlkem.EncapsulationKey1024); ok {
			return pub.Bytes(), nil
		}
	}
	return nil, incompatibleKeyEncodingError()
}

func nodeRawPrivate(k *nodeAsymKey) ([]byte, error) {
	if k.priv == nil {
		return nil, incompatibleKeyEncodingError()
	}
	switch k.typ {
	case "ec":
		priv := k.priv.(*ecdsa.PrivateKey)
		size := (priv.Curve.Params().BitSize + 7) / 8
		return fixedBytes(priv.D, size), nil
	case "ed25519":
		return append([]byte(nil), k.priv.(ed25519.PrivateKey).Seed()...), nil
	case "x25519":
		return append([]byte(nil), k.priv.(*ecdh.PrivateKey).Bytes()...), nil
	}
	return nil, incompatibleKeyEncodingError()
}

func nodeRawSeed(k *nodeAsymKey) ([]byte, error) {
	if k.priv == nil {
		return nil, incompatibleKeyEncodingError()
	}
	switch k.typ {
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87":
		return append([]byte(nil), k.priv.(*mldsa.PrivateKey).Bytes()...), nil
	case "ml-kem-768":
		return append([]byte(nil), k.priv.(*mlkem.DecapsulationKey768).Bytes()...), nil
	case "ml-kem-1024":
		return append([]byte(nil), k.priv.(*mlkem.DecapsulationKey1024).Bytes()...), nil
	}
	return nil, incompatibleKeyEncodingError()
}

func (m *cryptoNodeManager) cryptoKeyRawNative(args []any) (any, error) {
	kind := cryptoString(args, 0)
	needPrivate := kind != "public"
	k, err := m.storedNodeKey(args, 1, needPrivate)
	if err != nil {
		return cryptoBad(err), nil
	}
	var out []byte
	switch kind {
	case "public":
		out, err = nodeRawPublic(k, optionalCryptoInt(args, 4, 4))
	case "private":
		out, err = nodeRawPrivate(k)
	case "seed":
		out, err = nodeRawSeed(k)
	default:
		err = incompatibleKeyEncodingError()
	}
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(out), nil
}

func b64urlRaw(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func rsaJWKMap(priv *rsa.PrivateKey, publicOnly bool) map[string]any {
	pub := &priv.PublicKey
	j := map[string]any{
		"kty": "RSA",
		"n":   b64urlRaw(pub.N.Bytes()),
		"e":   b64urlRaw(big.NewInt(int64(pub.E)).Bytes()),
	}
	if publicOnly {
		return j
	}
	priv.Precompute()
	j["d"] = b64urlRaw(priv.D.Bytes())
	if len(priv.Primes) >= 2 {
		j["p"] = b64urlRaw(priv.Primes[0].Bytes())
		j["q"] = b64urlRaw(priv.Primes[1].Bytes())
		j["dp"] = b64urlRaw(priv.Precomputed.Dp.Bytes())
		j["dq"] = b64urlRaw(priv.Precomputed.Dq.Bytes())
		j["qi"] = b64urlRaw(priv.Precomputed.Qinv.Bytes())
	}
	return j
}

func ecJWKMap(k *nodeAsymKey, publicOnly bool) (map[string]any, error) {
	var pub *ecdsa.PublicKey
	var d *big.Int
	if k.pub != nil {
		pub = k.pub.(*ecdsa.PublicKey)
	} else {
		priv := k.priv.(*ecdsa.PrivateKey)
		pub = &priv.PublicKey
		d = priv.D
	}
	if k.priv != nil {
		d = k.priv.(*ecdsa.PrivateKey).D
	}
	size := (pub.Curve.Params().BitSize + 7) / 8
	j := map[string]any{
		"kty": "EC",
		"x":   b64urlRaw(fixedBytes(pub.X, size)),
		"y":   b64urlRaw(fixedBytes(pub.Y, size)),
		"crv": curveName(pub.Curve),
	}
	if !publicOnly && d != nil {
		j["d"] = b64urlRaw(fixedBytes(d, size))
	}
	return j, nil
}

func nodeKeyRawMaterial(k *nodeAsymKey) (pub, priv, seed []byte) {
	pub, _ = nodeRawPublic(k, 4)
	priv, _ = nodeRawPrivate(k)
	seed, _ = nodeRawSeed(k)
	if seed != nil {
		priv = seed
	}
	return pub, priv, seed
}

func exportNodeJWK(k *nodeAsymKey, publicOnly bool) (map[string]any, error) {
	switch k.typ {
	case "rsa":
		var priv *rsa.PrivateKey
		if k.priv != nil {
			priv = k.priv.(*rsa.PrivateKey)
		} else {
			pub := k.pub.(*rsa.PublicKey)
			priv = &rsa.PrivateKey{PublicKey: *pub}
		}
		return rsaJWKMap(priv, publicOnly), nil
	case "ec":
		return ecJWKMap(k, publicOnly)
	case "ed25519", "x25519":
		pub, priv, _ := nodeKeyRawMaterial(k)
		name := "Ed25519"
		if k.typ == "x25519" {
			name = "X25519"
		}
		j := map[string]any{"kty": "OKP", "crv": name, "x": b64urlRaw(pub)}
		if !publicOnly && len(priv) != 0 {
			j["d"] = b64urlRaw(priv)
		}
		return j, nil
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87", "ml-kem-768", "ml-kem-1024":
		pub, _, seed := nodeKeyRawMaterial(k)
		alg := strings.ToUpper(k.typ)
		j := map[string]any{"kty": "AKP", "alg": alg, "pub": b64urlRaw(pub)}
		if !publicOnly && len(seed) != 0 {
			j["priv"] = b64urlRaw(seed)
		}
		return j, nil
	}
	return nil, cryptoErr("Unsupported JWK Key Type.", "ERR_CRYPTO_JWK_UNSUPPORTED_KEY_TYPE", "", "")
}

func (m *cryptoNodeManager) cryptoKeyExportJWKNative(args []any) (any, error) {
	private := len(cryptoBytes(args, 2)) != 0
	k, err := m.storedNodeKey(args, 0, private)
	if err != nil {
		return cryptoBad(err), nil
	}
	jwk, err := exportNodeJWK(k, !private)
	if err != nil {
		return cryptoBad(err), nil
	}
	return cryptoOK(jwk), nil
}

func decodeJWKString(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return b, err == nil
}

func invalidJWK(message string) error {
	return cryptoErr(message, "ERR_CRYPTO_INVALID_JWK", "", "")
}

func jwkStringField(j map[string]any, name string) string {
	s, _ := j[name].(string)
	return s
}

func parseJWKRSA(j map[string]any, wantPrivate bool) (*nodeAsymKey, error) {
	nb, okn := decodeJWKString(jwkStringField(j, "n"))
	eb, oke := decodeJWKString(jwkStringField(j, "e"))
	if !okn || !oke || len(nb) == 0 || len(eb) == 0 {
		return nil, invalidJWK("Invalid JWK RSA key")
	}
	e64 := new(big.Int).SetBytes(eb).Int64()
	if e64 <= 0 || e64 > int64(^uint32(0)>>1) {
		return nil, invalidJWK("Invalid JWK RSA key")
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(e64)}
	if !wantPrivate && jwkStringField(j, "d") == "" {
		return makeRSAKey(nil, pub)
	}
	db, okd := decodeJWKString(jwkStringField(j, "d"))
	if !okd || len(db) == 0 {
		if wantPrivate {
			return nil, invalidJWK("JWK does not contain private key material")
		}
		return makeRSAKey(nil, pub)
	}
	pb, okp := decodeJWKString(jwkStringField(j, "p"))
	qb, okq := decodeJWKString(jwkStringField(j, "q"))
	if !okp || !okq || len(pb) == 0 || len(qb) == 0 {
		return nil, invalidJWK("Invalid JWK RSA key")
	}
	priv := &rsa.PrivateKey{PublicKey: *pub, D: new(big.Int).SetBytes(db), Primes: []*big.Int{new(big.Int).SetBytes(pb), new(big.Int).SetBytes(qb)}}
	if err := priv.Validate(); err != nil {
		return nil, invalidJWK("Invalid JWK RSA key")
	}
	priv.Precompute()
	return makeRSAKey(priv, nil)
}

func parseJWKEC(j map[string]any, wantPrivate bool) (*nodeAsymKey, error) {
	curve, _, _, err := curveForName(jwkStringField(j, "crv"))
	if err != nil {
		if ce, ok := err.(*cryptoError); ok && ce.code == "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM" {
			return nil, err
		}
		return nil, cryptoErr("Invalid EC curve name", "ERR_CRYPTO_INVALID_CURVE", "", "")
	}
	xb, okx := decodeJWKString(jwkStringField(j, "x"))
	yb, oky := decodeJWKString(jwkStringField(j, "y"))
	if !okx || !oky {
		return nil, invalidJWK("Invalid JWK EC key")
	}
	pub := &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(xb), Y: new(big.Int).SetBytes(yb)}
	if !curve.IsOnCurve(pub.X, pub.Y) {
		return nil, invalidJWK("Invalid JWK EC key")
	}
	ds := jwkStringField(j, "d")
	if ds == "" {
		if wantPrivate {
			return nil, invalidJWK("JWK does not contain private key material")
		}
		return makeECKey(nil, pub)
	}
	db, okd := decodeJWKString(ds)
	if !okd || len(db) == 0 {
		return nil, invalidJWK("Invalid JWK EC key")
	}
	priv, err := ecdsa.ParseRawPrivateKey(curve, db)
	if err != nil {
		return nil, invalidJWK("Invalid JWK EC key")
	}
	if priv.X.Cmp(pub.X) != 0 || priv.Y.Cmp(pub.Y) != 0 {
		return nil, invalidJWK("Invalid JWK EC key")
	}
	return makeECKey(priv, nil)
}

func parseJWKOKP(j map[string]any, wantPrivate bool) (*nodeAsymKey, error) {
	crv := jwkStringField(j, "crv")
	wantLen := 32
	switch crv {
	case "Ed25519", "X25519":
	case "Ed448":
		wantLen = 57
	case "X448":
		wantLen = 56
	default:
		return nil, invalidJWK("Invalid JWK OKP key")
	}
	xb, okx := decodeJWKString(jwkStringField(j, "x"))
	if !okx || len(xb) != wantLen {
		return nil, invalidJWK("Invalid JWK OKP key")
	}
	if crv == "Ed448" || crv == "X448" {
		return nil, unsupportedKeyFeature("curve " + crv)
	}
	typ := strings.ToLower(crv)
	ds := jwkStringField(j, "d")
	if ds == "" {
		if wantPrivate {
			return nil, invalidJWK("JWK does not contain private key material")
		}
		return makeRawPublicNodeKey(typ, "", xb)
	}
	db, okd := decodeJWKString(ds)
	if !okd || len(db) != 32 {
		return nil, invalidJWK("Invalid JWK OKP key")
	}
	k, err := makeRawPrivateNodeKey(typ, "", db, true)
	if err != nil {
		return nil, invalidJWK("Invalid JWK OKP key")
	}
	pub, _ := nodeRawPublic(k, 4)
	if !bytes.Equal(pub, xb) {
		return nil, invalidJWK("Invalid JWK OKP key")
	}
	return k, nil
}

func parseJWKAKP(j map[string]any, wantPrivate bool) (*nodeAsymKey, error) {
	alg := strings.ToLower(jwkStringField(j, "alg"))
	if alg != "ml-dsa-44" && alg != "ml-dsa-65" && alg != "ml-dsa-87" && alg != "ml-kem-768" && alg != "ml-kem-1024" {
		return nil, invalidJWK("Unsupported JWK AKP \"alg\"")
	}
	pubraw, okp := decodeJWKString(jwkStringField(j, "pub"))
	if !okp || len(pubraw) == 0 {
		return nil, invalidJWK("Invalid JWK AKP key")
	}
	seedtext := jwkStringField(j, "priv")
	if seedtext == "" {
		if wantPrivate {
			return nil, invalidJWK("JWK does not contain private key material")
		}
		return makeRawPublicNodeKey(alg, "", pubraw)
	}
	seed, oks := decodeJWKString(seedtext)
	if !oks || len(seed) == 0 {
		return nil, invalidJWK("Invalid JWK AKP key")
	}
	k, err := makeRawPrivateNodeKey(alg, "", seed, true)
	if err != nil {
		return nil, invalidJWK("Invalid JWK AKP key")
	}
	pub, _ := nodeRawPublic(k, 4)
	if !bytes.Equal(pub, pubraw) {
		return nil, invalidJWK("Invalid JWK AKP key")
	}
	return k, nil
}

func parseJWKNodeKeyV2(data []byte, wantPrivate bool) (*nodeAsymKey, error) {
	var j map[string]any
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, invalidJWK("Invalid JWK")
	}
	kty := jwkStringField(j, "kty")
	switch kty {
	case "RSA":
		return parseJWKRSA(j, wantPrivate)
	case "EC":
		return parseJWKEC(j, wantPrivate)
	case "OKP":
		return parseJWKOKP(j, wantPrivate)
	case "AKP":
		return parseJWKAKP(j, wantPrivate)
	}
	if kty == "" {
		return nil, invalidJWK("Invalid JWK format")
	}
	return nil, invalidJWK(kty + " is not a supported JWK key type")
}

// Public derivation for a KeyObjectHandle initialized from another handle is
// implemented in JavaScript by copying the canonical public DER. This native
// helper is used when code asks for the public half through a key operation.
func (m *cryptoNodeManager) cryptoKeyPublicNative(args []any) (any, error) {
	k, err := m.storedNodeKey(args, 0, true)
	if err != nil {
		return cryptoBad(err), nil
	}
	k = publicOnlyNodeKey(k)
	return cryptoOK(jsArray{float64(nodeKeyTypePublic), k.typ, k.publicDER, nil}), nil
}

// The helpers below implement RSA-PSS algorithm parameters. Go's x509 does
// not know the rsa-pss algorithm OID, so the canonical SPKI/PKCS #8 wrappers
// are assembled here while the RSA key itself remains x509's PKCS #1 form.
var (
	oidMGF1       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 8}
	oidSHA1       = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA224     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 4}
	oidSHA256     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
	oidSHA512_224 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 5}
	oidSHA512_256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 6}
)

func digestOIDForPSS(name string) asn1.ObjectIdentifier {
	switch canonicalDigestName(name) {
	case "sha1":
		return oidSHA1
	case "sha224":
		return oidSHA224
	case "sha256":
		return oidSHA256
	case "sha384":
		return oidSHA384
	case "sha512":
		return oidSHA512
	case "sha512-224":
		return oidSHA512_224
	case "sha512-256":
		return oidSHA512_256
	}
	return nil
}

func digestNameForPSSOID(oid asn1.ObjectIdentifier) string {
	switch {
	case oid.Equal(oidSHA1):
		return "sha1"
	case oid.Equal(oidSHA224):
		return "sha224"
	case oid.Equal(oidSHA256):
		return "sha256"
	case oid.Equal(oidSHA384):
		return "sha384"
	case oid.Equal(oidSHA512):
		return "sha512"
	case oid.Equal(oidSHA512_224):
		return "sha512-224"
	case oid.Equal(oidSHA512_256):
		return "sha512-256"
	}
	return ""
}

func derLength(n int) []byte {
	if n < 128 {
		return []byte{byte(n)}
	}
	if n < 256 {
		return []byte{0x81, byte(n)}
	}
	return []byte{0x82, byte(n >> 8), byte(n)}
}

func derWrap(tag byte, content []byte) []byte {
	out := []byte{tag}
	out = append(out, derLength(len(content))...)
	out = append(out, content...)
	return out
}

func marshalPSSAlgorithmParameters(hashName, mgfName string, saltLength int) ([]byte, error) {
	hashOID := digestOIDForPSS(hashName)
	mgfOID := digestOIDForPSS(mgfName)
	if hashOID == nil || mgfOID == nil {
		return nil, cryptoErr("Invalid digest: "+hashName, "ERR_CRYPTO_INVALID_DIGEST", "", "")
	}
	hashAI, _ := asn1.Marshal(pkix.AlgorithmIdentifier{Algorithm: hashOID, Parameters: asn1.NullRawValue})
	mgfHashAI, _ := asn1.Marshal(pkix.AlgorithmIdentifier{Algorithm: mgfOID, Parameters: asn1.NullRawValue})
	mgfAI, _ := asn1.Marshal(pkix.AlgorithmIdentifier{Algorithm: oidMGF1, Parameters: asn1.RawValue{FullBytes: mgfHashAI}})
	saltDER, _ := asn1.Marshal(saltLength)
	trailerDER, _ := asn1.Marshal(1)
	content := derWrap(0xa0, hashAI)
	content = append(content, derWrap(0xa1, mgfAI)...)
	content = append(content, derWrap(0xa2, saltDER)...)
	content = append(content, derWrap(0xa3, trailerDER)...)
	return derWrap(0x30, content), nil
}

func marshalPSSSPKI(pub *rsa.PublicKey, paramsDER []byte) ([]byte, error) {
	pkcs1 := x509.MarshalPKCS1PublicKey(pub)
	algo := pkix.AlgorithmIdentifier{Algorithm: oidRSAPSS}
	if len(paramsDER) != 0 {
		algo.Parameters = asn1.RawValue{FullBytes: paramsDER}
	}
	return asn1.Marshal(pkixPublicKey{Algo: algo, PublicKey: asn1.BitString{Bytes: pkcs1, BitLength: len(pkcs1) * 8}})
}

func marshalPSSPKCS8(priv *rsa.PrivateKey, paramsDER []byte) ([]byte, error) {
	pkcs1 := x509.MarshalPKCS1PrivateKey(priv)
	algo := pkix.AlgorithmIdentifier{Algorithm: oidRSAPSS}
	if len(paramsDER) != 0 {
		algo.Parameters = asn1.RawValue{FullBytes: paramsDER}
	}
	return asn1.Marshal(pkcs8Key{Version: 0, Algo: algo, PrivateKey: pkcs1})
}

func makeRSAPSSKey(priv *rsa.PrivateKey, pub *rsa.PublicKey, paramsDER []byte) (*nodeAsymKey, error) {
	if priv != nil {
		pub = &priv.PublicKey
	}
	if pub == nil {
		return nil, keyErr("missing RSA key")
	}
	k := &nodeAsymKey{typ: "rsa-pss", pub: pub, pssParamsDER: append([]byte(nil), paramsDER...)}
	if priv != nil {
		k.priv = priv
	}
	parsePSSParams(paramsDER, k)
	var err error
	k.publicDER, err = marshalPSSSPKI(pub, paramsDER)
	if err != nil {
		return nil, err
	}
	if priv != nil {
		k.privateDER, err = marshalPSSPKCS8(priv, paramsDER)
	}
	return k, err
}

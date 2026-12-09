package ramune

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/dsa"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"

	"crypto/sha1"
	"golang.org/x/crypto/pbkdf2"
	"hash"
)

// Node's asymmetric keys are kept in JavaScript as DER. This file parses and
// writes the forms Node exposes; operations parse the DER again when they use
// it, so there is no per-key Go object whose lifetime has to be managed.

type nodeKeyJSON struct {
	Kind       string `json:"kind"`
	Data       string `json:"data"`
	Encoding   int    `json:"encoding"`
	KeyType    string `json:"keyType"`
	NamedCurve string `json:"namedCurve"`
	Passphrase string `json:"passphrase"`
}

type nodeAsymKey struct {
	typ          string
	publicDER    []byte
	privateDER   []byte
	pub          any
	priv         any
	pssSalt      int
	pssHash      string
	pssMGF1      string
	pssParamsDER []byte
}

func keyErr(msg string) error { return errors.New(msg) }
func unsupportedKeyFeature(what string) error {
	return cryptoErr(what+" is not supported by the platform", "ERR_FEATURE_UNAVAILABLE_ON_PLATFORM", "", "")
}

func b64d(s string) []byte { b, _ := base64.StdEncoding.DecodeString(s); return b }
func b64e(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

var (
	oidRSAEncryption = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidRSAPSS        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 10}
	oidECPublicKey   = asn1.ObjectIdentifier{1, 2, 840, 10045, 2, 1}
	oidDSA           = asn1.ObjectIdentifier{1, 2, 840, 10040, 4, 1}
	oidDH            = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 3, 1}
	oidEd25519       = asn1.ObjectIdentifier{1, 3, 101, 112}
	oidX25519        = asn1.ObjectIdentifier{1, 3, 101, 110}
	oidMLDSA44       = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 17}
	oidMLDSA65       = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 18}
	oidMLDSA87       = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 19}
	oidMLKEM768      = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 4, 2}
	oidMLKEM1024     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 4, 3}
	oidP224          = asn1.ObjectIdentifier{1, 3, 132, 0, 33}
	oidP256          = asn1.ObjectIdentifier{1, 2, 840, 10045, 3, 1, 7}
	oidP384          = asn1.ObjectIdentifier{1, 3, 132, 0, 34}
	oidP521          = asn1.ObjectIdentifier{1, 3, 132, 0, 35}
)

type pkixPublicKey struct {
	Algo      pkix.AlgorithmIdentifier
	PublicKey asn1.BitString
}
type pkcs8Key struct {
	Version    int
	Algo       pkix.AlgorithmIdentifier
	PrivateKey []byte
}

func pemDecodeAny(data []byte) (*pem.Block, error) {
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, nodeKeyUnsupportedError()
	}
	return b, nil
}

func curveForName(name string) (elliptic.Curve, asn1.ObjectIdentifier, string, error) {
	// OpenSSL's accepted aliases are case-sensitive. P-256 is an alias of
	// prime256v1; secp256r1 is not accepted as an input name by Node.
	switch name {
	case "P-224", "secp224r1":
		return elliptic.P224(), oidP224, "P-224", nil
	case "P-256", "prime256v1":
		return elliptic.P256(), oidP256, "P-256", nil
	case "P-384", "secp384r1":
		return elliptic.P384(), oidP384, "P-384", nil
	case "P-521", "secp521r1":
		return elliptic.P521(), oidP521, "P-521", nil
	case "secp256k1", "SM2", "brainpoolP160r1", "brainpoolP160t1",
		"brainpoolP192r1", "brainpoolP192t1", "brainpoolP224r1", "brainpoolP224t1",
		"brainpoolP256r1", "brainpoolP256t1", "brainpoolP320r1", "brainpoolP320t1",
		"brainpoolP384r1", "brainpoolP384t1", "brainpoolP512r1", "brainpoolP512t1":
		return nil, nil, "", unsupportedKeyFeature("curve " + name)
	}
	return nil, nil, "", cryptoErr("Invalid EC curve name", "ERR_CRYPTO_INVALID_CURVE", "", "")
}

func curveName(curve elliptic.Curve) string {
	switch curve {
	case elliptic.P224():
		return "P-224"
	case elliptic.P256():
		return "P-256"
	case elliptic.P384():
		return "P-384"
	case elliptic.P521():
		return "P-521"
	}
	return ""
}

func nodeCurveDetailsName(curve elliptic.Curve) string {
	switch curve {
	case elliptic.P224():
		return "secp224r1"
	case elliptic.P256():
		return "prime256v1"
	case elliptic.P384():
		return "secp384r1"
	case elliptic.P521():
		return "secp521r1"
	}
	return ""
}

func marshalSPKI(oid asn1.ObjectIdentifier, params any, keyDER []byte) ([]byte, error) {
	ai := pkix.AlgorithmIdentifier{Algorithm: oid}
	if params != nil {
		b, err := asn1.Marshal(params)
		if err != nil {
			return nil, err
		}
		ai.Parameters = asn1.RawValue{FullBytes: b}
	}
	return asn1.Marshal(pkixPublicKey{Algo: ai, PublicKey: asn1.BitString{Bytes: keyDER, BitLength: len(keyDER) * 8}})
}

func marshalPKCS8(oid asn1.ObjectIdentifier, params any, keyDER []byte) ([]byte, error) {
	ai := pkix.AlgorithmIdentifier{Algorithm: oid}
	if params != nil {
		b, err := asn1.Marshal(params)
		if err != nil {
			return nil, err
		}
		ai.Parameters = asn1.RawValue{FullBytes: b}
	}
	return asn1.Marshal(pkcs8Key{Version: 0, Algo: ai, PrivateKey: keyDER})
}

func parseSPKI(der []byte) (pkixPublicKey, error) {
	var spki pkixPublicKey
	_, err := asn1.Unmarshal(der, &spki)
	return spki, err
}
func parsePKCS8DER(der []byte) (pkcs8Key, error) {
	var p8 pkcs8Key
	_, err := asn1.Unmarshal(der, &p8)
	return p8, err
}

func parseNodeKeyJSON(text string, wantPrivate bool) (*nodeAsymKey, error) {
	var in nodeKeyJSON
	if err := json.Unmarshal([]byte(text), &in); err != nil {
		return nil, err
	}
	data := b64d(in.Data)
	pass := b64d(in.Passphrase)
	sanitize := func(k *nodeAsymKey, err error, pemInput bool) (*nodeAsymKey, error) {
		if err == nil {
			return k, nil
		}
		if _, ok := err.(*cryptoError); ok {
			return nil, err
		}
		if pemInput {
			return nil, nodeKeyUnsupportedError()
		}
		return nil, cryptoErr("error:06800079:asn1 encoding routines::field missing", "ERR_OSSL_ASN1_FIELD_MISSING", "asn1 encoding routines", "field missing")
	}
	switch in.Kind {
	case "pem":
		k, err := parsePEMNodeKey(data, pass, wantPrivate)
		return sanitize(k, err, true)
	case "der":
		k, err := parseDERNodeKey(data, in.Encoding, wantPrivate)
		return sanitize(k, err, false)
	case "jwk":
		return parseJWKNodeKey(data, wantPrivate)
	case "raw-public":
		return makeRawPublicNodeKey(in.KeyType, in.NamedCurve, data)
	case "raw-private", "raw-seed":
		return makeRawPrivateNodeKey(in.KeyType, in.NamedCurve, data, in.Kind == "raw-seed")
	}
	return nil, keyErr("invalid key format")
}

func parsePEMNodeKey(data, pass []byte, wantPrivate bool) (*nodeAsymKey, error) {
	b, err := pemDecodeAny(data)
	if err != nil {
		return nil, err
	}
	der := b.Bytes
	legacy := len(b.Headers) != 0
	if legacy {
		der, err = decryptLegacyPEM(b, pass)
		if err != nil {
			return nil, err
		}
	}
	switch b.Type {
	case "PUBLIC KEY":
		return parseDERNodeKey(der, 2, false)
	case "RSA PUBLIC KEY":
		return parseDERNodeKey(der, 0, false)
	case "PRIVATE KEY":
		return parseDERNodeKey(der, 1, true)
	case "ENCRYPTED PRIVATE KEY":
		plain, err := decryptPKCS8(der, pass)
		if err != nil {
			return nil, err
		}
		return parseDERNodeKey(plain, 1, true)
	case "RSA PRIVATE KEY":
		if wantPrivate {
			return parseDERNodeKey(der, 0, true)
		}
		return parseDERNodeKey(der, 0, false)
	case "EC PRIVATE KEY":
		return parseDERNodeKey(der, 3, true)
	case "DSA PRIVATE KEY":
		return parseDSATraditional(der, true)
	}
	return nil, nodeKeyUnsupportedError()
}

func parseDERNodeKey(der []byte, enc int, wantPrivate bool) (*nodeAsymKey, error) {
	if wantPrivate {
		switch enc {
		case 0:
			k, err := x509.ParsePKCS1PrivateKey(der)
			if err != nil {
				return nil, err
			}
			return makeRSAKey(k, nil)
		case 1:
			return parsePKCS8NodeKey(der)
		case 3:
			k, err := x509.ParseECPrivateKey(der)
			if err != nil {
				return nil, err
			}
			return makeECKey(k, nil)
		}
		return nil, keyErr("unsupported DER private key encoding")
	}
	if enc == 0 {
		k, err := x509.ParsePKCS1PublicKey(der)
		if err != nil {
			return nil, err
		}
		return makeRSAKey(nil, k)
	}
	return parseSPKINodeKey(der)
}

func parsePKCS8NodeKey(der []byte) (*nodeAsymKey, error) {
	p8, err := parsePKCS8DER(der)
	if err != nil {
		return nil, err
	}
	oid := p8.Algo.Algorithm
	switch {
	case oid.Equal(oidRSAEncryption):
		k, err := x509.ParsePKCS1PrivateKey(p8.PrivateKey)
		if err != nil {
			return nil, err
		}
		return makeRSAKey(k, nil)
	case oid.Equal(oidRSAPSS):
		k, err := x509.ParsePKCS1PrivateKey(p8.PrivateKey)
		if err != nil {
			return nil, err
		}
		return makeRSAPSSKey(k, nil, p8.Algo.Parameters.FullBytes)
	case oid.Equal(oidECPublicKey):
		// x509's parser handles the EC parameters and validates the point.
		k0, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, err
		}
		k, ok := k0.(*ecdsa.PrivateKey)
		if !ok {
			return nil, keyErr("invalid EC private key")
		}
		return makeECKey(k, nil)
	case oid.Equal(oidEd25519), oid.Equal(oidX25519), oid.Equal(oidMLDSA44), oid.Equal(oidMLDSA65), oid.Equal(oidMLDSA87):
		k, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, err
		}
		return makeSimplePrivateKey(k, oid)
	case oid.Equal(oidDSA):
		return parseDSAPKCS8(p8)
	case oid.Equal(oidDH):
		return parseDHPKCS8(p8)
	case oid.Equal(oidMLKEM768), oid.Equal(oidMLKEM1024):
		return makeMLKEMPrivate(oid, mlkemPKCS8Seed(p8.PrivateKey))
	}
	return nil, keyErr("unsupported private key algorithm")
}

func parseSPKINodeKey(der []byte) (*nodeAsymKey, error) {
	spki, err := parseSPKI(der)
	if err != nil {
		return nil, err
	}
	oid := spki.Algo.Algorithm
	switch {
	case oid.Equal(oidRSAEncryption):
		k, err := x509.ParsePKCS1PublicKey(spki.PublicKey.Bytes)
		if err != nil {
			return nil, err
		}
		return makeRSAKey(nil, k)
	case oid.Equal(oidRSAPSS):
		k, err := x509.ParsePKCS1PublicKey(spki.PublicKey.Bytes)
		if err != nil {
			return nil, err
		}
		return makeRSAPSSKey(nil, k, spki.Algo.Parameters.FullBytes)
	case oid.Equal(oidECPublicKey):
		k0, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return nil, err
		}
		k, ok := k0.(*ecdsa.PublicKey)
		if !ok {
			return nil, keyErr("invalid EC public key")
		}
		return makeECKey(nil, k)
	case oid.Equal(oidEd25519), oid.Equal(oidX25519), oid.Equal(oidMLDSA44), oid.Equal(oidMLDSA65), oid.Equal(oidMLDSA87):
		k, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return nil, err
		}
		return makeSimplePublicKey(k, oid)
	case oid.Equal(oidDSA):
		return parseDSASPKI(spki)
	case oid.Equal(oidDH):
		return parseDHSPKI(spki)
	case oid.Equal(oidMLKEM768), oid.Equal(oidMLKEM1024):
		return makeMLKEMPublic(oid, spki.PublicKey.Bytes)
	}
	return nil, keyErr("unsupported public key algorithm")
}

func makeRSAKey(priv *rsa.PrivateKey, pub *rsa.PublicKey) (*nodeAsymKey, error) {
	if priv != nil {
		pub = &priv.PublicKey
	}
	if pub == nil {
		return nil, keyErr("missing RSA key")
	}
	var err error
	k := &nodeAsymKey{typ: "rsa", pub: pub}
	if priv != nil {
		k.priv = priv
	}
	k.publicDER, err = x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	if priv != nil {
		k.privateDER, err = x509.MarshalPKCS8PrivateKey(priv)
	}
	return k, err
}

func makeECKey(priv *ecdsa.PrivateKey, pub *ecdsa.PublicKey) (*nodeAsymKey, error) {
	if priv != nil {
		pub = &priv.PublicKey
	}
	if pub == nil || curveName(pub.Curve) == "" {
		return nil, unsupportedKeyFeature("EC curve")
	}
	var err error
	k := &nodeAsymKey{typ: "ec", pub: pub}
	if priv != nil {
		k.priv = priv
	}
	k.publicDER, err = x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	if priv != nil {
		k.privateDER, err = x509.MarshalPKCS8PrivateKey(priv)
	}
	return k, err
}

func simpleTypeOID(oid asn1.ObjectIdentifier) string {
	switch {
	case oid.Equal(oidEd25519):
		return "ed25519"
	case oid.Equal(oidX25519):
		return "x25519"
	case oid.Equal(oidMLDSA44):
		return "ml-dsa-44"
	case oid.Equal(oidMLDSA65):
		return "ml-dsa-65"
	case oid.Equal(oidMLDSA87):
		return "ml-dsa-87"
	case oid.Equal(oidMLKEM768):
		return "ml-kem-768"
	case oid.Equal(oidMLKEM1024):
		return "ml-kem-1024"
	}
	return ""
}

func oidSimpleType(typ string) asn1.ObjectIdentifier {
	switch typ {
	case "ed25519":
		return oidEd25519
	case "x25519":
		return oidX25519
	case "ml-dsa-44":
		return oidMLDSA44
	case "ml-dsa-65":
		return oidMLDSA65
	case "ml-dsa-87":
		return oidMLDSA87
	case "ml-kem-768":
		return oidMLKEM768
	case "ml-kem-1024":
		return oidMLKEM1024
	}
	return nil
}

func makeSimplePrivateKey(k any, oid asn1.ObjectIdentifier) (*nodeAsymKey, error) {
	typ := simpleTypeOID(oid)
	if typ == "" {
		return nil, keyErr("unknown simple key")
	}
	out := &nodeAsymKey{typ: typ, priv: k}
	var pub any
	switch x := k.(type) {
	case ed25519.PrivateKey:
		pub = x.Public().(ed25519.PublicKey)
	case *ecdh.PrivateKey:
		pub = x.PublicKey()
	case *mldsa.PrivateKey:
		pub = x.PublicKey()
	default:
		return nil, unsupportedKeyFeature(typ)
	}
	out.pub = pub
	var err error
	out.privateDER, err = x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	out.publicDER, err = x509.MarshalPKIXPublicKey(pub)
	return out, err
}
func makeSimplePublicKey(k any, oid asn1.ObjectIdentifier) (*nodeAsymKey, error) {
	typ := simpleTypeOID(oid)
	if typ == "" {
		return nil, keyErr("unknown simple key")
	}
	out := &nodeAsymKey{typ: typ, pub: k}
	var err error
	out.publicDER, err = x509.MarshalPKIXPublicKey(k)
	return out, err
}

// DSA and DH use the RFC 3279 forms OpenSSL writes. Go's x509 parses DSA in
// certificates but deliberately does not marshal DSA keys, so these are small
// ASN.1 translations rather than x509 calls.
type dsaParams struct{ P, Q, G *big.Int }
type dsaPublic struct{ P, Q, G, Y *big.Int }
type dsaTraditional struct {
	Version       int
	P, Q, G, Y, X *big.Int
}
type dhParams struct {
	P, G *big.Int
	Q    *big.Int `asn1:"optional"`
}

func parseDSAParams(full []byte) (*dsaParams, error) {
	var p dsaParams
	_, err := asn1.Unmarshal(full, &p)
	return &p, err
}
func parseDSASPKI(spki pkixPublicKey) (*nodeAsymKey, error) {
	p, err := parseDSAParams(spki.Algo.Parameters.FullBytes)
	if err != nil {
		return nil, err
	}
	var y *big.Int
	if _, err := asn1.Unmarshal(spki.PublicKey.Bytes, &y); err != nil {
		return nil, err
	}
	priv := &dsa.PrivateKey{PublicKey: dsa.PublicKey{Parameters: dsa.Parameters{P: p.P, Q: p.Q, G: p.G}, Y: y}}
	k := &nodeAsymKey{typ: "dsa", pub: &priv.PublicKey}
	k.publicDER, err = marshalDSASPKI(&priv.PublicKey)
	return k, err
}
func parseDSAPKCS8(p8 pkcs8Key) (*nodeAsymKey, error) {
	p, err := parseDSAParams(p8.Algo.Parameters.FullBytes)
	if err != nil {
		return nil, err
	}
	var x *big.Int
	if _, err := asn1.Unmarshal(p8.PrivateKey, &x); err != nil {
		return nil, err
	}
	params := dsa.Parameters{P: p.P, Q: p.Q, G: p.G}
	yb, expErr := ctExpFixed(params.G, x, params.P)
	if expErr != nil {
		return nil, expErr
	}
	y := new(big.Int).SetBytes(yb)
	priv := &dsa.PrivateKey{PublicKey: dsa.PublicKey{Parameters: params, Y: y}, X: x}
	return makeDSAKey(priv)
}
func parseDSATraditional(der []byte, private bool) (*nodeAsymKey, error) {
	var t dsaTraditional
	if _, err := asn1.Unmarshal(der, &t); err != nil {
		return nil, err
	}
	priv := &dsa.PrivateKey{PublicKey: dsa.PublicKey{Parameters: dsa.Parameters{P: t.P, Q: t.Q, G: t.G}, Y: t.Y}, X: t.X}
	return makeDSAKey(priv)
}
func marshalDSASPKI(pub *dsa.PublicKey) ([]byte, error) {
	y, _ := asn1.Marshal(pub.Y)
	pb, _ := asn1.Marshal(dsaParams{P: pub.P, Q: pub.Q, G: pub.G})
	return asn1.Marshal(pkixPublicKey{Algo: pkix.AlgorithmIdentifier{Algorithm: oidDSA, Parameters: asn1.RawValue{FullBytes: pb}}, PublicKey: asn1.BitString{Bytes: y, BitLength: len(y) * 8}})
}
func makeDSAKey(priv *dsa.PrivateKey) (*nodeAsymKey, error) {
	x, _ := asn1.Marshal(priv.X)
	pb, _ := asn1.Marshal(dsaParams{P: priv.P, Q: priv.Q, G: priv.G})
	p8, err := asn1.Marshal(pkcs8Key{Version: 0, Algo: pkix.AlgorithmIdentifier{Algorithm: oidDSA, Parameters: asn1.RawValue{FullBytes: pb}}, PrivateKey: x})
	if err != nil {
		return nil, err
	}
	spki, err := marshalDSASPKI(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	return &nodeAsymKey{typ: "dsa", pub: &priv.PublicKey, priv: priv, publicDER: spki, privateDER: p8}, nil
}

func parseDHParams(full []byte) (*dhParams, error) {
	var p dhParams
	_, e := asn1.Unmarshal(full, &p)
	return &p, e
}
func parseDHSPKI(spki pkixPublicKey) (*nodeAsymKey, error) {
	p, e := parseDHParams(spki.Algo.Parameters.FullBytes)
	if e != nil {
		return nil, e
	}
	var y *big.Int
	if _, e = asn1.Unmarshal(spki.PublicKey.Bytes, &y); e != nil {
		return nil, e
	}
	k := &nodeAsymKey{typ: "dh", pub: []*big.Int{p.P, p.G, p.Q, y}}
	k.publicDER, e = marshalDHSPKI(p.P, p.G, p.Q, y)
	return k, e
}
func parseDHPKCS8(p8 pkcs8Key) (*nodeAsymKey, error) {
	p, e := parseDHParams(p8.Algo.Parameters.FullBytes)
	if e != nil {
		return nil, e
	}
	var x *big.Int
	if _, e = asn1.Unmarshal(p8.PrivateKey, &x); e != nil {
		return nil, e
	}
	yb, expErr := ctExpFixed(p.G, x, p.P)
	if expErr != nil {
		return nil, expErr
	}
	y := new(big.Int).SetBytes(yb)
	return makeDHKey(p.P, p.G, p.Q, x, y)
}
func marshalDHSPKI(p, g, q, y *big.Int) ([]byte, error) {
	yb, _ := asn1.Marshal(y)
	pb, _ := asn1.Marshal(dhParams{P: p, G: g, Q: q})
	return asn1.Marshal(pkixPublicKey{Algo: pkix.AlgorithmIdentifier{Algorithm: oidDH, Parameters: asn1.RawValue{FullBytes: pb}}, PublicKey: asn1.BitString{Bytes: yb, BitLength: len(yb) * 8}})
}
func makeDHKey(p, g, q, x, y *big.Int) (*nodeAsymKey, error) {
	xb, _ := asn1.Marshal(x)
	pb, _ := asn1.Marshal(dhParams{P: p, G: g, Q: q})
	p8, e := asn1.Marshal(pkcs8Key{Version: 0, Algo: pkix.AlgorithmIdentifier{Algorithm: oidDH, Parameters: asn1.RawValue{FullBytes: pb}}, PrivateKey: xb})
	if e != nil {
		return nil, e
	}
	spki, e := marshalDHSPKI(p, g, q, y)
	if e != nil {
		return nil, e
	}
	return &nodeAsymKey{typ: "dh", priv: []*big.Int{p, g, q, x, y}, pub: []*big.Int{p, g, q, y}, publicDER: spki, privateDER: p8}, nil
}

func makeMLKEMPublic(oid asn1.ObjectIdentifier, raw []byte) (*nodeAsymKey, error) {
	typ := simpleTypeOID(oid)
	var pub any
	var err error
	if typ == "ml-kem-768" {
		pub, err = mlkem.NewEncapsulationKey768(raw)
	} else {
		pub, err = mlkem.NewEncapsulationKey1024(raw)
	}
	if err != nil {
		return nil, err
	}
	der, e := marshalSPKI(oid, nil, raw)
	return &nodeAsymKey{typ: typ, pub: pub, publicDER: der}, e
}

// mlkemPKCS8Seed is the seed in the privateKey of an ML-KEM
// PrivateKeyInfo. Its forms are told apart by length and prefix, as
// OpenSSL's decoder tells them: the seed form, [0] IMPLICIT OCTET STRING
// of 64 bytes (80 40 and the seed, what Node writes), and a bare 64-byte
// seed. The forms that carry the expanded key are returned whole, and fail
// as a seed: Go's crypto/mlkem takes seeds only.
func mlkemPKCS8Seed(content []byte) []byte {
	if len(content) == 66 && content[0] == 0x80 && content[1] == 0x40 {
		return content[2:]
	}
	return content
}

// makeMLKEMPrivate makes the ML-KEM private key of a 64-byte seed.
func makeMLKEMPrivate(oid asn1.ObjectIdentifier, seed []byte) (*nodeAsymKey, error) {
	typ := simpleTypeOID(oid)
	var pubraw []byte
	var priv any
	var err error
	if typ == "ml-kem-768" {
		k, e := mlkem.NewDecapsulationKey768(seed)
		err = e
		if e == nil {
			priv = k
			pubraw = k.EncapsulationKey().Bytes()
		}
	} else {
		k, e := mlkem.NewDecapsulationKey1024(seed)
		err = e
		if e == nil {
			priv = k
			pubraw = k.EncapsulationKey().Bytes()
		}
	}
	if err != nil {
		return nil, err
	}
	pub, e := makeMLKEMPublic(oid, pubraw)
	if e != nil {
		return nil, e
	}
	p8, e := marshalPKCS8(oid, nil, append([]byte{0x80, byte(len(seed))}, seed...))
	if e != nil {
		return nil, e
	}
	pub.priv = priv
	pub.privateDER = p8
	return pub, nil
}

func parsePSSParams(der []byte, k *nodeAsymKey) {
	k.pssParamsDER = append([]byte(nil), der...)
	if len(der) == 0 {
		return
	}
	// OpenSSL reports the RFC 8017 defaults for fields omitted from a
	// present parameter sequence: sha1, MGF1-sha1 and a 20-byte salt.
	k.pssHash = "sha1"
	k.pssMGF1 = "sha1"
	k.pssSalt = 20
	var seq asn1.RawValue
	if _, err := asn1.Unmarshal(der, &seq); err != nil {
		return
	}
	rest := seq.Bytes
	for len(rest) != 0 {
		var field asn1.RawValue
		var err error
		rest, err = asn1.Unmarshal(rest, &field)
		if err != nil {
			return
		}
		if field.Class != 2 {
			continue
		}
		switch field.Tag {
		case 0:
			var ai pkix.AlgorithmIdentifier
			if _, err := asn1.Unmarshal(field.Bytes, &ai); err == nil {
				if name := digestNameForPSSOID(ai.Algorithm); name != "" {
					k.pssHash = name
				}
			}
		case 1:
			var mgf pkix.AlgorithmIdentifier
			if _, err := asn1.Unmarshal(field.Bytes, &mgf); err == nil && mgf.Algorithm.Equal(oidMGF1) {
				var ai pkix.AlgorithmIdentifier
				if _, err := asn1.Unmarshal(mgf.Parameters.FullBytes, &ai); err == nil {
					if name := digestNameForPSSOID(ai.Algorithm); name != "" {
						k.pssMGF1 = name
					}
				}
			}
		case 2:
			var salt int
			if _, err := asn1.Unmarshal(field.Bytes, &salt); err == nil {
				k.pssSalt = salt
			}
		}
	}
}

func makeRawPublicNodeKey(typ, curveName string, raw []byte) (*nodeAsymKey, error) {
	typ = strings.ToLower(typ)
	switch typ {
	case "ec":
		curve, _, _, e := curveForName(curveName)
		if e != nil {
			return nil, e
		}
		x, y := elliptic.Unmarshal(curve, raw)
		if x == nil {
			return nil, cryptoErr("error:1E08010C:DECODER routines::unsupported", "ERR_CRYPTO_OPERATION_FAILED", "", "")
		}
		return makeECKey(nil, &ecdsa.PublicKey{Curve: curve, X: x, Y: y})
	case "ed25519":
		return makeSimplePublicKey(ed25519.PublicKey(raw), oidEd25519)
	case "x25519":
		k, e := ecdh.X25519().NewPublicKey(raw)
		if e != nil {
			return nil, e
		}
		return makeSimplePublicKey(k, oidX25519)
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87":
		var params mldsa.Parameters
		if typ == "ml-dsa-44" {
			params = mldsa.MLDSA44()
		} else if typ == "ml-dsa-65" {
			params = mldsa.MLDSA65()
		} else {
			params = mldsa.MLDSA87()
		}
		k, e := mldsa.NewPublicKey(params, raw)
		if e != nil {
			return nil, e
		}
		return makeSimplePublicKey(k, oidSimpleType(typ))
	case "ml-kem-768", "ml-kem-1024":
		return makeMLKEMPublic(oidSimpleType(typ), raw)
	}
	return nil, unsupportedKeyFeature(typ)
}
func makeRawPrivateNodeKey(typ, curve string, raw []byte, seedForm bool) (*nodeAsymKey, error) {
	typ = strings.ToLower(typ)
	switch typ {
	case "ec":
		cv, _, _, e := curveForName(curve)
		if e != nil {
			return nil, e
		}
		priv := new(big.Int).SetBytes(raw)
		x, y := cv.ScalarBaseMult(raw)
		if x == nil {
			return nil, keyErr("invalid EC private key")
		}
		return makeECKey(&ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: cv, X: x, Y: y}, D: priv}, nil)
	case "ed25519":
		if seedForm {
			return makeSimplePrivateKey(ed25519.NewKeyFromSeed(raw), oidEd25519)
		}
		if len(raw) == ed25519.SeedSize {
			return makeSimplePrivateKey(ed25519.NewKeyFromSeed(raw), oidEd25519)
		}
		if len(raw) == ed25519.PrivateKeySize {
			return makeSimplePrivateKey(ed25519.PrivateKey(raw), oidEd25519)
		}
	case "x25519":
		k, e := ecdh.X25519().NewPrivateKey(raw)
		if e != nil {
			return nil, e
		}
		return makeSimplePrivateKey(k, oidX25519)
	case "ml-dsa-44", "ml-dsa-65", "ml-dsa-87":
		var params mldsa.Parameters
		if typ == "ml-dsa-44" {
			params = mldsa.MLDSA44()
		} else if typ == "ml-dsa-65" {
			params = mldsa.MLDSA65()
		} else {
			params = mldsa.MLDSA87()
		}
		k, e := mldsa.NewPrivateKey(params, raw)
		if e != nil {
			return nil, e
		}
		return makeSimplePrivateKey(k, oidSimpleType(typ))
	case "ml-kem-768", "ml-kem-1024":
		return makeMLKEMPrivate(oidSimpleType(typ), raw)
	}
	return nil, unsupportedKeyFeature(typ)
}

// JWK import covers the key types Go implements. Node's exact validation is
// extensive; these checks enforce the same required members and sizes.
func parseJWKNodeKey(data []byte, wantPrivate bool) (*nodeAsymKey, error) {
	var j map[string]string
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, cryptoErr("Invalid JWK format", "ERR_CRYPTO_INVALID_JWK", "", "")
	}
	b64url := func(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }
	switch j["kty"] {
	case "RSA":
		nb, e := b64url(j["n"])
		if e != nil {
			return nil, e
		}
		eb, _ := b64url(j["e"])
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: int(new(big.Int).SetBytes(eb).Int64())}
		if !wantPrivate {
			return makeRSAKey(nil, pub)
		}
		db, e := b64url(j["d"])
		if e != nil {
			return nil, e
		}
		priv := &rsa.PrivateKey{PublicKey: *pub, D: new(big.Int).SetBytes(db)}
		for _, name := range []string{"p", "q", "dp", "dq", "qi"} {
			v, e := b64url(j[name])
			if e != nil {
				return nil, e
			}
			switch name {
			case "p":
				priv.Primes = append(priv.Primes, new(big.Int).SetBytes(v))
			case "q":
				priv.Primes = append(priv.Primes, new(big.Int).SetBytes(v))
			}
		}
		if len(priv.Primes) == 2 {
			_ = priv.Validate()
			priv.Precompute()
		}
		return makeRSAKey(priv, nil)
	case "EC":
		cv, _, jname, e := curveForName(j["crv"])
		if e != nil {
			return nil, cryptoErr("Invalid EC curve name", "ERR_CRYPTO_INVALID_CURVE", "", "")
		}
		_ = jname
		xb, e := b64url(j["x"])
		if e != nil {
			return nil, e
		}
		yb, e := b64url(j["y"])
		if e != nil {
			return nil, e
		}
		pub := &ecdsa.PublicKey{Curve: cv, X: new(big.Int).SetBytes(xb), Y: new(big.Int).SetBytes(yb)}
		if !cv.IsOnCurve(pub.X, pub.Y) {
			return nil, cryptoErr("Invalid JWK EC key", "ERR_CRYPTO_INVALID_JWK", "", "")
		}
		if !wantPrivate {
			return makeECKey(nil, pub)
		}
		db, e := b64url(j["d"])
		if e != nil {
			return nil, e
		}
		return makeECKey(&ecdsa.PrivateKey{PublicKey: *pub, D: new(big.Int).SetBytes(db)}, nil)
	case "OKP":
		typ := strings.ToLower(j["crv"])
		xb, e := b64url(j["x"])
		if e != nil {
			return nil, e
		}
		if wantPrivate {
			db, e := b64url(j["d"])
			if e != nil {
				return nil, e
			}
			return makeRawPrivateNodeKey(typ, "", db, true)
		}
		return makeRawPublicNodeKey(typ, "", xb)
	}
	if j["kty"] == "" {
		return nil, cryptoErr("Invalid JWK format", "ERR_CRYPTO_INVALID_JWK", "", "")
	}
	return nil, cryptoErr(j["kty"]+" is not a supported JWK key type", "ERR_CRYPTO_INVALID_JWK", "", "")
}

// --- encrypted private keys ---

var (
	oidPBES2      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidHMACSHA1   = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 7}
	oidHMACSHA256 = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidAES128CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256CBC  = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oid3DESCBC    = asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}
)

type encryptedPrivateKeyInfo struct {
	Algo          pkix.AlgorithmIdentifier
	EncryptedData []byte
}
type pbes2Params struct {
	KeyDerivationFunc pkix.AlgorithmIdentifier
	EncryptionScheme  pkix.AlgorithmIdentifier
}
type pbkdf2Params struct {
	Salt       []byte
	Iterations int
	KeyLength  int                      `asn1:"optional"`
	PRF        pkix.AlgorithmIdentifier `asn1:"optional"`
}

func cipherOID(name string) (asn1.ObjectIdentifier, int, int, bool) {
	switch strings.ToLower(name) {
	case "aes-128-cbc":
		return oidAES128CBC, 16, 16, true
	case "aes-192-cbc":
		return oidAES192CBC, 24, 16, true
	case "aes-256-cbc":
		return oidAES256CBC, 32, 16, true
	case "des-ede3-cbc":
		return oid3DESCBC, 24, 8, true
	}
	return nil, 0, 0, false
}
func cipherNameOID(oid asn1.ObjectIdentifier) (string, int, int) {
	switch {
	case oid.Equal(oidAES128CBC):
		return "aes-128-cbc", 16, 16
	case oid.Equal(oidAES192CBC):
		return "aes-192-cbc", 24, 16
	case oid.Equal(oidAES256CBC):
		return "aes-256-cbc", 32, 16
	case oid.Equal(oid3DESCBC):
		return "des-ede3-cbc", 24, 8
	}
	return "", 0, 0
}
func newCBCBlock(name string, key []byte) (cipher.Block, error) {
	if strings.HasPrefix(name, "aes-") {
		return aes.NewCipher(key)
	}
	return des.NewTripleDESCipher(key)
}
func hashForPBES2(oid asn1.ObjectIdentifier) func() hash.Hash {
	if oid.Equal(oidHMACSHA256) {
		return sha256.New
	}
	return sha1.New
}

func opensslBadDecryptError() error {
	e := cryptoErr("error:1C800064:Provider routines::bad decrypt", "ERR_OSSL_BAD_DECRYPT", "Provider routines", "bad decrypt")
	e.stack = []string{"error:11800074:PKCS12 routines::pkcs12 cipherfinal error", e.message}
	return e
}

func opensslInterruptedError() error {
	e := cryptoErr("error:07880109:common libcrypto routines::interrupted or cancelled", "ERR_OSSL_CRYPTO_INTERRUPTED_OR_CANCELLED", "common libcrypto routines", "interrupted or cancelled")
	e.stack = []string{
		"error:04800068:PEM routines::bad password read",
		e.message,
		"error:1C80009F:Provider routines::unable to get passphrase",
		e.message,
		e.message,
	}
	return e
}

func decryptPKCS8(der, pass []byte) ([]byte, error) {
	if pass == nil {
		return nil, opensslInterruptedError()
	}
	var epki encryptedPrivateKeyInfo
	if _, e := asn1.Unmarshal(der, &epki); e != nil {
		return nil, e
	}
	if !epki.Algo.Algorithm.Equal(oidPBES2) {
		return nil, keyErr("unsupported encrypted private key algorithm")
	}
	var pp pbes2Params
	if _, e := asn1.Unmarshal(epki.Algo.Parameters.FullBytes, &pp); e != nil {
		return nil, e
	}
	if !pp.KeyDerivationFunc.Algorithm.Equal(oidPBKDF2) {
		return nil, keyErr("unsupported PBES2 KDF")
	}
	var kp pbkdf2Params
	if _, e := asn1.Unmarshal(pp.KeyDerivationFunc.Parameters.FullBytes, &kp); e != nil {
		return nil, e
	}
	name, klen, bs := cipherNameOID(pp.EncryptionScheme.Algorithm)
	if name == "" {
		return nil, keyErr("unsupported PBES2 cipher")
	}
	key := pbkdf2.Key(pass, kp.Salt, kp.Iterations, klen, hashForPBES2(kp.PRF.Algorithm))
	iv := pp.EncryptionScheme.Parameters.Bytes
	if len(iv) == 0 {
		var z []byte
		asn1.Unmarshal(pp.EncryptionScheme.Parameters.FullBytes, &z)
		iv = z
	}
	if len(iv) != bs {
		return nil, keyErr("invalid PBES2 IV")
	}
	block, e := newCBCBlock(name, key)
	if e != nil {
		return nil, e
	}
	out := append([]byte(nil), epki.EncryptedData...)
	if len(out) == 0 || len(out)%bs != 0 {
		return nil, opensslBadDecryptError()
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, out)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > bs || pad > len(out) {
		return nil, opensslBadDecryptError()
	}
	for _, x := range out[len(out)-pad:] {
		if int(x) != pad {
			return nil, opensslBadDecryptError()
		}
	}
	return out[:len(out)-pad], nil
}

func encryptPKCS8(plain, pass []byte, cipherName string) ([]byte, error) {
	oid, klen, bs, ok := cipherOID(cipherName)
	if !ok {
		return nil, cryptoErr("Unknown cipher", "ERR_CRYPTO_UNKNOWN_CIPHER", "", "")
	}
	salt := make([]byte, 8)
	iv := make([]byte, bs)
	rand.Read(salt)
	rand.Read(iv)
	key := pbkdf2.Key(pass, salt, 2048, klen, sha256.New)
	block, e := newCBCBlock(cipherName, key)
	if e != nil {
		return nil, e
	}
	pad := bs - len(plain)%bs
	data := append(append([]byte(nil), plain...), make([]byte, pad)...)
	for i := len(data) - pad; i < len(data); i++ {
		data[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	ivder, _ := asn1.Marshal(iv)
	prf, _ := asn1.Marshal(pkix.AlgorithmIdentifier{Algorithm: oidHMACSHA256, Parameters: asn1.NullRawValue})
	kp, _ := asn1.Marshal(pbkdf2Params{Salt: salt, Iterations: 2048, KeyLength: klen, PRF: pkix.AlgorithmIdentifier{Algorithm: oidHMACSHA256, Parameters: asn1.NullRawValue}})
	_ = prf
	pp, _ := asn1.Marshal(pbes2Params{KeyDerivationFunc: pkix.AlgorithmIdentifier{Algorithm: oidPBKDF2, Parameters: asn1.RawValue{FullBytes: kp}}, EncryptionScheme: pkix.AlgorithmIdentifier{Algorithm: oid, Parameters: asn1.RawValue{FullBytes: ivder}}})
	return asn1.Marshal(encryptedPrivateKeyInfo{Algo: pkix.AlgorithmIdentifier{Algorithm: oidPBES2, Parameters: asn1.RawValue{FullBytes: pp}}, EncryptedData: data})
}

func evpBytesToKey(pass, salt []byte, n int) []byte {
	out := []byte{}
	prev := []byte{}
	for len(out) < n {
		h := md5.New()
		h.Write(prev)
		h.Write(pass)
		h.Write(salt)
		prev = h.Sum(nil)
		out = append(out, prev...)
	}
	return out[:n]
}
func decryptLegacyPEM(b *pem.Block, pass []byte) ([]byte, error) {
	if pass == nil {
		return nil, opensslBadDecryptError()
	}
	dek := b.Headers["DEK-Info"]
	parts := strings.Split(dek, ",")
	if len(parts) != 2 {
		return nil, keyErr("invalid PEM encryption header")
	}
	name := strings.ToLower(parts[0])
	_, klen, bs, ok := cipherOID(name)
	if !ok {
		return nil, cryptoErr("Unknown cipher", "ERR_CRYPTO_UNKNOWN_CIPHER", "", "")
	}
	iv, e := hex.DecodeString(parts[1])
	if e != nil || len(iv) != bs {
		return nil, keyErr("invalid PEM encryption IV")
	}
	key := evpBytesToKey(pass, iv[:8], klen)
	block, e := newCBCBlock(name, key)
	if e != nil {
		return nil, e
	}
	out := append([]byte(nil), b.Bytes...)
	if len(out)%bs != 0 {
		return nil, keyErr("invalid encrypted PEM length")
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, out)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > bs {
		return nil, opensslBadDecryptError()
	}
	return out[:len(out)-pad], nil
}
func encryptLegacyPEM(der []byte, typ, pass, cipherName string) *pem.Block {
	_, klen, bs, _ := cipherOID(cipherName)
	iv := make([]byte, bs)
	rand.Read(iv)
	key := evpBytesToKey([]byte(pass), iv[:8], klen)
	block, _ := newCBCBlock(cipherName, key)
	pad := bs - len(der)%bs
	data := append(append([]byte(nil), der...), make([]byte, pad)...)
	for i := len(data) - pad; i < len(data); i++ {
		data[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	return &pem.Block{Type: typ, Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": strings.ToUpper(cipherName) + "," + strings.ToUpper(hex.EncodeToString(iv))}, Bytes: data}
}

// --- export and details ---

func exportNodeKey(k *nodeAsymKey, private bool, format, encodingType int, cipherName string, pass []byte) (any, error) {
	var der []byte
	var pemType string
	if private {
		if k.privateDER == nil {
			return nil, keyErr("not a private key")
		}
		switch encodingType {
		case 1:
			der = k.privateDER
			pemType = "PRIVATE KEY"
		case 0:
			if k.typ != "rsa" && k.typ != "rsa-pss" {
				return nil, cryptoErr("pkcs1 can only be used for RSA keys", "ERR_CRYPTO_INCOMPATIBLE_KEY_OPTIONS", "", "")
			}
			priv := k.priv.(*rsa.PrivateKey)
			der = x509.MarshalPKCS1PrivateKey(priv)
			pemType = "RSA PRIVATE KEY"
		case 3:
			priv, ok := k.priv.(*ecdsa.PrivateKey)
			if !ok {
				return nil, cryptoErr("sec1 can only be used for EC keys", "ERR_CRYPTO_INCOMPATIBLE_KEY_OPTIONS", "", "")
			}
			var e error
			der, e = x509.MarshalECPrivateKey(priv)
			if e != nil {
				return nil, e
			}
			pemType = "EC PRIVATE KEY"
		default:
			return nil, keyErr("unsupported private key encoding")
		}
		if len(pass) != 0 {
			if encodingType == 1 {
				ed, e := encryptPKCS8(der, pass, cipherName)
				if e != nil {
					return nil, e
				}
				der = ed
				pemType = "ENCRYPTED PRIVATE KEY"
			} else {
				if cipherName == "" {
					cipherName = "aes-256-cbc"
				}
				if format == 1 {
					return nil, cryptoErr("encoding does not support encryption", "ERR_CRYPTO_INCOMPATIBLE_KEY_OPTIONS", "", "")
				}
			}
		}
	} else {
		if k.publicDER == nil {
			return nil, keyErr("not a public key")
		}
		der = k.publicDER
		pemType = "PUBLIC KEY"
		if encodingType == 0 {
			if k.typ != "rsa" && k.typ != "rsa-pss" {
				return nil, cryptoErr("pkcs1 can only be used for RSA keys", "ERR_CRYPTO_INCOMPATIBLE_KEY_OPTIONS", "", "")
			}
			pub := k.pub.(*rsa.PublicKey)
			der = x509.MarshalPKCS1PublicKey(pub)
			pemType = "RSA PUBLIC KEY"
		}
	}
	if format == 1 {
		return der, nil
	}
	if pass != nil && encodingType != 1 {
		return pem.EncodeToMemory(encryptLegacyPEM(der, pemType, string(pass), cipherName)), nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: pemType, Bytes: der}), nil
}

func nodeKeyDetails(k *nodeAsymKey) map[string]any {
	d := map[string]any{}
	switch k.typ {
	case "rsa", "rsa-pss":
		var pub *rsa.PublicKey
		if k.pub != nil {
			pub = k.pub.(*rsa.PublicKey)
		} else if k.priv != nil {
			pub = &k.priv.(*rsa.PrivateKey).PublicKey
		}
		if pub != nil {
			d["modulusLength"] = float64(pub.N.BitLen())
			d["publicExponent"] = keyByteList(big.NewInt(int64(pub.E)).Bytes())
		}
		if k.typ == "rsa-pss" && len(k.pssParamsDER) != 0 {
			d["hashAlgorithm"] = k.pssHash
			d["mgf1HashAlgorithm"] = k.pssMGF1
			d["saltLength"] = float64(k.pssSalt)
		}
	case "dsa":
		var p *dsa.PublicKey
		if k.pub != nil {
			p = k.pub.(*dsa.PublicKey)
		} else if k.priv != nil {
			p = &k.priv.(*dsa.PrivateKey).PublicKey
		}
		d["modulusLength"] = float64(p.P.BitLen())
		d["divisorLength"] = float64(p.Q.BitLen())
	case "ec":
		var pub *ecdsa.PublicKey
		if k.pub != nil {
			pub = k.pub.(*ecdsa.PublicKey)
		} else {
			pub = &k.priv.(*ecdsa.PrivateKey).PublicKey
		}
		d["namedCurve"] = nodeCurveDetailsName(pub.Curve)
	}
	return d
}

func keyByteList(x []byte) []int {
	out := make([]int, len(x))
	for i, b := range x {
		out[i] = int(b)
	}
	return out
}

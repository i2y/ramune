package ramune

import (
	"container/list"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
)

// webcryptoKey is a CryptoKey's key in the form the operations use. Exactly
// one field is set (secret may be empty: PBKDF2 accepts an empty password).
type webcryptoKey struct {
	secret    []byte
	rsaPriv   *rsa.PrivateKey
	rsaPub    *rsa.PublicKey
	ecdsaPriv *ecdsa.PrivateKey
	ecdsaPub  *ecdsa.PublicKey
	ecdhPriv  *ecdh.PrivateKey
	ecdhPub   *ecdh.PublicKey
	edPriv    ed25519.PrivateKey
	edPub     ed25519.PublicKey
	modern    any

	// edPubValid tells whether edPub is a point Ed25519 verification accepts
	// (see validEd25519PublicPoint), decided once per key.
	edPubValid bool
}

func newEd25519PublicKey(pub ed25519.PublicKey) *webcryptoKey {
	return &webcryptoKey{edPub: pub, edPubValid: validEd25519PublicPoint(pub)}
}

// A CryptoKey keeps its key as material: the raw bytes of a secret key, the
// PKCS #8 encoding of a private key and the SubjectPublicKeyInfo encoding of
// a public key, in base64 (Go passes maps to JavaScript as JSON). Operations
// get the material from JavaScript and parse it, so the key lives exactly as
// long as the CryptoKey objects that hold it, with no state in Go that would
// have to be released when they are collected.

// webcryptoMaterial returns the material of k, a key of type typ, before its
// base64 encoding.
func webcryptoMaterial(typ string, k *webcryptoKey) ([]byte, error) {
	switch typ {
	case "secret":
		return k.secret, nil
	case "private":
		var key any
		switch {
		case k.rsaPriv != nil:
			key = k.rsaPriv
		case k.ecdsaPriv != nil:
			key = k.ecdsaPriv
		case k.ecdhPriv != nil:
			key = k.ecdhPriv
		case k.edPriv != nil:
			key = k.edPriv
		default:
			return nil, wcOpError("the key is not a private key")
		}
		return x509.MarshalPKCS8PrivateKey(key)
	case "public":
		var key any
		switch {
		case k.rsaPub != nil:
			key = k.rsaPub
		case k.ecdsaPub != nil:
			key = k.ecdsaPub
		case k.ecdhPub != nil:
			key = k.ecdhPub
		case k.edPub != nil:
			key = k.edPub
		default:
			return nil, wcOpError("the key is not a public key")
		}
		return x509.MarshalPKIXPublicKey(key)
	}
	return nil, wcOpError("unknown key type " + typ)
}

func decodeWebcryptoMaterial(material string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(material)
	if err != nil {
		return nil, wcOpError("the key material is not valid")
	}
	return b, nil
}

// parseWebcryptoMaterial parses the material of a key of type typ for the
// algorithm alg. ECDSA and ECDH keys on the same curve share their encoding,
// so alg tells which of the two the key is.
func parseWebcryptoMaterial(typ, alg string, material []byte) (*webcryptoKey, error) {
	if modernWebcryptoAlgorithm(alg) {
		return parseModernWebcryptoMaterial(typ, alg, material)
	}
	switch typ {
	case "secret":
		return &webcryptoKey{secret: material}, nil
	case "private":
		key, err := x509.ParsePKCS8PrivateKey(material)
		if err != nil {
			return nil, wcOpError("the key material is not valid: " + err.Error())
		}
		switch key := key.(type) {
		case *rsa.PrivateKey:
			return &webcryptoKey{rsaPriv: key}, nil
		case *ecdsa.PrivateKey:
			if alg == "ECDH" {
				dh, err := key.ECDH()
				if err != nil {
					return nil, wcOpError(err.Error())
				}
				return &webcryptoKey{ecdhPriv: dh}, nil
			}
			return &webcryptoKey{ecdsaPriv: key}, nil
		case *ecdh.PrivateKey:
			return &webcryptoKey{ecdhPriv: key}, nil
		case ed25519.PrivateKey:
			return &webcryptoKey{edPriv: key}, nil
		}
	case "public":
		key, err := x509.ParsePKIXPublicKey(material)
		if err != nil {
			return nil, wcOpError("the key material is not valid: " + err.Error())
		}
		switch key := key.(type) {
		case *rsa.PublicKey:
			return &webcryptoKey{rsaPub: key}, nil
		case *ecdsa.PublicKey:
			if alg == "ECDH" {
				dh, err := key.ECDH()
				if err != nil {
					return nil, wcOpError(err.Error())
				}
				return &webcryptoKey{ecdhPub: dh}, nil
			}
			return &webcryptoKey{ecdsaPub: key}, nil
		case *ecdh.PublicKey:
			return &webcryptoKey{ecdhPub: key}, nil
		case ed25519.PublicKey:
			return newEd25519PublicKey(key), nil
		}
	}
	return nil, wcOpError("the key material is not valid")
}

// webcryptoKeyCacheSize is how many parsed asymmetric keys a Runtime keeps,
// so that a key used again is not parsed again. Secret keys need no parsing.
const webcryptoKeyCacheSize = 128

// webcryptoKeyCache keeps the most recently used parsed asymmetric keys of a
// Runtime, by their material. It is only a cache: a key that is not in it is
// parsed from its material.
type webcryptoKeyCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List // of *webcryptoCacheEntry, the most recently used first
	entries  map[string]*list.Element
}

type webcryptoCacheEntry struct {
	material string
	typ, alg string
	key      *webcryptoKey
}

func newWebcryptoKeyCache(capacity int) *webcryptoKeyCache {
	return &webcryptoKeyCache{capacity: capacity, order: list.New(), entries: make(map[string]*list.Element)}
}

// key returns the parsed key for the material of a key of type typ and
// algorithm alg.
func (c *webcryptoKeyCache) key(typ, alg, material string) (*webcryptoKey, error) {
	if typ == "secret" {
		secret, err := decodeWebcryptoMaterial(material)
		if err != nil {
			return nil, err
		}
		return &webcryptoKey{secret: secret}, nil
	}
	c.mu.Lock()
	if e, ok := c.entries[material]; ok {
		entry := e.Value.(*webcryptoCacheEntry)
		if entry.typ == typ && entry.alg == alg {
			c.order.MoveToFront(e)
			c.mu.Unlock()
			return entry.key, nil
		}
	}
	c.mu.Unlock()
	der, err := decodeWebcryptoMaterial(material)
	if err != nil {
		return nil, err
	}
	k, err := parseWebcryptoMaterial(typ, alg, der)
	if err != nil {
		return nil, err
	}
	c.add(typ, alg, material, k)
	return k, nil
}

// add caches k, an asymmetric key, under its material.
func (c *webcryptoKeyCache) add(typ, alg, material string, k *webcryptoKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[material]; ok {
		e.Value = &webcryptoCacheEntry{material: material, typ: typ, alg: alg, key: k}
		c.order.MoveToFront(e)
		return
	}
	c.entries[material] = c.order.PushFront(&webcryptoCacheEntry{material: material, typ: typ, alg: alg, key: k})
	c.evict()
}

// evict drops the least recently used keys above the capacity. c.mu is held.
func (c *webcryptoKeyCache) evict() {
	for c.order.Len() > c.capacity {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.entries, last.Value.(*webcryptoCacheEntry).material)
	}
}

// materialOf returns the material of k, a new key of type typ, and caches
// k for the operations that will use it.
func (c *webcryptoKeyCache) materialOf(typ, alg string, k *webcryptoKey) (string, error) {
	if modernWebcryptoAlgorithm(alg) {
		der, err := modernWebcryptoMaterial(typ, alg, k)
		if err != nil {
			return "", err
		}
		material := base64.StdEncoding.EncodeToString(der)
		c.add(typ, alg, material, k)
		return material, nil
	}
	der, err := webcryptoMaterial(typ, k)
	if err != nil {
		return "", wcOpError(err.Error())
	}
	material := base64.StdEncoding.EncodeToString(der)
	if typ != "secret" {
		c.add(typ, alg, material, k)
	}
	return material, nil
}

// withMaterial replaces the parsed keys in res, what generateKey or
// importKey made, with the material of the CryptoKey objects that will hold
// them: "key" (of type res["type"]), or "publicKey" and "privateKey".
func (c *webcryptoKeyCache) withMaterial(alg string, res map[string]any) (map[string]any, error) {
	slots := [...]struct{ name, typ string }{{"key", ""}, {"publicKey", "public"}, {"privateKey", "private"}}
	for _, slot := range slots {
		k, ok := res[slot.name].(*webcryptoKey)
		if !ok {
			continue
		}
		typ := slot.typ
		if typ == "" {
			typ, _ = res["type"].(string)
		}
		material, err := c.materialOf(typ, alg, k)
		if err != nil {
			return nil, err
		}
		res[slot.name] = material
	}
	return res, nil
}

func (c *webcryptoKeyCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// setCapacity changes how many keys the cache keeps (for tests).
func (c *webcryptoKeyCache) setCapacity(capacity int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.capacity = capacity
	c.evict()
}

func (c *webcryptoKeyCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.entries = make(map[string]*list.Element)
}

func wcDataError(msg string) error   { return fmt.Errorf("DataError: %s", msg) }
func wcOpError(msg string) error     { return fmt.Errorf("OperationError: %s", msg) }
func wcSyntaxError(msg string) error { return fmt.Errorf("SyntaxError: %s", msg) }

func wcBytes(v any) ([]byte, error) {
	b, ok := v.([]byte)
	if !ok {
		return nil, fmt.Errorf("TypeError: BufferSource required")
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out, nil
}

func wcString(v any) string  { s, _ := v.(string); return s }
func wcNumber(v any) float64 { n, _ := v.(float64); return n }
func wcBool(v any) bool      { b, _ := v.(bool); return b }

func b64uEncode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func b64uDecode(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return b, err == nil
}

func bigIntBytes(i *big.Int) []byte {
	if i == nil {
		return nil
	}
	return i.Bytes()
}

func fixedBytes(i *big.Int, size int) []byte {
	out := make([]byte, size)
	b := i.Bytes()
	if len(b) <= size {
		copy(out[size-len(b):], b)
		return out
	}
	copy(out, b[len(b)-size:])
	return out
}

func curveByName(name string) elliptic.Curve {
	switch name {
	case "P-256":
		return elliptic.P256()
	case "P-384":
		return elliptic.P384()
	case "P-521":
		return elliptic.P521()
	}
	return nil
}

func ecdhCurveByName(name string) ecdh.Curve {
	switch name {
	case "P-256":
		return ecdh.P256()
	case "P-384":
		return ecdh.P384()
	case "P-521":
		return ecdh.P521()
	case "X25519":
		return ecdh.X25519()
	}
	return nil
}

func curveSize(name string) int {
	switch name {
	case "P-256":
		return 32
	case "P-384":
		return 48
	case "P-521":
		return 66
	}
	return 0
}

func ecPointUncompressed(curve elliptic.Curve, x, y *big.Int) []byte {
	return elliptic.Marshal(curve, x, y)
}

func ecParsePublic(curve elliptic.Curve, data []byte) (*ecdsa.PublicKey, error) {
	x, y := elliptic.Unmarshal(curve, data)
	if x == nil {
		return nil, wcDataError("the EC public key point is invalid")
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

func ecdsaToECDHPrivate(k *ecdsa.PrivateKey) (*ecdh.PrivateKey, error) {
	name := ecCurveName(k.Curve)
	curve := ecdhCurveByName(name)
	if curve == nil {
		return nil, wcDataError("unsupported ECDH curve")
	}
	return curve.NewPrivateKey(fixedBytes(k.D, curveSize(name)))
}

func ecdsaToECDHPublic(k *ecdsa.PublicKey) (*ecdh.PublicKey, error) {
	name := ecCurveName(k.Curve)
	c := ecdhCurveByName(name)
	ec := curveByName(name)
	if c == nil || ec == nil {
		return nil, wcDataError("unsupported ECDH curve")
	}
	return c.NewPublicKey(ecPointUncompressed(ec, k.X, k.Y))
}

func ecdhToECDSAPrivate(k *ecdh.PrivateKey) (*ecdsa.PrivateKey, error) {
	name := ecCurveNameFromECDH(k.Curve())
	curve := curveByName(name)
	if curve == nil {
		return nil, wcDataError("unsupported ECDH curve")
	}
	d := new(big.Int).SetBytes(k.Bytes())
	x, y := curve.ScalarBaseMult(k.Bytes())
	return &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y}, D: d}, nil
}

func ecCurveName(c elliptic.Curve) string {
	if c == nil {
		return ""
	}
	switch c {
	case elliptic.P256():
		return "P-256"
	case elliptic.P384():
		return "P-384"
	case elliptic.P521():
		return "P-521"
	}
	// Go's nistec-backed curves do not always compare equal by interface value.
	params := c.Params()
	if params == nil {
		return ""
	}
	switch params.BitSize {
	case 256:
		return "P-256"
	case 384:
		return "P-384"
	case 521:
		return "P-521"
	}
	return ""
}

func ecCurveNameFromECDH(c ecdh.Curve) string {
	// There is no public interface for a curve name; use bit sizes and X25519.
	if c == ecdh.X25519() {
		return "X25519"
	}
	if c == ecdh.P256() {
		return "P-256"
	}
	if c == ecdh.P384() {
		return "P-384"
	}
	if c == ecdh.P521() {
		return "P-521"
	}
	return ""
}

func parseCSVSet(s string) map[string]bool {
	out := make(map[string]bool)
	if s == "" {
		return out
	}
	for _, p := range strings.Split(s, ",") {
		out[p] = true
	}
	return out
}

func jwkString(j map[string]any, name string) (string, bool) {
	v, ok := j[name]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func jwkRequiredBytes(j map[string]any, name string) ([]byte, error) {
	s, ok := jwkString(j, name)
	if !ok || s == "" {
		return nil, wcDataError("missing required JWK member " + name)
	}
	b, ok := b64uDecode(s)
	if !ok {
		return nil, wcDataError("invalid base64url in JWK member " + name)
	}
	return b, nil
}

func checkJWKCommon(j map[string]any, kty string, extractable bool, usagesCSV string) error {
	got, ok := jwkString(j, "kty")
	if !ok || got == "" {
		return wcDataError("missing required JWK member kty")
	}
	if got != kty {
		return wcDataError("JWK kty does not match the key type")
	}
	if ext, present := j["ext"]; present {
		if b, ok := ext.(bool); ok && !b && extractable {
			return wcDataError("the key is not extractable")
		}
	}
	usages := parseCSVSet(usagesCSV)
	if use, present := jwkString(j, "use"); present && use != "" {
		validUse := false
		switch use {
		case "sig":
			validUse = true
			for u := range usages {
				if u != "sign" && u != "verify" {
					validUse = false
				}
			}
		case "enc":
			validUse = true
			for u := range usages {
				switch u {
				case "encrypt", "decrypt", "wrapKey", "unwrapKey":
				default:
					validUse = false
				}
			}
		}
		if !validUse {
			return wcDataError("JWK use is inconsistent with the key usages")
		}
	}
	if rawOps, present := j["key_ops"]; present {
		list, ok := rawOps.([]any)
		if !ok {
			return wcDataError("JWK key_ops must be an array")
		}
		seen := make(map[string]bool)
		valid := map[string]bool{
			"encrypt": true, "decrypt": true, "sign": true, "verify": true,
			"deriveKey": true, "deriveBits": true, "wrapKey": true, "unwrapKey": true,
		}
		ops := make(map[string]bool)
		for _, item := range list {
			s, ok := item.(string)
			if !ok || !valid[s] || seen[s] {
				return wcDataError("JWK key_ops is invalid")
			}
			seen[s] = true
			ops[s] = true
		}
		for u := range usages {
			if !ops[u] {
				return wcDataError("JWK key_ops does not permit the requested usages")
			}
		}
	}
	return nil
}

func rsaPublicExponentBytes(e int) []byte {
	return new(big.Int).SetInt64(int64(e)).Bytes()
}

// rsaPublicExponentArray is the BigInteger of an RSA public exponent as the
// numbers of its bytes, the form a Uint8Array takes in JSON.
func rsaPublicExponentArray(e int) []int {
	b := rsaPublicExponentBytes(e)
	out := make([]int, len(b))
	for i, x := range b {
		out[i] = int(x)
	}
	return out
}

// jwaHashSuffix is what names hash in JSON Web Algorithms' alg values ("256"
// in "RS256" and "HS256"): SHA-1 and SHA-2 have one, other hashes none.
func jwaHashSuffix(hash string) string {
	switch hash {
	case "SHA-1", "SHA-256", "SHA-384", "SHA-512":
		return strings.TrimPrefix(hash, "SHA-")
	}
	return ""
}

// rsaAlgExpected is the alg of an RSA key of algorithm alg and hash, or ""
// when there is none.
func rsaAlgExpected(alg, hash string) string {
	bits := jwaHashSuffix(hash)
	if bits == "" {
		return ""
	}
	switch alg {
	case "RSASSA-PKCS1-v1_5":
		return "RS" + bits
	case "RSA-PSS":
		return "PS" + bits
	case "RSA-OAEP":
		if hash == "SHA-1" {
			return "RSA-OAEP"
		}
		return "RSA-OAEP-" + bits
	}
	return ""
}

func symmetricJWKAlgExpected(alg string, bits int) string {
	if alg == "AES-OCB" {
		return "A" + strconv.Itoa(bits) + "OCB"
	}
	if alg == "ChaCha20-Poly1305" {
		return "C20P"
	}
	if alg == "KMAC128" {
		return "K128"
	}
	if alg == "KMAC256" {
		return "K256"
	}
	return aesAlgExpected(alg, bits)
}

func aesAlgExpected(alg string, bits int) string {
	suffix := map[string]string{"AES-CTR": "CTR", "AES-CBC": "CBC", "AES-GCM": "GCM", "AES-KW": "KW"}[alg]
	if suffix == "" {
		return ""
	}
	return fmt.Sprintf("A%d%s", bits, suffix)
}

// hmacAlgExpected is the alg of an HMAC key with hash, or "" when there is
// none.
func hmacAlgExpected(hash string) string {
	bits := jwaHashSuffix(hash)
	if bits == "" {
		return ""
	}
	return "HS" + bits
}

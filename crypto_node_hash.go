package ramune

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding"
	"fmt"
	"hash"
	"strings"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/blake2s"
	"golang.org/x/crypto/ripemd160"
)

// The digest names OpenSSL spells with dashes normalize here. The lists the
// binding reports use Node's lowercase provider names, while lookups accept
// the aliases Node accepts.
func canonicalDigestName(name string) string {
	n := strings.ToLower(name)
	n = strings.ReplaceAll(n, "_", "-")
	if strings.HasPrefix(n, "rsa-") {
		n = strings.TrimPrefix(n, "rsa-")
	}
	n = strings.TrimSuffix(n, "withrsaencryption")
	n = strings.TrimSuffix(n, "withrsa")
	if strings.HasPrefix(n, "sha2-") {
		n = "sha" + strings.TrimPrefix(n, "sha2-")
	}
	if strings.HasPrefix(n, "sha-") {
		n = "sha" + strings.TrimPrefix(n, "sha-")
	}
	switch n {
	case "ripemd", "rmd160", "ripemd-160":
		return "ripemd160"
	case "blake2b-512":
		return "blake2b512"
	case "blake2s-256":
		return "blake2s256"
	case "shake-128":
		return "shake128"
	case "shake-256":
		return "shake256"
	case "md5sha1":
		return "md5-sha1"
	case "sha1-2":
		return "sha1"
	case "sha512-224", "sha512/224":
		return "sha512-224"
	case "sha512-256", "sha512/256":
		return "sha512-256"
	}
	return n
}

// cryptoDigestTable is the single list of the digests the numeric binding
// operations know. The index is the id used across the JSC/Ekuma boundary.
var cryptoDigestTable = []string{
	"",
	"md5",
	"sha1",
	"sha224",
	"sha256",
	"sha384",
	"sha512",
	"sha512-224",
	"sha512-256",
	"sha3-224",
	"sha3-256",
	"sha3-384",
	"sha3-512",
	"ripemd160",
	"blake2b512",
	"blake2s256",
	"md5-sha1",
	"shake128",
	"shake256",
}

func cryptoDigestID(name string) int {
	canonical := canonicalDigestName(name)
	for id, digest := range cryptoDigestTable {
		if digest == canonical {
			return id
		}
	}
	return -1
}

func cryptoDigestNameByID(id int) string {
	if id <= 0 || id >= len(cryptoDigestTable) {
		return ""
	}
	return cryptoDigestTable[id]
}

func cryptoDigestArg(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x >= 1 && x <= 18 {
			return cryptoDigestNameByID(int(x))
		}
	}
	return ""
}

type digestFactory struct {
	name   string
	xof    bool
	xofLen int
	newFn  func() hash.Hash
}

func cryptoHashFactory(name string) (digestFactory, bool, int, error) {
	n := canonicalDigestName(name)
	fixed := func(size int, fn func() hash.Hash) (digestFactory, bool, int, error) {
		return digestFactory{name: n, newFn: fn}, false, size, nil
	}
	switch n {
	case "md5":
		return fixed(16, md5.New)
	case "sha1":
		return fixed(20, sha1.New)
	case "sha224":
		return fixed(28, sha256.New224)
	case "sha256":
		return fixed(32, sha256.New)
	case "sha384":
		return fixed(48, sha512.New384)
	case "sha512":
		return fixed(64, sha512.New)
	case "sha512-224":
		return fixed(28, sha512.New512_224)
	case "sha512-256":
		return fixed(32, sha512.New512_256)
	case "sha3-224":
		return fixed(28, func() hash.Hash { return sha3.New224() })
	case "sha3-256":
		return fixed(32, func() hash.Hash { return sha3.New256() })
	case "sha3-384":
		return fixed(48, func() hash.Hash { return sha3.New384() })
	case "sha3-512":
		return fixed(64, func() hash.Hash { return sha3.New512() })
	case "ripemd160":
		return fixed(20, ripemd160.New)
	case "blake2b512":
		return fixed(64, func() hash.Hash { h, _ := blake2b.New512(nil); return h })
	case "blake2s256":
		return fixed(32, func() hash.Hash { h, _ := blake2s.New256(nil); return h })
	case "md5-sha1":
		return fixed(36, newMD5SHA1Hash)
	case "shake128":
		return digestFactory{name: n, xof: true}, true, 16, nil
	case "shake256":
		return digestFactory{name: n, xof: true}, true, 32, nil
	}
	return digestFactory{}, false, 0, cryptoErr("Digest method not supported", "", "", "")
}

type md5sha1Hash struct {
	a, b hash.Hash
}

func newMD5SHA1Hash() hash.Hash { return &md5sha1Hash{md5.New(), sha1.New()} }
func (h *md5sha1Hash) Write(p []byte) (int, error) {
	h.a.Write(p)
	h.b.Write(p)
	return len(p), nil
}
func (h *md5sha1Hash) Sum(b []byte) []byte {
	b = h.a.Sum(b)
	return h.b.Sum(b)
}
func (h *md5sha1Hash) Reset()         { h.a.Reset(); h.b.Reset() }
func (h *md5sha1Hash) Size() int      { return 36 }
func (h *md5sha1Hash) BlockSize() int { return 64 }

func (h *md5sha1Hash) MarshalBinary() ([]byte, error) {
	a, err := h.a.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return nil, err
	}
	b, err := h.b.(encoding.BinaryMarshaler).MarshalBinary()
	if err != nil {
		return nil, err
	}
	out := make([]byte, 8+len(a)+len(b))
	putLen(out[0:4], len(a))
	putLen(out[4:8], len(b))
	copy(out[8:], a)
	copy(out[8+len(a):], b)
	return out, nil
}

func (h *md5sha1Hash) UnmarshalBinary(data []byte) error {
	if len(data) < 8 {
		return fmt.Errorf("invalid md5-sha1 state")
	}
	la, lb := getLen(data[0:4]), getLen(data[4:8])
	if len(data) != 8+la+lb {
		return fmt.Errorf("invalid md5-sha1 state")
	}
	h.a = md5.New()
	h.b = sha1.New()
	if err := h.a.(encoding.BinaryUnmarshaler).UnmarshalBinary(data[8 : 8+la]); err != nil {
		return err
	}
	return h.b.(encoding.BinaryUnmarshaler).UnmarshalBinary(data[8+la:])
}

func putLen(b []byte, n int) {
	b[0] = byte(n >> 24)
	b[1] = byte(n >> 16)
	b[2] = byte(n >> 8)
	b[3] = byte(n)
}
func getLen(b []byte) int { return int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3]) }

type nodeHash struct {
	factory digestFactory
	outlen  int
	h       hash.Hash
	xof     *sha3.SHAKE
	// replay is the input of implementations without binary state. It is
	// only populated when copy needs it.
	replay []byte
}

func newNodeHash(name string, xofLen int) (*nodeHash, error) {
	f, xof, deflen, err := cryptoHashFactory(name)
	if err != nil {
		return nil, err
	}
	outlen := xofLen
	if xof {
		if outlen < 0 {
			outlen = deflen
		}
		return &nodeHash{factory: f, outlen: outlen, xof: newShake(nDigestCanonical(f.name))}, nil
	}
	nh := &nodeHash{factory: f, outlen: deflen, h: f.newFn()}
	if f.name == "ripemd160" {
		nh.replay = []byte{}
	}
	return nh, nil
}

func nDigestCanonical(n string) string { return canonicalDigestName(n) }

func newShake(name string) *sha3.SHAKE {
	if name == "shake128" {
		return sha3.NewSHAKE128()
	}
	return sha3.NewSHAKE256()
}

func (h *nodeHash) update(p []byte) error {
	if h.xof != nil {
		h.xof.Write(p)
	} else {
		h.h.Write(p)
	}
	if h.replay != nil {
		h.replay = append(h.replay, p...)
	}
	return nil
}

func (h *nodeHash) digest() ([]byte, error) {
	if h.xof != nil {
		out := make([]byte, h.outlen)
		_, err := h.xof.Read(out)
		return out, err
	}
	return h.h.Sum(nil), nil
}

func (h *nodeHash) copy() (*nodeHash, error) {
	out := &nodeHash{factory: h.factory, outlen: h.outlen}
	if h.xof != nil {
		data, err := h.xof.MarshalBinary()
		if err != nil {
			return nil, err
		}
		out.xof = newShake(h.factory.name)
		if err := out.xof.UnmarshalBinary(data); err != nil {
			return nil, err
		}
		return out, nil
	}
	if cloner, ok := h.h.(hash.Cloner); ok {
		c, err := cloner.Clone()
		if err == nil {
			out.h = c
			return out, nil
		}
	}
	if marshaler, ok := h.h.(encoding.BinaryMarshaler); ok {
		if data, err := marshaler.MarshalBinary(); err == nil {
			nh := h.factory.newFn()
			if un, ok := nh.(encoding.BinaryUnmarshaler); ok && un.UnmarshalBinary(data) == nil {
				out.h = nh
				return out, nil
			}
		}
	}
	if h.replay != nil {
		nh := h.factory.newFn()
		nh.Write(h.replay)
		out.h = nh
		out.replay = append([]byte(nil), h.replay...)
		return out, nil
	}
	return nil, cryptoErr("Hash copy is not supported for this digest", "", "", "")
}

func cryptoOneShotHash(name string, data []byte, xofLen int) ([]byte, error) {
	h, err := newNodeHash(name, xofLen)
	if err != nil {
		return nil, err
	}
	h.update(data)
	return h.digest()
}

func cryptoOneShotHmac(name string, key, data []byte) ([]byte, error) {
	h, err := newNodeHmac(name, key)
	if err != nil {
		return nil, err
	}
	h.update(data)
	return h.digest()
}

func newNodeHmac(name string, key []byte) (*nodeHash, error) {
	n := canonicalDigestName(name)
	f, xof, _, err := cryptoHashFactory(n)
	if err != nil {
		return nil, err
	}
	if xof {
		return nil, cryptoErr("Digest method not supported", "", "", "")
	}
	return &nodeHash{factory: f, h: hmacNew(f.newFn, key)}, nil
}

func hmacNew(fn func() hash.Hash, key []byte) hash.Hash { return hmac.New(fn, key) }

func cryptoPBKDF2(password, salt []byte, iterations, keylen int, digest string) ([]byte, error) {
	f, xof, _, err := cryptoHashFactory(digest)
	if err != nil {
		return nil, err
	}
	if xof {
		return nil, cryptoErr("Digest method not supported", "", "", "")
	}
	return pbkdf2.Key[hash.Hash](f.newFn, string(password), salt, iterations, keylen)
}

func cryptoHKDF(digest string, key, salt, info []byte, length int) ([]byte, error) {
	f, xof, _, err := cryptoHashFactory(digest)
	if err != nil {
		return nil, err
	}
	if xof {
		return nil, cryptoErr("Digest method not supported", "", "", "")
	}
	return hkdf.Key[hash.Hash](f.newFn, key, salt, string(info), length)
}

func cryptoHashesList() jsArray {
	// Node's provider order, restricted to the digests this port implements.
	items := []string{
		"RSA-MD5", "RSA-RIPEMD160", "RSA-SHA1", "RSA-SHA1-2", "RSA-SHA224", "RSA-SHA256",
		"RSA-SHA3-224", "RSA-SHA3-256", "RSA-SHA3-384", "RSA-SHA3-512", "RSA-SHA384", "RSA-SHA512",
		"RSA-SHA512/224", "RSA-SHA512/256",
		"blake2b-512", "blake2b512", "blake2s-256", "blake2s256",
		"md5", "md5-sha1", "md5WithRSAEncryption",
		"ripemd", "ripemd-160", "ripemd160", "ripemd160WithRSA", "rmd160",
		"sha-1", "sha-224", "sha-256", "sha-384", "sha-512", "sha-512/224", "sha-512/256",
		"sha1", "sha1WithRSAEncryption", "sha2-224", "sha2-256", "sha2-384", "sha2-512", "sha2-512/224", "sha2-512/256",
		"sha224", "sha224WithRSAEncryption", "sha256", "sha256WithRSAEncryption",
		"sha3-224", "sha3-256", "sha3-384", "sha3-512",
		"sha384", "sha384WithRSAEncryption", "sha512", "sha512-224", "sha512-224WithRSAEncryption",
		"sha512-256", "sha512-256WithRSAEncryption", "sha512WithRSAEncryption",
		"shake-128", "shake-256", "shake128", "shake256",
	}
	out := jsArray{}
	for _, s := range items {
		out = append(out, s)
	}
	return out
}

func cryptoMacsList() jsArray { return jsArray{"hmac"} }
func cryptoCurvesList() jsArray {
	return jsArray{"prime256v1", "secp224r1", "secp384r1", "secp521r1"}
}

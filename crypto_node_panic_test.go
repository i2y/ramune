package ramune

import (
	"crypto/dsa"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/mlkem"
	crand "crypto/rand"
	"crypto/rsa"
	"math/big"
	"testing"
)

type cryptoPanicKey struct {
	name string
	priv *nodeAsymKey
	pub  *nodeAsymKey
}

func cryptoPanicKeyset(t *testing.T) []cryptoPanicKey {
	t.Helper()
	var out []cryptoPanicKey
	add := func(name string, k *nodeAsymKey, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("making %s fixture: %v", name, err)
		}
		out = append(out, cryptoPanicKey{name: name, priv: k, pub: publicOnlyNodeKey(k)})
	}

	rsaPriv, err := rsa.GenerateKey(crand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	rsaNode, rsaErr := makeRSAKey(rsaPriv, nil)
	add("rsa", rsaNode, rsaErr)
	pssParams, err := marshalPSSAlgorithmParameters("sha256", "sha256", 16)
	if err != nil {
		t.Fatal(err)
	}
	pssNode, pssErr := makeRSAPSSKey(rsaPriv, nil, pssParams)
	add("rsa-pss", pssNode, pssErr)

	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecNode, ecErr := makeECKey(ecPriv, nil)
	add("ec", ecNode, ecErr)

	dsaParams := new(dsa.Parameters)
	if err := dsa.GenerateParameters(dsaParams, crand.Reader, dsa.L1024N160); err != nil {
		t.Fatal(err)
	}
	dsaPriv := new(dsa.PrivateKey)
	dsaPriv.Parameters = *dsaParams
	if err := dsa.GenerateKey(dsaPriv, crand.Reader); err != nil {
		t.Fatal(err)
	}
	dsaNode, dsaErr := makeDSAKey(dsaPriv)
	add("dsa", dsaNode, dsaErr)

	p, _ := new(big.Int).SetString("ffffffffffffffc5", 16)
	g := big.NewInt(2)
	x := big.NewInt(5)
	y := new(big.Int).Exp(g, x, p)
	dhNode, dhErr := makeDHKey(p, g, nil, x, y)
	add("dh", dhNode, dhErr)

	_, edPriv, err := ed25519.GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edNode, edErr := makeSimplePrivateKey(edPriv, oidEd25519)
	add("ed25519", edNode, edErr)
	xPriv, err := ecdh.X25519().GenerateKey(crand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	xNode, xErr := makeSimplePrivateKey(xPriv, oidX25519)
	add("x25519", xNode, xErr)
	mlPriv, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}
	mlNode, mlErr := makeSimplePrivateKey(mlPriv, oidMLDSA44)
	add("ml-dsa-44", mlNode, mlErr)
	kemPriv, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatal(err)
	}
	kemNode, kemErr := makeMLKEMPrivate(oidMLKEM768, kemPriv.Bytes())
	add("ml-kem-768", kemNode, kemErr)
	kem512, err := generateMLKEMKey("ml-kem-512")
	if err != nil {
		t.Fatal(err)
	}
	kem512Node, kem512Err := makeMLKEMPrivate(oidMLKEM512, kem512.Bytes())
	add("ml-kem-512", kem512Node, kem512Err)
	return out
}

func callCryptoNoPanic(t *testing.T, m *cryptoNodeManager, op string, args []any) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s panicked: %v", op, r)
		}
	}()
	_, _ = m.call(op, args)
}

func mutateCryptoArgs(args []any) [][]any {
	variants := [][]any{append([]any(nil), args...)}
	replacements := [][]byte{{}, {0}, {0xff, 0x30, 0x82, 1, 2, 3}}
	for i, v := range args {
		b, ok := v.([]byte)
		if !ok {
			continue
		}
		for _, repl := range replacements {
			cp := append([]any(nil), args...)
			cp[i] = append([]byte(nil), repl...)
			variants = append(variants, cp)
		}
		if len(b) > 1 {
			cp := append([]any(nil), args...)
			cp[i] = append([]byte(nil), b[:len(b)/2]...)
			variants = append(variants, cp)
		}
	}
	return variants
}

func callCryptoVariantsNoPanic(t *testing.T, m *cryptoNodeManager, op string, args []any) {
	t.Helper()
	for _, variant := range mutateCryptoArgs(args) {
		callCryptoNoPanic(t, m, op, variant)
	}
}

func TestCryptoNodeNativeNoPanics(t *testing.T) {
	m := &cryptoNodeManager{streams: map[int]*cryptoStream{}, keyCache: newCryptoNodeKeyCache()}

	// Non-key operations. Numeric inputs stay valid; the byte inputs are
	// mutated below. Errors are expected and ignored, panics are not.
	nonKey := []struct {
		op   string
		args []any
	}{
		{"onComplete", []any{nil}},
		{"free", []any{float64(0)}},
		{"hashValid", []any{"sha256"}},
		{"hashID", []any{"sha256"}},
		{"hashNew", []any{"sha256", float64(0)}},
		{"hashOneShot", []any{"sha256", []byte("abc"), float64(0), nil}},
		{"hmacNew", []any{"sha256", []byte("key")}},
		{"hmacOneShot", []any{"sha256", []byte("key"), []byte("abc"), nil}},
		{"randomBytes", []any{float64(8)}},
		{"randomBytesJob", []any{float64(cryptoJobSync), float64(8)}},
		{"primeJob", []any{float64(cryptoJobSync), float64(8), false, []byte{}, []byte{}}},
		{"checkPrimeJob", []any{float64(cryptoJobSync), []byte{17}, float64(1)}},
		{"pbkdf2Job", []any{float64(cryptoJobSync), []byte("pass"), []byte("salt"), float64(1), float64(8), "sha256"}},
		{"scryptJob", []any{float64(cryptoJobSync), []byte("pass"), []byte("salt"), float64(2), float64(1), float64(1), float64(1024), float64(8)}},
		{"hkdfJob", []any{float64(cryptoJobSync), "sha256", []byte("key"), []byte("salt"), []byte("info"), float64(8)}},
		{"argon2Job", []any{float64(cryptoJobSync), float64(2), []byte("pass"), []byte("12345678"), float64(1), float64(8), float64(8), float64(1), []byte{}, []byte{}}},
		{"timingSafeEqual", []any{[]byte("a"), []byte("a")}},
		{"cipherNew", []any{"aes-128-cbc", true, make([]byte, 16), make([]byte, 16), float64(0), true}},
		{"keyImport", []any{float64(nodeKeyTypePublic), []byte{}, float64(nodeKeyFormatDER), float64(nodeKeyEncodingSPKI), []byte{}, ""}},
		{"rsaKeyGenJob", []any{float64(cryptoJobSync), float64(0), float64(512), float64(3), "", "", float64(0), false}},
		{"dsaKeyGenJob", []any{float64(cryptoJobSync), float64(512), float64(160)}},
		{"ecKeyGenJob", []any{float64(cryptoJobSync), "P-256"}},
		{"namedKeyGenJob", []any{float64(cryptoJobSync), "ed25519"}},
		{"dhKeyGenJob", []any{float64(cryptoJobSync), "", []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc5}, float64(2), float64(64)}},
		{"secretKeyGenJob", []any{float64(cryptoJobSync), float64(128)}},
		{"dhGroupPrime", []any{"modp14"}},
		{"dhNewPrime", []any{float64(64)}},
		{"dhPublicKey", []any{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc5}, []byte{2}, []byte{5}}},
		{"dhGenerateKeys", []any{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc5}, []byte{2}}},
		{"dhComputeSecret", []any{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc5}, []byte{5}, []byte{2}}},
		{"dhCheck", []any{[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xc5}, []byte{2}}},
		{"ecdhGenerateKeys", []any{"prime256v1"}},
		{"ecdhPublic", []any{"prime256v1", make([]byte, 32), float64(4)}},
		{"ecdhComputeSecret", []any{"prime256v1", make([]byte, 32), []byte{4}}},
		{"ecdhConvertKey", []any{"prime256v1", []byte{4}, float64(4)}},
		{"cipherInfo", []any{"aes-128-cbc"}},
		{"lists", []any{}},
		{"stateCount", []any{}},
	}
	for _, tc := range nonKey {
		callCryptoVariantsNoPanic(t, m, tc.op, tc.args)
	}

	// Streaming operations use a valid handle and then mutations of their byte
	// payloads. A fresh handle for each variant also exercises final twice.
	for _, variant := range mutateCryptoArgs([]any{[]byte("data")}) {
		h, err := newNodeHash("sha256", 0)
		if err != nil {
			t.Fatal(err)
		}
		id := m.alloc(&cryptoStream{kind: "hash", hash: h})
		callCryptoNoPanic(t, m, "hashUpdate", []any{float64(id), variant[0]})
		callCryptoNoPanic(t, m, "hashCopy", []any{float64(id)})
		callCryptoNoPanic(t, m, "hashDigest", []any{float64(id), nil})
	}
	for _, variant := range mutateCryptoArgs([]any{[]byte("data"), []byte("aad"), []byte("0123456789abcdef")}) {
		c, err := newNodeCipher("aes-128-gcm", true, make([]byte, 16), make([]byte, 12), 16, true)
		if err != nil {
			t.Fatal(err)
		}
		id := m.alloc(&cryptoStream{kind: "cipher", cipher: c})
		callCryptoNoPanic(t, m, "cipherSetAAD", []any{float64(id), variant[1], float64(-1)})
		callCryptoNoPanic(t, m, "cipherUpdate", []any{float64(id), variant[0]})
		callCryptoNoPanic(t, m, "cipherGetAuthTag", []any{float64(id)})
		callCryptoNoPanic(t, m, "cipherSetAuthTag", []any{float64(id), variant[2]})
		callCryptoNoPanic(t, m, "cipherSetAutoPadding", []any{float64(id), true})
		callCryptoNoPanic(t, m, "cipherFinal", []any{float64(id)})
	}

	for _, fixture := range cryptoPanicKeyset(t) {
		for _, key := range []struct {
			label string
			k     *nodeAsymKey
		}{{fixture.name + " private", fixture.priv}, {fixture.name + " public", fixture.pub}} {
			k := key.k
			keyOps := []struct {
				op   string
				args []any
			}{
				{"keyExport", []any{k.privateDER != nil, k.typ, k.publicDER, k.privateDER, float64(nodeKeyFormatDER), float64(nodeKeyEncodingPKCS8), "", []byte{}}},
				{"keyExportJWK", []any{k.typ, k.publicDER, k.privateDER}},
				{"keyDetails", []any{k.typ, k.publicDER, k.privateDER}},
				{"keyEquals", []any{k.typ, k.publicDER, k.privateDER, nil, k.typ, k.publicDER, k.privateDER}},
				{"keyRaw", []any{"public", k.typ, k.publicDER, k.privateDER, float64(4)}},
				{"keyRaw", []any{"private", k.typ, k.publicDER, k.privateDER, float64(4)}},
				{"keyRaw", []any{"seed", k.typ, k.publicDER, k.privateDER, float64(4)}},
				{"keyPublic", []any{k.typ, k.publicDER, k.privateDER}},
				{"signOnce", []any{k.typ, k.publicDER, k.privateDER, []byte("data"), "sha256", float64(-999), float64(0), float64(0), []byte{}, make([]byte, 64), k.privateDER != nil}},
				{"rsaCrypt", []any{k.privateDER != nil, true, k.typ, k.publicDER, k.privateDER, []byte("data"), float64(1), "sha256", []byte{}, ""}},
				{"dhBitsJob", []any{float64(cryptoJobSync), nil, k.typ, k.publicDER, k.privateDER, k.typ, k.publicDER, k.privateDER}},
			}
			for _, tc := range keyOps {
				t.Run(key.label+"/"+tc.op, func(t *testing.T) {
					callCryptoVariantsNoPanic(t, m, tc.op, tc.args)
				})
			}
			signing := k.privateDER != nil
			t.Run(key.label+"/signJob", func(t *testing.T) {
				args := []any{float64(cryptoJobSync), k.typ, k.publicDER, k.privateDER, []byte("data"), "sha256", float64(-999), float64(0), float64(0), []byte{}, make([]byte, 64), signing}
				callCryptoVariantsNoPanic(t, m, "signJob", args)
			})
		}
	}
}

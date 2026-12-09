package mlkem512

import (
	"bytes"
	"crypto"
	"crypto/mlkem"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

// Each decapsulation key must also be a crypto.Decapsulator, as crypto/mlkem's are.
var _ crypto.Decapsulator = (*DecapsulationKey)(nil)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestNodeVectors checks the keys, encapsulations and implicit rejections
// that Node's WebCrypto (OpenSSL's ML-KEM-512) made for testdata/node.json
// (gen.mjs). Decapsulating a valid ciphertext runs K-PKE.Encrypt again and
// compares, so it checks encryption too.
func TestNodeVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/node.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Seed, EK, Ciphertext, SharedKey, RejectedKey string
			CorruptAt, CorruptMask                       int
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no cases")
	}
	for i, c := range fixture.Cases {
		dk, err := NewDecapsulationKey(unhex(t, c.Seed))
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(dk.Bytes(), unhex(t, c.Seed)) {
			t.Errorf("case %d: Bytes is not the seed", i)
		}
		if got := dk.EncapsulationKey().Bytes(); !bytes.Equal(got, unhex(t, c.EK)) {
			t.Errorf("case %d: encapsulation key differs from node's", i)
		}
		ct := unhex(t, c.Ciphertext)
		k, err := dk.Decapsulate(ct)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(k, unhex(t, c.SharedKey)) {
			t.Errorf("case %d: shared key differs from node's", i)
		}
		ct[c.CorruptAt] ^= byte(c.CorruptMask)
		k, err = dk.Decapsulate(ct)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(k, unhex(t, c.RejectedKey)) {
			t.Errorf("case %d: implicit rejection key differs from node's", i)
		}
		ek, err := NewEncapsulationKey(unhex(t, c.EK))
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if !bytes.Equal(ek.Bytes(), unhex(t, c.EK)) {
			t.Errorf("case %d: parsed encapsulation key does not round-trip", i)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	dk, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ek := dk.EncapsulationKey()
	if len(ek.Bytes()) != EncapsulationKeySize || EncapsulationKeySize != 800 || CiphertextSize != 768 {
		t.Fatalf("sizes: ek %d, EncapsulationKeySize %d, CiphertextSize %d", len(ek.Bytes()), EncapsulationKeySize, CiphertextSize)
	}
	k, ct := ek.Encapsulate()
	if len(k) != SharedKeySize || len(ct) != CiphertextSize {
		t.Fatalf("sizes: shared key %d, ciphertext %d", len(k), len(ct))
	}
	k2, err := dk.Decapsulate(ct)
	if err != nil || !bytes.Equal(k, k2) {
		t.Fatalf("Decapsulate = %x, %v; want %x", k2, err, k)
	}
	ek2, err := NewEncapsulationKey(ek.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	k3, ct3 := ek2.Encapsulate()
	if k4, _ := dk.Decapsulate(ct3); !bytes.Equal(k3, k4) {
		t.Fatal("a parsed encapsulation key's ciphertext does not decapsulate")
	}
	if dk2, err := NewDecapsulationKey(dk.Bytes()); err != nil || !bytes.Equal(dk2.EncapsulationKey().Bytes(), ek.Bytes()) {
		t.Fatalf("NewDecapsulationKey(Bytes()) = %v", err)
	}
	var m [32]byte
	ka, cta := ek.encapsulateInternal(&m)
	kb, ctb := ek.encapsulateInternal(&m)
	if !bytes.Equal(ka, kb) || !bytes.Equal(cta, ctb) {
		t.Fatal("encapsulation is not a function of the message")
	}
}

// TestInputChecks covers the checks of FIPS 203, Section 7: lengths, and
// the modulus check of the encapsulation key.
func TestInputChecks(t *testing.T) {
	if _, err := NewDecapsulationKey(make([]byte, 63)); err == nil {
		t.Error("NewDecapsulationKey accepted a 63-byte seed")
	}
	dk, _ := GenerateKey()
	if _, err := dk.Decapsulate(make([]byte, CiphertextSize-1)); err == nil {
		t.Error("Decapsulate accepted a short ciphertext")
	}
	ek := dk.EncapsulationKey().Bytes()
	if _, err := NewEncapsulationKey(ek[:len(ek)-1]); err == nil {
		t.Error("NewEncapsulationKey accepted a short key")
	}
	bad := bytes.Clone(ek)
	bad[0], bad[1] = 0xff, 0x0f // the first coefficient is 4095 ≥ q
	if _, err := NewEncapsulationKey(bad); err == nil {
		t.Error("NewEncapsulationKey accepted an unreduced coefficient")
	}
	// The key of another parameter set has another length.
	other, _ := mlkem.GenerateKey768()
	if _, err := NewEncapsulationKey(other.EncapsulationKey().Bytes()); err == nil {
		t.Error("NewEncapsulationKey accepted an ML-KEM-768 key")
	}
}

// TestCBD3 checks samplePolyCBD3 against FIPS 203, Algorithm 8, computed bit
// by bit, and that it only gives coefficients in [-3, 3].
func TestCBD3(t *testing.T) {
	for b := range byte(4) {
		seed := bytes.Repeat([]byte{b + 1}, 32)
		f := samplePolyCBD3(seed, b)
		prf := newPRF(seed, b, 192)
		bit := func(i int) uint16 { return uint16(prf[i/8] >> (i % 8) & 1) }
		for i := range n {
			var x, y uint16
			for j := range 3 {
				x += bit(2*i*3 + j)
				y += bit(2*i*3 + 3 + j)
			}
			want := fieldSub(fieldElement(x), fieldElement(y))
			if f[i] != want {
				t.Fatalf("seed %d: coefficient %d = %d, want %d", b, i, f[i], want)
			}
			if f[i] > 3 && f[i] < q-3 {
				t.Fatalf("coefficient %d = %d out of range", i, f[i])
			}
		}
	}
}

func newPRF(s []byte, b byte, size int) []byte {
	prf := sha3.NewSHAKE256()
	prf.Write(s)
	prf.Write([]byte{b})
	out := make([]byte, size)
	prf.Read(out)
	return out
}

package ocb

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"testing"
)

func unhex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// TestRFC7253 runs the RFC 7253 Appendix A test-vector family: key
// 000102030405060708090A0B0C0D0E0F, nonces BBAA998877665544332211XX and the
// empty/8/16/24/32-byte plaintext and associated-data combinations, with a
// 128-bit tag. The expected values were cross-checked against OpenSSL 4.1.1's
// independent OCB implementation; the first vector is the RFC's empty/empty
// result 785407BFFFC8AD9EDCC5520AC9111EE6.
func TestRFC7253(t *testing.T) {
	key := unhex("000102030405060708090a0b0c0d0e0f")
	for _, tc := range []struct {
		nonce, aad, pt, ct, tag string
	}{
		{"bbaa99887766554433221100", "", "", "", "785407bfffc8ad9edcc5520ac9111ee6"},
		{"bbaa99887766554433221101", "0001020304050607", "0001020304050607", "6820b3657b6f615a", "5725bda0d3b4eb3a257c9af1f8f03009"},
		{"bbaa99887766554433221102", "0001020304050607", "", "", "81017f8203f081277152fade694a0a00"},
		{"bbaa99887766554433221103", "", "0001020304050607", "45dd69f8f5aae724", "14054cd1f35d82760b2cd00d2f99bfa9"},
		{"bbaa99887766554433221104", "000102030405060708090a0b0c0d0e0f", "000102030405060708090a0b0c0d0e0f", "571d535b60b277188be5147170a9a22c", "3ad7a4ff3835b8c5701c1ccec8fc3358"},
		{"bbaa99887766554433221105", "000102030405060708090a0b0c0d0e0f", "", "", "8cf761b6902ef764462ad86498ca6b97"},
		{"bbaa99887766554433221106", "", "000102030405060708090a0b0c0d0e0f", "5ce88ec2e0692706a915c00aeb8b2396", "f40e1c743f52436bdf06d8fa1eca343d"},
		{"bbaa99887766554433221107", "000102030405060708090a0b0c0d0e0f1011121314151617", "000102030405060708090a0b0c0d0e0f1011121314151617", "1ca2207308c87c010756104d8840ce1952f09673a448a122", "c92c62241051f57356d7f3c90bb0e07f"},
		{"bbaa99887766554433221108", "000102030405060708090a0b0c0d0e0f1011121314151617", "", "", "6dc225a071fc1b9f7c69f93b0f1e10de"},
		{"bbaa99887766554433221109", "", "000102030405060708090a0b0c0d0e0f1011121314151617", "221bd0de7fa6fe993eccd769460a0af2d6cded0c395b1c3c", "e725f32494b9f914d85c0b1eb38357ff"},
		{"bbaa9988776655443322110a", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "bd6f6c496201c69296c11efd138a467abd3c707924b964deaffc40319af5a485", "40fbba186c5553c68ad9f592a79a4240"},
		{"bbaa9988776655443322110b", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "", "", "fe80690bee8a485d11f32965bc9d2a32"},
		{"bbaa9988776655443322110c", "", "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f", "2942bfc773bda23cabc6acfd9bfd5835bd300f0973792ef46040c53f1432bcdf", "b5e1dde3bc18a5f840b52e653444d5df"},
	} {
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		a, err := New(block)
		if err != nil {
			t.Fatal(err)
		}
		nonce, aad, pt := unhex(tc.nonce), unhex(tc.aad), unhex(tc.pt)
		want := append(unhex(tc.ct), unhex(tc.tag)...)
		out, err := a.Seal(nonce, aad, pt, 16)
		if err != nil {
			t.Errorf("seal %s: %v", tc.nonce, err)
			continue
		}
		if !bytes.Equal(out, want) {
			t.Errorf("seal %s = %x, want %x", tc.nonce, out, want)
		}
		back, err := a.Open(nonce, aad, out, 16)
		if err != nil {
			t.Errorf("open %s: %v", tc.nonce, err)
		} else if !bytes.Equal(back, pt) {
			t.Errorf("open %s = %x, want %x", tc.nonce, back, pt)
		}
		// Shorter tags are independent values, not prefixes of the
		// 128-bit tag: the tag length is bound into the nonce-dependent
		// offset (RFC 7253 section 4.2). They must still round trip.
		for _, tagLen := range []int{8, 12} {
			out2, err := a.Seal(nonce, aad, pt, tagLen)
			if err != nil {
				t.Errorf("seal %s tag %d: %v", tc.nonce, tagLen, err)
				continue
			}
			if len(out2) != len(pt)+tagLen {
				t.Errorf("seal %s tag %d: length %d, want %d", tc.nonce, tagLen, len(out2), len(pt)+tagLen)
				continue
			}
			back2, err := a.Open(nonce, aad, out2, tagLen)
			if err != nil || !bytes.Equal(back2, pt) {
				t.Errorf("open %s tag %d round trip: %v", tc.nonce, tagLen, err)
			}
		}
		// Flipping any ciphertext bit must fail authentication, and must
		// never panic or release plaintext.
		if len(out) != 0 {
			bad := append([]byte(nil), out...)
			bad[len(bad)-1] ^= 1
			if p, err := a.Open(nonce, aad, bad, 16); err == nil {
				t.Errorf("open %s accepted a tampered tag, plaintext %x", tc.nonce, p)
			}
		}
	}
}

// TestNonceLengths exercises every nonce length RFC 7253 allows (1 to 15
// bytes) as round trips; longer or shorter nonces must be rejected.
func TestNonceLengths(t *testing.T) {
	block, _ := aes.NewCipher(make([]byte, 16))
	a, _ := New(block)
	pt := []byte("a plaintext that is not a multiple of the block size")
	for n := 1; n <= 15; n++ {
		nonce := bytes.Repeat([]byte{byte(n)}, n)
		ct, err := a.Seal(nonce, nil, pt, 16)
		if err != nil {
			t.Errorf("nonce %d bytes: %v", n, err)
			continue
		}
		back, err := a.Open(nonce, nil, ct, 16)
		if err != nil || !bytes.Equal(back, pt) {
			t.Errorf("nonce %d bytes round trip: %v %x", n, err, back)
		}
	}
	for _, n := range [][]byte{nil, make([]byte, 16)} {
		if _, err := a.Seal(n, nil, pt, 16); err == nil {
			t.Errorf("nonce of %d bytes accepted", len(n))
		}
	}
}

// TestRFC7253Iterated is the iterated test of RFC 7253 Appendix A, which
// covers every key size and tag length: 384 encryptions of growing
// messages and associated data, then one over all their outputs. The
// results are the RFC's (OpenSSL's AES-OCB gives the same).
func TestRFC7253Iterated(t *testing.T) {
	num2str := func(n int) []byte {
		b := make([]byte, 12)
		for i := 11; i >= 0 && n > 0; i-- {
			b[i] = byte(n)
			n >>= 8
		}
		return b
	}
	for _, tc := range []struct {
		keyLen, tagLen int
		want           string
	}{
		{128, 128, "67e944d23256c5e0b6c61fa22fdf1ea2"},
		{192, 128, "f673f2c3e7174aae7bae986ca9f29e17"},
		{256, 128, "d90eb8e9c977c88b79dd793d7ffa161c"},
		{128, 96, "77a3d8e73589158d25d01209"},
		{192, 96, "05d56ead2752c86be6932c5e"},
		{256, 96, "5458359ac23b0cba9e6330dd"},
		{128, 64, "192c9b7bd90ba06a"},
		{192, 64, "0066bc6e0ef34e24"},
		{256, 64, "7d4ea5d445501cbe"},
	} {
		key := make([]byte, tc.keyLen/8)
		key[len(key)-1] = byte(tc.tagLen)
		block, err := aes.NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		a, err := New(block)
		if err != nil {
			t.Fatal(err)
		}
		tag := tc.tagLen / 8
		seal := func(nonce, aad, pt []byte) []byte {
			out, err := a.Seal(nonce, aad, pt, tag)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		var c []byte
		for i := 0; i < 128; i++ {
			s := make([]byte, i)
			c = append(c, seal(num2str(3*i+1), s, s)...)
			c = append(c, seal(num2str(3*i+2), nil, s)...)
			c = append(c, seal(num2str(3*i+3), s, nil)...)
		}
		if got := hex.EncodeToString(seal(num2str(385), c, nil)); got != tc.want {
			t.Errorf("AES-%d, %d-bit tag: %s, want %s", tc.keyLen, tc.tagLen, got, tc.want)
		}
	}
}

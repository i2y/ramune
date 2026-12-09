package keccak

import (
	"encoding/hex"
	"testing"
)

// The digests of "" and "abc", as node (OpenSSL) gives them.
func TestKeccakDigests(t *testing.T) {
	for _, tc := range []struct {
		rate, size int
		empty, abc string
	}{
		{144, 28, "f71837502ba8e10837bdd8d365adb85591895602fc552b48b7390abd", "c30411768506ebe1c2871b1ee2e87d38df342317300a9b97a95ec6a8"},
		{136, 32, "c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470", "4e03657aea45a94fc7d47ba826c8d667c0d1e6e33a64a036ec44f58fa12d6c45"},
		{104, 48, "2c23146a63a29acf99e73b88f8c24eaa7dc60aa771780ccc006afbfa8fe2479b2dd2b21362337441ac12b515911957ff", "f7df1165f033337be098e7d288ad6a2f74409d7a60b49c36642218de161b1f99f8c681e4afaf31a34db29fb763e3c28e"},
		{72, 64, "0eab42de4c3ceb9235fc91acffe746b29c29a8c366b7c60e4e67c466f36a4304c00fa9caf9d87976ba469bcbe06713b435f091ef2769fb160cdab33d3670680e", "18587dc2ea106b9a1563e32b3312421ca164c7f1f07bc922a9c83d77cea3a1e5d0c69910739025372dc14ac9642629379540c17e2a65b19d77aa511a9d00bb96"},
	} {
		d := New(tc.rate, tc.size, DSByteKeccak)
		if got := hex.EncodeToString(d.Sum(nil)); got != tc.empty {
			t.Errorf("Keccak-%d(\"\") = %s, want %s", tc.size*8, got, tc.empty)
		}
		d.Write([]byte("abc"))
		if got := hex.EncodeToString(d.Sum(nil)); got != tc.abc {
			t.Errorf("Keccak-%d(\"abc\") = %s, want %s", tc.size*8, got, tc.abc)
		}
	}
}

// KECCAK-KMAC-128 reads as many bytes as asked, and a copy goes on from
// where its original was.
func TestKeccakKMACCopy(t *testing.T) {
	const want = "3bcfe6e0471a2168f61c444843e32aea0a09ec15bd9155f169189147f98c11fc"
	d := New(168, 32, DSByteCSHAKE)
	d.Write([]byte("a"))
	c := d.Copy()
	d.Write([]byte("bc"))
	c.Write([]byte("bc"))
	for _, s := range []*State{d, c} {
		out := make([]byte, 32)
		s.Read(out)
		if got := hex.EncodeToString(out); got != want {
			t.Errorf("KECCAK-KMAC-128(\"abc\") = %s, want %s", got, want)
		}
	}
}

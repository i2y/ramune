package ramune

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"math/bits"
)

// This file implements digests OpenSSL provides that neither Go's standard
// library nor x/crypto has: SM3, and SHA-256/192, SHA-256 cut to its first
// 192 bits (NIST SP 800-208). The Keccak digests are internal/keccak.

type truncatedNodeHash struct {
	inner hash.Hash
	size  int
}

func newSHA256Trunc192() hash.Hash {
	return &truncatedNodeHash{inner: sha256.New(), size: 24}
}

func (h *truncatedNodeHash) Write(p []byte) (int, error) { return h.inner.Write(p) }
func (h *truncatedNodeHash) Sum(b []byte) []byte {
	sum := h.inner.Sum(nil)
	return append(b, sum[:h.size]...)
}
func (h *truncatedNodeHash) Reset()         { h.inner.Reset() }
func (h *truncatedNodeHash) Size() int      { return h.size }
func (h *truncatedNodeHash) BlockSize() int { return h.inner.BlockSize() }
func (h *truncatedNodeHash) Clone() (hash.Cloner, error) {
	cloner, ok := h.inner.(hash.Cloner)
	if !ok {
		return nil, errHashCloneUnsupported
	}
	inner, err := cloner.Clone()
	if err != nil {
		return nil, err
	}
	return &truncatedNodeHash{inner: inner, size: h.size}, nil
}

var errHashCloneUnsupported = errors.New("hash clone unsupported")

// sm3Hash is GB/T 32905-2016. SM3 has SHA-256's block and output sizes, but
// its own message expansion and compression function.
type sm3Hash struct {
	h   [8]uint32
	buf [64]byte
	n   int
	len uint64
}

var sm3IV = [8]uint32{0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600, 0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e}

func newSM3Hash() hash.Hash {
	h := &sm3Hash{}
	h.Reset()
	return h
}

func (h *sm3Hash) Reset() {
	h.h = sm3IV
	h.n = 0
	h.len = 0
}

func (h *sm3Hash) Write(p []byte) (int, error) {
	n := len(p)
	h.len += uint64(len(p)) * 8
	if h.n > 0 {
		x := copy(h.buf[h.n:], p)
		h.n += x
		p = p[x:]
		if h.n == 64 {
			h.block(h.buf[:])
			h.n = 0
		}
	}
	for len(p) >= 64 {
		h.block(p[:64])
		p = p[64:]
	}
	if len(p) > 0 {
		h.n += copy(h.buf[h.n:], p)
	}
	return n, nil
}

func (h *sm3Hash) Sum(b []byte) []byte {
	d := *h
	bitLen := d.len
	d.Write([]byte{0x80})
	for d.n != 56 {
		d.Write([]byte{0})
	}
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], bitLen)
	d.Write(length[:])
	out := make([]byte, 32)
	for i, v := range d.h {
		binary.BigEndian.PutUint32(out[i*4:], v)
	}
	return append(b, out...)
}

func (h *sm3Hash) Size() int      { return 32 }
func (h *sm3Hash) BlockSize() int { return 64 }
func (h *sm3Hash) Clone() (hash.Cloner, error) {
	d := *h
	return &d, nil
}

func sm3P0(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 9) ^ bits.RotateLeft32(x, 17) }
func sm3P1(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 15) ^ bits.RotateLeft32(x, 23) }

func (h *sm3Hash) block(block []byte) {
	var w [68]uint32
	for i := 0; i < 16; i++ {
		w[i] = binary.BigEndian.Uint32(block[i*4:])
	}
	for j := 16; j < 68; j++ {
		w[j] = sm3P1(w[j-16]^w[j-9]^bits.RotateLeft32(w[j-3], 15)) ^ bits.RotateLeft32(w[j-13], 7) ^ w[j-6]
	}
	a, b, c, d, e, f, g, hh := h.h[0], h.h[1], h.h[2], h.h[3], h.h[4], h.h[5], h.h[6], h.h[7]
	for j := 0; j < 64; j++ {
		t := uint32(0x79cc4519)
		if j >= 16 {
			t = 0x7a879d8a
		}
		ss1 := bits.RotateLeft32(bits.RotateLeft32(a, 12)+e+bits.RotateLeft32(t, j%32), 7)
		ss2 := ss1 ^ bits.RotateLeft32(a, 12)
		ff := a ^ b ^ c
		gg := e ^ f ^ g
		if j >= 16 {
			ff = (a & b) | (a & c) | (b & c)
			gg = (e & f) | (^e & g)
		}
		tt1 := ff + d + ss2 + (w[j] ^ w[j+4])
		tt2 := gg + hh + ss1 + w[j]
		d = c
		c = bits.RotateLeft32(b, 9)
		b = a
		a = tt1
		hh = g
		g = bits.RotateLeft32(f, 19)
		f = e
		e = sm3P0(tt2)
	}
	h.h[0] ^= a
	h.h[1] ^= b
	h.h[2] ^= c
	h.h[3] ^= d
	h.h[4] ^= e
	h.h[5] ^= f
	h.h[6] ^= g
	h.h[7] ^= hh
}

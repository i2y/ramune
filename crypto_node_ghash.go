// Copyright 2024 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.
//
// This file is an altered version of Go 1.27.4's
// src/crypto/internal/fips140/aes/gcm/ghash.go: the carry-less multiplication
// and reduction are translated here without Go's internal packages, and the
// accumulator is incremental so Ramune's streaming cipher API can feed it one
// block at a time. The technique is Thomas Pornin's constant-time GHASH for
// generic integer multiplication, as documented in BearSSL.

package ramune

import "encoding/binary"

// ghashMul does constant-time carry-less multiplication of two 32-bit
// integers, returning the 64-bit product.
func ghashMul(x, y uint32) uint64 {
	// This function implements carryless multiplication using a technique
	// first described by Thomas Pornin in the BearSSL documentation. It uses
	// generic integer multiplication, but ignores the carries by masking all
	// but 8 bits of the inputs, creating three bit holes between each
	// unmasked bit. If the multiplications of any of the unmasked bits then
	// cause a carry, the carry bit spills into one of the three bit holes.
	var xm, ym [4]uint32
	var z [4]uint64

	for i := range 4 {
		xm[i] = x & (0x11111111 << i)
		ym[i] = y & (0x11111111 << i)
	}

	for i := range 4 {
		z[i] = (uint64(xm[0]) * uint64(ym[i])) ^
			(uint64(xm[1]) * uint64(ym[(i+3)%4])) ^
			(uint64(xm[2]) * uint64(ym[(i+2)%4])) ^
			(uint64(xm[3]) * uint64(ym[(i+1)%4]))
		z[i] &= 0x1111111111111111 << i
	}

	return z[0] | z[1] | z[2] | z[3]
}

type ghashKey struct {
	h [4]uint32
}

type ghashAccum struct {
	y [4]uint32
}

func newGHashKey(hbytes *[16]byte) ghashKey {
	var h ghashKey
	for i := range 4 {
		h.h[3-i] = binary.BigEndian.Uint32(hbytes[i*4 : i*4+4])
	}
	return h
}

// ghashBlock XORs one whole block into x and multiplies by h in GF(2^128).
// Callers keep partial blocks elsewhere; every call here has len(block) == 16.
func ghashBlock(x *ghashAccum, h *ghashKey, block []byte) {
	for i := range 4 {
		x.y[3-i] ^= binary.BigEndian.Uint32(block[i*4 : i*4+4])
	}

	// Split y*h into nine products with Karatsuba multiplication:
	//
	//  zLo = y0*h0, y2*h2, (y0^y2) * (h0^h2)
	//  zHi = y1*h1, y3*h3, (y1^y3) * (h1^h3)
	//  zSum = (y0^y1) * (h0^h1), (y2^y3) * (h2^h3),
	//         ((y0^y2) ^ (y1^y3)) * ((h0^h2) ^ (h1^h3))
	var zLo, zHi, zSum [3]uint64
	y := x.y
	hh := h.h

	zLo[0] = ghashMul(y[0], hh[0])
	zHi[0] = ghashMul(y[1], hh[1])
	zSum[0] = ghashMul(y[0]^y[1], hh[0]^hh[1])

	zLo[1] = ghashMul(y[2], hh[2])
	zHi[1] = ghashMul(y[3], hh[3])
	zSum[1] = ghashMul(y[2]^y[3], hh[2]^hh[3])

	zLo[2] = ghashMul(y[0]^y[2], hh[0]^hh[2])
	zHi[2] = ghashMul(y[1]^y[3], hh[1]^hh[3])
	zSum[2] = ghashMul((y[0]^y[2])^(y[1]^y[3]), (hh[0]^hh[2])^(hh[1]^hh[3]))

	var result [3][2]uint64
	for i := range 3 {
		mid := zSum[i] ^ zLo[i] ^ zHi[i]
		result[i][0] = zLo[i] ^ (mid << 32)
		result[i][1] = zHi[i] ^ (mid >> 32)
	}

	result[2][0] ^= result[0][0] ^ result[1][0]
	result[2][1] ^= result[0][1] ^ result[1][1]
	result[0][1] ^= result[2][0]
	result[1][0] ^= result[2][1]

	// Reconstruct the 256-bit product, shifted by one bit to satisfy the
	// GHASH construction, and reduce it modulo the field polynomial.
	var z [4]uint64
	z[0] = result[0][0] << 1
	z[1] = (result[0][1] << 1) | (result[0][0] >> 63)
	z[2] = (result[1][0] << 1) | (result[0][1] >> 63)
	z[3] = (result[1][1] << 1) | (result[1][0] >> 63)

	for i := range 2 {
		lw := z[i]
		z[i+2] ^= lw ^ (lw >> 1) ^ (lw >> 2) ^ (lw >> 7)
		z[i+1] ^= (lw << 63) ^ (lw << 62) ^ (lw << 57)
	}

	x.y[0], x.y[1], x.y[2], x.y[3] = uint32(z[2]), uint32(z[2]>>32), uint32(z[3]), uint32(z[3]>>32)
}

func (x *ghashAccum) write(out []byte) {
	for i := range 4 {
		binary.BigEndian.PutUint32(out[i*4:i*4+4], x.y[3-i])
	}
}

// Package ocb implements OCB3 (RFC 7253) over a 128-bit block cipher.
package ocb

import (
	"crypto/cipher"
	"crypto/subtle"
	"errors"
)

// AEAD is OCB3 over a block cipher, with its L table: L_*, L_$ and L_i.
type AEAD struct {
	block   cipher.Block
	lStar   [16]byte
	lDollar [16]byte
	l       [64][16]byte
}

// New returns OCB3 over block, a cipher with 128-bit blocks.
func New(block cipher.Block) (*AEAD, error) {
	if block == nil || block.BlockSize() != 16 {
		return nil, errors.New("ocb: block cipher must have a 128-bit block")
	}
	a := &AEAD{block: block}
	var zero [16]byte
	block.Encrypt(a.lStar[:], zero[:])
	copy(a.lDollar[:], a.lStar[:])
	double(&a.lDollar)
	copy(a.l[0][:], a.lDollar[:])
	double(&a.l[0])
	for i := 1; i < len(a.l); i++ {
		copy(a.l[i][:], a.l[i-1][:])
		double(&a.l[i])
	}
	return a, nil
}

func double(b *[16]byte) {
	carry := b[0] >> 7
	for i := 0; i < 15; i++ {
		b[i] = b[i]<<1 | b[i+1]>>7
	}
	b[15] <<= 1
	if carry != 0 {
		b[15] ^= 0x87
	}
}

func xor16(out, x, y []byte) {
	for i := 0; i < 16; i++ {
		out[i] = x[i] ^ y[i]
	}
}

func ntz(n int) int {
	if n == 0 {
		return 0
	}
	c := 0
	for n&1 == 0 {
		n >>= 1
		c++
	}
	return c
}

func (a *AEAD) initialOffset(nonce []byte, taglenBits int) ([16]byte, error) {
	var out [16]byte
	if len(nonce) < 1 || len(nonce) > 15 {
		return out, errors.New("ocb: nonce must be 1 to 15 bytes")
	}
	var block [16]byte
	block[0] = byte(taglenBits%128) << 1
	pos := 15 - len(nonce)
	block[pos] |= 1
	copy(block[pos+1:], nonce)
	bottom := int(block[15] & 0x3f)
	block[15] &= 0xc0
	var ktop [16]byte
	a.block.Encrypt(ktop[:], block[:])
	stretch := make([]byte, 24)
	copy(stretch, ktop[:])
	for i := 0; i < 8; i++ {
		stretch[16+i] = ktop[i] ^ ktop[i+1]
	}
	// Take bits bottom+1 through bottom+128 of the 192-bit big-endian
	// stretch string.
	for i := 0; i < 16; i++ {
		bit := bottom + i*8
		var v byte
		for j := 0; j < 8; j++ {
			p := bit + j
			if (stretch[p/8]>>(7-uint(p%8)))&1 != 0 {
				v |= 1 << (7 - uint(j))
			}
		}
		out[i] = v
	}
	return out, nil
}

func (a *AEAD) authenticate(aad []byte) [16]byte {
	var sum, offset, x, y [16]byte
	blocks := len(aad) / 16
	for i := 1; i <= blocks; i++ {
		xor16(offset[:], offset[:], a.l[ntz(i)][:])
		xor16(x[:], aad[(i-1)*16:i*16], offset[:])
		a.block.Encrypt(y[:], x[:])
		xor16(sum[:], sum[:], y[:])
	}
	if rem := len(aad) % 16; rem != 0 {
		xor16(offset[:], offset[:], a.lStar[:])
		x = [16]byte{}
		copy(x[:], aad[blocks*16:])
		x[rem] ^= 0x80
		for i := range x {
			x[i] ^= offset[i]
		}
		a.block.Encrypt(y[:], x[:])
		xor16(sum[:], sum[:], y[:])
	}
	return sum
}

func (a *AEAD) crypt(nonce, aad, in []byte, tagLen int, decrypt bool) ([]byte, error) {
	if tagLen < 0 || tagLen > 16 {
		return nil, errors.New("ocb: invalid tag length")
	}
	offset, err := a.initialOffset(nonce, tagLen*8)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(in)+tagLen)
	if decrypt {
		if len(in) < tagLen {
			return nil, errors.New("ocb: ciphertext too short")
		}
		out = make([]byte, len(in)-tagLen)
	}
	dataLen := len(in)
	if decrypt {
		dataLen -= tagLen
	}
	var checksum, x, y [16]byte
	blocks := dataLen / 16
	for i := 1; i <= blocks; i++ {
		xor16(offset[:], offset[:], a.l[ntz(i)][:])
		if decrypt {
			xor16(x[:], in[(i-1)*16:i*16], offset[:])
			a.block.Decrypt(y[:], x[:])
			xor16(out[(i-1)*16:i*16], y[:], offset[:])
			xor16(checksum[:], checksum[:], out[(i-1)*16:i*16])
		} else {
			xor16(checksum[:], checksum[:], in[(i-1)*16:i*16])
			xor16(x[:], in[(i-1)*16:i*16], offset[:])
			a.block.Encrypt(y[:], x[:])
			xor16(out[(i-1)*16:i*16], y[:], offset[:])
		}
	}
	if rem := dataLen % 16; rem != 0 {
		xor16(offset[:], offset[:], a.lStar[:])
		a.block.Encrypt(y[:], offset[:])
		if decrypt {
			for i := 0; i < rem; i++ {
				out[blocks*16+i] = in[blocks*16+i] ^ y[i]
			}
			x = [16]byte{}
			copy(x[:], out[blocks*16:dataLen])
		} else {
			for i := 0; i < rem; i++ {
				out[blocks*16+i] = in[blocks*16+i] ^ y[i]
			}
			x = [16]byte{}
			copy(x[:], in[blocks*16:dataLen])
		}
		x[rem] ^= 0x80
		xor16(checksum[:], checksum[:], x[:])
	}
	xor16(offset[:], offset[:], a.lDollar[:])
	xor16(x[:], checksum[:], offset[:])
	a.block.Encrypt(y[:], x[:])
	auth := a.authenticate(aad)
	for i := range y {
		y[i] ^= auth[i]
	}
	if decrypt {
		if subtle.ConstantTimeCompare(y[:tagLen], in[dataLen:]) != 1 {
			return nil, errors.New("ocb: authentication failed")
		}
		return out, nil
	}
	copy(out[dataLen:], y[:tagLen])
	return out, nil
}

// Seal encrypts plaintext with a nonce of 1 to 15 bytes and returns the
// ciphertext followed by a tag of tagLen bytes (at most 16).
func (a *AEAD) Seal(nonce, aad, plaintext []byte, tagLen int) ([]byte, error) {
	return a.crypt(nonce, aad, plaintext, tagLen, false)
}

// Open decrypts ciphertext, which ends with a tag of tagLen bytes, and
// returns nothing but an error when the tag does not authenticate it.
func (a *AEAD) Open(nonce, aad, ciphertext []byte, tagLen int) ([]byte, error) {
	return a.crypt(nonce, aad, ciphertext, tagLen, true)
}

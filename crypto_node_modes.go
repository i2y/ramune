package ramune

import (
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"math/bits"
)

// cfb8Stream is CFB with eight-bit feedback, which crypto/cipher does not
// expose separately.
type cfb8Stream struct {
	block   cipher.Block
	reg     []byte
	encrypt bool
}

func newCFB8(block cipher.Block, iv []byte, encrypt bool) cipher.Stream {
	return &cfb8Stream{block: block, reg: append([]byte(nil), iv...), encrypt: encrypt}
}

func (s *cfb8Stream) XORKeyStream(dst, src []byte) {
	bs := s.block.BlockSize()
	tmp := make([]byte, bs)
	for i := range src {
		s.block.Encrypt(tmp, s.reg)
		in := src[i]
		out := in ^ tmp[0]
		copy(s.reg, s.reg[1:])
		if s.encrypt {
			s.reg[bs-1] = out
		} else {
			s.reg[bs-1] = in
		}
		dst[i] = out
	}
}

// cfb1Stream is CFB with one-bit feedback. Its input bits are consumed most
// significant bit first, as OpenSSL's EVP CFB1 does.
type cfb1Stream struct {
	block   cipher.Block
	reg     []byte
	encrypt bool
}

func newCFB1(block cipher.Block, iv []byte, encrypt bool) cipher.Stream {
	return &cfb1Stream{block: block, reg: append([]byte(nil), iv...), encrypt: encrypt}
}

func (s *cfb1Stream) XORKeyStream(dst, src []byte) {
	bs := s.block.BlockSize()
	tmp := make([]byte, bs)
	for i := range src {
		var out byte
		for bit := 7; bit >= 0; bit-- {
			s.block.Encrypt(tmp, s.reg)
			inbit := (src[i] >> bit) & 1
			outbit := inbit ^ (tmp[0] >> 7 & 1)
			out |= outbit << bit
			for j := 0; j < bs; j++ {
				carry := byte(0)
				if j+1 < bs {
					carry = s.reg[j+1] >> 7
				}
				s.reg[j] = s.reg[j]<<1 | carry
			}
			feed := inbit
			if s.encrypt {
				feed = outbit
			}
			s.reg[bs-1] |= feed
		}
		dst[i] = out
	}
}

// CCM (SP 800-38C), one-shot. Node's cipher API exposes it as a streaming
// object, but the construction itself needs the plaintext length and all of
// the input before the tag can be formed.
func ccmCrypt(block cipher.Block, nonce, aad, input []byte, tagLen int, encrypt bool, tag []byte) ([]byte, []byte, error) {
	q := 15 - len(nonce)
	if q < 2 || q > 8 || tagLen < 4 || tagLen > 16 || tagLen%2 != 0 {
		return nil, nil, badIV()
	}
	ctrCrypt := func(in []byte) []byte {
		ctr := make([]byte, 16)
		ctr[0] = byte(q - 1)
		copy(ctr[1:], nonce)
		tmp := make([]byte, 16)
		out := make([]byte, len(in))
		for off := 0; off < len(in); off += 16 {
			incCounterBE(ctr)
			block.Encrypt(tmp, ctr)
			n := 16
			if len(in)-off < n {
				n = len(in) - off
			}
			for i := 0; i < n; i++ {
				out[off+i] = in[off+i] ^ tmp[i]
			}
		}
		return out
	}
	plain := input
	if !encrypt {
		plain = ctrCrypt(input)
	}
	flags := byte(q - 1)
	if len(aad) != 0 {
		flags |= 0x40
	}
	flags |= byte((tagLen - 2) / 2 << 3)
	b0 := make([]byte, 16)
	b0[0] = flags
	copy(b0[1:], nonce)
	putLenBE(b0[16-q:], uint64(len(plain)))
	blocks := [][]byte{b0}
	adata := encodeCCMAAD(aad)
	for len(adata) != 0 {
		n := 16
		if len(adata) < n {
			n = len(adata)
		}
		blk := make([]byte, 16)
		copy(blk, adata[:n])
		blocks = append(blocks, blk)
		adata = adata[n:]
	}
	for off := 0; off < len(plain); off += 16 {
		n := 16
		if len(plain)-off < n {
			n = len(plain) - off
		}
		blk := make([]byte, 16)
		copy(blk, plain[off:off+n])
		blocks = append(blocks, blk)
	}
	x := make([]byte, 16)
	tmp := make([]byte, 16)
	for _, blk := range blocks {
		for i := range x {
			x[i] ^= blk[i]
		}
		block.Encrypt(tmp, x)
		copy(x, tmp)
	}
	mac := x
	ctr := make([]byte, 16)
	ctr[0] = byte(q - 1)
	copy(ctr[1:], nonce)
	s0 := make([]byte, 16)
	block.Encrypt(s0, ctr)
	out := plain
	if encrypt {
		out = ctrCrypt(input)
	}
	fulltag := make([]byte, 16)
	for i := range fulltag {
		fulltag[i] = mac[i] ^ s0[i]
	}
	if encrypt {
		return out, fulltag[:tagLen], nil
	}
	if subtle.ConstantTimeCompare(fulltag[:tagLen], tag) != 1 {
		return nil, nil, badDecrypt()
	}
	return out, nil, nil
}

func putLenBE(b []byte, v uint64) {
	for i := len(b) - 1; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
}

func incCounterBE(b []byte) {
	for i := len(b) - 1; i >= 0; i-- {
		b[i]++
		if b[i] != 0 {
			return
		}
	}
}

func encodeCCMAAD(aad []byte) []byte {
	if len(aad) == 0 {
		return nil
	}
	var prefix []byte
	if len(aad) < 0xff00 {
		prefix = []byte{byte(len(aad) >> 8), byte(len(aad))}
	} else if uint64(len(aad)) <= 0xffffffff {
		prefix = []byte{0xff, 0xfe, byte(len(aad) >> 24), byte(len(aad) >> 16), byte(len(aad) >> 8), byte(len(aad))}
	} else {
		prefix = []byte{0xff, 0xff}
		var x [8]byte
		binary.BigEndian.PutUint64(x[:], uint64(len(aad)))
		prefix = append(prefix, x[:]...)
	}
	return append(prefix, aad...)
}

// OCB (RFC 7253), one-shot. The implementation is deliberately independent
// of OpenSSL so that it is available in the pure-Go backend too.
func ocbDouble(b []byte) {
	carry := byte(0)
	for i := 15; i >= 0; i-- {
		next := b[i] >> 7
		b[i] = b[i]<<1 | carry
		carry = next
	}
	// carry is key-dependent through OCB's L values. Fold the reduction in
	// with a mask rather than letting its timing depend on that bit.
	mask := byte(0) - carry
	b[15] ^= 0x87 & mask
}

func ocbHash(block cipher.Block, aad []byte) []byte {
	offset := make([]byte, 16)
	sum := make([]byte, 16)
	tmp := make([]byte, 16)
	count := 0
	for len(aad) >= 16 {
		count++
		l := ocbLAt(block, bits.TrailingZeros(uint(count)))
		for i := 0; i < 16; i++ {
			offset[i] ^= l[i]
			tmp[i] = aad[i] ^ offset[i]
		}
		block.Encrypt(tmp, tmp)
		for i := 0; i < 16; i++ {
			sum[i] ^= tmp[i]
		}
		aad = aad[16:]
	}
	if len(aad) != 0 {
		zero := make([]byte, 16)
		lstar := make([]byte, 16)
		block.Encrypt(lstar, zero)
		for i := 0; i < 16; i++ {
			offset[i] ^= lstar[i]
		}
		blk := make([]byte, 16)
		copy(blk, aad)
		blk[len(aad)] = 0x80
		for i := 0; i < 16; i++ {
			tmp[i] = blk[i] ^ offset[i]
		}
		block.Encrypt(tmp, tmp)
		for i := 0; i < 16; i++ {
			sum[i] ^= tmp[i]
		}
	}
	return sum
}

func ocbLAt(block cipher.Block, n int) []byte {
	zero := make([]byte, 16)
	lstar := make([]byte, 16)
	block.Encrypt(lstar, zero)
	ldollar := append([]byte(nil), lstar...)
	ocbDouble(ldollar)
	l := append([]byte(nil), ldollar...)
	ocbDouble(l) // L[0]
	for i := 0; i < n; i++ {
		ocbDouble(l)
	}
	return l
}

func ocbCrypt(block cipher.Block, nonce, aad, in []byte, tagLen int, encrypt bool, tag []byte) ([]byte, []byte, error) {
	if len(nonce) > 15 || tagLen < 8 || tagLen > 16 {
		return nil, nil, badIV()
	}
	// RFC 7253's nonce block is the seven-bit tag length, zeros, a
	// one bit, then the nonce. For nonce lengths that are whole bytes this
	// concatenation is byte aligned except for the tag and marker bits.
	nb := make([]byte, 16)
	nbits := len(nonce) * 8
	zeros := 120 - nbits
	setOCBBit := func(pos int) {
		nb[pos/8] |= 0x80 >> (pos % 8)
	}
	tagbits := (tagLen * 8) % 128
	for i := 0; i < 7; i++ {
		if tagbits&(1<<(6-i)) != 0 {
			setOCBBit(i)
		}
	}
	setOCBBit(7 + zeros)
	for i := 0; i < nbits; i++ {
		if nonce[i/8]&(0x80>>(i%8)) != 0 {
			setOCBBit(7 + zeros + 1 + i)
		}
	}
	bottom := int(nb[15] & 0x3f)
	nb[15] &= 0xc0
	k := make([]byte, 16)
	block.Encrypt(k, nb)
	stretch := make([]byte, 24)
	copy(stretch, k)
	// The last eight bytes of Stretch are Ktop[1..64] xor Ktop[9..72]
	// in the RFC's one-based bit numbering: bytes 0..7 xor bytes 1..8.
	for i := 0; i < 8; i++ {
		stretch[16+i] = k[i] ^ k[i+1]
	}
	offset := make([]byte, 16)
	byteoff := bottom / 8
	bitoff := bottom % 8
	for i := 0; i < 16; i++ {
		v := uint16(stretch[byteoff+i])<<8 | uint16(stretch[byteoff+i+1])
		offset[i] = byte(v >> (8 - bitoff))
	}
	zero := make([]byte, 16)
	lstar := make([]byte, 16)
	block.Encrypt(lstar, zero)
	ldollar := append([]byte(nil), lstar...)
	ocbDouble(ldollar)
	sum := make([]byte, 16)
	out := make([]byte, len(in))
	full := len(in) / 16
	pos := 0
	for blockno := 1; blockno <= full; blockno++ {
		// Do not process a trailing full block here; it participates in the
		// tag as the final block. It is processed after the loop.
		if blockno == full && len(in)%16 == 0 {
			break
		}
		l := ocbLAt(block, bits.TrailingZeros(uint(blockno)))
		for i := 0; i < 16; i++ {
			offset[i] ^= l[i]
		}
		if encrypt {
			for i := 0; i < 16; i++ {
				sum[i] ^= in[pos+i]
			}
			x := make([]byte, 16)
			for i := 0; i < 16; i++ {
				x[i] = in[pos+i] ^ offset[i]
			}
			block.Encrypt(x, x)
			for i := 0; i < 16; i++ {
				out[pos+i] = x[i] ^ offset[i]
			}
		} else {
			x := make([]byte, 16)
			for i := 0; i < 16; i++ {
				x[i] = in[pos+i] ^ offset[i]
			}
			block.Decrypt(x, x)
			for i := 0; i < 16; i++ {
				out[pos+i] = x[i] ^ offset[i]
				sum[i] ^= out[pos+i]
			}
		}
		pos += 16
	}
	tmp := make([]byte, 16)
	if len(in)%16 == 0 && len(in) != 0 {
		blockno := full
		l := ocbLAt(block, bits.TrailingZeros(uint(blockno)))
		for i := 0; i < 16; i++ {
			offset[i] ^= l[i]
		}
		if encrypt {
			for i := 0; i < 16; i++ {
				sum[i] ^= in[pos+i]
			}
			for i := 0; i < 16; i++ {
				tmp[i] = in[pos+i] ^ offset[i]
			}
			block.Encrypt(tmp, tmp)
			for i := 0; i < 16; i++ {
				out[pos+i] = tmp[i] ^ offset[i]
			}
		} else {
			for i := 0; i < 16; i++ {
				tmp[i] = in[pos+i] ^ offset[i]
			}
			block.Decrypt(tmp, tmp)
			for i := 0; i < 16; i++ {
				out[pos+i] = tmp[i] ^ offset[i]
				sum[i] ^= out[pos+i]
			}
		}
	} else if rem := len(in) - pos; rem != 0 {
		for i := 0; i < 16; i++ {
			offset[i] ^= lstar[i]
		}
		block.Encrypt(tmp, offset)
		padblock := make([]byte, 16)
		if encrypt {
			for i := 0; i < rem; i++ {
				out[pos+i] = in[pos+i] ^ tmp[i]
				sum[i] ^= in[pos+i]
			}
		} else {
			for i := 0; i < rem; i++ {
				out[pos+i] = in[pos+i] ^ tmp[i]
				sum[i] ^= out[pos+i]
			}
		}
		copy(padblock, out[pos:pos+rem])
		_ = padblock
		sum[rem] ^= 0x80
	}
	for i := 0; i < 16; i++ {
		offset[i] ^= ldollar[i]
	}
	for i := 0; i < 16; i++ {
		sum[i] ^= offset[i]
	}
	block.Encrypt(tmp, sum)
	h := ocbHash(block, aad)
	fulltag := make([]byte, 16)
	for i := 0; i < 16; i++ {
		fulltag[i] = tmp[i] ^ h[i]
	}
	if encrypt {
		return out, fulltag[:tagLen], nil
	}
	if subtle.ConstantTimeCompare(fulltag[:tagLen], tag) != 1 {
		return nil, nil, badDecrypt()
	}
	return out, nil, nil
}

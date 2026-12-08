package ramune

import (
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	mathbits "math/bits"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/poly1305"
)

// This file implements the AEAD constructions whose OpenSSL EVP interfaces
// are streaming interfaces. The implementations keep only their small mode
// state between update() calls; in particular they do not retain the message.

// --- GHASH and GCM ---

type gcmState struct {
	block cipher.Block
	h     ghashKey
	j0    [16]byte
	encJ0 [16]byte
	ctr   [16]byte
	ks    [256]byte
	ksPos int

	x           ghashAccum
	aadLen      uint64
	textLen     uint64
	aadPart     [16]byte
	aadPartLen  int
	textPart    [16]byte
	textPartLen int
	started     bool
}

func newGCMState(block cipher.Block, iv []byte) *gcmState {
	s := &gcmState{block: block, ksPos: 256}
	var zero, h [16]byte
	block.Encrypt(h[:], zero[:])
	s.h = newGHashKey(&h)
	if len(iv) == 12 {
		copy(s.j0[:], iv)
		s.j0[15] = 1
		copy(s.ctr[:], s.j0[:])
	} else {
		initGCMJ0(s, iv)
	}
	s.finishInit()
	return s
}

// initGCMJ0 finishes the SP 800-38D J0 calculation. It is separate because
// the length used in the last block is the length of the original IV.
func initGCMJ0(s *gcmState, iv []byte) {
	if len(iv) == 12 {
		return
	}
	var x ghashAccum
	origLen := uint64(len(iv))
	for len(iv) >= 16 {
		ghashBlock(&x, &s.h, iv[:16])
		iv = iv[16:]
	}
	if len(iv) != 0 {
		var b [16]byte
		copy(b[:], iv)
		ghashBlock(&x, &s.h, b[:])
	}
	var lenBlock [16]byte
	binary.BigEndian.PutUint64(lenBlock[8:], origLen*8)
	ghashBlock(&x, &s.h, lenBlock[:])
	x.write(s.j0[:])
	copy(s.ctr[:], s.j0[:])
}

func gcmInc32(counter *[16]byte) {
	v := binary.BigEndian.Uint32(counter[12:16]) + 1
	binary.BigEndian.PutUint32(counter[12:16], v)
}

func (s *gcmState) finishInit() {
	s.block.Encrypt(s.encJ0[:], s.j0[:])
	gcmInc32(&s.ctr)
}

func (s *gcmState) addAAD(aad []byte) {
	s.aadLen += uint64(len(aad))
	if s.aadPartLen != 0 {
		n := copy(s.aadPart[s.aadPartLen:], aad)
		s.aadPartLen += n
		aad = aad[n:]
		if s.aadPartLen == 16 {
			ghashBlock(&s.x, &s.h, s.aadPart[:])
			s.aadPartLen = 0
		}
	}
	for len(aad) >= 16 {
		ghashBlock(&s.x, &s.h, aad[:16])
		aad = aad[16:]
	}
	if len(aad) != 0 {
		s.aadPartLen = copy(s.aadPart[:], aad)
	}
}

func (s *gcmState) closeAAD() {
	if s.started {
		return
	}
	s.started = true
	if s.aadPartLen != 0 {
		for i := s.aadPartLen; i < 16; i++ {
			s.aadPart[i] = 0
		}
		ghashBlock(&s.x, &s.h, s.aadPart[:])
		s.aadPartLen = 0
	}
}

func (s *gcmState) xorStream(dst, src []byte) {
	for len(src) != 0 {
		if s.ksPos == len(s.ks) {
			// GCM increments only the low 32 bits of its counter. Pre-generate
			// sixteen consecutive keystream blocks so the XOR itself can use
			// subtle.XORBytes rather than a byte loop.
			for off := 0; off < len(s.ks); off += 16 {
				s.block.Encrypt(s.ks[off:off+16], s.ctr[:])
				gcmInc32(&s.ctr)
			}
			s.ksPos = 0
		}
		n := len(s.ks) - s.ksPos
		if len(src) < n {
			n = len(src)
		}
		subtle.XORBytes(dst[:n], src[:n], s.ks[s.ksPos:s.ksPos+n])
		s.ksPos += n
		dst = dst[n:]
		src = src[n:]
	}
}

func (s *gcmState) ghashText(p []byte) {
	if s.textPartLen != 0 {
		n := copy(s.textPart[s.textPartLen:], p)
		s.textPartLen += n
		p = p[n:]
		if s.textPartLen == 16 {
			ghashBlock(&s.x, &s.h, s.textPart[:])
			s.textPartLen = 0
		}
	}
	for len(p) >= 16 {
		ghashBlock(&s.x, &s.h, p[:16])
		p = p[16:]
	}
	if len(p) != 0 {
		s.textPartLen = copy(s.textPart[:], p)
	}
}

func (s *gcmState) update(in []byte, encrypt bool) []byte {
	if len(in) == 0 {
		return []byte{}
	}
	s.closeAAD()
	s.textLen += uint64(len(in))
	out := make([]byte, len(in))
	if encrypt {
		s.xorStream(out, in)
		s.ghashText(out)
	} else {
		s.ghashText(in)
		s.xorStream(out, in)
	}
	return out
}

func (s *gcmState) tag(tagLen int) []byte {
	s.closeAAD()
	if s.textPartLen != 0 {
		for i := s.textPartLen; i < 16; i++ {
			s.textPart[i] = 0
		}
		ghashBlock(&s.x, &s.h, s.textPart[:])
		s.textPartLen = 0
	}
	var lenBlock [16]byte
	binary.BigEndian.PutUint64(lenBlock[0:8], s.aadLen*8)
	binary.BigEndian.PutUint64(lenBlock[8:16], s.textLen*8)
	ghashBlock(&s.x, &s.h, lenBlock[:])
	full := make([]byte, 16)
	var xout [16]byte
	s.x.write(xout[:])
	for i := 0; i < 16; i++ {
		full[i] = s.encJ0[i] ^ xout[i]
	}
	return full[:tagLen]
}

// --- ChaCha20-Poly1305 (RFC 8439) ---

type chachaPolyState struct {
	stream  *chacha20.Cipher
	mac     *poly1305.MAC
	aadLen  uint64
	textLen uint64
	started bool
}

func newChachaPolyState(key, nonce []byte) (*chachaPolyState, error) {
	keyStream, err := chacha20.NewUnauthenticatedCipher(key, nonce)
	if err != nil {
		return nil, err
	}
	keyStream.SetCounter(0)
	var block [64]byte
	keyStream.XORKeyStream(block[:], block[:])
	var polyKey [32]byte
	copy(polyKey[:], block[:32])
	stream, err := chacha20.NewUnauthenticatedCipher(key, nonce)
	if err != nil {
		return nil, err
	}
	stream.SetCounter(1)
	return &chachaPolyState{stream: stream, mac: poly1305.New(&polyKey)}, nil
}

func polyPad(mac *poly1305.MAC, length uint64) {
	if rem := length % 16; rem != 0 {
		zeros := make([]byte, 16-rem)
		_, _ = mac.Write(zeros)
	}
}

func (s *chachaPolyState) addAAD(aad []byte) {
	_, _ = s.mac.Write(aad)
	s.aadLen += uint64(len(aad))
}

func (s *chachaPolyState) closeAAD() {
	if s.started {
		return
	}
	s.started = true
	polyPad(s.mac, s.aadLen)
}

func (s *chachaPolyState) update(in []byte, encrypt bool) []byte {
	if len(in) == 0 {
		return []byte{}
	}
	s.closeAAD()
	out := make([]byte, len(in))
	if encrypt {
		s.stream.XORKeyStream(out, in)
		_, _ = s.mac.Write(out)
	} else {
		_, _ = s.mac.Write(in)
		s.stream.XORKeyStream(out, in)
	}
	s.textLen += uint64(len(in))
	return out
}

func (s *chachaPolyState) tag(tagLen int) []byte {
	s.closeAAD()
	polyPad(s.mac, s.textLen)
	var lengths [16]byte
	binary.LittleEndian.PutUint64(lengths[0:8], s.aadLen)
	binary.LittleEndian.PutUint64(lengths[8:16], s.textLen)
	_, _ = s.mac.Write(lengths[:])
	full := s.mac.Sum(nil)
	return full[:tagLen]
}

// --- OCB (RFC 7253) ---

type ocbAADState struct {
	block     cipher.Block
	lstar     [16]byte
	offset    [16]byte
	sum       [16]byte
	part      [16]byte
	partLen   int
	blockNo   uint64
	finalized bool
}

func (s *ocbAADState) process(block []byte, lcache map[uint64][16]byte, ldollar [16]byte) {
	s.blockNo++
	l := ocbLAtCached(s.block, ldollar, lcache, mathbits.TrailingZeros64(s.blockNo))
	for i := 0; i < 16; i++ {
		s.offset[i] ^= l[i]
	}
	var x [16]byte
	for i := 0; i < 16; i++ {
		x[i] = block[i] ^ s.offset[i]
	}
	s.block.Encrypt(x[:], x[:])
	for i := 0; i < 16; i++ {
		s.sum[i] ^= x[i]
	}
}

func (s *ocbAADState) add(aad []byte, lcache map[uint64][16]byte, ldollar [16]byte) {
	for len(aad) != 0 {
		n := copy(s.part[s.partLen:], aad)
		s.partLen += n
		aad = aad[n:]
		if s.partLen == 16 {
			blk := append([]byte(nil), s.part[:]...)
			s.process(blk, lcache, ldollar)
			s.partLen = 0
		}
	}
}

func (s *ocbAADState) finish() [16]byte {
	if s.finalized {
		return s.sum
	}
	s.finalized = true
	if s.partLen != 0 {
		for i := 0; i < 16; i++ {
			s.offset[i] ^= s.lstar[i]
		}
		var blk [16]byte
		copy(blk[:], s.part[:s.partLen])
		blk[s.partLen] = 0x80
		var x [16]byte
		for i := 0; i < 16; i++ {
			x[i] = blk[i] ^ s.offset[i]
		}
		s.block.Encrypt(x[:], x[:])
		for i := 0; i < 16; i++ {
			s.sum[i] ^= x[i]
		}
	}
	return s.sum
}

type ocbState struct {
	block    cipher.Block
	lstar    [16]byte
	ldollar  [16]byte
	lcache   map[uint64][16]byte
	offset   [16]byte
	checksum [16]byte
	part     [16]byte
	partLen  int
	blockNo  uint64
	aad      *ocbAADState
}

func ocbLAtCached(block cipher.Block, ldollar [16]byte, cache map[uint64][16]byte, n int) [16]byte {
	if cache == nil {
		cache = map[uint64][16]byte{}
	}
	if l, ok := cache[uint64(n)]; ok {
		return l
	}
	l := ldollar
	ocbDouble(l[:]) // L[0]
	if n == 0 {
		cache[0] = l
		return l
	}
	for i := 0; i < n; i++ {
		ocbDouble(l[:])
	}
	cache[uint64(n)] = l
	return l
}

func newOCBState(block cipher.Block, nonce []byte, tagLen int) *ocbState {
	// The nonce block is the seven-bit tag length, zeros, a one bit, then
	// the nonce, as RFC 7253 section 4.2 specifies.
	nb := make([]byte, 16)
	nbits := len(nonce) * 8
	zeros := 120 - nbits
	setBit := func(pos int) { nb[pos/8] |= 0x80 >> uint(pos%8) }
	tagbits := (tagLen * 8) % 128
	for i := 0; i < 7; i++ {
		if tagbits&(1<<uint(6-i)) != 0 {
			setBit(i)
		}
	}
	setBit(7 + zeros)
	for i := 0; i < nbits; i++ {
		if nonce[i/8]&(0x80>>uint(i%8)) != 0 {
			setBit(7 + zeros + 1 + i)
		}
	}
	bottom := int(nb[15] & 0x3f)
	nb[15] &= 0xc0
	k := make([]byte, 16)
	block.Encrypt(k, nb)
	stretch := make([]byte, 24)
	copy(stretch, k)
	for i := 0; i < 8; i++ {
		stretch[16+i] = k[i] ^ k[i+1]
	}
	var offset [16]byte
	byteoff := bottom / 8
	bitoff := bottom % 8
	for i := 0; i < 16; i++ {
		v := uint16(stretch[byteoff+i])<<8 | uint16(stretch[byteoff+i+1])
		offset[i] = byte(v >> uint(8-bitoff))
	}
	var zero, lstar [16]byte
	block.Encrypt(lstar[:], zero[:])
	ldollar := lstar
	ocbDouble(ldollar[:])
	cache := map[uint64][16]byte{}
	return &ocbState{
		block: block, lstar: lstar, ldollar: ldollar, lcache: cache, offset: offset,
		aad: &ocbAADState{block: block, lstar: lstar},
	}
}

func (s *ocbState) processFull(dst, src []byte, encrypt bool) {
	s.blockNo++
	l := ocbLAtCached(s.block, s.ldollar, s.lcache, mathbits.TrailingZeros64(s.blockNo))
	for i := 0; i < 16; i++ {
		s.offset[i] ^= l[i]
	}
	var x [16]byte
	for i := 0; i < 16; i++ {
		x[i] = src[i] ^ s.offset[i]
	}
	if encrypt {
		s.block.Encrypt(x[:], x[:])
		for i := 0; i < 16; i++ {
			dst[i] = x[i] ^ s.offset[i]
			s.checksum[i] ^= src[i]
		}
	} else {
		s.block.Decrypt(x[:], x[:])
		for i := 0; i < 16; i++ {
			dst[i] = x[i] ^ s.offset[i]
			s.checksum[i] ^= dst[i]
		}
	}
}

func (s *ocbState) update(in []byte, encrypt bool) []byte {
	if len(in) == 0 {
		return []byte{}
	}
	out := make([]byte, 0, len(in)+16)
	for len(in) != 0 {
		n := copy(s.part[s.partLen:], in)
		s.partLen += n
		in = in[n:]
		if s.partLen == 16 {
			start := len(out)
			out = append(out, make([]byte, 16)...)
			blk := append([]byte(nil), s.part[:]...)
			s.processFull(out[start:start+16], blk, encrypt)
			s.partLen = 0
		}
	}
	return out
}

func (s *ocbState) final(encrypt bool, tagLen int) ([]byte, []byte) {
	out := []byte{}
	if s.partLen != 0 {
		rem := s.partLen
		for i := 0; i < 16; i++ {
			s.offset[i] ^= s.lstar[i]
		}
		var pad [16]byte
		s.block.Encrypt(pad[:], s.offset[:])
		plain := make([]byte, rem)
		out = make([]byte, rem)
		for i := 0; i < rem; i++ {
			out[i] = s.part[i] ^ pad[i]
			if encrypt {
				plain[i] = s.part[i]
			} else {
				plain[i] = out[i]
			}
			s.checksum[i] ^= plain[i]
		}
		s.checksum[rem] ^= 0x80
	}
	for i := 0; i < 16; i++ {
		s.offset[i] ^= s.ldollar[i]
		s.checksum[i] ^= s.offset[i]
	}
	var x [16]byte
	s.block.Encrypt(x[:], s.checksum[:])
	aadSum := s.aad.finish()
	full := make([]byte, 16)
	for i := 0; i < 16; i++ {
		full[i] = x[i] ^ aadSum[i]
	}
	return out, full[:tagLen]
}

// --- XTS with ciphertext stealing ---

func xtsCryptBlock(k1 cipher.Block, tweak *[16]byte, dst, src []byte, encrypt bool) {
	for j := 0; j < 16; j++ {
		dst[j] = src[j] ^ tweak[j]
	}
	if encrypt {
		k1.Encrypt(dst, dst)
	} else {
		k1.Decrypt(dst, dst)
	}
	for j := 0; j < 16; j++ {
		dst[j] ^= tweak[j]
	}
}

func xtsCryptData(k1, k2 cipher.Block, iv, out, in []byte, encrypt bool) error {
	if len(in) < 16 {
		return errUnsupportedCipherUpdate()
	}
	var tweak [16]byte
	k2.Encrypt(tweak[:], iv)
	full := len(in) / 16
	rem := len(in) % 16
	normal := full
	if rem != 0 {
		normal = full - 1
	}
	pos := 0
	for i := 0; i < normal; i++ {
		xtsCryptBlock(k1, &tweak, out[pos:pos+16], in[pos:pos+16], encrypt)
		pos += 16
		xtsMul2(&tweak)
	}
	if rem == 0 {
		return nil
	}
	if encrypt {
		var ctPrime [16]byte
		xtsCryptBlock(k1, &tweak, ctPrime[:], in[pos:pos+16], true)
		copy(out[pos+16:pos+16+rem], ctPrime[:rem])
		var middle [16]byte
		copy(middle[:rem], in[pos+16:pos+16+rem])
		copy(middle[rem:], ctPrime[rem:])
		xtsMul2(&tweak)
		xtsCryptBlock(k1, &tweak, out[pos:pos+16], middle[:], true)
		return nil
	}
	tweakN := tweak
	xtsMul2(&tweak)
	var middle [16]byte
	xtsCryptBlock(k1, &tweak, middle[:], in[pos:pos+16], false)
	var cPrime [16]byte
	copy(cPrime[:rem], in[pos+16:pos+16+rem])
	copy(cPrime[rem:], middle[rem:])
	xtsCryptBlock(k1, &tweakN, out[pos:pos+16], cPrime[:], false)
	copy(out[pos+16:pos+16+rem], middle[:rem])
	return nil
}

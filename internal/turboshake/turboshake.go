// Package turboshake implements TurboSHAKE and KangarooTwelve as RFC 9861
// defines them.
package turboshake

import "github.com/i2y/ramune/internal/keccak"

// Sum128 is TurboSHAKE128 of msg with domain separation byte domain, which
// is from 0x01 to 0x7F.
func Sum128(msg []byte, domain byte, outLen int) []byte {
	return sum(168, msg, domain, outLen)
}

// Sum256 is TurboSHAKE256 of msg with domain separation byte domain, which
// is from 0x01 to 0x7F.
func Sum256(msg []byte, domain byte, outLen int) []byte {
	return sum(136, msg, domain, outLen)
}

func sum(rate int, msg []byte, domain byte, outLen int) []byte {
	d := keccak.New12(rate, outLen, domain)
	d.Write(msg)
	out := make([]byte, outLen)
	d.Read(out)
	return out
}

// rightEncode is RFC 9861's length_encode: x in big-endian bytes without
// leading zeros, then their number; zero is the empty string and 0x00
// (where SP 800-185's right_encode gives 0x00 0x01).
func rightEncode(x uint64) []byte {
	if x == 0 {
		return []byte{0}
	}
	n := 1
	for v := x; v > 255; v >>= 8 {
		n++
	}
	out := make([]byte, n+1)
	for i := n - 1; i >= 0; i-- {
		out[i] = byte(x)
		x >>= 8
	}
	out[n] = byte(n)
	return out
}

// KangarooTwelve returns KT128 or KT256 of msg with customization c. security
// is 128 or 256.
func KangarooTwelve(security int, msg, c []byte, outLen int) []byte {
	if security != 128 && security != 256 {
		panic("turboshake: invalid security level")
	}
	rate := 168
	capacityBits := 256
	if security == 256 {
		rate = 136
		capacityBits = 512
	}
	input := append(append([]byte(nil), msg...), c...)
	input = append(input, rightEncode(uint64(len(c)))...)
	// If the message fits in one chunk, KangarooTwelve is TurboSHAKE with
	// domain 0x07 over M || C || right_encode(len(C)).
	if len(input) <= 8192 {
		d := keccak.New12(rate, outLen, 0x07)
		d.Write(input)
		out := make([]byte, outLen)
		d.Read(out)
		return out
	}
	// RFC 9861's tree mode: the first 8192 bytes are the trunk's first chunk;
	// the remaining message is split into chunks whose TurboSHAKE hashes are
	// compressed with domain 0x06, then the final frame markers follow.
	chaining := []byte{}
	rest := input[8192:]
	// Split the string after the first 8192 bytes into chunks of at most
	// 8192 bytes; each yields one chaining value (RFC 9861 section 3.2).
	for len(rest) > 0 {
		n := 8192
		if len(rest) < n {
			n = len(rest)
		}
		cv := sum(rate, rest[:n], 0x0b, capacityBits/8)
		chaining = append(chaining, cv...)
		rest = rest[n:]
	}
	n := uint64(len(chaining) / (capacityBits / 8))
	final := make([]byte, 0, 8192+len(chaining)+16)
	final = append(final, input[:8192]...)
	final = append(final, 3, 0, 0, 0, 0, 0, 0, 0)
	final = append(final, chaining...)
	final = append(final, rightEncode(n)...)
	final = append(final, 0xff, 0xff)
	d := keccak.New12(rate, outLen, 0x06)
	d.Write(final)
	out := make([]byte, outLen)
	d.Read(out)
	return out
}

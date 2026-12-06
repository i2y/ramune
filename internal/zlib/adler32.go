/* zlib 1.4 -- adler32.c
Copyright (C) 1995-2011, 2016 Mark Adler

This software is provided 'as-is', without any express or implied
warranty.  In no event will the authors be held liable for any damages
arising from the use of this software.

Permission is granted to anyone to use this software for any purpose,
including commercial applications, and to alter it and redistribute it
freely, subject to the following restrictions:

1. The origin of this software must not be misrepresented; you must not
   claim that you wrote the original software. If you use this software
   in a product, an acknowledgment in the product documentation would be
   appreciated but is not required.
2. Altered source versions must be plainly marked as such, and must not be
   misrepresented as being the original software.
3. This notice may not be removed or altered from any source distribution.

Jean-loup Gailly        Mark Adler
jloup@gzip.org          madler@alumni.caltech.edu

This file is an altered version of zlib: a translation of the C source into Go.
*/

package zlib

const adlerBase = 65521 /* largest prime smaller than 65536 */
const adlerNMAX = 5552

/* NMAX is the largest n such that 255n(n+1)/2 + (n+1)(BASE-1) <= 2^32-1 */

// Adler32 is adler32(). Adler32(1, nil) == 1.
func Adler32(adler uint32, buf []byte) uint32 {
	var sum2 uint32
	var n int

	/* split Adler-32 into component sums */
	sum2 = (adler >> 16) & 0xffff
	adler &= 0xffff

	/* in case user likes doing a byte at a time, keep it fast */
	if len(buf) == 1 {
		adler += uint32(buf[0])
		if adler >= adlerBase {
			adler -= adlerBase
		}
		sum2 += adler
		if sum2 >= adlerBase {
			sum2 -= adlerBase
		}
		return adler | (sum2 << 16)
	}

	/* initial Adler-32 value (deferred check for len == 1 speed) */
	if buf == nil {
		return 1
	}

	/* in case short lengths are provided, keep it somewhat fast */
	if len(buf) < 16 {
		for _, c := range buf {
			adler += uint32(c)
			sum2 += adler
		}
		if adler >= adlerBase {
			adler -= adlerBase
		}
		sum2 %= adlerBase /* only added so many BASE's */
		return adler | (sum2 << 16)
	}

	lenRemaining := len(buf)
	offset := 0

	/* do length NMAX blocks -- requires just one modulo operation */
	for lenRemaining >= adlerNMAX {
		lenRemaining -= adlerNMAX
		n = adlerNMAX / 16 /* NMAX is divisible by 16 */
		for {
			/* 16 sums unrolled. The recurrence is expanded algebraically,
			 * removing the serial dependence on adler inside the group.
			 */
			b0, b1, b2, b3 := uint32(buf[offset]), uint32(buf[offset+1]), uint32(buf[offset+2]), uint32(buf[offset+3])
			b4, b5, b6, b7 := uint32(buf[offset+4]), uint32(buf[offset+5]), uint32(buf[offset+6]), uint32(buf[offset+7])
			b8, b9, b10, b11 := uint32(buf[offset+8]), uint32(buf[offset+9]), uint32(buf[offset+10]), uint32(buf[offset+11])
			b12, b13, b14, b15 := uint32(buf[offset+12]), uint32(buf[offset+13]), uint32(buf[offset+14]), uint32(buf[offset+15])
			sum2 += 16*adler + 16*b0 + 15*b1 + 14*b2 + 13*b3 +
				12*b4 + 11*b5 + 10*b6 + 9*b7 + 8*b8 + 7*b9 + 6*b10 +
				5*b11 + 4*b12 + 3*b13 + 2*b14 + b15
			adler += b0 + b1 + b2 + b3 + b4 + b5 + b6 + b7 +
				b8 + b9 + b10 + b11 + b12 + b13 + b14 + b15
			offset += 16
			n--
			if n == 0 {
				break
			}
		}
		adler %= adlerBase
		sum2 %= adlerBase
	}

	/* do remaining bytes (less than NMAX, still just one modulo) */
	if lenRemaining != 0 { /* avoid modulos if none remaining */
		for lenRemaining >= 16 {
			lenRemaining -= 16
			b0, b1, b2, b3 := uint32(buf[offset]), uint32(buf[offset+1]), uint32(buf[offset+2]), uint32(buf[offset+3])
			b4, b5, b6, b7 := uint32(buf[offset+4]), uint32(buf[offset+5]), uint32(buf[offset+6]), uint32(buf[offset+7])
			b8, b9, b10, b11 := uint32(buf[offset+8]), uint32(buf[offset+9]), uint32(buf[offset+10]), uint32(buf[offset+11])
			b12, b13, b14, b15 := uint32(buf[offset+12]), uint32(buf[offset+13]), uint32(buf[offset+14]), uint32(buf[offset+15])
			sum2 += 16*adler + 16*b0 + 15*b1 + 14*b2 + 13*b3 +
				12*b4 + 11*b5 + 10*b6 + 9*b7 + 8*b8 + 7*b9 + 6*b10 +
				5*b11 + 4*b12 + 3*b13 + 2*b14 + b15
			adler += b0 + b1 + b2 + b3 + b4 + b5 + b6 + b7 +
				b8 + b9 + b10 + b11 + b12 + b13 + b14 + b15
			offset += 16
		}
		for lenRemaining != 0 {
			lenRemaining--
			adler += uint32(buf[offset])
			offset++
			sum2 += adler
		}
		adler %= adlerBase
		sum2 %= adlerBase
	}

	/* return recombined sums */
	return adler | (sum2 << 16)
}

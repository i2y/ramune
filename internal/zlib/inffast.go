/* zlib 1.4 -- inffast.c and inffast.h
Copyright (C) 1995-2026 Mark Adler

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

/*
Decode literal, length, and distance codes and write out the resulting
literal and match bytes until either not enough input or output is
available, an end-of-block is encountered, or a data error is encountered.
When large enough input and output buffers are supplied to inflate(), for
example, a 16K input buffer and a 64K output buffer, more than 95% of the
inflate execution time is spent in this routine.

Entry assumptions:

	state->mode == LEN
	strm->avail_in >= 6
	strm->avail_out >= 258
	start >= strm->avail_out
	state->bits < 8

On return, state->mode is one of:

	LEN -- ran out of enough output space or enough available input
	TYPE -- reached end of block code, inflate() to interpret next block
	BAD -- error in block data

Notes:

  - The maximum input bits used by a length/distance pair is 15 bits for the
    length code, 5 bits for the length extra, 15 bits for the distance code,
    and 13 bits for the distance extra. This totals 48 bits, or six bytes.
    Therefore if strm->avail_in >= 6, then there is enough input to avoid
    checking for available input while decoding.

  - The maximum bytes that a single length/distance pair can output is 258
    bytes, which is the maximum length that can be coded. inflate_fast()
    requires strm->avail_out >= 258 for each loop to avoid checking for
    output space.
*/
func inflateFast(strm *Stream, start uint) {
	/* copy state to local variables */
	state := strm.state.(*inflateState)
	input := strm.In
	output := strm.Out
	in := strm.inOff
	last := len(input) - 5
	out := strm.outOff
	beg := out - (int(start) - (len(output) - out))
	end := len(output) - 257
	wsize := state.wsize
	whave := state.whave
	wnext := state.wnext
	window := state.window
	hold := state.hold
	bits := state.bits
	lcode := state.lencode
	dcode := state.distcode
	lmask := uint(1<<state.lenbits) - 1
	dmask := uint(1<<state.distbits) - 1
	var here code
	var op, length, dist uint

	/* decode literals and length/distances until end-of-block or not enough
	   input data or output space */
	for {
		if bits < 15 {
			hold += uint32(input[in]) << bits
			in++
			bits += 8
			hold += uint32(input[in]) << bits
			in++
			bits += 8
		}
		here = lcode[uint(hold)&lmask]
	dolen:
		op = uint(here.bits)
		hold >>= op
		bits -= op
		op = uint(here.op)
		if op == 0 { /* literal */
			output[out] = byte(here.val)
			out++
		} else if (op & 16) != 0 { /* length base */
			length = uint(here.val)
			op &= 15 /* number of extra bits */
			if op != 0 {
				if bits < op {
					hold += uint32(input[in]) << bits
					in++
					bits += 8
				}
				length += uint(hold) & ((1 << op) - 1)
				hold >>= op
				bits -= op
			}
			if bits < 15 {
				hold += uint32(input[in]) << bits
				in++
				bits += 8
				hold += uint32(input[in]) << bits
				in++
				bits += 8
			}
			here = dcode[uint(hold)&dmask]
		dodist:
			op = uint(here.bits)
			hold >>= op
			bits -= op
			op = uint(here.op)
			if (op & 16) != 0 { /* distance base */
				dist = uint(here.val)
				op &= 15 /* number of extra bits */
				if bits < op {
					hold += uint32(input[in]) << bits
					in++
					bits += 8
					if bits < op {
						hold += uint32(input[in]) << bits
						in++
						bits += 8
					}
				}
				dist += uint(hold) & ((1 << op) - 1)
				hold >>= op
				bits -= op
				op = uint(out - beg) /* max distance in output */
				if dist > op {       /* copy the initial part from the window */
					back := dist - op /* distance back in window */
					if back > whave {
						if state.sane != 0 {
							strm.Msg = "invalid distance too far back"
							state.mode = modeBad
							break
						}
					}

					/* The bytes in the circular window are logically ordered by
					 * increasing age modulo wsize. back is the number of bytes from
					 * the newest window byte to the first byte to copy. They are
					 * contiguous up to the end of the window and continue at its
					 * start.
					 */
					pos := (int(wnext) - int(back) + int(wsize)) % int(wsize)
					fromWindow := int(back)
					if fromWindow > int(length) {
						fromWindow = int(length)
					}
					for fromWindow > 0 {
						n := copy(output[out:out+fromWindow], window[pos:wsize])
						out += n
						pos += n
						fromWindow -= n
						if pos == int(wsize) {
							pos = 0
						}
					}
					/* After the window part, the remainder is the output written
					 * earlier in this inflate() call. */
					length -= min(back, length)
				}
				/* Copy direct from output. The source and destination overlap
				 * when dist < length: the copied bytes then repeat with period
				 * dist, so a copy can take every byte from the source's start
				 * up to out, which are already final. Short copies go a byte at
				 * a time. */
				from := out - int(dist)
				if length < 8 {
					for ; length != 0; length-- {
						output[out] = output[from]
						out++
						from++
					}
				} else {
					stop := out + int(length)
					for out < stop {
						out += copy(output[out:stop], output[from:out])
					}
				}
			} else if (op & 64) == 0 { /* 2nd level distance code */
				here = dcode[uint(here.val)+(uint(hold)&((1<<op)-1))]
				goto dodist
			} else {
				strm.Msg = "invalid distance code"
				state.mode = modeBad
				break
			}
		} else if (op & 64) == 0 { /* 2nd level length code */
			here = lcode[uint(here.val)+(uint(hold)&((1<<op)-1))]
			goto dolen
		} else if (op & 32) != 0 { /* end-of-block */
			state.mode = modeType
			break
		} else {
			strm.Msg = "invalid literal/length code"
			state.mode = modeBad
			break
		}
		if in >= last || out >= end {
			break
		}
	}

	/* return unused bytes (on entry, bits < 8, so in won't go too far back) */
	length = bits >> 3
	in -= int(length)
	bits -= length << 3
	hold &= (1 << bits) - 1

	/* update state and return */
	strm.inOff = in
	strm.outOff = out
	state.hold = hold
	state.bits = bits
}

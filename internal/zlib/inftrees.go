/* zlib 1.4 -- inftrees.c and inftrees.h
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

/* Structure for decoding tables. Each entry provides either the information
 * needed to do the operation requested by the code that indexed that table
 * entry, or it provides a pointer to another table that indexes more bits of
 * the code. op indicates whether the entry is a pointer to another table, a
 * literal, a length or distance, an end-of-block, or an invalid code. For a
 * table pointer, the low four bits of op is the number of index bits of that
 * table. For a length or distance, the low four bits of op is the number of
 * extra bits to get after the code. bits is the number of bits in this code or
 * part of the code to drop off of the bit buffer. val is the actual byte to
 * output in the case of a literal, the base length or distance, or the offset
 * from the current table to the next table.
 */
type code struct {
	op   uint8  /* operation, extra bits, table bits */
	bits uint8  /* bits in this part of the code */
	val  uint16 /* offset in table or code value */
}

/* op values as set by inflateTable():
 *   00000000 - literal
 *   0000tttt - table link, tttt != 0 is the number of table index bits
 *   0001eeee - length or distance, eeee is the number of extra bits
 *   01100000 - end of block
 *   01000000 - invalid code
 */

const (
	enoughLens  = 852
	enoughDists = 592
	enough      = enoughLens + enoughDists
)

type codetype int

const (
	codesType codetype = iota
	lensType
	distsType
)

const maxBitsInflate = 15

/*
Build a set of tables to decode the provided canonical Huffman code. The
code lengths are lens[0..codes-1]. The result starts at table, whose indices
are 0..2^bits-1. work is a writable array of at least lens shorts, which is
used as a work area. typ is the type of code to be generated, CODES, LENS,
or DISTS. On return, zero is success, -1 is an invalid code, and +1 means
that ENOUGH isn't enough. The return value is the number of table entries
used; C returns that displacement by advancing the table pointer. bits is
the requested root table index bits, and on return it is the actual root
table index bits. It will differ if the request is greater than the longest
code or if it is less than the shortest code.
*/
func inflateTable(typ codetype, lens []uint16, codes int, table []code, bits *uint, work []uint16) (usedEntries int, result int) {
	var length uint                      /* a code's length in bits */
	var sym uint                         /* index of code symbols */
	var min, max uint                    /* minimum and maximum code lengths */
	var root uint                        /* number of index bits for root table */
	var curr uint                        /* number of index bits for current table */
	var drop uint                        /* code bits to drop for sub-table */
	var left int                         /* number of prefix codes available */
	var used uint                        /* code entries in table used */
	var huff uint                        /* Huffman code */
	var incr uint                        /* for incrementing code, index */
	var fill uint                        /* index for replicating entries */
	var low uint                         /* low bits for current root entry */
	var mask uint                        /* mask for low root bits */
	var here code                        /* table entry for duplication */
	next := 0                            /* next available space in table, relative to table */
	var base []uint16                    /* base value table to use */
	var extra []uint16                   /* extra bits table to use */
	match := uint(0)                     /* use base and extra for symbol >= match */
	var count [maxBitsInflate + 1]uint16 /* number of codes of each length */
	var offs [maxBitsInflate + 1]uint16  /* offsets in table for each length */
	lbase := []uint16{                   /* Length codes 257..285 base */
		3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31,
		35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258, 0, 0,
	}
	lext := []uint16{ /* Length codes 257..285 extra */
		16, 16, 16, 16, 16, 16, 16, 16, 17, 17, 17, 17, 18, 18, 18, 18,
		19, 19, 19, 19, 20, 20, 20, 20, 21, 21, 21, 21, 16, 71, 77,
	}
	dbase := []uint16{ /* Distance codes 0..29 base */
		1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193,
		257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145,
		8193, 12289, 16385, 24577, 0, 0,
	}
	dext := []uint16{ /* Distance codes 0..29 extra */
		16, 16, 16, 16, 17, 17, 18, 18, 19, 19, 20, 20, 21, 21, 22, 22,
		23, 23, 24, 24, 25, 25, 26, 26, 27, 27,
		28, 28, 29, 29, 64, 64,
	}

	/*
	   Process a set of code lengths to create a canonical Huffman code. The
	   code lengths are lens[0..codes-1]. Each length corresponds to the
	   symbols 0..codes-1. The Huffman code is generated by first sorting the
	   symbols by length from short to long, and retaining the symbol order
	   for codes with equal lengths. Then the code starts with all zero bits
	   for the first code of the shortest length, and the codes are integer
	   increments for the same length, and zeros are appended as the length
	   increases. For the deflate format, these bits are stored backwards
	   from their more natural integer increment ordering, and so when the
	   decoding tables are built in the large loop below, the integer codes
	   are incremented backwards.
	*/

	/* accumulate lengths for codes (assumes lens[] all in 0..MAXBITS) */
	for length = 0; length <= maxBitsInflate; length++ {
		count[length] = 0
	}
	for sym = 0; sym < uint(codes); sym++ {
		count[lens[sym]]++
	}

	/* bound code lengths, force root to be within code lengths */
	root = *bits
	for max = maxBitsInflate; max >= 1; max-- {
		if count[max] != 0 {
			break
		}
	}
	if root > max {
		root = max
	}
	if max == 0 { /* no symbols to code at all */
		here.op = 64 /* invalid code marker */
		here.bits = 1
		here.val = 0
		table[0] = here /* make a table to force an error */
		table[1] = here
		*bits = 1
		return 2, 0
	}
	for min = 1; min < max; min++ {
		if count[min] != 0 {
			break
		}
	}
	if root < min {
		root = min
	}

	/* check for an over-subscribed or incomplete set of lengths */
	left = 1
	for length = 1; length <= maxBitsInflate; length++ {
		left <<= 1
		left -= int(count[length])
		if left < 0 {
			return 0, -1 /* over-subscribed */
		}
	}
	if left > 0 && (typ == codesType || max != 1) {
		return 0, -1 /* incomplete set */
	}

	/* generate offsets into symbol table for each length for sorting */
	offs[1] = 0
	for length = 1; length < maxBitsInflate; length++ {
		offs[length+1] = offs[length] + count[length]
	}

	/* sort symbols by length, by symbol order within each length */
	for sym = 0; sym < uint(codes); sym++ {
		if lens[sym] != 0 {
			work[offs[lens[sym]]] = uint16(sym)
			offs[lens[sym]]++
		}
	}

	/*
	   Create and fill in decoding tables. In this loop, the table being
	   filled is at next and has curr index bits. The code being used is huff
	   with length len. That code is converted to an index by dropping drop
	   bits off of the bottom. For codes where len is less than drop + curr,
	   those top drop + curr - len bits are incremented through all values to
	   fill the table with replicated entries.
	*/

	/* set up for code type */
	switch typ {
	case codesType:
		match = 20
	case lensType:
		base = lbase
		extra = lext
		match = 257
	case distsType:
		base = dbase
		extra = dext
	}

	/* initialize state for loop */
	huff = 0         /* starting code */
	sym = 0          /* starting code symbol */
	length = min     /* starting code length */
	next = 0         /* current table to fill in */
	curr = root      /* current table index bits */
	drop = 0         /* current bits to drop from code for index */
	low = ^uint(0)   /* trigger new sub-table when len > root */
	used = 1 << root /* use root table entries */
	mask = used - 1  /* mask for comparing low */

	/* check available table space */
	if (typ == lensType && used > enoughLens) ||
		(typ == distsType && used > enoughDists) {
		return 0, 1
	}

	/* process all codes and make table entries */
	for {
		/* create table entry */
		here.bits = uint8(length - drop)
		if uint(work[sym])+1 < match {
			here.op = 0
			here.val = work[sym]
		} else if uint(work[sym]) >= match {
			here.op = uint8(extra[uint(work[sym])-match])
			here.val = base[uint(work[sym])-match]
		} else {
			here.op = 32 + 64 /* end of block */
			here.val = 0
		}

		/* replicate for those indices with low len bits equal to huff */
		incr = 1 << (length - drop)
		fill = 1 << curr
		min = fill /* save offset to next table */
		for {
			fill -= incr
			table[next+int((huff>>drop)+fill)] = here
			if fill == 0 {
				break
			}
		}

		/* backwards increment the len-bit code huff */
		incr = 1 << (length - 1)
		for huff&incr != 0 {
			incr >>= 1
		}
		if incr != 0 {
			huff &= incr - 1
			huff += incr
		} else {
			huff = 0
		}

		/* go to next symbol, update count, len */
		sym++
		count[length]--
		if count[length] == 0 {
			if length == max {
				break
			}
			length = uint(lens[work[sym]])
		}

		/* create new sub-table if needed */
		if length > root && (huff&mask) != low {
			/* if first time, transition to sub-tables */
			if drop == 0 {
				drop = root
			}

			/* increment past last table */
			next += int(min) /* here min is 1 << curr */

			/* determine length of next table */
			curr = length - drop
			left = 1 << curr
			for curr+drop < max {
				left -= int(count[curr+drop])
				if left <= 0 {
					break
				}
				curr++
				left <<= 1
			}

			/* check for enough space */
			used += 1 << curr
			if (typ == lensType && used > enoughLens) ||
				(typ == distsType && used > enoughDists) {
				return 0, 1
			}

			/* point entry in root table to sub-table */
			low = huff & mask
			table[low].op = uint8(curr)
			table[low].bits = uint8(root)
			table[low].val = uint16(next)
		}
	}

	/* fill in remaining table entry if code is incomplete (guaranteed to have
	   at most one remaining entry, since if the code is incomplete, the
	   maximum code length that was allowed to get this far is one bit) */
	if huff != 0 {
		here.op = 64 /* invalid code marker */
		here.bits = uint8(length - drop)
		here.val = 0
		table[next+int(huff)] = here
	}

	/* set return parameters */
	*bits = root
	return int(used), 0
}

/*
Return state with length and distance decoding tables and index sizes set
to fixed code decoding. The tables are the fixed tables from inffixed.h.
*/
func inflateFixed(state *inflateState) {
	state.lencode = lenfix[:]
	state.lenbits = 9
	state.distcode = distfix[:]
	state.distbits = 5
}

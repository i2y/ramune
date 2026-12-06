/* zlib 1.4 -- trees.c and trees.h
Copyright (C) 1995-2026 Jean-loup Gailly
detect_data_type() function provided freely by Cosmin Truta, 2006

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

import "sync"

/*
 *  ALGORITHM
 *
 *      The "deflation" process uses several Huffman trees. The more
 *      common source values are represented by shorter bit sequences.
 *
 *      Each code tree is stored in a compressed form which is itself
 * a Huffman encoding of the lengths of all the code strings (in
 * ascending order by source values). The actual code strings are
 * reconstructed from the lengths in the inflate process, as described
 * in the deflate specification.
 */

const maxBlBits = 7 /* Bit length codes must not exceed MAX_BL_BITS bits */

const endBlock = 256 /* end of block literal code */

const (
	rep3To6     = 16 /* repeat previous bit length 3-6 times (2 bits of repeat count) */
	repz3To10   = 17 /* repeat a zero length 3-10 times  (3 bits of repeat count) */
	repz11To138 = 18 /* repeat a zero length 11-138 times (7 bits of repeat count) */
)

var extraLbits = [lengthCodes]int /* extra bits for each length code */ {
	0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0,
}

var extraDbits = [dCodes]int /* extra bits for each distance code */ {
	0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13,
}

var extraBlbits = [blCodes]int /* extra bits for each bit length code */ {
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 3, 7,
}

var blOrder = [blCodes]uint8{
	16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15,
}

/* The lengths of the bit length codes are sent in order of decreasing
 * probability, to avoid transmitting the lengths for unused bit length codes.
 */

const distCodeLen = 512 /* see definition of array distCode below */

var staticLtree [lCodes + 2]ctData

/* The static literal tree. Since the bit lengths are imposed, there is no
 * need for the L_CODES extra codes used during heap construction. However
 * the codes 286 and 287 are needed to build a canonical tree.
 */

var staticDtree [dCodes]ctData

/* The static distance tree. (Actually a trivial tree since all codes use
 * 5 bits.)
 */

var distCode [distCodeLen]uint8

/* Distance codes. The first 256 values correspond to the distances
 * 3 .. 258, the last 256 values correspond to the top 8 bits of
 * the 15 bit distances.
 */

var lengthCode [maxMatch - minMatch + 1]uint8

/* length code for each normalized match length (0 == MIN_MATCH) */

var baseLength [lengthCodes]int

/* First normalized length for each code (0 = MIN_MATCH) */

var baseDist [dCodes]int

/* First normalized distance for each code (0 = distance of 1) */

var staticLDesc = staticTreeDesc{nil, extraLbits[:], literals + 1, lCodes, maxBits}
var staticDDesc = staticTreeDesc{nil, extraDbits[:], 0, dCodes, maxBits}
var staticBlDesc = staticTreeDesc{nil, extraBlbits[:], 0, blCodes, maxBlBits}

var staticTreesOnce sync.Once

/* Output a short LSB first on the stream.
 * IN assertion: there is enough room in pendingBuf.
 */
func putShort(s *deflateState, w int) {
	s.putByte(byte(w & 0xff))
	s.putByte(byte(uint16(w) >> 8))
}

/* Reverse the first len bits of a code, using straightforward code (a faster
 * method would use a table)
 * IN assertion: 1 <= len <= 15
 */
func biReverse(code uint, length int) uint {
	res := uint(0)
	for {
		res |= code & 1
		code >>= 1
		res <<= 1
		length--
		if length <= 0 {
			break
		}
	}
	return res >> 1
}

/* Flush the bit buffer, keeping at most 7 bits in it. */
func biFlush(s *deflateState) {
	if s.biValid == 16 {
		putShort(s, int(s.biBuf))
		s.biBuf = 0
		s.biValid = 0
	} else if s.biValid >= 8 {
		s.putByte(byte(s.biBuf))
		s.biBuf >>= 8
		s.biValid -= 8
	}
}

/* Flush the bit buffer and align the output on a byte boundary */
func biWindup(s *deflateState) {
	if s.biValid > 8 {
		putShort(s, int(s.biBuf))
	} else if s.biValid > 0 {
		s.putByte(byte(s.biBuf))
	}
	s.biUsed = ((s.biValid - 1) & 7) + 1
	s.biBuf = 0
	s.biValid = 0
}

/* Generate the codes for a given tree and bit counts (which need not be
 * optimal).
 * IN assertion: the array bl_count contains the bit length statistics for
 * the given tree and the field len is set for all tree elements.
 * OUT assertion: the field code is set for all tree elements of non
 *     zero code length.
 */
func genCodes(tree []ctData, maxCode int, blCount *[maxBits + 1]uint16) {
	var nextCode [maxBits + 1]uint16 /* next code value for each bit length */
	code := uint(0)                  /* running code value */

	/* The distribution counts are first used to generate the code values
	 * without bit reversal.
	 */
	for bits := 1; bits <= maxBits; bits++ {
		code = (code + uint(blCount[bits-1])) << 1
		nextCode[bits] = uint16(code)
	}
	/* The bit counts in bl_count are consistent. The last code is all ones. */

	for n := 0; n <= maxCode; n++ {
		length := int(tree[n].len)
		if length == 0 {
			continue
		}
		/* Now reverse the bits */
		tree[n].code = uint16(biReverse(uint(nextCode[length]), length))
		nextCode[length]++
	}
}

/* Send a code of the given tree. c and tree must not have side effects */
func sendCode(s *deflateState, c int, tree []ctData) {
	sendBits(s, int(tree[c].code), int(tree[c].len))
}

/* Send a value on a given number of bits.
 * IN assertion: length <= 16 and value fits in length bits.
 */
func sendBits(s *deflateState, value, length int) {
	if s.biValid > bufSize-length {
		oldValid := s.biValid
		s.biBuf |= uint16(value << uint(oldValid))
		putShort(s, int(s.biBuf))
		s.biBuf = uint16(value >> uint(bufSize-oldValid))
		s.biValid += length - bufSize
	} else {
		s.biBuf |= uint16(value << uint(s.biValid))
		s.biValid += length
	}
}

/* Initialize the various 'constant' tables. The C library normally includes
 * these initialized tables from trees.h. This translation performs exactly the
 * construction shown in trees.c's GEN_TREES_H branch once at first use.
 */
func trStaticInit() {
	var blCount [maxBits + 1]uint16
	/* number of codes at each bit length for an optimal tree */

	/* Initialize the mapping length (0..255) -> length code (0..28) */
	length := 0
	for code := 0; code < lengthCodes-1; code++ {
		baseLength[code] = length
		for n := 0; n < (1 << uint(extraLbits[code])); n++ {
			lengthCode[length] = uint8(code)
			length++
		}
	}
	/* Note that the length 255 (match length 258) can be represented
	 * in two different ways: code 284 + 5 bits or code 285, so we
	 * overwrite length_code[255] to use the best encoding:
	 */
	lengthCode[length-1] = uint8(lengthCodes - 1)

	/* Initialize the mapping dist (0..32K) -> dist code (0..29) */
	dist := 0
	code := 0
	for ; code < 16; code++ {
		baseDist[code] = dist
		for n := 0; n < (1 << uint(extraDbits[code])); n++ {
			distCode[dist] = uint8(code)
			dist++
		}
	}
	dist >>= 7 /* from now on, all distances are divided by 128 */
	for ; code < dCodes; code++ {
		baseDist[code] = dist << 7
		for n := 0; n < (1 << uint(extraDbits[code]-7)); n++ {
			distCode[256+dist] = uint8(code)
			dist++
		}
	}

	/* Construct the codes of the static literal tree */
	for bits := 0; bits <= maxBits; bits++ {
		blCount[bits] = 0
	}
	n := 0
	for n <= 143 {
		staticLtree[n].len = 8
		blCount[8]++
		n++
	}
	for n <= 255 {
		staticLtree[n].len = 9
		blCount[9]++
		n++
	}
	for n <= 279 {
		staticLtree[n].len = 7
		blCount[7]++
		n++
	}
	for n <= 287 {
		staticLtree[n].len = 8
		blCount[8]++
		n++
	}
	/* Codes 286 and 287 do not exist, but we must include them in the
	 * tree construction to get a canonical Huffman tree (longest code
	 * all ones)
	 */
	genCodes(staticLtree[:], lCodes+1, &blCount)

	/* The static distance tree is trivial: */
	for n = 0; n < dCodes; n++ {
		staticDtree[n].len = 5
		staticDtree[n].code = uint16(biReverse(uint(n), 5))
	}

	staticLDesc.staticTree = staticLtree[:]
	staticDDesc.staticTree = staticDtree[:]
}

/* Initialize a new block. */
func initBlock(s *deflateState) {
	/* Initialize the trees. */
	for n := 0; n < lCodes; n++ {
		s.dynLtree[n].freq = 0
	}
	for n := 0; n < dCodes; n++ {
		s.dynDtree[n].freq = 0
	}
	for n := 0; n < blCodes; n++ {
		s.blTree[n].freq = 0
	}

	s.dynLtree[endBlock].freq = 1
	s.optLen, s.staticLen = 0, 0
	s.symNext, s.matches = 0, 0
}

/* Initialize the tree data structures for a new zlib stream. */
func trInit(s *deflateState) {
	staticTreesOnce.Do(trStaticInit)

	s.lDesc.dynTree = s.dynLtree[:]
	s.lDesc.statDesc = &staticLDesc

	s.dDesc.dynTree = s.dynDtree[:]
	s.dDesc.statDesc = &staticDDesc

	s.blDesc.dynTree = s.blTree[:]
	s.blDesc.statDesc = &staticBlDesc

	s.biBuf = 0
	s.biValid = 0
	s.biUsed = 0

	/* Initialize the first block of the first file: */
	initBlock(s)
}

const smallest = 1

/* Index within the heap array of least frequent node in the Huffman tree */

/* Compares two subtrees, using the tree depth as tie breaker when
 * the subtrees have equal frequency. This minimizes the worst case length.
 */
func smaller(tree []ctData, n, m int, depth *[2*lCodes + 1]uint8) bool {
	return tree[n].freq < tree[m].freq ||
		(tree[n].freq == tree[m].freq && depth[n] <= depth[m])
}

/* Restore the heap property by moving down the tree starting at node k,
 * exchanging a node with the smallest of its two sons if necessary, stopping
 * when the heap property is re-established (each father smaller than its
 * two sons).
 */
func pqdownheap(s *deflateState, tree []ctData, k int) {
	v := s.heap[k]
	j := k << 1 /* left son of k */
	for j <= s.heapLen {
		/* Set j to the smallest of the two sons: */
		if j < s.heapLen && smaller(tree, s.heap[j+1], s.heap[j], &s.depth) {
			j++
		}
		/* Exit if v is smaller than both sons */
		if smaller(tree, v, s.heap[j], &s.depth) {
			break
		}

		/* Exchange v with the smallest son */
		s.heap[k] = s.heap[j]
		k = j

		/* And continue down the tree, setting j to the left son of k */
		j <<= 1
	}
	s.heap[k] = v
}

/* Compute the optimal bit lengths for a tree and update the total bit length
 * for the current block.
 * IN assertion: the fields freq and dad are set, heap[heap_max] and
 *    above are the tree nodes sorted by increasing frequency.
 * OUT assertions: the field len is set to the optimal bit length, the
 *     array bl_count contains the frequencies for each bit length.
 *     The length opt_len is updated; static_len is also updated if stree is
 *     not null.
 */
func genBitlen(s *deflateState, desc *treeDesc) {
	tree := desc.dynTree
	maxCode := desc.maxCode
	stree := desc.statDesc.staticTree
	extra := desc.statDesc.extraBits
	base := desc.statDesc.extraBase
	maxLength := desc.statDesc.maxLength
	overflow := 0 /* number of elements with bit length too large */

	for bits := 0; bits <= maxBits; bits++ {
		s.blCount[bits] = 0
	}

	/* In a first pass, compute the optimal bit lengths (which may
	 * overflow in the case of the bit length tree).
	 */
	tree[s.heap[s.heapMax]].len = 0 /* root of the heap */

	for h := s.heapMax + 1; h < heapSize; h++ {
		n := s.heap[h]
		bits := int(tree[tree[n].dad].len) + 1
		if bits > maxLength {
			bits = maxLength
			overflow++
		}
		tree[n].len = uint16(bits)
		/* We overwrite tree[n].dad which is no longer needed in C. Go keeps
		 * the union members separate, but dad is not read after this point.
		 */

		if n > maxCode {
			continue /* not a leaf node */
		}

		s.blCount[bits]++
		xbits := 0
		if n >= base {
			xbits = extra[n-base]
		}
		f := tree[n].freq
		s.optLen += uint64(f) * uint64(bits+xbits)
		if stree != nil {
			s.staticLen += uint64(f) * uint64(int(stree[n].len)+xbits)
		}
	}
	if overflow == 0 {
		return
	}

	/* This happens for example on obj2 and pic of the Calgary corpus */

	/* Find the first bit length which could increase: */
	for overflow > 0 {
		bits := maxLength - 1
		for s.blCount[bits] == 0 {
			bits--
		}
		s.blCount[bits]--      /* move one leaf down the tree */
		s.blCount[bits+1] += 2 /* move one overflow item as its brother */
		s.blCount[maxLength]--
		/* The brother of the overflow item also moves one step up,
		 * but this does not affect bl_count[max_length]
		 */
		overflow -= 2
	}

	/* Now recompute all bit lengths, scanning in increasing frequency.
	 * h is still equal to HEAP_SIZE. (It is simpler to reconstruct all
	 * lengths instead of fixing only the wrong ones. This idea is taken
	 * from 'ar' written by Haruhiko Okumura.)
	 */
	h := heapSize
	for bits := maxLength; bits != 0; bits-- {
		n := int(s.blCount[bits])
		for n != 0 {
			h--
			m := s.heap[h]
			if m > maxCode {
				continue
			}
			if int(tree[m].len) != bits {
				s.optLen += (uint64(bits) - uint64(tree[m].len)) * uint64(tree[m].freq)
				tree[m].len = uint16(bits)
			}
			n--
		}
	}
}

/* Construct one Huffman tree and assigns the code bit strings and lengths.
 * Update the total bit length for the current block.
 * IN assertion: the field freq is set for all tree elements.
 * OUT assertions: the fields len and code are set to the optimal bit length
 *     and corresponding code. The length opt_len is updated; static_len is
 *     also updated if stree is not null. The field max_code is set.
 */
func buildTree(s *deflateState, desc *treeDesc) {
	tree := desc.dynTree
	stree := desc.statDesc.staticTree
	elems := desc.statDesc.elems
	maxCode := -1 /* largest code with non zero frequency */

	/* Construct the initial heap, with least frequent element in
	 * heap[SMALLEST]. The sons of heap[n] are heap[2*n] and heap[2*n + 1].
	 * heap[0] is not used.
	 */
	s.heapLen, s.heapMax = 0, heapSize

	for n := 0; n < elems; n++ {
		if tree[n].freq != 0 {
			s.heapLen++
			s.heap[s.heapLen] = n
			maxCode = n
			s.depth[n] = 0
		} else {
			tree[n].len = 0
		}
	}

	/* The pkzip format requires that at least one distance code exists,
	 * and that at least one bit should be sent even if there is only one
	 * possible code. So to avoid special checks later on we force at least
	 * two codes of non zero frequency.
	 */
	for s.heapLen < 2 {
		var node int
		if maxCode < 2 {
			maxCode++
			node = maxCode
		} else {
			node = 0
		}
		s.heapLen++
		s.heap[s.heapLen] = node
		tree[node].freq = 1
		s.depth[node] = 0
		s.optLen--
		if stree != nil {
			s.staticLen -= uint64(stree[node].len)
		}
		/* node is 0 or 1 so it does not have extra bits */
	}
	desc.maxCode = maxCode

	/* The elements heap[heap_len/2 + 1 .. heap_len] are leaves of the tree,
	 * establish sub-heaps of increasing lengths:
	 */
	for n := s.heapLen / 2; n >= 1; n-- {
		pqdownheap(s, tree, n)
	}

	/* Construct the Huffman tree by repeatedly combining the least two
	 * frequent nodes.
	 */
	node := elems /* next internal node of the tree */
	for {
		/* n = node of least frequency */
		n := s.heap[smallest]
		s.heap[smallest] = s.heap[s.heapLen]
		s.heapLen--
		pqdownheap(s, tree, smallest)
		m := s.heap[smallest] /* m = node of next least frequency */

		s.heapMax--
		s.heap[s.heapMax] = n /* keep the nodes sorted by frequency */
		s.heapMax--
		s.heap[s.heapMax] = m

		/* Create a new node father of n and m */
		tree[node].freq = tree[n].freq + tree[m].freq
		if s.depth[n] >= s.depth[m] {
			s.depth[node] = s.depth[n] + 1
		} else {
			s.depth[node] = s.depth[m] + 1
		}
		tree[n].dad = uint16(node)
		tree[m].dad = uint16(node)

		/* and insert the new node in the heap */
		s.heap[smallest] = node
		node++
		pqdownheap(s, tree, smallest)

		if s.heapLen < 2 {
			break
		}
	}

	s.heapMax--
	s.heap[s.heapMax] = s.heap[smallest]

	/* At this point, the fields freq and dad are set. We can now
	 * generate the bit lengths.
	 */
	genBitlen(s, desc)

	/* The field len is now set, we can generate the bit codes */
	genCodes(tree, maxCode, &s.blCount)
}

/* Scan a literal or distance tree to determine the frequencies of the codes
 * in the bit length tree.
 */
func scanTree(s *deflateState, tree []ctData, maxCode int) {
	prevlen := -1               /* last emitted length */
	nextlen := int(tree[0].len) /* length of next code */
	count := 0                  /* repeat count of the current code */
	maxCount := 7               /* max repeat count */
	minCount := 4               /* min repeat count */

	if nextlen == 0 {
		maxCount, minCount = 138, 3
	}
	tree[maxCode+1].len = 0xffff /* guard */

	for n := 0; n <= maxCode; n++ {
		curlen := nextlen /* length of current code */
		nextlen = int(tree[n+1].len)
		count++
		if count < maxCount && curlen == nextlen {
			continue
		} else if count < minCount {
			s.blTree[curlen].freq += uint16(count)
		} else if curlen != 0 {
			if curlen != prevlen {
				s.blTree[curlen].freq++
			}
			s.blTree[rep3To6].freq++
		} else if count <= 10 {
			s.blTree[repz3To10].freq++
		} else {
			s.blTree[repz11To138].freq++
		}
		count = 0
		prevlen = curlen
		if nextlen == 0 {
			maxCount, minCount = 138, 3
		} else if curlen == nextlen {
			maxCount, minCount = 6, 3
		} else {
			maxCount, minCount = 7, 4
		}
	}
}

/* Send a literal or distance tree in compressed form, using the codes in
 * bl_tree.
 */
func sendTree(s *deflateState, tree []ctData, maxCode int) {
	prevlen := -1               /* last emitted length */
	nextlen := int(tree[0].len) /* length of next code */
	count := 0                  /* repeat count of the current code */
	maxCount := 7               /* max repeat count */
	minCount := 4               /* min repeat count */

	/* tree[max_code + 1].len = -1; -- guard already set */
	if nextlen == 0 {
		maxCount, minCount = 138, 3
	}

	for n := 0; n <= maxCode; n++ {
		curlen := nextlen /* length of current code */
		nextlen = int(tree[n+1].len)
		count++
		if count < maxCount && curlen == nextlen {
			continue
		} else if count < minCount {
			for {
				sendCode(s, curlen, s.blTree[:])
				count--
				if count == 0 {
					break
				}
			}
		} else if curlen != 0 {
			if curlen != prevlen {
				sendCode(s, curlen, s.blTree[:])
				count--
			}
			/* IN assertion: 3 <= count <= 6 */
			sendCode(s, rep3To6, s.blTree[:])
			sendBits(s, count-3, 2)
		} else if count <= 10 {
			sendCode(s, repz3To10, s.blTree[:])
			sendBits(s, count-3, 3)
		} else {
			sendCode(s, repz11To138, s.blTree[:])
			sendBits(s, count-11, 7)
		}
		count = 0
		prevlen = curlen
		if nextlen == 0 {
			maxCount, minCount = 138, 3
		} else if curlen == nextlen {
			maxCount, minCount = 6, 3
		} else {
			maxCount, minCount = 7, 4
		}
	}
}

/* Construct the Huffman tree for the bit lengths and return the index in
 * bl_order of the last bit length code to send.
 */
func buildBlTree(s *deflateState) int {
	/* Determine the bit length frequencies for literal and distance trees */
	scanTree(s, s.dynLtree[:], s.lDesc.maxCode)
	scanTree(s, s.dynDtree[:], s.dDesc.maxCode)

	/* Build the bit length tree: */
	buildTree(s, &s.blDesc)
	/* opt_len now includes the length of the tree representations, except the
	 * lengths of the bit lengths codes and the 5 + 5 + 4 bits for the counts.
	 */

	/* Determine the number of bit length codes to send. The pkzip format
	 * requires that at least 4 bit length codes be sent. (appnote.txt says
	 * 3 but the actual value used is 4.)
	 */
	maxBlindex := blCodes - 1 /* index of last bit length code of non zero freq */
	for ; maxBlindex >= 3; maxBlindex-- {
		if s.blTree[blOrder[maxBlindex]].len != 0 {
			break
		}
	}
	/* Update opt_len to include the bit length tree and counts */
	s.optLen += uint64(3*(maxBlindex+1) + 5 + 5 + 4)

	return maxBlindex
}

/* Send the header for a block using dynamic Huffman trees: the counts, the
 * lengths of the bit length codes, the literal tree and the distance tree.
 * IN assertion: lcodes >= 257, dcodes >= 1, blcodes >= 4.
 */
func sendAllTrees(s *deflateState, lcodes, dcodes, blcodes int) {
	sendBits(s, lcodes-257, 5) /* not +255 as stated in appnote.txt */
	sendBits(s, dcodes-1, 5)
	sendBits(s, blcodes-4, 4) /* not -3 as stated in appnote.txt */
	for rank := 0; rank < blcodes; rank++ {
		sendBits(s, int(s.blTree[blOrder[rank]].len), 3)
	}

	sendTree(s, s.dynLtree[:], lcodes-1) /* literal tree */
	sendTree(s, s.dynDtree[:], dcodes-1) /* distance tree */
}

/* Send a stored block */
func trStoredBlock(s *deflateState, buf []byte, storedLen int, last int) {
	sendBits(s, (storedBlock<<1)+last, 3) /* send block type */
	biWindup(s)                           /* align on byte boundary */
	putShort(s, storedLen)
	putShort(s, int(^uint16(storedLen)))
	if storedLen != 0 {
		copy(s.pendingBuf[s.pending:], buf[:storedLen])
	}
	s.pending += storedLen
}

/* Flush the bits in the bit buffer to pending output (leaves at most 7 bits) */
func trFlushBits(s *deflateState) {
	biFlush(s)
}

/* Send one empty static block to give enough lookahead for inflate.
 * This takes 10 bits, of which 7 may remain in the bit buffer.
 */
func trAlign(s *deflateState) {
	sendBits(s, staticTrees<<1, 3)
	sendCode(s, endBlock, staticLtree[:])
	biFlush(s)
}

/* Send the block data compressed using the given Huffman trees */
func compressBlock(s *deflateState, ltree, dtree []ctData) {
	var dist int  /* distance of matched string */
	var lc int    /* match length or unmatched char (if dist == 0) */
	sx := 0       /* running index in symbol buffers */
	var code int  /* the code to send */
	var extra int /* number of extra bits to send */

	if s.symNext != 0 {
		for {
			base := s.litBufsize + sx
			dist = int(s.pendingBuf[base]) & 0xff
			sx++
			base = s.litBufsize + sx
			dist += (int(s.pendingBuf[base]) & 0xff) << 8
			sx++
			base = s.litBufsize + sx
			lc = int(s.pendingBuf[base])
			sx++
			if dist == 0 {
				sendCode(s, lc, ltree) /* send a literal byte */
			} else {
				/* Here, lc is the match length - MIN_MATCH */
				code = int(lengthCode[lc])
				sendCode(s, code+literals+1, ltree) /* send length code */
				extra = extraLbits[code]
				if extra != 0 {
					lc -= baseLength[code]
					sendBits(s, lc, extra) /* send the extra length bits */
				}
				dist-- /* dist is now the match distance - 1 */
				code = dCode(dist)

				sendCode(s, code, dtree) /* send the distance code */
				extra = extraDbits[code]
				if extra != 0 {
					dist -= baseDist[code]
					sendBits(s, dist, extra) /* send the extra bits */
				}
			} /* literal or match pair ? */

			if sx >= s.symNext {
				break
			}
		}
	}

	sendCode(s, endBlock, ltree)
}

/* Check if the data type is TEXT or BINARY, using the following algorithm:
 * - TEXT if the two conditions below are satisfied:
 *    a) There are no non-portable control characters belonging to the
 *       "block list" (0..6, 14..25, 28..31).
 *    b) There is at least one printable character belonging to the
 *       "allow list" (9 {TAB}, 10 {LF}, 13 {CR}, 32..255).
 * - BINARY otherwise.
 * - The following partially-portable control characters form a
 *   "gray list" that is ignored in this detection algorithm:
 *   (7 {BEL}, 8 {BS}, 11 {VT}, 12 {FF}, 26 {SUB}, 27 {ESC}).
 * IN assertion: the fields Freq of dyn_ltree are set.
 */
func detectDataType(s *deflateState) int {
	/* block_mask is the bit mask of block-listed bytes
	 * set bits 0..6, 14..25, and 28..31
	 * 0xf3ffc07f = binary 11110011111111111100000001111111
	 */
	blockMask := uint32(0xf3ffc07f)

	/* Check for non-textual ("block-listed") bytes. */
	for n := 0; n <= 31; n++ {
		if (blockMask&1) != 0 && s.dynLtree[n].freq != 0 {
			return Binary
		}
		blockMask >>= 1
	}

	/* Check for textual ("allow-listed") bytes. */
	if s.dynLtree[9].freq != 0 || s.dynLtree[10].freq != 0 ||
		s.dynLtree[13].freq != 0 {
		return Text
	}
	for n := 32; n < literals; n++ {
		if s.dynLtree[n].freq != 0 {
			return Text
		}
	}

	/* There are no "block-listed" or "allow-listed" bytes:
	 * this stream either is empty or has tolerated ("gray-listed") bytes only.
	 */
	return Binary
}

func dCode(dist int) int {
	if dist < 256 {
		return int(distCode[dist])
	}
	return int(distCode[256+(dist>>7)])
}

/* Determine the best encoding for the current block: dynamic trees, static
 * trees or store, and write out the encoded block.
 */
func trFlushBlock(s *deflateState, buf []byte, storedLen int, last int) {
	var optLenb, staticLenb uint64 /* opt_len and static_len in bytes */
	maxBlindex := 0                /* index of last bit length code of non zero freq */

	/* Build the Huffman trees unless a stored block is forced */
	if s.level > 0 {
		/* Check if the file is binary or text */
		if s.strm.DataType == Unknown {
			s.strm.DataType = detectDataType(s)
		}

		/* Construct the literal and distance trees */
		buildTree(s, &s.lDesc)
		buildTree(s, &s.dDesc)
		/* At this point, opt_len and static_len are the total bit lengths of
		 * the compressed block data, excluding the tree representations.
		 */

		/* Build the bit length tree for the above two trees, and get the index
		 * in bl_order of the last bit length code to send.
		 */
		maxBlindex = buildBlTree(s)

		/* Determine the best encoding. Compute the block lengths in bytes. */
		optLenb = (s.optLen + 3 + 7) >> 3
		staticLenb = (s.staticLen + 3 + 7) >> 3

		if staticLenb <= optLenb || s.strategy == Fixed {
			optLenb = staticLenb
		}
	} else {
		optLenb = uint64(storedLen + 5) /* force a stored block */
		staticLenb = optLenb
	}

	if uint64(storedLen+4) <= optLenb && buf != nil {
		/* 4: two words for the lengths. The test buf != nil is only necessary
		 * if LIT_BUFSIZE > WSIZE. Otherwise we can't have processed more than
		 * WSIZE input bytes since the last block flush, because compression
		 * would have been successful. If LIT_BUFSIZE <= WSIZE, it is never
		 * too late to transform a block into a stored block.
		 */
		trStoredBlock(s, buf, storedLen, last)
	} else if staticLenb == optLenb {
		sendBits(s, (staticTrees<<1)+last, 3)
		compressBlock(s, staticLtree[:], staticDtree[:])
	} else {
		sendBits(s, (dynTrees<<1)+last, 3)
		sendAllTrees(s, s.lDesc.maxCode+1, s.dDesc.maxCode+1, maxBlindex+1)
		compressBlock(s, s.dynLtree[:], s.dynDtree[:])
	}
	initBlock(s)

	if last != 0 {
		biWindup(s)
	}
}

/* Save the match info and tally the frequency counts. Return true if
 * the current block must be flushed. This is zlib's _tr_tally() function;
 * the compressor loops use the same inline expansions as the non-debug C build.
 */
func trTally(s *deflateState, dist, lc int) bool {
	base := s.litBufsize + s.symNext
	s.pendingBuf[base] = byte(dist)
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = byte(dist >> 8)
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = byte(lc)
	s.symNext++
	if dist == 0 {
		/* lc is the unmatched char */
		s.dynLtree[lc].freq++
	} else {
		s.matches++
		/* Here, lc is the match length - MIN_MATCH */
		dist-- /* dist = match distance - 1 */
		s.dynLtree[int(lengthCode[lc])+literals+1].freq++
		s.dynDtree[dCode(dist)].freq++
	}
	return s.symNext == s.symEnd
}

/* Inline expansions of _tr_tally_lit and _tr_tally_dist used in the
 * non-debug C build. Unlike _tr_tally(), they do not update s.matches.
 */
func (s *deflateState) trTallyLit(c byte) (flush bool) {
	base := s.litBufsize + s.symNext
	s.pendingBuf[base] = 0
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = 0
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = c
	s.symNext++
	s.dynLtree[c].freq++
	flush = s.symNext == s.symEnd
	return flush
}

func (s *deflateState) trTallyDist(distance, length int) (flush bool) {
	lengthByte := byte(length)
	dist := uint16(distance)
	base := s.litBufsize + s.symNext
	s.pendingBuf[base] = byte(dist)
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = byte(dist >> 8)
	s.symNext++
	base = s.litBufsize + s.symNext
	s.pendingBuf[base] = lengthByte
	s.symNext++
	dist--
	s.dynLtree[int(lengthCode[lengthByte])+literals+1].freq++
	s.dynDtree[dCode(int(dist))].freq++
	flush = s.symNext == s.symEnd
	return flush
}

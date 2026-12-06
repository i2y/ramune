/* zlib 1.4 -- deflate.c and deflate.h
Copyright (C) 1995-2026 Jean-loup Gailly and Mark Adler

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
 *  ALGORITHM
 *
 *      The "deflation" process depends on being able to identify portions
 *      of the input text which are identical to earlier input (within a
 *      sliding window trailing behind the input currently being processed).
 *
 *      The most straightforward technique turns out to be the fastest for
 *      most input files: try all possible matches and select the longest.
 *      The key feature of this algorithm is that insertions into the string
 *      dictionary are very simple and thus fast, and deletions are avoided
 *      completely. Insertions are performed at each input character, whereas
 *      string matches are performed only when the previous match ends. So it
 *      is preferable to spend more time in matches to allow very fast string
 *      insertions and avoid deletions. The matching algorithm for small
 *      strings is inspired from that of Rabin & Karp. A brute force approach
 *      is used to find longer strings when a small match has been found.
 *      A similar algorithm is used in comic (by Jan-Mark Wams) and freeze
 *      (by Leonid Broukhis).
 *         A previous version of this file used a more sophisticated algorithm
 *      (by Fiala and Greene) which is guaranteed to run in linear amortized
 *      time, but has a larger average cost, uses more memory and is patented.
 *      However the F&G algorithm may be faster for some highly redundant
 *      files if the parameter max_chain_length (described below) is too large.
 */

const (
	lengthCodes = 29  /* number of length codes, not counting the special END_BLOCK code */
	literals    = 256 /* number of literal bytes 0..255 */
	lCodes      = literals + 1 + lengthCodes
	dCodes      = 30
	blCodes     = 19
	heapSize    = 2*lCodes + 1
	maxBits     = 15
	bufSize     = 16 /* size of bit buffer in bi_buf */

	initState    = 42  /* zlib header -> BUSY_STATE */
	gzipState    = 57  /* gzip header -> BUSY_STATE | EXTRA_STATE */
	extraState   = 69  /* gzip extra block -> NAME_STATE */
	nameState    = 73  /* gzip file name -> COMMENT_STATE */
	commentState = 91  /* gzip comment -> HCRC_STATE */
	hcrcState    = 103 /* gzip header CRC -> BUSY_STATE */
	busyState    = 113 /* deflate -> FINISH_STATE */
	finishState  = 666 /* stream complete */
)

type ctData struct {
	freq uint16 /* frequency count */
	code uint16 /* bit string */
	dad  uint16 /* father node in Huffman tree */
	len  uint16 /* length of bit string */
}

type staticTreeDesc struct {
	staticTree []ctData /* static tree or nil */
	extraBits  []int    /* extra bits for each code or nil */
	extraBase  int      /* base index for extra_bits */
	elems      int      /* max number of elements in the tree */
	maxLength  int      /* max bit length for the codes */
}

type treeDesc struct {
	dynTree  []ctData /* the dynamic tree */
	maxCode  int      /* largest code with non zero frequency */
	statDesc *staticTreeDesc
}

type deflateState struct {
	strm           *Stream /* pointer back to this zlib stream */
	status         int     /* as the name implies */
	pendingBuf     []byte  /* output still pending */
	pendingBufSize int     /* size of pending_buf */
	pendingOut     int     /* next pending byte to output to the stream */
	pending        int     /* nb of bytes in the pending buffer */
	wrap           int     /* bit 0 true for zlib, bit 1 true for gzip */
	gzindex        int     /* where in extra, name, or comment */
	method         byte    /* can only be DEFLATED */
	lastFlush      int     /* value of flush param for previous deflate call */

	/* used by deflate.c: */

	wSize int /* LZ77 window size (32K by default) */
	wBits int /* log2(w_size)  (8..16) */
	wMask int /* w_size - 1 */

	window []byte
	/* Sliding window. Input bytes are read into the second half of the window,
	 * and move to the first half later to keep a dictionary of at least wSize
	 * bytes. With this organization, matches are limited to a distance of
	 * wSize-MIN_LOOKAHEAD bytes, but this ensures that IO is always
	 * performed with a length multiple of the block size. Also, it limits
	 * the window size to 64K, which is quite useful on MSDOS.
	 * To do: use the user input buffer as sliding window.
	 */

	windowSize int
	/* Actual size of window: 2*wSize, except when the user input buffer
	 * is directly used as sliding window.
	 */

	prev []uint16
	/* Link to older string with same hash index. To limit the size of this
	 * array to 64K, this link is maintained only for the last 32K strings.
	 * An index in this array is thus a window index modulo 32K.
	 */

	head []uint16 /* Heads of the hash chains or NIL. */

	insH      int /* hash index of string to be inserted */
	hashSize  int /* number of elements in hash table */
	hashBits  int /* log2(hash_size) */
	hashMask  int /* hash_size-1 */
	hashShift int
	/* Number of bits by which ins_h must be shifted at each input
	 * step. It must be such that after MIN_MATCH steps, the oldest
	 * byte no longer takes part in the hash key, that is:
	 *   hash_shift * MIN_MATCH >= hash_bits
	 */

	blockStart int
	/* Window position at the beginning of the current output block. Gets
	 * negative when the window is moved backwards.
	 */

	matchLength    int /* length of best match */
	prevMatch      int /* previous match */
	matchAvailable int /* set if previous match exists */
	strstart       int /* start of string to insert */
	matchStart     int /* start of matching string */
	lookahead      int /* number of valid bytes ahead in window */

	prevLength int
	/* Length of the best match at previous step. Matches not greater than this
	 * are discarded. This is used in the lazy match evaluation.
	 */

	maxChainLength int
	/* To speed up deflation, hash chains are never searched beyond this
	 * length.  A higher limit improves compression ratio but degrades the
	 * speed.
	 */

	maxLazyMatch int
	/* Attempt to find a better match only when the current match is strictly
	 * smaller than this value. This mechanism is used only for compression
	 * levels >= 4. max_insert_length is the same field; it is used only for
	 * compression levels <= 3.
	 */

	level    int /* compression level (1..9) */
	strategy int /* favor or force Huffman coding */

	goodMatch int
	/* Use a faster search when the previous match is longer than this */

	niceMatch int /* Stop searching when current match exceeds this */

	/* used by trees.c: */
	dynLtree [heapSize]ctData      /* literal and length tree */
	dynDtree [2*dCodes + 1]ctData  /* distance tree */
	blTree   [2*blCodes + 1]ctData /* Huffman tree for bit lengths */

	lDesc  treeDesc /* desc. for literal tree */
	dDesc  treeDesc /* desc. for distance tree */
	blDesc treeDesc /* desc. for bit length tree */

	blCount [maxBits + 1]uint16
	/* number of codes at each bit length for an optimal tree */

	heap    [2*lCodes + 1]int /* heap used to build the Huffman trees */
	heapLen int               /* number of elements in the heap */
	heapMax int               /* element of largest frequency */
	/* The sons of heap[n] are heap[2*n] and heap[2*n+1]. heap[0] is not used.
	 * The same heap array is used to build all trees.
	 */

	depth [2*lCodes + 1]uint8
	/* Depth of each subtree used as tie breaker for trees of equal frequency */

	litBufsize int
	/* Size of match buffer for literals/lengths. There are four reasons for
	 * limiting lit_bufsize to 64K, including keeping frequencies in 16-bit
	 * counters and allowing an incompressible first block to be emitted as a
	 * stored block. See deflate.c for the complete discussion.
	 */

	symNext int /* running index in symbol buffer */
	symEnd  int /* symbol table full when sym_next reaches this */

	optLen    uint64 /* bit length of current block with optimal trees */
	staticLen uint64 /* bit length of current block with static trees */
	matches   int    /* number of string matches in current block */
	insert    int    /* bytes at end of window left to insert */

	biBuf uint16
	/* Output buffer. bits are inserted starting at the bottom (least
	 * significant bits).
	 */
	biValid int
	/* Number of valid bits in bi_buf. All bits above the last valid bit
	 * are always zero.
	 */
	biUsed int
	/* Last number of used bits when going to a byte boundary. */

	highWater int
	/* High water mark offset in window for initialized bytes -- bytes above
	 * this are set to zero in order to avoid memory check warnings when
	 * longest match routines access bytes past the input. This is then
	 * updated to the new high water mark.
	 */

	slid int /* True if the hash table has been slid since it was cleared. */
}

func (s *deflateState) putByte(c byte) {
	/* IN assertion: there is enough room in pending_buf. */
	s.pendingBuf[s.pending] = c
	s.pending++
}

func maxDist(s *deflateState) int {
	/* In order to simplify the code, particularly on 16 bit machines, match
	 * distances are limited to MAX_DIST instead of WSIZE.
	 */
	return s.wSize - minLookahead
}

type blockState int

const (
	needMore      blockState = iota /* block not completed, need more input or more output */
	blockDone                       /* block flush performed */
	finishStarted                   /* finish started, need only more output at next deflate */
	finishDone                      /* finish done, accept no more input or output */
)

const (
	compressStored = iota
	compressFast
	compressSlow
)

type config struct {
	goodLength int /* reduce lazy search above this match length */
	maxLazy    int /* do not perform lazy search above this match length */
	niceLength int /* quit search above this match length */
	maxChain   int
	funcKind   int
}

/* Values for max_lazy_match, good_match and max_chain_length, depending on
 * the desired pack level (0..9). The values given below have been tuned to
 * exclude worst case performance for pathological files. Better values may be
 * found for specific files.
 */
var configurationTable = [10]config{
	/*      good lazy nice chain */
	/* 0 */ {0, 0, 0, 0, compressStored}, /* store only */
	/* 1 */ {4, 4, 8, 4, compressFast}, /* max speed, no lazy matches */
	/* 2 */ {4, 5, 16, 8, compressFast},
	/* 3 */ {4, 6, 32, 32, compressFast},
	/* 4 */ {4, 4, 16, 16, compressSlow}, /* lazy matches */
	/* 5 */ {8, 16, 32, 32, compressSlow},
	/* 6 */ {8, 16, 128, 128, compressSlow},
	/* 7 */ {8, 32, 128, 256, compressSlow},
	/* 8 */ {32, 128, 258, 1024, compressSlow},
	/* 9 */ {32, 258, 258, 4096, compressSlow}, /* max compression */
}

/* Note: the deflate() code requires max_lazy >= MIN_MATCH and max_chain >= 4
 * For deflate_fast() (levels <= 3) good is ignored and lazy has a different
 * meaning.
 */

/* rank Z_BLOCK between Z_NO_FLUSH and Z_PARTIAL_FLUSH */
func rankFlush(f int) int {
	if f > 4 {
		return f*2 - 9
	}
	return f * 2
}

const nilPos = 0    /* Tail of hash chains */
const tooFar = 4096 /* Matches of length 3 are discarded if their distance exceeds TOO_FAR */

/* Update a hash value with the given input byte
 * IN  assertion: all calls to updateHash are made with consecutive input
 *    characters, so that a running hash key can be computed from the previous
 *    key instead of complete recalculation each time.
 */
func updateHash(s *deflateState, h int, c byte) int {
	return ((h << uint(s.hashShift)) ^ int(c)) & s.hashMask
}

/* Insert string str in the dictionary and set matchHead to the previous head
 * of the hash chain (the most recent string with same hash key).
 * IN  assertion: all calls to insertString are made with consecutive input
 *    characters and the first MIN_MATCH bytes of str are valid (except for
 *    the last MIN_MATCH-1 bytes of the input file).
 */
func insertString(s *deflateState, str int) (matchHead int) {
	s.insH = updateHash(s, s.insH, s.window[str+minMatch-1])
	matchHead = int(s.head[s.insH])
	s.prev[str&s.wMask] = s.head[s.insH]
	s.head[s.insH] = uint16(str)
	return matchHead
}

/* Initialize the hash table. prev[] will be initialized on the fly. */
func clearHash(s *deflateState) {
	for i := range s.head {
		s.head[i] = nilPos
	}
	s.slid = 0
}

/* Slide the hash table when sliding the window down (could be avoided with 32
 * bit values at the expense of memory usage). We slide even when level == 0 to
 * keep the hash table consistent if we switch back to level > 0 later.
 */
func slideHash(s *deflateState) {
	wsize := s.wSize
	head := s.head
	for i := 0; i < len(head); i++ {
		m := head[i]
		if int(m) >= wsize {
			head[i] = m - uint16(wsize)
		} else {
			head[i] = nilPos
		}
	}
	prev := s.prev
	for i := 0; i < len(prev); i++ {
		m := prev[i]
		if int(m) >= wsize {
			prev[i] = m - uint16(wsize)
		} else {
			prev[i] = nilPos
		}
		/* If n is not on any hash chain, prev[n] is garbage but
		 * its value will never be used.
		 */
	}
	s.slid = 1
}

/* Read a new buffer from the current input stream, update the adler32
 * and total number of bytes read. All deflate() input goes through
 * this function.
 */
func readBuf(strm *Stream, buf []byte, size int) int {
	length := strm.availIn()
	if length > size {
		length = size
	}
	if length == 0 {
		return 0
	}

	copy(buf, strm.In[strm.inOff:strm.inOff+length])
	s := strm.state.(*deflateState)
	if s.wrap == 1 {
		strm.Adler = Adler32(strm.Adler, buf[:length])
	} else if s.wrap == 2 {
		strm.Adler = CRC32(strm.Adler, buf[:length])
	}
	strm.inOff += length
	strm.TotalIn += uint64(length)

	return length
}

/* Fill the window when the lookahead becomes insufficient.
 * Updates strstart and lookahead.
 *
 * IN assertion: lookahead < MIN_LOOKAHEAD
 * OUT assertions: strstart <= window_size-MIN_LOOKAHEAD
 *    At least one byte has been read, or avail_in == 0; reads are
 *    performed for at least two bytes.
 */
func fillWindow(s *deflateState) {
	var n int
	var more int /* Amount of free space at the end of the window. */
	wsize := s.wSize

	for {
		more = s.windowSize - s.lookahead - s.strstart

		/* If the window is almost full and there is insufficient lookahead,
		 * move the upper half to the lower one to make room in the upper half.
		 */
		if s.strstart >= wsize+maxDist(s) {
			copy(s.window, s.window[wsize:wsize+wsize-more])
			s.matchStart -= wsize
			s.strstart -= wsize /* we now have strstart >= MAX_DIST */
			s.blockStart -= wsize
			if s.insert > s.strstart {
				s.insert = s.strstart
			}
			slideHash(s)
			more += wsize
		}
		if s.strm.availIn() == 0 {
			break
		}

		/* If there was no sliding:
		 *    strstart <= WSIZE+MAX_DIST-1 && lookahead <= MIN_LOOKAHEAD - 1 &&
		 *    more == window_size - lookahead - strstart
		 * => more >= window_size - (MIN_LOOKAHEAD-1 + WSIZE + MAX_DIST-1)
		 * => more >= window_size - 2*WSIZE + 2
		 * Otherwise, window_size == 2*WSIZE so more >= 2.
		 * If there was sliding, more >= WSIZE. So in all cases, more >= 2.
		 */
		n = readBuf(s.strm, s.window[s.strstart+s.lookahead:], more)
		s.lookahead += n

		/* Initialize the hash value now that we have some input: */
		if s.lookahead+s.insert >= minMatch {
			str := s.strstart - s.insert
			s.insH = int(s.window[str])
			s.insH = updateHash(s, s.insH, s.window[str+1])
			for s.insert != 0 {
				s.insH = updateHash(s, s.insH, s.window[str+minMatch-1])
				s.prev[str&s.wMask] = s.head[s.insH]
				s.head[s.insH] = uint16(str)
				str++
				s.insert--
				if s.lookahead+s.insert < minMatch {
					break
				}
			}
		}
		/* If the whole input has less than MIN_MATCH bytes, ins_h is garbage,
		 * but this is not important since only literal bytes will be emitted.
		 */
		if s.lookahead >= minLookahead || s.strm.availIn() == 0 {
			break
		}
	}

	/* If the WIN_INIT bytes after the end of the current data have never been
	 * written, then zero those bytes in order to avoid memory check reports of
	 * the use of uninitialized bytes by the longest match routines. Update the
	 * high water mark for the next time through here. WIN_INIT is set to
	 * MAX_MATCH since the longest match routines allow scanning to
	 * strstart + MAX_MATCH, ignoring lookahead.
	 */
	if s.highWater < s.windowSize {
		curr := s.strstart + s.lookahead
		var init int

		if s.highWater < curr {
			/* Previous high water mark below current data -- zero WIN_INIT
			 * bytes or up to end of window, whichever is less.
			 */
			init = s.windowSize - curr
			if init > winInit {
				init = winInit
			}
			clear(s.window[curr : curr+init])
			s.highWater = curr + init
		} else if s.highWater < curr+winInit {
			/* High water mark at or above current data, but below current data
			 * plus WIN_INIT -- zero out to current data plus WIN_INIT, or up
			 * to end of window, whichever is less.
			 */
			init = curr + winInit - s.highWater
			if init > s.windowSize-s.highWater {
				init = s.windowSize - s.highWater
			}
			clear(s.window[s.highWater : s.highWater+init])
			s.highWater += init
		}
	}

	/* IN assertion: strstart <= window_size-MIN_LOOKAHEAD */
}

// DeflateInit2 is deflateInit2() with the version and stream-size checks
// implicit in the Go API.
func (strm *Stream) DeflateInit2(level, method, windowBits, memLevel, strategy int) int {
	var wrap = 1

	strm.Msg = ""
	if level == DefaultCompression {
		level = 6
	}

	if windowBits < 0 { /* suppress zlib wrapper */
		wrap = 0
		if windowBits < -15 {
			return StreamError
		}
		windowBits = -windowBits
	} else if windowBits > 15 {
		wrap = 2 /* write gzip wrapper instead */
		windowBits -= 16
	}
	if memLevel < 1 || memLevel > maxMemLevel || method != Deflated ||
		windowBits < 8 || windowBits > 15 || level < 0 || level > 9 ||
		strategy < 0 || strategy > Fixed || (windowBits == 8 && wrap != 1) {
		return StreamError
	}
	if windowBits == 8 {
		windowBits = 9 /* until 256-byte window bug fixed */
	}

	s := &deflateState{}
	strm.state = s
	s.strm = strm
	s.status = initState /* to pass state test in deflateReset() */

	s.wrap = wrap
	s.wBits = windowBits
	s.wSize = 1 << uint(s.wBits)
	s.wMask = s.wSize - 1

	s.hashBits = memLevel + 7
	s.hashSize = 1 << uint(s.hashBits)
	s.hashMask = s.hashSize - 1
	s.hashShift = (s.hashBits + minMatch - 1) / minMatch

	s.window = make([]byte, s.wSize*2)
	s.prev = make([]uint16, s.wSize)
	s.head = make([]uint16, s.hashSize)

	s.highWater = 0 /* nothing written to s.window yet */

	s.litBufsize = 1 << uint(memLevel+6) /* 16K elements by default */

	/* We overlay pending_buf and sym_buf. This works since the average size
	 * for length/distance pairs over any compressed block is assured to be 31
	 * bits or less. See the analysis in deflate.c.
	 */
	s.pendingBuf = make([]byte, s.litBufsize*4)
	s.pendingBufSize = s.litBufsize * 4
	s.symEnd = (s.litBufsize - 1) * 3
	/* We avoid equality with lit_bufsize*3 because of wraparound at 64K
	 * on 16 bit machines and because stored blocks are restricted to
	 * 64K-1 bytes.
	 */

	s.level = level
	s.strategy = strategy
	s.method = byte(method)

	return strm.DeflateReset()
}

/* Check for a valid deflate stream state. Return false if not valid. */
func deflateStateCheck(strm *Stream) bool {
	if strm == nil {
		return false
	}
	s, ok := strm.state.(*deflateState)
	if !ok || s == nil || s.strm != strm || (s.status != initState &&
		s.status != gzipState &&
		s.status != extraState &&
		s.status != nameState &&
		s.status != commentState &&
		s.status != hcrcState &&
		s.status != busyState &&
		s.status != finishState) {
		return false
	}
	return true
}

// DeflateSetDictionary is deflateSetDictionary().
func (strm *Stream) DeflateSetDictionary(dictionary []byte) int {
	if !deflateStateCheck(strm) || dictionary == nil {
		return StreamError
	}
	s := strm.state.(*deflateState)
	wrap := s.wrap
	if wrap == 2 || (wrap == 1 && s.status != initState) || s.lookahead != 0 ||
		(wrap == 0 && s.strstart != s.blockStart) {
		return StreamError
	}

	/* when using zlib wrappers, compute Adler-32 for provided dictionary */
	if wrap == 1 {
		strm.Adler = Adler32(strm.Adler, dictionary)
	}
	s.wrap = 0 /* avoid computing Adler-32 in read_buf */

	dict := dictionary
	/* if dictionary would fill window, just replace the history */
	if len(dict) >= s.wSize {
		if wrap == 0 { /* already empty otherwise */
			clearHash(s)
			s.strstart = 0
			s.blockStart = 0
			s.insert = 0
		}
		dict = dict[len(dict)-s.wSize:] /* use the tail */
	}

	/* insert dictionary into window and hash */
	savedIn := strm.In
	savedOff := strm.inOff
	strm.In = dict
	strm.inOff = 0
	fillWindow(s)
	for s.lookahead >= minMatch {
		str := s.strstart
		n := s.lookahead - (minMatch - 1)
		for {
			s.insH = updateHash(s, s.insH, s.window[str+minMatch-1])
			s.prev[str&s.wMask] = s.head[s.insH]
			s.head[s.insH] = uint16(str)
			str++
			n--
			if n == 0 {
				break
			}
		}
		s.strstart = str
		s.lookahead = minMatch - 1
		fillWindow(s)
	}
	s.strstart += s.lookahead
	s.blockStart = s.strstart
	s.insert = s.lookahead
	s.lookahead = 0
	s.matchLength = minMatch - 1
	s.prevLength = minMatch - 1
	s.matchAvailable = 0
	strm.In = savedIn
	strm.inOff = savedOff
	s.wrap = wrap
	return OK
}

// DeflateGetDictionary is deflateGetDictionary(). At most len(dictionary)
// bytes are copied; n is the size of the complete dictionary.
func (strm *Stream) DeflateGetDictionary(dictionary []byte) (n int, ret int) {
	if !deflateStateCheck(strm) {
		return 0, StreamError
	}
	s := strm.state.(*deflateState)
	length := s.strstart + s.lookahead
	if length > s.wSize {
		length = s.wSize
	}
	if dictionary != nil && length != 0 {
		start := s.strstart + s.lookahead - length
		copy(dictionary, s.window[start:start+length])
	}
	return length, OK
}

// DeflateResetKeep is deflateResetKeep().
func (strm *Stream) DeflateResetKeep() int {
	if !deflateStateCheck(strm) {
		return StreamError
	}

	strm.TotalIn = 0
	strm.TotalOut = 0
	strm.Msg = "" /* use zfree if we ever allocate msg dynamically */
	strm.DataType = Unknown

	s := strm.state.(*deflateState)
	s.pending = 0
	s.pendingOut = 0

	if s.wrap < 0 {
		s.wrap = -s.wrap /* was made negative by deflate(..., Z_FINISH); */
	}
	if s.wrap == 2 {
		s.status = gzipState
	} else {
		s.status = initState
	}
	if s.wrap == 2 {
		strm.Adler = CRC32(0, nil)
	} else {
		strm.Adler = Adler32(0, nil)
	}
	s.lastFlush = -2

	{
		/* Retain the hash work done for level 0. */
		matches := 0
		if s.level == 0 {
			matches = s.matches
		}
		trInit(s)
		s.matches = matches
	}

	/* Keep the window and the hash, but drop what was left unfinished */
	s.blockStart = s.strstart
	s.lookahead = 0
	s.matchLength = minMatch - 1
	s.prevLength = minMatch - 1
	s.matchAvailable = 0

	return OK
}

/* Initialize the "longest match" routines for a new zlib stream */
func lmInit(s *deflateState) {
	s.windowSize = 2 * s.wSize

	clearHash(s)
	s.matches = 0 /* the hash is clear */

	/* Set the default configuration parameters: */
	s.maxLazyMatch = configurationTable[s.level].maxLazy
	s.goodMatch = configurationTable[s.level].goodLength
	s.niceMatch = configurationTable[s.level].niceLength
	s.maxChainLength = configurationTable[s.level].maxChain

	s.strstart = 0
	s.blockStart = 0
	s.lookahead = 0
	s.insert = 0
	s.matchLength = minMatch - 1
	s.prevLength = minMatch - 1
	s.matchAvailable = 0
	s.insH = 0
}

// DeflateReset is deflateReset().
func (strm *Stream) DeflateReset() int {
	ret := strm.DeflateResetKeep()
	if ret == OK {
		lmInit(strm.state.(*deflateState))
	}
	return ret
}

// DeflatePending is deflatePending().
func (strm *Stream) DeflatePending() (pending uint, bits int, ret int) {
	if !deflateStateCheck(strm) {
		return 0, 0, StreamError
	}
	s := strm.state.(*deflateState)
	return uint(s.pending), s.biValid, OK
}

// DeflatePrime is deflatePrime().
func (strm *Stream) DeflatePrime(bits, value int) int {
	if !deflateStateCheck(strm) {
		return StreamError
	}
	s := strm.state.(*deflateState)
	if bits < 0 || bits > 16 {
		return BufError
	}
	if s.pendingOut != 0 {
		/* move partially flushed pending output to buffer start */
		copy(s.pendingBuf, s.pendingBuf[s.pendingOut:s.pendingOut+s.pending])
		s.pendingOut = 0
	}
	need := (s.biValid + bits) >> 3
	if s.pendingBufSize-s.pending < need {
		return BufError
	}
	for {
		put := bufSize - s.biValid
		if put > bits {
			put = bits
		}
		s.biBuf |= uint16((value & ((1 << uint(put)) - 1)) << uint(s.biValid))
		s.biValid += put
		trFlushBits(s)
		value >>= uint(put)
		bits -= put
		if bits == 0 {
			break
		}
	}
	return OK
}

// DeflateParams is deflateParams().
func (strm *Stream) DeflateParams(level, strategy int) int {
	defer strm.commitCall()

	if !deflateStateCheck(strm) {
		return StreamError
	}
	s := strm.state.(*deflateState)

	if level == DefaultCompression {
		level = 6
	}
	if level < 0 || level > 9 || strategy < 0 || strategy > Fixed {
		return StreamError
	}
	funcKind := configurationTable[s.level].funcKind

	if (strategy != s.strategy || funcKind != configurationTable[level].funcKind) &&
		s.lastFlush != -2 {
		/* Flush the last buffer: */
		err := strm.deflate(Block)
		if err == StreamError {
			return err
		}
		if strm.availIn() != 0 || (s.strstart-s.blockStart)+s.lookahead != 0 {
			return BufError
		}
	}
	if s.level != level {
		if s.level == 0 && s.matches != 0 {
			if s.matches == 1 {
				slideHash(s)
			} else {
				clearHash(s)
			}
			s.matches = 0
		}
		s.level = level
		s.maxLazyMatch = configurationTable[level].maxLazy
		s.goodMatch = configurationTable[level].goodLength
		s.niceMatch = configurationTable[level].niceLength
		s.maxChainLength = configurationTable[level].maxChain
	}
	s.strategy = strategy
	return OK
}

// DeflateTune is deflateTune().
func (strm *Stream) DeflateTune(goodLength, maxLazy, niceLength, maxChain int) int {
	if !deflateStateCheck(strm) {
		return StreamError
	}
	s := strm.state.(*deflateState)
	s.goodMatch = int(uint32(goodLength))
	s.maxLazyMatch = int(uint32(maxLazy))
	s.niceMatch = niceLength
	s.maxChainLength = int(uint32(maxChain))
	return OK
}

/* For the default windowBits of 15 and memLevel of 8, this function returns a
 * close to exact, as well as small, upper bound on the compressed size. This
 * is an expansion of ~0.03%, plus a small constant. For other settings one of
 * two worst case bounds is returned. See deflate.c for the derivation.
 */
func deflateBoundZ(strm *Stream, sourceLen uint64) uint64 {
	/* upper bound for fixed blocks with 9-bit literals and length 255
	   (memLevel == 2, which is the lowest that may not use stored blocks) --
	   ~13% overhead plus a small constant */
	fixedlen := sourceLen + (sourceLen >> 3) + (sourceLen >> 8) +
		(sourceLen >> 9) + 4
	if fixedlen < sourceLen {
		fixedlen = ^uint64(0)
	}

	/* upper bound for stored blocks with length 127 (memLevel == 1) --
	   ~4% overhead plus a small constant */
	storelen := sourceLen + (sourceLen >> 5) + (sourceLen >> 7) +
		(sourceLen >> 11) + 7
	if storelen < sourceLen {
		storelen = ^uint64(0)
	}

	/* if can't get parameters, return larger bound plus a wrapper */
	if !deflateStateCheck(strm) {
		bound := fixedlen
		if storelen > bound {
			bound = storelen
		}
		if bound+18 < bound {
			return ^uint64(0)
		}
		return bound + 18
	}

	/* compute wrapper length */
	s := strm.state.(*deflateState)
	wrap := s.wrap
	if wrap < 0 {
		wrap = -wrap
	}
	var wraplen uint64
	switch wrap {
	case 0: /* raw deflate */
		wraplen = 0
	case 1: /* zlib wrapper */
		wraplen = 6
		if s.strstart != 0 {
			wraplen += 4
		}
	case 2: /* gzip wrapper */
		wraplen = 18
	default: /* for compiler happiness */
		wraplen = 18
	}

	/* if not default parameters, return one of the conservative bounds */
	if s.wBits != 15 || s.hashBits != 8+7 {
		var bound uint64
		if s.wBits <= s.hashBits && s.level != 0 {
			bound = fixedlen
		} else {
			bound = storelen
		}
		if bound+wraplen < bound {
			return ^uint64(0)
		}
		return bound + wraplen
	}

	/* default settings: return tight bound for that case -- ~0.03% overhead
	   plus a small constant */
	bound := sourceLen + (sourceLen >> 12) + (sourceLen >> 14) +
		(sourceLen >> 25) + 13 - 6 + wraplen
	if bound < sourceLen {
		return ^uint64(0)
	}
	return bound
}

// DeflateBound is deflateBound().
func (strm *Stream) DeflateBound(sourceLen uint64) uint64 {
	return deflateBoundZ(strm, sourceLen)
}

/* Put a short in the pending buffer. The 16-bit value is put in MSB order.
 * IN assertion: the stream state is correct and there is enough room in
 * pending_buf.
 */
func putShortMSB(s *deflateState, b int) {
	s.putByte(byte(b >> 8))
	s.putByte(byte(b & 0xff))
}

/* Flush as much pending output as possible. All deflate() output, except for
 * some deflate_stored() output, goes through this function.
 */
func flushPending(strm *Stream) {
	s := strm.state.(*deflateState)

	trFlushBits(s)
	length := s.pending
	if length > strm.availOut() {
		length = strm.availOut()
	}
	if length == 0 {
		return
	}

	strm.writeOut(s.pendingBuf[s.pendingOut : s.pendingOut+length])
	s.pendingOut += length
	s.pending -= length
	if s.pending == 0 {
		s.pendingOut = 0
	}
}

func (strm *Stream) deflate(flush int) int {
	var oldFlush int /* value of flush param for previous deflate call */

	if !deflateStateCheck(strm) || flush > Block || flush < 0 {
		return StreamError
	}
	s := strm.state.(*deflateState)

	if strm.Out == nil ||
		(strm.availIn() != 0 && strm.In == nil) ||
		(s.status == finishState && flush != Finish) {
		return errReturn(strm, StreamError)
	}
	if strm.availOut() == 0 {
		return errReturn(strm, BufError)
	}

	oldFlush = s.lastFlush
	s.lastFlush = flush

	/* Flush as much pending output as possible */
	if s.pending != 0 {
		flushPending(strm)
		if strm.availOut() == 0 {
			/* Since avail_out is 0, deflate will be called again with
			 * more output space, but possibly with both pending and
			 * avail_in equal to zero. There won't be anything to do,
			 * but this is not an error situation so make sure we
			 * return OK instead of BUF_ERROR at next call of deflate:
			 */
			s.lastFlush = -1
			return OK
		}

		/* Make sure there is something to do and avoid duplicate consecutive
		 * flushes. For repeated and useless calls with Z_FINISH, we keep
		 * returning Z_STREAM_END instead of Z_BUF_ERROR.
		 */
	} else if strm.availIn() == 0 && rankFlush(flush) <= rankFlush(oldFlush) &&
		flush != Finish {
		return errReturn(strm, BufError)
	}

	/* User must not provide more input after the first FINISH: */
	if s.status == finishState && strm.availIn() != 0 {
		return errReturn(strm, BufError)
	}

	/* Write the header */
	if s.status == initState && s.wrap == 0 {
		s.status = busyState
	}
	if s.status == initState {
		/* zlib header */
		header := (Deflated + ((s.wBits - 8) << 4)) << 8
		var levelFlags int

		if s.strategy >= HuffmanOnly || s.level < 2 {
			levelFlags = 0
		} else if s.level < 6 {
			levelFlags = 1
		} else if s.level == 6 {
			levelFlags = 2
		} else {
			levelFlags = 3
		}
		header |= levelFlags << 6
		if s.strstart != 0 {
			header |= presetDict
		}
		header += 31 - (header % 31)

		putShortMSB(s, header)

		/* Save the adler32 of the preset dictionary: */
		if s.strstart != 0 {
			putShortMSB(s, int(strm.Adler>>16))
			putShortMSB(s, int(strm.Adler&0xffff))
		}
		strm.Adler = Adler32(0, nil)
		s.status = busyState

		/* Compression must start with an empty pending buffer */
		flushPending(strm)
		if s.pending != 0 {
			s.lastFlush = -1
			return OK
		}
	}
	if s.status == gzipState {
		/* gzip header */
		strm.Adler = CRC32(0, nil)
		s.putByte(31)
		s.putByte(139)
		s.putByte(8)
		s.putByte(0)
		s.putByte(0)
		s.putByte(0)
		s.putByte(0)
		s.putByte(0)
		if s.level == 9 {
			s.putByte(2)
		} else if s.strategy >= HuffmanOnly || s.level < 2 {
			s.putByte(4)
		} else {
			s.putByte(0)
		}
		s.putByte(byte(osCode))
		s.status = busyState

		/* Compression must start with an empty pending buffer */
		flushPending(strm)
		if s.pending != 0 {
			s.lastFlush = -1
			return OK
		}
	}

	/* Start a new block or continue the current one. */
	if strm.availIn() != 0 || s.lookahead != 0 ||
		(flush != NoFlush && s.status != finishState) {
		var bstate blockState

		switch {
		case s.level == 0:
			bstate = deflateStored(s, flush)
		case s.strategy == HuffmanOnly:
			bstate = deflateHuff(s, flush)
		case s.strategy == RLE:
			bstate = deflateRle(s, flush)
		default:
			switch configurationTable[s.level].funcKind {
			case compressStored:
				bstate = deflateStored(s, flush)
			case compressFast:
				bstate = deflateFast(s, flush)
			default:
				bstate = deflateSlow(s, flush)
			}
		}

		if bstate == finishStarted || bstate == finishDone {
			s.status = finishState
		}
		if bstate == needMore || bstate == finishStarted {
			if strm.availOut() == 0 {
				s.lastFlush = -1 /* avoid BUF_ERROR next call, see above */
			}
			return OK
			/* If flush != Z_NO_FLUSH && avail_out == 0, the next call
			 * of deflate should use the same flush parameter to make sure
			 * that the flush is complete. So we don't have to output an
			 * empty block here, this will be done at next call. This also
			 * ensures that for a very small output buffer, we emit at most
			 * one empty block.
			 */
		}
		if bstate == blockDone {
			if flush == PartialFlush {
				trAlign(s)
			} else if flush != Block { /* FULL_FLUSH or SYNC_FLUSH */
				trStoredBlock(s, nil, 0, 0)
				/* For a full flush, this empty block will be recognized
				 * as a special marker by inflate_sync().
				 */
				if flush == FullFlush {
					clearHash(s) /* forget history */
					if s.lookahead == 0 {
						s.strstart = 0
						s.blockStart = 0
						s.insert = 0
					}
				}
			}
			flushPending(strm)
			if strm.availOut() == 0 {
				s.lastFlush = -1 /* avoid BUF_ERROR at next call, see above */
				return OK
			}
		}
	}

	if flush != Finish {
		return OK
	}
	if s.wrap <= 0 {
		return StreamEnd
	}

	/* Write the trailer */
	if s.wrap == 2 {
		s.putByte(byte(strm.Adler & 0xff))
		s.putByte(byte((strm.Adler >> 8) & 0xff))
		s.putByte(byte((strm.Adler >> 16) & 0xff))
		s.putByte(byte((strm.Adler >> 24) & 0xff))
		s.putByte(byte(strm.TotalIn & 0xff))
		s.putByte(byte((strm.TotalIn >> 8) & 0xff))
		s.putByte(byte((strm.TotalIn >> 16) & 0xff))
		s.putByte(byte((strm.TotalIn >> 24) & 0xff))
	} else {
		putShortMSB(s, int(strm.Adler>>16))
		putShortMSB(s, int(strm.Adler&0xffff))
	}
	flushPending(strm)
	/* If avail_out is zero, the application will call deflate again
	 * to flush the rest.
	 */
	if s.wrap > 0 {
		s.wrap = -s.wrap /* write the trailer only once! */
	}
	if s.pending != 0 {
		return OK
	}
	return StreamEnd
}

// Deflate is deflate().
func (strm *Stream) Deflate(flush int) int {
	defer strm.commitCall()
	return strm.deflate(flush)
}

// DeflateEnd is deflateEnd().
func (strm *Stream) DeflateEnd() int {
	if !deflateStateCheck(strm) {
		return StreamError
	}

	status := strm.state.(*deflateState).status

	/* Memory is Go-managed, so ending the stream only detaches the state. */
	strm.state = nil

	if status == busyState {
		return DataError
	}
	return OK
}

/* ===========================================================================
 * Set match_start to the longest match starting at the given string and
 * return its length. Matches shorter or equal to prev_length are discarded,
 * in which case the result is equal to prev_length and match_start is
 * garbage.
 * IN assertions: cur_match is the head of the hash chain for the current
 *   string (strstart) and its distance is <= MAX_DIST, and prev_length >= 1
 * OUT assertion: the match length is not greater than s->lookahead.
 */
func longestMatch(s *deflateState, curMatch int) int {
	chainLength := s.maxChainLength /* max hash chain length */
	window := s.window
	strstart := s.strstart
	scan := strstart         /* current string index */
	bestLen := s.prevLength  /* best match length so far */
	niceMatch := s.niceMatch /* stop if match long enough */
	limit := nilPos
	if strstart > maxDist(s) {
		limit = strstart - maxDist(s)
	}
	/* Stop when cur_match becomes <= limit. To simplify the code,
	 * we prevent matches with the string of window index 0.
	 */
	prev := s.prev
	wmask := s.wMask

	strend := strstart + maxMatch
	scanEnd1 := window[scan+bestLen-1]
	scanEnd := window[scan+bestLen]

	/* Do not waste too much time if we already have a good match: */
	if s.prevLength >= s.goodMatch {
		chainLength >>= 2
	}
	/* Do not look for matches beyond the end of the input. This is necessary
	 * to make deflate deterministic.
	 */
	if niceMatch > s.lookahead {
		niceMatch = s.lookahead
	}

	for {
		match := curMatch
		length := 0
		matched := true

		/* Skip to next match if the match length cannot increase
		 * or if the match length is less than 2. Note that the checks below
		 * for insufficient lookahead only occur occasionally for performance
		 * reasons. Therefore uninitialized memory would be accessed in C, and
		 * conditional jumps would be made that depend on those values.
		 * However the length of the match is limited to the lookahead, so
		 * the output of deflate is not affected by the uninitialized values.
		 */
		if window[match+bestLen] != scanEnd ||
			window[match+bestLen-1] != scanEnd1 ||
			window[match] != window[scan] {
			matched = false
		} else {
			match++
			if window[match] != window[scan+1] {
				matched = false
			}
		}

		if matched {
			/* The check at best_len - 1 can be removed because it will be made
			 * again later. (This heuristic is not always a win.)
			 * It is not necessary to compare scan[2] and match[2] since they
			 * are always equal when the other bytes match, given that
			 * the hash keys are equal and that HASH_BITS >= 8.
			 */
			scan += 2
			match++

			/* We check for insufficient lookahead only every 8th comparison;
			 * the 256th check will be made at strstart + 258.
			 */
			for {
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] {
					break
				}
				scan++
				match++
				if window[scan] != window[match] || scan >= strend {
					break
				}
			}

			length = maxMatch - (strend - scan)
			scan = strend - maxMatch

			if length > bestLen {
				s.matchStart = curMatch
				bestLen = length
				if length >= niceMatch {
					break
				}
				scanEnd1 = window[scan+bestLen-1]
				scanEnd = window[scan+bestLen]
			}
		}

		curMatch = int(prev[curMatch&wmask])
		if curMatch <= limit {
			break
		}
		chainLength--
		if chainLength == 0 {
			break
		}
	}

	if bestLen <= s.lookahead {
		return bestLen
	}
	return s.lookahead
}

/* Flush the current block, with given end-of-file flag.
 * IN assertion: strstart is set to the end of the current match.
 */
func flushBlockOnly(s *deflateState, last bool) {
	var buf []byte
	if s.blockStart >= 0 {
		buf = s.window[s.blockStart:]
	}
	lastInt := 0
	if last {
		lastInt = 1
	}
	trFlushBlock(s, buf, s.strstart-s.blockStart, lastInt)
	s.blockStart = s.strstart
	flushPending(s.strm)
}

/* Same but force premature exit if necessary. The boolean result is true when
 * the compression function must return the block state immediately.
 */
func flushBlock(s *deflateState, last bool) (blockState, bool) {
	flushBlockOnly(s, last)
	if s.strm.availOut() == 0 {
		if !last {
			return needMore, true
		}
		if s.pending != 0 || s.wrap != 0 {
			return finishStarted, true
		}
	}
	return needMore, false
}

/* Maximum stored block length in deflate format (not including header). */
const maxStored = 65535

func minInt(a, b int) int {
	if a > b {
		return b
	}
	return a
}

/* Copy without compression as much as possible from the input stream, return
 * the current block state.
 *
 * In case deflateParams() is used to later switch to a non-zero compression
 * level, s->matches (otherwise unused when storing) keeps track of the number
 * of hash table slides to perform. If s->matches is 1, then one hash table
 * slide will be done when switching. If s->matches is 2, the maximum value
 * allowed here, then the hash table will be cleared, since two or more slides
 * is the same as a clear.
 *
 * deflate_stored() is written to minimize the number of times an input byte is
 * copied. It is most efficient with large input and output buffers, which
 * maximizes the opportunities to have a single copy from next_in to next_out.
 */
func deflateStored(s *deflateState, flush int) blockState {
	/* Smallest worthy block size when not flushing or finishing. By default
	 * this is 32K. This can be as small as 507 bytes for memLevel == 1. For
	 * large input and output buffers, the stored block size will be larger.
	 */
	minBlock := minInt(s.pendingBufSize-5, s.wSize)

	/* Copy as many min_block or larger stored blocks directly to next_out as
	 * possible. If flushing, copy the remaining available input to next_out as
	 * stored blocks, if there is enough space.
	 */
	last := 0
	var all bool
	var length, left, have int
	used := s.strm.availIn()
directLoop:
	for {
		/* Set len to the maximum size block that we can copy directly with the
		 * available input data and output space. Set left to how much of that
		 * would be copied from what's left in the window.
		 */
		length = maxStored            /* maximum deflate stored block length */
		have = (s.biValid + 42) >> 3  /* bytes in header */
		if s.strm.availOut() < have { /* need room for header */
			break
		}
		/* maximum stored block length that will fit in avail_out: */
		have = s.strm.availOut() - have
		left = s.strstart - s.blockStart /* window bytes */
		if left < length && s.strm.availIn() < length-left {
			length = left + s.strm.availIn() /* limit len to the input */
		}
		if length > have {
			length = have /* limit len to the output */
		}

		/* all is true if len is all of the available input */
		all = length >= left && length-left == s.strm.availIn()

		/* If the stored block would be less than min_block in length, or if
		 * unable to copy all of the available input when flushing, then try
		 * copying to the window and the pending buffer instead. Also don't
		 * write an empty block when flushing -- deflate() does that.
		 */
		if length < minBlock && ((length == 0 && flush != Finish) ||
			flush == NoFlush || !all) {
			break
		}

		/* Make a dummy stored block in pending to get the header bytes,
		 * including any pending bits.
		 */
		if flush == Finish && all {
			last = 1
		} else {
			last = 0
		}
		trStoredBlock(s, nil, 0, last)

		/* Replace the lengths in the dummy stored block with len. */
		s.pendingBuf[s.pending-4] = byte(length)
		s.pendingBuf[s.pending-3] = byte(length >> 8)
		s.pendingBuf[s.pending-2] = byte(^length)
		s.pendingBuf[s.pending-1] = byte(^length >> 8)

		/* Write the stored block header bytes. */
		flushPending(s.strm)

		/* Copy uncompressed bytes from the window to next_out. */
		if left != 0 {
			if left > length {
				left = length
			}
			s.strm.writeOut(s.window[s.blockStart : s.blockStart+left])
			s.blockStart += left
			length -= left
		}

		/* Copy uncompressed bytes directly from next_in to next_out, updating
		 * the check value.
		 */
		if length != 0 {
			outStart := s.strm.outOff
			readBuf(s.strm, s.strm.Out[outStart:outStart+length], length)
			s.strm.outOff += length
			s.strm.TotalOut += uint64(length)
		}
		if last != 0 {
			break directLoop
		}
	}

	/* Update the sliding window with the last s->w_size bytes of the copied
	 * data, or append all of the copied data to the existing window if less
	 * than s->w_size bytes were copied. Also update the number of bytes to
	 * insert in the hash tables, in the event that deflateParams() switches to
	 * a non-zero compression level.
	 */
	used -= s.strm.availIn() /* number of input bytes directly copied */
	if used != 0 {
		/* If any input was used, then no unused input remains in the window,
		 * therefore s->block_start == s->strstart.
		 */
		if used >= s.wSize { /* supplant the previous history */
			s.matches = 2 /* clear hash */
			copy(s.window, s.strm.In[s.strm.inOff-s.wSize:s.strm.inOff])
			s.strstart = s.wSize
			s.insert = s.strstart
		} else {
			if s.windowSize-s.strstart <= used {
				/* Slide the window down. */
				s.strstart -= s.wSize
				copy(s.window, s.window[s.wSize:s.wSize+s.strstart])
				if s.matches < 2 {
					s.matches++ /* add a pending slide_hash() */
				}
				if s.insert > s.strstart {
					s.insert = s.strstart
				}
			}
			copy(s.window[s.strstart:], s.strm.In[s.strm.inOff-used:s.strm.inOff])
			s.strstart += used
			s.insert += minInt(used, s.wSize-s.insert)
		}
		s.blockStart = s.strstart
	}
	if s.highWater < s.strstart {
		s.highWater = s.strstart
	}

	/* If the last block was written to next_out, then done. */
	if last != 0 {
		s.biUsed = 8
		return finishDone
	}

	/* If flushing and all input has been consumed, then done. */
	if flush != NoFlush && flush != Finish &&
		s.strm.availIn() == 0 && s.strstart == s.blockStart {
		return blockDone
	}

	/* Fill the window with any remaining input. */
	have = s.windowSize - s.strstart
	if s.strm.availIn() > have && s.blockStart >= s.wSize {
		/* Slide the window down. */
		s.blockStart -= s.wSize
		s.strstart -= s.wSize
		copy(s.window, s.window[s.wSize:s.wSize+s.strstart])
		if s.matches < 2 {
			s.matches++ /* add a pending slide_hash() */
		}
		have += s.wSize /* more space now */
		if s.insert > s.strstart {
			s.insert = s.strstart
		}
	}
	if have > s.strm.availIn() {
		have = s.strm.availIn()
	}
	if have != 0 {
		readBuf(s.strm, s.window[s.strstart:], have)
		s.strstart += have
		s.insert += minInt(have, s.wSize-s.insert)
	}
	if s.highWater < s.strstart {
		s.highWater = s.strstart
	}

	/* There was not enough avail_out to write a complete worthy or flushed
	 * stored block to next_out. Write a stored block to pending instead, if we
	 * have enough input for a worthy block, or if flushing and there is enough
	 * room for the remaining input as a stored block in the pending buffer.
	 */
	have = (s.biValid + 42) >> 3 /* bytes in header */
	/* maximum stored block length that will fit in pending: */
	have = minInt(s.pendingBufSize-have, maxStored)
	minBlock = minInt(have, s.wSize)
	left = s.strstart - s.blockStart
	if left >= minBlock ||
		((left != 0 || flush == Finish) && flush != NoFlush &&
			s.strm.availIn() == 0 && left <= have) {
		length = minInt(left, have)
		if flush == Finish && s.strm.availIn() == 0 && length == left {
			last = 1
		} else {
			last = 0
		}
		trStoredBlock(s, s.window[s.blockStart:], length, last)
		s.blockStart += length
		flushPending(s.strm)
	}

	/* We've done all we can with the available input and output. */
	if last != 0 {
		s.biUsed = 8
	}
	if last != 0 {
		return finishStarted
	}
	return needMore
}

/* Compress as much as possible from the input stream, return the current
 * block state. This function does not perform lazy evaluation of matches and
 * inserts new strings in the dictionary only for unmatched strings or for
 * short matches. It is used only for the fast compression options.
 */
func deflateFast(s *deflateState, flush int) blockState {
	var hashHead int /* head of the hash chain */
	var bflush bool  /* set if current block must be flushed */

	for {
		/* Make sure that we always have enough lookahead, except
		 * at the end of the input file. We need MAX_MATCH bytes
		 * for the next match, plus MIN_MATCH bytes to insert the
		 * string following the next match.
		 */
		if s.lookahead < minLookahead {
			fillWindow(s)
			if s.lookahead < minLookahead && flush == NoFlush {
				return needMore
			}
			if s.lookahead == 0 {
				break /* flush the current block */
			}
		}

		/* Insert the string window[strstart .. strstart + 2] in the
		 * dictionary, and set hash_head to the head of the hash chain:
		 */
		hashHead = nilPos
		if s.lookahead >= minMatch {
			hashHead = insertString(s, s.strstart)
		}

		/* Find the longest match, discarding those <= prev_length.
		 * At this point we have always match_length < MIN_MATCH
		 */
		if hashHead != nilPos && s.strstart-hashHead <= maxDist(s) {
			/* To simplify the code, we prevent matches with the string
			 * of window index 0 (in particular we have to avoid a match
			 * of the string with itself at the start of the input file).
			 */
			s.matchLength = longestMatch(s, hashHead)
			/* longestMatch() sets match_start */
		}
		if s.matchLength >= minMatch {
			bflush = s.trTallyDist(s.strstart-s.matchStart, s.matchLength-minMatch)

			s.lookahead -= s.matchLength

			/* Insert new strings in the hash table only if the match length
			 * is not too large. This saves time but degrades compression.
			 */
			if s.matchLength <= s.maxLazyMatch && s.lookahead >= minMatch {
				s.matchLength-- /* string at strstart already in table */
				for {
					s.strstart++
					insertString(s, s.strstart)
					/* strstart never exceeds WSIZE-MAX_MATCH, so there are
					 * always MIN_MATCH bytes ahead.
					 */
					s.matchLength--
					if s.matchLength == 0 {
						break
					}
				}
				s.strstart++
			} else {
				s.strstart += s.matchLength
				s.matchLength = 0
				s.insH = int(s.window[s.strstart])
				s.insH = updateHash(s, s.insH, s.window[s.strstart+1])
				/* If lookahead < MIN_MATCH, ins_h is garbage, but it does not
				 * matter since it will be recomputed at next deflate call.
				 */
			}
		} else {
			/* No match, output a literal byte */
			bflush = s.trTallyLit(s.window[s.strstart])
			s.lookahead--
			s.strstart++
		}
		if bflush {
			if state, exit := flushBlock(s, false); exit {
				return state
			}
		}
	}
	if s.strstart < minMatch-1 {
		s.insert = s.strstart
	} else {
		s.insert = minMatch - 1
	}
	if flush == Finish {
		if state, exit := flushBlock(s, true); exit {
			return state
		}
		return finishDone
	}
	if s.symNext != 0 {
		if state, exit := flushBlock(s, false); exit {
			return state
		}
	}
	return blockDone
}

/* Same as above, but achieves better compression. We use a lazy
 * evaluation for matches: a match is finally adopted only if there is
 * no better match at the next window position.
 */
func deflateSlow(s *deflateState, flush int) blockState {
	var hashHead int /* head of hash chain */
	var bflush bool  /* set if current block must be flushed */

	/* Process the input block. */
	for {
		/* Make sure that we always have enough lookahead, except
		 * at the end of the input file. We need MAX_MATCH bytes
		 * for the next match, plus MIN_MATCH bytes to insert the
		 * string following the next match.
		 */
		if s.lookahead < minLookahead {
			fillWindow(s)
			if s.lookahead < minLookahead && flush == NoFlush {
				return needMore
			}
			if s.lookahead == 0 {
				break /* flush the current block */
			}
		}

		/* Insert the string window[strstart .. strstart + 2] in the
		 * dictionary, and set hash_head to the head of the hash chain:
		 */
		hashHead = nilPos
		if s.lookahead >= minMatch {
			hashHead = insertString(s, s.strstart)
		}

		/* Find the longest match, discarding those <= prev_length. */
		s.prevLength, s.prevMatch = s.matchLength, s.matchStart
		s.matchLength = minMatch - 1

		if hashHead != nilPos && s.prevLength < s.maxLazyMatch &&
			s.strstart-hashHead <= maxDist(s) {
			/* To simplify the code, we prevent matches with the string
			 * of window index 0 (in particular we have to avoid a match
			 * of the string with itself at the start of the input file).
			 */
			s.matchLength = longestMatch(s, hashHead)
			/* longestMatch() sets match_start */

			if s.matchLength <= 5 && (s.strategy == Filtered ||
				(s.matchLength == minMatch && s.strstart-s.matchStart > tooFar)) {
				/* If prev_match is also MIN_MATCH, match_start is garbage
				 * but we will ignore the current match anyway.
				 */
				s.matchLength = minMatch - 1
			}
		}
		/* If there was a match at the previous step and the current
		 * match is not better, output the previous match:
		 */
		if s.prevLength >= minMatch && s.matchLength <= s.prevLength {
			maxInsert := s.strstart + s.lookahead - minMatch
			/* Do not insert strings in hash table beyond this. */

			bflush = s.trTallyDist(s.strstart-1-s.prevMatch, s.prevLength-minMatch)

			/* Insert in hash table all strings up to the end of the match.
			 * strstart - 1 and strstart are already inserted. If there is not
			 * enough lookahead, the last two strings are not inserted in
			 * the hash table.
			 */
			s.lookahead -= s.prevLength - 1
			s.prevLength -= 2
			for {
				s.strstart++
				if s.strstart <= maxInsert {
					insertString(s, s.strstart)
				}
				s.prevLength--
				if s.prevLength == 0 {
					break
				}
			}
			s.matchAvailable = 0
			s.matchLength = minMatch - 1
			s.strstart++

			if bflush {
				if state, exit := flushBlock(s, false); exit {
					return state
				}
			}

		} else if s.matchAvailable != 0 {
			/* If there was no match at the previous position, output a
			 * single literal. If there was a match but the current match
			 * is longer, truncate the previous match to a single literal.
			 */
			bflush = s.trTallyLit(s.window[s.strstart-1])
			if bflush {
				flushBlockOnly(s, false)
			}
			s.strstart++
			s.lookahead--
			if s.strm.availOut() == 0 {
				return needMore
			}
		} else {
			/* There is no previous match to compare with, wait for
			 * the next step to decide.
			 */
			s.matchAvailable = 1
			s.strstart++
			s.lookahead--
		}
	}
	/* IN assertion: flush != Z_NO_FLUSH */
	if s.matchAvailable != 0 {
		bflush = s.trTallyLit(s.window[s.strstart-1])
		s.matchAvailable = 0
	}
	if s.strstart < minMatch-1 {
		s.insert = s.strstart
	} else {
		s.insert = minMatch - 1
	}
	if flush == Finish {
		if state, exit := flushBlock(s, true); exit {
			return state
		}
		return finishDone
	}
	if s.symNext != 0 {
		if state, exit := flushBlock(s, false); exit {
			return state
		}
	}
	return blockDone
}

/* For Z_RLE, simply look for runs of bytes, generate matches only of distance
 * one. Do not maintain a hash table. (It will be regenerated if this run of
 * deflate switches away from Z_RLE.)
 */
func deflateRle(s *deflateState, flush int) blockState {
	var bflush bool      /* set if current block must be flushed */
	var prev byte        /* byte at distance one to match */
	var scan, strend int /* scan goes up to strend for length of run */

	for {
		/* Make sure that we always have enough lookahead, except
		 * at the end of the input file. We need MAX_MATCH bytes
		 * for the longest run, plus one for the unrolled loop.
		 */
		if s.lookahead <= maxMatch {
			fillWindow(s)
			if s.lookahead <= maxMatch && flush == NoFlush {
				return needMore
			}
			if s.lookahead == 0 {
				break /* flush the current block */
			}
		}

		/* See how many times the previous byte repeats */
		s.matchLength = 0
		if s.lookahead >= minMatch && s.strstart > 0 {
			scan = s.strstart - 1
			prev = s.window[scan]
			scan++
			if prev == s.window[scan] {
				scan++
				if prev == s.window[scan] {
					scan++
					if prev == s.window[scan] {
						strend = s.strstart + maxMatch
						for {
							step := func() bool {
								scan++
								return prev == s.window[scan]
							}
							if !(step() && step() && step() && step() &&
								step() && step() && step() && step() && scan < strend) {
								break
							}
						}
						s.matchLength = maxMatch - (strend - scan)
						if s.matchLength > s.lookahead {
							s.matchLength = s.lookahead
						}
					}
				}
			}
		}

		/* Emit match if have run of MIN_MATCH or longer, else emit literal */
		if s.matchLength >= minMatch {
			bflush = s.trTallyDist(1, s.matchLength-minMatch)

			s.lookahead -= s.matchLength
			s.strstart += s.matchLength
			s.matchLength = 0
		} else {
			/* No match, output a literal byte */
			bflush = s.trTallyLit(s.window[s.strstart])
			s.lookahead--
			s.strstart++
		}
		if bflush {
			if state, exit := flushBlock(s, false); exit {
				return state
			}
		}
	}
	s.insert = 0
	if flush == Finish {
		if state, exit := flushBlock(s, true); exit {
			return state
		}
		return finishDone
	}
	if s.symNext != 0 {
		if state, exit := flushBlock(s, false); exit {
			return state
		}
	}
	return blockDone
}

/* For Z_HUFFMAN_ONLY, do not look for matches. Do not maintain a hash table.
 * (It will be regenerated if this run of deflate switches away from Huffman.)
 */
func deflateHuff(s *deflateState, flush int) blockState {
	var bflush bool /* set if current block must be flushed */

	for {
		/* Make sure that we have a literal to write. */
		if s.lookahead == 0 {
			fillWindow(s)
			if s.lookahead == 0 {
				if flush == NoFlush {
					return needMore
				}
				break /* flush the current block */
			}
		}

		/* Output a literal byte */
		s.matchLength = 0
		bflush = s.trTallyLit(s.window[s.strstart])
		s.lookahead--
		s.strstart++
		if bflush {
			if state, exit := flushBlock(s, false); exit {
				return state
			}
		}
	}
	s.insert = 0
	if flush == Finish {
		if state, exit := flushBlock(s, true); exit {
			return state
		}
		return finishDone
	}
	if s.symNext != 0 {
		if state, exit := flushBlock(s, false); exit {
			return state
		}
	}
	return blockDone
}

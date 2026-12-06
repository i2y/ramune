/* zlib 1.4 -- inflate.c and inflate.h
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

/* Possible inflate modes between inflate() calls */
type inflateMode int

const (
	modeHead      inflateMode = 16180 + iota /* i: waiting for magic header */
	modeFlags                                /* i: waiting for method and flags (gzip) */
	modeTime                                 /* i: waiting for modification time (gzip) */
	modeOS                                   /* i: waiting for extra flags and operating system (gzip) */
	modeExlen                                /* i: waiting for extra length (gzip) */
	modeExtra                                /* i: waiting for extra bytes (gzip) */
	modeName                                 /* i: waiting for end of file name (gzip) */
	modeComment                              /* i: waiting for end of comment (gzip) */
	modeHcrc                                 /* i: waiting for header crc (gzip) */
	modeDictid                               /* i: waiting for dictionary check value */
	modeDict                                 /* waiting for inflateSetDictionary() call */
	modeType                                 /* i: waiting for type bits, including last-flag bit */
	modeTypedo                               /* i: same, but skip check to exit inflate on new block */
	modeStored                               /* i: waiting for stored size (length and complement) */
	modeCopyFirst                            /* i/o: same as COPY below, but only first time in */
	modeCopy                                 /* i/o: waiting for input or output to copy stored block */
	modeTable                                /* i: waiting for dynamic block table lengths */
	modeLenlens                              /* i: waiting for code length code lengths */
	modeCodelens                             /* i: waiting for length/lit and distance code lengths */
	modeLenFirst                             /* i: same as LEN below, but only first time in */
	modeLen                                  /* i: waiting for length/lit/eob code */
	modeLenext                               /* i: waiting for length extra bits */
	modeDist                                 /* i: waiting for distance code */
	modeDistext                              /* i: waiting for distance extra bits */
	modeMatch                                /* o: waiting for output space to copy string */
	modeLit                                  /* o: waiting for output space to write literal */
	modeCheck                                /* i: waiting for 32-bit check value */
	modeLength                               /* i: waiting for 32-bit length (gzip) */
	modeDone                                 /* finished check, done -- remain here until reset */
	modeBad                                  /* got a data error -- remain here until reset */
	modeMem                                  /* got an inflate() memory error -- remain here until reset */
	modeSync                                 /* looking for synchronization bytes to restart inflate() */
)

/*
   State transitions between above modes -

   (most modes can go to BAD or MEM on error -- not shown for clarity)

   Process header:
       HEAD -> (gzip) or (zlib) or (raw)
       (gzip) -> FLAGS -> TIME -> OS -> EXLEN -> EXTRA -> NAME -> COMMENT ->
                 HCRC -> TYPE
       (zlib) -> DICTID or TYPE
       DICTID -> DICT -> TYPE
       (raw) -> TYPEDO
   Read deflate blocks:
           TYPE -> TYPEDO -> STORED or TABLE or LEN_ or CHECK
           STORED -> COPY_ -> COPY -> TYPE
           TABLE -> LENLENS -> CODELENS -> LEN_
           LEN_ -> LEN
   Read deflate codes in fixed or dynamic block:
               LEN -> LENEXT or LIT or TYPE
               LENEXT -> DIST -> DISTEXT -> MATCH -> LEN
               LIT -> LEN
   Process trailer:
       CHECK -> LENGTH -> DONE
*/

/* State maintained between inflate() calls -- approximately 7K bytes, not
 * including the allocated sliding window, which is up to 32K bytes.
 */
type inflateState struct {
	strm *Stream     /* pointer back to this zlib stream */
	mode inflateMode /* current inflate mode */
	last int         /* true if processing last block */
	wrap int         /* bit 0 true for zlib, bit 1 true for gzip,
	   bit 2 true to validate check value */
	reqwrap  int /* requested wrap */
	havedict int /* true if dictionary provided */
	flags    int /* gzip header method and flags, 0 if zlib, or
	   -1 if raw or no header yet */
	dmax  uint   /* zlib header max distance (INFLATE_STRICT) */
	check uint32 /* protected copy of check value */
	total uint64 /* protected copy of output count */

	/* sliding window */
	reqbits uint   /* requested log base 2 of window size */
	wbits   uint   /* current log base 2 of window size */
	wsize   uint   /* window size or zero if not using window */
	whave   uint   /* valid bytes in the window */
	wnext   uint   /* window write index */
	window  []byte /* allocated sliding window, if needed */

	/* bit accumulator */
	hold uint32 /* input bit accumulator */
	bits uint   /* number of bits in hold */

	/* for string and stored block copying */
	length uint /* literal or length of data to copy */
	offset uint /* distance back to copy string from */

	/* for table and code decoding */
	extra uint /* extra bits needed */

	/* fixed and dynamic code tables */
	lencode  []code /* starting table for length/literal codes */
	distcode []code /* starting table for distance codes */
	lenbits  uint   /* index bits for lencode */
	distbits uint   /* index bits for distcode */

	/* dynamic table building */
	ncode uint         /* number of code length code lengths */
	nlen  uint         /* number of length code lengths */
	ndist uint         /* number of distance code lengths */
	have  uint         /* number of code lengths in lens[] */
	next  int          /* next available space in codes[] */
	lens  [320]uint16  /* temporary storage for code lengths */
	work  [288]uint16  /* work area for code table building */
	codes [enough]code /* space for code tables */
	sane  int          /* if false, allow invalid distance too far */
	back  int          /* bits back of last unprocessed length/lit */
	was   uint         /* initial length of match */
}

func inflateStateCheck(strm *Stream) bool {
	if strm == nil {
		return false
	}
	state, ok := strm.state.(*inflateState)
	if !ok || state == nil || state.strm != strm ||
		state.mode < modeHead || state.mode > modeSync {
		return false
	}
	return true
}

// InflateResetKeep is inflateResetKeep().
func (strm *Stream) InflateResetKeep() int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)
	strm.TotalIn = 0
	strm.TotalOut = 0
	state.total = 0
	strm.Msg = ""
	strm.DataType = 0
	if state.wrap != 0 { /* to support ill-conceived Java test suite */
		strm.Adler = uint32(state.wrap & 1)
	}
	state.mode = modeHead
	state.last = 0
	state.havedict = 0
	state.flags = -1
	state.dmax = 32768
	state.hold = 0
	state.bits = 0
	state.lencode = state.codes[:]
	state.distcode = state.codes[:]
	state.next = 0
	state.sane = 1
	state.back = -1
	return OK
}

// InflateReset is inflateReset().
func (strm *Stream) InflateReset() int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)
	if state.wbits != state.reqbits {
		if state.window != nil && state.wbits != state.reqbits {
			state.window = nil
		}
		state.wbits = state.reqbits
	}
	state.wrap = state.reqwrap
	state.wsize = 0
	state.whave = 0
	state.wnext = 0
	return strm.InflateResetKeep()
}

// InflateReset2 is inflateReset2().
func (strm *Stream) InflateReset2(windowBits int) int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)

	/* extract wrap request from windowBits parameter */
	var wrap int
	if windowBits < 0 {
		if windowBits < -15 {
			return StreamError
		}
		wrap = 0
		windowBits = -windowBits
	} else {
		wrap = (windowBits >> 4) + 5
		if windowBits < 48 {
			windowBits &= 15
		}
	}

	/* set number of window bits, free window if different */
	if windowBits != 0 && (windowBits < 8 || windowBits > 15) {
		return StreamError
	}
	if state.window != nil && state.wbits != uint(windowBits) {
		state.window = nil
	}

	/* update state and reset the rest of it */
	state.reqwrap = wrap
	state.wrap = wrap
	state.reqbits = uint(windowBits)
	state.wbits = uint(windowBits)
	return strm.InflateReset()
}

// InflateInit2 is inflateInit2() with the version and stream-size checks
// implicit in the Go API.
func (strm *Stream) InflateInit2(windowBits int) int {
	strm.Msg = "" /* in case we return an error */
	state := &inflateState{}
	strm.state = state
	state.strm = strm
	state.window = nil
	state.mode = modeHead /* to pass state test in inflateReset2() */
	ret := strm.InflateReset2(windowBits)
	if ret != OK {
		strm.state = nil
	}
	return ret
}

// InflatePrime is inflatePrime().
func (strm *Stream) InflatePrime(bits, value int) int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	if bits == 0 {
		return OK
	}
	state := strm.state.(*inflateState)
	if bits < 0 {
		state.hold = 0
		state.bits = 0
		return OK
	}
	if bits > 16 || state.bits+uint(bits) > 32 {
		return StreamError
	}
	value &= (1 << uint(bits)) - 1
	state.hold += uint32(value) << state.bits
	state.bits += uint(bits)
	return OK
}

/*
Update the window with the last wsize (normally 32K) bytes written before
returning. If window does not exist yet, create it. This is only called
when a window is already in use, or when output has been written during this
inflate call, but the end of the deflate stream has not been reached yet.
It is also called to create a window for dictionary data when a dictionary
is loaded.

Providing output buffers larger than 32K to inflate() should provide a speed
advantage, since only the last 32K of output is copied to the sliding window
upon return from inflate(), and since all distances after the first 32K of
output will fall in the output data, making match copies simpler and faster.
The advantage may be dependent on the size of the processor's data caches.
*/
func updateWindow(strm *Stream, end []byte, copyLen uint) int {
	state := strm.state.(*inflateState)

	/* if it hasn't been done already, allocate space for the window */
	if state.window == nil {
		state.window = make([]byte, 1<<state.wbits)
	}

	/* if window not in use yet, initialize */
	if state.wsize == 0 {
		state.wsize = 1 << state.wbits
		state.wnext = 0
		state.whave = 0
	}

	/* copy state->wsize or less output bytes into the circular window */
	if copyLen >= state.wsize {
		copy(state.window, end[len(end)-int(state.wsize):])
		state.wnext = 0
		state.whave = state.wsize
	} else {
		dist := state.wsize - state.wnext
		if dist > copyLen {
			dist = copyLen
		}
		copy(state.window[state.wnext:state.wnext+dist],
			end[len(end)-int(copyLen):len(end)-int(copyLen)+int(dist)])
		copyLen -= dist
		if copyLen != 0 {
			copy(state.window, end[len(end)-int(copyLen):])
			state.wnext = copyLen
			state.whave = state.wsize
		} else {
			state.wnext += dist
			if state.wnext == state.wsize {
				state.wnext = 0
			}
			if state.whave < state.wsize {
				state.whave += dist
			}
		}
	}
	return 0
}

/* check function to use adler32() for zlib or crc32() for gzip */
func updateCheck(state *inflateState, check uint32, buf []byte) uint32 {
	if state.flags != 0 {
		return CRC32(check, buf)
	}
	return Adler32(check, buf)
}

/*
inflate() uses a state machine to process as much input data and generate as
much output data as possible before returning. The state machine is
structured roughly as follows:

	for (;;) switch (state) {
	...
	case STATEn:
	    if (not enough input data or output space to make progress)
	        return;
	    ... make progress ...
	    state = STATEm;
	    break;
	...
	}

so when inflate() is called again, the same case is attempted again, and
if the appropriate resources are provided, the machine proceeds to the
next state. The NEEDBITS() macro is usually the way the state evaluates
whether it can proceed or should return. Some states loop until they get
enough input, making sure that enough state information is maintained to
continue the loop where it left off if NEEDBITS() returns in the loop.

In this implementation, the flush parameter of inflate() only affects the
return code (per zlib.h). inflate() always writes as much as possible to
strm.Out, given the space available and the provided input--the effect
documented in zlib.h of Z_SYNC_FLUSH. Furthermore, inflate() always defers
the allocation of and copying into a sliding window until necessary, which
provides the effect documented in zlib.h for Z_FINISH when the entire input
stream is available. So the only thing the flush parameter actually does is:
when flush is set to Z_FINISH, inflate() cannot return Z_OK. Instead it
will return Z_BUF_ERROR if it has not reached the end of the stream.
*/
func (strm *Stream) inflate(flush int) int {
	var state *inflateState
	var next, put int      /* next input and output indices */
	var have, left int     /* available input and output */
	var hold uint32        /* bit buffer */
	var bits uint          /* bits in bit buffer */
	var in, out int        /* save starting available input and output */
	var copyLen int        /* number of stored or match bytes to copy */
	var here, last code    /* current decoding table entry and parent entry */
	var length uint        /* length to copy for repeats, bits to drop */
	var ret int            /* return code */
	var used, tableRet int /* inflate_table() results */
	var hbuf [4]byte       /* buffer for gzip header crc calculation */
	order := [19]uint16{   /* permutation of code lengths */
		16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15,
	}

	if !inflateStateCheck(strm) || strm.Out == nil ||
		(strm.In == nil && strm.availIn() != 0) {
		return StreamError
	}

	state = strm.state.(*inflateState)
	if state.mode == modeType {
		state.mode = modeTypedo /* skip check */
	}

	/* LOAD */
	put = strm.outOff
	left = strm.availOut()
	next = strm.inOff
	have = strm.availIn()
	hold = state.hold
	bits = state.bits

	in = have
	out = left
	ret = OK

	restore := func() {
		strm.outOff = put
		strm.inOff = next
		state.hold = hold
		state.bits = bits
	}
	pullByte := func() bool {
		if have == 0 {
			return false
		}
		have--
		hold += uint32(strm.In[next]) << bits
		next++
		bits += 8
		return true
	}
	needBits := func(n uint) bool {
		for bits < n {
			if !pullByte() {
				return false
			}
		}
		return true
	}
	bitsValue := func(n uint) uint {
		return uint(hold) & ((1 << n) - 1)
	}
	dropBits := func(n uint) {
		hold >>= n
		bits -= n
	}
	initBits := func() {
		hold = 0
		bits = 0
	}
	byteBits := func() {
		n := bits & 7
		hold >>= n
		bits -= n
	}
	crc2 := func(word uint32) {
		hbuf[0] = byte(word)
		hbuf[1] = byte(word >> 8)
		state.check = CRC32(state.check, hbuf[:2])
	}
	crc4 := func(word uint32) {
		hbuf[0] = byte(word)
		hbuf[1] = byte(word >> 8)
		hbuf[2] = byte(word >> 16)
		hbuf[3] = byte(word >> 24)
		state.check = CRC32(state.check, hbuf[:4])
	}

	for {
		switch state.mode {
		case modeHead:
			if state.wrap == 0 {
				state.mode = modeTypedo
				break
			}
			if !needBits(16) {
				goto infLeave
			}
			if (state.wrap&2) != 0 && hold == 0x8b1f { /* gzip header */
				if state.wbits == 0 {
					state.wbits = 15
				}
				state.check = CRC32(0, nil)
				crc2(hold)
				initBits()
				state.mode = modeFlags
				break
			}
			if (state.wrap&1) == 0 || /* check if zlib header allowed */
				((bitsValue(8)<<8)+uint(hold>>8))%31 != 0 {
				strm.Msg = "incorrect header check"
				state.mode = modeBad
				break
			}
			if bitsValue(4) != Deflated {
				strm.Msg = "unknown compression method"
				state.mode = modeBad
				break
			}
			dropBits(4)
			length = bitsValue(4) + 8
			if length > 15 || (state.wbits != 0 && length > state.wbits) {
				strm.Msg = "invalid window size"
				state.mode = modeBad
				break
			}
			if state.wbits == 0 {
				state.wbits = length
			}
			state.dmax = 1 << length
			state.flags = 0 /* indicate zlib header */
			strm.Adler = Adler32(0, nil)
			state.check = strm.Adler
			if hold&0x200 != 0 {
				state.mode = modeDictid
			} else {
				state.mode = modeType
			}
			initBits()
		case modeFlags:
			if !needBits(16) {
				goto infLeave
			}
			state.flags = int(hold)
			if (state.flags & 0xff) != Deflated {
				strm.Msg = "unknown compression method"
				state.mode = modeBad
				break
			}
			if (state.flags & 0xe000) != 0 {
				strm.Msg = "unknown header flags set"
				state.mode = modeBad
				break
			}
			if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
				crc2(hold)
			}
			initBits()
			state.mode = modeTime
			fallthrough
		case modeTime:
			if !needBits(32) {
				goto infLeave
			}
			if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
				crc4(hold)
			}
			initBits()
			state.mode = modeOS
			fallthrough
		case modeOS:
			if !needBits(16) {
				goto infLeave
			}
			if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
				crc2(hold)
			}
			initBits()
			state.mode = modeExlen
			fallthrough
		case modeExlen:
			if (state.flags & 0x0400) != 0 {
				if !needBits(16) {
					goto infLeave
				}
				state.length = uint(hold)
				if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
					crc2(hold)
				}
				initBits()
			}
			state.mode = modeExtra
			fallthrough
		case modeExtra:
			if (state.flags & 0x0400) != 0 {
				copyLen = int(state.length)
				if copyLen > have {
					copyLen = have
				}
				if copyLen != 0 {
					if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
						state.check = CRC32(state.check, strm.In[next:next+copyLen])
					}
					have -= copyLen
					next += copyLen
					state.length -= uint(copyLen)
				}
				if state.length != 0 {
					goto infLeave
				}
			}
			state.length = 0
			state.mode = modeName
			fallthrough
		case modeName:
			if (state.flags & 0x0800) != 0 {
				if have == 0 {
					goto infLeave
				}
				copyLen = 0
				for {
					length = uint(strm.In[next+copyLen])
					copyLen++
					if length == 0 || copyLen >= have {
						break
					}
				}
				if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
					state.check = CRC32(state.check, strm.In[next:next+copyLen])
				}
				have -= copyLen
				next += copyLen
				if length != 0 {
					goto infLeave
				}
			}
			state.length = 0
			state.mode = modeComment
			fallthrough
		case modeComment:
			if (state.flags & 0x1000) != 0 {
				if have == 0 {
					goto infLeave
				}
				copyLen = 0
				for {
					length = uint(strm.In[next+copyLen])
					copyLen++
					if length == 0 || copyLen >= have {
						break
					}
				}
				if (state.flags&0x0200) != 0 && (state.wrap&4) != 0 {
					state.check = CRC32(state.check, strm.In[next:next+copyLen])
				}
				have -= copyLen
				next += copyLen
				if length != 0 {
					goto infLeave
				}
			}
			state.mode = modeHcrc
			fallthrough
		case modeHcrc:
			if (state.flags & 0x0200) != 0 {
				if !needBits(16) {
					goto infLeave
				}
				if (state.wrap&4) != 0 && hold != state.check&0xffff {
					strm.Msg = "header crc mismatch"
					state.mode = modeBad
					break
				}
				initBits()
			}
			strm.Adler = CRC32(0, nil)
			state.check = strm.Adler
			state.mode = modeType
		case modeDictid:
			if !needBits(32) {
				goto infLeave
			}
			strm.Adler = zswap32(hold)
			state.check = strm.Adler
			initBits()
			state.mode = modeDict
			fallthrough
		case modeDict:
			if state.havedict == 0 {
				restore()
				strm.TotalIn += uint64(in - strm.availIn())
				return NeedDict
			}
			strm.Adler = Adler32(0, nil)
			state.check = strm.Adler
			state.mode = modeType
			fallthrough
		case modeType:
			if flush == Block || flush == Trees {
				goto infLeave
			}
			fallthrough
		case modeTypedo:
			if state.last != 0 {
				byteBits()
				state.mode = modeCheck
				break
			}
			if !needBits(3) {
				goto infLeave
			}
			if bitsValue(1) != 0 {
				state.last = 1
			} else {
				state.last = 0
			}
			dropBits(1)
			switch bitsValue(2) {
			case 0: /* stored block */
				state.mode = modeStored
			case 1: /* fixed block */
				inflateFixed(state)
				state.mode = modeLenFirst /* decode codes */
				if flush == Trees {
					dropBits(2)
					goto infLeave
				}
			case 2: /* dynamic block */
				state.mode = modeTable
			default:
				strm.Msg = "invalid block type"
				state.mode = modeBad
			}
			dropBits(2)
		case modeStored:
			byteBits() /* go to byte boundary */
			if !needBits(32) {
				goto infLeave
			}
			if (hold & 0xffff) != ((hold >> 16) ^ 0xffff) {
				strm.Msg = "invalid stored block lengths"
				state.mode = modeBad
				break
			}
			state.length = uint(hold) & 0xffff
			initBits()
			state.mode = modeCopyFirst
			if flush == Trees {
				goto infLeave
			}
			fallthrough
		case modeCopyFirst:
			state.mode = modeCopy
			fallthrough
		case modeCopy:
			copyLen = int(state.length)
			if copyLen != 0 {
				if copyLen > have {
					copyLen = have
				}
				if copyLen > left {
					copyLen = left
				}
				if copyLen == 0 {
					goto infLeave
				}
				copy(strm.Out[put:put+copyLen], strm.In[next:next+copyLen])
				have -= copyLen
				next += copyLen
				left -= copyLen
				put += copyLen
				state.length -= uint(copyLen)
				break
			}
			state.mode = modeType
		case modeTable:
			if !needBits(14) {
				goto infLeave
			}
			state.nlen = bitsValue(5) + 257
			dropBits(5)
			state.ndist = bitsValue(5) + 1
			dropBits(5)
			state.ncode = bitsValue(4) + 4
			dropBits(4)
			if state.nlen > 286 || state.ndist > 30 {
				strm.Msg = "too many length or distance symbols"
				state.mode = modeBad
				break
			}
			state.have = 0
			state.mode = modeLenlens
			fallthrough
		case modeLenlens:
			for state.have < state.ncode {
				if !needBits(3) {
					goto infLeave
				}
				state.lens[order[state.have]] = uint16(bitsValue(3))
				state.have++
				dropBits(3)
			}
			for state.have < 19 {
				state.lens[order[state.have]] = 0
				state.have++
			}
			state.next = 0
			state.lencode = state.codes[state.next:]
			state.distcode = state.lencode
			state.lenbits = 7
			used, tableRet = inflateTable(codesType, state.lens[:], 19, state.codes[state.next:],
				&state.lenbits, state.work[:])
			state.next += used
			if tableRet != 0 {
				ret = tableRet
			} else {
				ret = 0
			}
			if ret != 0 {
				strm.Msg = "invalid code lengths set"
				state.mode = modeBad
				break
			}
			state.have = 0
			state.mode = modeCodelens
			fallthrough
		case modeCodelens:
			for state.have < state.nlen+state.ndist {
				for {
					here = state.lencode[bitsValue(state.lenbits)]
					if uint(here.bits) <= bits {
						break
					}
					if !pullByte() {
						goto infLeave
					}
				}
				if here.val < 16 {
					dropBits(uint(here.bits))
					state.lens[state.have] = here.val
					state.have++
				} else {
					if here.val == 16 {
						if !needBits(uint(here.bits) + 2) {
							goto infLeave
						}
						dropBits(uint(here.bits))
						if state.have == 0 {
							strm.Msg = "invalid bit length repeat"
							state.mode = modeBad
							break
						}
						length = uint(state.lens[state.have-1])
						copyLen = 3 + int(bitsValue(2))
						dropBits(2)
					} else if here.val == 17 {
						if !needBits(uint(here.bits) + 3) {
							goto infLeave
						}
						dropBits(uint(here.bits))
						length = 0
						copyLen = 3 + int(bitsValue(3))
						dropBits(3)
					} else {
						if !needBits(uint(here.bits) + 7) {
							goto infLeave
						}
						dropBits(uint(here.bits))
						length = 0
						copyLen = 11 + int(bitsValue(7))
						dropBits(7)
					}
					if state.have+uint(copyLen) > state.nlen+state.ndist {
						strm.Msg = "invalid bit length repeat"
						state.mode = modeBad
						break
					}
					for copyLen != 0 {
						copyLen--
						state.lens[state.have] = uint16(length)
						state.have++
					}
				}
			}

			/* handle error breaks in while */
			if state.mode == modeBad {
				break
			}

			/* check for end-of-block code (better have one) */
			if state.lens[256] == 0 {
				strm.Msg = "invalid code -- missing end-of-block"
				state.mode = modeBad
				break
			}

			/* build code tables -- note: do not change the lenbits or distbits
			   values here (9 and 6) without reading the comments in inftrees.h
			   concerning the ENOUGH constants, which depend on those values */
			state.next = 0
			state.lencode = state.codes[state.next:]
			state.lenbits = 9
			used, tableRet = inflateTable(lensType, state.lens[:], int(state.nlen), state.codes[state.next:],
				&state.lenbits, state.work[:])
			state.next += used
			if tableRet != 0 {
				ret = tableRet
			} else {
				ret = 0
			}
			if ret != 0 {
				strm.Msg = "invalid literal/lengths set"
				state.mode = modeBad
				break
			}
			state.distcode = state.codes[state.next:]
			state.distbits = 6
			used, tableRet = inflateTable(distsType, state.lens[state.nlen:], int(state.ndist), state.codes[state.next:],
				&state.distbits, state.work[:])
			state.next += used
			if tableRet != 0 {
				ret = tableRet
			} else {
				ret = 0
			}
			if ret != 0 {
				strm.Msg = "invalid distances set"
				state.mode = modeBad
				break
			}
			state.mode = modeLenFirst
			if flush == Trees {
				goto infLeave
			}
			fallthrough
		case modeLenFirst:
			state.mode = modeLen
			fallthrough
		case modeLen:
			if have >= 6 && left >= 258 && bits < 8 {
				restore()
				inflateFast(strm, uint(out))
				/* LOAD */
				put = strm.outOff
				left = strm.availOut()
				next = strm.inOff
				have = strm.availIn()
				hold = state.hold
				bits = state.bits
				if state.mode == modeType {
					state.back = -1
				}
				break
			}
			state.back = 0
			for {
				here = state.lencode[bitsValue(state.lenbits)]
				if uint(here.bits) <= bits {
					break
				}
				if !pullByte() {
					goto infLeave
				}
			}
			if here.op != 0 && (here.op&0xf0) == 0 {
				last = here
				for {
					here = state.lencode[int(last.val)+int(bitsValue(uint(last.bits)+uint(last.op))>>uint(last.bits))]
					if uint(last.bits)+uint(here.bits) <= bits {
						break
					}
					if !pullByte() {
						goto infLeave
					}
				}
				dropBits(uint(last.bits))
				state.back += int(last.bits)
			}
			dropBits(uint(here.bits))
			state.back += int(here.bits)
			state.length = uint(here.val)
			if int(here.op) == 0 {
				state.mode = modeLit
				break
			}
			if (here.op & 32) != 0 {
				state.back = -1
				state.mode = modeType
				break
			}
			if (here.op & 64) != 0 {
				strm.Msg = "invalid literal/length code"
				state.mode = modeBad
				break
			}
			state.extra = uint(here.op) & 15
			state.mode = modeLenext
			fallthrough
		case modeLenext:
			if state.extra != 0 {
				if !needBits(state.extra) {
					goto infLeave
				}
				state.length += bitsValue(state.extra)
				dropBits(state.extra)
				state.back += int(state.extra)
			}
			state.was = state.length
			state.mode = modeDist
			fallthrough
		case modeDist:
			for {
				here = state.distcode[bitsValue(state.distbits)]
				if uint(here.bits) <= bits {
					break
				}
				if !pullByte() {
					goto infLeave
				}
			}
			if (here.op & 0xf0) == 0 {
				last = here
				for {
					here = state.distcode[int(last.val)+int(bitsValue(uint(last.bits)+uint(last.op))>>uint(last.bits))]
					if uint(last.bits)+uint(here.bits) <= bits {
						break
					}
					if !pullByte() {
						goto infLeave
					}
				}
				dropBits(uint(last.bits))
				state.back += int(last.bits)
			}
			dropBits(uint(here.bits))
			state.back += int(here.bits)
			if (here.op & 64) != 0 {
				strm.Msg = "invalid distance code"
				state.mode = modeBad
				break
			}
			state.offset = uint(here.val)
			state.extra = uint(here.op) & 15
			state.mode = modeDistext
			fallthrough
		case modeDistext:
			if state.extra != 0 {
				if !needBits(state.extra) {
					goto infLeave
				}
				state.offset += bitsValue(state.extra)
				dropBits(state.extra)
				state.back += int(state.extra)
			}
			state.mode = modeMatch
			fallthrough
		case modeMatch:
			if left == 0 {
				goto infLeave
			}
			copyLen = out - left
			var fromSlice []byte
			var from int
			if state.offset > uint(copyLen) { /* copy from window */
				copyLen = int(state.offset) - copyLen
				if copyLen > int(state.whave) {
					if state.sane != 0 {
						strm.Msg = "invalid distance too far back"
						state.mode = modeBad
						break
					}
				}
				if copyLen > int(state.wnext) {
					copyLen -= int(state.wnext)
					from = int(state.wsize) - copyLen
				} else {
					from = int(state.wnext) - copyLen
				}
				fromSlice = state.window
				if copyLen > int(state.length) {
					copyLen = int(state.length)
				}
			} else { /* copy from output */
				from = put - int(state.offset)
				fromSlice = strm.Out
				copyLen = int(state.length)
			}
			if copyLen > left {
				copyLen = left
			}
			left -= copyLen
			state.length -= uint(copyLen)
			for copyLen != 0 {
				strm.Out[put] = fromSlice[from]
				put++
				from++
				copyLen--
			}
			if state.length == 0 {
				state.mode = modeLen
			}
		case modeLit:
			if left == 0 {
				goto infLeave
			}
			strm.Out[put] = byte(state.length)
			put++
			left--
			state.mode = modeLen
		case modeCheck:
			if state.wrap != 0 {
				if !needBits(32) {
					goto infLeave
				}
				out -= left
				strm.TotalOut += uint64(out)
				state.total += uint64(out)
				if (state.wrap&4) != 0 && out != 0 {
					strm.Adler = updateCheck(state, state.check, strm.Out[put-out:put])
					state.check = strm.Adler
				}
				out = left
				var heldCheck uint32
				if state.flags != 0 {
					heldCheck = hold
				} else {
					heldCheck = zswap32(hold)
				}
				if (state.wrap&4) != 0 && heldCheck != state.check {
					strm.Msg = "incorrect data check"
					state.mode = modeBad
					break
				}
				initBits()
			}
			state.mode = modeLength
			fallthrough
		case modeLength:
			if state.wrap != 0 && state.flags != 0 {
				if !needBits(32) {
					goto infLeave
				}
				if (state.wrap&4) != 0 && hold != uint32(state.total&0xffffffff) {
					strm.Msg = "incorrect length check"
					state.mode = modeBad
					break
				}
				initBits()
			}
			state.mode = modeDone
			fallthrough
		case modeDone:
			ret = StreamEnd
			goto infLeave
		case modeBad:
			ret = DataError
			goto infLeave
		case modeMem:
			return MemError
		case modeSync:
			fallthrough
		default:
			return StreamError
		}
	}

	/*
	   Return from inflate(), updating the total counts and the check value.
	   If there was no progress during the inflate() call, return a buffer
	   error. Call updateWindow() to create and/or update the window state.
	   Note: a memory error from inflate() is non-recoverable.
	*/
infLeave:
	restore()
	if state.wsize != 0 || (out != strm.availOut() && state.mode < modeBad &&
		(state.mode < modeCheck || flush != Finish)) {
		if updateWindow(strm, strm.Out[:strm.outOff], uint(out-strm.availOut())) != 0 {
			state.mode = modeMem
			return MemError
		}
	}
	in -= strm.availIn()
	out -= strm.availOut()
	strm.TotalIn += uint64(in)
	strm.TotalOut += uint64(out)
	state.total += uint64(out)
	if (state.wrap&4) != 0 && out != 0 {
		strm.Adler = updateCheck(state, state.check, strm.Out[strm.outOff-out:strm.outOff])
		state.check = strm.Adler
	}
	lastBits := 0
	if state.last != 0 {
		lastBits = 64
	}
	typeBits := 0
	if state.mode == modeType {
		typeBits = 128
	}
	firstBits := 0
	if state.mode == modeLenFirst || state.mode == modeCopyFirst {
		firstBits = 256
	}
	strm.DataType = int(state.bits) + lastBits + typeBits + firstBits
	if ((in == 0 && out == 0) || flush == Finish) && ret == OK {
		ret = BufError
	}
	return ret
}

// Inflate is inflate().
func (strm *Stream) Inflate(flush int) int {
	defer strm.commitCall()
	return strm.inflate(flush)
}

// InflateEnd is inflateEnd().
func (strm *Stream) InflateEnd() int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	strm.state = nil
	return OK
}

// InflateGetDictionary is inflateGetDictionary(). At most len(dictionary)
// bytes are copied; n is the size of the complete dictionary.
func (strm *Stream) InflateGetDictionary(dictionary []byte) (n int, ret int) {
	/* check state */
	if !inflateStateCheck(strm) {
		return 0, StreamError
	}
	state := strm.state.(*inflateState)

	/* copy dictionary */
	if state.whave != 0 && dictionary != nil {
		first := int(state.whave - state.wnext)
		copied := copy(dictionary, state.window[state.wnext:state.wnext+uint(first)])
		copied += copy(dictionary[copied:], state.window[:state.wnext])
		_ = copied
	}
	return int(state.whave), OK
}

// InflateSetDictionary is inflateSetDictionary().
func (strm *Stream) InflateSetDictionary(dictionary []byte) int {
	/* check state */
	if !inflateStateCheck(strm) || dictionary == nil {
		return StreamError
	}
	state := strm.state.(*inflateState)
	if state.wrap != 0 && state.mode != modeDict {
		return StreamError
	}

	/* check for correct dictionary identifier */
	if state.mode == modeDict {
		dictid := Adler32(0, nil)
		dictid = Adler32(dictid, dictionary)
		if dictid != state.check {
			return DataError
		}
	}

	/* copy dictionary to window using updateWindow(), which will amend the
	   existing dictionary if appropriate */
	ret := updateWindow(strm, dictionary, uint(len(dictionary)))
	if ret != 0 {
		state.mode = modeMem
		return MemError
	}
	state.havedict = 1
	return OK
}

/*
Search buf[0..len-1] for the pattern: 0, 0, 0xff, 0xff. Return when found
or when out of input. When called, *have is the number of pattern bytes
found in order so far, in 0..3. On return *have is updated to the new
state. If on return *have equals four, then the pattern was found and the
return value is how many bytes were read including the last byte of the
pattern. If *have is less than four, then the pattern has not been found
yet and the return value is len. In the latter case, syncsearch() can be
called again with more data and the *have state. *have is initialized to
zero for the first call.
*/
func syncsearch(have *uint, buf []byte) int {
	got := *have
	next := 0
	for next < len(buf) && got < 4 {
		want := byte(0xff)
		if got < 2 {
			want = 0
		}
		if buf[next] == want {
			got++
		} else if buf[next] != 0 {
			got = 0
		} else {
			got = 4 - got
		}
		next++
	}
	*have = got
	return next
}

// InflateSync is inflateSync().
func (strm *Stream) InflateSync() int {
	defer strm.commitCall()

	/* check parameters */
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)
	if strm.availIn() == 0 && state.bits < 8 {
		return BufError
	}

	/* if first time, start search in bit buffer */
	if state.mode != modeSync {
		state.mode = modeSync
		n := state.bits & 7
		state.hold >>= n
		state.bits -= n
		length := 0
		var buf [4]byte
		for state.bits >= 8 {
			buf[length] = byte(state.hold)
			length++
			state.hold >>= 8
			state.bits -= 8
		}
		state.have = 0
		syncsearch(&state.have, buf[:length])
	}

	/* search available input */
	length := syncsearch(&state.have, strm.In[strm.inOff:strm.inOff+strm.availIn()])
	strm.inOff += length
	strm.TotalIn += uint64(length)

	/* return no joy or set up to restart inflate() on a new block */
	if state.have != 4 {
		return DataError
	}
	flags := state.flags
	in := strm.TotalIn
	out := strm.TotalOut
	strm.InflateReset()
	strm.TotalIn = in
	strm.TotalOut = out
	state.flags = flags
	if flags == -1 {
		state.wrap = 0 /* if no header yet, treat as raw */
	} else {
		state.wrap &^= 4 /* no point in computing a check value now */
	}
	if state.wbits == 0 {
		/* we never got to see a header for the window size -- set to max */
		state.window = nil
		state.wbits = 15
	}
	state.mode = modeType
	return OK
}

/*
Returns true if inflate is currently at the end of a block generated by
Z_SYNC_FLUSH or Z_FULL_FLUSH. This function is used by one PPP
implementation to provide an additional safety check. PPP uses
Z_SYNC_FLUSH but removes the length bytes of the resulting empty stored
block. When decompressing, PPP checks that at the end of input packet,
inflate is waiting for these length bytes.
*/
func (strm *Stream) InflateSyncPoint() int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)
	if state.mode == modeStored && state.bits == 0 {
		return 1
	}
	return 0
}

// InflateValidate is inflateValidate().
func (strm *Stream) InflateValidate(check bool) int {
	if !inflateStateCheck(strm) {
		return StreamError
	}
	state := strm.state.(*inflateState)
	if check && state.wrap != 0 {
		state.wrap |= 4
	} else {
		state.wrap &^= 4
	}
	if check && state.reqwrap != 0 {
		state.reqwrap |= 4
	} else {
		state.reqwrap &^= 4
	}
	return OK
}

// InflateMark is inflateMark().
func (strm *Stream) InflateMark() int64 {
	if !inflateStateCheck(strm) {
		return -(1 << 16)
	}
	state := strm.state.(*inflateState)
	low := int64(0)
	if state.mode == modeCopy {
		low = int64(state.length)
	} else if state.mode == modeMatch {
		low = int64(state.was - state.length)
	}
	return int64(uint64(int64(state.back))<<16) + low
}

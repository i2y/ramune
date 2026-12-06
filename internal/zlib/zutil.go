/* zlib 1.4 -- zutil.c, zutil.h, zlib.h, and zconf.h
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

// Package zlib is a faithful translation of zlib 1.4's deflate and inflate
// stream machinery.
package zlib

import "runtime"

// Flush values, return codes, levels, strategies, and method: zlib.h's values.
const (
	NoFlush      = 0
	PartialFlush = 1
	SyncFlush    = 2
	FullFlush    = 3
	Finish       = 4
	Block        = 5
	Trees        = 6

	OK           = 0
	StreamEnd    = 1
	NeedDict     = 2
	Errno        = -1
	StreamError  = -2
	DataError    = -3
	MemError     = -4
	BufError     = -5
	VersionError = -6

	NoCompression      = 0
	BestSpeed          = 1
	BestCompression    = 9
	DefaultCompression = -1

	Filtered        = 1
	HuffmanOnly     = 2
	RLE             = 3
	Fixed           = 4
	DefaultStrategy = 0

	Deflated = 8
)

// Possible values of the DataType field for deflate.
const (
	Binary  = 0
	Text    = 1
	Unknown = 2
)

// Version is zlib.h's ZLIB_VERSION.
const Version = "1.4"

const (
	maxWbits     = 15
	defWbits     = maxWbits
	maxMemLevel  = 9
	defMemLevel  = 8
	minMatch     = 3
	maxMatch     = 258
	presetDict   = 0x20
	storedBlock  = 0
	staticTrees  = 1
	dynTrees     = 2
	minLookahead = maxMatch + minMatch + 1
	winInit      = maxMatch
)

// osCode is zutil.h's OS_CODE for the build target.
var osCode = osCodeForTarget(runtime.GOOS)

func osCodeForTarget(goos string) int {
	switch goos {
	case "darwin", "ios":
		return 19
	case "windows":
		return 10
	default:
		return 3
	}
}

var zErrmsg = [10]string{
	"need dictionary",      /* Z_NEED_DICT       2  */
	"stream end",           /* Z_STREAM_END      1  */
	"",                     /* Z_OK              0  */
	"file error",           /* Z_ERRNO         (-1) */
	"stream error",         /* Z_STREAM_ERROR  (-2) */
	"data error",           /* Z_DATA_ERROR    (-3) */
	"insufficient memory",  /* Z_MEM_ERROR     (-4) */
	"buffer error",         /* Z_BUF_ERROR     (-5) */
	"incompatible version", /* Z_VERSION_ERROR (-6) */
	"",
}

func errMsg(err int) string {
	if err < -6 || err > 2 {
		return zErrmsg[9]
	}
	return zErrmsg[2-err]
}

func errReturn(strm *Stream, err int) int {
	strm.Msg = errMsg(err)
	return err
}

// Stream is z_stream. In is next_in/avail_in: the input not consumed yet; a
// call consumes from the front by reslicing In. Out is next_out/avail_out: the
// free output space; a call writes from Out[0] and reslices Out past what it
// wrote. The caller sets both before each call.
type Stream struct {
	In       []byte
	Out      []byte
	TotalIn  uint64 // total_in
	TotalOut uint64 // total_out
	Msg      string // msg; "" where zlib has NULL
	DataType int    // data_type
	Adler    uint32 // adler

	state  any // the deflate or inflate state (zlib's strm->state)
	inOff  int // next_in offset within In during a call
	outOff int // next_out offset within Out during a call
}

func (strm *Stream) availIn() int {
	return len(strm.In) - strm.inOff
}

func (strm *Stream) availOut() int {
	return len(strm.Out) - strm.outOff
}

// commitCall performs the slice reslicing equivalent of z_stream's movable
// next_in and next_out pointers. Totals are updated at the same points as in
// the C code; commitCall only exposes the final pointer positions.
func (strm *Stream) commitCall() {
	if strm.inOff != 0 {
		strm.In = strm.In[strm.inOff:]
		strm.inOff = 0
	}
	if strm.outOff != 0 {
		strm.Out = strm.Out[strm.outOff:]
		strm.outOff = 0
	}
}

// writeOut copies len(src) bytes to next_out and advances next_out. The size
// is always first limited to avail_out by the translated algorithms.
func (strm *Stream) writeOut(src []byte) {
	copy(strm.Out[strm.outOff:], src)
	strm.outOff += len(src)
	strm.TotalOut += uint64(len(src))
}

func zswap32(q uint32) uint32 {
	return ((q >> 24) & 0xff) + ((q >> 8) & 0xff00) +
		((q & 0xff00) << 8) + ((q & 0xff) << 24)
}

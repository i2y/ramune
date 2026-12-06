package ramune

import "github.com/i2y/ramune/internal/zlib"

// zlibContext is node_zlib.cc's ZlibContext over internal/zlib, a Go
// translation of zlib: the deflate, inflate, gzip, gunzip, raw and unzip
// modes, with zlib's flush modes, window sizes, memory levels, strategies,
// dictionaries and error messages.
type zlibContext struct {
	strm                  zlib.Stream
	initDone              bool // zlib_init_done_
	err                   int
	flush                 int
	level                 int
	memLevel              int
	mode                  int
	autoDetect            bool
	strategy              int
	windowBits            int
	rejectGarbageAfterEnd bool
	gzipIDBytesRead       int
	dictionary            []byte

	// gzip and zlib-wrapped deflate emit a header on the first deflate()
	// call. Resetting after those bytes have left the compressor starts a new
	// member while the fragment remains, so gunzip/inflate fail with
	// Z_DATA_ERROR. Raw deflate has no header; Z_FULL_FLUSH + reset still
	// concatenates. A member is complete once deflate() has been called with
	// Z_FINISH and returned Z_STREAM_END.
	streamComplete bool
	outputEmitted  bool
}

const (
	gzipHeaderID1 = 0x1f
	gzipHeaderID2 = 0x8b

	// zlibVerNum is ZLIB_VERNUM of the zlib that internal/zlib translates
	// (zlib.Version).
	zlibVerNum = 0x1400
)

func newZlibContext(mode int) *zlibContext {
	// SetMode
	return &zlibContext{mode: mode, autoDetect: mode == zlibModeUnzip, streamComplete: true}
}

// zlibStrerror is node_zlib.cc's ZlibStrerror.
func zlibStrerror(err int) string {
	switch err {
	case zlib.OK:
		return "Z_OK"
	case zlib.StreamEnd:
		return "Z_STREAM_END"
	case zlib.NeedDict:
		return "Z_NEED_DICT"
	case zlib.Errno:
		return "Z_ERRNO"
	case zlib.StreamError:
		return "Z_STREAM_ERROR"
	case zlib.DataError:
		return "Z_DATA_ERROR"
	case zlib.MemError:
		return "Z_MEM_ERROR"
	case zlib.BufError:
		return "Z_BUF_ERROR"
	case zlib.VersionError:
		return "Z_VERSION_ERROR"
	}
	return "Z_UNKNOWN_ERROR"
}

// init is ZlibContext::Init. The binding has checked the values against the
// ranges node_zlib.cc's CHECKs assert.
func (c *zlibContext) init(level, windowBits, memLevel, strategy int, rejectGarbageAfterEnd bool, dictionary []byte) {
	c.level = level
	c.windowBits = windowBits
	c.memLevel = memLevel
	c.strategy = strategy
	c.rejectGarbageAfterEnd = rejectGarbageAfterEnd
	c.flush = zlib.NoFlush
	c.err = zlib.OK
	c.streamComplete = true
	c.outputEmitted = false
	if c.mode == zlibModeGzip || c.mode == zlibModeGunzip {
		c.windowBits += 16
	}
	if c.mode == zlibModeUnzip {
		c.windowBits += 32
	}
	if c.mode == zlibModeDeflateRaw || c.mode == zlibModeInflateRaw {
		c.windowBits *= -1
	}
	c.dictionary = dictionary
}

// initZlib is ZlibContext::InitZlib: the first write, parameter change or
// reset initializes the z_stream. It reports whether this call did.
func (c *zlibContext) initZlib() bool {
	if c.initDone {
		return false
	}
	c.strm.Msg = ""
	switch c.mode {
	case zlibModeDeflate, zlibModeGzip, zlibModeDeflateRaw:
		c.err = c.strm.DeflateInit2(c.level, zlib.Deflated, c.windowBits, c.memLevel, c.strategy)
	case zlibModeInflate, zlibModeGunzip, zlibModeInflateRaw, zlibModeUnzip:
		c.err = c.strm.InflateInit2(c.windowBits)
	default:
		panic("ramune: zlib context initialized in mode NONE")
	}
	if c.err != zlib.OK {
		c.dictionary = nil
		c.mode = zlibModeNone
		return true
	}
	c.setDictionary()
	c.initDone = true
	return true
}

func (c *zlibContext) setBuffers(in, out []byte) {
	c.strm.In = in
	c.strm.Out = out
}

func (c *zlibContext) setFlush(flush int) { c.flush = flush }

func (c *zlibContext) remaining() (in, out []byte) {
	return c.strm.In, c.strm.Out
}

// work is ZlibContext::DoThreadPoolWork.
func (c *zlibContext) work() {
	if c.initZlib() && c.err != zlib.OK {
		return
	}
	// If the avail_out is left at 0, then it means that it ran out of room.
	// If there was avail_out left over, then it means that all of the input
	// was consumed.
	switch c.mode {
	case zlibModeDeflate, zlibModeGzip, zlibModeDeflateRaw:
		outBefore := len(c.strm.Out)
		c.err = c.strm.Deflate(c.flush)
		if outBefore > len(c.strm.Out) {
			c.outputEmitted = true
		}
		if c.err == zlib.StreamEnd {
			c.streamComplete = true
			c.outputEmitted = false
		} else if c.err == zlib.OK || c.err == zlib.BufError {
			c.streamComplete = false
		}
		return
	case zlibModeUnzip:
		// The first two bytes tell a gzip member from a zlib stream.
		next := c.strm.In
		if c.gzipIDBytesRead == 0 && len(next) != 0 {
			if next[0] != gzipHeaderID1 {
				c.mode = zlibModeInflate
			} else {
				c.gzipIDBytesRead = 1
				next = next[1:]
			}
		}
		if c.mode == zlibModeUnzip && c.gzipIDBytesRead == 1 && len(next) != 0 {
			if next[0] == gzipHeaderID2 {
				c.gzipIDBytesRead = 2
				c.mode = zlibModeGunzip
			} else {
				// There is no actual difference between INFLATE and
				// INFLATERAW (after initialization).
				c.mode = zlibModeInflate
			}
		}
	}
	// INFLATE, GUNZIP, INFLATERAW, and UNZIP from above.
	c.err = c.strm.Inflate(c.flush)
	// If data was encoded with dictionary (INFLATERAW will have it set in
	// SetDictionary, don't repeat that here)
	if c.mode != zlibModeInflateRaw && c.err == zlib.NeedDict && len(c.dictionary) != 0 {
		// Load it
		c.err = c.strm.InflateSetDictionary(c.dictionary)
		if c.err == zlib.OK {
			// And try to decode again
			c.err = c.strm.Inflate(c.flush)
		} else if c.err == zlib.DataError {
			// Both inflateSetDictionary() and inflate() return
			// Z_DATA_ERROR. Make it possible for errorInfo to tell a bad
			// dictionary from bad input.
			c.err = zlib.NeedDict
		}
	}
	for len(c.strm.In) > 0 && c.mode == zlibModeGunzip && c.err == zlib.StreamEnd &&
		!c.rejectGarbageAfterEnd && c.strm.In[0] != 0x00 {
		// Bytes remain in input buffer. Perhaps this is another compressed
		// member in the same archive, or just trailing garbage. Trailing
		// zero bytes are okay, though, since they are frequently used for
		// padding.
		c.resetZStream()
		c.err = c.strm.Inflate(c.flush)
	}
}

// errorForMessage is ZlibContext::ErrorForMessage: zlib's own message, when it
// set one, wins.
func (c *zlibContext) errorForMessage(message string) *compressionError {
	if c.strm.Msg != "" {
		message = c.strm.Msg
	}
	return &compressionError{message, zlibStrerror(c.err), c.err}
}

// errorInfo is ZlibContext::GetErrorInfo.
func (c *zlibContext) errorInfo() *compressionError {
	// Acceptable error states depend on the type of zlib stream.
	switch c.err {
	case zlib.OK, zlib.BufError:
		if len(c.strm.Out) != 0 && c.flush == zlib.Finish {
			return c.errorForMessage("unexpected end of file")
		}
	case zlib.StreamEnd:
		// normal statuses, not fatal
	case zlib.NeedDict:
		if len(c.dictionary) == 0 {
			return c.errorForMessage("Missing dictionary")
		}
		return c.errorForMessage("Bad dictionary")
	default:
		// something else.
		return c.errorForMessage("Zlib error")
	}
	return nil
}

// resetStream is ZlibContext::ResetStream.
func (c *zlibContext) resetStream() *compressionError {
	// deflateReset() is deflateEnd + deflateInit: a new stream. gzip emits a
	// wrapper header on the first write; those bytes cannot be taken back,
	// so refuse reset once an incomplete gzip member has emitted output.
	// zlib-wrapped deflate still allows reset after flush: callers discard
	// the first member (test-zlib-dictionary.js). Raw deflate has no wrapper
	// header, so flush+reset still concatenates.
	if c.mode == zlibModeGzip && !c.streamComplete && c.outputEmitted {
		return &compressionError{
			"Cannot reset a gzip stream with an incomplete member; end the stream or start a new gzip compressor",
			"ERR_ZLIB_INCOMPLETE_FRAME",
			zlib.StreamError,
		}
	}
	if c.autoDetect {
		c.mode = zlibModeUnzip
		c.gzipIDBytesRead = 0
	}
	return c.resetZStream()
}

// resetZStream is ZlibContext::ResetZStream.
func (c *zlibContext) resetZStream() *compressionError {
	if c.initZlib() && c.err != zlib.OK {
		return c.errorForMessage("Failed to init stream before reset")
	}
	c.err = zlib.OK
	switch c.mode {
	case zlibModeDeflate, zlibModeDeflateRaw, zlibModeGzip:
		c.err = c.strm.DeflateReset()
	case zlibModeInflate, zlibModeInflateRaw, zlibModeGunzip, zlibModeUnzip:
		c.err = c.strm.InflateReset()
	}
	if c.err != zlib.OK {
		return c.errorForMessage("Failed to reset stream")
	}
	c.streamComplete = true
	c.outputEmitted = false
	return c.setDictionary()
}

// setDictionary is ZlibContext::SetDictionary.
func (c *zlibContext) setDictionary() *compressionError {
	if len(c.dictionary) == 0 {
		return nil
	}
	c.err = zlib.OK
	switch c.mode {
	case zlibModeDeflate, zlibModeDeflateRaw:
		c.err = c.strm.DeflateSetDictionary(c.dictionary)
	case zlibModeInflateRaw:
		// The other inflate cases will have the dictionary set when
		// inflate() returns Z_NEED_DICT in work.
		c.err = c.strm.InflateSetDictionary(c.dictionary)
	}
	if c.err != zlib.OK {
		return c.errorForMessage("Failed to set dictionary")
	}
	return nil
}

// setParams is ZlibContext::SetParams.
func (c *zlibContext) setParams(level, strategy int) *compressionError {
	if c.initZlib() && c.err != zlib.OK {
		return c.errorForMessage("Failed to init stream before set parameters")
	}
	c.err = zlib.OK
	switch c.mode {
	case zlibModeDeflate, zlibModeDeflateRaw:
		c.err = c.strm.DeflateParams(level, strategy)
	}
	if c.err != zlib.OK && c.err != zlib.BufError {
		return c.errorForMessage("Failed to set parameters")
	}
	return nil
}

// close is ZlibContext::Close.
func (c *zlibContext) close() {
	if !c.initDone {
		c.dictionary = nil
		c.mode = zlibModeNone
		return
	}
	switch c.mode {
	case zlibModeDeflate, zlibModeGzip, zlibModeDeflateRaw:
		c.strm.DeflateEnd()
	case zlibModeInflate, zlibModeGunzip, zlibModeInflateRaw, zlibModeUnzip:
		c.strm.InflateEnd()
	}
	c.mode = zlibModeNone
	c.dictionary = nil
}

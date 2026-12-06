package ramune

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"github.com/andybalholm/brotli"
)

// The brotli contexts of node_zlib.cc (BrotliEncoderContext and
// BrotliDecoderContext) over github.com/andybalholm/brotli, a Go translation
// of the C brotli library Node uses. Its public API is an io.Writer encoder
// and an io.Reader decoder, so these contexts keep what the C stream functions
// keep internally: the encoder's output that did not fit the output space
// yet, and the decoder's input.
//
// What the public API cannot express: a custom dictionary (Node's dictionary
// option), the encoder parameters other than quality and window size (they
// are accepted and recorded, and change nothing), BROTLI_OPERATION_EMIT_METADATA,
// and the decoder's input that follows the end of the stream once the decoder
// has read it into its own buffer (the C decoder leaves it in avail_in).

// The brotli constants of zlib.constants that the contexts use.
const (
	brotliOperationFlush        = 1
	brotliOperationFinish       = 2
	brotliOperationEmitMetadata = 3

	brotliParamMode         = 0
	brotliParamQuality      = 1
	brotliParamLGWin        = 2
	brotliParamStreamOffset = 9

	brotliDecoderParamDisableRingBufferReallocation = 0
	brotliDecoderParamLargeWindow                   = 1

	brotliDecoderResultError           = 0
	brotliDecoderResultSuccess         = 1
	brotliDecoderResultNeedsMoreInput  = 2
	brotliDecoderResultNeedsMoreOutput = 3

	brotliDecoderNoError = 0
	brotliDefaultQuality = 11
	brotliDefaultWindow  = 22
	zlibBufError         = -5
)

// brotliParam is one parameter a context recorded (RecordBrotliParam), to set
// again when ResetStream re-creates the state.
type brotliParam struct {
	key   int
	value uint32
}

func errBrotliParamSetFailed() *compressionError {
	return &compressionError{"Setting parameter failed", "ERR_BROTLI_PARAM_SET_FAILED", -1}
}

func recordBrotliParam(params []brotliParam, key int, value uint32) []brotliParam {
	for i := range params {
		if params[i].key == key {
			params[i].value = value
			return params
		}
	}
	return append(params, brotliParam{key, value})
}

type brotliEncoderContext struct {
	params  []brotliParam
	quality int
	lgwin   int
	writer  *brotli.Writer
	// pending is the output the encoder wrote that the output space of the
	// writes so far had no room for.
	pending  bytes.Buffer
	finished bool
	in       []byte
	out      []byte
	flush    int
	ok       bool // last_result_
}

func newBrotliEncoderContext() *brotliEncoderContext {
	return &brotliEncoderContext{ok: true}
}

// init is BrotliEncoderContext::Init: a new encoder state.
func (c *brotliEncoderContext) init(dictionary []byte) *compressionError {
	c.params = nil
	c.quality = brotliDefaultQuality
	c.lgwin = brotliDefaultWindow
	c.writer = nil
	c.pending.Reset()
	c.finished = false
	c.ok = true
	if len(dictionary) != 0 {
		return &compressionError{"Failed to prepare brotli dictionary", "ERR_ZLIB_DICTIONARY_LOAD_FAILED", -1}
	}
	return nil
}

// setParam is BrotliEncoderContext::SetParams: BrotliEncoderSetParameter
// accepts the parameters it knows, before encoding starts.
func (c *brotliEncoderContext) setParam(key int, value uint32) *compressionError {
	if key < brotliParamMode || key > brotliParamStreamOffset || c.writer != nil {
		return errBrotliParamSetFailed()
	}
	switch key {
	case brotliParamQuality:
		c.quality = int(value)
	case brotliParamLGWin:
		c.lgwin = int(value)
	}
	c.params = recordBrotliParam(c.params, key, value)
	return nil
}

func (c *brotliEncoderContext) setBuffers(in, out []byte) { c.in, c.out = in, out }
func (c *brotliEncoderContext) setFlush(flush int)        { c.flush = flush }
func (c *brotliEncoderContext) remaining() (in, out []byte) {
	return c.in, c.out
}

// work is BrotliEncoderContext::DoThreadPoolWork: BrotliEncoderCompressStream
// with the write's operation.
func (c *brotliEncoderContext) work() {
	if c.writer == nil {
		// BrotliEncoderCompressStream applies the parameters on its first
		// call, clamping quality and window size to their ranges.
		c.writer = brotli.NewWriterOptions(&c.pending, brotli.WriterOptions{
			Quality: min(max(c.quality, 0), 11),
			LGWin:   min(max(c.lgwin, 10), 24),
		})
	}
	c.ok = c.encode()
	n := copy(c.out, c.pending.Next(len(c.out)))
	c.out = c.out[n:]
}

func (c *brotliEncoderContext) encode() bool {
	if c.flush == brotliOperationEmitMetadata {
		return false
	}
	if len(c.in) != 0 {
		if c.finished {
			return false
		}
		if _, err := c.writer.Write(c.in); err != nil {
			return false
		}
		c.in = c.in[len(c.in):]
	}
	switch c.flush {
	case brotliOperationFlush:
		if !c.finished {
			return c.writer.Flush() == nil
		}
	case brotliOperationFinish:
		if !c.finished {
			c.finished = true
			return c.writer.Close() == nil
		}
	}
	return true
}

func (c *brotliEncoderContext) errorInfo() *compressionError {
	if !c.ok {
		return &compressionError{"Compression failed", "ERR_BROTLI_COMPRESSION_FAILED", -1}
	}
	return nil
}

// resetStream is BrotliEncoderContext::ResetStream: Init again with the
// dictionary and the parameters set before.
func (c *brotliEncoderContext) resetStream() *compressionError {
	params := c.params
	if err := c.init(nil); err != nil {
		return err
	}
	for _, p := range params {
		if err := c.setParam(p.key, p.value); err != nil {
			return err
		}
	}
	return nil
}

func (c *brotliEncoderContext) close() {
	c.writer = nil
	c.pending = bytes.Buffer{}
	c.params = nil
}

// brotliPushSource gives the decoder the input of the write running.
type brotliPushSource struct {
	in *[]byte
}

func (s brotliPushSource) Read(p []byte) (int, error) {
	if len(*s.in) == 0 {
		// The decoder tells a finished stream from one that needs more input
		// by io.EOF: it returns io.EOF in the first case and
		// io.ErrUnexpectedEOF in the second, its state unchanged.
		return 0, io.EOF
	}
	n := copy(p, *s.in)
	*s.in = (*s.in)[n:]
	return n, nil
}

type brotliDecoderContext struct {
	params      []brotliParam
	largeWindow bool
	reader      *brotli.Reader
	in          []byte
	out         []byte
	flush       int
	lastResult  int
	errorCode   int
	errorString string
}

func newBrotliDecoderContext() *brotliDecoderContext {
	return &brotliDecoderContext{lastResult: brotliDecoderResultNeedsMoreInput}
}

// init is BrotliDecoderContext::Init: a new decoder state.
func (c *brotliDecoderContext) init(dictionary []byte) *compressionError {
	c.params = nil
	c.largeWindow = false
	c.reader = nil
	c.lastResult = brotliDecoderResultNeedsMoreInput
	c.errorCode = brotliDecoderNoError
	c.errorString = ""
	if len(dictionary) != 0 {
		return &compressionError{"Failed to attach brotli dictionary", "ERR_ZLIB_DICTIONARY_LOAD_FAILED", -1}
	}
	return nil
}

// setParam is BrotliDecoderContext::SetParams (BrotliDecoderSetParameter).
func (c *brotliDecoderContext) setParam(key int, value uint32) *compressionError {
	if c.reader != nil {
		return errBrotliParamSetFailed()
	}
	switch key {
	case brotliDecoderParamDisableRingBufferReallocation:
	case brotliDecoderParamLargeWindow:
		c.largeWindow = value != 0
	default:
		return errBrotliParamSetFailed()
	}
	c.params = recordBrotliParam(c.params, key, value)
	return nil
}

func (c *brotliDecoderContext) setBuffers(in, out []byte) { c.in, c.out = in, out }
func (c *brotliDecoderContext) setFlush(flush int)        { c.flush = flush }
func (c *brotliDecoderContext) remaining() (in, out []byte) {
	return c.in, c.out
}

// work is BrotliDecoderContext::DoThreadPoolWork:
// BrotliDecoderDecompressStream, which decodes until the input is used up,
// the output space is full or the stream ends.
func (c *brotliDecoderContext) work() {
	if c.reader == nil {
		c.reader = brotli.NewReaderOptions(brotliPushSource{&c.in}, brotli.ReaderOptions{LargeWindow: c.largeWindow})
	}
	if c.lastResult == brotliDecoderResultError {
		return
	}
	for {
		if len(c.out) == 0 {
			c.lastResult = brotliDecoderResultNeedsMoreOutput
			return
		}
		n, err := c.reader.Read(c.out)
		c.out = c.out[n:]
		switch {
		case err == nil:
			if n == 0 {
				c.lastResult = brotliDecoderResultNeedsMoreInput
				return
			}
		case err == io.EOF:
			c.lastResult = brotliDecoderResultSuccess
			return
		case errors.Is(err, io.ErrUnexpectedEOF):
			c.lastResult = brotliDecoderResultNeedsMoreInput
			return
		case err.Error() == "brotli: excessive input":
			c.lastResult = brotliDecoderResultSuccess
			return
		default:
			c.lastResult = brotliDecoderResultError
			c.errorCode, c.errorString = brotliDecoderError(err)
			return
		}
	}
}

// brotliDecoderErrors maps the names the Go decoder's errors carry to the
// codes of BrotliDecoderErrorCode and the names BrotliDecoderErrorString
// gives them.
var brotliDecoderErrors = map[string]struct {
	code int
	name string
}{
	"EXUBERANT_NIBBLE":        {-1, "_ERROR_FORMAT_EXUBERANT_NIBBLE"},
	"RESERVED":                {-2, "_ERROR_FORMAT_RESERVED"},
	"EXUBERANT_META_NIBBLE":   {-3, "_ERROR_FORMAT_EXUBERANT_META_NIBBLE"},
	"SIMPLE_HUFFMAN_ALPHABET": {-4, "_ERROR_FORMAT_SIMPLE_HUFFMAN_ALPHABET"},
	"SIMPLE_HUFFMAN_SAME":     {-5, "_ERROR_FORMAT_SIMPLE_HUFFMAN_SAME"},
	"CL_SPACE":                {-6, "_ERROR_FORMAT_CL_SPACE"},
	"HUFFMAN_SPACE":           {-7, "_ERROR_FORMAT_HUFFMAN_SPACE"},
	"CONTEXT_MAP_REPEAT":      {-8, "_ERROR_FORMAT_CONTEXT_MAP_REPEAT"},
	"BLOCK_LENGTH_1":          {-9, "_ERROR_FORMAT_BLOCK_LENGTH_1"},
	"BLOCK_LENGTH_2":          {-10, "_ERROR_FORMAT_BLOCK_LENGTH_2"},
	"TRANSFORM":               {-11, "_ERROR_FORMAT_TRANSFORM"},
	"DICTIONARY":              {-12, "_ERROR_FORMAT_DICTIONARY"},
	"WINDOW_BITS":             {-13, "_ERROR_FORMAT_WINDOW_BITS"},
	"PADDING_1":               {-14, "_ERROR_FORMAT_PADDING_1"},
	"PADDING_2":               {-15, "_ERROR_FORMAT_PADDING_2"},
	"DISTANCE":                {-16, "_ERROR_FORMAT_DISTANCE"},
	"BLOCK_SWITCH":            {-17, "_ERROR_FORMAT_BLOCK_SWITCH"},
	"DICTIONARY_NOT_SET":      {-19, "_ERROR_DICTIONARY_NOT_SET"},
	"INVALID_ARGUMENTS":       {-20, "_ERROR_INVALID_ARGUMENTS"},
	"CONTEXT_MODES":           {-21, "_ERROR_ALLOC_CONTEXT_MODES"},
	"TREE_GROUPS":             {-22, "_ERROR_ALLOC_TREE_GROUPS"},
	"CONTEXT_MAP":             {-25, "_ERROR_ALLOC_CONTEXT_MAP"},
	"RING_BUFFER_1":           {-26, "_ERROR_ALLOC_RING_BUFFER_1"},
	"RING_BUFFER_2":           {-27, "_ERROR_ALLOC_RING_BUFFER_2"},
	"BLOCK_TYPE_TREES":        {-30, "_ERROR_ALLOC_BLOCK_TYPE_TREES"},
	"UNREACHABLE":             {-31, "_ERROR_UNREACHABLE"},
}

// brotliDecoderError returns the error code and the error string Node reports
// ("ERR_" + BrotliDecoderErrorString) for an error of the Go decoder.
func brotliDecoderError(err error) (int, string) {
	name := strings.TrimPrefix(err.Error(), "brotli: ")
	if e, ok := brotliDecoderErrors[name]; ok {
		return e.code, "ERR_" + e.name
	}
	return -31, "ERR__ERROR_UNREACHABLE"
}

func (c *brotliDecoderContext) errorInfo() *compressionError {
	if c.lastResult == brotliDecoderResultError {
		return &compressionError{"Decompression failed", c.errorString, c.errorCode}
	}
	if c.flush == brotliOperationFinish && c.lastResult == brotliDecoderResultNeedsMoreInput {
		// Match zlib's behaviour, as brotli doesn't have its own code for
		// this.
		return &compressionError{"unexpected end of file", "Z_BUF_ERROR", zlibBufError}
	}
	return nil
}

// resetStream is BrotliDecoderContext::ResetStream.
func (c *brotliDecoderContext) resetStream() *compressionError {
	params := c.params
	if err := c.init(nil); err != nil {
		return err
	}
	for _, p := range params {
		if err := c.setParam(p.key, p.value); err != nil {
			return err
		}
	}
	return nil
}

func (c *brotliDecoderContext) close() {
	c.reader = nil
	c.params = nil
}

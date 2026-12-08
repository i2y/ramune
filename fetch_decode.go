package ramune

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/i2y/ramune/internal/zlib"
)

// fetchMaxContentCodings is undici's maxContentEncodings: fetch fails for a
// response whose Content-Encoding names more codings.
const fetchMaxContentCodings = 5

// fetchAcceptEncoding is the Accept-Encoding fetch sends when the script set
// none: the codings fetch decodes, in undici's order. undici also offers zstd
// over https; Ramune has no zstd decoder, so it does not.
func fetchAcceptEncoding(scheme string) string {
	if scheme == "https" {
		return "br, gzip, deflate"
	}
	return "gzip, deflate"
}

// fetchBodyDecoders returns the codings fetch removes from a response's
// body, in the order it removes them, as undici's onResponseStart chooses its
// decoders: none for a HEAD request, a status with a null body or no
// Content-Encoding; otherwise the field's codings, lowercased and trimmed,
// last first. A coding fetch cannot remove leaves the body as it arrived (the
// fetch standard's handle content codings); zstd is one, since Ramune has no
// zstd decoder, where undici decodes it. More than fetchMaxContentCodings
// codings is an error. https://fetch.spec.whatwg.org/#handle-content-codings
func fetchBodyDecoders(method string, status int, header http.Header) ([]string, error) {
	if method == http.MethodHead || method == http.MethodConnect {
		return nil, nil
	}
	switch status {
	case 101, 204, 205, 304:
		return nil, nil
	}
	value := strings.Join(header.Values("Content-Encoding"), ", ")
	if value == "" {
		return nil, nil
	}
	codings := strings.Split(strings.ToLower(value), ",")
	if len(codings) > fetchMaxContentCodings {
		return nil, fmt.Errorf("too many content-encodings in response: %d, maximum allowed is %d", len(codings), fetchMaxContentCodings)
	}
	decoders := make([]string, 0, len(codings))
	for i := len(codings) - 1; i >= 0; i-- {
		switch coding := strings.TrimSpace(codings[i]); coding {
		case "gzip", "x-gzip", "deflate", "br":
			decoders = append(decoders, coding)
		default:
			return nil, nil
		}
	}
	return decoders, nil
}

// fetchCodingSupported reports whether fetch removes coding from a body, for
// the content encoding of response body info.
func fetchCodingSupported(coding string) bool {
	switch coding {
	case "gzip", "x-gzip", "deflate", "br":
		return true
	}
	return false
}

// decodeFetchBody wraps body in a reader for each of decoders, the first
// innermost.
func decodeFetchBody(body io.Reader, decoders []string) io.Reader {
	for _, coding := range decoders {
		body = &fetchDecoder{source: body, coding: coding}
	}
	return body
}

// fetchDecoderContext is what fetchDecoder needs of zlibContext and
// brotliDecoderContext, the ports of node_zlib.cc's contexts.
type fetchDecoderContext interface {
	setBuffers(in, out []byte)
	setFlush(flush int)
	work()
	errorInfo() *compressionError
	remaining() (in, out []byte)
}

// fetchDecoderChunkSize is zlib.js's default chunkSize (Z_DEFAULT_CHUNK).
const fetchDecoderChunkSize = 16 * 1024

// fetchDecoder removes one content coding from a response body as the
// stream undici creates for it does: zlib.createGunzip for gzip and x-gzip,
// its InflateStream for deflate (zlib.createInflate when the first byte's
// low nibble is 8, a zlib header, and zlib.createInflateRaw otherwise), and
// zlib.createBrotliDecompress for br. undici gives each Z_SYNC_FLUSH (for
// brotli BROTLI_OPERATION_FLUSH) as both flush and finishFlush, so a body
// that ends early yields what it decoded without an error. Input left after
// the compressed data ends is ignored, as zlib.js's processCallback ends
// the stream then; a gzip body may hold further members first, and bytes
// after a member that are neither another member nor zeros are an error,
// as for zlib.gunzip.
type fetchDecoder struct {
	source  io.Reader
	coding  string
	context fetchDecoderContext // made with the first input (for deflate, the first byte)
	flush   int
	readBuf []byte
	outBuf  []byte
	pending []byte // decoded bytes not read yet
	ended   bool   // the compressed data ended: further input is ignored
	eof     bool   // the source ended and the final flush ran
	err     error
}

func (d *fetchDecoder) Read(p []byte) (int, error) {
	for len(d.pending) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		if d.eof {
			return 0, io.EOF
		}
		if d.readBuf == nil {
			d.readBuf = make([]byte, fetchDecoderChunkSize)
		}
		n, err := d.source.Read(d.readBuf)
		if n > 0 {
			d.write(d.readBuf[:n])
		}
		if err == io.EOF {
			// zlib.js's _flush: an empty chunk with the finish flush.
			if d.err == nil && d.context != nil {
				d.write(nil)
			}
			d.eof = true
		} else if err != nil && d.err == nil {
			d.err = err
		}
	}
	n := copy(p, d.pending)
	d.pending = d.pending[n:]
	return n, nil
}

// write is zlib.js's processChunk with processCallback for one chunk: the
// context decodes into a fresh chunk-sized buffer until it leaves output
// space unused.
func (d *fetchDecoder) write(in []byte) {
	if d.ended || d.err != nil {
		return
	}
	if d.context == nil {
		if len(in) == 0 {
			return
		}
		d.context = d.newContext(in[0])
		d.outBuf = make([]byte, fetchDecoderChunkSize)
	}
	for {
		out := d.outBuf
		d.context.setBuffers(in, out)
		d.context.setFlush(d.flush)
		d.context.work()
		if e := d.context.errorInfo(); e != nil {
			d.err = &fetchCodingError{e}
			return
		}
		inAfter, outAfter := d.context.remaining()
		if have := len(out) - len(outAfter); have > 0 {
			d.pending = append(d.pending, out[:have]...)
		}
		if len(outAfter) == 0 {
			// The output space ran out: the context has more to give.
			in = inAfter
			continue
		}
		if len(inAfter) > 0 {
			// Output space is left and input is not: the compressed data
			// ended.
			d.ended = true
		}
		return
	}
}

// newContext makes the context for d.coding; first is the body's first byte.
func (d *fetchDecoder) newContext(first byte) fetchDecoderContext {
	if d.coding == "br" {
		c := newBrotliDecoderContext()
		c.init(nil)
		d.flush = brotliOperationFlush
		return c
	}
	mode := zlibModeGunzip
	if d.coding == "deflate" {
		mode = zlibModeInflateRaw
		if first&0x0f == 8 {
			mode = zlibModeInflate
		}
	}
	// zlib.js's defaults: window bits, level, memory level and strategy.
	c := newZlibContext(mode)
	c.init(zlib.DefaultCompression, 15, 8, zlib.DefaultStrategy, false, nil)
	d.flush = zlib.SyncFlush
	return c
}

// fetchCodingError is a decoder's error: the zlib error undici's decoder
// stream emits, which becomes the cause of the TypeError the body errors
// with.
type fetchCodingError struct {
	e *compressionError
}

func (e *fetchCodingError) Error() string { return e.e.message }

// streamErrorCode gives the stream bridge the error's code and errno.
func (e *fetchCodingError) streamErrorCode() (string, int) { return e.e.code, e.e.errno }

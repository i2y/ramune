package ramune

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"io"
	"sync"

	"github.com/andybalholm/brotli"
)

// CompressionStream and DecompressionStream, as the WHATWG Compression
// Standard defines them. Each stream object keeps a TransformStream whose
// transformer hands the chunks to a Go compression or decompression context;
// JavaScript refers to a context by id.

// compressionManager holds a Runtime's compression and decompression
// contexts until their stream ends, fails or is canceled, or the Runtime
// closes.
type compressionManager struct {
	mu       sync.Mutex
	nextID   int
	encoders map[int]*encoder
	decoders map[int]*decoder
}

// installCompressionStreams defines CompressionStream and DecompressionStream.
// Must be called with rt.mu held, after installWebStreams.
func (r *Runtime) installCompressionStreams() error {
	m := &compressionManager{encoders: map[int]*encoder{}, decoders: map[int]*decoder{}}
	r.compressionMgr = m
	for _, f := range []struct {
		name string
		fn   func([]any) (any, error)
	}{
		{"__go_compress_create", m.createEncoder},
		{"__go_compress_write", m.writeEncoder},
		{"__go_compress_finish", m.finishEncoder},
		{"__go_decompress_create", m.createDecoder},
		{"__go_decompress_write", m.writeDecoder},
		{"__go_decompress_finish", m.finishDecoder},
		{"__go_decompress_error", m.decoderError},
		{"__go_compression_abort", m.abort},
	} {
		if err := r.registerFuncLocked(f.name, f.fn); err != nil {
			return err
		}
	}
	return r.execLocked(compressionJSSource)
}

// closeAll stops every context, which ends the decoders' goroutines.
func (m *compressionManager) closeAll() {
	m.mu.Lock()
	decoders := m.decoders
	m.encoders, m.decoders = map[int]*encoder{}, map[int]*decoder{}
	m.mu.Unlock()
	for _, d := range decoders {
		d.stop()
	}
}

func contextArgs(args []any, name string) (int, []byte, error) {
	if len(args) < 1 {
		return 0, nil, fmt.Errorf("%s: context id required", name)
	}
	id, ok := args[0].(float64)
	if !ok {
		return 0, nil, fmt.Errorf("%s: context id must be a number", name)
	}
	var data []byte
	if len(args) > 1 {
		if data, ok = args[1].([]byte); !ok {
			return 0, nil, fmt.Errorf("%s: chunk must be a BufferSource", name)
		}
	}
	return int(id), data, nil
}

func formatArg(args []any, name string) (string, error) {
	if len(args) < 1 {
		return "", fmt.Errorf("%s: format required", name)
	}
	format, _ := args[0].(string)
	return format, nil
}

func (m *compressionManager) register(add func(id int)) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	add(m.nextID)
	return m.nextID
}

func (m *compressionManager) encoder(id int, release bool) (*encoder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.encoders[id]
	if !ok {
		return nil, fmt.Errorf("no compression context %d", id)
	}
	if release {
		delete(m.encoders, id)
	}
	return e, nil
}

func (m *compressionManager) decoder(id int) (*decoder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.decoders[id]
	if !ok {
		return nil, fmt.Errorf("no decompression context %d", id)
	}
	return d, nil
}

// __go_compress_create(format) -> id
func (m *compressionManager) createEncoder(args []any) (any, error) {
	format, err := formatArg(args, "__go_compress_create")
	if err != nil {
		return nil, err
	}
	e, err := newEncoder(format)
	if err != nil {
		return nil, err
	}
	return float64(m.register(func(id int) { m.encoders[id] = e })), nil
}

// __go_compress_write(id, chunk) -> the compressed output so far
func (m *compressionManager) writeEncoder(args []any) (any, error) {
	id, data, err := contextArgs(args, "__go_compress_write")
	if err != nil {
		return nil, err
	}
	e, err := m.encoder(id, false)
	if err != nil {
		return nil, err
	}
	return e.write(data)
}

// __go_compress_finish(id) -> the rest of the compressed output
func (m *compressionManager) finishEncoder(args []any) (any, error) {
	id, _, err := contextArgs(args, "__go_compress_finish")
	if err != nil {
		return nil, err
	}
	e, err := m.encoder(id, true)
	if err != nil {
		return nil, err
	}
	return e.finish()
}

// __go_decompress_create(format) -> id
func (m *compressionManager) createDecoder(args []any) (any, error) {
	format, err := formatArg(args, "__go_decompress_create")
	if err != nil {
		return nil, err
	}
	d, err := newDecoder(format)
	if err != nil {
		return nil, err
	}
	return float64(m.register(func(id int) { m.decoders[id] = d })), nil
}

// __go_decompress_write(id, chunk) -> the decompressed output so far. When
// the input turns out to be invalid, the output decompressed before the error
// is returned and __go_decompress_error reports the error.
func (m *compressionManager) writeDecoder(args []any) (any, error) {
	id, data, err := contextArgs(args, "__go_decompress_write")
	if err != nil {
		return nil, err
	}
	d, err := m.decoder(id)
	if err != nil {
		return nil, err
	}
	return d.write(data), nil
}

// __go_decompress_finish(id) -> the rest of the decompressed output, after
// the end of the input; __go_decompress_error reports whether the input ended
// with the compressed stream.
func (m *compressionManager) finishDecoder(args []any) (any, error) {
	id, _, err := contextArgs(args, "__go_decompress_finish")
	if err != nil {
		return nil, err
	}
	d, err := m.decoder(id)
	if err != nil {
		return nil, err
	}
	return d.finish(), nil
}

// __go_decompress_error(id) -> why the input is invalid, or "". A context
// that failed or finished is released.
func (m *compressionManager) decoderError(args []any) (any, error) {
	id, _, err := contextArgs(args, "__go_decompress_error")
	if err != nil {
		return nil, err
	}
	d, err := m.decoder(id)
	if err != nil {
		return nil, err
	}
	msg := d.failure()
	if msg != "" || d.finished {
		m.mu.Lock()
		delete(m.decoders, id)
		m.mu.Unlock()
	}
	return msg, nil
}

// __go_compression_abort(id) releases a context whose stream failed or was
// canceled. Releasing one that is gone already is not an error.
func (m *compressionManager) abort(args []any) (any, error) {
	id, _, err := contextArgs(args, "__go_compression_abort")
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	d := m.decoders[id]
	delete(m.encoders, id)
	delete(m.decoders, id)
	m.mu.Unlock()
	if d != nil {
		d.stop()
	}
	return nil, nil
}

// encoder compresses the chunks of a CompressionStream. It flushes after each
// chunk, so the compressed stream keeps up with its input.
type encoder struct {
	out bytes.Buffer
	w   interface {
		io.WriteCloser
		Flush() error
	}
}

func newEncoder(format string) (*encoder, error) {
	e := &encoder{}
	switch format {
	case "deflate":
		e.w = zlib.NewWriter(&e.out)
	case "deflate-raw":
		w, err := flate.NewWriter(&e.out, flate.DefaultCompression)
		if err != nil {
			return nil, err
		}
		e.w = w
	case "gzip":
		e.w = gzip.NewWriter(&e.out)
	case "brotli":
		e.w = brotli.NewWriter(&e.out)
	default:
		return nil, fmt.Errorf("unsupported compression format %q", format)
	}
	return e, nil
}

func (e *encoder) write(p []byte) ([]byte, error) {
	if len(p) == 0 {
		return []byte{}, nil
	}
	if _, err := e.w.Write(p); err != nil {
		return nil, err
	}
	if err := e.w.Flush(); err != nil {
		return nil, err
	}
	return takeBuffer(&e.out), nil
}

func (e *encoder) finish() ([]byte, error) {
	if err := e.w.Close(); err != nil {
		return nil, err
	}
	return takeBuffer(&e.out), nil
}

func takeBuffer(b *bytes.Buffer) []byte {
	out := append([]byte{}, b.Bytes()...)
	b.Reset()
	return out
}

// decoder decompresses input that arrives a chunk at a time. Go's
// decompressors pull their input, so each runs on a goroutine of its own and
// reads the chunks that write hands over; write then waits until the
// decompressor has used up the chunk or stopped. The two never run at the
// same time: the goroutine only works between receiving a chunk and
// signaling consumed or closing stopped.
type decoder struct {
	format   string
	chunks   chan []byte   // the input
	consumed chan struct{} // the decompressor has used up the last chunk
	end      chan struct{} // closed when the input ends or the context is released
	endOnce  sync.Once
	stopped  chan struct{} // closed when the decompressor's goroutine returns
	finished bool          // the input ended (engine goroutine only)

	// Written by the goroutine before it signals consumed or closes stopped,
	// read by write and finish after that.
	out bytes.Buffer
	err error // why the input is invalid, once stopped
}

func newDecoder(format string) (*decoder, error) {
	switch format {
	case "deflate", "deflate-raw", "gzip", "brotli":
	default:
		return nil, fmt.Errorf("unsupported compression format %q", format)
	}
	d := &decoder{
		format:   format,
		chunks:   make(chan []byte),
		consumed: make(chan struct{}),
		end:      make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	go d.run()
	return d, nil
}

func (d *decoder) run() {
	defer close(d.stopped)
	in := &chunkReader{d: d}
	d.err = d.decompress(in)
	if d.err == nil && len(in.buf) > 0 {
		d.err = d.trailingError()
	}
}

func (d *decoder) decompress(in *chunkReader) error {
	var r io.Reader
	switch d.format {
	case "deflate":
		zr, err := zlib.NewReader(in)
		if err != nil {
			return d.inputError(err)
		}
		r = zr
	case "deflate-raw":
		r = flate.NewReader(in)
	case "gzip":
		gr, err := gzip.NewReader(in)
		if err != nil {
			return d.inputError(err)
		}
		// The stream ends with its first member; what follows is an error,
		// as it is in browsers.
		gr.Multistream(false)
		r = gr
	case "brotli":
		r = brotli.NewReader(in)
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		d.out.Write(buf[:n])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return d.inputError(err)
		}
	}
}

func (d *decoder) inputError(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("the input ended before the end of the %s stream", d.format)
	}
	return fmt.Errorf("invalid %s stream: %w", d.format, err)
}

func (d *decoder) trailingError() error {
	return fmt.Errorf("the input continues after the end of the %s stream", d.format)
}

// write decompresses chunk and returns the output so far.
func (d *decoder) write(chunk []byte) []byte {
	select {
	case <-d.stopped:
		// The compressed stream ended (or failed) before this chunk.
		if len(chunk) > 0 && d.err == nil {
			d.err = d.trailingError()
		}
		return takeBuffer(&d.out)
	default:
	}
	if len(chunk) == 0 {
		return []byte{}
	}
	select {
	case d.chunks <- chunk:
		select {
		case <-d.consumed:
		case <-d.stopped:
		}
	case <-d.stopped:
	}
	return takeBuffer(&d.out)
}

// finish ends the input and returns the rest of the output.
func (d *decoder) finish() []byte {
	d.finished = true
	d.stop()
	return takeBuffer(&d.out)
}

// stop ends the input and waits for the decompressor's goroutine to return.
// Runtime.Close may call it while the engine goroutine is in write.
func (d *decoder) stop() {
	d.endOnce.Do(func() { close(d.end) })
	<-d.stopped
}

func (d *decoder) failure() string {
	select {
	case <-d.stopped:
		if d.err != nil {
			return d.err.Error()
		}
	default:
	}
	return ""
}

// chunkReader gives a decompressor the chunks handed to its decoder. It is an
// io.ByteReader, so the gzip, zlib and flate readers read from it directly,
// no further than the compressed stream goes; input still in buf when the
// stream ends follows the stream.
type chunkReader struct {
	d    *decoder
	buf  []byte
	owed bool // write waits to hear that buf was used up
}

func (c *chunkReader) next() bool {
	for len(c.buf) == 0 {
		if c.owed {
			c.owed = false
			select {
			case c.d.consumed <- struct{}{}:
			case <-c.d.end:
				return false
			}
		}
		select {
		case chunk := <-c.d.chunks:
			c.buf, c.owed = chunk, true
		case <-c.d.end:
			return false
		}
	}
	return true
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !c.next() {
		return 0, io.EOF
	}
	n := copy(p, c.buf)
	c.buf = c.buf[n:]
	return n, nil
}

func (c *chunkReader) ReadByte() (byte, error) {
	if !c.next() {
		return 0, io.EOF
	}
	b := c.buf[0]
	c.buf = c.buf[1:]
	return b, nil
}

const compressionJSSource = `(function() {
'use strict';
var formats = ['deflate', 'deflate-raw', 'gzip', 'brotli'];
var arrayBufferByteLength = Object.getOwnPropertyDescriptor(ArrayBuffer.prototype, 'byteLength').get;
var typedArrayBuffer = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), 'buffer').get;
var dataViewBuffer = Object.getOwnPropertyDescriptor(DataView.prototype, 'buffer').get;

function toFormat(value, interfaceName) {
	if (typeof value === 'symbol') {
		throw new TypeError("Failed to construct '" + interfaceName + "': Cannot convert a Symbol value to a string");
	}
	var format = String(value);
	if (formats.indexOf(format) < 0) {
		throw new TypeError("Failed to construct '" + interfaceName + "': The provided value '" + format + "' is not a valid enum value of type CompressionFormat.");
	}
	return format;
}

// The ArrayBuffer.prototype.byteLength getter accepts the ArrayBuffers, and
// on JavaScriptCore NodeCompat's SharedArrayBuffers (sharedbuf_jsc.go),
// which isSharedArrayBuffer (webmessaging.go) tells apart.
var webInternal = globalThis.__ramuneWebInternal;
var isSharedArrayBuffer = webInternal && typeof webInternal.isSharedArrayBuffer === 'function' ?
	webInternal.isSharedArrayBuffer : function() { return false; };
function isArrayBuffer(value) {
	try {
		arrayBufferByteLength.call(value);
	} catch (e) {
		return false;
	}
	return !isSharedArrayBuffer(value);
}

// A chunk must be a BufferSource: an ArrayBuffer, or a view on one, but not
// on a SharedArrayBuffer.
function checkChunk(chunk) {
	if (chunk !== null && typeof chunk === 'object') {
		if (ArrayBuffer.isView(chunk)) {
			var buffer;
			try {
				buffer = typedArrayBuffer.call(chunk);
			} catch (e) {
				buffer = dataViewBuffer.call(chunk);
			}
			if (isArrayBuffer(buffer)) return;
		} else if (isArrayBuffer(chunk)) {
			return;
		}
	}
	throw new TypeError('The chunk must be an ArrayBuffer or a view on one that is not shared');
}

function compressingTransformer(id) {
	return {
		transform: function(chunk, controller) {
			try {
				checkChunk(chunk);
				var out = __go_compress_write(id, chunk);
			} catch (e) {
				__go_compression_abort(id);
				throw e;
			}
			if (out.length > 0) controller.enqueue(out);
		},
		flush: function(controller) {
			var out = __go_compress_finish(id);
			if (out.length > 0) controller.enqueue(out);
		},
		cancel: function() {
			__go_compression_abort(id);
		}
	};
}

function decompressingTransformer(id) {
	function deliver(out, controller) {
		if (out.length > 0) controller.enqueue(out);
		var error = __go_decompress_error(id);
		if (error !== '') throw new TypeError(error);
	}
	return {
		transform: function(chunk, controller) {
			try {
				checkChunk(chunk);
			} catch (e) {
				__go_compression_abort(id);
				throw e;
			}
			deliver(__go_decompress_write(id, chunk), controller);
		},
		flush: function(controller) {
			deliver(__go_decompress_finish(id), controller);
		},
		cancel: function() {
			__go_compression_abort(id);
		}
	};
}

function defineInterface(cls, name) {
	['readable', 'writable'].forEach(function(attribute) {
		var getter = Object.getOwnPropertyDescriptor(cls.prototype, attribute).get;
		Object.defineProperty(cls.prototype, attribute, { get: getter, enumerable: true, configurable: true });
	});
	Object.defineProperty(cls.prototype, Symbol.toStringTag, { value: name, configurable: true });
	Object.defineProperty(globalThis, name, { value: cls, writable: true, enumerable: false, configurable: true });
}

// Node's util.inspect of the two classes (lib/internal/webstreams/
// compression.js), through the Web Streams' customInspect.
var customInspectSymbol = Symbol.for('nodejs.util.inspect.custom');
var customInspect = webInternal.streams.customInspect;

class CompressionStream {
	#transform;
	constructor(format) {
		if (arguments.length < 1) {
			throw new TypeError("Failed to construct 'CompressionStream': 1 argument required, but only 0 present.");
		}
		format = toFormat(format, 'CompressionStream');
		this.#transform = new TransformStream(compressingTransformer(__go_compress_create(format)));
	}
	get readable() {
		return this.#transform.readable;
	}
	get writable() {
		return this.#transform.writable;
	}
	[customInspectSymbol](depth, options) {
		return customInspect(depth, options, 'CompressionStream', {
			readable: this.#transform.readable,
			writable: this.#transform.writable,
		});
	}
}

class DecompressionStream {
	#transform;
	constructor(format) {
		if (arguments.length < 1) {
			throw new TypeError("Failed to construct 'DecompressionStream': 1 argument required, but only 0 present.");
		}
		format = toFormat(format, 'DecompressionStream');
		this.#transform = new TransformStream(decompressingTransformer(__go_decompress_create(format)));
	}
	get readable() {
		return this.#transform.readable;
	}
	get writable() {
		return this.#transform.writable;
	}
	[customInspectSymbol](depth, options) {
		return customInspect(depth, options, 'DecompressionStream', {
			readable: this.#transform.readable,
			writable: this.#transform.writable,
		});
	}
}

defineInterface(CompressionStream, 'CompressionStream');
defineInterface(DecompressionStream, 'DecompressionStream');
})();
`

package ramune

import (
	"hash/crc32"
	"sync"
)

// Node's zlib binding (src/node_zlib.cc) has two halves. Its handle classes
// (Zlib, BrotliEncoder, BrotliDecoder, ZstdCompress, ZstdDecompress) and
// their write state are JavaScript in nodebinding/zlib.js. The compression
// contexts those handles drive (ZlibContext, BrotliEncoderContext, ...) are
// here, and a handle reaches its context by id. The result of every write
// reaches the binding through the write-result function it registers
// (onWrite): during the call for a synchronous write, and from the event
// loop for an asynchronous one, which runs on a goroutine as Node's runs on
// the thread pool.

// The modes of node_zlib.cc's node_zlib_mode, the values of zlib.constants'
// DEFLATE ... ZSTD_DECOMPRESS.
const (
	zlibModeNone = iota
	zlibModeDeflate
	zlibModeInflate
	zlibModeGzip
	zlibModeGunzip
	zlibModeDeflateRaw
	zlibModeInflateRaw
	zlibModeUnzip
	zlibModeBrotliDecode
	zlibModeBrotliEncode
	zlibModeZstdCompress
	zlibModeZstdDecompress
)

// compressionError is node_zlib.cc's CompressionError: what a handle's
// onerror(message, errno, code) receives.
type compressionError struct {
	message string
	code    string
	errno   int
}

// js is the error as the binding receives it from an initialization or
// parameter call: [message, code, errno], or null for no error.
func (e *compressionError) js() any {
	if e == nil {
		return nil
	}
	return []any{e.message, e.code, float64(e.errno)}
}

// compressionContext is what node_zlib.cc's CompressionStream template asks
// of its context type.
type compressionContext interface {
	// setBuffers gives the next write its input and its output space.
	setBuffers(in, out []byte)
	setFlush(flush int)
	// work runs the write: DoThreadPoolWork.
	work()
	// remaining returns the input not consumed and the output space not
	// used by the last write: GetAfterWriteOffsets.
	remaining() (in, out []byte)
	errorInfo() *compressionError
	resetStream() *compressionError
	close()
}

// zlibHandle is the Go half of one handle: its context, and the input its
// last write left unconsumed, which the next write of the binding's write
// loop gives again (see writeInput).
type zlibHandle struct {
	mu       sync.Mutex // held while a write runs
	ctx      compressionContext
	in       []byte
	out      []byte
	initDone bool
}

// zlibWriteResult is what a write leaves: the input it did not consume, the
// output space it did not use, the output it wrote, and its error.
type zlibWriteResult struct {
	id       int
	availIn  int
	availOut int
	output   []byte
	err      *compressionError
}

type zlibManager struct {
	r       *Runtime
	mu      sync.Mutex
	handles map[int]*zlibHandle
	nextID  int
	pending int
	done    []zlibWriteResult
	onWrite *JSFunc
}

func (m *zlibManager) handle(id int) *zlibHandle {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handles[id]
}

// writeInput is the input of a write: a write's input argument is the bytes,
// null for none, or true for the input the handle's last write left
// unconsumed. The binding passes true when a write continues where the last
// one stopped in the same buffer, as its write loop does, so that the rest of
// a large input does not cross into Go once per output chunk.
func (h *zlibHandle) writeInput(arg any) []byte {
	switch v := arg.(type) {
	case []byte:
		return v
	case bool:
		if v {
			return h.in
		}
	}
	return nil
}

// outputSpace returns n bytes of output space, reused between writes: the
// result of a write is copied into JavaScript before the next write starts.
func (h *zlibHandle) outputSpace(n int) []byte {
	if cap(h.out) < n {
		h.out = make([]byte, n)
	}
	return h.out[:n]
}

// write runs one write on the handle's context. The output is in the
// handle's output space, which the next write reuses.
func (h *zlibHandle) write(id, flush int, in []byte, outLen int) zlibWriteResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.outputSpace(outLen)
	h.ctx.setBuffers(in, out)
	h.ctx.setFlush(flush)
	h.ctx.work()
	restIn, restOut := h.ctx.remaining()
	h.in = restIn
	return zlibWriteResult{
		id:       id,
		availIn:  len(restIn),
		availOut: len(restOut),
		output:   out[:outLen-len(restOut)],
		err:      h.ctx.errorInfo(),
	}
}

// deliver gives the binding the result of a write, as
// onWrite(id, availIn, availOut, output, message, code, errno): output is a
// Uint8Array or null, and message is null when the write did not fail.
func (m *zlibManager) deliver(res zlibWriteResult) error {
	m.mu.Lock()
	onWrite := m.onWrite
	m.mu.Unlock()
	if onWrite == nil {
		return nil
	}
	var output, message, code any
	errno := 0
	if len(res.output) != 0 {
		output = res.output
	}
	if res.err != nil {
		message, code, errno = res.err.message, res.err.code, res.err.errno
	}
	_, err := onWrite.callLocked(float64(res.id), float64(res.availIn), float64(res.availOut), output, message, code, float64(errno))
	return err
}

func (m *zlibManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	done := m.done
	m.done = nil
	m.mu.Unlock()
	for _, res := range done {
		// For an asynchronous write, the binding only queues a task, which
		// runs the rest (AfterThreadPoolWork), so it does not throw.
		_ = m.deliver(res)
		m.mu.Lock()
		m.pending--
		m.mu.Unlock()
	}
}

func (m *zlibManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending > 0
}

func (m *zlibManager) Close() {
	m.mu.Lock()
	onWrite := m.onWrite
	m.onWrite = nil
	handles := m.handles
	m.handles = map[int]*zlibHandle{}
	m.mu.Unlock()
	if onWrite != nil {
		_ = onWrite.Close()
	}
	for _, h := range handles {
		h.mu.Lock()
		h.ctx.close()
		h.mu.Unlock()
	}
}

// installZlibLocked registers the natives of nodebinding/zlib.js, which
// captureStartupGlobals takes off the global object.
func (r *Runtime) installZlibLocked() error {
	m := &zlibManager{r: r, handles: map[int]*zlibHandle{}}
	r.customTickMgrs = append(r.customTickMgrs, m)

	natives := map[string]GoFunc{
		// new(mode) creates the context of a handle and returns its id.
		"new": func(args []any) (any, error) {
			mode := goFuncIntArg(args, 0)
			var ctx compressionContext
			switch mode {
			case zlibModeBrotliEncode:
				ctx = newBrotliEncoderContext()
			case zlibModeBrotliDecode:
				ctx = newBrotliDecoderContext()
			case zlibModeZstdCompress:
				ctx = newZstdCompressContext()
			case zlibModeZstdDecompress:
				ctx = newZstdDecompressContext()
			default:
				ctx = newZlibContext(mode)
			}
			m.mu.Lock()
			m.nextID++
			id := m.nextID
			m.handles[id] = &zlibHandle{ctx: ctx}
			m.mu.Unlock()
			return float64(id), nil
		},
		// initZlib(id, windowBits, level, memLevel, strategy,
		// rejectGarbageAfterEnd, dictionary) is ZlibContext::Init.
		"initZlib": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			ctx, ok := h.ctx.(*zlibContext)
			if !ok {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			ctx.init(goFuncIntArg(args, 2), goFuncIntArg(args, 1), goFuncIntArg(args, 3), goFuncIntArg(args, 4),
				goFuncBoolArg(args, 5), append([]byte(nil), goFuncBytesArg(args, 6)...))
			return nil, nil
		},
		// initBrotli(id, dictionary) is BrotliEncoderContext::Init and
		// BrotliDecoderContext::Init.
		"initBrotli": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			dictionary := append([]byte(nil), goFuncBytesArg(args, 1)...)
			switch ctx := h.ctx.(type) {
			case *brotliEncoderContext:
				return ctx.init(dictionary).js(), nil
			case *brotliDecoderContext:
				return ctx.init(dictionary).js(), nil
			}
			return nil, nil
		},
		// initZstd(id, pledgedSrcSize, dictionary, rejectGarbageAfterEnd)
		// is ZstdCompressContext::Init and ZstdDecompressContext::Init; a
		// pledgedSrcSize of -1 is ZSTD_CONTENTSIZE_UNKNOWN.
		"initZstd": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			pledged := int64(-1)
			if f, ok := goFuncArg(args, 1).(float64); ok {
				pledged = int64(f)
			}
			dictionary := append([]byte(nil), goFuncBytesArg(args, 2)...)
			switch ctx := h.ctx.(type) {
			case *zstdCompressContext:
				return ctx.init(pledged, dictionary).js(), nil
			case *zstdDecompressContext:
				return ctx.init(dictionary, goFuncBoolArg(args, 3)).js(), nil
			}
			return nil, nil
		},
		// setParam(id, key, value) is the SetParams/SetParameter of the
		// brotli and zstd contexts.
		"setParam": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			key, value := goFuncIntArg(args, 1), goFuncIntArg(args, 2)
			switch ctx := h.ctx.(type) {
			case *brotliEncoderContext:
				return ctx.setParam(key, uint32(value)).js(), nil
			case *brotliDecoderContext:
				return ctx.setParam(key, uint32(value)).js(), nil
			case *zstdCompressContext:
				return ctx.setParameter(key, int32(value)).js(), nil
			case *zstdDecompressContext:
				return ctx.setParameter(key, int32(value)).js(), nil
			}
			return nil, nil
		},
		// writeSync(id, flush, input, outLen) runs a write, whose result
		// reaches onWrite before writeSync returns; see writeInput for
		// input.
		"writeSync": func(args []any) (any, error) {
			id := goFuncIntArg(args, 0)
			h := m.handle(id)
			if h == nil {
				return nil, nil
			}
			return nil, m.deliver(h.write(id, goFuncIntArg(args, 1), h.writeInput(goFuncArg(args, 2)), goFuncIntArg(args, 3)))
		},
		// write(id, flush, input, outLen) starts a write on a goroutine; its
		// result reaches onWrite from the event loop.
		"write": func(args []any) (any, error) {
			id := goFuncIntArg(args, 0)
			h := m.handle(id)
			if h == nil {
				return nil, nil
			}
			flush, outLen := goFuncIntArg(args, 1), goFuncIntArg(args, 3)
			in := h.writeInput(goFuncArg(args, 2))
			m.mu.Lock()
			m.pending++
			m.mu.Unlock()
			go func() {
				res := h.write(id, flush, in, outLen)
				m.mu.Lock()
				m.done = append(m.done, res)
				m.mu.Unlock()
				r.Wake()
			}()
			return nil, nil
		},
		// params(id, level, strategy) is ZlibContext::SetParams.
		"params": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			ctx, ok := h.ctx.(*zlibContext)
			if !ok {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			return ctx.setParams(goFuncIntArg(args, 1), goFuncIntArg(args, 2)).js(), nil
		},
		// reset(id) is the context's ResetStream.
		"reset": func(args []any) (any, error) {
			h := m.handle(goFuncIntArg(args, 0))
			if h == nil {
				return nil, nil
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			h.in = nil
			return h.ctx.resetStream().js(), nil
		},
		// close(id) is the context's Close, and forgets the handle.
		"close": func(args []any) (any, error) {
			id := goFuncIntArg(args, 0)
			m.mu.Lock()
			h := m.handles[id]
			delete(m.handles, id)
			m.mu.Unlock()
			if h != nil {
				h.mu.Lock()
				h.ctx.close()
				h.in = nil
				h.out = nil
				h.mu.Unlock()
			}
			return nil, nil
		},
		// onWrite(fn) registers the function that receives the result of
		// every write (deliver).
		"onWrite": func(args []any) (any, error) {
			fn, _ := goFuncArg(args, 0).(*JSFunc)
			m.mu.Lock()
			old := m.onWrite
			m.onWrite = fn
			m.mu.Unlock()
			if old != nil {
				_ = old.Close()
			}
			return nil, nil
		},
		// crc32(data, value) and crc32c(data, value): data is bytes, or a
		// string whose UTF-8 encoding is summed.
		"crc32": func(args []any) (any, error) {
			return float64(crc32.Update(zlibUint32Arg(args, 1), crc32.IEEETable, zlibSequenceArg(args, 0))), nil
		},
		"crc32c": func(args []any) (any, error) {
			return float64(crc32.Update(zlibUint32Arg(args, 1), crc32cTable, zlibSequenceArg(args, 0))), nil
		},
		// versionNum() is ZLIB_VERNUM.
		"versionNum": func(args []any) (any, error) {
			return float64(zlibVerNum), nil
		},
	}
	for name, fn := range natives {
		if err := r.registerFuncLocked("__go_zlib_"+name, fn); err != nil {
			return err
		}
	}
	return nil
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

func zlibUint32Arg(args []any, i int) uint32 {
	if f, ok := goFuncArg(args, i).(float64); ok {
		return uint32(f)
	}
	return 0
}

// zlibSequenceArg is node_zlib.cc's CallOnSequence: a string's UTF-8 bytes,
// or the bytes of a view.
func zlibSequenceArg(args []any, i int) []byte {
	switch v := goFuncArg(args, i).(type) {
	case string:
		return []byte(v)
	case []byte:
		return v
	}
	return nil
}

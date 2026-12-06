package ramune

// The zstd contexts of node_zlib.cc (ZstdCompressContext and
// ZstdDecompressContext). Node drives libzstd's streaming functions
// (ZSTD_compressStream2, ZSTD_decompressStream), whose consumed-input and
// frame-boundary results its handles depend on; Ramune has no Go zstd
// implementation with those semantics, so a zstd handle fails to initialize,
// and zlib's zstd classes and functions throw ERR_ZLIB_INITIALIZATION_FAILED.

func errZstdUnsupported() *compressionError {
	return &compressionError{"zstd is not supported", "ERR_ZLIB_INITIALIZATION_FAILED", -1}
}

type zstdCompressContext struct{}

func newZstdCompressContext() *zstdCompressContext { return &zstdCompressContext{} }

func (c *zstdCompressContext) init(pledgedSrcSize int64, dictionary []byte) *compressionError {
	return errZstdUnsupported()
}

func (c *zstdCompressContext) setParameter(key int, value int32) *compressionError {
	return errZstdUnsupported()
}

func (c *zstdCompressContext) setBuffers(in, out []byte)      {}
func (c *zstdCompressContext) setFlush(flush int)             {}
func (c *zstdCompressContext) work()                          {}
func (c *zstdCompressContext) remaining() (in, out []byte)    { return nil, nil }
func (c *zstdCompressContext) errorInfo() *compressionError   { return errZstdUnsupported() }
func (c *zstdCompressContext) resetStream() *compressionError { return errZstdUnsupported() }
func (c *zstdCompressContext) close()                         {}

type zstdDecompressContext struct{}

func newZstdDecompressContext() *zstdDecompressContext { return &zstdDecompressContext{} }

func (c *zstdDecompressContext) init(dictionary []byte, rejectGarbageAfterEnd bool) *compressionError {
	return errZstdUnsupported()
}

func (c *zstdDecompressContext) setParameter(key int, value int32) *compressionError {
	return errZstdUnsupported()
}

func (c *zstdDecompressContext) setBuffers(in, out []byte)      {}
func (c *zstdDecompressContext) setFlush(flush int)             {}
func (c *zstdDecompressContext) work()                          {}
func (c *zstdDecompressContext) remaining() (in, out []byte)    { return nil, nil }
func (c *zstdDecompressContext) errorInfo() *compressionError   { return errZstdUnsupported() }
func (c *zstdDecompressContext) resetStream() *compressionError { return errZstdUnsupported() }
func (c *zstdDecompressContext) close()                         {}

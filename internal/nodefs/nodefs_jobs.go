package nodefs

import "github.com/i2y/ramune/internal/nodeconst"

// The work of node_file.cc's ReadFileJob and WriteFileJob, which read or
// write a whole file in one round trip to the thread pool for fs.readFile,
// fs.writeFile and their promise versions.

const (
	// ReadFileJob's kUnknownSizeChunk and kMaxReadChunk, and WriteFileJob's
	// kMaxWriteChunk.
	readFileJobUnknownSizeChunk = 64 * 1024
	readFileJobMaxReadChunk     = 256 * 1024 * 1024
	writeFileJobMaxWriteChunk   = 256 * 1024 * 1024

	// uv_stat_t's st_mode bits.
	modeTypeMask = 0o170000
	modeRegular  = 0o100000
)

// A ReadFileJobResult is what ReadFileJob's DoThreadPoolWork leaves for
// AfterThreadPoolWork.
type ReadFileJobResult struct {
	Data      []byte // the file, when Code is 0 and FD is -1
	FD        int    // a descriptor handed back to read from JavaScript, or -1
	Size      uint64 // with FD: the file's size, 0 when it is not regular
	Code      int    // the error, a libuv code, or 0
	Syscall   string // the call that failed
	CloseCode int    // close's error after the file was read, or 0
}

// ReadFileJob follows ReadFileJob::DoThreadPoolWork: open with flags and
// mode 0666, fstat, and hand the descriptor back for a file larger than
// limit or one that is not regular (possibly endless); else read the
// announced size, or until EOF when the size is 0, in reads of at most
// 256 MiB from the current position, then close.
func ReadFileJob(path string, flags int, limit uint64) ReadFileJobResult {
	res := ReadFileJobResult{FD: -1}
	fd, code := Open(path, flags, 0666)
	if code != 0 {
		res.Code, res.Syscall = code, "open"
		return res
	}
	st, code := Fstat(fd)
	if code != 0 {
		res.Code, res.Syscall = code, "fstat"
		Close(fd)
		return res
	}
	regular := st.Mode&modeTypeMask == modeRegular
	var size uint64
	if regular {
		size = st.Size
	}
	if size > limit || !regular {
		res.FD, res.Size = fd, size
		return res
	}
	capacity := uint64(readFileJobUnknownSizeChunk)
	if size > 0 {
		capacity = size
	}
	data := make([]byte, capacity)
	n := 0
	for {
		if n == len(data) {
			if size > 0 {
				break
			}
			// A file that claims size 0 grows until EOF.
			grown := make([]byte, 2*len(data))
			copy(grown, data)
			data = grown
		}
		chunk := min(len(data)-n, readFileJobMaxReadChunk)
		r, code := Read(fd, data[n:n+chunk], -1)
		if code != 0 {
			res.Code, res.Syscall = code, "read"
			break
		}
		if r == 0 {
			break
		}
		n += r
	}
	if code := Close(fd); code != 0 {
		res.CloseCode = code
	}
	if res.Code == 0 {
		res.Data = data[:n:n]
	}
	return res
}

// WriteFileJob follows WriteFileJob::DoThreadPoolWork: open with flags and
// mode, write all of data in writes of at most 256 MiB at the current
// position, and close. It returns the first error and the call that failed;
// the descriptor is always closed.
func WriteFileJob(path string, flags, mode int, data []byte) (code int, syscall string) {
	fd, c := Open(path, flags, mode)
	if c != 0 {
		return c, "open"
	}
	for written := 0; written < len(data); {
		chunk := min(len(data)-written, writeFileJobMaxWriteChunk)
		n, c := Write(fd, data[written:written+chunk], -1)
		if c != 0 {
			code, syscall = c, "write"
			break
		}
		written += n
	}
	if c := Close(fd); c != 0 && code == 0 {
		code, syscall = c, "close"
	}
	return code, syscall
}

// UVCode is the code of libuv's error name (such as "ECANCELED") on the
// platform the binary is built for.
func UVCode(name string) int {
	if tables := nodeconst.Current(); tables != nil {
		for _, uv := range tables.UV {
			if uv.Name == name {
				return int(uv.Value)
			}
		}
	}
	return enosys()
}

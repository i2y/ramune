package ramune

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sync"
	"unicode/utf8"

	"github.com/i2y/ramune/internal/nodefs"
)

// fs_node.go holds the natives of Ramune's port of Node.js v26.14.0's fs
// binding (nodebinding/fs.js and fs_req.js): one function,
// __go_fs(op, ...), which captureStartupGlobals takes off the global object.
// internal/nodefs performs each request as libuv 1.52.1 does: on the engine
// thread for a synchronous request (id 0), whose result the call returns,
// or for an asynchronous one (a positive id) on the file system thread pool,
// whose result reaches the binding's onComplete(id, result, record) from the
// event loop. A result is the request's value, libuv's error code (a
// negative number), or fsErrorRecord: the error is then a record (fsRecord),
// which fs('error') returns after a synchronous request and the completion
// passes after an asynchronous one.

// fsErrorRecord is nodebinding/fs_req.js's kErrorRecord.
const fsErrorRecord = -2147483648

// fsPool is libuv's thread pool (src/threadpool.c), which runs the file
// system requests of every Runtime in the process: UV_THREADPOOL_SIZE
// goroutines take the requests in the order they were submitted.
var fsPool struct {
	once  sync.Once
	mu    sync.Mutex
	cond  *sync.Cond
	queue []*fsWork
}

// An fsWork is a request submitted to the pool.
type fsWork struct {
	mgr       *nodeFsManager
	id        int
	run       func() (result, record any)
	started   bool
	cancelled bool
	// discard releases what a result holds when no one will take it, as
	// ReadFileJob's AfterThreadPoolWork closes a descriptor it would have
	// handed back.
	discard func(result any)
	// complete, when set, receives the result in place of w.mgr.complete.
	complete func(w *fsWork, result, record any)
}

// fsThreadpoolSize is init_threads' thread count: UV_THREADPOOL_SIZE as
// atoi reads it, stored in an unsigned int, with 0 as 1 and at most 1024; 4
// without it.
func fsThreadpoolSize() int {
	n := uint32(4)
	if v, ok := os.LookupEnv("UV_THREADPOOL_SIZE"); ok {
		n = uint32(cAtoi(v))
	}
	if n == 0 {
		n = 1
	}
	if n > 1024 {
		n = 1024
	}
	return int(n)
}

// cAtoi is atoi(3): strtol's leading white space, sign and digits, clamped
// to a long and truncated to an int.
func cAtoi(s string) int32 {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] >= '\t' && s[i] <= '\r') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	var v int64
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		d := int64(s[i] - '0')
		if v > (math.MaxInt64-d)/10 {
			v = math.MaxInt64
			if neg {
				v = math.MinInt64
			}
			return int32(v)
		}
		v = v*10 + d
	}
	if neg {
		v = -v
	}
	return int32(v)
}

func fsSubmit(w *fsWork) {
	fsPool.once.Do(func() {
		fsPool.cond = sync.NewCond(&fsPool.mu)
		for i := fsThreadpoolSize(); i > 0; i-- {
			go fsWorker()
		}
	})
	fsPool.mu.Lock()
	fsPool.queue = append(fsPool.queue, w)
	fsPool.mu.Unlock()
	fsPool.cond.Signal()
}

func fsWorker() {
	for {
		fsPool.mu.Lock()
		for len(fsPool.queue) == 0 {
			fsPool.cond.Wait()
		}
		w := fsPool.queue[0]
		fsPool.queue[0] = nil
		fsPool.queue = fsPool.queue[1:]
		w.started = true
		fsPool.mu.Unlock()
		result, record := w.run()
		if w.complete != nil {
			w.complete(w, result, record)
		} else {
			w.mgr.complete(w, result, record)
		}
	}
}

// fsCancel is uv_cancel: a request still waiting for a thread leaves the
// queue, and reports true; one that started runs to its end.
func fsCancel(w *fsWork) bool {
	fsPool.mu.Lock()
	defer fsPool.mu.Unlock()
	if w.started || w.cancelled {
		return false
	}
	w.cancelled = true
	for i, q := range fsPool.queue {
		if q == w {
			fsPool.queue = append(fsPool.queue[:i], fsPool.queue[i+1:]...)
			break
		}
	}
	return true
}

type fsCompletion struct {
	id             int
	result, record any
}

// nodeFsManager is a Runtime's side of the binding: its requests in flight, the
// completions to deliver, and the record of the last synchronous error.
type nodeFsManager struct {
	r          *Runtime
	mu         sync.Mutex
	pending    int
	works      map[int]*fsWork
	done       []fsCompletion
	onComplete *JSFunc
	closed     bool
	lastError  jsArray // the engine thread's
	// The directory streams of nodebinding/fs_dir.js's DirHandles, by
	// number.
	dirs    map[int]*nodefs.Dir
	nextDir int
	// The watches of nodebinding/fs_event_wrap.js (fs_event_node.go).
	watches fsEventWatches
}

func (m *nodeFsManager) submit(w *fsWork) {
	w.mgr = m
	m.mu.Lock()
	m.pending++
	m.works[w.id] = w
	m.mu.Unlock()
	fsSubmit(w)
}

// complete queues the completion of request id for the event loop.
func (m *nodeFsManager) complete(w *fsWork, result, record any) {
	m.mu.Lock()
	delete(m.works, w.id)
	if m.closed {
		m.mu.Unlock()
		if w.discard != nil {
			w.discard(result)
		}
		return
	}
	m.done = append(m.done, fsCompletion{w.id, result, record})
	m.mu.Unlock()
	m.r.Wake()
}

// fail completes request id with an error its request never started for,
// as node_file.cc's AsyncCall does with the error of a uv_fs_* function:
// a synchronous request returns it.
func (m *nodeFsManager) fail(id int, code int) any {
	if id == 0 {
		return fsCode(code)
	}
	w := &fsWork{mgr: m, id: id}
	m.mu.Lock()
	m.pending++
	m.mu.Unlock()
	m.complete(w, fsCode(code), nil)
	return nil
}

func (m *nodeFsManager) ProcessEvents(r *Runtime) {
	m.deliverWatchEvents()
	m.mu.Lock()
	done := m.done
	m.done = nil
	onComplete := m.onComplete
	m.mu.Unlock()
	for _, c := range done {
		// The binding queues a task for the rest (the After callback), so
		// onComplete does not throw.
		if onComplete != nil {
			_, _ = onComplete.callLocked(float64(c.id), c.result, c.record)
		}
		m.mu.Lock()
		m.pending--
		m.mu.Unlock()
	}
}

// HasActive: requests in flight and the watches the script did not unref
// keep the event loop alive, as libuv's active requests and handles do.
func (m *nodeFsManager) HasActive() bool {
	m.mu.Lock()
	pending := m.pending
	m.mu.Unlock()
	return pending > 0 || m.watchesActive()
}

func (m *nodeFsManager) Close() {
	m.mu.Lock()
	m.closed = true
	onComplete := m.onComplete
	m.onComplete = nil
	m.done = nil
	dirs := m.dirs
	m.dirs = map[int]*nodefs.Dir{}
	m.mu.Unlock()
	if onComplete != nil {
		_ = onComplete.Close()
	}
	// The directory streams and watches the Runtime's handles still hold
	// close with it.
	for _, dir := range dirs {
		dir.Close()
	}
	m.closeWatches()
}

// request runs a request: now for a synchronous one, which returns its
// result and keeps the record of its error for fs('error'), or on the pool.
func (m *nodeFsManager) request(id int, run func() (any, any)) any {
	if id == 0 {
		result, record := run()
		if r, ok := record.(jsArray); ok {
			m.lastError = r
		}
		return result
	}
	m.submit(&fsWork{id: id, run: run})
	return nil
}

// fsName is a name or path the binding gets: a string when it is UTF-8,
// else its bytes, which the binding decodes as V8 does.
func fsName(s string) any {
	if utf8.ValidString(s) {
		return s
	}
	return []byte(s)
}

// fsRecord is the record of an error: kind, code, syscall, message, path,
// dest, Node's error code and the error's constructor (recordError in
// nodebinding/fs_req.js).
func fsRecord(e *nodefs.Error) jsArray {
	var message, path, dest any
	if e.Message != "" {
		message = e.Message
	}
	if e.HasPath {
		path = fsName(e.Path)
	}
	if e.HasDest {
		dest = fsName(e.Dest)
	}
	return jsArray{e.Kind, float64(e.Code), e.Syscall, message, path, dest, e.NodeCode, e.Type}
}

// fsUVRecord is the record of a UVException that names path.
func fsUVRecord(code int, syscall, path string) jsArray {
	return jsArray{"uv", float64(code), syscall, nil, fsName(path), nil, "", ""}
}

// fsResult is a request's result for an error: the code, or fsErrorRecord
// with the record.
func fsErr(e *nodefs.Error) (any, any) {
	if e.Kind == "uv" && !e.HasPath && !e.HasDest {
		return float64(e.Code), nil
	}
	return float64(fsErrorRecord), fsRecord(e)
}

func fsCode(code int) any { return float64(code) }

// fsStat is a stat for the binding: node_file.h's 18 fields and st_flags
// and st_gen, as FillStatsArray stores them in a Float64Array (the unsigned
// fields as doubles, the times as signed) or, for BigInts, in a
// BigInt64Array (the fields' bits, the times through a double).
func fsStat(st *nodefs.Stat, bigint bool) []byte {
	f := st.Fields()
	b := make([]byte, 20*8)
	for i, v := range f {
		var bits uint64
		switch {
		case bigint && i >= 10:
			bits = uint64(int64(float64(v)))
		case bigint:
			bits = uint64(v)
		case i >= 10:
			bits = math.Float64bits(float64(v))
		default:
			bits = math.Float64bits(float64(uint64(v)))
		}
		binary.NativeEndian.PutUint64(b[i*8:], bits)
	}
	for i, v := range [2]uint64{st.Flags, st.Gen} {
		bits := v
		if !bigint {
			bits = math.Float64bits(float64(v))
		}
		binary.NativeEndian.PutUint64(b[(18+i)*8:], bits)
	}
	return b
}

// fsStatFs is FillStatFsArray's fields, as fsStat stores them.
func fsStatFs(st *nodefs.StatFs, bigint bool) []byte {
	b := make([]byte, 8*8)
	for i, v := range [8]uint64{st.Type, st.Bsize, st.Frsize, st.Blocks, st.Bfree, st.Bavail, st.Files, st.Ffree} {
		bits := v
		if !bigint {
			bits = math.Float64bits(float64(v))
		}
		binary.NativeEndian.PutUint64(b[i*8:], bits)
	}
	return b
}

func fsNames(entries []nodefs.Dirent, withTypes bool) any {
	names := make(jsArray, len(entries))
	for i, e := range entries {
		names[i] = fsName(e.Name)
	}
	if !withTypes {
		return names
	}
	types := make(jsArray, len(entries))
	for i, e := range entries {
		types[i] = float64(e.Type)
	}
	return jsArray{names, types}
}

// v8Utf16Length is the length in UTF-16 code units of the string V8 decodes
// from b: the WHATWG UTF-8 decoder's, which replaces each maximal subpart of
// an invalid sequence with one U+FFFD.
func v8Utf16Length(b []byte) int {
	n, needed, seen := 0, 0, 0
	lower, upper := byte(0x80), byte(0xBF)
	for i := 0; i < len(b); i++ {
		c := b[i]
		if needed == 0 {
			switch {
			case c <= 0x7F:
				n++
			case c >= 0xC2 && c <= 0xDF:
				needed = 1
			case c >= 0xE0 && c <= 0xEF:
				if c == 0xE0 {
					lower = 0xA0
				} else if c == 0xED {
					upper = 0x9F
				}
				needed = 2
			case c >= 0xF0 && c <= 0xF4:
				if c == 0xF0 {
					lower = 0x90
				} else if c == 0xF4 {
					upper = 0x8F
				}
				needed = 3
			default:
				n++
			}
			continue
		}
		if c < lower || c > upper {
			needed, seen, lower, upper = 0, 0, 0x80, 0xBF
			n++
			i--
			continue
		}
		lower, upper = 0x80, 0xBF
		seen++
		if seen == needed {
			if needed == 3 {
				n += 2
			} else {
				n++
			}
			needed, seen = 0, 0
		}
	}
	if needed != 0 {
		n++
	}
	return n
}

// fsArgs reads a request's arguments.
type fsArgs []any

func (a fsArgs) path(i int) string {
	switch v := goFuncArg(a, i).(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

func (a fsArgs) int(i int) int { return goFuncIntArg(a, i) }

func (a fsArgs) int64(i int) int64 {
	if f, ok := goFuncArg(a, i).(float64); ok {
		return int64(f)
	}
	return 0
}

func (a fsArgs) float(i int) float64 {
	f, _ := goFuncArg(a, i).(float64)
	return f
}

func (a fsArgs) bool(i int) bool { return goFuncBoolArg(a, i) }

func (a fsArgs) bytes(i int) []byte {
	switch v := goFuncArg(a, i).(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	}
	return nil
}

// lengths is an array of byte counts.
func (a fsArgs) lengths(i int) []int {
	items, _ := goFuncArg(a, i).([]any)
	out := make([]int, len(items))
	for j, v := range items {
		f, _ := v.(float64)
		out[j] = int(f)
	}
	return out
}

// installFsLocked registers __go_fs, the native of nodebinding/fs.js.
func (r *Runtime) installFsLocked() error {
	m := &nodeFsManager{r: r, works: map[int]*fsWork{}, dirs: map[int]*nodefs.Dir{}}
	m.watches.watches = map[int]*fsEventWatch{}
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_fs", func(args []any) (any, error) {
		op, _ := goFuncArg(args, 0).(string)
		return m.call(op, fsArgs(args[1:]))
	})
}

func (m *nodeFsManager) call(op string, a fsArgs) (any, error) {
	switch op {
	case "onComplete":
		fn, _ := goFuncArg(a, 0).(*JSFunc)
		m.mu.Lock()
		old := m.onComplete
		m.onComplete = fn
		m.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "error":
		record := m.lastError
		m.lastError = nil
		if record == nil {
			return nil, nil
		}
		return record, nil
	case "cancel":
		id := a.int(0)
		m.mu.Lock()
		w := m.works[id]
		m.mu.Unlock()
		if w != nil && fsCancel(w) {
			m.complete(w, fsCode(nodefs.UVCode("ECANCELED")), nil)
		}
		return nil, nil
	case "permissions":
		return jsArray{m.r.perms.restrictsRead(), m.r.perms.restrictsWrite()}, nil
	case "checkPermission":
		path := a.path(1)
		// With a third argument, path is the target of the symbolic link
		// it names, which the file system resolves below the link's
		// directory.
		if len(a) > 2 {
			path = symlinkTargetPath(path, a.path(2))
		}
		var err error
		if goFuncStringArg(a, 0) == "read" {
			err = m.r.perms.CheckRead(path)
		} else {
			err = m.r.perms.CheckWrite(path)
		}
		if err != nil {
			return err.Error(), nil
		}
		return "", nil
	}
	switch op {
	case "opendir", "dirRead", "dirClose":
		return m.request(a.int(0), m.dirRequest(op, a[1:])), nil
	case "readdirRecursive":
		return m.request(a.int(0), m.readdirRecursive(a[1:])), nil
	case "onWatch":
		fn, _ := goFuncArg(a, 0).(*JSFunc)
		m.watches.mu.Lock()
		old := m.watches.onWatch
		m.watches.onWatch = fn
		m.watches.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "watchStart":
		return m.watchStart(a.path(0), a.bool(1)), nil
	case "watchClose":
		m.watchClose(a.int(0))
		return nil, nil
	case "watchRef":
		m.watchRef(a.int(0), a.bool(1))
		return nil, nil
	}
	fsJob := fsJobs[op]
	if op == "cpDirJob" {
		fsJob = m.cpDirJob
	}
	if fsJob != nil {
		w := fsJob(a[1:])
		w.id = a.int(0)
		m.submit(w)
		return nil, nil
	}
	helper := fsHelpers[op]
	if op == "cpSyncCopyDir" {
		helper = m.cpSyncCopyDir
	}
	if helper != nil {
		result, record := helper(a)
		if r, ok := record.(jsArray); ok {
			m.lastError = r
		}
		return result, nil
	}
	fn := fsRequests[op]
	if fn == nil {
		return nil, fmt.Errorf("fs: unknown op %q", op)
	}
	id := a.int(0)
	// uv_fs_read and uv_fs_write refuse an empty list of buffers before
	// they start a request.
	if op == "readv" && len(a.lengths(2)) == 0 || op == "writev" && len(a.lengths(3)) == 0 {
		return m.fail(id, nodefs.UVCode("EINVAL")), nil
	}
	return m.request(id, fn(a[1:])), nil
}

// dirRequest is a request of nodebinding/fs_dir.js on a directory stream:
// opendir(path), the stream's number; dirRead(dir, n), up to n entries as
// [name, type, ...], or 0 at the end of the directory (uv_fs_readdir's
// result); dirClose(dir).
func (m *nodeFsManager) dirRequest(op string, a fsArgs) func() (any, any) {
	switch op {
	case "opendir":
		path := a.path(0)
		return func() (any, any) {
			dir, code := nodefs.Opendir(path)
			if code != 0 {
				return fsCode(code), nil
			}
			m.mu.Lock()
			if m.closed {
				m.mu.Unlock()
				dir.Close()
				return fsCode(nodefs.UVCode("ECANCELED")), nil
			}
			m.nextDir++
			n := m.nextDir
			m.dirs[n] = dir
			m.mu.Unlock()
			return float64(n), nil
		}
	case "dirRead":
		n, count := a.int(0), a.int(1)
		m.mu.Lock()
		dir := m.dirs[n]
		m.mu.Unlock()
		return func() (any, any) {
			if dir == nil {
				return fsCode(nodefs.UVCode("EBADF")), nil
			}
			entries, code := dir.Read(count)
			if code != 0 {
				return fsCode(code), nil
			}
			if len(entries) == 0 {
				return 0.0, nil
			}
			list := make(jsArray, 0, 2*len(entries))
			for _, e := range entries {
				list = append(list, fsName(e.Name), float64(e.Type))
			}
			return list, nil
		}
	default: // "dirClose"
		n := a.int(0)
		m.mu.Lock()
		dir := m.dirs[n]
		delete(m.dirs, n)
		m.mu.Unlock()
		return func() (any, any) {
			if dir == nil {
				return fsCode(nodefs.UVCode("EBADF")), nil
			}
			return fsCode(dir.Close()), nil
		}
	}
}

// fsRequests are the libuv requests: each takes its arguments and returns
// the work, which returns the result and the record of an error.
var fsRequests = map[string]func(a fsArgs) func() (any, any){
	"access": func(a fsArgs) func() (any, any) {
		path, mode := a.path(0), a.int(1)
		return func() (any, any) { return fsCode(nodefs.Access(path, mode)), nil }
	},
	"close": func(a fsArgs) func() (any, any) {
		fd := a.int(0)
		return func() (any, any) { return fsCode(nodefs.Close(fd)), nil }
	},
	"open": func(a fsArgs) func() (any, any) {
		path, flags, mode := a.path(0), a.int(1), a.int(2)
		return func() (any, any) {
			fd, code := nodefs.Open(path, flags, mode)
			if code != 0 {
				return fsCode(code), nil
			}
			return float64(fd), nil
		}
	},
	// read(fd, length, position): the bytes read.
	"read": func(a fsArgs) func() (any, any) {
		fd, length, pos := a.int(0), a.int(1), a.int64(2)
		return func() (any, any) {
			buf := make([]byte, length)
			n, code := nodefs.Read(fd, buf, pos)
			if code != 0 {
				return fsCode(code), nil
			}
			return buf[:n], nil
		}
	},
	// readv(fd, lengths, position): the bytes read into buffers of those
	// lengths, one after the other.
	"readv": func(a fsArgs) func() (any, any) {
		fd, lengths, pos := a.int(0), a.lengths(1), a.int64(2)
		return func() (any, any) {
			total := 0
			for _, n := range lengths {
				total += n
			}
			data := make([]byte, total)
			bufs := make([][]byte, len(lengths))
			off := 0
			for i, n := range lengths {
				bufs[i] = data[off : off+n]
				off += n
			}
			n, code := nodefs.Readv(fd, bufs, pos)
			if code != 0 {
				return fsCode(code), nil
			}
			return data[:n], nil
		}
	},
	"write": func(a fsArgs) func() (any, any) {
		fd, data, pos := a.int(0), a.bytes(1), a.int64(2)
		return func() (any, any) {
			n, code := nodefs.Write(fd, data, pos)
			if code != 0 {
				return fsCode(code), nil
			}
			return float64(n), nil
		}
	},
	// writev(fd, data, lengths, position): data is the buffers' bytes, one
	// after the other.
	"writev": func(a fsArgs) func() (any, any) {
		fd, data, lengths, pos := a.int(0), a.bytes(1), a.lengths(2), a.int64(3)
		return func() (any, any) {
			bufs := make([][]byte, len(lengths))
			off := 0
			for i, n := range lengths {
				bufs[i] = data[off : off+n]
				off += n
			}
			n, code := nodefs.Writev(fd, bufs, pos)
			if code != 0 {
				return fsCode(code), nil
			}
			return float64(n), nil
		}
	},
	"stat": func(a fsArgs) func() (any, any) {
		path, bigint := a.path(0), a.bool(1)
		return func() (any, any) {
			st, code := nodefs.StatPath(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsStat(&st, bigint), nil
		}
	},
	"lstat": func(a fsArgs) func() (any, any) {
		path, bigint := a.path(0), a.bool(1)
		return func() (any, any) {
			st, code := nodefs.Lstat(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsStat(&st, bigint), nil
		}
	},
	"fstat": func(a fsArgs) func() (any, any) {
		fd, bigint := a.int(0), a.bool(1)
		return func() (any, any) {
			st, code := nodefs.Fstat(fd)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsStat(&st, bigint), nil
		}
	},
	"statfs": func(a fsArgs) func() (any, any) {
		path, bigint := a.path(0), a.bool(1)
		return func() (any, any) {
			st, code := nodefs.Statfs(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsStatFs(&st, bigint), nil
		}
	},
	"symlink": func(a fsArgs) func() (any, any) {
		target, path, flags := a.path(0), a.path(1), a.int(2)
		return func() (any, any) { return fsCode(nodefs.Symlink(target, path, flags)), nil }
	},
	"link": func(a fsArgs) func() (any, any) {
		src, dest := a.path(0), a.path(1)
		return func() (any, any) { return fsCode(nodefs.Link(src, dest)), nil }
	},
	"readlink": func(a fsArgs) func() (any, any) {
		path := a.path(0)
		return func() (any, any) {
			target, code := nodefs.Readlink(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsName(target), nil
		}
	},
	"rename": func(a fsArgs) func() (any, any) {
		from, to := a.path(0), a.path(1)
		return func() (any, any) { return fsCode(nodefs.Rename(from, to)), nil }
	},
	"ftruncate": func(a fsArgs) func() (any, any) {
		fd, length := a.int(0), a.int64(1)
		return func() (any, any) { return fsCode(nodefs.Ftruncate(fd, length)), nil }
	},
	"fdatasync": func(a fsArgs) func() (any, any) {
		fd := a.int(0)
		return func() (any, any) { return fsCode(nodefs.Fdatasync(fd)), nil }
	},
	"fsync": func(a fsArgs) func() (any, any) {
		fd := a.int(0)
		return func() (any, any) { return fsCode(nodefs.Fsync(fd)), nil }
	},
	"unlink": func(a fsArgs) func() (any, any) {
		path := a.path(0)
		return func() (any, any) { return fsCode(nodefs.Unlink(path)), nil }
	},
	"rmdir": func(a fsArgs) func() (any, any) {
		path := a.path(0)
		return func() (any, any) { return fsCode(nodefs.Rmdir(path)), nil }
	},
	"mkdir": func(a fsArgs) func() (any, any) {
		path, mode := a.path(0), a.int(1)
		return func() (any, any) { return fsCode(nodefs.Mkdir(path, mode)), nil }
	},
	// mkdirp(path, mode): MKDirpSync, whose error names the path asked
	// for. The result is the first directory made, or "".
	"mkdirp": func(a fsArgs) func() (any, any) {
		path, mode := a.path(0), a.int(1)
		return func() (any, any) {
			first, err := nodefs.Mkdirp(path, mode)
			if err != nil {
				return fsCode(err.Code), nil
			}
			return fsName(first), nil
		}
	},
	// mkdirpAsync(path, mode): MKDirpAsync, whose error names the path of
	// the request that failed.
	"mkdirpAsync": func(a fsArgs) func() (any, any) {
		path, mode := a.path(0), a.int(1)
		return func() (any, any) {
			first, code, failed := nodefs.MkdirpAsync(path, mode)
			if code != 0 {
				return float64(fsErrorRecord), fsUVRecord(code, "mkdir", failed)
			}
			return fsName(first), nil
		}
	},
	"realpath": func(a fsArgs) func() (any, any) {
		path := a.path(0)
		return func() (any, any) {
			resolved, code := nodefs.Realpath(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsName(resolved), nil
		}
	},
	// scandir(path, withTypes): the names, or [names, types].
	"scandir": func(a fsArgs) func() (any, any) {
		path, withTypes := a.path(0), a.bool(1)
		return func() (any, any) {
			entries, code := nodefs.Scandir(path)
			if code != 0 {
				return fsCode(code), nil
			}
			return fsNames(entries, withTypes), nil
		}
	},
	"copyfile": func(a fsArgs) func() (any, any) {
		src, dest, flags := a.path(0), a.path(1), a.int(2)
		return func() (any, any) { return fsCode(nodefs.CopyFile(src, dest, flags)), nil }
	},
	"chmod": func(a fsArgs) func() (any, any) {
		path, mode := a.path(0), a.int(1)
		return func() (any, any) { return fsCode(nodefs.Chmod(path, mode)), nil }
	},
	"fchmod": func(a fsArgs) func() (any, any) {
		fd, mode := a.int(0), a.int(1)
		return func() (any, any) { return fsCode(nodefs.Fchmod(fd, mode)), nil }
	},
	"chown": func(a fsArgs) func() (any, any) {
		path, uid, gid := a.path(0), a.int(1), a.int(2)
		return func() (any, any) { return fsCode(nodefs.Chown(path, uid, gid)), nil }
	},
	"fchown": func(a fsArgs) func() (any, any) {
		fd, uid, gid := a.int(0), a.int(1), a.int(2)
		return func() (any, any) { return fsCode(nodefs.Fchown(fd, uid, gid)), nil }
	},
	"lchown": func(a fsArgs) func() (any, any) {
		path, uid, gid := a.path(0), a.int(1), a.int(2)
		return func() (any, any) { return fsCode(nodefs.Lchown(path, uid, gid)), nil }
	},
	"utime": func(a fsArgs) func() (any, any) {
		path, atime, mtime := a.path(0), a.float(1), a.float(2)
		return func() (any, any) { return fsCode(nodefs.Utime(path, atime, mtime)), nil }
	},
	"futime": func(a fsArgs) func() (any, any) {
		fd, atime, mtime := a.int(0), a.float(1), a.float(2)
		return func() (any, any) { return fsCode(nodefs.Futime(fd, atime, mtime)), nil }
	},
	"lutime": func(a fsArgs) func() (any, any) {
		path, atime, mtime := a.path(0), a.float(1), a.float(2)
		return func() (any, any) { return fsCode(nodefs.Lutime(path, atime, mtime)), nil }
	},
	// mkdtemp(template): the directory's path. The error of an
	// asynchronous request names the template as mkdtemp(3) left it, its
	// X's replaced; a synchronous one's names the template.
	"mkdtemp": func(a fsArgs) func() (any, any) {
		template := a.path(0)
		return func() (any, any) {
			path, code := nodefs.Mkdtemp(template)
			if code != 0 {
				return float64(fsErrorRecord), fsUVRecord(code, "mkdtemp", path)
			}
			return fsName(path), nil
		}
	},
	// mkstemp(template): [path, fd]. libuv clobbers the template of a
	// failed request, which an asynchronous request's error names.
	"mkstemp": func(a fsArgs) func() (any, any) {
		template := a.path(0)
		return func() (any, any) {
			path, fd, code := nodefs.Mkstemp(template)
			if code != 0 {
				return float64(fsErrorRecord), fsUVRecord(code, "mkstemp", path)
			}
			return jsArray{fsName(path), float64(fd)}, nil
		}
	},
}

// fsHelpers are node_file.cc's own synchronous helpers, whose errors are
// records.
var fsHelpers = map[string]func(a fsArgs) (any, any){
	// readFileUtf8(pathOrFd, flags, maxLength): the file as a string when
	// it is UTF-8, else its bytes; ERR_STRING_TOO_LONG past the engine's
	// longest string.
	"readFileUtf8": func(a fsArgs) (any, any) {
		var data []byte
		var err *nodefs.Error
		if fd, ok := goFuncArg(a, 0).(float64); ok {
			data, err = nodefs.ReadFileFD(int(fd))
		} else {
			data, err = nodefs.ReadFile(a.path(0), a.int(1))
		}
		if err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		maxLength := a.float(2)
		if float64(v8Utf16Length(data)) > maxLength {
			message := fmt.Sprintf("Cannot create a string longer than 0x%x characters", int64(maxLength))
			return float64(fsErrorRecord), jsArray{"node", 0.0, "", message, nil, nil, "ERR_STRING_TOO_LONG", "Error"}
		}
		if utf8.Valid(data) {
			return string(data), nil
		}
		return data, nil
	},
	// writeFileUtf8(pathOrFd, data, flags, mode).
	"writeFileUtf8": func(a fsArgs) (any, any) {
		data := a.bytes(1)
		var err *nodefs.Error
		if fd, ok := goFuncArg(a, 0).(float64); ok {
			err = nodefs.WriteFileFD(int(fd), data)
		} else {
			err = nodefs.WriteFile(a.path(0), data, a.int(2), a.int(3))
		}
		if err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		return nil, nil
	},
	// rmSync(path, maxRetries, recursive, retryDelay).
	"rmSync": func(a fsArgs) (any, any) {
		if err := nodefs.Rm(a.path(0), a.int(1), a.bool(2), a.int(3)); err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		return nil, nil
	},
	// cpSyncCheckPaths(src, dest, dereference, recursive).
	"cpSyncCheckPaths": func(a fsArgs) (any, any) {
		if err := nodefs.CpSyncCheckPaths(a.path(0), a.path(1), a.bool(2), a.bool(3)); err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		return nil, nil
	},
	// cpSyncOverrideFile(src, dest, mode, preserveTimestamps).
	"cpSyncOverrideFile": func(a fsArgs) (any, any) {
		if err := nodefs.CpSyncOverrideFile(a.path(0), a.path(1), a.int(2), a.bool(3)); err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		return nil, nil
	},
}

// fsJobs are the work of ReadFileJob and WriteFileJob, which run on the
// pool, as cpDirJob does.
var fsJobs = map[string]func(a fsArgs) *fsWork{
	// readFileJob(path, flags, limit): the file's bytes and close's error
	// code, or [fd, size] for a file larger than limit or not regular, or
	// the error code and its syscall.
	"readFileJob": func(a fsArgs) *fsWork {
		path, flags := a.path(0), a.int(1)
		limit := uint64(0)
		if l := a.float(2); l > 0 {
			limit = uint64(l)
		}
		return &fsWork{
			run: func() (any, any) {
				job := nodefs.ReadFileJob(path, flags, limit)
				switch {
				case job.Code != 0:
					return fsCode(job.Code), job.Syscall
				case job.FD >= 0:
					return jsArray{float64(job.FD), float64(job.Size)}, nil
				}
				return job.Data, fsCode(job.CloseCode)
			},
			discard: func(result any) {
				if handoff, ok := result.(jsArray); ok {
					nodefs.Close(int(handoff[0].(float64)))
				}
			},
		}
	},
	// writeFileJob(path, flags, mode, data): 0, or the error code and its
	// syscall.
	"writeFileJob": func(a fsArgs) *fsWork {
		path, flags, mode, data := a.path(0), a.int(1), a.int(2), a.bytes(3)
		return &fsWork{run: func() (any, any) {
			code, syscall := nodefs.WriteFileJob(path, flags, mode, data)
			return fsCode(code), syscall
		}}
	},
}

// The operations below walk a tree in Go. The binding has asked the
// runtime's permissions about the paths a script gave, but a symbolic link
// in the tree can lead out of what they allow, so the walks ask about what
// they find.

// readdirRecursive(path, withTypes): MarshalRecursiveReadDir's result, the
// paths below path, or [names, types, counts, dirs]: each entry's name and
// type, and each directory's path below path and its number of entries. The
// types are bytes; an error names the directory it reads. A link to where
// scripts may not read is listed, and not followed.
func (m *nodeFsManager) readdirRecursive(a fsArgs) func() (any, any) {
	path, withTypes := a.path(0), a.bool(1)
	var mayFollow func(link string) bool
	if perms := m.r.perms; perms.restrictsRead() {
		mayFollow = func(link string) bool { return perms.CheckRead(link) == nil }
	}
	return func() (any, any) {
		walk, err := nodefs.ReadDirRecursive(path, mayFollow)
		if err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		names := jsArray{}
		if !withTypes {
			for _, dir := range walk {
				for _, e := range dir.Entries {
					names = append(names, fsName(nodefs.AppendPathComponent(dir.Relative, e.Name)))
				}
			}
			return names, nil
		}
		var types []byte
		counts := make(jsArray, len(walk))
		dirs := make(jsArray, len(walk))
		for i, dir := range walk {
			for _, e := range dir.Entries {
				names = append(names, fsName(e.Name))
				types = append(types, byte(e.Type))
			}
			counts[i] = float64(len(dir.Entries))
			dirs[i] = fsName(dir.Relative)
		}
		if types == nil {
			types = []byte{}
		}
		return jsArray{names, types, counts, dirs}, nil
	}
}

// cpSyncCopyDir(src, dest, force, dereference, errorOnExist,
// verbatimSymlinks, preserveTimestamps).
func (m *nodeFsManager) cpSyncCopyDir(a fsArgs) (any, any) {
	if err := nodefs.CpSyncCopyDir(a.path(0), a.path(1), m.cpDirOptions(a)); err != nil {
		return float64(fsErrorRecord), fsRecord(err)
	}
	return nil, nil
}

// cpDirJob(src, dest, force, dereference, errorOnExist, verbatimSymlinks,
// preserveTimestamps, mode).
func (m *nodeFsManager) cpDirJob(a fsArgs) *fsWork {
	src, dest := a.path(0), a.path(1)
	opts := m.cpDirOptions(a)
	opts.FreshDestination, opts.CopyfileFlags = true, a.int(7)
	return &fsWork{run: func() (any, any) {
		if err := nodefs.CopyDirRecursive(src, dest, dest, opts); err != nil {
			return float64(fsErrorRecord), fsRecord(err)
		}
		return fsCode(0), nil
	}}
}

// cpDirOptions are the options that cpSyncCopyDir and cpDirJob both take,
// with the runtime's permissions as their Check.
func (m *nodeFsManager) cpDirOptions(a fsArgs) nodefs.CpDirOptions {
	opts := nodefs.CpDirOptions{
		Force: a.bool(2), Dereference: a.bool(3), ErrorOnExist: a.bool(4),
		VerbatimSymlinks: a.bool(5), PreserveTimestamps: a.bool(6),
	}
	perms := m.r.perms
	if !perms.restrictsRead() && !perms.restrictsWrite() {
		return opts
	}
	opts.Check = func(src, dest string) *nodefs.Error {
		if err := perms.CheckRead(src); err != nil {
			return nodefs.AccessDenied(err.Error(), "FileSystemRead", src)
		}
		if err := perms.CheckWrite(dest); err != nil {
			return nodefs.AccessDenied(err.Error(), "FileSystemWrite", dest)
		}
		return nil
	}
	return opts
}

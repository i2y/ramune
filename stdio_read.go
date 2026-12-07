package ramune

import (
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
)

// The handle types of libuv's uv_guess_handle, as Node's
// internalBinding('util').guessHandleType numbers them (src/node_util.cc):
// lib/internal/util.js maps them to 'TCP', 'TTY', 'UDP', 'FILE', 'PIPE' and
// 'UNKNOWN'.
const (
	handleTypeTCP     = 0
	handleTypeTTY     = 1
	handleTypeUDP     = 2
	handleTypeFile    = 3
	handleTypePipe    = 4
	handleTypeUnknown = 5
)

// uvEOF is libuv's UV_EOF, the nread of the end of a stream.
const uvEOF = -4095

// The modes of uv_tty_set_mode (uv_tty_mode_t).
const (
	ttyModeNormal = 0
	ttyModeRaw    = 1
	ttyModeIO     = 2
	ttyModeRawVT  = 3
)

// readChunkSize is the size of a handle's reads, the 64 KiB buffer Node
// gives libuv's reads.
const readChunkSize = 64 * 1024

// readHandleManager holds a Runtime's read handles: the handles under
// process.stdin and tty.ReadStream (nodecompat.go), which read a file
// descriptor as libuv's stream handles do. readStart starts reading and
// readStop stops it (uv_read_start, uv_read_stop). A goroutine of the
// handle's reads while the handle reads, one chunk at a time: it reads a
// chunk once the script has had the one before. A handle that reads and is
// ref'd keeps the event loop alive, as an active libuv handle does.
type readHandleManager struct {
	r       *Runtime
	mu      sync.Mutex
	handles map[int]*readHandle
	nextID  int
	onRead  *JSFunc
	closed  bool
}

// readHandle is one handle: its file, whether it reads, and what its
// goroutine read that the script has not had yet.
type readHandle struct {
	id      int
	file    readFile
	tty     *ttyHandle // a terminal's mode, nil for other handles
	reading bool       // uv_read_start without a later uv_read_stop
	refed   bool
	closed  bool
	started bool // the goroutine runs
	// finished: the goroutine read the end of the file or an error, its
	// last event, and stopped.
	finished bool
	events   []readEvent
	wake     chan struct{}
}

// readEvent is a read's result: nread bytes in data, or a negative libuv
// error code (uvEOF at the end of the file).
type readEvent struct {
	nread int
	data  []byte
}

// A readFile is the file a read handle reads (openReadFile in
// stdio_<platform>.go).
type readFile interface {
	// read reads once into buf, if want, which it calls holding mu, reports
	// that the handle wants a chunk: did is false when it did not. A read
	// returns n > 0 bytes, or io.EOF at the end of the file, or an error.
	read(buf []byte, mu *sync.Mutex, want func() bool) (n int, err error, did bool)
	// desc is the descriptor whose terminal a TTY handle sets the mode of.
	desc() int
	close()
}

// blockingReadFile reads with blocking reads, where the platform cannot
// wait for the file to be readable: a read that began while the handle read
// completes after the handle stops, and its chunk waits for the next
// readStart. libuv waits instead, and reads only while the handle reads.
type blockingReadFile struct {
	file   *os.File
	fd     int
	shared bool // file is os.Stdin, which close leaves open
}

func (f *blockingReadFile) read(buf []byte, mu *sync.Mutex, want func() bool) (int, error, bool) {
	mu.Lock()
	ok := want()
	mu.Unlock()
	if !ok {
		return 0, nil, false
	}
	n, err := f.file.Read(buf)
	if n > 0 {
		err = nil
	}
	return n, err, true
}

func (f *blockingReadFile) desc() int { return f.fd }

func (f *blockingReadFile) close() {
	if !f.shared {
		_ = f.file.Close()
	}
}

// installReadHandlesLocked registers __go_stdio, the native of the read
// handles.
func (r *Runtime) installReadHandlesLocked() error {
	m := &readHandleManager{r: r, handles: map[int]*readHandle{}}
	r.readHandles = m
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_stdio", func(args []any) (any, error) {
		op, _ := goFuncArg(args, 0).(string)
		return m.call(op, args[1:])
	})
}

func (m *readHandleManager) call(op string, args []any) (any, error) {
	switch op {
	case "onRead":
		// onRead(fn): fn(id, nread, bytes) receives the handles' reads.
		fn, _ := goFuncArg(args, 0).(*JSFunc)
		m.mu.Lock()
		old := m.onRead
		m.onRead = fn
		m.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "stdinFd":
		// The descriptor of the process's standard input.
		return float64(stdinDescriptor()), nil
	case "guess":
		// guess(fd) is uv_guess_handle(fd).
		return float64(guessHandle(goFuncIntArg(args, 0))), nil
	case "open":
		// open(fd, tty) makes a handle that reads fd: the number of the
		// handle, or a libuv error code. A terminal's handle is uv_tty_init's,
		// which takes neither files nor descriptors of unknown kinds.
		fd := goFuncIntArg(args, 0)
		tty, _ := goFuncArg(args, 1).(bool)
		return float64(m.open(fd, tty)), nil
	}
	h := m.handle(goFuncIntArg(args, 0))
	if h == nil {
		return float64(uvErrorCode(syscall.EBADF)), nil
	}
	switch op {
	case "readStart":
		m.readStart(h)
		return float64(0), nil
	case "readStop":
		m.mu.Lock()
		h.reading = false
		m.mu.Unlock()
		return float64(0), nil
	case "ref":
		on, _ := goFuncArg(args, 1).(bool)
		m.mu.Lock()
		h.refed = on
		m.mu.Unlock()
		if on {
			m.r.Wake()
		}
		return nil, nil
	case "hasRef":
		m.mu.Lock()
		defer m.mu.Unlock()
		return h.refed && !h.closed, nil
	case "setMode":
		if h.tty == nil {
			return float64(uvErrorCode(syscall.EINVAL)), nil
		}
		return float64(h.tty.setMode(goFuncIntArg(args, 1))), nil
	case "close":
		m.close(h)
		return nil, nil
	}
	return nil, errors.New("stdio: unknown operation " + op)
}

func (m *readHandleManager) open(fd int, tty bool) int {
	kind := guessHandle(fd)
	if tty && (kind == handleTypeFile || kind == handleTypeUnknown) {
		return uvErrorCode(syscall.EINVAL)
	}
	file, code := openReadFile(fd, tty && kind == handleTypeTTY)
	if file == nil {
		return code
	}
	h := &readHandle{file: file, refed: true, wake: make(chan struct{}, 1)}
	if tty && kind == handleTypeTTY {
		h.tty = &ttyHandle{fd: file.desc()}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		file.close()
		return uvErrorCode(syscall.EBADF)
	}
	m.nextID++
	h.id = m.nextID
	m.handles[h.id] = h
	m.mu.Unlock()
	return h.id
}

func (m *readHandleManager) handle(id int) *readHandle {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handles[id]
}

// wantsChunk reports whether h's goroutine should read a chunk: h reads,
// and the script has had what it read before. The caller holds m.mu.
func (m *readHandleManager) wantsChunk(h *readHandle) bool {
	return h.reading && len(h.events) == 0 && !h.closed && !h.finished && !m.closed
}

// readStart starts h reading: its goroutine, the first time, and the
// delivery of what it read before.
func (m *readHandleManager) readStart(h *readHandle) {
	m.mu.Lock()
	h.reading = true
	start := !h.started && !h.finished
	if start {
		h.started = true
	}
	pending := len(h.events) > 0
	m.mu.Unlock()
	if start {
		go m.run(h)
	} else {
		h.signal()
	}
	if pending {
		m.r.Wake()
	}
}

func (h *readHandle) signal() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// run is h's goroutine: it reads a chunk whenever h wants one, and queues
// what it read for the event loop, until the end of the file, an error or
// h's close.
func (m *readHandleManager) run(h *readHandle) {
	buf := make([]byte, readChunkSize)
	want := func() bool { return m.wantsChunk(h) }
	for {
		m.mu.Lock()
		for !m.wantsChunk(h) && !h.closed && !m.closed {
			m.mu.Unlock()
			<-h.wake
			m.mu.Lock()
		}
		closed := h.closed || m.closed
		m.mu.Unlock()
		if closed {
			return
		}
		n, err, did := h.file.read(buf, &m.mu, want)
		if !did {
			m.mu.Lock()
			closed := h.closed || m.closed
			m.mu.Unlock()
			if closed {
				return
			}
			if err == nil {
				// h stopped reading before the file was readable.
				continue
			}
			// Waiting for the file failed: the read's error.
			n = 0
		}
		var events []readEvent
		if n > 0 {
			data := make([]byte, n)
			copy(data, buf[:n])
			events = append(events, readEvent{nread: n, data: data})
		}
		last := err != nil
		if last {
			code := uvEOF
			if !errors.Is(err, io.EOF) {
				code = readErrorCode(err)
			}
			events = append(events, readEvent{nread: code})
		}
		m.mu.Lock()
		if h.closed || m.closed {
			m.mu.Unlock()
			return
		}
		h.events = append(h.events, events...)
		if last {
			h.finished = true
		}
		reading := h.reading
		m.mu.Unlock()
		if reading {
			m.r.Wake()
		}
		if last {
			return
		}
	}
}

// readErrorCode is libuv's code for a read's error.
func readErrorCode(err error) int {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uvErrorCode(errno)
	}
	return uvErrorCode(syscall.EIO)
}

// ProcessEvents gives the script the reads of the handles that read, one
// event at a time: the script's onRead can stop a handle (readStop when a
// stream has enough), and then the rest wait for the next readStart.
func (m *readHandleManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	onRead := m.onRead
	ids := make([]int, 0, len(m.handles))
	for id, h := range m.handles {
		if h.reading && len(h.events) > 0 {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	if onRead == nil {
		return
	}
	for _, id := range ids {
		for {
			m.mu.Lock()
			h := m.handles[id]
			if h == nil || !h.reading || len(h.events) == 0 {
				if h != nil && m.wantsChunk(h) {
					// The goroutine reads the next chunk.
					h.signal()
				}
				m.mu.Unlock()
				break
			}
			ev := h.events[0]
			h.events = h.events[1:]
			m.mu.Unlock()
			var data any
			if ev.data != nil {
				data = ev.data
			}
			_, _ = onRead.callLocked(float64(id), float64(ev.nread), data)
		}
	}
}

// HasActive: a handle that reads and is ref'd keeps the event loop alive
// until its goroutine reads the end of its file and the script has it.
func (m *readHandleManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range m.handles {
		if h.reading && h.refed && !h.closed && (!h.finished || len(h.events) > 0) {
			return true
		}
	}
	return false
}

// close closes h as uv_close does: a terminal gets back the mode it had
// (uv__tty_close), and h's file closes, which ends a wait of its goroutine.
// It runs without m.mu: closing the file waits for a read in progress,
// which takes m.mu.
func (m *readHandleManager) close(h *readHandle) {
	m.mu.Lock()
	if h.closed {
		m.mu.Unlock()
		return
	}
	h.closed = true
	h.reading = false
	h.events = nil
	delete(m.handles, h.id)
	m.mu.Unlock()
	h.signal()
	if h.tty != nil {
		h.tty.close()
	}
	h.file.close()
}

func (m *readHandleManager) Close() {
	m.mu.Lock()
	m.closed = true
	onRead := m.onRead
	m.onRead = nil
	handles := make([]*readHandle, 0, len(m.handles))
	for _, h := range m.handles {
		handles = append(handles, h)
	}
	m.mu.Unlock()
	for _, h := range handles {
		m.close(h)
	}
	if onRead != nil {
		_ = onRead.Close()
	}
}

// closeReadHandles closes r's read handles, as the process's exit does in
// Node: their streams' reads fail with EBADF afterwards.
func (r *Runtime) closeReadHandles() {
	if r.readHandles == nil {
		return
	}
	m := r.readHandles
	m.mu.Lock()
	handles := make([]*readHandle, 0, len(m.handles))
	for _, h := range m.handles {
		handles = append(handles, h)
	}
	m.mu.Unlock()
	for _, h := range handles {
		m.close(h)
	}
}

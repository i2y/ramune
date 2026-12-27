package ramune

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// streamManager manages bidirectional streams between Go and JS.
// Follows the same async I/O pattern as socketManager, processManager, etc.
type streamManager struct {
	mu      sync.Mutex
	streams map[int]*managedStream
	nextID  int
	wakeFn  func()
	// payloads holds the bytes of go2js chunks until the script takes them.
	payloads *bytePayloadStore
}

// managedStream represents a single stream bridging Go and JS.
type managedStream struct {
	id        int
	direction string // "go2js" | "js2go"

	// go2js: Go reader goroutine pushes chunks here, event loop delivers to JS.
	mu     sync.Mutex
	chunks []streamChunk
	closed bool
	err    error
	drain  chan struct{} // signaled when chunks are drained (backpressure relief)

	// js2go: JS writes chunks via Go callback, Go consumer reads from channel.
	dataCh chan []byte
	doneCh chan struct{}

	// Cancellation.
	ctx    context.Context
	cancel context.CancelFunc

	// terminalValue, when non-nil, attaches metadata such as a fetch timing
	// report to the terminal chunk, where delivery can record it before the
	// close or error settles script promises.
	terminalValue func() any
	// go2js: finished is set once the terminal chunk is queued; cancelled
	// once the script cancelled the stream, whose data is then no longer
	// delivered, only the terminal value.
	finished  bool
	cancelled bool
	// go2js: wanted is set while the script waits for data it pulled,
	// which then goes to it as soon as it is read; paused while the reader
	// waits for the script to take the chunks it read ahead.
	wanted bool
	paused bool
	// socket marks a WinterTC socket's readable: its reader blocks in a
	// connection read that no data may ever end, so only a pull or a
	// delivery keeps the event loop running, never the read itself.
	socket bool
}

type streamChunk struct {
	// Payload is the id of the chunk's bytes in the runtime's byte payload
	// store, which the script takes (__go_stream_bytes).
	Payload int    `json:"payload,omitempty"`
	Done    bool   `json:"done,omitempty"` // true when stream ended
	Err     string `json:"err,omitempty"`  // error message
	// The cause of an error that gives one (streamCausedError).
	Cause  any `json:"cause,omitempty"`
	Timing any `json:"timing,omitempty"`
}

// streamCausedError is an error that gives the script a description of its
// cause: a fetch body's, as undici's (fetchBodyError).
type streamCausedError interface {
	streamErrorCause() any
}

func newStreamManager() *streamManager {
	return &streamManager{
		streams: make(map[int]*managedStream),
		nextID:  1,
	}
}

// createGoToJS creates a go2js stream that reads from an io.Reader in a
// background goroutine. The script's ReadableStream pulls the chunks:
// those read ahead at once, the next ones through the event queue as they
// are read.
func (sm *streamManager) createGoToJS(reader io.Reader) int {
	return sm.createGoToJSWithTerminal(reader, nil)
}

// createGoToJSWithTerminal is createGoToJS with metadata attached to the
// terminal chunk. terminalValue runs in the reader goroutine at end of body.
func (sm *streamManager) createGoToJSWithTerminal(reader io.Reader, terminalValue func() any) int {
	return sm.createGoToJSStream(reader, terminalValue, false)
}

// createGoToJSSocket is createGoToJS for a WinterTC socket's connection,
// whose reads do not keep the event loop running while nothing pulls them.
func (sm *streamManager) createGoToJSSocket(reader io.Reader) int {
	return sm.createGoToJSStream(reader, nil, true)
}

func (sm *streamManager) createGoToJSStream(reader io.Reader, terminalValue func() any, socket bool) int {
	ctx, cancel := context.WithCancel(context.Background())

	sm.mu.Lock()
	id := sm.nextID
	sm.nextID++
	s := &managedStream{
		id:            id,
		direction:     "go2js",
		ctx:           ctx,
		cancel:        cancel,
		drain:         make(chan struct{}, 1),
		terminalValue: terminalValue,
		socket:        socket,
	}
	sm.streams[id] = s
	sm.mu.Unlock()

	// The reader reads at most readAhead chunks ahead of the script: it
	// waits while chunks the script has not taken fill them, as a fetch is
	// suspended while its body's stream needs no more data.
	const readAhead = 4

	go func() {
		defer func() {
			if c, ok := reader.(io.Closer); ok {
				c.Close()
			}
		}()
		// Reads of 64 KiB, as libuv reads a socket in node.
		buf := make([]byte, 64<<10)
		for {
			for {
				s.mu.Lock()
				s.paused = len(s.chunks) >= readAhead
				paused := s.paused
				s.mu.Unlock()
				if !paused {
					break
				}
				select {
				case <-s.drain:
				case <-ctx.Done():
				}
				if ctx.Err() != nil {
					break
				}
			}
			if ctx.Err() != nil {
				sm.finishGoToJS(s, nil)
				return
			}

			n, err := reader.Read(buf)
			if n > 0 {
				s.mu.Lock()
				// A cancelled stream delivers no more data.
				if !s.cancelled {
					payload := sm.payloads.add(append([]byte(nil), buf[:n]...))
					s.chunks = append(s.chunks, streamChunk{Payload: payload})
				}
				wanted := s.wanted
				s.mu.Unlock()
				// Data the script waits for goes to it at once.
				if wanted && sm.wakeFn != nil {
					sm.wakeFn()
				}
			}
			if err != nil {
				if err == io.EOF {
					err = nil
				}
				sm.finishGoToJS(s, err)
				return
			}
		}
	}()

	return id
}

// createJSToGo creates a js2go stream. JS pushes data via __go_stream_write,
// and a Go consumer reads from dataCh.
func (sm *streamManager) createJSToGo() int {
	ctx, cancel := context.WithCancel(context.Background())

	sm.mu.Lock()
	id := sm.nextID
	sm.nextID++
	s := &managedStream{
		id:        id,
		direction: "js2go",
		dataCh:    make(chan []byte, 16),
		doneCh:    make(chan struct{}),
		ctx:       ctx,
		cancel:    cancel,
	}
	sm.streams[id] = s
	sm.mu.Unlock()

	return id
}

// writeToStream pushes data into a js2go stream (called from JS callback).
func (sm *streamManager) writeToStream(id int, data []byte) error {
	sm.mu.Lock()
	s, ok := sm.streams[id]
	sm.mu.Unlock()
	if !ok {
		return fmt.Errorf("stream %d not found", id)
	}
	if s.direction != "js2go" {
		return fmt.Errorf("stream %d is not js2go", id)
	}
	select {
	case s.dataCh <- data:
		return nil
	case <-s.ctx.Done():
		return fmt.Errorf("stream %d cancelled", id)
	}
}

// reader returns an io.ReadCloser over a js2go stream, for a request body a
// script streams to Go. Reading ends with io.EOF when the script closes the
// stream and with an error when the stream is cancelled; Close cancels the
// stream (the script's next write fails) and forgets it.
func (sm *streamManager) reader(id int) (io.ReadCloser, error) {
	s := sm.getStream(id)
	if s == nil || s.direction != "js2go" {
		return nil, fmt.Errorf("stream %d is not a js2go stream", id)
	}
	return &js2goReader{sm: sm, s: s}, nil
}

type js2goReader struct {
	sm  *streamManager
	s   *managedStream
	buf []byte
}

func (r *js2goReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		select {
		case chunk := <-r.s.dataCh:
			r.buf = chunk
		case <-r.s.doneCh:
			select {
			case chunk := <-r.s.dataCh:
				r.buf = chunk
			default:
				if r.s.ctx.Err() != nil {
					return 0, errors.New("the body stream was cancelled")
				}
				return 0, io.EOF
			}
		}
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *js2goReader) Close() error {
	r.sm.cancelStream(r.s.id)
	r.sm.removeStream(r.s.id)
	return nil
}

// closeStream signals the end of a js2go stream.
func (sm *streamManager) closeStream(id int) {
	sm.mu.Lock()
	s, ok := sm.streams[id]
	sm.mu.Unlock()
	if !ok {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if s.doneCh != nil {
			close(s.doneCh)
		}
	}
	s.mu.Unlock()
}

// finishGoToJS queues a go2js stream's terminal chunk, with its terminal
// value, once: the end of its data, or err.
func (sm *streamManager) finishGoToJS(s *managedStream, err error) {
	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		return
	}
	s.finished = true
	s.closed = true
	chunk := streamChunk{Done: true}
	if err != nil {
		chunk.Done = false
		chunk.Err = err.Error()
		var caused streamCausedError
		if errors.As(err, &caused) {
			chunk.Cause = caused.streamErrorCause()
		}
		s.err = err
	}
	if s.terminalValue != nil {
		chunk.Timing = s.terminalValue()
	}
	s.chunks = append(s.chunks, chunk)
	s.mu.Unlock()
	if sm.wakeFn != nil {
		sm.wakeFn()
	}
}

// cancelStream cancels a stream in either direction. A go2js stream the
// script cancelled delivers no more data. One without a terminal value
// leaves the manager at once, so the event loop no longer waits for it;
// one with a terminal value stays until its reader ends, to deliver that.
func (sm *streamManager) cancelStream(id int) {
	sm.mu.Lock()
	s, ok := sm.streams[id]
	if ok && s.direction == "go2js" && s.terminalValue == nil {
		delete(sm.streams, id)
	}
	sm.mu.Unlock()
	if !ok {
		return
	}
	if s.direction == "go2js" {
		s.mu.Lock()
		s.cancelled = true
		sm.dropPayloads(s.chunks)
		s.chunks = terminalValuesOnly(s.chunks)
		s.mu.Unlock()
		if s.cancel != nil {
			s.cancel()
		}
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if s.doneCh != nil {
			select {
			case <-s.doneCh:
			default:
				close(s.doneCh)
			}
		}
	}
	s.mu.Unlock()
}

func (sm *streamManager) getStream(id int) *managedStream {
	sm.mu.Lock()
	s := sm.streams[id]
	sm.mu.Unlock()
	return s
}

func (sm *streamManager) removeStream(id int) {
	sm.mu.Lock()
	if s, ok := sm.streams[id]; ok {
		if s.cancel != nil {
			s.cancel()
		}
		delete(sm.streams, id)
	}
	sm.mu.Unlock()
}

// processEvents delivers pending go2js chunks to JS.
// Must be called on the dedicated engine goroutine.
func (sm *streamManager) processEvents(r *Runtime) {
	if sm == nil {
		return
	}
	sm.mu.Lock()
	if len(sm.streams) == 0 {
		sm.mu.Unlock()
		return
	}

	type idChunks struct {
		id     int
		chunks []streamChunk
	}
	var all []idChunks

	for id, s := range sm.streams {
		if s.direction != "go2js" {
			continue
		}
		s.mu.Lock()
		if chunks := sm.takeLocked(s); len(chunks) > 0 {
			all = append(all, idChunks{id: id, chunks: chunks})
		}
		// A finished stream leaves once its chunks are all taken.
		if s.finished && len(s.chunks) == 0 {
			delete(sm.streams, id)
		}
		s.mu.Unlock()
	}
	sm.mu.Unlock()

	if len(all) == 0 {
		return
	}

	evMap := make(map[string][]streamChunk, len(all))
	for _, ic := range all {
		evMap[itoa(ic.id)] = ic.chunks
	}
	data, _ := json.Marshal(evMap)
	r.execLocked("if(typeof __streamDeliverChunks==='function')__streamDeliverChunks(" + string(data) + ")")
}

// takeLocked takes the chunks of a go2js stream that go to the script now:
// all of them when the script waits for data (wanted), the end when no
// data comes before it, an error at once (it errors the stream, whose
// queued data is then discarded anyway), and of a cancelled stream only
// its terminal value. The other chunks wait, read ahead, for a pull.
func (sm *streamManager) takeLocked(s *managedStream) []streamChunk {
	if !s.deliverableLocked() {
		return nil
	}
	chunks := s.chunks
	switch {
	case s.cancelled:
		sm.dropPayloads(chunks)
		chunks = terminalValuesOnly(chunks)
	case chunks[len(chunks)-1].Err != "":
		sm.dropPayloads(chunks)
		chunks = chunks[len(chunks)-1:]
	}
	s.chunks = nil
	s.wanted = false
	select {
	case s.drain <- struct{}{}:
	default:
	}
	return chunks
}

// dropPayloads discards the bytes of chunks that do not go to the script.
func (sm *streamManager) dropPayloads(chunks []streamChunk) {
	for _, c := range chunks {
		if c.Payload != 0 {
			sm.payloads.take(c.Payload)
		}
	}
}

// deliverableLocked reports whether a go2js stream has chunks takeLocked
// takes.
func (s *managedStream) deliverableLocked() bool {
	n := len(s.chunks)
	if n == 0 {
		return false
	}
	last := s.chunks[n-1]
	return s.wanted || s.cancelled || last.Err != "" || n == 1 && last.Done
}

// pull is the script's request for a go2js stream's data, from its
// ReadableStream's pull: it takes the chunks read ahead, or, with none,
// marks the stream wanted, so that the next ones go to the script as they
// are read.
func (sm *streamManager) pull(id int) []streamChunk {
	s := sm.getStream(id)
	if s == nil || s.direction != "go2js" {
		return nil
	}
	s.mu.Lock()
	s.wanted = true
	chunks := sm.takeLocked(s)
	finished := s.finished && len(s.chunks) == 0
	s.mu.Unlock()
	if finished {
		sm.mu.Lock()
		if sm.streams[id] == s {
			delete(sm.streams, id)
		}
		sm.mu.Unlock()
	}
	return chunks
}

// terminalValuesOnly is what a cancelled go2js stream still delivers of
// chunks: the terminal value, without data or the end.
func terminalValuesOnly(chunks []streamChunk) []streamChunk {
	var out []streamChunk
	for _, c := range chunks {
		if c.Timing != nil {
			out = append(out, streamChunk{Timing: c.Timing})
		}
	}
	return out
}

// hasActive reports whether a stream keeps the event loop running: a
// js2go stream, and a go2js stream that is reading, that the script waits
// for or that has chunks to deliver. A go2js stream whose reader waits for
// the script to want its data does not, as a socket paused for its
// stream's backpressure does not keep Node's event loop running.
func (sm *streamManager) hasActive() bool {
	if sm == nil {
		return false
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	for _, s := range sm.streams {
		if s.direction != "go2js" {
			return true
		}
		s.mu.Lock()
		active := s.wanted || s.deliverableLocked() || !s.socket && !s.finished && !s.paused
		s.mu.Unlock()
		if active {
			return true
		}
	}
	return false
}

func (sm *streamManager) closeAll() {
	if sm == nil {
		return
	}
	sm.mu.Lock()
	for id, s := range sm.streams {
		if s.cancel != nil {
			s.cancel()
		}
		if s.doneCh != nil {
			select {
			case <-s.doneCh:
			default:
				close(s.doneCh)
			}
		}
		delete(sm.streams, id)
	}
	sm.mu.Unlock()
}

// installStreamBridge registers Go callbacks and JS delivery functions.
// Must be called with rt.mu held.
func (r *Runtime) installStreamBridge() error {
	r.streamMgr = newStreamManager()
	r.streamMgr.wakeFn = r.Wake
	r.streamMgr.payloads = r.bytePayloads

	if err := r.registerFuncLocked("__go_stream_create_js2go", func(args []any) (any, error) {
		id := r.streamMgr.createJSToGo()
		return float64(id), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_stream_write", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("stream_write: id and data required")
		}
		id := int(args[0].(float64))
		// A chunk is bytes (an ArrayBuffer or a view, which arrives as a
		// []byte copy) or text, which is sent as UTF-8.
		var data []byte
		switch chunk := args[1].(type) {
		case []byte:
			data = chunk
		case string:
			data = []byte(chunk)
		default:
			return nil, fmt.Errorf("stream_write: chunk is %T, not bytes or a string", args[1])
		}
		return nil, r.streamMgr.writeToStream(id, data)
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_stream_close", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("stream_close: id required")
		}
		id := int(args[0].(float64))
		r.streamMgr.closeStream(id)
		return nil, nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_stream_file", r.withPathChecks(func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("stream_file: path required")
		}
		path, _ := args[0].(string)
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		id := r.streamMgr.createGoToJS(f)
		return float64(id), nil
	}, pathAccess{arg: 0, read: true})); err != nil {
		return err
	}

	// The bytes of a go2js chunk, which the script takes once.
	if err := r.registerFuncLocked("__go_stream_bytes", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("stream_bytes: id required")
		}
		id, _ := args[0].(float64)
		return r.bytePayloads.take(int(id)), nil
	}); err != nil {
		return err
	}

	// The pull of a go2js stream's ReadableStream: the chunks read ahead,
	// as JSON, or nothing when the next ones come through the event queue.
	if err := r.registerFuncLocked("__go_stream_pull", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("stream_pull: id required")
		}
		id, _ := args[0].(float64)
		chunks := r.streamMgr.pull(int(id))
		if len(chunks) == 0 {
			return nil, nil
		}
		data, err := json.Marshal(chunks)
		if err != nil {
			return nil, err
		}
		return string(data), nil
	}); err != nil {
		return err
	}

	if err := r.registerFuncLocked("__go_stream_cancel", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("stream_cancel: id required")
		}
		id := int(args[0].(float64))
		r.streamMgr.cancelStream(id)
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(streamBridgeJSSource())
}

func streamBridgeJSSource() string {
	return `
(function() {
	// The ReadableStreams of go2js streams, by stream ID: each one's record
	// ({streamId, controller, options, ended, delivering, pullWaiting}). A
	// record is held weakly, so that a stream nobody can read any more is
	// collected and its Go side then cancelled (__streamRegistry), and
	// strongly (__streamPulling) while Go owes it the data a read pulled.
	var __streamReadables = {};
	var __streamPulling = {};
	// Chunks that arrive before their stream's ReadableStream exists.
	var __streamBuffered = {};
	// The record of each ReadableStream __streamCreateReadable made.
	var __streamRecords = new WeakMap();
	var __streamRegistry = new FinalizationRegistry(function(streamId) {
		__streamForget(streamId);
		__go_stream_cancel(streamId);
	});

	// The error a failed read errors the stream with: the options' error
	// for it, or an Error with the Go error's message.
	function __streamReadError(record, chunk) {
		var options = record.options;
		if (options && typeof options.error === 'function') return options.error(chunk);
		return new Error(chunk.err);
	}

	// Discard the bytes of chunks no stream takes.
	function __streamDropPayloads(chunks) {
		for (var i = 0; i < chunks.length; i++) {
			if (chunks[i].payload) __go_stream_bytes(chunks[i].payload);
		}
	}

	// Deliver nothing more from Go to a stream.
	function __streamForget(streamId) {
		var buffered = __streamBuffered[streamId];
		if (buffered) __streamDropPayloads(buffered);
		delete __streamReadables[streamId];
		delete __streamPulling[streamId];
		delete __streamBuffered[streamId];
	}

	// The stream stopped being readable: it closed, errored or was
	// cancelled. Tell its options' end, once.
	function __streamEnded(record) {
		if (record.ended) return;
		record.ended = true;
		__streamRegistry.unregister(record);
		var options = record.options;
		if (options && typeof options.end === 'function') options.end();
	}

	// Record the resource timing entries terminal chunks carry, before the
	// chunks settle the script's promises.
	function __streamMarkTiming(chunks) {
		var webInternal = globalThis.__ramuneWebInternal;
		for (var i = 0; i < chunks.length; i++) {
			var chunk = chunks[i];
			if (chunk.timing && webInternal && typeof webInternal.markResourceTiming === 'function') {
				webInternal.markResourceTiming(chunk.timing);
				delete chunk.timing;
			}
		}
	}

	// Pull a stream's data from Go: the chunks Go read ahead, or null when
	// Go is to deliver the next ones as it reads them, holding the record
	// strongly until it does.
	function __streamPull(record) {
		__streamPulling[record.streamId] = record;
		var ready = __go_stream_pull(record.streamId);
		if (!ready) return null;
		var chunks = JSON.parse(ready);
		__streamMarkTiming(chunks);
		return chunks;
	}

	// Deliver chunks to a stream, answering its pull: the data Go read,
	// then the end or an error. An enqueue can answer a read whose steps
	// read again at once, as Response's consuming methods' do, and that
	// read pulls: a pull while chunks are being delivered waits until
	// they are all enqueued, so that the newer chunks it takes from Go
	// come after them.
	function __streamDeliver(record, chunks) {
		record.delivering = true;
		try {
			while (chunks) {
				delete __streamPulling[record.streamId];
				if (__streamEnqueue(record, chunks)) return;
				chunks = null;
				if (record.pullWaiting) {
					record.pullWaiting = false;
					if (record.streamId in __streamReadables) chunks = __streamPull(record);
				}
			}
		} finally {
			record.delivering = false;
		}
	}

	// Enqueue chunks to a stream's controller; true when they ended it. A
	// byte stream whose close is requested with bytes still queued closes
	// once they are read; until then it stays readable, and its options'
	// end is not told.
	function __streamEnqueue(record, chunks) {
		var controller = record.controller;
		for (var i = 0; i < chunks.length; i++) {
			var chunk = chunks[i];
			if (chunk.err) {
				__streamForget(record.streamId);
				try { controller.error(__streamReadError(record, chunk)); } catch(e) {}
				__streamEnded(record);
				return true;
			}
			if (chunk.done) {
				__streamForget(record.streamId);
				// A byte stream's desiredSize is its high-water mark, 0, less
				// the queued bytes.
				var drained = controller.desiredSize === 0;
				try { controller.close(); } catch(e) {}
				if (drained) __streamEnded(record);
				return true;
			}
			if (chunk.payload) {
				var bytes = __go_stream_bytes(chunk.payload);
				try { controller.enqueue(bytes); } catch(e) {}
			}
		}
		return false;
	}

	// Error a go2js stream's ReadableStream that is still readable with
	// reason, and stop its Go side: the fetch standard's "error a
	// ReadableStream" for a response body that fetch's abort steps error.
	// A stream that closed when its last bytes were read stays closed.
	globalThis.__streamAbort = function(stream, reason) {
		var record = __streamRecords.get(stream);
		if (!record || record.ended) return;
		if (!globalThis.__ramuneWebInternal.streams.isReadable(stream)) {
			__streamEnded(record);
			return;
		}
		__streamForget(record.streamId);
		try { record.controller.error(reason); } catch(e) {}
		__streamEnded(record);
		__go_stream_cancel(record.streamId);
	};

	// Discard a go2js stream no ReadableStream will read: its buffered
	// chunks, and its Go side.
	globalThis.__streamDiscard = function(streamId) {
		__streamForget(streamId);
		__go_stream_cancel(streamId);
	};

	// Deliver chunks from Go to JS ReadableStream controllers.
	// Called by streamManager.processEvents() during event loop tick.
	globalThis.__streamDeliverChunks = function(eventsMap) {
		for (var id in eventsMap) {
			var chunks = eventsMap[id];
			__streamMarkTiming(chunks);
			var record = __streamPulling[id];
			var ref = __streamReadables[id];
			if (!record && ref) {
				record = ref.deref();
				if (!record) {
					// Its ReadableStream was collected.
					__streamDropPayloads(chunks);
					__streamForget(id);
					__go_stream_cancel(+id);
					continue;
				}
			}
			if (!record) {
				// Buffer chunks until the stream's ReadableStream exists. A
				// cancelled stream's chunks carry only its terminal value.
				for (var k = 0; k < chunks.length; k++) {
					var chunk = chunks[k];
					if (!chunk.payload && !chunk.done && !chunk.err) continue;
					if (!__streamBuffered[id]) __streamBuffered[id] = [];
					__streamBuffered[id].push(chunk);
				}
				continue;
			}
			__streamDeliver(record, chunks);
		}
	};

	// Create a ReadableStream backed by a go2js managed stream: a byte
	// stream, whose reads pull the data Go reads. options may give
	// error(chunk), the error a failed read errors the stream with;
	// cancel(reason), called when the script cancels the stream; and
	// end(), called once when the stream stops being readable: it closed,
	// errored or was cancelled.
	globalThis.__streamCreateReadable = function(streamId, options) {
		var record = { streamId: streamId, controller: null, options: options || null, ended: false, delivering: false, pullWaiting: false };
		var stream = new ReadableStream({
			type: 'bytes',
			start: function(controller) {
				record.controller = controller;
				__streamReadables[streamId] = new WeakRef(record);
				__streamRegistry.register(record, streamId, record);
				var buf = __streamBuffered[streamId];
				if (buf) {
					delete __streamBuffered[streamId];
					__streamDeliver(record, buf);
				}
			},
			// A read waits for data: take what Go read ahead, or have Go
			// deliver the next data it reads.
			pull: function() {
				if (!(streamId in __streamReadables)) return;
				if (record.delivering) {
					record.pullWaiting = true;
					return;
				}
				var chunks = __streamPull(record);
				if (chunks) __streamDeliver(record, chunks);
			},
			cancel: function(reason) {
				__streamForget(streamId);
				__streamEnded(record);
				var options = record.options;
				if (options && typeof options.cancel === 'function') options.cancel(reason);
				__go_stream_cancel(streamId);
			}
		});
		__streamRecords.set(stream, record);
		return stream;
	};

	// Pump a JS ReadableStream into a js2go managed stream.
	// Used for HTTP server streaming responses.
	globalThis.__streamPumpToGo = function(stream, streamId) {
		var reader = stream.getReader();
		function pump() {
			return reader.read().then(function(result) {
				if (result.done) {
					__go_stream_close(streamId);
					return;
				}
				var chunk = result.value;
				// Bytes go to Go as they are; anything else as its string.
				if (!ArrayBuffer.isView(chunk) && !(chunk instanceof ArrayBuffer)) chunk = String(chunk);
				__go_stream_write(streamId, chunk);
				return pump();
			}).catch(function(err) {
				// The stream errored (or Go cancelled it): the consumer must
				// not take what it got for the whole body.
				__go_stream_cancel(streamId);
			});
		}
		pump();
	};
})();
`
}

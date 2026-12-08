package ramune

import (
	"context"
	"encoding/base64"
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
}

type streamChunk struct {
	Data string `json:"data"`           // base64-encoded binary data
	Done bool   `json:"done,omitempty"` // true when stream ended
	Err  string `json:"err,omitempty"`  // error message
	// The code and errno of an error that has them (streamCodedError).
	ErrCode string `json:"errCode,omitempty"`
	Errno   int    `json:"errno,omitempty"`
	Timing  any    `json:"timing,omitempty"`
}

// streamCodedError is an error a script sees with a code and an errno, as
// Node's errors carry them: a zlib error of a fetch body's decoder.
type streamCodedError interface {
	streamErrorCode() (code string, errno int)
}

func newStreamManager() *streamManager {
	return &streamManager{
		streams: make(map[int]*managedStream),
		nextID:  1,
	}
}

// createGoToJS creates a go2js stream that reads from an io.Reader in a
// background goroutine and pushes chunks to the event queue.
func (sm *streamManager) createGoToJS(reader io.Reader) int {
	return sm.createGoToJSWithTerminal(reader, nil)
}

// createGoToJSWithTerminal is createGoToJS with metadata attached to the
// terminal chunk. terminalValue runs in the reader goroutine at end of body.
func (sm *streamManager) createGoToJSWithTerminal(reader io.Reader, terminalValue func() any) int {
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
	}
	sm.streams[id] = s
	sm.mu.Unlock()

	const highWaterMark = 8 // max buffered chunks before backpressure

	go func() {
		defer func() {
			if c, ok := reader.(io.Closer); ok {
				c.Close()
			}
		}()
		buf := make([]byte, 32768) // 32KB chunks
		for {
			// Backpressure: wait if too many chunks are buffered.
			for {
				s.mu.Lock()
				n := len(s.chunks)
				s.mu.Unlock()
				if n < highWaterMark {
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
				encoded := base64.StdEncoding.EncodeToString(buf[:n])
				s.mu.Lock()
				s.chunks = append(s.chunks, streamChunk{Data: encoded})
				s.mu.Unlock()
				if sm.wakeFn != nil {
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
		var coded streamCodedError
		if errors.As(err, &coded) {
			chunk.ErrCode, chunk.Errno = coded.streamErrorCode()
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
		if len(s.chunks) > 0 {
			chunks := s.chunks
			s.chunks = nil
			if s.cancelled {
				chunks = terminalValuesOnly(chunks)
			}
			if len(chunks) > 0 {
				all = append(all, idChunks{id: id, chunks: chunks})
			}
			// Signal backpressure relief.
			if s.drain != nil {
				select {
				case s.drain <- struct{}{}:
				default:
				}
			}
		}
		// A finished stream's chunks are all taken now.
		if s.finished {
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

func (sm *streamManager) hasActive() bool {
	if sm == nil {
		return false
	}
	sm.mu.Lock()
	n := len(sm.streams)
	sm.mu.Unlock()
	return n > 0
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

	if err := r.registerFuncLocked("__go_stream_file", func(args []any) (any, error) {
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
	// Decode base64 to Uint8Array.
	function __b64toBytes(b64) {
		var binary;
		if (typeof atob === 'function') {
			binary = atob(b64);
		} else {
			var chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
			var str = b64.replace(/=+$/, '');
			binary = '';
			for (var k = 0; k < str.length; k += 4) {
				var a = chars.indexOf(str[k]), b2 = chars.indexOf(str[k+1]);
				var c = str.length > k+2 ? chars.indexOf(str[k+2]) : 64;
				var d = str.length > k+3 ? chars.indexOf(str[k+3]) : 64;
				binary += String.fromCharCode((a<<2)|(b2>>4));
				if (c !== 64) binary += String.fromCharCode(((b2&15)<<4)|(c>>2));
				if (d !== 64) binary += String.fromCharCode(((c&3)<<6)|d);
			}
		}
		var bytes = new Uint8Array(binary.length);
		for (var j = 0; j < binary.length; j++) bytes[j] = binary.charCodeAt(j);
		return bytes;
	}

	// The records of go2js streams' ReadableStreams that Go still delivers
	// chunks to, by stream ID.
	var __streamReadables = {};
	// Chunks that arrive before their stream's ReadableStream exists.
	var __streamBuffered = {};
	// The record of each ReadableStream __streamCreateReadable made:
	// {streamId, controller, options, closePending, ended}.
	var __streamRecords = new WeakMap();

	// The error a failed read errors the stream with: the options' error
	// for it, or an Error with the Go error's message.
	function __streamReadError(record, chunk) {
		var options = record.options;
		if (options && typeof options.error === 'function') return options.error(chunk);
		return new Error(chunk.err);
	}

	// Deliver nothing more from Go to a stream.
	function __streamForget(streamId) {
		delete __streamReadables[streamId];
		delete __streamBuffered[streamId];
	}

	// The stream stopped being readable: it closed, errored or was
	// cancelled. Tell its options' end, once.
	function __streamEnded(record) {
		if (record.ended) return;
		record.ended = true;
		record.closePending = false;
		var options = record.options;
		if (options && typeof options.end === 'function') options.end();
	}

	// Close a stream whose queue is empty.
	function __streamClose(record) {
		try { record.controller.close(); } catch(e) {}
		__streamEnded(record);
	}

	// Deliver chunks to a stream. After the last one the stream closes once
	// its queue is empty: at once, or when the reader takes the last queued
	// chunk (pull). Until then it stays readable, as a stream whose close was
	// requested does, and its record knows when it stops being readable.
	function __streamDeliver(record, chunks) {
		var controller = record.controller;
		for (var i = 0; i < chunks.length; i++) {
			var chunk = chunks[i];
			if (chunk.err) {
				__streamForget(record.streamId);
				try { controller.error(__streamReadError(record, chunk)); } catch(e) {}
				__streamEnded(record);
				return;
			}
			if (chunk.done) {
				__streamForget(record.streamId);
				// desiredSize is the high-water mark, 1, less the queued chunks.
				if (controller.desiredSize > 0) __streamClose(record);
				else record.closePending = true;
				return;
			}
			if (chunk.data) {
				try { controller.enqueue(__b64toBytes(chunk.data)); } catch(e) {}
			}
		}
	}

	// Error a go2js stream's ReadableStream that is still readable with
	// reason, and stop its Go side: the fetch standard's "error a
	// ReadableStream" for a response body that fetch's abort steps error.
	globalThis.__streamAbort = function(stream, reason) {
		var record = __streamRecords.get(stream);
		if (!record || record.ended) return;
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
			var terminalChunks = eventsMap[id];
			for (var t = 0; t < terminalChunks.length; t++) {
				var terminal = terminalChunks[t];
				if (terminal.timing && globalThis.__ramuneWebInternal && typeof globalThis.__ramuneWebInternal.markResourceTiming === 'function') {
					globalThis.__ramuneWebInternal.markResourceTiming(terminal.timing);
					delete terminal.timing;
				}
			}
			var record = __streamReadables[id];
			if (!record) {
				// Buffer chunks until the stream's ReadableStream exists. A
				// cancelled stream's chunks carry only its terminal value.
				var chunks = eventsMap[id];
				for (var k = 0; k < chunks.length; k++) {
					var chunk = chunks[k];
					if (!chunk.data && !chunk.done && !chunk.err) continue;
					if (!__streamBuffered[id]) __streamBuffered[id] = [];
					__streamBuffered[id].push(chunk);
				}
				continue;
			}
			__streamDeliver(record, eventsMap[id]);
		}
	};

	// Create a ReadableStream backed by a go2js managed stream. options may
	// give error(chunk), the error a failed read errors the stream with;
	// cancel(reason), called when the script cancels the stream; and end(),
	// called once when the stream stops being readable: it closed, errored
	// or was cancelled.
	globalThis.__streamCreateReadable = function(streamId, options) {
		var record = { streamId: streamId, controller: null, options: options || null, closePending: false, ended: false };
		var stream = new ReadableStream({
			start: function(controller) {
				record.controller = controller;
				__streamReadables[streamId] = record;
				var buf = __streamBuffered[streamId];
				if (buf) {
					delete __streamBuffered[streamId];
					__streamDeliver(record, buf);
				}
			},
			pull: function() {
				if (record.closePending) __streamClose(record);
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

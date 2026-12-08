//go:build darwin || linux

package ramune

import (
	"errors"
	"math"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/i2y/ramune/internal/llhttp"
)

// http_parser_node.go is the Go half of Ramune's port of Node.js v26.14.0's
// src/node_http_parser.cc: its Parser and ConnectionsList classes, over
// internal/llhttp, the translation of llhttp 9.4.4 that Node bundles.
// nodebinding/http_parser.js is the other half: the HTTPParser and
// ConnectionsList objects, the argument checks, the stream listener of
// consume(), and the JavaScript callbacks.
//
// node_http_parser.cc calls the parser object's callbacks (kOnHeaders,
// kOnHeadersComplete, ...) from llhttp's callbacks, in the middle of an
// execute. Here the same callbacks call the binding's dispatcher, a
// JavaScript function that reads the callback where Node's Parser reads it
// and calls it (httpParser.dispatch). The dispatcher also keeps
// CachedCallback's internal fields; the parser knows when the one of
// kOnHeadersComplete holds a function, which on_headers_complete must know
// before it flushes and resets its headers.

// The dispatcher's requests: the parser object's callbacks, TrackHeaderPair's
// read of its maxHeaderPairs, and CachedCallback's of kOnHeadersComplete.
const (
	httpCallMessageBegin     = 0
	httpCallHeaders          = 1
	httpCallHeadersComplete  = 2
	httpCallBody             = 3
	httpCallMessageComplete  = 4
	httpReadMaxHeaderPairs   = 5
	httpCacheHeadersComplete = 6
)

// What a request of the dispatcher did.
type httpCallStatus int

const (
	httpCalled      httpCallStatus = iota // the callback ran, and the result is its value
	httpNotFunction                       // the callback is not a function
	httpThrew                             // the callback threw
)

const (
	// Any more fields than this will be flushed into JS.
	httpMaxHeaderFieldsCount = 32
	// Maximum size of chunk extensions.
	httpMaxChunkExtensionsSize = 16384
	httpMaxBufferedBodySize    = 64 * 1024
	// The default of --max-http-header-size.
	httpDefaultMaxHeaderSize = 16 * 1024
)

// The lenient flags of initialize().
const (
	httpLenientHeaders                = 1 << 0
	httpLenientChunkedLength          = 1 << 1
	httpLenientKeepAlive              = 1 << 2
	httpLenientTransferEncoding       = 1 << 3
	httpLenientVersion                = 1 << 4
	httpLenientDataAfterClose         = 1 << 5
	httpLenientOptionalLFAfterCR      = 1 << 6
	httpLenientOptionalCRLFAfterChunk = 1 << 7
	httpLenientOptionalCRBeforeLF     = 1 << 8
	httpLenientSpacesAfterChunkSize   = 1 << 9
	httpLenientHeaderValueRelaxed     = 1 << 10
)

// nodeHTTPParserManager holds a Runtime's parsers and connection lists. Only
// the engine goroutine uses it.
type nodeHTTPParserManager struct {
	r        *Runtime
	parsers  map[int]*nodeHTTPParser
	lists    map[int]*nodeConnectionsList
	nextID   int
	dispatch *JSFunc
}

// httpParserLink is node_http_parser.cc's ParserListNode: a node of an
// intrusive doubly linked list, linked to itself when it is in no list.
type httpParserLink struct {
	prev, next *httpParserLink
	parser     *nodeHTTPParser
}

func (l *httpParserLink) init(p *nodeHTTPParser) {
	l.prev, l.next, l.parser = l, l, p
}

func (l *httpParserLink) remove() {
	l.prev.next = l.next
	l.next.prev = l.prev
	l.prev, l.next = l, l
}

// pushBack appends node at the tail of the list headed by l, unlinking it
// from any list it is in.
func (l *httpParserLink) pushBack(node *httpParserLink) {
	node.remove()
	node.prev = l.prev
	node.next = l
	l.prev.next = node
	l.prev = node
}

// nodeConnectionsList is node_http_parser.cc's ConnectionsList.
type nodeConnectionsList struct {
	id int
	// all and active head the lists of the parsers; active is ordered by
	// lastMessageStart, as a parser is appended right after it is set.
	all, active httpParserLink
}

func (c *nodeConnectionsList) push(p *nodeHTTPParser)       { c.all.pushBack(&p.allNode) }
func (c *nodeConnectionsList) pop(p *nodeHTTPParser)        { p.allNode.remove() }
func (c *nodeConnectionsList) pushActive(p *nodeHTTPParser) { c.active.pushBack(&p.activeNode) }
func (c *nodeConnectionsList) popActive(p *nodeHTTPParser)  { p.activeNode.remove() }

// nodeHTTPParser is node_http_parser.cc's Parser.
type nodeHTTPParser struct {
	m      *nodeHTTPParserManager
	id     int
	parser llhttp.Parser

	// The header fields and values, the URL and the status message of the
	// message being parsed: node_http_parser.cc's StringPtrs, which keep
	// pointers into the data until an execute ends and copies after. These
	// are copies from the start.
	fields        [httpMaxHeaderFieldsCount][]byte
	values        [httpMaxHeaderFieldsCount][]byte
	url           []byte
	statusMessage []byte
	numFields     int
	numValues     int

	haveFlushed  bool
	gotException bool
	isBeingFreed bool

	// current is the data of the execute that is running (current_buffer_),
	// which data callbacks must see.
	current []byte

	// pendingBody is the body that on_body buffers until FlushBody.
	pendingBody []byte

	headersCompleted     bool
	headerPairs          int
	maxHeaderPairs       float64
	pendingPause         bool
	receivedData         bool
	headerNread          uint64
	chunkExtensionsNread uint64
	maxHTTPHeaderSize    uint64
	lastMessageStart     uint64

	// headersCompleteCached is whether CachedCallback's internal field of
	// kOnHeadersComplete holds a function, which it does until Init or
	// Free clears it.
	headersCompleteCached bool

	list       *nodeConnectionsList
	allNode    httpParserLink
	activeNode httpParserLink
}

// httpParserSettings is node_http_parser.cc's Parser::settings: each
// callback runs its Parser member through Proxy::Raw.
var httpParserSettings = &llhttp.Settings{
	OnMessageBegin:        httpProxy((*nodeHTTPParser).onMessageBegin),
	OnURL:                 httpDataProxy((*nodeHTTPParser).onURL),
	OnStatus:              httpDataProxy((*nodeHTTPParser).onStatus),
	OnHeaderField:         httpDataProxy((*nodeHTTPParser).onHeaderField),
	OnHeaderValue:         httpDataProxy((*nodeHTTPParser).onHeaderValue),
	OnChunkExtensionName:  httpDataProxy((*nodeHTTPParser).onChunkExtension),
	OnChunkExtensionValue: httpDataProxy((*nodeHTTPParser).onChunkExtension),
	OnHeadersComplete:     httpProxy((*nodeHTTPParser).onHeadersComplete),
	OnBody:                httpDataProxy((*nodeHTTPParser).onBody),
	OnMessageComplete:     httpProxy((*nodeHTTPParser).onMessageComplete),
	OnChunkHeader:         httpProxy((*nodeHTTPParser).onChunkHeader),
	OnChunkComplete:       httpProxy((*nodeHTTPParser).onChunkComplete),
}

// httpProxy is Proxy::Raw for a callback without data.
func httpProxy(member func(*nodeHTTPParser) int) func(*llhttp.Parser) int {
	return func(p *llhttp.Parser) int {
		h := p.Data.(*nodeHTTPParser)
		if h.isBeingFreed {
			return 0
		}
		rv := member(h)
		if rv == 0 {
			rv = h.maybePause()
		}
		return rv
	}
}

// httpDataProxy is Proxy::Raw for a callback with data, which must lie in
// the data of the execute that runs (IsInCurrentBuffer): a nested execute
// that stops in the middle of a span leaves llhttp's span in the nested
// call's data.
func httpDataProxy(member func(*nodeHTTPParser, []byte) int) func(*llhttp.Parser, []byte) int {
	return func(p *llhttp.Parser, at []byte) int {
		h := p.Data.(*nodeHTTPParser)
		if h.isBeingFreed {
			return 0
		}
		if !h.isInCurrentBuffer(at) {
			p.SetErrorReason("HPE_REENTRANT_EXECUTE:Parser re-entered in the middle of data")
			return int(llhttp.ErrUser)
		}
		rv := member(h, at)
		if rv == 0 {
			rv = h.maybePause()
		}
		return rv
	}
}

// isInCurrentBuffer is IsInCurrentBuffer: whether at lies in the data of
// the execute that runs.
func (h *nodeHTTPParser) isInCurrentBuffer(at []byte) bool {
	begin := uintptr(unsafe.Pointer(unsafe.SliceData(h.current)))
	pos := uintptr(unsafe.Pointer(unsafe.SliceData(at)))
	n := uintptr(len(h.current))
	return pos >= begin && pos-begin <= n && uintptr(len(at)) <= n-(pos-begin)
}

func (h *nodeHTTPParser) maybePause() int {
	if !h.pendingPause {
		return 0
	}
	h.pendingPause = false
	h.parser.SetErrorReason("Paused in callback")
	return int(llhttp.ErrPaused)
}

// call makes the dispatcher's request kind for the parser, with args.
func (h *nodeHTTPParser) call(kind int, args ...any) (float64, httpCallStatus) {
	dispatch := h.m.dispatch
	if dispatch == nil {
		return 0, httpNotFunction
	}
	all := make([]any, 0, len(args)+2)
	all = append(all, float64(kind), float64(h.id))
	all = append(all, args...)
	ret, err := dispatch.callLocked(all...)
	if err != nil {
		// The dispatcher catches what the callbacks throw; an error here is
		// the runtime's, such as a closed Runtime.
		return 0, httpThrew
	}
	switch v := ret.(type) {
	case float64:
		return v, httpCalled
	case int64:
		return float64(v), httpCalled
	case int:
		return float64(v), httpCalled
	case bool:
		if v {
			return 0, httpThrew
		}
	}
	return 0, httpNotFunction
}

func (h *nodeHTTPParser) onMessageBegin() int {
	h.numFields, h.numValues = 0, 0
	h.headersCompleted = false
	h.chunkExtensionsNread = 0
	h.receivedData = true
	h.lastMessageStart = uvHrtime()
	h.url = h.url[:0]
	h.statusMessage = h.statusMessage[:0]
	h.maxHeaderPairs = -1

	if h.list != nil {
		h.list.pushActive(h)
	}

	// An exception of kOnMessageBegin does not stop the parser: the
	// binding throws it once the execute returns, as V8 keeps it pending.
	h.call(httpCallMessageBegin)
	return 0
}

func (h *nodeHTTPParser) onURL(at []byte) int {
	if rv := h.trackHeader(len(at)); rv != 0 {
		return rv
	}
	h.url = append(h.url, at...)
	return 0
}

func (h *nodeHTTPParser) onStatus(at []byte) int {
	if rv := h.trackHeader(len(at)); rv != 0 {
		return rv
	}
	h.statusMessage = append(h.statusMessage, at...)
	return 0
}

func (h *nodeHTTPParser) onHeaderField(at []byte) int {
	if rv := h.trackHeader(len(at)); rv != 0 {
		return rv
	}
	if h.numFields == h.numValues {
		// start of new field name
		if rv := h.trackHeaderPair(); rv != 0 {
			return rv
		}
		h.numFields++
		if h.numFields == httpMaxHeaderFieldsCount {
			// ran out of space - flush to javascript land
			h.flush()
			h.numFields = 1
			h.numValues = 0
		}
		h.fields[h.numFields-1] = h.fields[h.numFields-1][:0]
	}
	h.fields[h.numFields-1] = append(h.fields[h.numFields-1], at...)
	return 0
}

func (h *nodeHTTPParser) onHeaderValue(at []byte) int {
	if rv := h.trackHeader(len(at)); rv != 0 {
		return rv
	}
	if h.numValues != h.numFields {
		// start of new header value
		h.numValues++
		h.values[h.numValues-1] = h.values[h.numValues-1][:0]
	}
	h.values[h.numValues-1] = append(h.values[h.numValues-1], at...)
	return 0
}

func (h *nodeHTTPParser) onHeadersComplete() int {
	h.headersCompleted = true
	h.headerNread = 0

	if !h.headersCompleteCached {
		v, status := h.call(httpCacheHeadersComplete)
		if status != httpCalled || v == 0 {
			return 0
		}
		h.headersCompleteCached = true
	}

	// The arguments of parserOnHeadersComplete in lib/_http_common.js:
	// versionMajor, versionMinor, headers, method, url, statusCode,
	// statusMessage, upgrade, shouldKeepAlive; nil is undefined.
	var headers, url, method, statusCode, statusMessage any
	if h.haveFlushed {
		// Slow case, flush remaining headers.
		h.flush()
	} else {
		// Fast case, pass headers and URL to JS land.
		headers = h.createHeaders()
		if h.parser.Type() == llhttp.TypeRequest {
			url = latin1ToString(h.url)
		}
	}

	h.numFields, h.numValues = 0, 0
	h.headerPairs = 0
	h.maxHeaderPairs = -1

	if h.parser.Type() == llhttp.TypeRequest {
		method = float64(h.parser.Method())
	}
	if h.parser.Type() == llhttp.TypeResponse {
		statusCode = float64(h.parser.StatusCode())
		statusMessage = latin1ToString(h.statusMessage)
	}

	// The binding converts the result as IntegerValue and static_cast<int>.
	val, status := h.call(httpCallHeadersComplete,
		float64(h.parser.HTTPMajor()), float64(h.parser.HTTPMinor()),
		headers, method, url, statusCode, statusMessage,
		h.parser.Upgrade(), h.parser.ShouldKeepAlive())
	if status != httpCalled {
		h.gotException = true
		return -1
	}
	return int(val)
}

func (h *nodeHTTPParser) onBody(at []byte) int {
	if len(at) == 0 {
		return 0
	}
	if len(h.pendingBody)+len(at) > httpMaxBufferedBodySize && !h.flushBody() {
		h.parser.SetErrorReason("HPE_JS_EXCEPTION:JS Exception")
		return int(llhttp.ErrUser)
	}
	h.pendingBody = append(h.pendingBody, at...)
	return 0
}

// flushBody is FlushBody: the body buffered so far goes to kOnBody.
func (h *nodeHTTPParser) flushBody() bool {
	if len(h.pendingBody) == 0 {
		return true
	}
	body := h.pendingBody
	h.pendingBody = nil
	if h.gotException {
		return true
	}
	if _, status := h.call(httpCallBody, body); status == httpThrew {
		h.gotException = true
		return false
	}
	return true
}

func (h *nodeHTTPParser) onMessageComplete() int {
	if !h.flushBody() {
		return -1
	}
	if h.list != nil {
		h.list.popActive(h)
	}
	h.lastMessageStart = 0

	if h.numFields != 0 {
		h.flush() // Flush trailing HTTP headers.
	}
	h.headerPairs = 0

	if _, status := h.call(httpCallMessageComplete); status == httpThrew {
		h.gotException = true
		return -1
	}
	return 0
}

func (h *nodeHTTPParser) onChunkExtension(at []byte) int {
	h.chunkExtensionsNread += uint64(len(at))
	if h.chunkExtensionsNread > httpMaxChunkExtensionsSize {
		h.parser.SetErrorReason("HPE_CHUNK_EXTENSIONS_OVERFLOW:Chunk extensions overflow")
		return int(llhttp.ErrUser)
	}
	return 0
}

// onChunkHeader resets nread for the next chunk and also the extensions
// counter.
func (h *nodeHTTPParser) onChunkHeader() int {
	h.headerNread = 0
	h.chunkExtensionsNread = 0
	return 0
}

// onChunkComplete resets nread for the next chunk.
func (h *nodeHTTPParser) onChunkComplete() int {
	h.headerNread = 0
	return 0
}

// createHeaders is CreateHeaders: the field names and the values without
// their trailing spaces and tabs, as Latin-1 strings.
func (h *nodeHTTPParser) createHeaders() jsArray {
	headers := make(jsArray, 0, h.numValues*2)
	for i := 0; i < h.numValues; i++ {
		value := h.values[i]
		for len(value) > 0 && (value[len(value)-1] == ' ' || value[len(value)-1] == '\t') {
			value = value[:len(value)-1]
		}
		headers = append(headers, latin1ToString(h.fields[i]), latin1ToString(value))
	}
	return headers
}

// flush is Flush: the headers so far and the URL go to kOnHeaders.
func (h *nodeHTTPParser) flush() {
	_, status := h.call(httpCallHeaders, h.createHeaders(), latin1ToString(h.url))
	if status == httpNotFunction {
		return
	}
	if status == httpThrew {
		h.gotException = true
	}
	h.url = h.url[:0]
	h.haveFlushed = true
}

func (h *nodeHTTPParser) init(t llhttp.Type, maxHTTPHeaderSize uint64, lenientFlags uint32) {
	h.parser.Init(t, httpParserSettings)
	h.parser.Data = h
	// ClearCachedCallbacks
	h.headersCompleteCached = false

	if lenientFlags&httpLenientHeaders != 0 {
		h.parser.SetLenientHeaders(true)
	}
	if lenientFlags&httpLenientChunkedLength != 0 {
		h.parser.SetLenientChunkedLength(true)
	}
	if lenientFlags&httpLenientKeepAlive != 0 {
		h.parser.SetLenientKeepAlive(true)
	}
	if lenientFlags&httpLenientTransferEncoding != 0 {
		h.parser.SetLenientTransferEncoding(true)
	}
	if lenientFlags&httpLenientVersion != 0 {
		h.parser.SetLenientVersion(true)
	}
	if lenientFlags&httpLenientDataAfterClose != 0 {
		h.parser.SetLenientDataAfterClose(true)
	}
	if lenientFlags&httpLenientOptionalLFAfterCR != 0 {
		h.parser.SetLenientOptionalLFAfterCR(true)
	}
	if lenientFlags&httpLenientOptionalCRLFAfterChunk != 0 {
		h.parser.SetLenientOptionalCRLFAfterChunk(true)
	}
	if lenientFlags&httpLenientOptionalCRBeforeLF != 0 {
		h.parser.SetLenientOptionalCRBeforeLF(true)
	}
	if lenientFlags&httpLenientSpacesAfterChunkSize != 0 {
		h.parser.SetLenientSpacesAfterChunkSize(true)
	}
	if lenientFlags&httpLenientHeaderValueRelaxed != 0 {
		h.parser.SetLenientHeaderValueRelaxed(true)
	}

	h.headerNread = 0
	h.url = h.url[:0]
	h.statusMessage = h.statusMessage[:0]
	h.numFields, h.numValues = 0, 0
	h.haveFlushed = false
	h.gotException = false
	h.isBeingFreed = false
	h.headersCompleted = false
	h.maxHTTPHeaderSize = maxHTTPHeaderSize
	h.headerPairs = 0
	h.maxHeaderPairs = -1
}

func (h *nodeHTTPParser) trackHeader(n int) int {
	h.headerNread += uint64(n)
	if h.headerNread >= h.maxHTTPHeaderSize {
		h.parser.SetErrorReason("HPE_HEADER_OVERFLOW:Header overflow")
		return int(llhttp.ErrUser)
	}
	return 0
}

func (h *nodeHTTPParser) trackHeaderPair() int {
	if h.parser.Type() != llhttp.TypeRequest {
		return 0
	}
	h.headerPairs += 2
	if h.maxHeaderPairs < 0 {
		v, ok := h.readMaxHeaderPairs()
		if !ok {
			h.gotException = true
			return -1
		}
		h.maxHeaderPairs = v
	}
	if h.maxHeaderPairs > 0 && float64(h.headerPairs) > h.maxHeaderPairs {
		h.parser.SetErrorReason("HPE_HEADER_OVERFLOW:Header overflow")
		return int(llhttp.ErrUser)
	}
	return 0
}

// readMaxHeaderPairs reads the object's maxHeaderPairs: the number when it
// is a positive number, else 0; false when reading it threw.
func (h *nodeHTTPParser) readMaxHeaderPairs() (float64, bool) {
	v, status := h.call(httpReadMaxHeaderPairs)
	if status == httpThrew {
		return 0, false
	}
	return v, true
}

// httpExecuteResult is what execute and finish return to the binding.
// node_http_parser.cc's Execute returns the bytes parsed, a parse error, or
// nothing when a callback threw (the binding throws its exception).
func (h *nodeHTTPParser) execute(data []byte, finish bool) any {
	// A callback can run JS that executes the parser again, for example by
	// pushing data into the socket synchronously. Restore the caller's
	// buffer afterwards so that its own callbacks are checked against it.
	outer := h.current
	h.current = data
	h.gotException = false

	var err llhttp.Errno
	if finish {
		err = h.parser.Finish()
	} else {
		err = h.parser.Execute(data)
	}

	// Deliver buffered body spans while `data` is still alive.
	h.flushBody()

	// Calculate bytes read and resume after Upgrade/CONNECT pause.
	nread := len(data)
	if err != llhttp.ErrOK {
		nread = h.parser.ErrorPos()
		if nread < 0 {
			// llhttp_get_error_pos(&parser_) - data with both null.
			nread = 0
		}
		// This isn't a real pause, just a way to stop parsing early.
		if err == llhttp.ErrPausedUpgrade {
			err = llhttp.ErrOK
			h.parser.ResumeAfterUpgrade()
		}
	}

	// Apply pending pause.
	if h.pendingPause {
		h.pendingPause = false
		h.parser.Pause()
	}

	h.current = outer

	// If there was an exception in one of the callbacks.
	if h.gotException {
		return nil
	}

	// If there was a parse error in one of the callbacks.
	if !h.parser.Upgrade() && err != llhttp.ErrOK {
		reason := h.parser.ErrorReason()
		var code string
		if err == llhttp.ErrUser {
			colon := strings.IndexByte(reason, ':')
			code, reason = reason[:colon], reason[colon+1:]
		} else {
			code = err.Name()
		}
		return jsArray{float64(nread), code, reason}
	}

	// No return value is needed for `Finish()`.
	if finish {
		return nil
	}
	return float64(nread)
}

// expired is ConnectionsList::Expired: the active parsers whose headers or
// request took longer than the timeouts, in milliseconds, which it takes off
// the active list.
func (c *nodeConnectionsList) expired(headersTimeoutMs, requestTimeoutMs uint32) jsArray {
	headersTimeout := uint64(headersTimeoutMs) * 1000000
	requestTimeout := uint64(requestTimeoutMs) * 1000000
	if headersTimeout == 0 && requestTimeout == 0 {
		return jsArray{}
	} else if requestTimeout > 0 && headersTimeout > requestTimeout {
		headersTimeout, requestTimeout = requestTimeout, headersTimeout
	}

	now := uvHrtime()
	var headersDeadline, requestDeadline uint64
	if headersTimeout > 0 && now > headersTimeout {
		headersDeadline = now - headersTimeout
	}
	if requestTimeout > 0 && now > requestTimeout {
		requestDeadline = now - requestTimeout
	}
	if headersDeadline == 0 && requestDeadline == 0 {
		return jsArray{}
	}

	result := jsArray{}
	node := c.active.next
	for node != &c.active {
		p := node.parser
		node = node.next
		// Check for expiration.
		if (!p.headersCompleted && headersDeadline > 0 && p.lastMessageStart < headersDeadline) ||
			(requestDeadline > 0 && p.lastMessageStart < requestDeadline) {
			result = append(result, float64(p.id))
			p.activeNode.remove()
		}
	}
	return result
}

// uvHrtime is libuv's uv_hrtime: the monotonic clock in nanoseconds, from
// an arbitrary time in the past (CLOCK_MONOTONIC, which on macOS counts the
// time asleep, as libuv's mach_continuous_time does).
func uvHrtime() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return uint64(monotonicNanoseconds())
	}
	return uint64(ts.Sec)*1e9 + uint64(ts.Nsec)
}

// latin1ToString is V8's OneByteString: each byte is the code point of a
// character.
func latin1ToString(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) * 2)
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

func (m *nodeHTTPParserManager) parser(args []any, i int) *nodeHTTPParser {
	return m.parsers[goFuncIntArg(args, i)]
}

// native is the binding's native: native(op, ...).
func (m *nodeHTTPParserManager) native(args []any) (any, error) {
	op := goFuncStringArg(args, 0)
	switch op {
	case "dispatch":
		fn, _ := goFuncArg(args, 1).(*JSFunc)
		if m.dispatch != nil {
			m.dispatch.Close()
		}
		m.dispatch = fn
		return nil, nil
	case "methods":
		return httpMethodNames(llhttp.Methods), nil
	case "allMethods":
		return httpMethodNames(llhttp.AllMethods), nil
	case "new":
		m.nextID++
		h := &nodeHTTPParser{m: m, id: m.nextID, maxHeaderPairs: -1}
		h.allNode.init(h)
		h.activeNode.init(h)
		h.parser.Data = h
		m.parsers[h.id] = h
		return float64(h.id), nil
	case "close":
		// delete parser: its list nodes leave their lists.
		if h := m.parser(args, 1); h != nil {
			h.allNode.remove()
			h.activeNode.remove()
			delete(m.parsers, h.id)
		}
		return nil, nil
	case "remove":
		if h := m.parser(args, 1); h != nil {
			h.isBeingFreed = true
			if h.list != nil {
				h.list.pop(h)
				h.list.popActive(h)
			}
		}
		return nil, nil
	case "initialize":
		// initialize(id, type, maxHeaderSize, lenientFlags, listID)
		h := m.parser(args, 1)
		if h == nil {
			return nil, nil
		}
		// The binding passes --max-http-header-size for 0.
		maxHeaderSize := uint64(httpDefaultMaxHeaderSize)
		if f, ok := goFuncArg(args, 3).(float64); ok && f >= 1 {
			maxHeaderSize = math.MaxUint64
			if f < math.MaxUint64 {
				maxHeaderSize = uint64(f)
			}
		}
		lenient := uint32(goFuncIntArg(args, 4))
		h.init(llhttp.Type(goFuncIntArg(args, 2)), maxHeaderSize, lenient)
		if list := m.lists[goFuncIntArg(args, 5)]; list != nil {
			h.list = list
			h.receivedData = false
			// This protects from a DoS attack where an attacker establishes
			// the connection without sending any data on applications where
			// server.timeout is left to the default value of zero.
			h.lastMessageStart = uvHrtime()
			list.push(h)
			list.pushActive(h)
		} else {
			h.list = nil
		}
		return nil, nil
	case "execute":
		// execute(id, data)
		h := m.parser(args, 1)
		if h == nil {
			return nil, nil
		}
		data := goFuncBytesArg(args, 2)
		if data == nil {
			data = []byte{}
		}
		return h.execute(data, false), nil
	case "finish":
		if h := m.parser(args, 1); h != nil {
			return h.execute(nil, true), nil
		}
		return nil, nil
	case "free":
		// ClearCachedCallbacks
		if h := m.parser(args, 1); h != nil {
			h.headersCompleteCached = false
		}
		return nil, nil
	case "pause":
		if h := m.parser(args, 1); h != nil {
			h.parser.Pause()
		}
		return nil, nil
	case "resume":
		if h := m.parser(args, 1); h != nil {
			h.parser.Resume()
		}
		return nil, nil
	case "listNew":
		m.nextID++
		c := &nodeConnectionsList{id: m.nextID}
		c.all.init(nil)
		c.active.init(nil)
		m.lists[c.id] = c
		return float64(c.id), nil
	case "listDelete":
		if c := m.lists[goFuncIntArg(args, 1)]; c != nil {
			// The parsers' nodes stay linked to each other, as when
			// ConnectionsList's destructor runs before its parsers'.
			for n := c.all.next; n != &c.all; {
				next := n.next
				n.parser.list = nil
				n = next
			}
			for n := c.active.next; n != &c.active; {
				next := n.next
				n.parser.list = nil
				n = next
			}
			c.all.remove()
			c.active.remove()
			delete(m.lists, c.id)
		}
		return nil, nil
	case "listAll", "listIdle", "listActive":
		c := m.lists[goFuncIntArg(args, 1)]
		result := jsArray{}
		if c == nil {
			return result, nil
		}
		head := &c.all
		if op == "listActive" {
			head = &c.active
		}
		for n := head.next; n != head; n = n.next {
			p := n.parser
			if op == "listIdle" && p.lastMessageStart != 0 && p.receivedData {
				continue
			}
			result = append(result, float64(p.id))
		}
		return result, nil
	case "listExpired":
		c := m.lists[goFuncIntArg(args, 1)]
		if c == nil {
			return jsArray{}, nil
		}
		return c.expired(uint32(goFuncIntArg(args, 2)), uint32(goFuncIntArg(args, 3))), nil
	}
	return nil, errors.New("unknown http_parser native op " + op)
}

func httpMethodNames(methods []llhttp.Method) jsArray {
	names := make(jsArray, len(methods))
	for i, method := range methods {
		names[i] = llhttp.MethodName(method)
	}
	return names
}

// installNodeHTTPParserLocked registers the native of the http_parser
// binding.
func (r *Runtime) installNodeHTTPParserLocked() error {
	m := &nodeHTTPParserManager{r: r, parsers: map[int]*nodeHTTPParser{}, lists: map[int]*nodeConnectionsList{}}
	return r.registerFuncLocked("__go_http_parser", m.native)
}

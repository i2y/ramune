package ramune

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WithFetch installs fetch(), backed by Go's net/http, with the Fetch and
// File API classes it uses. NodeCompat() and WithWinterTC() install it too.
// A script reaches only the hosts the Runtime's Permissions allow.
func WithFetch() Option {
	return func(c *config) { c.withFetch = true }
}

// fetchManager tracks in-flight streaming fetch requests.
type fetchManager struct {
	// undici's timeouts, which the fetches have.
	connectTimeout, headersTimeout, bodyTimeout time.Duration

	mu       sync.Mutex
	requests map[int]*fetchRequest
	// The cancel functions of response bodies still being read, by request.
	bodies map[int]context.CancelFunc
	events []fetchEvent
	nextID int
	wakeFn func()
}

type fetchRequest struct {
	id       int
	cancel   context.CancelFunc
	streamID int
}

type fetchEvent struct {
	ID         int         `json:"id"`
	Status     int         `json:"status,omitempty"`
	StatusText string      `json:"statusText,omitempty"`
	Headers    [][2]string `json:"headers,omitempty"`
	StreamID   int         `json:"streamId,omitempty"`
	Err        string      `json:"err,omitempty"`
	// A network error's cause, as undici's.
	Cause      *fetchCause        `json:"cause,omitempty"`
	Redirected bool               `json:"redirected,omitempty"`
	URL        string             `json:"url,omitempty"`
	Timing     *fetchTimingReport `json:"timing,omitempty"`
}

// fetchConnectionTiming is the connection timing info of one HTTP request
// hop. Fetch's redirect handling resets it for the next hop.
// https://fetch.spec.whatwg.org/#connection-timing-info
type fetchConnectionTiming struct {
	domainLookupStart time.Time
	domainLookupEnd   time.Time
	connectStart      time.Time
	connectEnd        time.Time
	secureStart       time.Time
	alpn              string
	reused            bool
}

// fetchTimingInfo is a fetch timing info as net/http and httptrace can
// observe it. Times are Go monotonic-clock readings until a report converts
// them to the Runtime's High Resolution Time clock.
// https://fetch.spec.whatwg.org/#fetch-timing-info
type fetchTimingInfo struct {
	mu                 sync.Mutex
	start              time.Time
	redirectStart      time.Time
	redirectEnd        time.Time
	postRedirectStart  time.Time
	requestStart       time.Time
	firstInterimStart  time.Time
	firstResponseByte  time.Time
	finalResponseStart time.Time
	saw1xx             bool
	conn               *fetchConnectionTiming
	encodedBodySize    uint64
	decodedBodySize    uint64
}

func newFetchTimingInfo(start time.Time) *fetchTimingInfo {
	return &fetchTimingInfo{
		start:             start,
		postRedirectStart: start,
		conn:              &fetchConnectionTiming{},
	}
}

// noteRedirect records step 16 and step 17 of HTTP-redirect fetch and starts
// timing the next hop.
// https://fetch.spec.whatwg.org/#http-redirect-fetch
func (t *fetchTimingInfo) noteRedirect(at time.Time) {
	t.mu.Lock()
	if t.redirectStart.IsZero() {
		t.redirectStart = t.start
	}
	t.redirectEnd = at
	t.postRedirectStart = at
	t.conn = &fetchConnectionTiming{}
	t.requestStart = time.Time{}
	t.firstInterimStart = time.Time{}
	t.firstResponseByte = time.Time{}
	t.finalResponseStart = time.Time{}
	t.saw1xx = false
	t.mu.Unlock()
}

func (t *fetchTimingInfo) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) {
			now := time.Now()
			t.mu.Lock()
			if t.conn.domainLookupStart.IsZero() {
				t.conn.domainLookupStart = now
			}
			t.mu.Unlock()
		},
		DNSDone: func(httptrace.DNSDoneInfo) {
			now := time.Now()
			t.mu.Lock()
			t.conn.domainLookupEnd = now
			t.mu.Unlock()
		},
		ConnectStart: func(_, _ string) {
			now := time.Now()
			t.mu.Lock()
			if t.conn.connectStart.IsZero() {
				t.conn.connectStart = now
			}
			t.mu.Unlock()
		},
		ConnectDone: func(_, _ string, err error) {
			if err != nil {
				return
			}
			now := time.Now()
			t.mu.Lock()
			t.conn.connectEnd = now
			t.mu.Unlock()
		},
		TLSHandshakeStart: func() {
			now := time.Now()
			t.mu.Lock()
			if t.conn.secureStart.IsZero() {
				t.conn.secureStart = now
			}
			t.mu.Unlock()
		},
		TLSHandshakeDone: func(state tls.ConnectionState, err error) {
			if err != nil || state.NegotiatedProtocol == "" {
				return
			}
			t.mu.Lock()
			t.conn.alpn = state.NegotiatedProtocol
			t.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			now := time.Now()
			t.mu.Lock()
			t.conn.reused = info.Reused
			// The request starts once the connection that carries it is
			// available. httptrace has no hook immediately before the first
			// write; GotConn is the last hook before it.
			t.requestStart = now
			t.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			now := time.Now()
			t.mu.Lock()
			if t.firstResponseByte.IsZero() {
				t.firstResponseByte = now
			}
			t.mu.Unlock()
		},
		Got1xxResponse: func(_ int, _ textproto.MIMEHeader) error {
			now := time.Now()
			t.mu.Lock()
			t.saw1xx = true
			if t.firstInterimStart.IsZero() {
				if t.firstResponseByte.IsZero() {
					t.firstInterimStart = now
				} else {
					t.firstInterimStart = t.firstResponseByte
				}
			}
			t.mu.Unlock()
			return nil
		},
	}
}

func (t *fetchTimingInfo) addEncoded(n int) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	t.encodedBodySize += uint64(n)
	t.mu.Unlock()
}

func (t *fetchTimingInfo) addDecoded(n int) {
	if n <= 0 {
		return
	}
	t.mu.Lock()
	t.decodedBodySize += uint64(n)
	t.mu.Unlock()
}

// noteFinalResponse records the final network-response start time. With no
// interim response it is GotFirstResponseByte; after one, net/http exposes no
// first-byte hook for the final response, so the return of RoundTrip, after
// its headers, is the closest observable point.
// https://fetch.spec.whatwg.org/#ref-for-final-network-response-start-time
func (t *fetchTimingInfo) noteFinalResponse(at time.Time, proto, alpn string) {
	t.mu.Lock()
	if t.saw1xx || t.firstResponseByte.IsZero() {
		t.finalResponseStart = at
	} else {
		t.finalResponseStart = t.firstResponseByte
	}
	if alpn != "" {
		t.conn.alpn = alpn
	} else if t.conn.alpn == "" {
		switch {
		case strings.HasPrefix(proto, "HTTP/2"):
			t.conn.alpn = "h2"
		case strings.HasPrefix(proto, "HTTP/3"):
			t.conn.alpn = "h3"
		default:
			t.conn.alpn = "http/1.1"
		}
	}
	t.mu.Unlock()
}

type fetchConnectionTimingReport struct {
	DomainLookupStart     float64 `json:"domainLookupStart"`
	DomainLookupEnd       float64 `json:"domainLookupEnd"`
	ConnectStart          float64 `json:"connectStart"`
	ConnectEnd            float64 `json:"connectEnd"`
	SecureConnectionStart float64 `json:"secureConnectionStart"`
	ALPN                  string  `json:"alpn"`
}

type fetchTimingReport struct {
	Name                          string                       `json:"name"`
	StartTime                     float64                      `json:"startTime"`
	RedirectStartTime             float64                      `json:"redirectStartTime"`
	RedirectEndTime               float64                      `json:"redirectEndTime"`
	PostRedirectStartTime         float64                      `json:"postRedirectStartTime"`
	FinalNetworkRequestStartTime  float64                      `json:"finalNetworkRequestStartTime"`
	FirstInterimResponseStartTime float64                      `json:"firstInterimResponseStartTime"`
	FinalNetworkResponseStartTime float64                      `json:"finalNetworkResponseStartTime"`
	EndTime                       float64                      `json:"endTime"`
	Connection                    *fetchConnectionTimingReport `json:"connection,omitempty"`
	ServerTiming                  []string                     `json:"serverTiming,omitempty"`
	EncodedBodySize               uint64                       `json:"encodedBodySize"`
	DecodedBodySize               uint64                       `json:"decodedBodySize"`
	ContentTypeHeader             string                       `json:"contentTypeHeader,omitempty"`
	ContentEncoding               string                       `json:"contentEncoding"`
	ResponseStatus                uint16                       `json:"responseStatus"`
}

// timingReport converts timingInfo to milliseconds on the Runtime's High
// Resolution Time clock. opaque applies create an opaque timing info, which a
// network error uses: only its start and end survive.
// https://fetch.spec.whatwg.org/#create-an-opaque-timing-info
func (r *Runtime) timingReport(t *fetchTimingInfo, name string, end time.Time, status uint16,
	contentTypeHeader, contentEncoding string, serverTiming []string, opaque bool) *fetchTimingReport {
	t.mu.Lock()
	defer t.mu.Unlock()
	if opaque {
		return &fetchTimingReport{
			Name:                  name,
			StartTime:             r.highResolutionTimestamp(t.start),
			PostRedirectStartTime: r.highResolutionTimestamp(t.start),
			EndTime:               r.highResolutionTimestamp(end),
			ContentEncoding:       "",
		}
	}
	report := &fetchTimingReport{
		Name:                          name,
		StartTime:                     r.highResolutionTimestamp(t.start),
		RedirectStartTime:             r.highResolutionTimestamp(t.redirectStart),
		RedirectEndTime:               r.highResolutionTimestamp(t.redirectEnd),
		PostRedirectStartTime:         r.highResolutionTimestamp(t.postRedirectStart),
		FinalNetworkRequestStartTime:  r.highResolutionTimestamp(t.requestStart),
		FirstInterimResponseStartTime: r.highResolutionTimestamp(t.firstInterimStart),
		FinalNetworkResponseStartTime: r.highResolutionTimestamp(t.finalResponseStart),
		EndTime:                       r.highResolutionTimestamp(end),
		ServerTiming:                  serverTiming,
		EncodedBodySize:               t.encodedBodySize,
		DecodedBodySize:               t.decodedBodySize,
		ContentTypeHeader:             contentTypeHeader,
		ContentEncoding:               contentEncoding,
		ResponseStatus:                status,
	}
	if t.conn != nil {
		conn := *t.conn
		// Clamp a connection that was established before this fetch (or
		// before the final post-redirect fetch) to the post-redirect start
		// time, as clamp and coarsen connection timing info requires.
		// https://fetch.spec.whatwg.org/#clamp-and-coarsen-connection-timing-info
		if conn.reused || conn.connectStart.Before(t.postRedirectStart) {
			conn.domainLookupStart = t.postRedirectStart
			conn.domainLookupEnd = t.postRedirectStart
			conn.connectStart = t.postRedirectStart
			conn.connectEnd = t.postRedirectStart
			conn.secureStart = t.postRedirectStart
		} else {
			if conn.domainLookupStart.IsZero() {
				conn.domainLookupStart = conn.connectStart
			}
			if conn.domainLookupEnd.IsZero() {
				conn.domainLookupEnd = conn.domainLookupStart
			}
			if conn.connectEnd.IsZero() {
				conn.connectEnd = conn.connectStart
			}
		}
		report.Connection = &fetchConnectionTimingReport{
			DomainLookupStart:     r.highResolutionTimestamp(conn.domainLookupStart),
			DomainLookupEnd:       r.highResolutionTimestamp(conn.domainLookupEnd),
			ConnectStart:          r.highResolutionTimestamp(conn.connectStart),
			ConnectEnd:            r.highResolutionTimestamp(conn.connectEnd),
			SecureConnectionStart: r.highResolutionTimestamp(conn.secureStart),
			ALPN:                  conn.alpn,
		}
	}
	return report
}

type countingFetchBodyReader struct {
	reader io.Reader
	add    func(int)
}

func (r *countingFetchBodyReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.add(n)
	return n, err
}

// timedFetchBody counts the decoded bytes the response stream delivers and
// reports the end of the body, normally or because reading failed or was
// canceled, exactly once.
type timedFetchBody struct {
	reader io.Reader
	closer io.Closer
	timing *fetchTimingInfo
	done   func()
	once   sync.Once
}

func (b *timedFetchBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.timing.addDecoded(n)
	if err != nil {
		b.finish()
		if err != io.EOF {
			err = &fetchBodyError{err}
		}
	}
	return n, err
}

func (b *timedFetchBody) Close() error {
	err := b.closer.Close()
	b.finish()
	return err
}

func (b *timedFetchBody) finish() {
	b.once.Do(b.done)
}

func contentCodings(values []string) []string {
	var out []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			coding := strings.ToLower(strings.TrimSpace(part))
			if coding != "" {
				out = append(out, coding)
			}
		}
	}
	return out
}

// filteredContentEncoding is the content encoding of response body info,
// given the response's codings: none, "multiple", the one coding when fetch
// removes it from bodies, or "@unknown".
// https://fetch.spec.whatwg.org/#response-body-info
func filteredContentEncoding(codings []string) string {
	switch {
	case len(codings) == 0:
		return ""
	case len(codings) > 1:
		return "multiple"
	case fetchCodingSupported(codings[0]):
		return codings[0]
	}
	return "@unknown"
}

// wrapFetchResponseBody counts the encoded bytes of a response body, removes
// the codings decoders lists, and counts the decoded bytes.
func wrapFetchResponseBody(raw io.ReadCloser, decoders []string, timing *fetchTimingInfo, done func()) io.ReadCloser {
	var body io.Reader = &countingFetchBodyReader{reader: raw, add: timing.addEncoded}
	body = decodeFetchBody(body, decoders)
	return &timedFetchBody{reader: body, closer: raw, timing: timing, done: done}
}

func newFetchManager() *fetchManager {
	return &fetchManager{
		connectTimeout: fetchConnectTimeout,
		headersTimeout: fetchHeadersTimeout,
		bodyTimeout:    fetchBodyTimeout,
		requests:       make(map[int]*fetchRequest),
		bodies:         make(map[int]context.CancelFunc),
		nextID:         1,
	}
}

func (fm *fetchManager) processEvents(r *Runtime) {
	if fm == nil {
		return
	}
	fm.mu.Lock()
	if len(fm.events) == 0 {
		fm.mu.Unlock()
		return
	}
	events := fm.events
	fm.events = nil
	fm.mu.Unlock()

	data, _ := json.Marshal(events)
	r.execLocked("if(typeof __fetchDeliverHeaders==='function')__fetchDeliverHeaders(" + string(data) + ")")
}

// hasActive reports whether fetch has work the event loop waits for:
// requests in flight, or events it has not delivered yet. A request that
// fails at once removes itself before the loop delivers its event.
// hasActive reports whether a fetch keeps the event loop running: its
// request, until its response's event is delivered. Whether its body does
// is its stream's (streamManager.hasActive).
func (fm *fetchManager) hasActive() bool {
	if fm == nil {
		return false
	}
	fm.mu.Lock()
	n := len(fm.requests) + len(fm.events)
	fm.mu.Unlock()
	return n > 0
}

// cancelRequest aborts a fetch: the request, or the body of its response.
func (fm *fetchManager) cancelRequest(id int) {
	fm.mu.Lock()
	req, ok := fm.requests[id]
	bodyCancel := fm.bodies[id]
	fm.mu.Unlock()
	if ok && req.cancel != nil {
		req.cancel()
	}
	if bodyCancel != nil {
		bodyCancel()
	}
}

func (fm *fetchManager) removeRequest(id int) {
	fm.mu.Lock()
	delete(fm.requests, id)
	fm.mu.Unlock()
}

func (fm *fetchManager) closeAll() {
	if fm == nil {
		return
	}
	fm.mu.Lock()
	for id, req := range fm.requests {
		if req.cancel != nil {
			req.cancel()
		}
		delete(fm.requests, id)
	}
	for id, cancel := range fm.bodies {
		cancel()
		delete(fm.bodies, id)
	}
	fm.mu.Unlock()
}

// installFetch sets up the fetch polyfill. Must be called with rt.mu held.
func (r *Runtime) installFetch() error {
	r.fetchMgr = newFetchManager()
	r.fetchMgr.wakeFn = r.Wake

	// Legacy sync fetch for simple cases.
	if err := r.registerFuncLocked("__go_http_request", func(args []any) (any, error) {
		return goHTTPRequest(r.perms, r.bytePayloads, args)
	}); err != nil {
		return err
	}

	// Streaming fetch: starts request in goroutine, delivers headers via events.
	if err := r.registerFuncLocked("__go_http_request_streaming", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("fetch: URL and options required")
		}
		url, _ := args[0].(string)
		optsRaw, _ := args[1].(string)

		var opts struct {
			Method   string      `json:"method"`
			Headers  [][2]string `json:"headers"`
			Redirect string      `json:"redirect"`
			Cache    string      `json:"cache"`
			Timeout  float64     `json:"timeout"`
			// The id of a js2go stream the script pumps the body into.
			BodyStream int `json:"bodyStream"`
			// The path of a Bun.file() body.
			BodyFile string `json:"bodyFile"`
		}
		if optsRaw != "" {
			if err := json.Unmarshal([]byte(optsRaw), &opts); err != nil {
				return nil, fmt.Errorf("fetch: options: %w", err)
			}
		}
		// A buffered body: text is sent as UTF-8, bytes (a Uint8Array,
		// which arrives as a []byte copy) as they are.
		var body io.Reader
		if len(args) > 2 {
			switch b := args[2].(type) {
			case string:
				body = strings.NewReader(b)
			case []byte:
				body = bytes.NewReader(b)
			}
		}
		if opts.BodyStream != 0 {
			stream, err := r.streamMgr.reader(opts.BodyStream)
			if err != nil {
				return nil, fmt.Errorf("fetch: %w", err)
			}
			body = stream
		}
		if opts.Method == "" {
			opts.Method = "GET"
		}
		if opts.Redirect == "" {
			opts.Redirect = "follow"
		}
		// The fetch starts when the script calls it: this callback is the
		// first synchronous step of Ramune's network fetch.
		// https://fetch.spec.whatwg.org/#fetching
		fetchStart := time.Now()
		timing := newFetchTimingInfo(fetchStart)
		// A timeout the script gives covers the whole exchange, body
		// included. Each fetch also has undici's timeouts (fetchTimers,
		// fetchIdleBody), which cancel its context with their errors.
		fm := r.fetchMgr
		var ctx context.Context = context.Background()
		stopDeadline := func() {}
		if opts.Timeout > 0 {
			ctx, stopDeadline = context.WithTimeout(ctx, time.Duration(opts.Timeout)*time.Millisecond)
		}
		ctx, cancelCause := context.WithCancelCause(ctx)
		cancel := func() {
			cancelCause(nil)
			stopDeadline()
		}
		timers := &fetchTimers{cancel: cancelCause, connectTimeout: fm.connectTimeout, headersTimeout: fm.headersTimeout}
		ctx = httptrace.WithClientTrace(ctx, timing.trace())
		ctx = httptrace.WithClientTrace(ctx, timers.trace())

		fm.mu.Lock()
		reqID := fm.nextID
		fm.nextID++
		fr := &fetchRequest{id: reqID, cancel: cancel}
		fm.requests[reqID] = fr
		fm.mu.Unlock()

		go func() {
			reportable := false
			fail := func(err error) {
				event := fetchEvent{ID: reqID, Err: err.Error(), Cause: newFetchCause(err)}
				// A network error is reported with opaque timing info: the
				// entry keeps the fetch's start and end and no network detail.
				// https://fetch.spec.whatwg.org/#fetch-response-handover
				if reportable {
					event.Timing = r.timingReport(timing, url, time.Now(), 0, "", "", nil, true)
				}
				fm.mu.Lock()
				fm.events = append(fm.events, event)
				delete(fm.requests, reqID)
				fm.mu.Unlock()
				if fm.wakeFn != nil {
					fm.wakeFn()
				}
			}
			// cancel is this goroutine's until the response body takes it.
			bodyOwnsCancel := false
			defer func() {
				timers.disarm()
				if !bodyOwnsCancel {
					cancel()
				}
			}()

			bodyReader := body
			if opts.BodyFile != "" {
				if err := r.perms.CheckRead(opts.BodyFile); err != nil {
					fail(err)
					return
				}
				f, err := os.Open(opts.BodyFile)
				if err != nil {
					fail(err)
					return
				}
				defer f.Close()
				bodyReader = f
			}

			req, err := http.NewRequestWithContext(ctx, opts.Method, url, bodyReader)
			if err != nil {
				fail(err)
				return
			}
			reportable = req.URL.Scheme == "http" || req.URL.Scheme == "https"
			if err := r.perms.CheckNet(urlAddress(req.URL)); err != nil {
				fail(err)
				return
			}
			for _, h := range opts.Headers {
				req.Header.Add(h[0], h[1])
			}
			// The fetch standard's defaults for headers the script did not
			// set: Accept in fetch's step 12, Accept-Language in step 13
			// (a user agent should send one; "*" as node and deno do), and
			// in HTTP-network-or-cache fetch the default User-Agent value,
			// which HTML makes navigator.userAgent's. Go's transport would
			// otherwise send its own User-Agent and no Accept.
			// https://fetch.spec.whatwg.org/#fetching
			setDefaultHeader(req.Header, "Accept", "*/*")
			setDefaultHeader(req.Header, "Accept-Language", "*")
			setDefaultHeader(req.Header, "User-Agent", userAgent)
			setFetchCacheHeaders(req.Header, opts.Cache)
			// HTTP-network-or-cache fetch: a Range request asks for the
			// identity coding, since a part of an encoded body cannot be
			// decoded; any other request without Accept-Encoding gets the
			// codings fetch decodes. Go's transport then neither asks for
			// gzip nor decodes the body itself.
			if _, ok := req.Header["Range"]; ok {
				if values := req.Header.Values("Accept-Encoding"); len(values) != 0 {
					req.Header.Set("Accept-Encoding", strings.Join(values, ", ")+", identity")
				} else {
					req.Header.Set("Accept-Encoding", "identity")
				}
			}
			setDefaultHeader(req.Header, "Accept-Encoding", fetchAcceptEncoding(req.URL.Scheme))
			// Ramune keeps no HTTP cache: HTTP-network-or-cache fetch then
			// makes every request a no-store one after the header steps above,
			// so even an only-if-cached request goes to the network.

			client := &http.Client{}

			// Redirect handling.
			redirected := false
			finalURL := url
			switch opts.Redirect {
			case "manual":
				client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
					return http.ErrUseLastResponse
				}
			case "error":
				client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
					return errFetchUnexpectedRedirect
				}
			default: // "follow"
				// HTTP-redirect fetch: the location must be an HTTP(S) URL,
				// the request may be redirected 20 times, and main fetch
				// checks the new URL's port.
				client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
					if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
						return errFetchRedirectScheme
					}
					if len(via) > fetchMaxRedirects {
						return errFetchRedirectCount
					}
					if fetchPortBlocked(req.URL.Scheme, req.URL.Port()) {
						return errFetchBadPort
					}
					if err := r.perms.CheckNet(urlAddress(req.URL)); err != nil {
						return err
					}
					timing.noteRedirect(time.Now())
					redirected = true
					finalURL = req.URL.String()
					return nil
				}
			}

			// Main fetch: a request for a bad port is a network error, and
			// so is a redirect to one.
			if fetchPortBlocked(req.URL.Scheme, req.URL.Port()) {
				fail(errFetchBadPort)
				return
			}
			resp, err := client.Do(req)
			timers.disarm()
			if err != nil {
				if timeout := fetchTimeoutCause(ctx); timeout != nil {
					err = timeout
				} else {
					err = timers.attemptsError(err)
				}
				fail(err)
				return
			}
			tlsProtocol := ""
			if resp.TLS != nil {
				tlsProtocol = resp.TLS.NegotiatedProtocol
			}
			timing.noteFinalResponse(time.Now(), resp.Proto, tlsProtocol)
			// The body loses its content codings; the headers keep them, as
			// they arrived.
			decoders, err := fetchBodyDecoders(opts.Method, resp.StatusCode, resp.Header)
			if err != nil {
				resp.Body.Close()
				fail(err)
				return
			}
			contentEncoding := filteredContentEncoding(contentCodings(resp.Header.Values("Content-Encoding")))
			contentTypeHeader := resp.Header.Get("Content-Type")
			serverTiming := append([]string(nil), resp.Header.Values("Server-Timing")...)

			// createGoToJS spawns a reader goroutine that reads the body
			// and closes it when done (EOF or cancel). Closing reports the
			// end of the body and queues the resource timing entry.
			bodyOwnsCancel = true
			fm.mu.Lock()
			fm.bodies[reqID] = cancel
			fm.mu.Unlock()
			idleBody := &fetchIdleBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancelCause, timeout: fm.bodyTimeout}
			responseBody := wrapFetchResponseBody(idleBody, decoders, timing, func() {
				cancel()
				fm.mu.Lock()
				delete(fm.bodies, reqID)
				fm.mu.Unlock()
			})
			var terminalValue func() any
			if reportable {
				terminalValue = func() any {
					return r.timingReport(timing, finalURL, time.Now(), uint16(resp.StatusCode), contentTypeHeader, contentEncoding, serverTiming, false)
				}
			}
			actualStreamID := r.streamMgr.createGoToJSWithTerminal(responseBody, terminalValue)

			fm.mu.Lock()
			fr.streamID = actualStreamID
			fm.mu.Unlock()

			// Every field line, so that each Set-Cookie value stays a header.
			var respHeaders [][2]string
			for k, values := range resp.Header {
				name := strings.ToLower(k)
				for _, v := range values {
					respHeaders = append(respHeaders, [2]string{name, v})
				}
			}

			fm.mu.Lock()
			fm.events = append(fm.events, fetchEvent{
				ID:     reqID,
				Status: resp.StatusCode,
				// resp.Status is "200 OK"; statusText is the reason phrase.
				StatusText: strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)+" "),
				Headers:    respHeaders,
				StreamID:   actualStreamID,
				Redirected: redirected,
				URL:        finalURL,
			})
			fm.mu.Unlock()
			if fm.wakeFn != nil {
				fm.wakeFn()
			}

			// Clean up immediately — the go2js stream goroutine handles reading.
			fm.removeRequest(reqID)
		}()

		return float64(reqID), nil
	}); err != nil {
		return err
	}

	// Abort a streaming fetch request.
	if err := r.registerFuncLocked("__go_fetch_abort", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("fetch_abort: id required")
		}
		id := int(args[0].(float64))
		r.fetchMgr.cancelRequest(id)
		return nil, nil
	}); err != nil {
		return err
	}

	return r.execLocked(fetchJSSource())
}

// urlAddress is the host and port a request to u connects to: the port of
// u, or the default port of its scheme.
// setDefaultHeader sets name, given in canonical form, to value unless the
// request's headers already have that name.
func setDefaultHeader(h http.Header, name, value string) {
	if _, ok := h[name]; !ok {
		h.Set(name, value)
	}
}

// setFetchCacheHeaders adds the headers HTTP-network-or-cache fetch adds for
// a request's cache mode: a conditional request in the default mode is a
// no-store one, no-cache asks for revalidation with Cache-Control: max-age=0,
// and no-store and reload ask caches on the way not to answer, with Pragma
// and Cache-Control: no-cache. Headers the script set stay.
// https://fetch.spec.whatwg.org/#http-network-or-cache-fetch
func setFetchCacheHeaders(h http.Header, mode string) {
	if mode == "default" {
		for _, name := range []string{"If-Modified-Since", "If-None-Match", "If-Unmodified-Since", "If-Match", "If-Range"} {
			if _, ok := h[name]; ok {
				mode = "no-store"
				break
			}
		}
	}
	switch mode {
	case "no-cache":
		setDefaultHeader(h, "Cache-Control", "max-age=0")
	case "no-store", "reload":
		setDefaultHeader(h, "Pragma", "no-cache")
		setDefaultHeader(h, "Cache-Control", "no-cache")
	}
}

func urlAddress(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// goHTTPRequest performs a synchronous HTTP request (legacy path) to a host
// perms allows, following redirects only to hosts it allows.
func goHTTPRequest(perms *Permissions, payloads *bytePayloadStore, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("fetch: URL required")
	}
	url, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("fetch: URL must be string")
	}

	method := "GET"
	headers := make(map[string]string)

	if len(args) > 1 {
		if optsRaw, ok := args[1].(string); ok && optsRaw != "" {
			var opts struct {
				Method  string            `json:"method"`
				Headers map[string]string `json:"headers"`
			}
			json.Unmarshal([]byte(optsRaw), &opts)
			if opts.Method != "" {
				method = opts.Method
			}
			if opts.Headers != nil {
				headers = opts.Headers
			}
		}
	}

	var bodyReader io.Reader
	if len(args) > 2 {
		if body, ok := args[2].([]byte); ok && len(body) > 0 {
			bodyReader = bytes.NewReader(body)
		}
	}

	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	if err := perms.CheckNet(urlAddress(req.URL)); err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("stopped after 10 redirects")
		}
		return perms.CheckNet(urlAddress(req.URL))
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	respHeaders := make(map[string]string)
	for k := range resp.Header {
		respHeaders[strings.ToLower(k)] = resp.Header.Get(k)
	}

	result := map[string]any{
		"status":      resp.StatusCode,
		"statusText":  resp.Status,
		"headers":     respHeaders,
		"bodyPayload": payloads.add(respBody),
	}
	out, _ := json.Marshal(result)
	return string(out), nil
}

func fetchJSSource() string {
	return `
(function() {
	if (typeof globalThis.fetch !== 'undefined') return;

	// Pending streaming fetch requests: reqId -> {resolve, reject, signal, onAbort}
	var __fetchPending = {};
	function __fetchSettle(reqId) {
		var pending = __fetchPending[reqId];
		if (!pending) return null;
		delete __fetchPending[reqId];
		pending.signal.removeEventListener('abort', pending.onAbort);
		return pending;
	}

	// undici's errors, which some causes are.
	class SocketError extends Error {}
	class ConnectTimeoutError extends Error {}
	class HeadersTimeoutError extends Error {}
	class BodyTimeoutError extends Error {}

	// lib/internal/errors.js's NodeAggregateError, the error of a connection
	// to a host each of whose addresses failed: an AggregateError of their
	// errors, whose code is the first one's.
	class NodeAggregateError extends AggregateError {
		constructor(errors, message) {
			super(errors, message);
			this.code = errors[0]?.code;
		}
		get ['constructor']() {
			return AggregateError;
		}
	}

	// The cause Go describes (fetchCause): an Error, or one of undici's
	// errors, with the own properties Node's have.
	function __fetchCause(description) {
		if (description.class === 'AggregateError') {
			var errors = [];
			var list = description.errors || [];
			for (var k = 0; k < list.length; k++) errors.push(__fetchCause(list[k]));
			return new NodeAggregateError(errors);
		}
		var Class = Error;
		switch (description.class) {
		case 'SocketError': Class = SocketError; break;
		case 'ConnectTimeoutError': Class = ConnectTimeoutError; break;
		case 'HeadersTimeoutError': Class = HeadersTimeoutError; break;
		case 'BodyTimeoutError': Class = BodyTimeoutError; break;
		}
		var cause = description.message !== undefined ? new Class(description.message) : new Class();
		var props = description.props || [];
		for (var i = 0; i < props.length; i++) cause[props[i][0]] = props[i][1];
		return cause;
	}

	// A network error, as fetch rejects with it: the fetch standard's
	// TypeError, with undici's message and the failure as its cause.
	function __fetchNetworkError(cause) {
		return new TypeError('fetch failed', { cause: typeof cause === 'string' ? new Error(cause) : cause });
	}

	// The error a response body that fails to arrive or to decode errors
	// with: the fetch standard's TypeError, with undici's message and the
	// failure as its cause.
	// https://fetch.spec.whatwg.org/#http-network-fetch
	function __fetchBodyError(chunk) {
		return new TypeError('terminated', { cause: chunk.cause ? __fetchCause(chunk.cause) : new Error(chunk.err) });
	}

	// A response body nobody can read any more is collected, and the abort
	// steps of its fetch go with it.
	var __fetchBodyRegistry = new FinalizationRegistry(function(held) {
		held.signal.removeEventListener('abort', held.onAbort);
	});

	// Resolve a fetch with its response. While the body is readable,
	// fetch()'s abort steps stay: aborting the request's signal stops the
	// request and errors the body with the signal's reason. They hold the
	// body weakly, as undici holds the response.
	// https://fetch.spec.whatwg.org/#fetch-method
	function __fetchRespond(internal, ev, pending) {
		var signal = pending.signal;
		var bodyRef = null;
		var onAbort = function() {
			__go_fetch_abort(ev.id);
			var body = bodyRef.deref();
			if (body !== undefined) __streamAbort(body, signal.reason);
		};
		var held = { signal: signal, onAbort: onAbort };
		var ended = false;
		// The body is a ReadableStream backed by the go2js stream.
		var bodyStream = __streamCreateReadable(ev.streamId, {
			error: __fetchBodyError,
			// Cancelling the body aborts the fetch (its cancelAlgorithm).
			cancel: function() { __go_fetch_abort(ev.id); },
			end: function() {
				ended = true;
				signal.removeEventListener('abort', onAbort);
				__fetchBodyRegistry.unregister(held);
			}
		});
		var resp = internal.createFetchResponse(bodyStream, ev.status, ev.statusText || '', ev.headers || [], ev.url || '', !!ev.redirected);
		if (resp.body !== bodyStream) {
			try { bodyStream.cancel(); } catch (e) {}
		} else if (!ended) {
			bodyRef = new WeakRef(bodyStream);
			signal.addEventListener('abort', onAbort);
			__fetchBodyRegistry.register(bodyStream, held, held);
		}
		pending.resolve(resp);
	}

	// Deliver response heads and errors from Go. A network error carries the
	// resource timing report of its fetch; a response's report comes with the
	// last chunk of its body (__streamDeliverChunks).
	globalThis.__fetchDeliverHeaders = function(events) {
		var internal = globalThis.__ramuneWebInternal;
		for (var i = 0; i < events.length; i++) {
			var ev = events[i];
			var pending = __fetchSettle(ev.id);
			if (!pending) {
				// The fetch was aborted before its response arrived.
				if (ev.streamId) __streamDiscard(ev.streamId);
				continue;
			}
			if (ev.err) {
				pending.reject(__fetchNetworkError(ev.cause ? __fetchCause(ev.cause) : ev.err));
				if (ev.timing && typeof internal.markResourceTiming === 'function') internal.markResourceTiming(ev.timing);
				continue;
			}
			__fetchRespond(internal, ev, pending);
		}
	};

	// https://fetch.spec.whatwg.org/#fetch-method
	globalThis.fetch = function fetch(input, init) {
		var request;
		try {
			request = new Request(input, init);
		} catch (e) {
			return Promise.reject(e);
		}
		var signal = request.signal;
		if (signal.aborted) return Promise.reject(signal.reason);

		var internal = globalThis.__ramuneWebInternal;
		// Scheme fetch: only an HTTP(S) URL goes to the network. A data:
		// URL's response is its contents, a blob: URL's the Blob the URL
		// named when the request parsed it; the other schemes are network
		// errors, with undici's messages.
		// https://fetch.spec.whatwg.org/#scheme-fetch
		var scheme = request.url.slice(0, request.url.indexOf(':') + 1);
		switch (scheme) {
		case 'http:':
		case 'https:':
			break;
		case 'blob:':
			var blobResponse = internal.fetchBlobURL(request);
			if (typeof blobResponse === 'string') return Promise.reject(__fetchNetworkError(blobResponse));
			return Promise.resolve(blobResponse);
		case 'data:':
			var dataResponse = internal.fetchDataURL(request.url);
			if (dataResponse === null) return Promise.reject(__fetchNetworkError('failed to fetch the data URL'));
			return Promise.resolve(dataResponse);
		case 'about:':
			return Promise.reject(__fetchNetworkError('about scheme is not supported'));
		case 'file:':
			return Promise.reject(__fetchNetworkError('not implemented... yet...'));
		default:
			return Promise.reject(__fetchNetworkError('unknown scheme'));
		}
		var snapshot = internal.bodySnapshot(request);
		var body = null, bodyStream = 0, bodyFile = '';
		if (snapshot.kind === 'text') body = snapshot.text;
		else if (snapshot.kind === 'bytes') body = snapshot.bytes;
		else if (snapshot.kind === 'file') bodyFile = snapshot.fileObj._path;
		else if (snapshot.kind === 'stream') bodyStream = __go_stream_create_js2go();

		var timeout = (init !== undefined && init !== null && init.timeout) || 0;
		var optsJSON = JSON.stringify({
			method: request.method,
			headers: internal.headerPairs(request),
			redirect: request.redirect,
			cache: request.cache,
			timeout: timeout,
			bodyStream: bodyStream,
			bodyFile: bodyFile
		});
		var reqId = __go_http_request_streaming(request.url, optsJSON, body);
		if (bodyStream) __streamPumpToGo(snapshot.stream, bodyStream);

		return new Promise(function(resolve, reject) {
			var onAbort = function() {
				__go_fetch_abort(reqId);
				var pending = __fetchSettle(reqId);
				if (pending) pending.reject(signal.reason);
			};
			__fetchPending[reqId] = { resolve: resolve, reject: reject, signal: signal, onAbort: onAbort };
			signal.addEventListener('abort', onAbort);
		});
	};
})();
`
}

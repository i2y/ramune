package ramune

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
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

// fetchBody is the body of a fetch response: closing it, which the go2js
// stream does when the body ends or is cancelled, ends the request's context.
type fetchBody struct {
	io.ReadCloser
	done func()
}

func (b *fetchBody) Close() error {
	err := b.ReadCloser.Close()
	b.done()
	return err
}

type fetchEvent struct {
	ID         int         `json:"id"`
	Status     int         `json:"status,omitempty"`
	StatusText string      `json:"statusText,omitempty"`
	Headers    [][2]string `json:"headers,omitempty"`
	StreamID   int         `json:"streamId,omitempty"`
	Err        string      `json:"err,omitempty"`
	Redirected bool        `json:"redirected,omitempty"`
	URL        string      `json:"url,omitempty"`
}

func newFetchManager() *fetchManager {
	return &fetchManager{
		requests: make(map[int]*fetchRequest),
		bodies:   make(map[int]context.CancelFunc),
		nextID:   1,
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
		return goHTTPRequest(r.perms, args)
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
		// A timeout the script gives covers the whole exchange, body
		// included; without one, only the wait for the response headers is
		// limited, to 30 seconds, so that long bodies (event streams) work.
		var ctx context.Context
		var cancel context.CancelFunc
		if opts.Timeout > 0 {
			ctx, cancel = context.WithTimeout(context.Background(), time.Duration(opts.Timeout)*time.Millisecond)
		} else {
			ctx, cancel = context.WithCancel(context.Background())
		}

		fm := r.fetchMgr
		fm.mu.Lock()
		reqID := fm.nextID
		fm.nextID++
		fr := &fetchRequest{id: reqID, cancel: cancel}
		fm.requests[reqID] = fr
		fm.mu.Unlock()

		go func() {
			fail := func(err error) {
				fm.mu.Lock()
				fm.events = append(fm.events, fetchEvent{ID: reqID, Err: err.Error()})
				delete(fm.requests, reqID)
				fm.mu.Unlock()
				if fm.wakeFn != nil {
					fm.wakeFn()
				}
			}
			// cancel is this goroutine's until the response body takes it.
			bodyOwnsCancel := false
			defer func() {
				if !bodyOwnsCancel {
					cancel()
				}
			}()
			if opts.Timeout <= 0 {
				headerTimer := time.AfterFunc(30*time.Second, cancel)
				defer headerTimer.Stop()
			}

			bodyReader := body
			if opts.BodyFile != "" {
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
			if err := r.perms.CheckNet(urlAddress(req.URL)); err != nil {
				fail(err)
				return
			}
			for _, h := range opts.Headers {
				req.Header.Add(h[0], h[1])
			}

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
					return fmt.Errorf("redirect not allowed")
				}
			default: // "follow"
				client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
					if len(via) >= 10 {
						return fmt.Errorf("too many redirects")
					}
					if err := r.perms.CheckNet(urlAddress(req.URL)); err != nil {
						return err
					}
					redirected = true
					finalURL = req.URL.String()
					return nil
				}
			}

			resp, err := client.Do(req)
			if err != nil {
				fail(err)
				return
			}

			// createGoToJS spawns a reader goroutine that reads resp.Body
			// and closes it when done (EOF or cancel).
			bodyOwnsCancel = true
			fm.mu.Lock()
			fm.bodies[reqID] = cancel
			fm.mu.Unlock()
			actualStreamID := r.streamMgr.createGoToJS(&fetchBody{ReadCloser: resp.Body, done: func() {
				cancel()
				fm.mu.Lock()
				delete(fm.bodies, reqID)
				fm.mu.Unlock()
			}})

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
func goHTTPRequest(perms *Permissions, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("fetch: URL required")
	}
	url, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("fetch: URL must be string")
	}

	method := "GET"
	var body string
	headers := make(map[string]string)

	if len(args) > 1 {
		if optsRaw, ok := args[1].(string); ok && optsRaw != "" {
			var opts struct {
				Method  string            `json:"method"`
				Headers map[string]string `json:"headers"`
				Body    string            `json:"body"`
			}
			json.Unmarshal([]byte(optsRaw), &opts)
			if opts.Method != "" {
				method = opts.Method
			}
			if opts.Headers != nil {
				headers = opts.Headers
			}
			body = opts.Body
		}
	}

	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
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
		"status":     resp.StatusCode,
		"statusText": resp.Status,
		"headers":    respHeaders,
		"body":       string(respBody),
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

	// Deliver headers from Go for streaming fetch.
	globalThis.__fetchDeliverHeaders = function(events) {
		for (var i = 0; i < events.length; i++) {
			var ev = events[i];
			var pending = __fetchSettle(ev.id);
			if (!pending) continue;
			if (ev.err) {
				pending.reject(new TypeError(ev.err));
				continue;
			}
			// The body is a ReadableStream backed by the go2js stream.
			var bodyStream = __streamCreateReadable(ev.streamId);
			var resp = globalThis.__ramuneWebInternal.createFetchResponse(bodyStream, ev.status, ev.statusText || '', ev.headers || [], ev.url || '', !!ev.redirected);
			if (resp.body !== bodyStream) {
				try { bodyStream.cancel(); } catch (e) {}
			}
			pending.resolve(resp);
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
		// Neither a data: nor a blob: URL goes to the network: the response
		// is the URL's contents, or the Blob the URL named when the request
		// parsed it (https://fetch.spec.whatwg.org/#concept-scheme-fetch).
		if (request.url.slice(0, 5) === 'blob:') {
			var blobResponse = internal.fetchBlobURL(request);
			if (blobResponse === null) return Promise.reject(new TypeError('Failed to fetch: the blob: URL names no Blob, or the request is not a GET of a satisfiable range'));
			return Promise.resolve(blobResponse);
		}
		if (request.url.slice(0, 5) === 'data:') {
			var dataResponse = internal.fetchDataURL(request.url);
			if (dataResponse === null) return Promise.reject(new TypeError('Failed to fetch: the data: URL is not valid'));
			return Promise.resolve(dataResponse);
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

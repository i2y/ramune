package ramune

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// RuntimePool manages multiple Runtimes for parallel JS execution.
// Each Runtime has its own dedicated OS thread and independent JSC VM.
type RuntimePool struct {
	workers []*Runtime
	size    int
	next    atomic.Uint64
	closed  atomic.Bool

	// HTTP server state.
	httpMu     sync.Mutex
	httpLn     net.Listener
	httpServer *http.Server
	httpNextID atomic.Int64
	// Per-worker request channels — HTTP handler round-robins across these.
	workerChs  []chan poolHTTPReq
	workerDone []chan struct{} // closed when each workerLoop exits
	httpNext   atomic.Uint64
}

type poolHTTPReq struct {
	id          int
	method      string
	url         string // the request target
	href        string // the request's URL, from incomingRequestHref
	headersJSON string
	body        string
	respCh      chan httpResponse
}

// NewPool creates a pool of n Runtimes, each configured with the given options.
func NewPool(n int, opts ...Option) (*RuntimePool, error) {
	if n < 1 {
		n = 1
	}
	p := &RuntimePool{
		workers: make([]*Runtime, n),
		size:    n,
	}

	for i := 0; i < n; i++ {
		rt, err := New(opts...)
		if err != nil {
			for _, prev := range p.workers {
				if prev != nil {
					prev.Close()
				}
			}
			return nil, fmt.Errorf("ramune: pool worker %d: %w", i, err)
		}
		p.workers[i] = rt
	}

	return p, nil
}

// Size returns the number of workers in the pool.
func (p *RuntimePool) Size() int {
	return p.size
}

// pick returns the next Runtime in round-robin order.
func (p *RuntimePool) pick() *Runtime {
	idx := p.next.Add(1) - 1
	return p.workers[idx%uint64(p.size)]
}

// Eval evaluates JavaScript code on the next available worker.
func (p *RuntimePool) Eval(code string) (*Value, error) {
	if p.closed.Load() {
		return nil, ErrAlreadyClosed
	}
	return p.pick().Eval(code)
}

// Exec executes JavaScript code on the next available worker, discarding the result.
func (p *RuntimePool) Exec(code string) error {
	if p.closed.Load() {
		return ErrAlreadyClosed
	}
	return p.pick().Exec(code)
}

// Broadcast executes JavaScript code on all workers in parallel.
func (p *RuntimePool) Broadcast(code string) error {
	if p.closed.Load() {
		return ErrAlreadyClosed
	}
	errs := make(chan error, p.size)
	for _, rt := range p.workers {
		go func(r *Runtime) {
			errs <- r.Exec(code)
		}(rt)
	}
	for i := 0; i < p.size; i++ {
		if err := <-errs; err != nil {
			return err
		}
	}
	return nil
}

// ListenAndServe starts an HTTP server that dispatches requests
// round-robin across pool workers via per-worker channels.
func (p *RuntimePool) ListenAndServe(addr string, jsHandler string) error {
	if p.closed.Load() {
		return ErrAlreadyClosed
	}

	setup := jsHandler + "\n" + poolHandlerJS()
	if err := p.Broadcast(setup); err != nil {
		return fmt.Errorf("ramune: pool handler setup: %w", err)
	}

	// Cache JS function refs on each worker.
	for _, rt := range p.workers {
		w := rt
		w.dispatch(func() {
			p.cacheHandlerRef(w)
		})
	}

	for _, rt := range p.workers {
		if rt.gcConfig.GCPercent != 0 {
			debug.SetGCPercent(rt.gcConfig.GCPercent)
			break
		}
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	p.httpMu.Lock()
	p.httpLn = ln
	p.httpMu.Unlock()

	// Create per-worker channels and start worker goroutines.
	p.workerChs = make([]chan poolHTTPReq, p.size)
	p.workerDone = make([]chan struct{}, p.size)
	for i, rt := range p.workers {
		ch := make(chan poolHTTPReq, 256)
		done := make(chan struct{})
		p.workerChs[i] = ch
		p.workerDone[i] = done
		go func(r *Runtime, c chan poolHTTPReq, d chan struct{}) {
			defer close(d)
			p.workerLoop(r, c)
		}(rt, ch, done)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", p.httpHandler)

	p.httpServer = &http.Server{Handler: mux}
	return p.httpServer.Serve(ln)
}

// httpHandler round-robins requests to per-worker channels.
func (p *RuntimePool) httpHandler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	target := r.URL.String()
	href, ok := incomingRequestHref(target)
	if !ok {
		http.Error(w, "invalid request URL", http.StatusBadRequest)
		return
	}
	hdJSON := incomingHeadersJSON(r)

	id := int(p.httpNextID.Add(1))
	respCh := make(chan httpResponse, 1)

	// Round-robin to a specific worker's channel.
	idx := p.httpNext.Add(1) - 1
	ch := p.workerChs[idx%uint64(p.size)]

	ch <- poolHTTPReq{
		id:          id,
		method:      r.Method,
		url:         target,
		href:        href,
		headersJSON: string(hdJSON),
		body:        string(body),
		respCh:      respCh,
	}

	resp := <-respCh

	setHeaderPairs(w.Header(), resp.Headers)
	if resp.Status > 0 {
		w.WriteHeader(resp.Status)
	}
	w.Write([]byte(resp.Body))
}

// StopHTTP stops the HTTP server and drains in-flight requests.
func (p *RuntimePool) StopHTTP() {
	p.httpMu.Lock()
	srv := p.httpServer
	p.httpServer = nil
	p.httpMu.Unlock()

	// Close the HTTP server first — stops accepting new connections.
	if srv != nil {
		srv.Close()
	}

	// Close worker channels — causes workerLoops to exit.
	p.httpMu.Lock()
	chs := p.workerChs
	dones := p.workerDone
	p.workerChs = nil
	p.workerDone = nil
	p.httpMu.Unlock()
	for _, ch := range chs {
		if ch != nil {
			close(ch)
		}
	}
	// Wait for all workerLoops to finish their in-flight JSC calls.
	for _, d := range dones {
		if d != nil {
			<-d
		}
	}

	if len(p.workers) > 0 && p.workers[0].gcConfig.GCPercent != 0 {
		debug.SetGCPercent(p.workers[0].gcConfig.GCPercent)
	}
}

// Addr returns the listener address, or "" if not listening.
func (p *RuntimePool) Addr() string {
	p.httpMu.Lock()
	defer p.httpMu.Unlock()
	if p.httpLn != nil {
		return p.httpLn.Addr().String()
	}
	return ""
}

// Close stops the HTTP server (if running) and closes all Runtimes.
func (p *RuntimePool) Close() error {
	if p.closed.Swap(true) {
		return nil
	}
	p.StopHTTP()
	for _, rt := range p.workers {
		if rt != nil {
			rt.Close()
		}
	}
	return nil
}

func poolHandlerJS() string {
	return `
(function() {
	// __poolSerializeSync serializes a handler's result into the wire
	// format parseHTTPResponse reads: a Response of this runtime through
	// __bunExtract (which carries binary bodies through the payload store),
	// a string as a text body, or a plain { status, headers, body } object.
	globalThis.__poolSerializeSync = function(result) {
		if (result === null || result === undefined) {
			return "200\n[]\n";
		}
		if (typeof result === 'string') {
			return "200\n[]\n" + result;
		}
		if (typeof globalThis.__bunExtract === 'function') {
			return globalThis.__bunExtract(result);
		}
		var status = result.status || 200;
		var respHeaders = result.headers || {};
		var respBody = result.body || '';
		if (typeof respBody !== 'string') {
			try { respBody = JSON.stringify(respBody); } catch(e) { respBody = String(respBody); }
			if (!respHeaders['content-type'] && !respHeaders['Content-Type']) {
				respHeaders['content-type'] = 'application/json';
			}
		}
		// Headers go to Go as [name, value] pairs; a handler may give them so.
		var pairs = [];
		if (Array.isArray(respHeaders)) pairs = respHeaders;
		else for (var name in respHeaders) pairs.push([name, String(respHeaders[name])]);
		return String(status) + '\n' + JSON.stringify(pairs) + '\n' + respBody;
	};

	// req.url is the request target; req.href is the request's URL, parsed
	// and serialized, for __ramuneWebInternal.createRequest.
	//
	// An async handler's result is a record its Promise's reactions fill
	// in, as the single-runtime server's __bunAwaitResult makes it: the
	// reactions are attached inside this call, so a rejection answered
	// with a 500 is never reported as unhandled, and the Go side runs
	// event loop turns until the record handed over in
	// globalThis.__poolPendingResult is done. A worker handles one request
	// at a time; a record outlives a request that timed out without
	// touching the next.
	globalThis.__poolHandleFast = function(method, url, body, headers, href) {
		var req = { method: method, url: url, href: href, body: body, headers: headers || {} };
		var result = globalThis.__poolHandle(req);
		if (result && typeof result.then === 'function') {
			var record = { done: false, raw: '' };
			var fail = function(e) {
				var text;
				try { text = String(e); } catch (_) { text = 'Error'; }
				record.raw = '500\n[]\n' + text;
				record.done = true;
			};
			result.then(function(v) {
				var raw;
				try { raw = globalThis.__poolSerializeSync(v); } catch (e) { fail(e); return; }
				record.raw = raw;
				record.done = true;
			}, fail);
			globalThis.__poolPendingResult = record;
			return '__async__';
		}
		return globalThis.__poolSerializeSync(result);
	};
})();
`
}

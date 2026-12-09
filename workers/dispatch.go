package workers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/namedscript"
	"github.com/i2y/ramune/internal/tsgo/core"
	"github.com/i2y/ramune/tsgotranspile"
)

// IsWorkersStyle reports whether the source uses a default export, the
// signal that distinguishes Workers-style modules from old-style hook
// scripts. Since "export default" is illegal outside a module it has
// zero false positives against scripts.
func IsWorkersStyle(code string) bool {
	return strings.Contains(code, "export default")
}

// TranspileModule wraps a Workers-style source as an IIFE that sets
// globalThis.__workers_export = { default: <exported value> }.
//
//	export default { fetch(r,e){…} }
//
// becomes
//
//	var __workers_export = (function () { var module = { exports: {} }; return (function (exports, module) { "use strict"; <tsgo CJS output>
//	return module.exports; })(module.exports, module); })();
//
// The wrapper's text before the module's code is all on the code's first
// line, so the code's line numbers are the script's. The code is the body
// of a strict function, as an ES module is strict code, and runs with
// this undefined, as a module's top level does. A hashbang line becomes
// a line comment.
//
// Returned code may be evaluated with Runtime.Exec in any context; it
// does not rely on ESM host support.
func TranspileModule(filename string, code string) (string, error) {
	js, _, err := transpileModuleCode(filename, code, false)
	if err != nil {
		return "", err
	}
	return modulePrefix + js + moduleSuffix, nil
}

// modulePrefix and moduleSuffix are the text of TranspileModule's script
// before and after the module's code.
const (
	modulePrefix = `var __workers_export = (function () { var module = { exports: {} }; return (function (exports, module) { "use strict"; `
	moduleSuffix = "\nreturn module.exports; })(module.exports, module); })();\n"
)

// transpileModuleCode returns tsgo's CommonJS code of a Workers-style
// source, and the code's source map when sourceMap is true.
func transpileModuleCode(filename, code string, sourceMap bool) (js, jsSourceMap string, err error) {
	r, err := tsgotranspile.Transpile(code, tsgotranspile.Options{
		FileName:  filename,
		Target:    core.ScriptTargetESNext,
		Module:    core.ModuleKindCommonJS,
		SourceMap: sourceMap,
	})
	if err != nil {
		return "", "", fmt.Errorf("workers: tsgo %s: %w", filename, err)
	}
	if e := tsgotranspile.FirstError(r.Diagnostics); e != nil {
		return "", "", fmt.Errorf("workers: tsgo %s: %w", filename, e)
	}
	js = r.JS
	// The code follows the wrapper's text, where a hashbang would not be
	// the script's first token: it becomes a comment of the same length.
	if strings.HasPrefix(js, "#!") {
		js = "//" + js[2:]
	}
	return js, r.SourceMap, nil
}

// ModuleConfig is the subset of a Workers-style module's default export
// that callers read once at Register time. Framework methods (Hono's
// route() / etc.) are filtered out so only primitive strings land here.
type ModuleConfig struct {
	Route        string
	Cron         string
	HasFetch     bool
	HasScheduled bool
}

// ExtractModuleConfig reads __workers_export.default from rt, which
// must have just evaluated the IIFE emitted by TranspileModule.
// Exposed so embedders that run their own dispatch (e.g. Soda) can
// reuse the Ramune inspection instead of duplicating it.
func ExtractModuleConfig(rt *ramune.Runtime) (*ModuleConfig, error) {
	val, err := rt.Eval("__workers_export && __workers_export.default")
	if err != nil {
		return nil, fmt.Errorf("workers: read default export: %w", err)
	}
	if val == nil {
		return nil, fmt.Errorf("workers: default export is missing")
	}
	defer val.Close()

	if val.IsNull() || val.IsUndefined() {
		return nil, fmt.Errorf("workers: default export is null/undefined")
	}

	out := &ModuleConfig{}
	out.Route = readStringAttr(val, "route")
	out.Cron = readStringAttr(val, "cron")
	out.HasFetch = hasFunctionAttr(val, "fetch")
	out.HasScheduled = hasFunctionAttr(val, "scheduled")
	return out, nil
}

// readStringAttr returns the named attr's string value, or "" when the
// attr is missing, null, undefined, or a function. The function guard
// matters because frameworks like Hono expose a .route() method on
// their app instance — without the check it would be coerced to its
// source via toString().
func readStringAttr(v *ramune.Value, name string) string {
	a := v.Attr(name)
	if a == nil {
		return ""
	}
	defer a.Close()
	if a.IsNull() || a.IsUndefined() || a.IsFunction() {
		return ""
	}
	s, _ := a.GoString()
	return s
}

func hasFunctionAttr(v *ramune.Value, name string) bool {
	a := v.Attr(name)
	if a == nil {
		return false
	}
	defer a.Close()
	return a.IsFunction()
}

// nextRequestID issues monotonic request identifiers used to key the
// requestRegistry. Int64 keeps it cheap on 64-bit archs and avoids
// wrap-around for the life of any realistic process.
var nextRequestID atomic.Int64

// requestRegistry maps request IDs to per-request state. Looked up by
// the __wk* bindings when JS wants to consume the request or write the
// response.
var requestRegistry sync.Map // int64 → *requestState

// requestState is the Go-side handle for an in-flight fetch request.
type requestState struct {
	w       http.ResponseWriter
	r       *http.Request
	flusher http.Flusher // cached; nil when w does not implement it

	signalMu   sync.Mutex
	signalCh   chan struct{}
	signalOnce bool

	statusMu sync.Mutex
	started  bool // headers written via WriteHeader
	written  bool // at least one byte of body written
	aborted  bool // failed after started: ServeHTTP aborts the response

	errorStacks bool // Config.ErrorStacks of the request's dispatcher
}

// signal closes signalCh at most once. Safe to call from any goroutine.
// The script calls it (__detachResponse) when it is done with the
// response: the response is complete, or failed and answered.
func (s *requestState) signal() {
	s.signalMu.Lock()
	defer s.signalMu.Unlock()
	if !s.signalOnce {
		s.signalOnce = true
		close(s.signalCh)
	}
}

// detached reports whether the script is done with the response.
func (s *requestState) detached() bool {
	s.signalMu.Lock()
	defer s.signalMu.Unlock()
	return s.signalOnce
}

// fail answers a request that failed before its response was complete.
// Before the status is sent it answers 500, whose body is detail under
// Config.ErrorStacks and "Internal Server Error" otherwise. After it, the
// response can no longer say that it failed, so it is marked aborted and
// ServeHTTP panics with http.ErrAbortHandler, as httputil.ReverseProxy
// does when a body fails: the client sees the response end before its
// end.
func (s *requestState) fail(detail string) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.started {
		s.aborted = true
		return
	}
	s.started = true
	body := http.StatusText(http.StatusInternalServerError)
	if s.errorStacks {
		body = detail
	}
	http.Error(s.w, body, http.StatusInternalServerError)
	s.written = true
}

// isAborted reports whether fail aborted the response.
func (s *requestState) isAborted() bool {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	return s.aborted
}

// writeHeader emits status+headers once. Subsequent calls are no-ops —
// matching net/http's contract that WriteHeader is invoked at most once.
func (s *requestState) writeHeader(status int) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.started {
		return
	}
	s.w.WriteHeader(status)
	s.started = true
}

// writeBody sends a chunk of body text, marking the response as having
// written bytes (so errCh failures don't double-emit an error status).
// Client-disconnect errors are dropped silently.
func (s *requestState) writeBody(text string) {
	if _, err := io.WriteString(s.w, text); err != nil {
		return
	}
	s.statusMu.Lock()
	s.written = true
	s.statusMu.Unlock()
}

// flush calls http.Flusher.Flush when the writer supports it. For
// buffered writers (httptest default) this is a no-op.
func (s *requestState) flush() {
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

// fetchDispatcher is the http.Handler returned by newFetchDispatcher.
// It tracks executor goroutines so that AttachPrepared's close hook
// can wait for in-flight requests AND their ctx.waitUntil background
// promises before releasing the worker.
type fetchDispatcher struct {
	rt          *ramune.Runtime
	cacheKey    string
	cfg         Config
	waitUntilMs int64
	executors   sync.WaitGroup
	gate        *sync.RWMutex
}

// newFetchDispatcher returns an http.Handler that runs the cached
// Workers module's fetch() for every incoming request.
func newFetchDispatcher(rt *ramune.Runtime, cacheKey string, cfg Config, gate *sync.RWMutex) *fetchDispatcher {
	waitMs := int64(0)
	if cfg.WaitUntilTimeout > 0 {
		waitMs = cfg.WaitUntilTimeout.Milliseconds()
	}
	return &fetchDispatcher{
		rt:          rt,
		cacheKey:    cacheKey,
		cfg:         cfg,
		waitUntilMs: waitMs,
		gate:        gate,
	}
}

func (d *fetchDispatcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqID := nextRequestID.Add(1)
	flusher, _ := w.(http.Flusher)
	state := &requestState{
		w:           w,
		r:           r,
		flusher:     flusher,
		signalCh:    make(chan struct{}),
		errorStacks: d.cfg.ErrorStacks,
	}
	requestRegistry.Store(reqID, state)
	defer requestRegistry.Delete(reqID)

	errCh := make(chan error, 1)
	// The executor waits for the request's script until the script ends,
	// waitUntil work included (bounded by WaitUntilTimeout in the script),
	// or until the client goes away before the response is complete: then
	// nobody waits for the response, and the script goes on without the
	// executor.
	ctx, cancel := context.WithCancel(context.Background())
	d.executors.Add(1)
	go func() {
		defer d.executors.Done()
		defer cancel()
		// errCh, not signalCh, tells the handler that the script ended
		// or panicked: signalCh closes only when the script is done with
		// the response, so a closed signalCh never hides a failure that
		// the handler still has to answer.
		defer func() {
			if rec := recover(); rec != nil {
				errCh <- fmt.Errorf("workers fetch panic: %v", rec)
			}
		}()
		code := buildFetchCode(reqID, r, d.cacheKey, d.waitUntilMs)
		// The read lock keeps a scheduled dispatch from running
		// concurrently with this request on the runtime.
		d.gate.RLock()
		err := namedscript.EvalAsyncInternal(ctx, d.rt, namedscript.Dispatcher, code)
		d.gate.RUnlock()
		errCh <- err
	}()

	select {
	case <-state.signalCh:
		// The script is done with the response, which is complete or
		// failed and answered; it may still be draining ctx.waitUntil
		// promises. Return control to Go so the HTTP handler can
		// unblock the net/http pool.
	case <-r.Context().Done():
		// The client went away before the response was complete.
		cancel()
		return
	case err := <-errCh:
		// The script ended, or failed where it could not answer the
		// request itself (a closed runtime, a panic). A complete
		// response, or a client gone, leaves nothing to answer.
		if err != nil && !state.detached() && r.Context().Err() == nil {
			log.Printf("workers: %v", err)
			state.fail("workers: " + err.Error())
		}
	}
	if state.isAborted() {
		panic(http.ErrAbortHandler)
	}
}

// wait blocks until every executor goroutine (HTTP request + its
// background ctx.waitUntil drain) has returned, or timeout elapses.
func (d *fetchDispatcher) wait(timeout time.Duration) error {
	done := make(chan struct{})
	go func() {
		d.executors.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("workers: drain timed out after %v with executor(s) still running", timeout)
	}
}

// fetchDispatchJS installs globalThis.__wkDispatch once per Runtime so
// that per-request dispatch only parses a short call expression. The
// function is idempotent: running it twice on the same Runtime simply
// re-assigns the global.
const fetchDispatchJS = `
(function() {
	// A request that failed before its response was complete: the Go
	// side answers 500, with the stack only under Config.ErrorStacks, or
	// aborts a response whose status is already sent, and the error goes
	// to the console, as a scheduled handler's does.
	function __wkFail(rid, e) {
		__failWorkerResponse(rid, "workers: " + __wkErrorText(e));
		try { console.error("workers: fetch handler threw:", e); } catch (_) {}
	}
	// The error's name and message, then its stack: V8's and Ekuma's
	// stack starts with them, JavaScriptCore's has only the frames.
	function __wkErrorText(e) {
		var head, stack;
		try { head = String(e); } catch (_) { head = "uncaught exception"; }
		try { stack = e != null ? e.stack : undefined; } catch (_) {}
		if (typeof stack !== "string" || stack === "") return head;
		return stack.indexOf(head) === 0 ? stack : head + "\n" + stack;
	}
	globalThis.__wkDispatch = async function(__rid, __method, __url, __cacheKey, __waitMs) {
		var __wk = globalThis[__cacheKey];
		if (!__wk || typeof __wk.fetch !== "function") {
			__writeWorkerResponse(__rid, 500, "[]", "workers: fetch handler missing");
			__detachResponse(__rid);
			return;
		}
		var __pending = [];
		try {
			var __headers = __getGoRequestHeaders(__rid);
			// The request is gone: its client went away while it waited
			// for the runtime, and nobody is left to answer.
			if (__headers == null) return;
			var __body = (__method !== "GET" && __method !== "HEAD")
				? __readGoRequestBody(__rid) : undefined;
			var __request = new Request(__url, {
				method: __method, headers: __headers, body: __body
			});
			var __env = __buildEnv();
			var __ctx = {
				waitUntil: function(p) {
					if (p && typeof p.then === "function") __pending.push(p);
				},
				passThroughOnException: function() {}
			};
			var __response = await __wk.fetch(__request, __env, __ctx);
			if (!__response || typeof __response !== "object") {
				__writeWorkerResponse(__rid, 204, "[]", "");
			} else {
				var __status = __response.status || 200;
				var __wi = globalThis.__ramuneWebInternal;
				// Headers go as [name, value] pairs, so that each Set-Cookie
				// value stays a header of its own.
				var __pairs = __wi ? __wi.headerPairs(__response) : null;
				if (__pairs === null) {
					// Not a Response of this runtime: read its headers with forEach.
					__pairs = [];
					if (__response.headers && typeof __response.headers.forEach === "function") {
						__response.headers.forEach(function(v, k) { __pairs.push([String(k), String(v)]); });
					}
				}
				var __hj = JSON.stringify(__pairs);
				var __snapshot = __wi ? __wi.bodySnapshot(__response) : null;
				var __kind = __snapshot ? __snapshot.kind : "";
				if (__kind === "text") {
					__writeWorkerResponse(__rid, __status, __hj, __snapshot.text);
				} else if (__kind === "bytes") {
					// A Uint8Array reaches Go as a []byte copy.
					__writeWorkerResponse(__rid, __status, __hj, __snapshot.bytes);
				} else if (__kind === "none" || __kind === "file") {
					__writeWorkerResponse(__rid, __status, __hj, "");
				} else {
					var __respBody = __kind === "stream" ? __snapshot.stream : __response.body;
					if (__respBody && typeof __respBody.getReader === "function") {
						var __reader = __respBody.getReader();
						// A write returns false once the client is gone;
						// then the body is cancelled, as Workers cancel it.
						var __sent = __writeWorkerResponseStart(__rid, __status, __hj);
						while (__sent) {
							var __read = await __reader.read();
							if (__read.done) break;
							var __chunk = __read.value;
							if (typeof __chunk === "string") {
								if (__chunk) __sent = __writeWorkerResponseChunk(__rid, __chunk);
							} else if (__chunk && (ArrayBuffer.isView(__chunk) || __chunk instanceof ArrayBuffer)) {
								__sent = __writeWorkerResponseChunk(__rid, __chunk);
							}
						}
						if (!__sent) await __reader.cancel();
					} else {
						// A plain object standing in for a Response.
						var __rb = "";
						if (typeof __response.text === "function") {
							__rb = await __response.text();
						} else if (__respBody != null) {
							__rb = String(__respBody);
						}
						__writeWorkerResponse(__rid, __status, __hj, __rb);
					}
				}
			}
		} catch (__e) {
			__wkFail(__rid, __e);
		} finally {
			__detachResponse(__rid);
		}
		if (__pending.length) {
			var __wait = Promise.allSettled(__pending);
			if (__waitMs > 0) {
				var __timeoutP = new Promise(function(resolve){ setTimeout(resolve, __waitMs); });
				await Promise.race([__wait, __timeoutP]);
			} else {
				await __wait;
			}
		}
	};
})();
`

// buildFetchCode returns the per-request JS that invokes
// __wkDispatch. Only the reqID and small URL/method literals are
// serialized — the heavy template lives in fetchDispatchJS and is
// installed once per Runtime.
func buildFetchCode(reqID int64, r *http.Request, cacheKey string, waitUntilMs int64) string {
	return fmt.Sprintf(
		"__wkDispatch(%d, %s, %s, %s, %d)",
		reqID,
		jsString(r.Method),
		jsString(fullRequestURL(r)),
		jsString(cacheKey),
		waitUntilMs,
	)
}

// jsString produces a double-quoted JS string literal. json.Marshal
// on a Go string always emits a JSON string, which is also a valid
// JS string literal (escapes ", \, control chars, <>&).
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// fullRequestURL reconstructs an absolute URL from an incoming request.
func fullRequestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host + r.RequestURI
}

// registerScheduled installs a Ramune cron handler that runs the
// scheduled export. It relies on Ramune's built-in cron (installed by
// NodeCompat/default). If cron is unavailable the caller gets a clear
// error at Register time. The default ID is "workers:<cacheKey>";
// callers that need to attach additional crons (host-supplied
// schedules from a TOML manifest) use [registerScheduledWithID] to
// avoid colliding on the cron-manager registry.
func registerScheduled(rt *ramune.Runtime, cacheKey, expr string) error {
	return registerScheduledWithID(rt, cacheKey, expr, "workers:"+cacheKey)
}

// registerScheduledWithID is like [registerScheduled] but uses an
// explicit Ramune.cron registration ID so a single worker can declare
// multiple cron triggers without name collisions.
func registerScheduledWithID(rt *ramune.Runtime, cacheKey, expr, id string) error {
	js := fmt.Sprintf(
		`(function(){
			if (!globalThis.Ramune || typeof globalThis.Ramune.cron !== "function") {
				throw new Error("workers: Ramune.cron not available; scheduled handler cannot be registered");
			}
			Ramune.cron(%q, %q, async function() {
				var __wk = globalThis[%q];
				if (!__wk || typeof __wk.scheduled !== "function") return;
				var __env = __buildEnv();
				var __pending = [];
				var __ctx = {
					waitUntil: function(p){ if (p && typeof p.then === "function") __pending.push(p); },
					passThroughOnException: function(){}
				};
				var __event = { scheduledTime: Date.now(), cron: %q };
				var __failed = false;
				try {
					await __wk.scheduled(__event, __env, __ctx);
				} catch (e) {
					__failed = true;
					console.error("workers: scheduled handler threw:", e);
				}
				if (typeof globalThis.__workers_observe_cron === "function") {
					try { globalThis.__workers_observe_cron(%q, __failed); }
					catch (_e) { /* observer must never break the scheduler */ }
				}
				if (__pending.length) await Promise.allSettled(__pending);
			});
		})();`,
		id, expr, cacheKey, expr, expr,
	)
	return namedscript.ExecInternal(rt, namedscript.Dispatcher, js)
}

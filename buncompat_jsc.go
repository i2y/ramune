//go:build jsc

package ramune

import (
	"time"
)

// bunHandlers are the JS request handlers, protected while cached.
type bunHandlers struct {
	fast   uintptr // JSObjectRef for __bunHandleFast
	handle uintptr // JSObjectRef for __bunHandle
}

// processRequests processes pending HTTP requests by calling the JS handler.
// Must be called with rt.mu held (inside event loop tick).
func (s *bunServerState) processRequests(r *Runtime) {
	if s == nil || s.requests == nil {
		return
	}
	r.drainUnprotectQueue()

	if len(s.requests) == 0 {
		return
	}

	processed := 0
	for i := 0; i < 256; i++ {
		select {
		case req := <-s.requests:
			s.handleSingleRequest(r, req)
			r.drainUnprotectQueue()
			processed++
		default:
			goto done
		}
	}
done:
	// A full collection every GCConfig.GCInterval requests.
	if interval := s.rt.gcConfig.GCInterval; interval > 0 {
		s.gcCounter += processed
		if s.gcCounter >= interval {
			s.gcCounter = 0
			r.collectGarbageLocked()
		}
	}
}

// releaseCachedRefs unprotects cached JSC function references.
// Must be called on the JSC goroutine during Runtime.Close().
func (s *bunServerState) releaseCachedRefs(r *Runtime) {
	if s.handlers.fast != 0 {
		r.jsValueUnprotect(r.ctx, s.handlers.fast)
		s.handlers.fast = 0
	}
	if s.handlers.handle != 0 {
		r.jsValueUnprotect(r.ctx, s.handlers.handle)
		s.handlers.handle = 0
	}
}

// ensureHandlerCached caches JS function references for direct calls.
// Must be called with rt.mu held.
func (s *bunServerState) ensureHandlerCached(r *Runtime) {
	if s.handlers.fast != 0 {
		return
	}
	global := r.jsContextGetGlobalObject(r.ctx)

	fastName := r.jsStringCreate("__bunHandleFast")
	s.handlers.fast = r.jsObjectGetProperty(r.ctx, global, fastName, nil)
	if s.handlers.fast != 0 {
		r.jsValueProtect(r.ctx, s.handlers.fast)
	}
	r.jsStringRelease(fastName)

	handleName := r.jsStringCreate("__bunHandle")
	s.handlers.handle = r.jsObjectGetProperty(r.ctx, global, handleName, nil)
	if s.handlers.handle != 0 {
		r.jsValueProtect(r.ctx, s.handlers.handle)
	}
	r.jsStringRelease(handleName)
}

func (s *bunServerState) handleSingleRequest(r *Runtime, req pendingHTTPReq) {
	r.drainUnprotectQueue()
	s.ensureHandlerCached(r)

	// Build arguments as JSC values and call the handler function directly.
	// This avoids JS source parsing and compilation per request. The body
	// is a Uint8Array, or undefined when there is none.
	roots := jsTempRoots{r: r}
	defer roots.release()
	methodJS, _ := roots.conv(req.Method)
	urlJS, _ := roots.conv(req.URL)
	bodyJS := r.jsValueMakeUndefined(r.ctx)
	if req.Body != "" {
		b, err := roots.conv([]byte(req.Body))
		if err != nil {
			s.respond(req.ID, httpResponse{Status: 500, Body: "handler error"})
			return
		}
		bodyJS = b
	}

	// Parse pre-marshaled headers JSON to a JS object.
	hdCode := r.jsStringCreate("(" + req.HeadersJSON + ")")
	headersJS := roots.keep(r.jsEvaluateScript(r.ctx, hdCode, 0, 0, 0, nil))
	r.jsStringRelease(hdCode)
	if headersJS == 0 {
		headersJS = r.jsValueMakeNull(r.ctx)
	}

	var fn uintptr
	var args []uintptr
	if s.wsEnabled && s.handlers.handle != 0 {
		reqIDJS := r.jsValueMakeNumber(r.ctx, float64(req.ID))
		fn, args = s.handlers.handle, []uintptr{reqIDJS, methodJS, urlJS, headersJS, bodyJS}
	} else {
		fn, args = s.handlers.fast, []uintptr{methodJS, urlJS, headersJS, bodyJS}
		if fn == 0 {
			// Not cached (its lookup threw): look it up again.
			name := r.jsStringCreate("__bunHandleFast")
			fn = roots.keep(r.jsEvaluateScript(r.ctx, name, 0, 0, 0, nil))
			r.jsStringRelease(name)
		}
	}
	var result uintptr
	if fn != 0 {
		if fnObj := r.jsValueToObject(r.ctx, fn, nil); fnObj != 0 && r.jsObjectIsFunction(r.ctx, fnObj) {
			result = r.jsObjectCallAsFunction(r.ctx, fnObj, 0, uint64(len(args)), args, nil)
		}
	}

	if result == 0 {
		s.respond(req.ID, httpResponse{Status: 500, Body: "handler error"})
		return
	}

	raw := r.jsValueToGoString(result)

	// WebSocket upgrade path: if JS called server.upgrade(), the request
	// has been upgraded and we should not send a normal HTTP response.
	if raw == "__upgrade__" {
		// The upgrade was handled by __go_ws_upgrade inside __bunHandle.
		// The pendingUpgrade.done channel was already signaled.
		// Send a dummy response to unblock the HTTP goroutine for non-upgrade case.
		return
	}

	// Async path: __bunHandle hands over the record of the Promise's
	// result in a single global. This is safe because processRequests
	// calls handleSingleRequest sequentially while holding the JSC lock: no
	// concurrent access.
	if raw == "__async__" {
		raw = awaitResultRecordJSC(r, asyncRespKey(req.ID), "__bunPendingResult")
	}

	// Parse response format.
	resp := parseHTTPResponse(raw, r.bytePayloads)
	s.respond(req.ID, resp)
}

// awaitResultRecordJSC moves the record of an async handler's result
// ({ done, raw }, which the Promise's reactions fill in) from the global
// named from to the global named key, runs turns of the event loop until
// the record is done or 10 s pass, and returns the serialized response.
// Between turns it waits as the event loop waits. Must be called on the
// engine goroutine.
func awaitResultRecordJSC(r *Runtime, key, from string) string {
	run := func(code string) uintptr {
		js := r.jsStringCreate(code)
		defer r.jsStringRelease(js)
		return r.jsEvaluateScript(r.ctx, js, 0, 0, 0, nil)
	}
	if run(`(function(){var r=globalThis.`+from+`;delete globalThis.`+from+`;if(r===null||typeof r!=='object')throw new TypeError('no result record');globalThis['`+key+`']=r;})()`) == 0 {
		return "500\n[]\nasync setup failed"
	}
	defer run(`delete globalThis['` + key + `']`)

	checkJS := r.jsStringCreate(`(function(r){return r&&r.done===true?String(r.raw):undefined;})(globalThis['` + key + `'])`)
	defer r.jsStringRelease(checkJS)
	check := func() (string, bool) {
		v := r.jsEvaluateScript(r.ctx, checkJS, 0, 0, 0, nil)
		if v == 0 || r.jsValueIsUndefined(r.ctx, v) {
			return "", false
		}
		return r.jsValueToGoString(v), true
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, done := check(); done {
			return raw
		}
		if !time.Now().Before(deadline) {
			return "500\n[]\nasync handler timeout"
		}
		// An iteration of the event loop whose poll phase delivers the
		// events of the async I/O managers: the server's own requests
		// wait for the outer loop.
		r.runTurnLocked(r.pollHandlerEvents)
		if raw, done := check(); done {
			return raw
		}
		r.waitHandlerEventsLocked(deadline)
	}
}

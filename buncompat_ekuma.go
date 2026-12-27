//go:build !jsc

package ramune

import (
	"context"
	"errors"
	"time"

	"github.com/hajimehoshi/ekuma"
)

// bunHandlers are the JS request handlers.
type bunHandlers struct {
	fast    ekuma.Value // __bunHandleFast
	handle  ekuma.Value // __bunHandle, which can upgrade to a WebSocket
	extract ekuma.Value // __bunExtract, which serializes a handler's response
}

// processRequests processes pending HTTP requests by calling the JS handler.
// Must be called on the engine goroutine (inside event loop tick).
func (s *bunServerState) processRequests(r *Runtime) {
	if s == nil || s.requests == nil {
		return
	}
	for i := 0; i < 256; i++ {
		select {
		case req := <-s.requests:
			s.handleSingleRequest(r, req)
		default:
			return
		}
	}
}

// ensureHandlerCached looks up the handler functions that are not cached
// yet. Must be called on the engine goroutine.
func (s *bunServerState) ensureHandlerCached(r *Runtime) {
	h := &s.handlers
	if h.fast.Type() == ekuma.TypeFunction && h.handle.Type() == ekuma.TypeFunction && h.extract.Type() == ekuma.TypeFunction {
		return
	}
	global := r.vm.Global()
	for _, f := range []struct {
		dst  *ekuma.Value
		name string
	}{
		{&h.fast, "__bunHandleFast"},
		{&h.handle, "__bunHandle"},
		{&h.extract, "__bunExtract"},
	} {
		if f.dst.Type() == ekuma.TypeFunction {
			continue
		}
		if fn, err := global.Get(context.Background(), f.name); err == nil && fn.Type() == ekuma.TypeFunction {
			*f.dst = fn
		}
	}
}

func (s *bunServerState) handleSingleRequest(r *Runtime, req pendingHTTPReq) {
	s.ensureHandlerCached(r)

	// The body is a Uint8Array, or undefined when there is none.
	body := ekuma.Undefined()
	if req.Body != "" {
		b, err := r.newUint8Array([]byte(req.Body))
		if err != nil {
			s.respond(req.ID, httpResponse{Status: 500, Body: "handler error"})
			return
		}
		body = b
	}
	headers, err := r.builtins.jsonParse.Invoke(context.Background(), req.HeadersJSON)
	if err != nil {
		headers = ekuma.Null()
	}
	var result ekuma.Value
	switch {
	case s.wsEnabled && s.handlers.handle.Type() == ekuma.TypeFunction:
		result, err = r.call(s.handlers.handle, req.ID, req.Method, req.URL, headers, body)
	case s.handlers.fast.Type() == ekuma.TypeFunction:
		result, err = r.call(s.handlers.fast, req.Method, req.URL, headers, body)
	default:
		err = errors.New("__bunHandleFast is not defined")
	}
	if err != nil {
		s.respond(req.ID, httpResponse{Status: 500, Body: "handler error"})
		return
	}
	raw := r.toGoString(result)

	// WebSocket upgrade path: if JS called server.upgrade(), the request
	// has been upgraded and we should not send a normal HTTP response.
	if raw == "__upgrade__" {
		// The upgrade was handled by __go_ws_upgrade inside __bunHandle,
		// which signaled the pendingUpgrade.done channel.
		return
	}

	// Async path: __bunHandle hands over the record of the Promise's result
	// in a single global. This is safe because processRequests calls
	// handleSingleRequest sequentially on the engine goroutine.
	if raw == "__async__" {
		var ok bool
		if raw, ok = s.awaitResponse(r); !ok {
			s.respond(req.ID, httpResponse{Status: 500, Body: "async setup failed"})
			return
		}
	}

	s.respond(req.ID, parseHTTPResponse(raw, r.bytePayloads))
}

// awaitResponse waits for the record of an async handler's result that
// __bunAwaitResult left in globalThis.__bunPendingResult, running turns of
// the event loop, and returns the serialized response. It reports false if
// there is no such record.
func (s *bunServerState) awaitResponse(r *Runtime) (string, bool) {
	global := r.vm.Global()
	ctx := context.Background()
	record, err := global.Get(ctx, "__bunPendingResult")
	global.Delete(ctx, "__bunPendingResult")
	if err != nil || record.Type() != ekuma.TypeObject {
		return "", false
	}
	return awaitResultRecord(r, record), true
}

// awaitResultRecord runs turns of the event loop until the reactions of an
// async handler's Promise fill in record ({ done, raw }) or 10 s pass, and
// returns the serialized response. Between turns it waits as the event
// loop waits. Must be called on the engine goroutine.
func awaitResultRecord(r *Runtime, record ekuma.Value) string {
	deadline := time.Now().Add(10 * time.Second)
	for {
		if raw, done := resultRecordRaw(r, record); done {
			return raw
		}
		if !time.Now().Before(deadline) {
			return "500\n[]\nasync handler timeout"
		}
		// An iteration of the event loop whose poll phase delivers the
		// events of the async I/O managers: the server's own requests
		// wait for the outer loop.
		r.runTurnLocked(r.pollHandlerEvents)
		if raw, done := resultRecordRaw(r, record); done {
			return raw
		}
		r.waitHandlerEventsLocked(deadline)
	}
}

// resultRecordRaw is the serialized response of a handler's result record,
// and whether the record is done.
func resultRecordRaw(r *Runtime, record ekuma.Value) (string, bool) {
	ctx := context.Background()
	done, err := record.Get(ctx, "done")
	if err != nil || done.Type() != ekuma.TypeBoolean || !done.Bool() {
		return "", false
	}
	raw, err := record.Get(ctx, "raw")
	if err != nil {
		return "500\n[]\n" + errorString(r, err), true
	}
	return r.toGoString(raw), true
}

// errorString returns the message of an error from the VM.
func errorString(r *Runtime, err error) string {
	var se *ekuma.ScriptError
	if errors.As(err, &se) {
		return r.toGoString(se.Value)
	}
	return err.Error()
}

//go:build !jsc

package ramune

import (
	"context"

	"github.com/hajimehoshi/ekuma"
)

// workerLoop processes requests from the worker's dedicated channel.
// Batches up to 256 requests per dispatch to minimize overhead.
func (p *RuntimePool) workerLoop(rt *Runtime, ch <-chan poolHTTPReq) {
	batch := make([]poolHTTPReq, 0, 256)
	resps := make([]httpResponse, 0, 256)
	for {
		req, ok := <-ch
		if !ok {
			return
		}
		batch = append(batch[:0], req)
		// Drain more from THIS worker's channel without blocking.
		for i := 0; i < 255; i++ {
			select {
			case r, ok := <-ch:
				if !ok {
					goto process
				}
				batch = append(batch, r)
			default:
				goto process
			}
		}
	process:
		resps = resps[:len(batch)]
		rt.dispatch(func() {
			for i, r := range batch {
				resps[i] = p.handleRequest(rt, r)
			}
		})
		for i, r := range batch {
			r.respCh <- resps[i]
		}
	}
}

// handleRequest calls the JS handler on a specific Runtime.
func (p *RuntimePool) handleRequest(r *Runtime, req poolHTTPReq) httpResponse {
	fn := r.poolHandleFn
	if fn.Type() != ekuma.TypeFunction {
		return httpResponse{Status: 500, Body: "handler not installed"}
	}
	headers, err := r.builtins.jsonParse.Invoke(context.Background(), req.headersJSON)
	if err != nil {
		headers = ekuma.Null()
	}
	result, err := r.call(fn, req.method, req.url, req.body, headers, req.href)
	if err != nil {
		return httpResponse{Status: 500, Body: "handler error"}
	}
	raw := r.toGoString(result)

	// Async path: __poolHandleFast handed over the record of the handler's
	// result. Run event loop turns until it is done, as the single-runtime
	// server does for its async handlers.
	if raw == "__async__" {
		raw = "500\n[]\nasync setup failed"
		global := r.vm.Global()
		ctx := context.Background()
		record, err := global.Get(ctx, "__poolPendingResult")
		global.Delete(ctx, "__poolPendingResult")
		if err == nil && record.Type() == ekuma.TypeObject {
			raw = awaitResultRecord(r, record)
		}
	}

	return parseHTTPResponse(raw, r.bytePayloads)
}

// cacheHandlerRef looks up __poolHandleFast for handleRequest.
func (p *RuntimePool) cacheHandlerRef(r *Runtime) {
	fn, err := r.vm.Global().Get(context.Background(), "__poolHandleFast")
	if err == nil && fn.Type() == ekuma.TypeFunction {
		r.poolHandleFn = fn
	}
}

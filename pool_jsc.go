//go:build jsc

package ramune

// workerLoop processes requests from the worker's dedicated channel.
// Batches up to 256 requests per dispatch to minimize overhead.
func (p *RuntimePool) workerLoop(rt *Runtime, ch <-chan poolHTTPReq) {
	var gcCounter int
	interval := rt.gcConfig.GCInterval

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
			rt.drainUnprotectQueue()
			for i, r := range batch {
				resps[i] = p.handleRequest(rt, r)
			}
			if interval > 0 {
				gcCounter += len(batch)
				if gcCounter >= interval {
					gcCounter = 0
					rt.collectGarbageLocked()
				}
			}
		})

		for i, r := range batch {
			r.respCh <- resps[i]
		}
	}
}

// handleRequest calls the JS handler on a specific Runtime.
func (p *RuntimePool) handleRequest(r *Runtime, req poolHTTPReq) httpResponse {
	r.drainUnprotectQueue()

	roots := jsTempRoots{r: r}
	defer roots.release()
	methodJS, _ := roots.conv(req.method)
	urlJS, _ := roots.conv(req.url)
	bodyJS, _ := roots.conv(req.body)

	hdCode := r.jsStringCreate("(" + req.headersJSON + ")")
	headersJS := roots.keep(r.jsEvaluateScript(r.ctx, hdCode, 0, 0, 0, nil))
	r.jsStringRelease(hdCode)
	if headersJS == 0 {
		headersJS = r.jsValueMakeNull(r.ctx)
	}

	fnPtr := r.poolHandleFn
	if fnPtr == 0 {
		return httpResponse{Status: 500, Body: "handler not installed"}
	}

	hrefJS, _ := roots.conv(req.href)
	fnObj := r.jsValueToObject(r.ctx, fnPtr, nil)
	args := []uintptr{methodJS, urlJS, bodyJS, headersJS, hrefJS}
	result := r.jsObjectCallAsFunction(r.ctx, fnObj, 0, uint64(len(args)), args, nil)

	if result == 0 {
		return httpResponse{Status: 500, Body: "handler error"}
	}

	raw := r.jsValueToGoString(result)

	// Async path: __poolHandleFast handed over the record of the handler's
	// result. Run event loop turns until it is done, as the single-runtime
	// server does for its async handlers.
	if raw == "__async__" {
		raw = awaitResultRecordJSC(r, "__poolResult", "__poolPendingResult")
	}

	return parseHTTPResponse(raw, r.bytePayloads)
}

func (p *RuntimePool) cacheHandlerRef(r *Runtime) {
	global := r.jsContextGetGlobalObject(r.ctx)
	name := r.jsStringCreate("__poolHandleFast")
	fn := r.jsObjectGetProperty(r.ctx, global, name, nil)
	r.jsStringRelease(name)
	if fn != 0 && !r.jsValueIsUndefined(r.ctx, fn) {
		r.jsValueProtect(r.ctx, fn)
		r.poolHandleFn = fn
	}
}

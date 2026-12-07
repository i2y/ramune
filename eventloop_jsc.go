//go:build !ekuma

package ramune

import (
	"time"
)

// drainMicrotasks is a no-op for JSC (microtasks run inline during eval).
func (r *Runtime) drainMicrotasks() {}

// nextDelayLocked returns the duration until the next timer fires.
// Returns 0 if there are immediates ready. Returns -1 if no pending timers.
func (r *Runtime) nextDelayLocked() time.Duration {
	jsStr := r.jsStringCreate("__eventLoop.nextDelay()")
	defer r.jsStringRelease(jsStr)
	result := r.jsEvaluateScript(r.ctx, jsStr, 0, 0, 0, nil)
	if result == 0 {
		return -1
	}
	ms := r.jsValueToNumber(r.ctx, result, nil)
	if ms < 0 {
		return -1
	}
	return timerDelay(ms)
}

// runTaskLocked runs the next task of a phase of the event loop and reports
// whether there was one: see runTurnLocked. It calls __eventLoop.runTask
// directly, which the engine does faster than it evaluates a call to it.
// When the call returns, the engine has run the microtasks the task queued.
func (r *Runtime) runTaskLocked(phase int) (bool, error) {
	if r.runTaskFn == 0 {
		fn, err := r.evalScriptLocked("__eventLoop.runTask", "Exec")
		if err != nil {
			return false, err
		}
		if !r.jsValueIsObject(r.ctx, fn) {
			return false, &JSError{Context: "Exec", Message: "__eventLoop.runTask is not a function"}
		}
		r.jsValueProtect(r.ctx, fn)
		r.runTaskFn = fn
	}
	r.drainUnprotectQueue()
	var exc uintptr
	fn := r.jsValueToObject(r.ctx, r.runTaskFn, nil)
	// A small integer is an immediate value, which no collection moves.
	arg := r.jsValueMakeNumber(r.ctx, float64(phase))
	result := r.jsObjectCallAsFunction(r.ctx, fn, 0, 1, []uintptr{arg}, &exc)
	if result == 0 {
		if exc != 0 {
			msg, stack := r.getExceptionInfo(exc)
			return false, &JSError{Context: "Exec", Message: msg, Stack: stack}
		}
		return false, &JSError{Context: "Exec", Message: "JavaScript exception occurred"}
	}
	return r.jsValueToBoolean(r.ctx, result), nil
}

// evalBoolLocked evaluates a JS expression and returns its boolean value.
func (r *Runtime) evalBoolLocked(code string) bool {
	jsStr := r.jsStringCreate(code)
	defer r.jsStringRelease(jsStr)
	result := r.jsEvaluateScript(r.ctx, jsStr, 0, 0, 0, nil)
	if result == 0 {
		return false
	}
	return r.jsValueToBoolean(r.ctx, result)
}

// evalIsUndefinedLocked evaluates a JS expression and checks if the result is undefined.
func (r *Runtime) evalIsUndefinedLocked(code string) bool {
	jsStr := r.jsStringCreate(code)
	defer r.jsStringRelease(jsStr)
	result := r.jsEvaluateScript(r.ctx, jsStr, 0, 0, 0, nil)
	if result == 0 {
		return true
	}
	return r.jsValueIsUndefined(r.ctx, result)
}

// evalStringLocked evaluates a JS expression and returns its string value.
func (r *Runtime) evalStringLocked(code string) string {
	jsStr := r.jsStringCreate(code)
	defer r.jsStringRelease(jsStr)
	var exc uintptr
	result := r.jsEvaluateScript(r.ctx, jsStr, 0, 0, 0, &exc)
	if result == 0 {
		return ""
	}
	return r.jsValueToGoString(result)
}

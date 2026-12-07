//go:build ekuma

package ramune

import "time"

// drainMicrotasks is a no-op: Ekuma runs pending promise jobs before the
// outermost call into the VM returns.
func (r *Runtime) drainMicrotasks() {}

// nextDelayLocked returns the duration until the next timer fires.
// Returns 0 if there are immediates ready. Returns -1 if no pending timers.
func (r *Runtime) nextDelayLocked() time.Duration {
	result, err := r.evaluate("__eventLoop.nextDelay()")
	if err != nil {
		return -1
	}
	ms := r.toNumber(result)
	if ms < 0 {
		return -1
	}
	return timerDelay(ms)
}

// runTaskSources are the calls of __eventLoop.runTask for each phase of the
// event loop, which the script cache keeps parsed.
var runTaskSources = [...]string{
	phaseTimers: "__eventLoop.runTask(0)",
	phasePoll:   "__eventLoop.runTask(1)",
	phaseCheck:  "__eventLoop.runTask(2)",
	phaseClose:  "__eventLoop.runTask(3)",
	phaseTurn:   "__eventLoop.runTask(4)",
}

// runTaskLocked runs the next task of a phase of the event loop and reports
// whether there was one: see runTurnLocked.
func (r *Runtime) runTaskLocked(phase int) (bool, error) {
	result, err := r.evalScriptLocked(runTaskSources[phase], "Exec")
	if err != nil {
		return false, err
	}
	return result.Truthy(), nil
}

// evalBoolLocked evaluates a JS expression and returns its boolean value.
func (r *Runtime) evalBoolLocked(code string) bool {
	result, err := r.evaluate(code)
	if err != nil {
		return false
	}
	return result.Truthy()
}

// evalIsUndefinedLocked evaluates a JS expression and checks if the result is undefined.
func (r *Runtime) evalIsUndefinedLocked(code string) bool {
	result, err := r.evaluate(code)
	if err != nil {
		return true
	}
	return result.IsUndefined()
}

// evalStringLocked evaluates a JS expression and returns its string value.
func (r *Runtime) evalStringLocked(code string) string {
	result, err := r.evaluate(code)
	if err != nil {
		return ""
	}
	return r.toGoString(result)
}

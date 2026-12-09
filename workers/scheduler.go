package workers

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/cronexpr"
	"github.com/i2y/ramune/internal/namedscript"
)

// This file implements the workers package's cron scheduler: the Go-side
// loop that fires a module's scheduled handler at the cron expression's
// due times while the server is idle. The runtime's own Ramune.cron
// manager only runs when the event loop turns, which on a server is while
// a request waits on I/O — so an idle server's schedules never fired.
//
// A scheduler is a goroutine of its own, shared by every runtime one
// Prepared module is attached to with the same cron expressions (ramune
// serve --workers N attaches one Prepared to N runtimes): a Worker's
// trigger fires once per due time, as it does on Cloudflare, not once per
// runtime. Each due time is dispatched on one of the runtimes, in turn,
// through the same RWMutex that runtime's fetch dispatcher uses: requests
// hold the read lock, a dispatch the write lock, so they never run
// concurrently, and Go's RWMutex blocks new readers once a writer waits,
// so a schedule waits at most for the requests already in flight.
// scheduledTime is the due time, not the time the dispatch happened to
// start.

// cronClock abstracts time so tests can drive the scheduler without
// sleeping. The zero implementation is the system clock.
type cronClock interface {
	Now() time.Time
	AfterFunc(d time.Duration, fn func()) cronTimer
}

type cronTimer interface {
	Stop() bool
}

type realCronClock struct{}

func (realCronClock) Now() time.Time { return time.Now() }

func (realCronClock) AfterFunc(d time.Duration, fn func()) cronTimer {
	return time.AfterFunc(d, fn)
}

// schedulerClockOf is the clock new schedulers run on. Tests replace it
// with a manual clock; it is unexported and not part of any API.
var schedulerClockOf = func() cronClock { return realCronClock{} }

// cronTrigger is one cron expression firing the module's scheduled
// handler, with its next due time.
type cronTrigger struct {
	expr  string
	sched cronexpr.Schedule
	next  time.Time
}

// scheduleTarget is a runtime a module is attached to, on which a
// scheduled dispatch can run.
type scheduleTarget struct {
	rt       *ramune.Runtime
	cacheKey string
	gate     *sync.RWMutex

	// Guarded by the scheduler's mu.
	detached bool
	running  chan struct{} // closed when the dispatch running on rt ends
}

// workerScheduler is the scheduler goroutine of a module's cron triggers
// and the runtimes it dispatches them on.
type workerScheduler struct {
	mu       sync.Mutex // guards targets, next, stopped and the targets' state
	targets  []*scheduleTarget
	next     int
	stopped  bool
	triggers []cronTrigger
	clock    cronClock
	stopCh   chan struct{}
	doneCh   chan struct{} // closed when the goroutine has returned
	stopOnce sync.Once
}

// newWorkerScheduler parses the expressions and starts the scheduler
// goroutine, with first as its only target. An expression that does not
// parse is an error at attach time, as it was at register time.
func newWorkerScheduler(exprs []string, first *scheduleTarget) (*workerScheduler, error) {
	s := &workerScheduler{
		targets: []*scheduleTarget{first},
		clock:   schedulerClockOf(),
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	now := s.clock.Now()
	for _, expr := range exprs {
		sched, err := cronexpr.Parse(expr)
		if err != nil {
			return nil, err
		}
		s.triggers = append(s.triggers, cronTrigger{
			expr:  expr,
			sched: sched,
			next:  sched.NextAfter(now),
		})
	}
	go s.run()
	return s, nil
}

// attach adds a runtime to dispatch on, unless the scheduler has stopped
// because every runtime it had left; then it reports false.
func (s *workerScheduler) attach(t *scheduleTarget) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.targets = append(s.targets, t)
	return true
}

// detach removes a runtime: no dispatch starts on it afterwards, and one
// running on it ends before detach returns, so the caller can close the
// runtime. A dispatch still waiting for the runtime's requests goes to
// another runtime once it gets its turn; detach does not wait for
// requests, which the handler's Close drains with its own budget. When
// no runtime is left, the scheduler stops.
func (s *workerScheduler) detach(t *scheduleTarget) {
	s.mu.Lock()
	for i, x := range s.targets {
		if x == t {
			s.targets = append(s.targets[:i:i], s.targets[i+1:]...)
			break
		}
	}
	t.detached = true
	running := t.running
	last := len(s.targets) == 0
	if last {
		s.stopped = true
	}
	s.mu.Unlock()
	if running != nil {
		<-running
	}
	if last {
		s.stop()
	}
}

// stop tells the scheduler goroutine to return, without waiting for it:
// it may be waiting for the requests of a runtime that was detached, and
// returns once it gets its turn there. Safe to call more than once.
func (s *workerScheduler) stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
}

// run waits for the earliest due time of the triggers, dispatches the
// triggers due then, and repeats until stop. A trigger's first due time is
// the first matching minute after the scheduler started: one created at
// 10:30:45 first fires at the next matching minute mark.
func (s *workerScheduler) run() {
	defer close(s.doneCh)
	for {
		now := s.clock.Now()
		var earliest time.Time
		for i := range s.triggers {
			if s.triggers[i].next.IsZero() {
				s.triggers[i].next = s.triggers[i].sched.NextAfter(now)
			}
			if earliest.IsZero() || s.triggers[i].next.Before(earliest) {
				earliest = s.triggers[i].next
			}
		}
		if earliest.IsZero() {
			return
		}
		fired := make(chan struct{}, 1)
		timer := s.clock.AfterFunc(earliest.Sub(now), func() {
			select {
			case fired <- struct{}{}:
			default:
			}
		})
		select {
		case <-fired:
			s.dispatchDue()
		case <-s.stopCh:
			timer.Stop()
			return
		}
	}
}

// dispatchDue dispatches one event per trigger whose due time has
// arrived, with the due time as scheduledTime, then advances the
// trigger past the present time. A due time long past dispatches once,
// not once per missed minute: the dispatches of a suspended server, or
// those a slow dispatch held up, do not pile up.
func (s *workerScheduler) dispatchDue() {
	now := s.clock.Now()
	for i := range s.triggers {
		trig := &s.triggers[i]
		if trig.next.IsZero() || now.Before(trig.next) {
			continue
		}
		due := trig.next
		trig.next = trig.sched.NextAfter(now)
		s.dispatch(due, trig.expr)
	}
}

// dispatch runs the module's scheduled handler once, on the next runtime
// in turn, gated against that runtime's requests.
func (s *workerScheduler) dispatch(due time.Time, expr string) {
	for {
		s.mu.Lock()
		if len(s.targets) == 0 {
			s.mu.Unlock()
			return
		}
		t := s.targets[s.next%len(s.targets)]
		s.next++
		s.mu.Unlock()
		if s.dispatchOn(t, due, expr) {
			return
		}
	}
}

// dispatchOn runs the dispatch on t, unless t was detached after it was
// picked; then it reports false.
func (s *workerScheduler) dispatchOn(t *scheduleTarget, due time.Time, expr string) bool {
	t.gate.Lock()
	defer t.gate.Unlock()
	s.mu.Lock()
	if t.detached {
		s.mu.Unlock()
		return false
	}
	running := make(chan struct{})
	t.running = running
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		t.running = nil
		s.mu.Unlock()
		close(running)
	}()
	code := fmt.Sprintf(
		"__wkScheduledDispatch(%s, %d, %s)",
		jsString(t.cacheKey),
		due.UnixMilli(),
		jsString(expr),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	err := namedscript.EvalAsyncInternal(ctx, t.rt, namedscript.Dispatcher, code)
	// A failing dispatch is reported by the module machinery itself
	// (console.error in the JS); the scheduler keeps running.
	_ = err
	return true
}

// scheduledDispatchJS installs globalThis.__wkScheduledDispatch once per
// Runtime. dueMillis is the due time of the dispatch: the event's
// scheduledTime, as Workers document it, not the time the dispatch
// started.
const scheduledDispatchJS = `
(function() {
	globalThis.__wkScheduledDispatch = async function(__cacheKey, __dueMillis, __cronExpr) {
		var __wk = globalThis[__cacheKey];
		if (!__wk || typeof __wk.scheduled !== "function") return;
		var __env = __buildEnv();
		var __pending = [];
		var __ctx = {
			waitUntil: function(p){ if (p && typeof p.then === "function") __pending.push(p); },
			passThroughOnException: function(){}
		};
		var __event = { scheduledTime: __dueMillis, cron: __cronExpr };
		var __failed = false;
		try {
			await __wk.scheduled(__event, __env, __ctx);
		} catch (e) {
			__failed = true;
			console.error("workers: scheduled handler threw:", e);
		}
		if (typeof globalThis.__workers_observe_cron === "function") {
			try { globalThis.__workers_observe_cron(__cronExpr, __failed); }
			catch (_e) { /* observer must never break the scheduler */ }
		}
		if (__pending.length) await Promise.allSettled(__pending);
	};
})();
`

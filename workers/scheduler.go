package workers

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/i2y/ramune"
	"github.com/i2y/ramune/internal/cronexpr"
)

// This file implements the workers package's cron scheduler: the Go-side
// loop that fires a module's scheduled handler at the cron expression's
// due times while the server is idle. The runtime's own Ramune.cron
// manager only runs when the event loop turns, which on a server is while
// a request waits on I/O — so an idle server's schedules never fired.
//
// The scheduler is a goroutine of its own per runtime. It dispatches each
// due time once, on the runtime the requests use, through the same
// RWMutex the fetch dispatcher uses: requests hold the read lock, a
// dispatch the write lock, so they never run concurrently, and Go's
// RWMutex blocks new readers once a writer waits, so a schedule waits at
// most for the requests already in flight. scheduledTime is the due time,
// not the time the dispatch happened to start.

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

// workerScheduler is the per-runtime scheduler goroutine.
type workerScheduler struct {
	rt       *ramune.Runtime
	cacheKey string
	triggers []cronTrigger
	gate     *sync.RWMutex
	clock    cronClock
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once
}

// newWorkerScheduler parses the expressions and starts the scheduler
// goroutine. An expression that does not parse is an error at attach
// time, as it was at register time.
func newWorkerScheduler(rt *ramune.Runtime, cacheKey string, exprs []string, gate *sync.RWMutex) (*workerScheduler, error) {
	s := &workerScheduler{
		rt:       rt,
		cacheKey: cacheKey,
		gate:     gate,
		clock:    schedulerClockOf(),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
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

// stop ends the scheduler goroutine. Safe to call more than once.
func (s *workerScheduler) stop() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
		<-s.doneCh
	})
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
// trigger past it. A due time long past dispatches once, not once per
// missed minute: the dispatches of a suspended server do not pile up.
func (s *workerScheduler) dispatchDue() {
	now := s.clock.Now()
	for i := range s.triggers {
		trig := &s.triggers[i]
		if trig.next.IsZero() || now.Before(trig.next) {
			continue
		}
		due := trig.next
		trig.next = trig.sched.NextAfter(due)
		s.dispatch(due, trig.expr)
	}
}

// dispatch runs the module's scheduled handler once, gated against the
// runtime's requests.
func (s *workerScheduler) dispatch(due time.Time, expr string) {
	s.gate.Lock()
	defer s.gate.Unlock()
	code := fmt.Sprintf(
		"__wkScheduledDispatch(%s, %d, %s)",
		jsString(s.cacheKey),
		due.UnixMilli(),
		jsString(expr),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	v, err := s.rt.EvalAsyncWithContext(ctx, code)
	if v != nil {
		v.Close()
	}
	if err != nil && err != context.Canceled {
		// A failing dispatch is reported by the module machinery itself
		// (console.error in the JS); the scheduler keeps running.
		return
	}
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

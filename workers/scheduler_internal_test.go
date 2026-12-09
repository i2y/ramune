package workers

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/ramune"
)

// manualClock drives the scheduler in tests: time advances only when the
// test says so, and timers due by then fire, so no test sleeps wait on a
// schedule.
type manualClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*manualTimer
}

type manualTimer struct {
	clock   *manualClock
	due     time.Time
	fn      func()
	stopped bool
}

func newManualClock(now time.Time) *manualClock {
	return &manualClock{now: now}
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) AfterFunc(d time.Duration, fn func()) cronTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &manualTimer{clock: c, due: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, t)
	return t
}

func (t *manualTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	if t.stopped {
		return false
	}
	t.stopped = true
	return true
}

// waitPending waits until a timer is pending: the scheduler has computed
// its next due time from the clock's present time. Advancing the clock
// before that would race with the scheduler goroutine, which could then
// set its timer from the earlier time it read (time.AfterFunc's delay is
// relative to when it is called; the manual clock jumps by minutes).
func (c *manualClock) waitPending(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		pending := false
		for _, tm := range c.timers {
			if !tm.stopped {
				pending = true
				break
			}
		}
		c.mu.Unlock()
		if pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the scheduler never set a timer")
}

// Advance moves the clock to the given time, firing every timer whose due
// time has arrived, in due order.
func (c *manualClock) Advance(to time.Time) {
	c.mu.Lock()
	c.now = to
	var fire []*manualTimer
	rest := c.timers[:0]
	for _, t := range c.timers {
		if t.stopped {
			continue
		}
		if !t.due.After(to) {
			fire = append(fire, t)
		} else {
			rest = append(rest, t)
		}
	}
	c.timers = rest
	c.mu.Unlock()
	sort.Slice(fire, func(i, j int) bool { return fire[i].due.Before(fire[j].due) })
	for _, t := range fire {
		t.fn()
	}
}

// A schedule fires on an idle server at its due time, once per due time,
// and the event's scheduledTime is the due time — not when traffic last
// kept the event loop busy.
func TestSchedulerFiresOnIdleServer(t *testing.T) {
	clock := newManualClock(time.Date(2024, 6, 1, 10, 30, 25, 0, time.UTC))
	restore := schedulerClockOf
	schedulerClockOf = func() cronClock { return clock }
	defer func() { schedulerClockOf = restore }()

	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	defer rt.Close()

	handler, err := Register(rt, "cronworker.ts", `
export default {
	cron: "* * * * *",
	async fetch(req: Request): Promise<Response> {
		return new Response("ok");
	},
	async scheduled(event: any, env: any, ctx: any) {
		var fired = (globalThis as any).__fired || [];
		fired.push(event.scheduledTime + ":" + event.cron);
		(globalThis as any).__fired = fired;
	}
};
`)
	if err != nil {
		t.Fatal(err)
	}
	defer handler.(interface{ Close() error }).Close()

	// The first due time of "* * * * *" after 10:30:25 is 10:31:00.
	first := time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)
	second := first.Add(time.Minute)

	assertFiredTimes(t, rt, clock, first, []int64{first.UnixMilli()})
	// Advancing within the same minute does not fire again.
	clock.waitPending(t)
	clock.Advance(first.Add(30 * time.Second))
	assertFiredTimes(t, rt, clock, second, []int64{first.UnixMilli(), second.UnixMilli()})
}

func assertFiredTimes(t *testing.T, rt *ramune.Runtime, clock *manualClock, advanceTo time.Time, want []int64) {
	t.Helper()
	clock.waitPending(t)
	clock.Advance(advanceTo)
	// The scheduler dispatches on its own goroutine; wait until the
	// dispatch lands, bounded so a broken scheduler fails fast.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, err := rt.Eval("JSON.stringify(globalThis.__fired || [])")
		if err != nil {
			t.Fatal(err)
		}
		got, _ := v.GoString()
		v.Close()
		if firedTimesMatch(got, want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	v, _ := rt.Eval("JSON.stringify(globalThis.__fired || [])")
	got := ""
	if v != nil {
		got, _ = v.GoString()
		v.Close()
	}
	t.Fatalf("fired = %s, want one event per due time %v", got, want)
}

func firedTimesMatch(gotJSON string, want []int64) bool {
	parts := []string{}
	trimmed := strings.Trim(gotJSON, "[]")
	if trimmed == "" && len(want) == 0 {
		return true
	}
	if trimmed != "" {
		parts = strings.Split(trimmed, ",")
	}
	if len(parts) != len(want) {
		return false
	}
	for i, w := range want {
		if parts[i] != fmt.Sprintf(`"%d:* * * * *"`, w) {
			return false
		}
	}
	return true
}

// waitWriterPending waits until a writer waits for gate: from then on
// TryRLock fails, as RLock blocks, for every new reader.
func waitWriterPending(t *testing.T, gate *sync.RWMutex) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !gate.TryRLock() {
			return
		}
		gate.RUnlock()
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the dispatch never waited for the write lock")
}

// A scheduled dispatch never runs concurrently with a request on the same
// runtime, and it is fair: once a dispatch waits, a request that arrives
// after it waits too, so steady traffic cannot starve a schedule.
func TestExecGateSerialization(t *testing.T) {
	gate := &sync.RWMutex{}

	gate.RLock() // a request in flight
	dispatchStarted := make(chan struct{})
	dispatchHolding := make(chan struct{})
	go func() {
		close(dispatchHolding) // the dispatch is queued behind the request
		gate.Lock()
		close(dispatchStarted)
		gate.Unlock()
	}()
	<-dispatchHolding
	// Once the dispatch blocks on the write lock, a second request arrives
	// while the first is still open.
	waitWriterPending(t, gate)
	secondRan := make(chan struct{})
	go func() {
		gate.RLock()
		close(secondRan)
		gate.RUnlock()
	}()

	select {
	case <-dispatchStarted:
		t.Fatal("scheduled dispatch started while a request was active")
	case <-time.After(50 * time.Millisecond):
	}

	// The second request, started after the dispatch began waiting, must
	// not run before it: Go's RWMutex blocks new readers once a writer
	// waits. The old gate let it in, starving the schedule under traffic.
	select {
	case <-secondRan:
		t.Fatal("request started after the dispatch began waiting ran before it")
	case <-time.After(50 * time.Millisecond):
	}

	// The request in flight ends: the dispatch runs.
	gate.RUnlock()
	select {
	case <-dispatchStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduled dispatch did not start after the request ended")
	}
	// The dispatch closes dispatchStarted before releasing the write lock,
	// and the second request's read lock waits for that release, so when
	// the second request runs the dispatch has already run.
	select {
	case <-secondRan:
	case <-time.After(5 * time.Second):
		t.Fatal("second request never ran")
	}

	// While a dispatch holds the write lock, a request waits.
	gate.Lock()
	acquired := make(chan struct{})
	go func() {
		gate.RLock()
		close(acquired)
		gate.RUnlock()
	}()
	select {
	case <-acquired:
		t.Fatal("request started while a scheduled dispatch was active")
	case <-time.After(50 * time.Millisecond):
	}
	gate.Unlock()
	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start after the scheduled dispatch ended")
	}
}

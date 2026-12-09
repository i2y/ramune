package workers

import (
	"encoding/json"
	"fmt"
	"io"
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

	handler, err := Register(rt, "cronworker.ts", cronWorkerSource)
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

// cronWorkerSource is a module whose scheduled handler records each
// event's scheduledTime and cron in globalThis.__fired.
const cronWorkerSource = `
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
`

// useManualClock makes the schedulers the test starts run on a manual
// clock at start.
func useManualClock(t *testing.T, start time.Time) *manualClock {
	t.Helper()
	clock := newManualClock(start)
	restore := schedulerClockOf
	schedulerClockOf = func() cronClock { return clock }
	t.Cleanup(func() { schedulerClockOf = restore })
	return clock
}

// newCronRuntime returns a runtime for a workers module, closed when the
// test ends.
func newCronRuntime(t *testing.T) *ramune.Runtime {
	t.Helper()
	rt, err := ramune.New(ramune.NodeCompat(), ramune.WithFetch())
	if err != nil {
		t.Skipf("engine not available: %v", err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt
}

// attachCron attaches p to rt and returns the handler.
func attachCron(t *testing.T, rt *ramune.Runtime, p *Prepared) *workerHandler {
	t.Helper()
	h, err := AttachPrepared(rt, p)
	if err != nil {
		t.Fatal(err)
	}
	return h.(*workerHandler)
}

// firedOf returns the scheduledTime of each event rt's scheduled handler
// ran, in order.
func firedOf(t *testing.T, rt *ramune.Runtime) []int64 {
	t.Helper()
	v, err := rt.Eval(`JSON.stringify((globalThis.__fired || []).map(function (s) { return Number(s.split(":")[0]); }))`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	got, _ := v.GoString()
	out := []int64{}
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// waitFired waits, bounded, until the scheduled handlers of rts together
// ran want events, and returns each runtime's.
func waitFired(t *testing.T, want int, rts ...*ramune.Runtime) [][]int64 {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := make([][]int64, len(rts))
		n := 0
		for i, rt := range rts {
			got[i] = firedOf(t, rt)
			n += len(got[i])
		}
		if n >= want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func millis(ts ...time.Time) []int64 {
	out := []int64{}
	for _, tm := range ts {
		out = append(out, tm.UnixMilli())
	}
	return out
}

func sameMillis(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The runtimes one Prepared module is attached to share its schedule, as
// a Worker's cron trigger fires once per due time however many isolates
// serve it: each due time runs the scheduled handler on one runtime, in
// turn. A closed handler's runtime gets no more events, and closing the
// last one stops the scheduler.
func TestSchedulerFiresOnceAcrossRuntimes(t *testing.T) {
	clock := useManualClock(t, time.Date(2024, 6, 1, 10, 30, 25, 0, time.UTC))
	p, err := Prepare("cronworker.ts", cronWorkerSource)
	if err != nil {
		t.Fatal(err)
	}
	rtA, rtB := newCronRuntime(t), newCronRuntime(t)
	hA := attachCron(t, rtA, p)
	hB := attachCron(t, rtB, p)
	if hA.scheduler == nil || hA.scheduler != hB.scheduler {
		t.Fatal("the runtimes of one module have schedulers of their own")
	}

	first := time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)
	due := func(i int) time.Time { return first.Add(time.Duration(i) * time.Minute) }
	for i := 0; i < 4; i++ {
		clock.waitPending(t)
		clock.Advance(due(i))
		waitFired(t, i+1, rtA, rtB)
	}
	got := waitFired(t, 4, rtA, rtB)
	if !sameMillis(got[0], millis(due(0), due(2))) || !sameMillis(got[1], millis(due(1), due(3))) {
		t.Fatalf("fired A=%v B=%v, want A=%v B=%v", got[0], got[1], millis(due(0), due(2)), millis(due(1), due(3)))
	}

	if err := hA.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 4; i < 6; i++ {
		clock.waitPending(t)
		clock.Advance(due(i))
		waitFired(t, i+1, rtA, rtB)
	}
	got = waitFired(t, 6, rtA, rtB)
	if !sameMillis(got[0], millis(due(0), due(2))) || !sameMillis(got[1], millis(due(1), due(3), due(4), due(5))) {
		t.Fatalf("after closing A: fired A=%v B=%v, want A=%v B=%v", got[0], got[1], millis(due(0), due(2)), millis(due(1), due(3), due(4), due(5)))
	}

	s := hB.scheduler
	if err := hB.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("the scheduler kept running after every handler closed")
	}

	// Attaching the module again starts a new scheduler.
	rtC := newCronRuntime(t)
	hC := attachCron(t, rtC, p)
	defer hC.Close()
	if hC.scheduler == nil || hC.scheduler == s {
		t.Fatal("attaching after every handler closed reused the stopped scheduler")
	}
}

// A schedule whose due times passed while the server could not dispatch
// (suspended, or held up by a slow dispatch) runs once for them, then
// keeps its times: the missed minutes do not run one after another.
func TestSchedulerRunsMissedDueTimesOnce(t *testing.T) {
	clock := useManualClock(t, time.Date(2024, 6, 1, 10, 30, 25, 0, time.UTC))
	rt := newCronRuntime(t)
	handler, err := Register(rt, "cronworker.ts", cronWorkerSource)
	if err != nil {
		t.Fatal(err)
	}
	defer handler.(io.Closer).Close()

	first := time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)
	clock.waitPending(t)
	clock.Advance(time.Date(2024, 6, 1, 10, 45, 10, 0, time.UTC))
	if got := waitFired(t, 1, rt)[0]; !sameMillis(got, millis(first)) {
		t.Fatalf("after 15 missed minutes: fired %v, want %v", got, millis(first))
	}
	clock.waitPending(t)
	clock.Advance(time.Date(2024, 6, 1, 10, 45, 20, 0, time.UTC))
	next := time.Date(2024, 6, 1, 10, 46, 0, 0, time.UTC)
	clock.waitPending(t)
	clock.Advance(next)
	if got := waitFired(t, 2, rt)[0]; !sameMillis(got, millis(first, next)) {
		t.Fatalf("fired %v, want %v", got, millis(first, next))
	}
}

// Closing a handler does not wait for the requests in flight on its
// runtime, even while a dispatch waits for them: that dispatch runs on
// another runtime once it gets its turn.
func TestSchedulerDetachSkipsWaitingDispatch(t *testing.T) {
	clock := useManualClock(t, time.Date(2024, 6, 1, 10, 30, 25, 0, time.UTC))
	p, err := Prepare("cronworker.ts", cronWorkerSource)
	if err != nil {
		t.Fatal(err)
	}
	rtA, rtB := newCronRuntime(t), newCronRuntime(t)
	hA := attachCron(t, rtA, p)
	hB := attachCron(t, rtB, p)
	defer hB.Close()

	gateA := hA.schedTarget.gate
	gateA.RLock() // a request in flight on A
	due := time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)
	clock.waitPending(t)
	clock.Advance(due)
	waitWriterPending(t, gateA) // the dispatch picked A and waits

	closed := make(chan error, 1)
	go func() { closed <- hA.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		gateA.RUnlock()
		t.Fatal("Close waited for the request in flight")
	}

	gateA.RUnlock()
	got := waitFired(t, 1, rtA, rtB)
	if len(got[0]) != 0 || !sameMillis(got[1], millis(due)) {
		t.Fatalf("fired A=%v B=%v, want A=[] B=%v", got[0], got[1], millis(due))
	}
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

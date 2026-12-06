package ramune

import "time"

// monotonicEpoch is a time.Now reading, so it carries Go's monotonic clock.
// time.Since(monotonicEpoch) therefore advances independently of wall-clock
// adjustments. The process timers and process.hrtime share this arbitrary
// epoch, as Node's high-resolution time is relative to an arbitrary time.
var monotonicEpoch = time.Now()

func monotonicNanoseconds() int64 {
	return time.Since(monotonicEpoch).Nanoseconds()
}

func monotonicMilliseconds() float64 {
	return float64(monotonicNanoseconds()) / float64(time.Millisecond)
}

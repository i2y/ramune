package ramune

import (
	"crypto/rand"
	"encoding/binary"
	"sync"
	"uuid"
)

// bunUUIDv7 is the state of Bun.randomUUIDv7, one per process as in Bun.
// The UUIDs of one timestamp count up in a 12-bit counter that starts at a
// random value in [0, 0x7ff]; when it passes 0xfff, the timestamp the UUIDs
// carry moves one millisecond ahead and the counter starts again at a random
// value. Any other timestamp, a smaller one too, starts afresh.
var bunUUIDv7 struct {
	mu      sync.Mutex
	started bool
	given   int64 // the timestamp of the last call
	ts      int64 // the timestamp the last UUID carries
	counter uint16
}

// goBunUUIDv7 is __go_bun_uuid_v7(timestamp): a version 7 UUID for the
// timestamp, an integer number of milliseconds in [0, 2^48) that the script
// has checked, in its dashed form. Bytes 0 to 5 hold the timestamp, the
// version nibble and the counter fill bytes 6 and 7, and the rest is random
// but for the variant bits.
func goBunUUIDv7(args []any) (any, error) {
	ms, _ := goFuncArg(args, 0).(float64)
	given := int64(ms)
	var u uuid.UUID
	rand.Read(u[:]) // crypto/rand.Read never returns an error
	fresh := binary.BigEndian.Uint16(u[6:8]) & 0x7ff
	g := &bunUUIDv7
	g.mu.Lock()
	if g.started && given == g.given {
		g.counter++
		if g.counter > 0xfff {
			g.ts++
			g.counter = fresh
		}
	} else {
		g.started = true
		g.given, g.ts = given, given
		g.counter = fresh
	}
	ts, counter := g.ts, g.counter
	g.mu.Unlock()
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], uint64(ts))
	copy(u[0:6], stamp[2:8])
	u[6] = 0x70 | byte(counter>>8)
	u[7] = byte(counter)
	u[8] = 0x80 | u[8]&0x3f
	return u.String(), nil
}

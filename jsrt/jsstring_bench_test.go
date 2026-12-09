package jsrt

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

func nowNanos() int64 { return time.Now().UnixNano() }

// naiveDecodeUTF16 is what the helpers did before the decode cache: a
// full decode into a fresh []uint16 on every call. The "old helpers"
// benchmark numbers measure this loop with per-call decoding.
func naiveDecodeUTF16(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			out = append(out, uint16(c))
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			out = append(out, 0xFFFD)
			i++
			continue
		}
		if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			out = append(out, uint16(hi), uint16(lo))
		} else {
			out = append(out, uint16(r))
		}
		i += size
	}
	return out
}

func naiveCharCodeAt(s string, i int) float64 {
	units := naiveDecodeUTF16(s)
	if i < 0 || i >= len(units) {
		return 0 // NaN handling irrelevant to the benchmark
	}
	return float64(units[i])
}

var benchASCII = strings.Repeat("abcdefghij", 100*1024)    // 1 MiB ASCII
var benchNonASCII = strings.Repeat("日本語のテキストです。", 52*1024) // ~1 MiB non-ASCII

func benchLoop(b *testing.B, s string, f func(string, int) float64) {
	b.Helper()
	b.ReportAllocs()
	n := StrLen(s)
	b.ResetTimer()
	for k := 0; k < b.N; k++ {
		sum := 0.0
		for i := 0; i < n; i++ {
			sum += f(s, i)
		}
		if sum < 0 {
			b.Fatal("impossible")
		}
	}
}

var benchSmallASCII = benchASCII[:8*1024]
var benchSmallNonASCII = benchNonASCII[:8*1024]

func BenchmarkCharCodeAtLoopASCII(b *testing.B)    { benchLoop(b, benchASCII, CharCodeAt) }
func BenchmarkCharCodeAtLoopNonASCII(b *testing.B) { benchLoop(b, benchNonASCII, CharCodeAt) }

// The old per-call-decode helpers are quadratic in the string length for
// this loop; 1 MiB inputs would take hours. They are benchmarked on 8
// KiB inputs, at which size the loop is measurable — the quadratic
// scaling makes the comparison at 1 MiB orders of magnitude worse than
// what these numbers show.
func BenchmarkCharCodeAtLoopASCII_Old(b *testing.B) { benchLoop(b, benchSmallASCII, naiveCharCodeAt) }
func BenchmarkCharCodeAtLoopNonASCII_Old(b *testing.B) {
	benchLoop(b, benchSmallNonASCII, naiveCharCodeAt)
}

// TestCharCodeAtLoopScalesLinearly fails if doubling the input length
// more than triples the loop time — a quadratic implementation squares.
// Wall-clock measurement noise is absorbed by the generous factor and by
// taking the best of several repetitions.
func TestCharCodeAtLoopScalesLinearly(t *testing.T) {
	if testing.Short() {
		t.Skip("scaling test needs stable timing")
	}
	measure := func(s string) float64 {
		n := StrLen(s)
		best := 1e18
		for rep := 0; rep < 5; rep++ {
			start := nowNanos()
			sum := 0.0
			for i := 0; i < n; i++ {
				sum += CharCodeAt(s, i)
			}
			el := float64(nowNanos() - start)
			if sum < 0 {
				t.Fatal("impossible")
			}
			if el < best {
				best = el
			}
		}
		return best
	}
	for _, gen := range []struct {
		name string
		unit string
	}{
		{"ascii", "abcdefghij"},
		{"nonascii", "日本語のテキストです。"},
	} {
		half := strings.Repeat(gen.unit, 8*1024)
		full := half + half
		// Warm both strings into the cache before timing.
		measure(half)
		measure(full)
		th := measure(half)
		tf := measure(full)
		if tf > 3*th {
			t.Errorf("%s: doubling length %d -> %d multiplied time %.0fns -> %.0fns (%.1fx, want <= 3x)",
				gen.name, len(half), len(full), th, tf, tf/th)
		}
	}
}

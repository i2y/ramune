package cronexpr

import (
	"testing"
	"time"
)

func TestParseAndNextAfter(t *testing.T) {
	start := time.Date(2024, 6, 1, 10, 30, 25, 0, time.UTC) // a Saturday
	for _, tt := range []struct {
		expr string
		want time.Time
	}{
		{"* * * * *", time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)},
		{"*/5 * * * *", time.Date(2024, 6, 1, 10, 35, 0, 0, time.UTC)},
		{"30 9 * * 1-5", time.Date(2024, 6, 3, 9, 30, 0, 0, time.UTC)}, // Monday
		{"31 10 * * *", time.Date(2024, 6, 1, 10, 31, 0, 0, time.UTC)},
		{"0 0 1 1 *", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)},
	} {
		s, err := Parse(tt.expr)
		if err != nil {
			t.Errorf("Parse(%q): %v", tt.expr, err)
			continue
		}
		if got := s.NextAfter(start); !got.Equal(tt.want) {
			t.Errorf("NextAfter(%q) = %v, want %v", tt.expr, got, tt.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, expr := range []string{"* * * *", "a * * * *", "*/0 * * * *", "*/x * * * *", "1-x * * * *"} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q) did not fail", expr)
		}
	}
}

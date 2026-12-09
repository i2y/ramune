// Package cronexpr parses 5-field cron expressions (minute, hour, day,
// month, weekday) and computes their due times. The runtime's cron
// manager and the workers package's scheduler share it, so both parse
// and advance schedules the same way.
package cronexpr

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is a parsed cron expression (minute, hour, day, month,
// weekday). An empty field is the wildcard.
type Schedule struct {
	minute  []int // 0-59
	hour    []int // 0-23
	day     []int // 1-31
	month   []int // 1-12
	weekday []int // 0-6 (Sunday=0)
}

// Parse parses a 5-field cron expression.
func Parse(expr string) (Schedule, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return Schedule{}, fmt.Errorf("cron: expected 5 fields, got %d", len(fields))
	}
	minute, err := parseField(fields[0], 0, 59)
	if err != nil {
		return Schedule{}, fmt.Errorf("cron minute: %w", err)
	}
	hour, err := parseField(fields[1], 0, 23)
	if err != nil {
		return Schedule{}, fmt.Errorf("cron hour: %w", err)
	}
	day, err := parseField(fields[2], 1, 31)
	if err != nil {
		return Schedule{}, fmt.Errorf("cron day: %w", err)
	}
	month, err := parseField(fields[3], 1, 12)
	if err != nil {
		return Schedule{}, fmt.Errorf("cron month: %w", err)
	}
	weekday, err := parseField(fields[4], 0, 6)
	if err != nil {
		return Schedule{}, fmt.Errorf("cron weekday: %w", err)
	}
	return Schedule{minute: minute, hour: hour, day: day, month: month, weekday: weekday}, nil
}

// NextAfter returns the first minute mark after t that the schedule
// matches.
func (s Schedule) NextAfter(t time.Time) time.Time {
	t = t.Add(time.Minute).Truncate(time.Minute)
	for i := 0; i < 525600; i++ { // scan up to 1 year
		if s.Matches(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{} // should not happen
}

// Matches reports whether the schedule matches t's minute, hour, day,
// month and weekday.
func (s Schedule) Matches(t time.Time) bool {
	return fieldMatches(s.minute, t.Minute()) &&
		fieldMatches(s.hour, t.Hour()) &&
		fieldMatches(s.day, t.Day()) &&
		fieldMatches(s.month, int(t.Month())) &&
		fieldMatches(s.weekday, int(t.Weekday()))
}

func fieldMatches(set []int, val int) bool {
	if len(set) == 0 {
		return true // wildcard
	}
	for _, v := range set {
		if v == val {
			return true
		}
	}
	return false
}

// parseField parses one cron field: "*", a number, a comma list, a range
// "a-b", or a step "*/n" / "a-b/n". An empty result means wildcard.
func parseField(field string, min, max int) ([]int, error) {
	if field == "*" {
		return nil, nil // wildcard
	}
	var result []int
	for _, part := range strings.Split(field, ",") {
		if strings.Contains(part, "/") {
			// step: */N or M-N/S
			parts := strings.SplitN(part, "/", 2)
			step, err := strconv.Atoi(parts[1])
			if err != nil || step <= 0 {
				return nil, fmt.Errorf("invalid step: %s", part)
			}
			start, end := min, max
			if parts[0] != "*" {
				rng := strings.SplitN(parts[0], "-", 2)
				start, err = strconv.Atoi(rng[0])
				if err != nil {
					return nil, fmt.Errorf("invalid range: %s", part)
				}
				if len(rng) == 2 {
					end, err = strconv.Atoi(rng[1])
					if err != nil {
						return nil, fmt.Errorf("invalid range: %s", part)
					}
				}
			}
			for i := start; i <= end; i += step {
				result = append(result, i)
			}
		} else if strings.Contains(part, "-") {
			rng := strings.SplitN(part, "-", 2)
			lo, err1 := strconv.Atoi(rng[0])
			hi, err2 := strconv.Atoi(rng[1])
			if err1 != nil || err2 != nil {
				return nil, fmt.Errorf("invalid range: %s", part)
			}
			for i := lo; i <= hi; i++ {
				result = append(result, i)
			}
		} else {
			v, err := strconv.Atoi(part)
			if err != nil {
				return nil, fmt.Errorf("invalid value: %s", part)
			}
			result = append(result, v)
		}
	}
	return result, nil
}

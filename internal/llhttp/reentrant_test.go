package llhttp

import (
	"bytes"
	"testing"
)

// TestSpanBytes checks the bytes a span callback gets when the span's
// start and end lie in different data, which an Execute inside a callback
// causes: those between the two positions when both lie in one slice, as
// C's pointers give them, and nil otherwise.
func TestSpanBytes(t *testing.T) {
	a := []byte("0123456789")
	other := []byte("abcdefghij")
	for _, tc := range []struct {
		name      string
		startData []byte
		start     int
		data      []byte
		end       int
		want      []byte
	}{
		{"same data", a, 2, a, 5, []byte("234")},
		{"same data, empty", a, 4, a, 4, []byte{}},
		{"same data, start after end", a, 6, a, 3, nil},
		{"start in a slice of the data", a[3:], 1, a, 6, []byte("45")},
		{"end in a slice of the start's data", a, 1, a[2:5], 2, []byte("123")},
		{"start after end in overlapping slices", a, 6, a[2:5], 1, nil},
		{"different arrays", other, 1, a, 5, nil},
		{"no start data", nil, -1, a, 5, nil},
	} {
		got := spanBytes(tc.startData, tc.start, tc.data, tc.end)
		if (got == nil) != (tc.want == nil) || !bytes.Equal(got, tc.want) {
			t.Errorf("%s: spanBytes = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestExecuteInsideCallback runs an Execute inside a callback that leaves a
// body span open in its own data, which the outer Execute then reports as
// it ends: the span lies in two buffers, so the callback gets nil, and
// nothing reads the outer data with the inner call's positions.
func TestExecuteInsideCallback(t *testing.T) {
	var p Parser
	var bodies [][]byte
	nested := false
	// The flags of the outer message, which has a body, stay: the inner
	// message's body starts after its headers.
	inner := []byte("GET /n HTTP/1.1\r\n\r\nabc")
	settings := &Settings{
		OnHeadersComplete: func(p *Parser) int {
			if !nested {
				nested = true
				if err := p.Execute(inner); err != ErrOK {
					t.Errorf("inner Execute: %s", err.Name())
				}
			}
			return 0
		},
		OnBody: func(p *Parser, at []byte) int {
			bodies = append(bodies, at)
			return 0
		},
	}
	p.Init(TypeRequest, settings)
	outer := []byte("GET / HTTP/1.1\r\nContent-Length: 5\r\n\r\n")
	if err := p.Execute(outer); err != ErrOK {
		t.Fatalf("outer Execute: %s %s", err.Name(), p.ErrorReason())
	}
	if len(bodies) != 2 || string(bodies[0]) != "abc" || bodies[1] != nil {
		t.Fatalf("bodies = %q, want [\"abc\" nil]", bodies)
	}
}

// TestExecuteInsideSequenceMatch runs an Execute inside a callback while
// the outer Execute matches a method: each call reads its own data.
func TestExecuteInsideSequenceMatch(t *testing.T) {
	var p Parser
	var urls []string
	settings := &Settings{
		OnMessageBegin: func(p *Parser) int {
			if len(urls) == 0 {
				urls = append(urls, "begin")
				p.Execute([]byte("x"))
			}
			return 0
		},
		OnURL: func(p *Parser, at []byte) int {
			urls = append(urls, string(at))
			return 0
		},
	}
	p.Init(TypeRequest, settings)
	// The inner Execute fails on "x" and leaves its error, which the outer
	// run does not look at until it ends.
	p.Execute([]byte("CONNECT host:1 HTTP/1.1\r\n\r\n"))
	if len(urls) == 0 || urls[0] != "begin" {
		t.Fatalf("urls = %q", urls)
	}
}

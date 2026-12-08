// Code translated from llhttp 9.4.4 (https://github.com/nodejs/llhttp).
//
// Copyright Fedor Indutny, 2018.
//
// Permission is hereby granted, free of charge, to any person obtaining a
// copy of this software and associated documentation files (the
// "Software"), to deal in the Software without restriction, including
// without limitation the rights to use, copy, modify, merge, publish,
// distribute, sublicense, and/or sell copies of the Software, and to permit
// persons to whom the Software is furnished to do so, subject to the
// following conditions:
//
// The above copyright notice and this permission notice shall be included
// in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS
// OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
// MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN
// NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM,
// DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
// OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE
// USE OR OTHER DEALINGS IN THE SOFTWARE.

package llhttp

import (
	"fmt"
	"reflect"
	"testing"
)

var benchmarkGET = []byte("GET /index.html HTTP/1.1\r\n" +
	"Host: example.com\r\n" +
	"User-Agent: ramune-benchmark\r\n" +
	"Accept: text/html,application/xhtml+xml\r\n" +
	"Accept-Language: en-US,en;q=0.9\r\n" +
	"Accept-Encoding: gzip, deflate, br\r\n" +
	"Connection: keep-alive\r\n" +
	"Cache-Control: no-cache\r\n" +
	"Pragma: no-cache\r\n" +
	"\r\n")

var benchmarkChunkedResponse = []byte("HTTP/1.1 200 OK\r\n" +
	"Content-Type: text/plain\r\n" +
	"Transfer-Encoding: chunked\r\n" +
	"Connection: keep-alive\r\n" +
	"\r\n" +
	"10\r\n0123456789abcdef\r\n" +
	"8\r\n12345678\r\n" +
	"0\r\n\r\n")

func BenchmarkExecute(b *testing.B) {
	b.Run("GETRequest8Headers", func(b *testing.B) {
		settings := &Settings{}
		var parser Parser
		parser.Init(TypeRequest, settings)
		b.SetBytes(int64(len(benchmarkGET)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if errno := parser.Execute(benchmarkGET); errno != ErrOK {
				b.Fatalf("Execute = %v", errno)
			}
		}
	})
	b.Run("ChunkedPOSTResponse", func(b *testing.B) {
		settings := &Settings{}
		var parser Parser
		parser.Init(TypeResponse, settings)
		b.SetBytes(int64(len(benchmarkChunkedResponse)))
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if errno := parser.Execute(benchmarkChunkedResponse); errno != ErrOK {
				b.Fatalf("Execute = %v", errno)
			}
		}
	})
}

func FuzzExecute(f *testing.F) {
	seeds := [][]byte{
		[]byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n"),
		[]byte("POST /x HTTP/1.1\r\nContent-Length: 3\r\n\r\nabc"),
		[]byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n1\r\na\r\n0\r\n\r\n"),
		[]byte("GET /up HTTP/1.1\r\nConnection: upgrade\r\nUpgrade: test\r\n\r\nxyz"),
		[]byte("not http at all\r\n"),
		{0, 1, 2, 3, 4, 5, 255, 254, 253},
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		whole := fuzzExecuteRun(input, nil)
		if len(input) < 2 {
			return
		}
		seed := fuzzSeed(input)
		limit := len(input) - 1
		first := 1 + int(seed%uint64(limit))
		seed = seed*6364136223846793005 + 1442695040888963407
		second := 1 + int(seed%uint64(limit))
		for _, splits := range [][]int{{first}, {second}} {
			got := fuzzExecuteRun(input, splits)
			if !got.equal(whole) {
				t.Fatalf("split %v differs: errno %d/%d\nsplit events: %#v\nwhole events: %#v", splits, got.errno, whole.errno, got.events, whole.events)
			}
		}
		if len(input) >= 3 && first != second {
			if first > second {
				first, second = second, first
			}
			got := fuzzExecuteRun(input, []int{first, second})
			if !got.equal(whole) {
				t.Fatalf("splits %d,%d differ: errno %d/%d\nsplit events: %#v\nwhole events: %#v", first, second, got.errno, whole.errno, got.events, whole.events)
			}
		}
	})
}

func fuzzSeed(input []byte) uint64 {
	seed := uint64(1469598103934665603)
	for _, b := range input {
		seed ^= uint64(b)
		seed *= 1099511628211
	}
	return seed
}

type fuzzEvent struct {
	span   bool
	flush  bool
	name   string
	off    int
	length int
	data   string
}

type fuzzCapture struct {
	parser Parser
	base   int
	events []fuzzEvent
}

type fuzzResult struct {
	errno    Errno
	reason   string
	errorPos int
	events   []fuzzEvent
}

func (r fuzzResult) equal(other fuzzResult) bool {
	return r.errno == other.errno && r.reason == other.reason && r.errorPos == other.errorPos && reflect.DeepEqual(r.events, other.events)
}

func newFuzzCapture() *fuzzCapture {
	c := &fuzzCapture{}
	settings := &Settings{}
	c.parser.Init(TypeBoth, settings)
	mark := func(name string) func(*Parser) int {
		return func(p *Parser) int {
			c.events = append(c.events, fuzzEvent{name: name, off: c.base + p.callbackPos})
			return 0
		}
	}
	span := func(name string) func(*Parser, []byte) int {
		return func(p *Parser, at []byte) int {
			c.events = append(c.events, fuzzEvent{span: true, flush: p.spanFlush, name: name, off: c.base + p.spanStart, length: len(at), data: string(at)})
			return 0
		}
	}
	settings.OnMessageBegin = mark("message-begin")
	settings.OnMessageComplete = mark("message-complete")
	settings.OnProtocolComplete = mark("protocol-complete")
	settings.OnURLComplete = mark("url-complete")
	settings.OnStatusComplete = mark("status-complete")
	settings.OnMethodComplete = mark("method-complete")
	settings.OnVersionComplete = mark("version-complete")
	settings.OnHeaderFieldComplete = mark("header-field-complete")
	settings.OnHeaderValueComplete = mark("header-value-complete")
	settings.OnChunkExtensionNameComplete = mark("chunk-extension-name-complete")
	settings.OnChunkExtensionValueComplete = mark("chunk-extension-value-complete")
	settings.OnChunkComplete = mark("chunk-complete")
	settings.OnReset = mark("reset")
	settings.OnProtocol = span("protocol")
	settings.OnURL = span("url")
	settings.OnStatus = span("status")
	settings.OnMethod = span("method")
	settings.OnVersion = span("version")
	settings.OnHeaderField = span("header-field")
	settings.OnHeaderValue = span("header-value")
	settings.OnBody = span("body")
	settings.OnChunkExtensionName = span("chunk-extension-name")
	settings.OnChunkExtensionValue = span("chunk-extension-value")
	settings.OnHeadersComplete = func(p *Parser) int {
		c.events = append(c.events, fuzzEvent{name: fmt.Sprintf("headers-complete/%d/%d/%d/%x/%d", p.Type(), p.Method(), p.StatusCode(), uint16(p.Flags()), p.ContentLength()), off: c.base + p.callbackPos})
		return 0
	}
	settings.OnChunkHeader = func(p *Parser) int {
		c.events = append(c.events, fuzzEvent{name: fmt.Sprintf("chunk-header/%d", p.ContentLength()), off: c.base + p.callbackPos})
		return 0
	}
	return c
}

func fuzzExecuteRun(input []byte, splits []int) fuzzResult {
	c := newFuzzCapture()
	boundaries := []int{0}
	boundaries = append(boundaries, splits...)
	boundaries = append(boundaries, len(input))
	if len(splits) == 0 {
		boundaries = []int{0, len(input)}
	}
	var errno Errno
	errorPos := -1
	for i := 0; i+1 < len(boundaries); i++ {
		start, end := boundaries[i], boundaries[i+1]
		if start == end && len(splits) != 0 {
			continue
		}
		base := start
		paused := false
		for {
			c.base = base
			errno = c.parser.Execute(input[base:end])
			if errno != ErrPaused {
				break
			}
			pos := base + c.parser.ErrorPos()
			if paused && pos == base {
				panic("can't make progress after pause")
			}
			c.events = append(c.events, fuzzEvent{name: "pause", off: pos})
			c.parser.Resume()
			base = pos
			paused = true
		}
		if errno != ErrOK {
			if c.parser.ErrorPos() >= 0 {
				errorPos = base + c.parser.ErrorPos()
			}
			return c.result(errno, errorPos)
		}
	}
	return c.result(ErrOK, -1)
}

func (c *fuzzCapture) result(errno Errno, errorPos int) fuzzResult {
	return fuzzResult{
		errno: errno, reason: c.parser.ErrorReason(), errorPos: errorPos,
		events: canonicalFuzzEvents(c.events, errno),
	}
}

// canonicalFuzzEvents applies the span rule needed for streaming callbacks:
// adjacent pieces of one span are one logical span. A piece flushed only
// because an input chunk ended is speculative; if parsing later errors before
// that span's terminating in-band callback, the whole-input execution never
// had a corresponding callback, so those dangling pieces are not part of the
// comparable logical stream. Terminated spans, and spans still open when an
// error-free Execute reaches the end of all input, remain comparable.
func canonicalFuzzEvents(events []fuzzEvent, errno Errno) []fuzzEvent {
	parseError := errno != ErrOK && errno != ErrPausedUpgrade && errno != ErrPausedH2Upgrade
	var out []fuzzEvent
	for i := 0; i < len(events); {
		event := events[i]
		if !event.span {
			out = append(out, event)
			i++
			continue
		}
		merged := event
		allFlush := event.flush
		j := i + 1
		for j < len(events) {
			next := events[j]
			if !next.span || next.name != merged.name || next.off != merged.off+merged.length {
				break
			}
			merged.length += next.length
			merged.data += next.data
			allFlush = allFlush && next.flush
			j++
		}
		merged.flush = false
		if !(parseError && allFlush) {
			out = append(out, merged)
		}
		i = j
	}
	return out
}

func ExampleParser() {
	var parser Parser
	parser.Init(TypeRequest, &Settings{
		OnURL: func(p *Parser, at []byte) int {
			fmt.Println(string(at))
			return 0
		},
	})
	_ = parser.Execute([]byte("GET /example HTTP/1.1\r\n\r\n"))
	// Output: /example
}

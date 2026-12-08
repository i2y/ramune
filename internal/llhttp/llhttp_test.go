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

func TestPipelineChunkedUpgradeAndPause(t *testing.T) {
	first := "POST /one HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n"
	second := "GET /upgrade HTTP/1.1\r\nConnection: upgrade\r\nUpgrade: websocket\r\n\r\n"
	var events []string
	chunkCompletions := 0
	settings := &Settings{
		OnMessageBegin: func(p *Parser) int {
			events = append(events, "message-begin")
			return 0
		},
		OnURL: func(p *Parser, at []byte) int {
			events = append(events, "url="+string(at))
			return 0
		},
		OnHeaderField: func(p *Parser, at []byte) int {
			events = append(events, "field="+string(at))
			return 0
		},
		OnHeaderValue: func(p *Parser, at []byte) int {
			events = append(events, "value="+string(at))
			return 0
		},
		OnHeadersComplete: func(p *Parser) int {
			events = append(events, fmt.Sprintf("headers-complete method=%s length=%d", MethodName(p.Method()), p.ContentLength()))
			return 0
		},
		OnBody: func(p *Parser, at []byte) int {
			events = append(events, "body="+string(at))
			return 0
		},
		OnChunkHeader: func(p *Parser) int {
			events = append(events, fmt.Sprintf("chunk-header=%d", p.ContentLength()))
			return 0
		},
		OnChunkComplete: func(p *Parser) int {
			chunkCompletions++
			events = append(events, fmt.Sprintf("chunk-complete-%d", chunkCompletions))
			if chunkCompletions == 1 {
				return int(ErrPaused)
			}
			return 0
		},
		OnMessageComplete: func(p *Parser) int {
			events = append(events, "message-complete")
			return 0
		},
	}
	var parser Parser
	parser.Init(TypeRequest, settings)

	code := parser.Execute([]byte(first))
	if code != ErrPaused {
		t.Fatalf("first Execute = %v (%s), want HPE_PAUSED", code, code.Name())
	}
	pausePos := parser.ErrorPos()
	if pausePos != len("POST /one HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n") {
		t.Fatalf("pause ErrorPos = %d", pausePos)
	}
	if got, want := parser.ErrorReason(), "on_chunk_complete pause"; got != want {
		t.Fatalf("pause reason = %q, want %q", got, want)
	}
	parser.Resume()
	code = parser.Execute([]byte(first)[pausePos:])
	if code != ErrOK {
		t.Fatalf("resumed Execute = %v (%s)", code, code.Name())
	}

	upgradeInput := []byte(second + "not-http")
	code = parser.Execute(upgradeInput)
	if code != ErrPausedUpgrade {
		t.Fatalf("upgrade Execute = %v (%s), want HPE_PAUSED_UPGRADE", code, code.Name())
	}
	if got, want := parser.ErrorPos(), len(second); got != want {
		t.Fatalf("upgrade ErrorPos = %d, want %d", got, want)
	}
	if !parser.Upgrade() {
		t.Fatal("parser.Upgrade is false after the upgrade request")
	}
	parser.ResumeAfterUpgrade()
	if parser.Errno() != ErrOK {
		t.Fatalf("errno after ResumeAfterUpgrade = %v", parser.Errno())
	}
	// Let the parser perform the post-message transition without feeding the
	// upgraded protocol bytes back into HTTP parsing.
	if code := parser.Execute(nil); code != ErrOK {
		t.Fatalf("empty post-upgrade Execute = %v", code)
	}
	if code := parser.Finish(); code != ErrOK {
		t.Fatalf("Finish = %v (%s)", code, code.Name())
	}

	wantEvents := []string{
		"message-begin", "url=/one", "field=Transfer-Encoding", "value=chunked",
		"headers-complete method=POST length=0", "chunk-header=3", "body=abc", "chunk-complete-1",
		"chunk-header=0", "chunk-complete-2", "message-complete",
		"message-begin", "url=/upgrade", "field=Connection", "value=upgrade", "field=Upgrade", "value=websocket",
		"headers-complete method=GET length=0", "message-complete",
	}
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("events differ:\n got %#v\nwant %#v", events, wantEvents)
	}

	// llhttp_pause outside a callback makes the next Execute return HPE_PAUSED;
	// Resume clears exactly that pause state.
	parser.Pause()
	if code := parser.Execute(nil); code != ErrPaused {
		t.Fatalf("Execute after Pause = %v, want HPE_PAUSED", code)
	}
	parser.Resume()
	if parser.Errno() != ErrOK {
		t.Fatalf("errno after Resume = %v", parser.Errno())
	}
}

func TestNamesAndReset(t *testing.T) {
	if MethodName(MethodMSearch) != "M-SEARCH" || MethodName(MethodGet) != "GET" {
		t.Fatal("method names differ from llhttp")
	}
	if ErrPausedH2Upgrade.Name() != "HPE_PAUSED_H2_UPGRADE" || ErrInvalidURL.Name() != "HPE_INVALID_URL" {
		t.Fatal("errno names differ from llhttp")
	}
	if StatusName(200) != "OK" || StatusName(418) != "IM_A_TEAPOT" {
		t.Fatal("status names differ from llhttp")
	}
	if len(Methods) == 0 || len(AllMethods) <= len(Methods) || Methods[0] != MethodDelete {
		t.Fatal("method maps are not in llhttp's order")
	}

	settings := &Settings{}
	var p Parser
	p.Init(TypeResponse, settings)
	p.Data = "user data"
	p.SetLenientHeaders(true)
	p.SetLenientVersion(true)
	p.Reset()
	if p.Data != "user data" || !reflect.DeepEqual(p.settings, settings) || p.lenientFlags != LenientHeaders|LenientVersion {
		t.Fatal("Reset did not preserve data, settings, and lenient flags")
	}
	p.SetLenientHeaders(false)
	if p.lenientFlags != LenientVersion {
		t.Fatal("lenient flag clear failed")
	}
}

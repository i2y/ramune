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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type mdMetadata struct {
	Type     string `json:"type"`
	NoScan   bool   `json:"noScan"`
	Skip     bool   `json:"skip"`
	Only     bool   `json:"only"`
	Pause    string `json:"pause"`
	SkipBody bool   `json:"skipBody"`
}

type markdownTest struct {
	file     string
	line     int
	name     string
	meta     mdMetadata
	input    string
	expected []string
	urlOnly  bool
}

var urlTestsSkipped int

func TestMarkdownCorpus(t *testing.T) {
	files, err := corpusFiles()
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	totalByFile := make(map[string]int)
	passedByFile := make(map[string]int)
	totalByType := make(map[string]int)
	passedByType := make(map[string]int)
	metadataSkipped := 0
	for _, file := range files {
		tests, err := parseMarkdownTests(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, test := range tests {
			test := test
			if test.urlOnly {
				urlTestsSkipped++
				continue
			}
			if test.meta.Skip {
				metadataSkipped++
				continue
			}
			total++
			fileName := strings.TrimPrefix(strings.TrimPrefix(file, "testdata/"), ".md")
			fileName = strings.TrimSuffix(fileName, ".md")
			totalByFile[fileName]++
			totalByType[test.meta.Type]++
			if t.Run(strings.TrimSuffix(filepath.Base(file), ".md")+"/"+test.name, func(t *testing.T) {
				runMarkdownTest(t, test)
			}) {
				passedByFile[fileName]++
				passedByType[test.meta.Type]++
			}
		}
	}
	t.Logf("ran %d markdown tests; skipped %d URL-only tests and %d metadata-skipped tests", total, urlTestsSkipped, metadataSkipped)
	for _, fileName := range sortedKeys(totalByFile) {
		t.Logf("file %s: %d/%d passed", fileName, passedByFile[fileName], totalByFile[fileName])
	}
	for _, typ := range sortedKeys(totalByType) {
		t.Logf("type %s: %d/%d passed", typ, passedByType[typ], totalByType[typ])
	}
}

func sortedKeys(values map[string]int) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func corpusFiles() ([]string, error) {
	var files []string
	for _, dir := range []string{"testdata/request", "testdata/response"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".md") {
				files = append(files, filepath.Join(dir, entry.Name()))
			}
		}
	}
	// llhttp's upstream suite also has url.md. The URL-only parser is outside
	// this translation; parse the file so those tests are counted as skipped.
	if _, err := os.Stat("testdata/url.md"); err == nil {
		files = append(files, "testdata/url.md")
	}
	sort.Strings(files)
	return files, nil
}

func parseMarkdownTests(path string) ([]markdownTest, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(contents), "\n")
	var tests []markdownTest
	heading := "unnamed"
	var pendingMeta *mdMetadata
	var pendingInput string
	var pendingLine int
	var pendingURL bool
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "##") {
			heading = strings.TrimSpace(strings.TrimLeft(line, "#"))
		}
		if strings.HasPrefix(line, "<!-- meta=") {
			end := strings.Index(line, "-->")
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated meta comment", i+1)
			}
			var meta mdMetadata
			text := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line[:end], "<!-- meta="), " "))
			if err := json.Unmarshal([]byte(text), &meta); err != nil {
				return nil, fmt.Errorf("line %d: bad metadata: %w", i+1, err)
			}
			pendingMeta = &meta
			continue
		}
		kind := ""
		switch line {
		case "```http":
			kind = "http"
		case "```url":
			kind = "url"
		case "```log":
			kind = "log"
		}
		if kind == "" {
			continue
		}
		startLine := i + 1
		var block []string
		i++
		for ; i < len(lines) && lines[i] != "```"; i++ {
			block = append(block, lines[i])
		}
		if i == len(lines) {
			return nil, fmt.Errorf("line %d: unterminated %s block", startLine, kind)
		}
		text := strings.Join(block, "\n")
		if len(block) > 0 {
			text += "\n"
		}
		switch kind {
		case "http", "url":
			pendingInput = normalizeMarkdownInput(text)
			pendingLine = startLine
			pendingURL = kind == "url"
			if pendingMeta == nil && !pendingURL {
				return nil, fmt.Errorf("line %d: http input without metadata", startLine)
			}
		case "log":
			if pendingInput == "" {
				return nil, fmt.Errorf("line %d: log without an input block", startLine)
			}
			meta := mdMetadata{}
			if pendingMeta != nil {
				meta = *pendingMeta
			}
			expected := normalizeMarkdownExpected(text)
			tests = append(tests, markdownTest{
				file: path, line: pendingLine, name: fmt.Sprintf("%s:%d", heading, pendingLine),
				meta: meta, input: pendingInput, expected: expected, urlOnly: pendingURL,
			})
			pendingMeta = nil
			pendingInput = ""
			pendingURL = false
		}
	}
	return tests, nil
}

var (
	escapedNewlineRE = regexp.MustCompile(`\\(\r\n|\r|\n)`)
	newlineRE        = regexp.MustCompile(`\r\n|\r|\n`)
	hexEscapeRE      = regexp.MustCompile(`\\x([0-9a-fA-F]+)`)
	octalEscapeRE    = regexp.MustCompile(`\\([0-7]{1,3})`)
)

func normalizeMarkdownInput(input string) string {
	input = strings.TrimSuffix(input, "\n")
	input = escapedNewlineRE.ReplaceAllString(input, "")
	input = newlineRE.ReplaceAllString(input, "\r\n")
	input = strings.ReplaceAll(input, `\r`, "\r")
	input = strings.ReplaceAll(input, `\n`, "\n")
	input = strings.ReplaceAll(input, `\t`, "\t")
	input = strings.ReplaceAll(input, `\f`, "\f")
	input = hexEscapeRE.ReplaceAllStringFunc(input, func(all string) string {
		value, err := strconv.ParseUint(all[2:], 16, 32)
		if err != nil {
			panic(err)
		}
		return string(rune(value))
	})
	input = octalEscapeRE.ReplaceAllStringFunc(input, func(all string) string {
		value, err := strconv.ParseUint(all[1:], 8, 32)
		if err != nil {
			panic(err)
		}
		return string(rune(value))
	})
	return input
}

func normalizeMarkdownExpected(expected string) []string {
	expected = strings.ReplaceAll(expected, `\t`, "\t")
	expected = strings.ReplaceAll(expected, `\f`, "\f")
	parts := strings.Split(expected, "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

type mdRunner struct {
	parser   Parser
	out      strings.Builder
	base     int
	pause    string
	skipBody bool
}

func newMDRunner(typ Type, lenient Lenient, pause string, skipBody bool) *mdRunner {
	r := &mdRunner{pause: pause, skipBody: skipBody}
	settings := &Settings{}
	r.parser.Init(typ, settings)
	r.parser.lenientFlags = lenient

	printSimple := func(name, pauseName string) func(*Parser) int {
		return func(p *Parser) int {
			r.print(p.callbackPos, name)
			if pause == pauseName {
				return int(ErrPaused)
			}
			return 0
		}
	}
	span := func(name string) func(*Parser, []byte) int {
		return func(p *Parser, at []byte) int {
			r.printSpan(name, p.spanStart, at)
			return 0
		}
	}

	settings.OnMessageBegin = printSimple("message begin", "on_message_begin")
	settings.OnMessageComplete = printSimple("message complete", "on_message_complete")
	settings.OnProtocolComplete = printSimple("protocol complete", "on_protocol_complete")
	settings.OnURLComplete = printSimple("url complete", "on_url_complete")
	settings.OnStatusComplete = printSimple("status complete", "on_status_complete")
	settings.OnMethodComplete = printSimple("method complete", "on_method_complete")
	settings.OnVersionComplete = printSimple("version complete", "on_version_complete")
	settings.OnHeaderFieldComplete = printSimple("header_field complete", "on_header_field_complete")
	settings.OnHeaderValueComplete = printSimple("header_value complete", "on_header_value_complete")
	settings.OnChunkExtensionNameComplete = printSimple("chunk_extension_name complete", "on_chunk_extension_name")
	settings.OnChunkExtensionValueComplete = printSimple("chunk_extension_value complete", "on_chunk_extension_value")
	settings.OnChunkHeader = func(p *Parser) int {
		r.print(p.callbackPos, "chunk header len=%d", int(p.ContentLength()))
		if pause == "on_chunk_header" {
			return int(ErrPaused)
		}
		return 0
	}
	settings.OnChunkComplete = printSimple("chunk complete", "on_chunk_complete")
	settings.OnReset = printSimple("reset", "on_reset")
	settings.OnProtocol = span("protocol")
	settings.OnURL = span("url")
	settings.OnStatus = span("status")
	settings.OnVersion = span("version")
	settings.OnHeaderField = span("header_field")
	settings.OnHeaderValue = span("header_value")
	settings.OnBody = span("body")
	settings.OnChunkExtensionName = span("chunk_extension_name")
	settings.OnChunkExtensionValue = span("chunk_extension_value")
	settings.OnMethod = func(p *Parser, at []byte) int {
		if p.Type() == TypeRequest {
			r.printSpan("method", p.spanStart, at)
		}
		return 0
	}
	settings.OnHeadersComplete = func(p *Parser) int {
		if p.Type() == TypeRequest {
			r.print(p.callbackPos, "headers complete method=%d v=%d/%d flags=%x content_length=%d",
				int(p.Method()), p.HTTPMajor(), p.HTTPMinor(), uint16(p.Flags()), p.ContentLength())
		} else if p.Type() == TypeResponse {
			r.print(p.callbackPos, "headers complete status=%d v=%d/%d flags=%x content_length=%d",
				p.StatusCode(), p.HTTPMajor(), p.HTTPMinor(), uint16(p.Flags()), p.ContentLength())
		} else {
			r.print(p.callbackPos, "invalid headers complete")
		}
		if pause == "on_headers_complete" {
			return int(ErrPaused)
		}
		if skipBody {
			r.print(p.callbackPos, "skip body")
			return 1
		}
		return 0
	}
	return r
}

func (r *mdRunner) print(pos int, format string, args ...any) {
	if pos < 0 {
		fmt.Fprintf(&r.out, "off=NULL "+format+"\n", args...)
		return
	}
	fmt.Fprintf(&r.out, "off=%d "+format+"\n", append([]any{r.base + pos}, args...)...)
}

func (r *mdRunner) printSpan(name string, start int, at []byte) {
	p := 0
	endp := len(at)
	for {
		cr := -1
		lf := -1
		for i := p; i < endp; i++ {
			if at[i] == '\r' && cr < 0 {
				cr = i
			}
			if at[i] == '\n' && lf < 0 {
				lf = i
			}
			if cr >= 0 && lf >= 0 {
				break
			}
		}
		if cr >= 0 && lf >= 0 {
			if cr < lf {
				lf = -1
			} else {
				cr = -1
			}
		}
		length := endp - p
		if lf >= 0 {
			length = lf - p
		} else if cr >= 0 {
			length = cr - p
		}
		if length != 0 || (lf < 0 && cr < 0) {
			r.print(start+p, "len=%d span[%s]=\"%s\"", length, name, string(at[p:p+length]))
			p += length
		}
		if lf >= 0 {
			r.print(start+p, "len=1 span[%s]=lf", name)
			p++
		} else if cr >= 0 {
			r.print(start+p, "len=1 span[%s]=cr", name)
			p++
		}
		if p == endp {
			break
		}
	}
}

func runMarkdownTest(t *testing.T, test markdownTest) {
	t.Helper()
	input := []byte(test.input)
	scans := len(input)
	if test.meta.NoScan {
		scans = 1
	}
	for scanIndex := 0; scanIndex < scans; scanIndex++ {
		scan := scanIndex + 1
		if test.meta.NoScan {
			scan = len(input)
		}
		actual := runMarkdownScan(input, scan, test)
		checkMarkdownScan(t, scan, actual, test.expected)
	}
}

func lenientForType(typ string) Lenient {
	all := LenientHeaders | LenientChunkedLength | LenientKeepAlive | LenientTransferEncoding | LenientVersion | LenientDataAfterClose | LenientOptionalLFAfterCR | LenientOptionalCRBeforeLF | LenientOptionalCRLFAfterChunk
	switch {
	case strings.HasSuffix(typ, "lenient-all"):
		return all
	case strings.HasSuffix(typ, "lenient-headers"):
		return LenientHeaders
	case strings.HasSuffix(typ, "lenient-chunked-length"):
		return LenientChunkedLength
	case strings.HasSuffix(typ, "lenient-keep-alive"):
		return LenientKeepAlive
	case strings.HasSuffix(typ, "lenient-transfer-encoding"):
		return LenientTransferEncoding
	case strings.HasSuffix(typ, "lenient-version"):
		return LenientVersion
	case strings.HasSuffix(typ, "lenient-data-after-close"):
		return LenientDataAfterClose
	case strings.HasSuffix(typ, "lenient-optional-lf-after-cr"):
		return LenientOptionalLFAfterCR
	case strings.HasSuffix(typ, "lenient-optional-cr-before-lf"):
		return LenientOptionalCRBeforeLF
	case strings.HasSuffix(typ, "lenient-optional-crlf-after-chunk"):
		return LenientOptionalCRLFAfterChunk
	case strings.HasSuffix(typ, "lenient-spaces-after-chunk-size"):
		return LenientSpacesAfterChunkSize
	case strings.HasSuffix(typ, "lenient-header-value-relaxed"):
		return LenientHeaderValueRelaxed
	default:
		return 0
	}
}

func runMarkdownScan(input []byte, scan int, test markdownTest) string {
	typ := TypeRequest
	if strings.HasPrefix(test.meta.Type, "response") {
		typ = TypeResponse
	}
	r := newMDRunner(typ, lenientForType(test.meta.Type), test.meta.Pause, test.meta.SkipBody)
	for pos := 0; pos < len(input); {
		end := pos + scan
		if end > len(input) {
			end = len(input)
		}
		if r.runOne(input, pos, end) != ErrOK {
			break
		}
		pos = end
	}
	if strings.HasSuffix(test.meta.Type, "-finish") {
		fmt.Fprintf(&r.out, "off=NULL finish=%d\n", r.parser.finish)
	}
	return normalizeSpans(r.out.String())
}

func (r *mdRunner) runOne(input []byte, start, end int) Errno {
	base := start
	paused := false
	var code Errno
	for {
		r.base = base
		code = r.parser.Execute(input[base:end])
		if code != ErrPaused {
			break
		}
		errorPos := base + r.parser.ErrorPos()
		if paused && base == errorPos {
			panic("can't make progress after pause")
		}
		r.base = base
		r.print(r.parser.ErrorPos(), "pause")
		r.parser.Resume()
		base = errorPos
		paused = true
	}
	if code != ErrOK {
		r.base = base
		r.print(r.parser.ErrorPos(), "error code=%d reason=%q", int(code), r.parser.ErrorReason())
	}
	return code
}

type spanNormalizeItem struct {
	raw         bool
	value       string
	off, length int
	span        string
}

var spanLineRE = regexp.MustCompile(`^off=(\d+)\s+len=(\d+)\s+span\[([^\]]+)\]="(.*)"$`)

func normalizeSpans(source string) string {
	var parsed []*spanNormalizeItem
	for _, line := range strings.Split(source, "\n") {
		if line == "" {
			continue
		}
		if m := spanLineRE.FindStringSubmatch(line); m != nil {
			off, _ := strconv.Atoi(m[1])
			length, _ := strconv.Atoi(m[2])
			parsed = append(parsed, &spanNormalizeItem{off: off, length: length, span: m[3], value: m[4]})
		} else {
			parsed = append(parsed, &spanNormalizeItem{raw: true, value: line})
		}
	}
	last := make(map[string]*spanNormalizeItem)
	var result []*spanNormalizeItem
	for _, obj := range parsed {
		if obj.raw {
			result = append(result, obj)
			continue
		}
		if previous, ok := last[obj.span]; ok && previous.off+previous.length == obj.off {
			previous.length += obj.length
			previous.value += obj.value
			at := -1
			for i, item := range result {
				if item == previous {
					at = i
					break
				}
			}
			if at < 0 {
				panic("span-normalization item not found")
			}
			copy(result[at:], result[at+1:])
			result = result[:len(result)-1]
			result = append(result, previous)
			last[obj.span] = previous
			continue
		}
		result = append(result, obj)
		last[obj.span] = obj
	}
	var lines []string
	for _, obj := range result {
		if obj.raw {
			lines = append(lines, obj.value)
		} else {
			lines = append(lines, fmt.Sprintf("off=%d len=%d span[%s]=\"%s\"", obj.off, obj.length, obj.span, obj.value))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func checkMarkdownScan(t *testing.T, scan int, actual string, expected []string) {
	t.Helper()
	lines := strings.Split(actual, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	max := len(lines)
	if len(expected) > max {
		max = len(expected)
	}
	for i := 0; i < max; i++ {
		got := ""
		if i < len(lines) {
			got = lines[i]
		}
		want := ""
		if i < len(expected) {
			want = expected[i]
		}
		if strings.HasPrefix(want, "/") && strings.HasSuffix(want, "/") && len(want) >= 2 {
			re, err := regexp.Compile(want[1 : len(want)-1])
			if err != nil {
				t.Fatalf("scan %d line %d: bad expected regexp %q: %v", scan, i+1, want, err)
			}
			if !re.MatchString(got) {
				t.Errorf("scan %d line %d:\n  got     %q\n  pattern %q\noutput:\n%s", scan, i+1, got, want, actual)
				return
			}
			continue
		}
		if got != want {
			t.Errorf("scan %d line %d:\n  got  %q\n  want %q\noutput:\n%s", scan, i+1, got, want, actual)
			return
		}
	}
}

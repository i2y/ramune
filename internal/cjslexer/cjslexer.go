// Code translated from merve 1.2.2 (https://github.com/nodejs/merve).
//
// Copyright 2026 Yagiz Nizipli
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

// Package cjslexer finds the exports of a CommonJS module in its source, as
// Node.js does when an ES module or import() loads the module
// (cjsPreparseModuleExports in lib/internal/modules/esm/translators.js). It
// is a Go translation of merve 1.2.2 (https://github.com/nodejs/merve), the
// lexer Node.js v26 vendors in deps/merve, itself a C++ port of
// cjs-module-lexer.
package cjslexer

import "strings"

// Parse returns what merve's lexer::parse_commonjs returns for source, the
// text of a CommonJS module: exports, the names of the module's exports, and
// reexports, the specifiers of the modules whose exports it re-exports, each
// in the order merve finds them, duplicates included. ok is false when merve
// fails (parse_commonjs returns std::nullopt).
func Parse(source string) (exports, reexports []string, ok bool) {
	// merve: lexer::parse_commonjs
	l := newCJSLexer()
	if !l.parse(source) {
		return nil, nil, false
	}
	return l.exports, l.reexports, true
}

type lexerError int

const (
	lexerErrorTODO lexerError = iota
	lexerErrorUnexpectedParen
	lexerErrorUnexpectedBrace
	lexerErrorUnterminatedParen
	lexerErrorUnterminatedBrace
	lexerErrorUnterminatedTemplateString
	lexerErrorUnterminatedStringLiteral
	lexerErrorUnterminatedRegexCharacterClass
	lexerErrorUnterminatedRegex
	lexerErrorUnexpectedESMImportMeta
	lexerErrorUnexpectedESMImport
	lexerErrorUnexpectedESMExport
	lexerErrorTemplateNestOverflow
)

const (
	stackDepth          = 2048
	maxStarExports      = 256
	starExportStackEnd  = maxStarExports - 1
	maxUint16           = 1<<16 - 1
	templateDepthUnused = maxUint16
)

// hexDigit translates merve's hexDigit.
func hexDigit(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	default:
		return -1
	}
}

// encodeUTF8 translates merve's encodeUtf8.
func encodeUTF8(out *strings.Builder, codepoint uint32) {
	switch {
	case codepoint <= 0x7f:
		out.WriteByte(byte(codepoint))
	case codepoint <= 0x7ff:
		out.WriteByte(byte(0xc0 | (codepoint >> 6)))
		out.WriteByte(byte(0x80 | (codepoint & 0x3f)))
	case codepoint <= 0xffff:
		out.WriteByte(byte(0xe0 | (codepoint >> 12)))
		out.WriteByte(byte(0x80 | ((codepoint >> 6) & 0x3f)))
		out.WriteByte(byte(0x80 | (codepoint & 0x3f)))
	case codepoint <= 0x10ffff:
		out.WriteByte(byte(0xf0 | (codepoint >> 18)))
		out.WriteByte(byte(0x80 | ((codepoint >> 12) & 0x3f)))
		out.WriteByte(byte(0x80 | ((codepoint >> 6) & 0x3f)))
		out.WriteByte(byte(0x80 | (codepoint & 0x3f)))
	}
}

// simpleEscape translates merve's kSimpleEscapeTable lookup.
func simpleEscape(c byte) (byte, bool) {
	switch c {
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case 'v':
		return '\v', true
	case '0':
		return 0, true
	case '\\':
		return '\\', true
	case '\'':
		return '\'', true
	case '"':
		return '"', true
	default:
		return 0, false
	}
}

// unescapeJSString translates merve's unescapeJsString.
func unescapeJSString(str string) (string, bool) {
	var result strings.Builder
	result.Grow(len(str))

	for i := 0; i < len(str); i++ {
		if str[i] != '\\' {
			result.WriteByte(str[i])
			continue
		}

		i++
		if i >= len(str) {
			return "", false
		}

		if simple, ok := simpleEscape(str[i]); ok {
			result.WriteByte(simple)
			continue
		}

		switch str[i] {
		case 'x':
			// \xHH - two hex digits.
			if i+2 >= len(str) {
				return "", false
			}
			h1 := hexDigit(str[i+1])
			h2 := hexDigit(str[i+2])
			if h1 < 0 || h2 < 0 {
				return "", false
			}
			result.WriteByte(byte((h1 << 4) | h2))
			i += 2
		case 'u':
			if i+1 >= len(str) {
				return "", false
			}
			if str[i+1] == '{' {
				// \u{XXXX} - variable length hex.
				start := i + 2
				endBrace := strings.IndexByte(str[start:], '}')
				if endBrace < 0 {
					return "", false
				}
				endBrace += start
				if endBrace == start {
					return "", false
				}
				var codepoint uint32
				for j := start; j < endBrace; j++ {
					digit := hexDigit(str[j])
					if digit < 0 {
						return "", false
					}
					codepoint = (codepoint << 4) | uint32(digit)
					if codepoint > 0x10ffff {
						return "", false
					}
				}
				// Handle surrogate pairs in \u{XXXX} format.
				if codepoint >= 0xd800 && codepoint <= 0xdbff {
					// High surrogate - check for low surrogate \u{XXXX}.
					if endBrace+3 < len(str) && str[endBrace+1] == '\\' && str[endBrace+2] == 'u' && str[endBrace+3] == '{' {
						lowStart := endBrace + 4
						lowEnd := strings.IndexByte(str[lowStart:], '}')
						if lowEnd >= 0 {
							lowEnd += lowStart
						}
						if lowEnd >= 0 && lowEnd > lowStart {
							var low uint32
							validLow := true
							for j := lowStart; j < lowEnd; j++ {
								digit := hexDigit(str[j])
								if digit < 0 {
									validLow = false
									break
								}
								low = (low << 4) | uint32(digit)
							}
							if validLow && low >= 0xdc00 && low <= 0xdfff {
								// Valid surrogate pair - combine into single codepoint.
								codepoint = 0x10000 + ((codepoint - 0xd800) << 10) + (low - 0xdc00)
								endBrace = lowEnd // Skip past the low surrogate.
							} else {
								return "", false
							}
						} else {
							return "", false
						}
					} else {
						return "", false
					}
				} else if codepoint >= 0xdc00 && codepoint <= 0xdfff {
					return "", false
				}
				encodeUTF8(&result, codepoint)
				i = endBrace
			} else {
				// \uHHHH - exactly four hex digits.
				if i+4 >= len(str) {
					return "", false
				}
				var codepoint uint32
				for j := 1; j <= 4; j++ {
					digit := hexDigit(str[i+j])
					if digit < 0 {
						return "", false
					}
					codepoint = (codepoint << 4) | uint32(digit)
				}
				// Handle surrogate pairs.
				if codepoint >= 0xd800 && codepoint <= 0xdbff {
					// High surrogate - check for low surrogate.
					if i+10 < len(str) && str[i+5] == '\\' && str[i+6] == 'u' {
						var low uint32
						validLow := true
						for j := 7; j <= 10; j++ {
							digit := hexDigit(str[i+j])
							if digit < 0 {
								validLow = false
								break
							}
							low = (low << 4) | uint32(digit)
						}
						if validLow && low >= 0xdc00 && low <= 0xdfff {
							// Valid surrogate pair - combine into single codepoint.
							codepoint = 0x10000 + ((codepoint - 0xd800) << 10) + (low - 0xdc00)
							i += 6 // Skip the low surrogate.
						} else {
							return "", false
						}
					} else {
						return "", false
					}
				} else if codepoint >= 0xdc00 && codepoint <= 0xdfff {
					return "", false
				}
				encodeUTF8(&result, codepoint)
				i += 4
			}
		default:
			// Unknown escape - just include the character as-is.
			result.WriteByte(str[i])
		}
	}

	return result.String(), true
}

type requireType int

const (
	requireTypeImport requireType = iota
	requireTypeExportAssign
	requireTypeExportStar
)

type starExportBinding struct {
	specifier string
	id        string
}

// cjsLexer translates merve's CJSLexer class.
type cjsLexer struct {
	source       string
	pos          int
	end          int
	lastTokenPos int

	templateStackDepth uint16
	openTokenDepth     uint16
	templateDepth      uint16

	line uint32

	lastSlashWasDivision bool
	nextBraceIsClass     bool

	templateStack      [stackDepth]uint16
	openTokenPosStack  [stackDepth]int
	openTokenTypeStack [stackDepth]byte
	openClassPosStack  [stackDepth]bool
	starExportStack    [maxStarExports]starExportBinding
	starExportTop      int

	exports    []string
	exportSeen map[string]struct{}
	reexports  []string

	err      lexerError
	hasError bool
}

func newCJSLexer() *cjsLexer {
	return &cjsLexer{}
}

func (l *cjsLexer) byteAt(pos int) byte {
	if pos < 0 || pos >= l.end {
		return 0
	}
	return l.source[pos]
}

func (l *cjsLexer) slice(start, end int) string {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if start > l.end {
		start = l.end
	}
	if end > l.end {
		end = l.end
	}
	return l.source[start:end]
}

// loopNext reproduces the position update of merve's `while (pos++ < end)`
// loops: the position is incremented even when the comparison fails.
func (l *cjsLexer) loopNext() bool {
	cmp := l.pos < l.end
	l.pos++
	return cmp
}

// countNewline translates merve's CJSLexer::countNewline.
func (l *cjsLexer) countNewline(ch byte) {
	if ch == '\n' || (ch == '\r' && (l.pos+1 >= l.end || l.byteAt(l.pos+1) != '\n')) {
		l.line++
	}
}

// isBr translates merve's CJSLexer::isBr.
func isBr(c byte) bool {
	return c == '\r' || c == '\n'
}

// isBrOrWs translates merve's CJSLexer::isBrOrWs.
func isBrOrWs(c byte) bool {
	return (c > 8 && c < 14) || c == ' '
}

// isPunctuator translates merve's CJSLexer::isPunctuator.
func isPunctuator(c byte) bool {
	return c == '!' || c == '%' || c == '&' ||
		(c > 39 && c < 48) ||
		(c > 57 && c < 64) ||
		c == '[' || c == ']' || c == '^' ||
		(c > 122 && c < 127)
}

// isExpressionPunctuator translates merve's CJSLexer::isExpressionPunctuator.
func isExpressionPunctuator(c byte) bool {
	return c == '!' || c == '%' || c == '&' ||
		(c > 39 && c < 47 && c != 41) ||
		(c > 57 && c < 64) ||
		c == '[' || c == '^' ||
		(c > 122 && c < 127 && c != 125)
}

// isBrOrWsOrPunctuatorNotDot translates merve's
// CJSLexer::isBrOrWsOrPunctuatorNotDot.
func isBrOrWsOrPunctuatorNotDot(c byte) bool {
	return isBrOrWs(c) || (isPunctuator(c) && c != '.')
}

// isIdentifierStart translates merve's CJSLexer::isIdentifierStart.
func isIdentifierStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$' || c >= 0x80
}

// isIdentifierChar translates merve's CJSLexer::isIdentifierChar.
func isIdentifierChar(c byte) bool {
	return isIdentifierStart(c) || (c >= '0' && c <= '9')
}

// matchesAt translates merve's CJSLexer::matchesAt.
func (l *cjsLexer) matchesAt(p int, expected string) bool {
	if p < 0 || len(expected) > l.end-p {
		return false
	}
	for i := 0; i < len(expected); i++ {
		if l.source[p+i] != expected[i] {
			return false
		}
	}
	return true
}

// keywordStart translates merve's CJSLexer::keywordStart.
func (l *cjsLexer) keywordStart(p int) bool {
	return p == 0 || isBrOrWsOrPunctuatorNotDot(l.byteAt(p-1))
}

// readPrecedingKeyword translates merve's CJSLexer::readPrecedingKeyword.
func (l *cjsLexer) readPrecedingKeyword(p int, keyword string) bool {
	if p-len(keyword)+1 < 0 {
		return false
	}
	start := p - len(keyword) + 1
	return l.matchesAt(start, keyword) && (start == 0 || isBrOrWsOrPunctuatorNotDot(l.byteAt(start-1)))
}

// isExpressionKeyword translates merve's CJSLexer::isExpressionKeyword.
func (l *cjsLexer) isExpressionKeyword(p int) bool {
	switch l.byteAt(p) {
	case 'd':
		switch l.byteAt(p - 1) {
		case 'i':
			return l.readPrecedingKeyword(p-2, "vo")
		case 'l':
			return l.readPrecedingKeyword(p-2, "yie")
		default:
			return false
		}
	case 'e':
		switch l.byteAt(p - 1) {
		case 's':
			switch l.byteAt(p - 2) {
			case 'l':
				return p-3 >= 0 && l.byteAt(p-3) == 'e' && l.keywordStart(p-3)
			case 'a':
				return p-3 >= 0 && l.byteAt(p-3) == 'c' && l.keywordStart(p-3)
			default:
				return false
			}
		case 't':
			return l.readPrecedingKeyword(p-2, "dele")
		default:
			return false
		}
	case 'f':
		if l.byteAt(p-1) != 'o' || l.byteAt(p-2) != 'e' {
			return false
		}
		switch l.byteAt(p - 3) {
		case 'c':
			return l.readPrecedingKeyword(p-4, "instan")
		case 'p':
			return l.readPrecedingKeyword(p-4, "ty")
		default:
			return false
		}
	case 'n':
		return (p-1 >= 0 && l.byteAt(p-1) == 'i' && l.keywordStart(p-1)) ||
			l.readPrecedingKeyword(p-1, "retur")
	case 'o':
		return p-1 >= 0 && l.byteAt(p-1) == 'd' && l.keywordStart(p-1)
	case 'r':
		return l.readPrecedingKeyword(p-1, "debugge")
	case 't':
		return l.readPrecedingKeyword(p-1, "awai")
	case 'w':
		switch l.byteAt(p - 1) {
		case 'e':
			return p-2 >= 0 && l.byteAt(p-2) == 'n' && l.keywordStart(p-2)
		case 'o':
			return l.readPrecedingKeyword(p-2, "thr")
		default:
			return false
		}
	}
	return false
}

// isParenKeyword translates merve's CJSLexer::isParenKeyword.
func (l *cjsLexer) isParenKeyword(curPos int) bool {
	return l.readPrecedingKeyword(curPos, "while") ||
		l.readPrecedingKeyword(curPos, "for") ||
		l.readPrecedingKeyword(curPos, "if")
}

// isExpressionTerminator translates merve's CJSLexer::isExpressionTerminator.
func (l *cjsLexer) isExpressionTerminator(curPos int) bool {
	switch l.byteAt(curPos) {
	case '>':
		return l.byteAt(curPos-1) == '='
	case ';', ')':
		return true
	case 'h':
		return l.readPrecedingKeyword(curPos-1, "catc")
	case 'y':
		return l.readPrecedingKeyword(curPos-1, "finall")
	case 'e':
		return l.readPrecedingKeyword(curPos-1, "els")
	}
	return false
}

// syntaxError translates merve's CJSLexer::syntaxError.
func (l *cjsLexer) syntaxError(code lexerError) {
	if !l.hasError {
		l.err = code
		l.hasError = true
	}
	l.pos = l.end + 1
}

// commentWhitespace translates merve's CJSLexer::commentWhitespace.
func (l *cjsLexer) commentWhitespace() byte {
	var ch byte
	for {
		if l.pos >= l.end {
			return 0
		}
		ch = l.byteAt(l.pos)
		if ch == '/' {
			nextCh := l.byteAt(l.pos + 1)
			if nextCh == '/' {
				l.lineComment()
			} else if nextCh == '*' {
				l.blockComment()
			} else {
				return ch
			}
		} else if !isBrOrWs(ch) {
			return ch
		} else {
			l.countNewline(ch)
		}

		cmp := l.pos < l.end
		l.pos++
		if !cmp {
			break
		}
	}
	return ch
}

// lineComment translates merve's CJSLexer::lineComment.
func (l *cjsLexer) lineComment() {
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == '\n' || ch == '\r' {
			l.countNewline(ch)
			return
		}
	}
}

// blockComment translates merve's CJSLexer::blockComment.
func (l *cjsLexer) blockComment() {
	l.pos++
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == '*' && l.byteAt(l.pos+1) == '/' {
			l.pos++
			return
		}
		l.countNewline(ch)
	}
}

// stringLiteral translates merve's CJSLexer::stringLiteral.
func (l *cjsLexer) stringLiteral(quote byte) {
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == quote {
			return
		}
		if ch == '\\' {
			if l.pos+1 >= l.end {
				break
			}
			l.pos++
			ch = l.byteAt(l.pos)
			if ch == '\r' {
				l.line++
				if l.byteAt(l.pos+1) == '\n' {
					l.pos++
				}
			} else if ch == '\n' {
				l.line++
			}
		} else if isBr(ch) {
			break
		}
	}
	l.syntaxError(lexerErrorUnterminatedStringLiteral)
}

// regularExpression translates merve's CJSLexer::regularExpression.
func (l *cjsLexer) regularExpression() {
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == '/' {
			return
		}
		if ch == '[' {
			l.regexCharacterClass()
		} else if ch == '\\' {
			if l.pos+1 < l.end {
				l.pos++
			}
		} else if ch == '\n' || ch == '\r' {
			break
		}
	}
	l.syntaxError(lexerErrorUnterminatedRegex)
}

// regexCharacterClass translates merve's CJSLexer::regexCharacterClass.
func (l *cjsLexer) regexCharacterClass() {
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == ']' {
			return
		}
		if ch == '\\' {
			if l.pos+1 < l.end {
				l.pos++
			}
		} else if ch == '\n' || ch == '\r' {
			break
		}
	}
	l.syntaxError(lexerErrorUnterminatedRegexCharacterClass)
}

// templateString translates merve's CJSLexer::templateString.
func (l *cjsLexer) templateString() {
	for l.loopNext() {
		ch := l.byteAt(l.pos)
		if ch == '$' && l.byteAt(l.pos+1) == '{' {
			l.pos++
			if l.templateStackDepth >= stackDepth {
				l.syntaxError(lexerErrorTemplateNestOverflow)
				return
			}
			l.templateStack[l.templateStackDepth] = l.templateDepth
			l.templateStackDepth++
			l.openTokenDepth++
			l.templateDepth = l.openTokenDepth
			return
		}
		if ch == '`' {
			return
		}
		if ch == '\\' && l.pos+1 < l.end {
			l.pos++
			l.countNewline(l.byteAt(l.pos))
		} else {
			l.countNewline(ch)
		}
	}
	l.syntaxError(lexerErrorUnterminatedTemplateString)
}

// identifier translates merve's CJSLexer::identifier.
func (l *cjsLexer) identifier(startCh byte) bool {
	if !isIdentifierStart(startCh) {
		return false
	}
	l.pos++
	for l.pos < l.end {
		ch := l.byteAt(l.pos)
		if isIdentifierChar(ch) {
			l.pos++
		} else {
			break
		}
	}
	return true
}

// needsUnescaping translates merve's CJSLexer::needsUnescaping.
func needsUnescaping(str string) bool {
	return strings.IndexByte(str, '\\') >= 0
}

// addExport translates merve's CJSLexer::addExport (the line number is not
// part of this package's API).
func (l *cjsLexer) addExport(exportName string) {
	// Skip surrounding quotes if present.
	if len(exportName) != 0 && (exportName[0] == '\'' || exportName[0] == '"') {
		exportName = exportName[1:]
		if len(exportName) != 0 {
			exportName = exportName[:len(exportName)-1]
		}
	}

	name := exportName
	if needsUnescaping(name) {
		unescaped, ok := unescapeJSString(name)
		if !ok {
			return
		}
		name = unescaped
	}
	if l.exportSeen == nil {
		l.exportSeen = make(map[string]struct{})
	}
	if _, exists := l.exportSeen[name]; exists {
		return
	}
	l.exportSeen[name] = struct{}{}
	l.exports = append(l.exports, name)
}

// addReexport translates merve's CJSLexer::addReexport (the line number is
// not part of this package's API).
func (l *cjsLexer) addReexport(reexportName string) {
	// Skip surrounding quotes if present.
	if len(reexportName) != 0 && (reexportName[0] == '\'' || reexportName[0] == '"') {
		reexportName = reexportName[1:]
		if len(reexportName) != 0 {
			reexportName = reexportName[:len(reexportName)-1]
		}
	}

	if !needsUnescaping(reexportName) {
		l.reexports = append(l.reexports, reexportName)
		return
	}

	unescaped, ok := unescapeJSString(reexportName)
	if !ok {
		return
	}
	l.reexports = append(l.reexports, unescaped)
}

// readExportsOrModuleDotExports translates merve's
// CJSLexer::readExportsOrModuleDotExports.
func (l *cjsLexer) readExportsOrModuleDotExports(ch byte) bool {
	revertPos := l.pos
	if ch == 'm' && l.matchesAt(l.pos+1, "odule") {
		l.pos += 6
		ch = l.commentWhitespace()
		if ch != '.' {
			l.pos = revertPos
			return false
		}
		l.pos++
		ch = l.commentWhitespace()
	}
	if ch == 'e' && l.matchesAt(l.pos+1, "xports") {
		l.pos += 7
		return true
	}
	l.pos = revertPos
	return false
}

// tryParseRequire translates merve's CJSLexer::tryParseRequire.
func (l *cjsLexer) tryParseRequire(requireType requireType) bool {
	revertPos := l.pos
	if !l.matchesAt(l.pos+1, "equire") {
		return false
	}
	l.pos += 7
	ch := l.commentWhitespace()
	if ch == '(' {
		l.pos++
		ch = l.commentWhitespace()
		reexportStart := l.pos
		if ch == '\'' || ch == '"' {
			l.stringLiteral(ch)
			l.pos++
			reexportEnd := l.pos
			ch = l.commentWhitespace()
			if ch == ')' {
				switch requireType {
				case requireTypeExportStar, requireTypeExportAssign:
					l.addReexport(l.slice(reexportStart, reexportEnd))
					return true
				default:
					if l.starExportTop < starExportStackEnd {
						l.starExportStack[l.starExportTop].specifier = l.slice(reexportStart, reexportEnd)
					}
					return true
				}
			}
		}
	}
	l.pos = revertPos
	return false
}

// tryParsePropertyValue translates merve's CJSLexer::tryParsePropertyValue.
func (l *cjsLexer) tryParsePropertyValue(ch byte) (byte, bool) {
	if ch == 'r' && l.tryParseRequire(requireTypeExportAssign) {
		ch = l.byteAt(l.pos)
		return ch, true
	}
	if l.identifier(ch) {
		ch = l.byteAt(l.pos)
		return ch, true
	}
	return ch, false
}

// tryParseLiteralExports translates merve's CJSLexer::tryParseLiteralExports.
func (l *cjsLexer) tryParseLiteralExports() {
	revertPos := l.pos - 1
	for l.loopNext() {
		ch := l.commentWhitespace()
		startPos := l.pos
		if l.identifier(ch) {
			endPos := l.pos
			ch = l.commentWhitespace()

			// Check if this is a getter syntax: get identifier() { ... }.
			if ch != ':' && endPos-startPos == 3 && l.matchesAt(startPos, "get") && l.identifier(ch) {
				ch = l.commentWhitespace()
				if ch == '(' {
					// This is a getter, stop parsing here (early termination).
					l.pos = revertPos
					return
				}
			}

			if ch == ':' {
				l.pos++
				ch = l.commentWhitespace()
				var ok bool
				ch, ok = l.tryParsePropertyValue(ch)
				if !ok {
					l.pos = revertPos
					return
				}
			}
			l.addExport(l.slice(startPos, endPos))
		} else if ch == '\'' || ch == '"' {
			start := l.pos
			l.stringLiteral(ch)
			l.pos++
			endPos := l.pos
			ch = l.commentWhitespace()
			if ch == ':' {
				l.pos++
				ch = l.commentWhitespace()
				var ok bool
				ch, ok = l.tryParsePropertyValue(ch)
				if !ok {
					l.pos = revertPos
					return
				}
				l.addExport(l.slice(start, endPos))
			}
		} else if ch == '.' && l.matchesAt(l.pos+1, "..") {
			l.pos += 3
			if l.pos < l.end && l.byteAt(l.pos) == 'r' && l.tryParseRequire(requireTypeExportAssign) {
				l.pos++
			} else if l.pos < l.end && !l.identifier(l.byteAt(l.pos)) {
				l.pos = revertPos
				return
			}
			ch = l.commentWhitespace()
		} else {
			l.pos = revertPos
			return
		}

		if ch == '}' {
			return
		}

		if ch != ',' {
			l.pos = revertPos
			return
		}
	}
}

// tryParseExportsDotAssign translates merve's
// CJSLexer::tryParseExportsDotAssign.
func (l *cjsLexer) tryParseExportsDotAssign(assign bool) {
	l.pos += 7
	revertPos := l.pos - 1
	ch := l.commentWhitespace()
	switch ch {
	case '.':
		l.pos++
		ch = l.commentWhitespace()
		startPos := l.pos
		if l.identifier(ch) {
			endPos := l.pos
			ch = l.commentWhitespace()
			if ch == '=' {
				l.addExport(l.slice(startPos, endPos))
				return
			}
		}
	case '[':
		l.pos++
		ch = l.commentWhitespace()
		if ch == '\'' || ch == '"' {
			startPos := l.pos
			l.stringLiteral(ch)
			l.pos++
			endPos := l.pos
			ch = l.commentWhitespace()
			if ch != ']' {
				break
			}
			l.pos++
			ch = l.commentWhitespace()
			if ch != '=' {
				break
			}
			l.addExport(l.slice(startPos, endPos))
		}
	case '=':
		if assign {
			l.reexports = l.reexports[:0]
			l.pos++
			ch = l.commentWhitespace()
			if ch == '{' {
				l.tryParseLiteralExports()
				return
			}
			if ch == 'r' {
				l.tryParseRequire(requireTypeExportAssign)
			}
		}
	}
	l.pos = revertPos
}

// tryParseModuleExportsDotAssign translates merve's
// CJSLexer::tryParseModuleExportsDotAssign.
func (l *cjsLexer) tryParseModuleExportsDotAssign() {
	l.pos += 6
	revertPos := l.pos - 1
	ch := l.commentWhitespace()
	if ch == '.' {
		l.pos++
		ch = l.commentWhitespace()
		if ch == 'e' && l.matchesAt(l.pos+1, "xports") {
			l.tryParseExportsDotAssign(true)
			return
		}
	}
	l.pos = revertPos
}

// tryParseObjectHasOwnProperty translates merve's
// CJSLexer::tryParseObjectHasOwnProperty.
func (l *cjsLexer) tryParseObjectHasOwnProperty(itID string) bool {
	ch := l.commentWhitespace()
	if ch != 'O' || !l.matchesAt(l.pos+1, "bject") {
		return false
	}
	l.pos += 6
	ch = l.commentWhitespace()
	if ch != '.' {
		return false
	}
	l.pos++
	ch = l.commentWhitespace()
	if ch == 'p' {
		if !l.matchesAt(l.pos+1, "rototype") {
			return false
		}
		l.pos += 9
		ch = l.commentWhitespace()
		if ch != '.' {
			return false
		}
		l.pos++
		ch = l.commentWhitespace()
	}
	if ch != 'h' || !l.matchesAt(l.pos+1, "asOwnProperty") {
		return false
	}
	l.pos += 14
	ch = l.commentWhitespace()
	if ch != '.' {
		return false
	}
	l.pos++
	ch = l.commentWhitespace()
	if ch != 'c' || !l.matchesAt(l.pos+1, "all") {
		return false
	}
	l.pos += 4
	ch = l.commentWhitespace()
	if ch != '(' {
		return false
	}
	l.pos++
	ch = l.commentWhitespace()
	if !l.identifier(ch) {
		return false
	}
	ch = l.commentWhitespace()
	if ch != ',' {
		return false
	}
	l.pos++
	ch = l.commentWhitespace()
	if !l.matchesAt(l.pos, itID) {
		return false
	}
	l.pos += len(itID)
	ch = l.commentWhitespace()
	if ch != ')' {
		return false
	}
	l.pos++
	return true
}

// tryParseObjectDefineOrKeys translates merve's
// CJSLexer::tryParseObjectDefineOrKeys.
func (l *cjsLexer) tryParseObjectDefineOrKeys(keys bool) {
	l.pos += 6
	revertPos := l.pos - 1
	ch := l.commentWhitespace()
	if ch == '.' {
		l.pos++
		ch = l.commentWhitespace()
		if ch == 'd' && l.matchesAt(l.pos+1, "efineProperty") {
			exportStart := -1
			exportEnd := -1
			for {
				l.pos += 14
				revertPos = l.pos - 1
				ch = l.commentWhitespace()
				if ch != '(' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if !l.readExportsOrModuleDotExports(ch) {
					break
				}
				ch = l.commentWhitespace()
				if ch != ',' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != '\'' && ch != '"' {
					break
				}
				exportStart = l.pos
				l.stringLiteral(ch)
				l.pos++
				exportEnd = l.pos
				ch = l.commentWhitespace()
				if ch != ',' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != '{' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch == 'e' {
					if !l.matchesAt(l.pos+1, "numerable") {
						break
					}
					l.pos += 10
					ch = l.commentWhitespace()
					if ch != ':' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 't' || !l.matchesAt(l.pos+1, "rue") {
						break
					}
					l.pos += 4
					ch = l.commentWhitespace()
					if ch != ',' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
				}
				if ch == 'v' {
					if !l.matchesAt(l.pos+1, "alue") {
						break
					}
					l.pos += 5
					ch = l.commentWhitespace()
					if ch != ':' {
						break
					}
					if exportStart >= 0 && exportEnd >= 0 {
						l.addExport(l.slice(exportStart, exportEnd))
					}
					l.pos = revertPos
					return
				} else if ch == 'g' {
					if !l.matchesAt(l.pos+1, "et") {
						break
					}
					l.pos += 3
					ch = l.commentWhitespace()
					if ch == ':' {
						l.pos++
						ch = l.commentWhitespace()
						if ch != 'f' {
							break
						}
						if !l.matchesAt(l.pos+1, "unction") {
							break
						}
						l.pos += 8
						lastPos := l.pos
						ch = l.commentWhitespace()
						if ch != '(' && (lastPos == l.pos || !l.identifier(ch)) {
							break
						}
						ch = l.commentWhitespace()
					}
					if ch != '(' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != ')' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != '{' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'r' {
						break
					}
					if !l.matchesAt(l.pos+1, "eturn") {
						break
					}
					l.pos += 6
					ch = l.commentWhitespace()
					if !l.identifier(ch) {
						break
					}
					ch = l.commentWhitespace()
					if ch == '.' {
						l.pos++
						ch = l.commentWhitespace()
						if !l.identifier(ch) {
							break
						}
						ch = l.commentWhitespace()
					} else if ch == '[' {
						l.pos++
						ch = l.commentWhitespace()
						if ch == '\'' || ch == '"' {
							l.stringLiteral(ch)
						} else {
							break
						}
						l.pos++
						ch = l.commentWhitespace()
						if ch != ']' {
							break
						}
						l.pos++
						ch = l.commentWhitespace()
					}
					if ch == ';' {
						l.pos++
						ch = l.commentWhitespace()
					}
					if ch != '}' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == ',' {
						l.pos++
						ch = l.commentWhitespace()
					}
					if ch != '}' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != ')' {
						break
					}
					if exportStart >= 0 && exportEnd >= 0 {
						l.addExport(l.slice(exportStart, exportEnd))
					}
					return
				}
				//lint:ignore SA4004 one pass, as merve's while (true) { ... break; }
				break
			}
		} else if keys && ch == 'k' && l.matchesAt(l.pos+1, "eys") {
			for {
				l.pos += 4
				revertPos = l.pos - 1
				ch = l.commentWhitespace()
				if ch != '(' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				idPos := l.pos
				if !l.identifier(ch) {
					break
				}
				id := l.slice(idPos, l.pos)
				ch = l.commentWhitespace()
				if ch != ')' {
					break
				}

				revertPos = l.pos
				l.pos++
				ch = l.commentWhitespace()
				if ch != '.' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != 'f' || !l.matchesAt(l.pos+1, "orEach") {
					break
				}
				l.pos += 7
				ch = l.commentWhitespace()
				revertPos = l.pos - 1
				if ch != '(' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != 'f' || !l.matchesAt(l.pos+1, "unction") {
					break
				}
				l.pos += 8
				ch = l.commentWhitespace()
				if ch != '(' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				itIDPos := l.pos
				if !l.identifier(ch) {
					break
				}
				itID := l.slice(itIDPos, l.pos)
				ch = l.commentWhitespace()
				if ch != ')' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != '{' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != 'i' || l.byteAt(l.pos+1) != 'f' {
					break
				}
				l.pos += 2
				ch = l.commentWhitespace()
				if ch != '(' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if !l.matchesAt(l.pos, itID) {
					break
				}
				l.pos += len(itID)
				ch = l.commentWhitespace()

				if ch == '=' {
					if !l.matchesAt(l.pos+1, "==") {
						break
					}
					l.pos += 3
					ch = l.commentWhitespace()
					if ch != '"' && ch != '\'' {
						break
					}
					quot := ch
					if !l.matchesAt(l.pos+1, "default") {
						break
					}
					l.pos += 8
					ch = l.commentWhitespace()
					if ch != quot {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != '|' || l.byteAt(l.pos+1) != '|' {
						break
					}
					l.pos += 2
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, itID) {
						break
					}
					l.pos += len(itID)
					ch = l.commentWhitespace()
					if ch != '=' || !l.matchesAt(l.pos+1, "==") {
						break
					}
					l.pos += 3
					ch = l.commentWhitespace()
					if ch != '"' && ch != '\'' {
						break
					}
					quot = ch
					if !l.matchesAt(l.pos+1, "__esModule") {
						break
					}
					l.pos += 11
					ch = l.commentWhitespace()
					if ch != quot {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != ')' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'r' || !l.matchesAt(l.pos+1, "eturn") {
						break
					}
					l.pos += 6
					ch = l.commentWhitespace()
					if ch == ';' {
						l.pos++
					}
					ch = l.commentWhitespace()

					if ch == 'i' && l.byteAt(l.pos+1) == 'f' {
						inIf := true
						l.pos += 2
						ch = l.commentWhitespace()
						if ch != '(' {
							break
						}
						l.pos++
						ifInnerPos := l.pos

						if l.tryParseObjectHasOwnProperty(itID) {
							ch = l.commentWhitespace()
							if ch != ')' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if ch != 'r' || !l.matchesAt(l.pos+1, "eturn") {
								break
							}
							l.pos += 6
							ch = l.commentWhitespace()
							if ch == ';' {
								l.pos++
							}
							ch = l.commentWhitespace()
							if ch == 'i' && l.byteAt(l.pos+1) == 'f' {
								l.pos += 2
								ch = l.commentWhitespace()
								if ch != '(' {
									break
								}
								l.pos++
							} else {
								inIf = false
							}
						} else {
							l.pos = ifInnerPos
						}

						if inIf {
							if !l.matchesAt(l.pos, itID) {
								break
							}
							l.pos += len(itID)
							ch = l.commentWhitespace()
							if ch != 'i' || !l.matchesAt(l.pos+1, "n ") {
								break
							}
							l.pos += 3
							ch = l.commentWhitespace()
							if !l.readExportsOrModuleDotExports(ch) {
								break
							}
							ch = l.commentWhitespace()
							if ch != '&' || l.byteAt(l.pos+1) != '&' {
								break
							}
							l.pos += 2
							ch = l.commentWhitespace()
							if !l.readExportsOrModuleDotExports(ch) {
								break
							}
							ch = l.commentWhitespace()
							if ch != '[' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if !l.matchesAt(l.pos, itID) {
								break
							}
							l.pos += len(itID)
							ch = l.commentWhitespace()
							if ch != ']' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if ch != '=' || !l.matchesAt(l.pos+1, "==") {
								break
							}
							l.pos += 3
							ch = l.commentWhitespace()
							if !l.matchesAt(l.pos, id) {
								break
							}
							l.pos += len(id)
							ch = l.commentWhitespace()
							if ch != '[' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if !l.matchesAt(l.pos, itID) {
								break
							}
							l.pos += len(itID)
							ch = l.commentWhitespace()
							if ch != ']' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if ch != ')' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if ch != 'r' || !l.matchesAt(l.pos+1, "eturn") {
								break
							}
							l.pos += 6
							ch = l.commentWhitespace()
							if ch == ';' {
								l.pos++
							}
							ch = l.commentWhitespace()
						}
					}
				} else if ch == '!' {
					if !l.matchesAt(l.pos+1, "==") {
						break
					}
					l.pos += 3
					ch = l.commentWhitespace()
					if ch != '"' && ch != '\'' {
						break
					}
					quot := ch
					if !l.matchesAt(l.pos+1, "default") {
						break
					}
					l.pos += 8
					ch = l.commentWhitespace()
					if ch != quot {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == '&' {
						if l.byteAt(l.pos+1) != '&' {
							break
						}
						l.pos += 2
						ch = l.commentWhitespace()
						if ch != '!' {
							break
						}
						l.pos++
						ch = l.commentWhitespace()
						if ch == 'O' && l.matchesAt(l.pos+1, "bject.") {
							if !l.tryParseObjectHasOwnProperty(itID) {
								break
							}
						} else if l.identifier(ch) {
							ch = l.commentWhitespace()
							if ch != '.' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if ch != 'h' || !l.matchesAt(l.pos+1, "asOwnProperty") {
								break
							}
							l.pos += 14
							ch = l.commentWhitespace()
							if ch != '(' {
								break
							}
							l.pos++
							ch = l.commentWhitespace()
							if !l.matchesAt(l.pos, itID) {
								break
							}
							l.pos += len(itID)
							ch = l.commentWhitespace()
							if ch != ')' {
								break
							}
							l.pos++
						}
						ch = l.commentWhitespace()
					}
					if ch != ')' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
				} else {
					break
				}

				if l.readExportsOrModuleDotExports(ch) {
					ch = l.commentWhitespace()
					if ch != '[' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, itID) {
						break
					}
					l.pos += len(itID)
					ch = l.commentWhitespace()
					if ch != ']' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != '=' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, id) {
						break
					}
					l.pos += len(id)
					ch = l.commentWhitespace()
					if ch != '[' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, itID) {
						break
					}
					l.pos += len(itID)
					ch = l.commentWhitespace()
					if ch != ']' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == ';' {
						l.pos++
						ch = l.commentWhitespace()
					}
				} else if ch == 'O' {
					if !l.matchesAt(l.pos+1, "bject") {
						break
					}
					l.pos += 6
					ch = l.commentWhitespace()
					if ch != '.' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'd' || !l.matchesAt(l.pos+1, "efineProperty") {
						break
					}
					l.pos += 14
					ch = l.commentWhitespace()
					if ch != '(' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.readExportsOrModuleDotExports(ch) {
						break
					}
					ch = l.commentWhitespace()
					if ch != ',' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, itID) {
						break
					}
					l.pos += len(itID)
					ch = l.commentWhitespace()
					if ch != ',' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != '{' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'e' || !l.matchesAt(l.pos+1, "numerable") {
						break
					}
					l.pos += 10
					ch = l.commentWhitespace()
					if ch != ':' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 't' || !l.matchesAt(l.pos+1, "rue") {
						break
					}
					l.pos += 4
					ch = l.commentWhitespace()
					if ch != ',' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'g' || !l.matchesAt(l.pos+1, "et") {
						break
					}
					l.pos += 3
					ch = l.commentWhitespace()
					if ch == ':' {
						l.pos++
						ch = l.commentWhitespace()
						if ch != 'f' {
							break
						}
						if !l.matchesAt(l.pos+1, "unction") {
							break
						}
						l.pos += 8
						lastPos := l.pos
						ch = l.commentWhitespace()
						if ch != '(' && (lastPos == l.pos || !l.identifier(ch)) {
							break
						}
						ch = l.commentWhitespace()
					}
					if ch != '(' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != ')' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != '{' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != 'r' || !l.matchesAt(l.pos+1, "eturn") {
						break
					}
					l.pos += 6
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, id) {
						break
					}
					l.pos += len(id)
					ch = l.commentWhitespace()
					if ch != '[' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if !l.matchesAt(l.pos, itID) {
						break
					}
					l.pos += len(itID)
					ch = l.commentWhitespace()
					if ch != ']' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == ';' {
						l.pos++
						ch = l.commentWhitespace()
					}
					if ch != '}' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == ',' {
						l.pos++
						ch = l.commentWhitespace()
					}
					if ch != '}' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch != ')' {
						break
					}
					l.pos++
					ch = l.commentWhitespace()
					if ch == ';' {
						l.pos++
						ch = l.commentWhitespace()
					}
				} else {
					break
				}

				if ch != '}' {
					break
				}
				l.pos++
				ch = l.commentWhitespace()
				if ch != ')' {
					break
				}

				// Search through export bindings to see if this is a star export.
				for curCheckBinding := 0; curCheckBinding != l.starExportTop; curCheckBinding++ {
					if l.starExportStack[curCheckBinding].id == id {
						l.addReexport(l.starExportStack[curCheckBinding].specifier)
						l.pos = revertPos
						return
					}
				}
				//lint:ignore SA4004 one pass, as merve's while (true) { ... break; }
				return
			}
		}
	}
	l.pos = revertPos
}

// tryBacktrackAddStarExportBinding translates merve's
// CJSLexer::tryBacktrackAddStarExportBinding.
func (l *cjsLexer) tryBacktrackAddStarExportBinding(bPos int) {
	if bPos < 0 {
		return
	}
	for bPos > 0 && l.byteAt(bPos) == ' ' {
		bPos--
	}
	if l.byteAt(bPos) == '=' {
		if bPos <= 0 {
			return
		}
		bPos--
		for bPos > 0 && l.byteAt(bPos) == ' ' {
			bPos--
		}
		idEnd := bPos
		identifierStart := false
		for bPos > 0 {
			ch := l.byteAt(bPos)
			if !isIdentifierChar(ch) {
				break
			}
			identifierStart = isIdentifierStart(ch)
			bPos--
		}
		if identifierStart && l.byteAt(bPos) == ' ' {
			if l.starExportTop == starExportStackEnd {
				return
			}
			l.starExportStack[l.starExportTop].id = l.slice(bPos+1, idEnd+1)
			for bPos > 0 && l.byteAt(bPos) == ' ' {
				bPos--
			}
			switch l.byteAt(bPos) {
			case 'r':
				if !l.readPrecedingKeyword(bPos-1, "va") {
					return
				}
			case 't':
				if !l.readPrecedingKeyword(bPos-1, "le") && !l.readPrecedingKeyword(bPos-1, "cons") {
					return
				}
			default:
				return
			}
			l.starExportTop++
		}
	}
}

// throwIfImportStatement translates merve's CJSLexer::throwIfImportStatement.
func (l *cjsLexer) throwIfImportStatement() {
	startPos := l.pos
	l.pos += 6
	ch := l.commentWhitespace()
	switch ch {
	case '(':
		if int(l.openTokenDepth) < stackDepth {
			l.openTokenTypeStack[l.openTokenDepth] = '('
			l.openTokenPosStack[l.openTokenDepth] = startPos
		}
		l.openTokenDepth++
		return
	case '.':
		// Check if followed by 'meta' (possibly with whitespace).
		l.pos++
		ch = l.commentWhitespace()
		if ch == 'm' && l.pos+4 <= l.end && l.matchesAt(l.pos+1, "eta") {
			// Check that 'meta' is not followed by an identifier character.
			if l.pos+4 < l.end && isIdentifierChar(l.byteAt(l.pos+4)) {
				// It's something like import.metaData, not import.meta.
				return
			}
			l.syntaxError(lexerErrorUnexpectedESMImportMeta)
		}
		return
	default:
		if l.pos == startPos+6 {
			break
		}
		fallthrough
	case '"', '\'', '{', '*':
		if l.openTokenDepth != 0 {
			l.pos--
			return
		}
		l.syntaxError(lexerErrorUnexpectedESMImport)
	}
}

// throwIfExportStatement translates merve's CJSLexer::throwIfExportStatement.
func (l *cjsLexer) throwIfExportStatement() {
	startPos := l.pos
	_ = startPos // merve uses this for the error location, which this API omits.
	l.pos += 6
	curPos := l.pos
	ch := l.commentWhitespace()
	if l.pos == curPos && !isPunctuator(ch) {
		return
	}
	l.syntaxError(lexerErrorUnexpectedESMExport)
}

func (l *cjsLexer) pushOpenToken(typ byte, tokenPos int) {
	if int(l.openTokenDepth) < stackDepth {
		l.openTokenTypeStack[l.openTokenDepth] = typ
		l.openTokenPosStack[l.openTokenDepth] = tokenPos
	}
	l.openTokenDepth++
}

func (l *cjsLexer) openTokenPos(depth uint16) int {
	if int(depth) < stackDepth {
		return l.openTokenPosStack[depth]
	}
	return -1
}

func (l *cjsLexer) openClassPos(depth uint16) bool {
	if int(depth) < stackDepth {
		return l.openClassPosStack[depth]
	}
	return false
}

// parse translates merve's CJSLexer::parse.
func (l *cjsLexer) parse(fileContents string) bool {
	l.source = fileContents
	l.pos = -1
	l.end = len(fileContents)
	// Initialize lastTokenPos to before source to detect start-of-input
	// when checking if '/' should be treated as regex vs division operator.
	l.lastTokenPos = -1

	l.templateStackDepth = 0
	l.openTokenDepth = 0
	l.templateDepth = templateDepthUnused
	l.line = 1
	l.lastSlashWasDivision = false
	l.starExportTop = 0
	l.nextBraceIsClass = false
	l.err = lexerErrorTODO
	l.hasError = false
	l.exports = nil
	l.exportSeen = nil
	l.reexports = nil

	ch := byte(0)

	// Handle shebang.
	if len(fileContents) >= 2 && l.source[0] == '#' && l.source[1] == '!' {
		if len(fileContents) == 2 {
			return true
		}
		l.pos += 2
		for l.pos < l.end {
			ch = l.byteAt(l.pos)
			if ch == '\n' || ch == '\r' {
				break
			}
			l.pos++
		}
		l.lastTokenPos = l.pos // Update lastTokenPos after shebang.
	}

	for l.loopNext() {
		ch = l.byteAt(l.pos)

		if ch == ' ' || (ch < 14 && ch > 8) {
			l.countNewline(ch)
			continue
		}

		if l.openTokenDepth == 0 {
			switch ch {
			case 'i':
				if l.pos+6 < l.end && l.matchesAt(l.pos+1, "mport") && l.keywordStart(l.pos) {
					l.throwIfImportStatement()
				}
				l.lastTokenPos = l.pos
				continue
			case 'r':
				startPos := l.pos
				if l.tryParseRequire(requireTypeImport) && l.keywordStart(startPos) {
					l.tryBacktrackAddStarExportBinding(startPos - 1)
				}
				l.lastTokenPos = l.pos
				continue
			case '_':
				if l.pos+23 < l.end && l.matchesAt(l.pos+1, "interopRequireWildcard") && (l.keywordStart(l.pos) || l.byteAt(l.pos-1) == '.') {
					startPos := l.pos
					l.pos += 23
					if l.byteAt(l.pos) == '(' {
						l.pos++
						l.pushOpenToken('(', l.lastTokenPos)
						if l.tryParseRequire(requireTypeImport) && l.keywordStart(startPos) {
							l.tryBacktrackAddStarExportBinding(startPos - 1)
						}
					}
				} else if l.pos+8 < l.end && l.matchesAt(l.pos+1, "_export") && (l.keywordStart(l.pos) || l.byteAt(l.pos-1) == '.') {
					l.pos += 8
					if l.pos+4 < l.end && l.matchesAt(l.pos, "Star") {
						l.pos += 4
					}
					if l.byteAt(l.pos) == '(' {
						l.pushOpenToken('(', l.lastTokenPos)
						if l.byteAt(l.pos+1) == 'r' {
							l.pos++
							l.tryParseRequire(requireTypeExportStar)
						}
					}
				}
				l.lastTokenPos = l.pos
				continue
			}
		}

		switch ch {
		case 'e':
			if l.pos+6 < l.end && l.matchesAt(l.pos+1, "xport") && l.keywordStart(l.pos) {
				if l.pos+7 < l.end && l.byteAt(l.pos+6) == 's' {
					l.tryParseExportsDotAssign(false)
				} else if l.openTokenDepth == 0 {
					l.throwIfExportStatement()
				}
			}
		case 'c':
			if l.keywordStart(l.pos) && l.matchesAt(l.pos+1, "lass") && isBrOrWs(l.byteAt(l.pos+5)) {
				l.nextBraceIsClass = true
			}
		case 'm':
			if l.pos+6 < l.end && l.matchesAt(l.pos+1, "odule") && l.keywordStart(l.pos) {
				l.tryParseModuleExportsDotAssign()
			}
		case 'O':
			if l.pos+6 < l.end && l.matchesAt(l.pos+1, "bject") && l.keywordStart(l.pos) {
				l.tryParseObjectDefineOrKeys(l.openTokenDepth == 0)
			}
		case '(':
			l.pushOpenToken('(', l.lastTokenPos)
		case ')':
			if l.openTokenDepth == 0 {
				l.syntaxError(lexerErrorUnexpectedParen)
				return false
			}
			l.openTokenDepth--
		case '{':
			if int(l.openTokenDepth) < stackDepth {
				l.openClassPosStack[l.openTokenDepth] = l.nextBraceIsClass
			}
			l.nextBraceIsClass = false
			l.pushOpenToken('{', l.lastTokenPos)
		case '}':
			if l.openTokenDepth == 0 {
				l.syntaxError(lexerErrorUnexpectedBrace)
				return false
			}
			oldDepth := l.openTokenDepth
			l.openTokenDepth--
			// Outside template expressions templateDepth is
			// templateDepthUnused, which openTokenDepth reaches after
			// 65,535 open brackets; merve then pops its empty template
			// stack, reading outside the array (Node crashes). Here only a
			// template on the stack is closed.
			if oldDepth == l.templateDepth && l.templateStackDepth > 0 {
				l.templateStackDepth--
				l.templateDepth = l.templateStack[l.templateStackDepth]
				l.templateString()
			} else {
				if l.templateDepth != templateDepthUnused && l.openTokenDepth < l.templateDepth {
					l.syntaxError(lexerErrorUnterminatedTemplateString)
					return false
				}
			}
		case '\'', '"':
			l.stringLiteral(ch)
		case '/':
			nextCh := l.byteAt(l.pos + 1)
			if nextCh == '/' {
				l.lineComment()
				continue
			} else if nextCh == '*' {
				l.blockComment()
				continue
			} else {
				// Check if lastTokenPos is before the source (start of input).
				isStartOfInput := l.lastTokenPos < 0
				lastToken := byte(0)
				if !isStartOfInput {
					lastToken = l.byteAt(l.lastTokenPos)
				}

				if (isExpressionPunctuator(lastToken) &&
					!(lastToken == '.' && l.lastTokenPos > 0 && l.byteAt(l.lastTokenPos-1) >= '0' && l.byteAt(l.lastTokenPos-1) <= '9') &&
					!(lastToken == '+' && l.lastTokenPos > 0 && l.byteAt(l.lastTokenPos-1) == '+') &&
					!(lastToken == '-' && l.lastTokenPos > 0 && l.byteAt(l.lastTokenPos-1) == '-')) ||
					(lastToken == ')' && l.isParenKeyword(l.openTokenPos(l.openTokenDepth))) ||
					(lastToken == '}' && (l.openTokenPos(l.openTokenDepth) < 0 || l.isExpressionTerminator(l.openTokenPos(l.openTokenDepth)) || l.openClassPos(l.openTokenDepth))) ||
					(lastToken == '/' && l.lastSlashWasDivision) ||
					(!isStartOfInput && l.isExpressionKeyword(l.lastTokenPos)) ||
					lastToken == 0 || isStartOfInput {
					l.regularExpression()
					l.lastSlashWasDivision = false
				} else {
					l.lastSlashWasDivision = true
				}
			}
		case '`':
			if l.templateDepth == templateDepthUnused-1 {
				l.syntaxError(lexerErrorTemplateNestOverflow)
				return false
			}
			l.templateString()
		}
		l.lastTokenPos = l.pos
	}

	if !l.hasError {
		if l.templateDepth != templateDepthUnused {
			l.syntaxError(lexerErrorUnterminatedTemplateString)
		} else if l.openTokenDepth != 0 {
			openCh := byte(0)
			if int(l.openTokenDepth-1) < stackDepth {
				openCh = l.openTokenTypeStack[l.openTokenDepth-1]
			}
			if openCh == '{' {
				l.syntaxError(lexerErrorUnterminatedBrace)
			} else {
				l.syntaxError(lexerErrorUnterminatedParen)
			}
		}
	}

	if l.templateDepth != templateDepthUnused || l.openTokenDepth != 0 || l.hasError {
		return false
	}

	return true
}

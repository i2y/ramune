package sourcemap

import "unicode/utf8"

// Text is a source text with its lines indexed. Lines end at LF, CR, CRLF,
// LS and PS, as they do in JavaScript.
type Text struct {
	lines *lineTable
}

// NewText indexes the lines of text.
func NewText(text string) *Text {
	return &Text{lines: newLineTable(text)}
}

// Line returns the text of line, from 0, without its terminator.
func (t *Text) Line(line int) (string, bool) {
	if t == nil || line < 0 || line >= len(t.lines.starts) {
		return "", false
	}
	return t.lines.text[t.lines.starts[line]:t.lines.lineEnd(line)], true
}

// UTF16ColumnToByte returns the byte offset in line of column, a column
// counted in UTF-16 code units: the offset of the character that starts
// there, or len(line) for the column after its last character. A column
// inside a surrogate pair or past the end has none.
func UTF16ColumnToByte(line string, column int) (int, bool) {
	units := 0
	for at, r := range line {
		if units == column {
			return at, true
		}
		if units > column {
			return 0, false
		}
		units += utf16Width(r)
	}
	if units == column {
		return len(line), true
	}
	return 0, false
}

// UTF16Length returns the length of s in UTF-16 code units.
func UTF16Length(s string) int {
	n := 0
	for len(s) != 0 {
		r, size := utf8.DecodeRuneInString(s)
		n += utf16Width(r)
		s = s[size:]
	}
	return n
}

func utf16Width(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

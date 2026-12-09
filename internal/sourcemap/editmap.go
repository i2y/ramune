package sourcemap

import (
	"sort"
	"unicode/utf8"
)

// Edit replaces source[Start:End] with Text. Start and End are byte
// offsets.
type Edit struct {
	Start, End int
	Text       string
}

// EditMap maps positions in an edited source back to its original source.
// Lines and columns are zero-based UTF-16 positions, as source maps use.
type EditMap struct {
	original, edited string
	edits            []Edit
	originalLines    *lineTable
	editedLines      *lineTable
}

// NewEditMap returns the inverse position map of edits, which turned
// original into edited. The edits must be in increasing order and must not
// overlap, the order the rewriters in Ramune make them in.
func NewEditMap(original, edited string, edits []Edit) *EditMap {
	return &EditMap{
		original:      original,
		edited:        edited,
		edits:         append([]Edit(nil), edits...),
		originalLines: newLineTable(original),
		editedLines:   newLineTable(edited),
	}
}

// OriginalPosition returns the position in the original source of
// editedLine and editedColumn in the edited source. A position inside an
// edit's replacement is the edit's start in the original: the replacement
// is one construct there, as an import.meta replacement is.
func (m *EditMap) OriginalPosition(editedLine, editedColumn int) (int, int, bool) {
	if m == nil {
		return editedLine, editedColumn, true
	}
	editedOffset, ok := m.editedLines.offset(editedLine, editedColumn)
	if !ok {
		return 0, 0, false
	}
	originalOffset := m.originalOffset(editedOffset)
	line, column := m.originalLines.position(originalOffset)
	return line, column, true
}

// originalOffset is the inverse of applying the edits, in byte offsets.
func (m *EditMap) originalOffset(offset int) int {
	delta := 0
	for _, e := range m.edits {
		editedStart := e.Start + delta
		editedEnd := editedStart + len(e.Text)
		if offset < editedStart {
			break
		}
		if offset >= editedStart && offset < editedEnd {
			return e.Start
		}
		delta += len(e.Text) - (e.End - e.Start)
	}
	return offset - delta
}

// lineTable indexes a source's line starts as byte offsets. A CRLF is one
// line terminator.
type lineTable struct {
	text   string
	starts []int
}

func newLineTable(text string) *lineTable {
	t := &lineTable{text: text, starts: []int{0}}
	for i := 0; i < len(text); {
		c, size := utf8.DecodeRuneInString(text[i:])
		i += size
		if c == '\r' {
			if i < len(text) && text[i] == '\n' {
				i++
			}
			t.starts = append(t.starts, i)
		} else if c == '\n' || c == '\u2028' || c == '\u2029' {
			t.starts = append(t.starts, i)
		}
	}
	return t
}

// offset returns the byte offset of line and column, a UTF-16 column. A
// column past the end of the line is the line's end.
func (t *lineTable) offset(line, column int) (int, bool) {
	if line < 0 || line >= len(t.starts) || column < 0 {
		return 0, false
	}
	start, end := t.starts[line], t.lineEnd(line)
	units := 0
	for at := start; at < end; {
		c, size := utf8.DecodeRuneInString(t.text[at:end])
		width := 1
		if c >= 0x10000 {
			width = 2
		}
		if units == column {
			return at, true
		}
		units += width
		at += size
		if units > column {
			return at - size, true
		}
	}
	return end, true
}

// lineEnd returns the byte offset of the end of line, before its
// terminator.
func (t *lineTable) lineEnd(line int) int {
	start := t.starts[line]
	if line+1 >= len(t.starts) {
		return len(t.text)
	}
	end := t.starts[line+1]
	// The terminator is one of LF, CR, CRLF, LS and PS.
	if c, size := utf8.DecodeLastRuneInString(t.text[start:end]); c == '\n' || c == '\r' || c == '\u2028' || c == '\u2029' {
		end -= size
		if c == '\n' && end > start && t.text[end-1] == '\r' {
			end--
		}
	}
	return end
}

// position returns the zero-based line and UTF-16 column of offset, a byte
// offset.
func (t *lineTable) position(offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(t.text) {
		offset = len(t.text)
	}
	line := sort.Search(len(t.starts), func(i int) bool { return t.starts[i] > offset }) - 1
	if line < 0 {
		line = 0
	}
	start := t.starts[line]
	column := 0
	for at := start; at < offset; {
		c, size := utf8.DecodeRuneInString(t.text[at:])
		if c >= 0x10000 {
			column += 2
		} else {
			column++
		}
		at += size
	}
	return line, column
}

// CodePointColumnToUTF16 converts a column counted in Unicode code points,
// which Ekuma's stack traces use, to one counted in UTF-16 code units.
func CodePointColumnToUTF16(line string, column int) int {
	if column <= 0 {
		return 0
	}
	utf16Column := 0
	codePoints := 0
	for _, c := range line {
		if codePoints == column {
			break
		}
		if c >= 0x10000 {
			utf16Column += 2
		} else {
			utf16Column++
		}
		codePoints++
	}
	return utf16Column
}

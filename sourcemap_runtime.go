package ramune

import (
	"hash/maphash"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/i2y/ramune/internal/sourcemap"
)

// Stack positions of the code the runtime compiles. Node runs a file's
// source as it is (TypeScript with its types replaced by spaces), in a
// script without wrapper text, so each frame's line and column are the
// file's, the column in UTF-16 code units. Ramune runs what tsgo and
// internal/importcall make of a source, inside a wrapper that starts on
// its first line, and Ekuma counts columns in code points, so the engine's
// positions are those of that code. The runtime keeps, for each script it
// compiled from transformed source, the source and how it was transformed;
// the first time a stack trace has a frame of the script, it transforms
// the source again, with tsgo's source map and the rewrites' edits, and
// maps the frame back. Making the maps only then keeps them off the
// startup path: V8 too collects the source positions of its functions
// lazily, by parsing them again. Of a script that runs its source as it
// is, it keeps the wrapper's length only (and the code, when its columns
// need converting).
//
// Frames name scripts, not script instances, so a name keeps the script
// last compiled under it, and a script of the same name compiled another
// way (vm, eval with a sourceURL) has its frames mapped as that one's.

// positionMap maps positions in a script's code back to its source.
// Positions are zero-based; columns count UTF-16 code units, as source
// maps and V8 count them.
type positionMap struct {
	// lines are the code's lines, which convert the engine's columns.
	lines []string
	// tsgo is tsgo's source map of the code, from the rewritten source,
	// or nil when tsgo did not run.
	tsgo *sourcemap.Map
	// undo maps positions back through the rewrites that made tsgo's input
	// from the source, the last rewrite first.
	undo []*sourcemap.EditMap
	// source is the source, whose calls callPosition reads.
	source *sourcemap.Text
}

// newPositionMap returns the positionMap of code, which tsgoMap (when tsgo
// ran) and the rewrites in undo (the last one first) made from source.
func newPositionMap(source, code, tsgoMap string, undo []*sourcemap.EditMap) *positionMap {
	m := &positionMap{lines: strings.Split(code, "\n"), undo: undo, source: sourcemap.NewText(source)}
	if tsgoMap != "" {
		parsed, err := sourcemap.Parse(tsgoMap)
		if err != nil {
			return nil
		}
		m.tsgo = parsed
	}
	return m
}

// find returns the source position of line and column, a zero-based
// position in the code whose column counts code points, as Ekuma's frames
// count them.
func (m *positionMap) find(line, column int) (int, int, bool) {
	if line < 0 || line >= len(m.lines) {
		return 0, 0, false
	}
	column = sourcemap.CodePointColumnToUTF16(m.lines[line], column)
	if m.tsgo != nil {
		entry, ok := m.tsgo.FindEntry(line, column)
		if !ok || !entry.HasSource() {
			return 0, 0, false
		}
		line, column = entry.OriginalLine, entry.OriginalColumn
	}
	for _, undo := range m.undo {
		var ok bool
		if line, column, ok = undo.OriginalPosition(line, column); !ok {
			return 0, 0, false
		}
	}
	line, column = m.callPosition(line, column)
	return line, column, true
}

// callPosition is V8's position of a call whose source position is the
// opening parenthesis of its arguments. A call's position in V8 is the
// start of the callee's last token when that is an identifier (f in f()
// and in o.f()), and the parenthesis otherwise. The engine's position of
// such a call in the code is the callee's, and a callee that tsgo wrapped,
// as it wraps an imported binding's ((0, m.f)() for f()), maps to the
// parenthesis after the identifier in the source. Other positions are the
// engine's.
func (m *positionMap) callPosition(line, column int) (int, int) {
	text, ok := m.source.Line(line)
	if !ok {
		return line, column
	}
	at, ok := sourcemap.UTF16ColumnToByte(text, column)
	if !ok || at >= len(text) || text[at] != '(' {
		return line, column
	}
	end := at
	for end > 0 && (text[end-1] == ' ' || text[end-1] == '\t') {
		end--
	}
	start := end
	for start > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:start])
		if !isIdentifierPart(r) {
			break
		}
		start -= size
	}
	if start == end {
		return line, column
	}
	if first, _ := utf8.DecodeRuneInString(text[start:end]); !isIdentifierStart(first) {
		return line, column
	}
	return line, sourcemap.UTF16Length(text[:start])
}

func isIdentifierStart(r rune) bool {
	return r == '$' || r == '_' || unicode.IsLetter(r) || unicode.Is(unicode.Nl, r) || unicode.Is(unicode.Other_ID_Start, r)
}

func isIdentifierPart(r rune) bool {
	return isIdentifierStart(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) ||
		unicode.Is(unicode.Pc, r) || unicode.Is(unicode.Other_ID_Continue, r) || r == '‌' || r == '‍'
}

// scriptPositions is what the store keeps of a script the runtime
// compiled from a source: for one compiled from transformed source, the
// source and how it was transformed. A script that runs its source as it
// is (transform nil) has only the wrapper's columns to take off its first
// line, as Node's scripts, compiled without wrappers in their text, have
// none.
type scriptPositions struct {
	// plain reports that the script runs its source as it is. astral is
	// then the code when it has characters outside the BMP, each one code
	// point in Ekuma's columns and two UTF-16 code units in V8's.
	plain  bool
	astral *sourcemap.Text
	source string
	// transform transforms the source again, as it was transformed for the
	// script, and returns the code with its positionMap.
	transform func() (string, *positionMap)
	// codeHash and codeLength identify the code the script was compiled
	// from, which transform must give again.
	codeHash   uint64
	codeLength int
	// baseColumn is the number of columns of the script's first line
	// before the code, the wrapper's, or -1 until the wrapper is known.
	baseColumn int

	once sync.Once
	m    *positionMap
}

// positions returns the script's positionMap, made the first time, or nil
// when transforming the source again does not give the script's code.
func (p *scriptPositions) positions() *positionMap {
	p.once.Do(func() {
		if p.plain {
			return
		}
		code, m := p.transform()
		p.transform = nil
		if m != nil && len(code) == p.codeLength && maphash.String(positionsSeed, code) == p.codeHash {
			p.m = m
		}
	})
	return p.m
}

var positionsSeed = maphash.MakeSeed()

// hasAstral reports whether code has a character outside the BMP, whose
// UTF-8 encoding starts with a byte of 0xF0 or more.
func hasAstral(code string) bool {
	for i := 0; i < len(code); i++ {
		if code[i] >= 0xF0 {
			return true
		}
	}
	return false
}

// sourceMapStore keeps the scriptPositions of a Runtime's scripts, by the
// names they are compiled under, which their frames show.
type sourceMapStore struct {
	mu      sync.Mutex
	scripts map[string]*scriptPositions
}

func newSourceMapStore() *sourceMapStore {
	return &sourceMapStore{scripts: map[string]*scriptPositions{}}
}

// register records that the script name will run code, which transform
// made from source (as it does again when a frame needs the map), or which
// is the source when transform is nil. The wrapper's columns are set when
// it is known (wrapped), unless baseColumn is 0 or more. A name keeps its
// latest script, as the module cache keeps a file's latest module.
func (s *sourceMapStore) register(name, source, code string, baseColumn int, transform func() (string, *positionMap)) {
	if s == nil || name == "" {
		return
	}
	plain := transform == nil
	var astral *sourcemap.Text
	if plain {
		// The source is the code, which the engine keeps.
		source = ""
		if hasAstral(code) {
			astral = sourcemap.NewText(code)
		}
	}
	p := &scriptPositions{
		plain:      plain,
		astral:     astral,
		source:     source,
		transform:  transform,
		codeHash:   maphash.String(positionsSeed, code),
		codeLength: len(code),
		baseColumn: baseColumn,
	}
	s.mu.Lock()
	s.scripts[name] = p
	s.mu.Unlock()
}

// wrapped records that the script name was compiled as script, whose first
// line has prefix columns (ASCII) of wrapper text before the code. A script
// that does not wrap the registered code there has no positions.
func (s *sourceMapStore) wrapped(name, script string, prefix int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.scripts[name]
	if p == nil {
		return
	}
	end := prefix + p.codeLength
	if prefix < 0 || end > len(script) || maphash.String(positionsSeed, script[prefix:end]) != p.codeHash {
		delete(s.scripts, name)
		return
	}
	p.baseColumn = prefix
}

// get returns the positions of the script name, with its wrapper's
// columns, or nil when the wrapper is not known.
func (s *sourceMapStore) get(name string) (*scriptPositions, int) {
	if s == nil {
		return nil, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.scripts[name]
	if p == nil || p.baseColumn < 0 {
		return nil, 0
	}
	return p, p.baseColumn
}

// lookup maps a frame's position, line and column from 1 in the script
// name as Ekuma counts them (the column in code points), to the source's
// (the column in UTF-16 code units, as V8's).
func (s *sourceMapStore) lookup(name string, line, column int) (int, int, bool) {
	p, base := s.get(name)
	if p == nil || line < 1 || column < 1 {
		return 0, 0, false
	}
	line, column = line-1, column-1
	if line == 0 {
		if column < base {
			return 0, 0, false
		}
		column -= base
	}
	if p.plain {
		// The code is the source: only the first line's columns move, and
		// the columns after characters outside the BMP.
		if p.astral != nil {
			if text, ok := p.astral.Line(line); ok {
				column = sourcemap.CodePointColumnToUTF16(text, column)
			}
		} else if line != 0 || base == 0 {
			return 0, 0, false
		}
		return line + 1, column + 1, true
	}
	m := p.positions()
	if m == nil {
		return 0, 0, false
	}
	line, column, ok := m.find(line, column)
	if !ok {
		return 0, 0, false
	}
	return line + 1, column + 1, true
}

// mapTrace returns trace, an error's trace as Ekuma formats it, with the
// positions of the frames of registered scripts mapped back to their
// sources. The frames are the lines at its end that begin with "    at ",
// as stacktrace_ekuma.js reads them (traceCalls).
func (s *sourceMapStore) mapTrace(trace string) string {
	if s == nil || !strings.Contains(trace, "\n    at ") {
		return trace
	}
	s.mu.Lock()
	empty := len(s.scripts) == 0
	s.mu.Unlock()
	if empty {
		return trace
	}
	lines := strings.Split(trace, "\n")
	first := len(lines)
	for first > 1 && strings.HasPrefix(lines[first-1], framePrefix) {
		first--
	}
	changed := false
	for i := first; i < len(lines); i++ {
		if mapped, ok := s.mapFrame(lines[i]); ok {
			lines[i], changed = mapped, true
		}
	}
	if !changed {
		return trace
	}
	return strings.Join(lines, "\n")
}

const framePrefix = "    at "

// mapFrame maps the position of frame, a line of a trace, "    at callee
// (name:line:column)" or "    at name:line:column".
func (s *sourceMapStore) mapFrame(frame string) (string, bool) {
	text := frame[len(framePrefix):]
	head, location, tail := framePrefix, text, ""
	if strings.HasSuffix(text, ")") {
		if open := strings.Index(text, " ("); open != -1 {
			head, location, tail = framePrefix+text[:open+2], text[open+2:len(text)-1], ")"
		}
	}
	columnColon := strings.LastIndexByte(location, ':')
	if columnColon <= 0 {
		return "", false
	}
	lineColon := strings.LastIndexByte(location[:columnColon], ':')
	if lineColon <= 0 {
		return "", false
	}
	line, err1 := strconv.Atoi(location[lineColon+1 : columnColon])
	column, err2 := strconv.Atoi(location[columnColon+1:])
	if err1 != nil || err2 != nil {
		return "", false
	}
	name := location[:lineColon]
	line, column, ok := s.lookup(name, line, column)
	if !ok {
		return "", false
	}
	return head + name + ":" + strconv.Itoa(line) + ":" + strconv.Itoa(column) + tail, true
}

// sourceText tells what text the frames of the script name are positions
// in: the source (a string), for a script compiled from transformed source;
// the script's text after the first baseColumn columns (the number), for
// one that runs its source as it is; or the script's text (nil).
func (s *sourceMapStore) sourceText(name string) any {
	p, base := s.get(name)
	switch {
	case p == nil:
		return nil
	case p.plain:
		if base == 0 {
			return nil
		}
		return float64(base)
	case p.positions() != nil:
		return p.source
	}
	return nil
}

// Package sourcemap decodes version 3 source maps and finds the original
// position of a generated one.
package sourcemap

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Entry is one segment of a source map's mappings. Lines and columns are
// zero-based, as they are in the map.
type Entry struct {
	GeneratedLine   int
	GeneratedColumn int
	SourceIndex     int
	OriginalLine    int
	OriginalColumn  int
	NameIndex       int
}

// HasSource reports whether the segment has an original position. A
// one-field mappings segment, which covers generated code with no source,
// has none.
func (e Entry) HasSource() bool { return e.SourceIndex >= 0 }

// Map is a decoded source map. Its entries are in the mappings' order,
// which is increasing generated position.
type Map struct {
	File    string
	Sources []string
	Names   []string
	entries []Entry
}

type rawMap struct {
	Version  int      `json:"version"`
	File     string   `json:"file"`
	Sources  []string `json:"sources"`
	Names    []string `json:"names"`
	Mappings string   `json:"mappings"`
}

// Parse decodes the mappings of text, a version 3 source map as JSON.
func Parse(text string) (*Map, error) {
	var raw rawMap
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, err
	}
	if raw.Version != 3 {
		return nil, fmt.Errorf("sourcemap: unsupported version %d", raw.Version)
	}
	entries, err := decodeMappings(raw.Mappings)
	if err != nil {
		return nil, err
	}
	return &Map{File: raw.File, Sources: raw.Sources, Names: raw.Names, entries: entries}, nil
}

// Entries returns the decoded segments. The caller must not change them.
func (m *Map) Entries() []Entry { return m.entries }

// FindEntry returns the segment that covers generatedLine and
// generatedColumn: the last segment whose generated position is not after
// it, as Node's SourceMap.findEntry does. The entry's original column is
// the start of that segment, not the column plus the generated offset.
func (m *Map) FindEntry(generatedLine, generatedColumn int) (Entry, bool) {
	if generatedLine < 0 || generatedColumn < 0 {
		return Entry{}, false
	}
	first := sort.Search(len(m.entries), func(i int) bool {
		e := m.entries[i]
		return e.GeneratedLine > generatedLine ||
			e.GeneratedLine == generatedLine && e.GeneratedColumn >= generatedColumn
	})
	// first is the first segment of the line at generatedColumn or after
	// it. The covering segment is the one before it, but only when that is
	// a segment of the same line: a line's leading unmapped columns do not
	// use the last segment of the line before.
	if first < len(m.entries) && m.entries[first].GeneratedLine == generatedLine && m.entries[first].GeneratedColumn == generatedColumn {
		return m.entries[first], true
	}
	if first == 0 || m.entries[first-1].GeneratedLine != generatedLine {
		return Entry{}, false
	}
	return m.entries[first-1], true
}

// decodeMappings decodes the VLQ mappings of a version 3 source map.
func decodeMappings(mappings string) ([]Entry, error) {
	var entries []Entry
	sourceIndex, originalLine, originalColumn, nameIndex := 0, 0, 0, 0
	generatedLine := 0
	for len(mappings) != 0 {
		if mappings[0] == ';' {
			generatedLine++
			mappings = mappings[1:]
			continue
		}
		generatedColumn := 0
		for len(mappings) != 0 && mappings[0] != ';' {
			if mappings[0] == ',' {
				mappings = mappings[1:]
				continue
			}
			fields, rest, err := decodeSegment(mappings)
			if err != nil {
				return nil, fmt.Errorf("sourcemap: generated line %d: %w", generatedLine, err)
			}
			mappings = rest
			if len(fields) != 1 && len(fields) != 4 && len(fields) != 5 {
				return nil, fmt.Errorf("sourcemap: generated line %d: a segment has %d fields", generatedLine, len(fields))
			}
			generatedColumn += fields[0]
			if generatedColumn < 0 {
				return nil, fmt.Errorf("sourcemap: generated line %d: negative generated column", generatedLine)
			}
			entry := Entry{
				GeneratedLine:   generatedLine,
				GeneratedColumn: generatedColumn,
				SourceIndex:     -1,
				OriginalLine:    -1,
				OriginalColumn:  -1,
				NameIndex:       -1,
			}
			if len(fields) >= 4 {
				sourceIndex += fields[1]
				originalLine += fields[2]
				originalColumn += fields[3]
				if sourceIndex < 0 || originalLine < 0 || originalColumn < 0 {
					return nil, fmt.Errorf("sourcemap: generated line %d: negative original position", generatedLine)
				}
				entry.SourceIndex = sourceIndex
				entry.OriginalLine = originalLine
				entry.OriginalColumn = originalColumn
				if len(fields) == 5 {
					nameIndex += fields[4]
					if nameIndex < 0 {
						return nil, fmt.Errorf("sourcemap: generated line %d: negative name index", generatedLine)
					}
					entry.NameIndex = nameIndex
				}
			}
			entries = append(entries, entry)
		}
		if len(mappings) != 0 {
			mappings = mappings[1:]
		}
		generatedLine++
	}
	return entries, nil
}

// decodeSegment decodes one comma-free mappings segment into its VLQ
// fields and returns the rest of the mappings string.
func decodeSegment(segment string) ([]int, string, error) {
	var fields []int
	for i := 0; i < len(segment); {
		if segment[i] == ',' || segment[i] == ';' {
			return fields, segment[i:], nil
		}
		value, size, err := decodeVLQ(segment[i:])
		if err != nil {
			return nil, segment, err
		}
		fields = append(fields, value)
		i += size
	}
	return fields, "", nil
}

const vlqDigit = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// decodeVLQ decodes one base64 VLQ value at the start of text and returns
// it and its length in bytes.
func decodeVLQ(text string) (value, size int, err error) {
	var result, shift int
	for {
		if size == len(text) {
			return 0, 0, errors.New("sourcemap: truncated VLQ value")
		}
		digit := strings.IndexByte(vlqDigit, text[size])
		if digit < 0 {
			return 0, 0, fmt.Errorf("sourcemap: invalid VLQ digit %q", text[size])
		}
		size++
		result |= (digit & 31) << shift
		shift += 5
		if digit&32 == 0 {
			break
		}
	}
	if result&1 != 0 {
		return -(result >> 1), size, nil
	}
	return result >> 1, size, nil
}

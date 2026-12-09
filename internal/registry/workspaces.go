package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"
)

// This file finds the project whose workspaces hold a directory, as npm
// finds it before it reads the project's .npmrc: @npmcli/config's
// loadLocalPrefix walks up to a package.json whose workspaces include the
// directory, @npmcli/map-workspaces lists those workspaces with glob 13,
// and glob matches with minimatch 10. The matching is theirs for patterns
// made of names, *, ?, **, character classes and braces; a pattern with
// other syntax (extglobs, POSIX classes, escapes, comments, . or ..
// segments) is an error, as Ramune cannot tell what npm would make of it.
//
// Some of npm's errors are not found: mapWorkspaces reads the package.json
// of every workspace, and fails when one does not parse or two have the
// same name, where Ramune reads only the directory's own; and V8 cannot
// compile the regular expressions of some very long patterns (on macOS
// and Windows, a negated pattern with 32,767 letters in a row).

// errGlobSyntax is a workspaces pattern whose syntax Ramune does not match.
var errGlobSyntax = errors.New("uses glob syntax that ramune does not support")

// mmPart is a part of a compiled minimatch pattern, which matches one
// path segment: a name as it is, a globstar (**), or a segment matcher.
type mmPart struct {
	globstar bool
	lit      string
	seg      *segMatcher
}

// mmPattern is a compiled minimatch pattern without braces: one of the
// patterns of a minimatch set.
type mmPattern struct {
	parts  []mmPart
	dot    bool
	nocase bool
	empty  bool // the empty pattern, which matches only the empty path
}

// globSet is a compiled minimatch pattern: the patterns of its brace
// expansions, of which one must match.
type globSet []*mmPattern

func (s globSet) match(f string, partial bool) bool {
	for _, m := range s {
		if m.match(f, partial) {
			return true
		}
	}
	return false
}

// maxPatternLength is minimatch's limit on the length of a pattern, past
// which it throws.
const maxPatternLength = 64 * 1024

var (
	// errPatternLength is a pattern that minimatch refuses for its length.
	errPatternLength = errors.New("is longer than 65,536 characters, which npm refuses")
	// errGlobAbsolute is a pattern that expands to an absolute path, which
	// glob matches outside the project.
	errGlobAbsolute = errors.New("expands to an absolute path, which ramune does not support")
)

// compileGlobSet compiles pattern as minimatch does with the dot and
// nocase options and braceMax as braceExpandMax: the empty pattern, which
// matches the empty path, or the patterns of its brace expansions. Of
// those, "/" is left out: glob finds the file system's root with it, which
// mapWorkspaces joins to the project's directory, so it names the project
// itself, never a directory below it.
func compileGlobSet(pattern string, dot, nocase bool, braceMax int) (globSet, error) {
	switch {
	case utf16Len(pattern) > maxPatternLength:
		return nil, errPatternLength
	case pattern == "":
		return globSet{{empty: true}}, nil
	case strings.HasPrefix(pattern, "#"), strings.Contains(pattern, `\`):
		return nil, errGlobSyntax
	}
	globs, err := braceExpand(pattern, braceMax)
	if err != nil {
		return nil, err
	}
	set := make(globSet, 0, len(globs))
	for _, g := range globs {
		switch {
		case g == "/":
			continue
		case strings.HasPrefix(g, "/"), globDrive(g):
			return nil, errGlobAbsolute
		}
		m, err := compileGlob(g, dot, nocase)
		if err != nil {
			return nil, err
		}
		set = append(set, m)
	}
	return set, nil
}

// globDrive is whether glob takes the first part of g for a drive: on
// Windows, a letter and a colon.
func globDrive(g string) bool {
	first, _, _ := strings.Cut(g, "/")
	return runtime.GOOS == "windows" && len(first) == 2 && first[1] == ':' &&
		('a' <= first[0] && first[0] <= 'z' || 'A' <= first[0] && first[0] <= 'Z')
}

// compileGlob compiles a pattern of a brace expansion, as minimatch does
// with glob's optimizationLevel 2, which for the supported syntax only
// folds adjacent globstars.
func compileGlob(glob string, dot, nocase bool) (*mmPattern, error) {
	if strings.Contains(glob, "[:") {
		return nil, errGlobSyntax
	}
	for _, ext := range []string{"!(", "?(", "+(", "*(", "@("} {
		if strings.Contains(glob, ext) {
			return nil, errGlobSyntax
		}
	}
	m := &mmPattern{dot: dot, nocase: nocase}
	for _, s := range slashSplit(glob) {
		switch s {
		case ".", "..":
			return nil, errGlobSyntax
		case "**":
			if n := len(m.parts); n > 0 && m.parts[n-1].globstar {
				continue
			}
			m.parts = append(m.parts, mmPart{globstar: true})
		default:
			m.parts = append(m.parts, parseSegment(s, dot, nocase))
		}
	}
	return m, nil
}

// slashSplit is minimatch's: runs of slashes separate the parts.
func slashSplit(p string) []string {
	var parts []string
	for {
		i := strings.IndexByte(p, '/')
		if i < 0 {
			return append(parts, p)
		}
		parts = append(parts, p[:i])
		p = strings.TrimLeft(p[i:], "/")
	}
}

// segToken is one element of a segment's regular expression: a UTF-16
// code unit, any one unit ([^/]), any run of units ([^/]*?), or a class.
type segToken struct {
	kind  byte // 'l' literal, '?' any, '*' star, '[' class
	unit  uint16
	class *segClass
}

type segClass struct {
	negate bool
	ranges [][2]uint16
}

func (c *segClass) contains(u uint16) bool {
	for _, r := range c.ranges {
		if r[0] <= u && u <= r[1] {
			return true
		}
	}
	return false
}

// matches is ECMA-262's CharacterSetMatcher for the class: with the i flag
// a unit matches when a member of the class canonicalizes as it does.
func (c *segClass) matches(u uint16, nocase bool) bool {
	in := c.contains(u)
	if nocase && !in {
		in = canonEquivalents(jsCanonicalize(u), c.contains)
	}
	return in != c.negate
}

// canonRange is a run of code units u, from lo to hi by stride, whose
// Canonicalize is u + delta.
type canonRange struct {
	lo, hi, stride uint16
	delta          int32
}

// jsCanonicalize is ECMA-262's Canonicalize of a code unit for a regular
// expression with the i flag and without the u flag: the unit's full
// uppercase mapping when that is one unit, unless it maps a unit outside
// ASCII into ASCII.
func jsCanonicalize(u uint16) uint16 {
	i := sort.Search(len(jsCanonRanges), func(i int) bool { return jsCanonRanges[i].hi >= u })
	if i < len(jsCanonRanges) {
		if r := jsCanonRanges[i]; r.lo <= u && (u-r.lo)%r.stride == 0 {
			return uint16(int32(u) + r.delta)
		}
	}
	return u
}

// canonEquivalents is whether f holds for a unit whose Canonicalize is c.
func canonEquivalents(c uint16, f func(uint16) bool) bool {
	if jsCanonicalize(c) == c && f(c) {
		return true
	}
	for _, r := range jsCanonRanges {
		if a := int32(c) - r.delta; int32(r.lo) <= a && a <= int32(r.hi) && (uint16(a)-r.lo)%r.stride == 0 && f(uint16(a)) {
			return true
		}
	}
	return false
}

// equalUnits is whether a and b are equal as UTF-16 strings, with the i
// flag when nocase.
func equalUnits(a, b string, nocase bool) bool {
	if a == b || !nocase {
		return a == b
	}
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	if len(ua) != len(ub) {
		return false
	}
	for i := range ua {
		if jsCanonicalize(ua[i]) != jsCanonicalize(ub[i]) {
			return false
		}
	}
	return true
}

// segMatcher is the regular expression minimatch's AST makes of a segment
// without extglobs, matched as JavaScript matches it without the u flag:
// by UTF-16 code units.
type segMatcher struct {
	tokens  []segToken
	nocase  bool // the i flag
	never   bool // a class that matches nothing ($.)
	noDot   bool // (?!\.)
	noTrav  bool // (?!(?:^|/)\.\.?(?:$|/)): not . or ..
	noEmpty bool // a segment of stars only: [^/]+?
}

// parseSegment is AST.fromGlob(s).toMMPattern() for a segment of the
// supported syntax: a name to match as it is when the segment has no
// magic, else its matcher.
func parseSegment(s string, dot, nocase bool) mmPart {
	units := utf16.Encode([]rune(s))
	m := &segMatcher{nocase: nocase}
	magic := false
	// first is what the regular expression's source starts with: '[' for
	// *, ? and classes, '\' for an escaped literal, else the literal.
	var first []byte
	inStar := false
	for i := 0; i < len(units); i++ {
		c := units[i]
		if c == '*' {
			if !inStar {
				m.tokens = append(m.tokens, segToken{kind: '*'})
				magic = true
				first = appendSrc(first, "[")
			}
			inStar = true
			continue
		}
		inStar = false
		if c == '[' {
			if cls, consumed, isMagic, never, lit := parseClass(units, i); consumed > 0 {
				i += consumed - 1
				switch {
				case never:
					m.never = true
					magic = true
					first = appendSrc(first, "$")
				case isMagic:
					m.tokens = append(m.tokens, segToken{kind: '[', class: cls})
					magic = true
					first = appendSrc(first, "[")
				default:
					m.tokens = append(m.tokens, segToken{kind: 'l', unit: lit})
					first = appendSrc(first, regexpEscapeUnit(lit))
				}
				if never {
					// '$.' consumes the rest of the glob.
					i = len(units)
				}
				continue
			}
		}
		if c == '?' {
			m.tokens = append(m.tokens, segToken{kind: '?'})
			magic = true
			first = appendSrc(first, "[")
			continue
		}
		m.tokens = append(m.tokens, segToken{kind: 'l', unit: c})
		first = appendSrc(first, regexpEscapeUnit(c))
	}
	if !magic {
		lit := make([]uint16, len(m.tokens))
		for i, t := range m.tokens {
			lit[i] = t.unit
		}
		return mmPart{lit: string(utf16.Decode(lit))}
	}
	if allStars := strings.Trim(s, "*") == ""; allStars {
		m.noEmpty = true
	}
	// toRegExpSource's start: a segment that can match . or .. must not,
	// and one that starts with magic must not match a dot file unless dot.
	if !(len(units) == 1 && units[0] == '.') && !(len(units) == 2 && units[0] == '.' && units[1] == '.') {
		src := string(first)
		aps := func(i int) bool { return i < len(src) && (src[i] == '[' || src[i] == '.') }
		needNoTrav := (dot && aps(0)) || (strings.HasPrefix(src, `\.`) && aps(2)) || (strings.HasPrefix(src, `\.\.`) && aps(4))
		needNoDot := !dot && aps(0)
		m.noTrav = needNoTrav
		m.noDot = !needNoTrav && needNoDot
	}
	return mmPart{seg: m}
}

// appendSrc appends to the start of a regular expression's source, which
// only its first five bytes matter for.
func appendSrc(b []byte, s string) []byte {
	if len(b) >= 5 {
		return b
	}
	return append(b, s...)
}

// regexpEscapeUnit is minimatch's regExpEscape of one code unit.
func regexpEscapeUnit(u uint16) string {
	if u < 0x80 && strings.ContainsRune("-[]{}()*+?.,\\^$|#", rune(u)) || isRegexpSpace(u) {
		return `\` + string(utf16.Decode([]uint16{u}))
	}
	return string(utf16.Decode([]uint16{u}))
}

// isRegexpSpace is \s of JavaScript's regular expressions.
func isRegexpSpace(u uint16) bool {
	switch u {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return 0x2000 <= u && u <= 0x200a
}

// parseClass is minimatch's parseClass at units[pos] == '[', without POSIX
// classes and escapes (which the caller refuses): consumed is 0 when there
// is no class, and a class of one character is that literal.
func parseClass(units []uint16, pos int) (cls *segClass, consumed int, magic, never bool, lit uint16) {
	cls = &segClass{}
	i := pos + 1
	sawStart := false
	endPos := pos
	var rangeStart uint16
	haveRangeStart := false
	type elem struct {
		lo, hi uint16
		single bool
	}
	var elems []elem
	for i < len(units) {
		c := units[i]
		if (c == '!' || c == '^') && i == pos+1 {
			cls.negate = true
			i++
			continue
		}
		if c == ']' && sawStart {
			endPos = i + 1
			break
		}
		sawStart = true
		if haveRangeStart {
			// An out of order range is dropped.
			if c > rangeStart {
				elems = append(elems, elem{rangeStart, c, false})
			} else if c == rangeStart {
				elems = append(elems, elem{c, c, true})
			}
			haveRangeStart = false
			i++
			continue
		}
		if i+2 < len(units) && units[i+1] == '-' && units[i+2] == ']' {
			// c-]: c and '-'.
			elems = append(elems, elem{c, c, false}, elem{'-', '-', false})
			i += 2
			continue
		}
		if i+1 < len(units) && units[i+1] == '-' {
			rangeStart = c
			haveRangeStart = true
			i += 2
			continue
		}
		elems = append(elems, elem{c, c, true})
		i++
	}
	if endPos < i {
		return nil, 0, false, false, 0
	}
	if len(elems) == 0 {
		return nil, len(units) - pos, true, true, 0
	}
	if len(elems) == 1 && elems[0].single && !cls.negate {
		return nil, endPos - pos, false, false, elems[0].lo
	}
	for _, e := range elems {
		cls.ranges = append(cls.ranges, [2]uint16{e.lo, e.hi})
	}
	return cls, endPos - pos, true, false, 0
}

// match tests a segment.
func (m *segMatcher) match(name string) bool {
	if m.never {
		return false
	}
	if m.noTrav && (name == "." || name == "..") {
		return false
	}
	if m.noDot && strings.HasPrefix(name, ".") {
		return false
	}
	if m.noEmpty && name == "" {
		return false
	}
	s := utf16.Encode([]rune(name))
	// Wildcard matching with backtracking to the last star: every other
	// token matches one code unit.
	si, ti := 0, 0
	starTi, starSi := -1, 0
	for si < len(s) {
		if ti < len(m.tokens) {
			t := m.tokens[ti]
			switch t.kind {
			case '*':
				starTi, starSi = ti, si
				ti++
				continue
			case '?':
				if s[si] != '/' {
					si++
					ti++
					continue
				}
			case '[':
				if t.class.matches(s[si], m.nocase) {
					si++
					ti++
					continue
				}
			case 'l':
				if s[si] == t.unit || (m.nocase && jsCanonicalize(s[si]) == jsCanonicalize(t.unit)) {
					si++
					ti++
					continue
				}
			}
		}
		if starTi < 0 || s[starSi] == '/' {
			return false
		}
		starSi++
		si, ti = starSi, starTi+1
	}
	for ti < len(m.tokens) && m.tokens[ti].kind == '*' {
		ti++
	}
	return ti == len(m.tokens)
}

// matchPart tests one part against a path segment, as #matchOne does. A
// name is a regular expression with the i flag when nocase, which compares
// as equalUnits does.
func (p mmPart) matchPart(f string, nocase bool) bool {
	if p.seg != nil {
		return p.seg.match(f)
	}
	return equalUnits(f, p.lit, nocase)
}

// match is Minimatch.match(f, partial) for a pattern without negation.
func (m *mmPattern) match(f string, partial bool) bool {
	if m.empty {
		return f == ""
	}
	if f == "/" && partial {
		return true
	}
	return m.matchOne(slashSplit(f), partial)
}

// matchOne is minimatch's matchOne without Windows drive letters.
func (m *mmPattern) matchOne(file []string, partial bool) bool {
	for _, p := range m.parts {
		if p.globstar {
			return m.matchGlobstar(file, partial)
		}
	}
	return m.matchParts(file, m.parts, partial, 0, 0)
}

func (m *mmPattern) badDot(f string) bool {
	return f == "." || f == ".." || (!m.dot && strings.HasPrefix(f, "."))
}

func (m *mmPattern) matchGlobstar(file []string, partial bool) bool {
	pattern := m.parts
	fileIndex := 0
	firstgs, lastgs := -1, -1
	for i, p := range pattern {
		if p.globstar {
			if firstgs < 0 {
				firstgs = i
			}
			lastgs = i
		}
	}
	head := pattern[:firstgs]
	var body, tail []mmPart
	if partial {
		body = pattern[firstgs+1:]
	} else {
		// slice(firstgs + 1, lastgs): empty for one globstar.
		if firstgs < lastgs {
			body = pattern[firstgs+1 : lastgs]
		}
		tail = pattern[lastgs+1:]
	}
	if len(head) > 0 {
		end := min(len(head), len(file))
		if !m.matchParts(file[:end], head, partial, 0, 0) {
			return false
		}
		fileIndex += len(head)
	}
	fileTailMatch := 0
	if len(tail) > 0 {
		if len(tail)+fileIndex > len(file) {
			return false
		}
		tailStart := len(file) - len(tail)
		if m.matchParts(file, tail, partial, tailStart, 0) {
			fileTailMatch = len(tail)
		} else {
			if file[len(file)-1] != "" || fileIndex+len(tail) == len(file) {
				return false
			}
			tailStart--
			if !m.matchParts(file, tail, partial, tailStart, 0) {
				return false
			}
			fileTailMatch = len(tail) + 1
		}
	}
	if len(body) == 0 {
		sawSome := fileTailMatch > 0
		for i := fileIndex; i < len(file)-fileTailMatch; i++ {
			sawSome = true
			if m.badDot(file[i]) {
				return false
			}
		}
		return partial || sawSome
	}
	type section struct {
		parts []mmPart
		after int
	}
	sections := []section{{}}
	nonGs := 0
	sums := []int{0}
	for _, b := range body {
		if b.globstar {
			sums = append(sums, nonGs)
			sections = append(sections, section{})
		} else {
			sections[len(sections)-1].parts = append(sections[len(sections)-1].parts, b)
			nonGs++
		}
	}
	fileLength := len(file) - fileTailMatch
	for i := range sections {
		sections[i].after = fileLength - (sums[len(sections)-1-i] + len(sections[i].parts))
	}
	var walk func(fileIndex, bodyIndex, depth int, sawTail bool) (bool, bool)
	// walk returns (matched, keepTrying): false, false is JavaScript's
	// null, "not matching, cannot keep trying".
	walk = func(fileIndex, bodyIndex, depth int, sawTail bool) (bool, bool) {
		if bodyIndex == len(sections) {
			for i := fileIndex; i < len(file); i++ {
				sawTail = true
				if m.badDot(file[i]) {
					return false, true
				}
			}
			return sawTail, true
		}
		s := sections[bodyIndex]
		for fileIndex <= s.after {
			end := min(fileIndex+len(s.parts), len(file))
			if m.matchParts(file[:end], s.parts, partial, fileIndex, 0) && depth < 200 {
				ok, more := walk(fileIndex+len(s.parts), bodyIndex+1, depth+1, sawTail)
				// sub !== false: a match, or null.
				if ok || !more {
					return ok, more
				}
			}
			if fileIndex >= len(file) {
				// file[fileIndex] is undefined: undefined.startsWith
				// throws in JavaScript; minimatch never gets here with
				// after < len(file).
				break
			}
			if m.badDot(file[fileIndex]) {
				return false, true
			}
			fileIndex++
		}
		if partial {
			return true, true
		}
		return false, false
	}
	ok, _ := walk(fileIndex, 0, 0, fileTailMatch > 0)
	return ok
}

// matchParts is minimatch's #matchOne.
func (m *mmPattern) matchParts(file []string, pattern []mmPart, partial bool, fi, pi int) bool {
	fl, pl := len(file), len(pattern)
	for ; fi < fl && pi < pl; fi, pi = fi+1, pi+1 {
		p := pattern[pi]
		if p.globstar || !p.matchPart(file[fi], m.nocase) {
			return false
		}
	}
	switch {
	case fi == fl && pi == pl:
		return true
	case fi == fl:
		return partial
	default:
		return fi == fl-1 && file[fi] == ""
	}
}

// globIgnore is glob's Ignore for relative patterns: a matcher for each
// pattern of each ignore pattern's set. Its patterns match with the dot
// option, and without regard to case where glob's default nocase is set
// (darwin and Windows).
type globIgnore struct {
	all, children []*mmPattern
}

func newGlobIgnore(patterns []string, nocase bool) (*globIgnore, error) {
	ign := &globIgnore{}
	for _, p := range patterns {
		if p == "" {
			// An empty pattern has no pattern sets.
			continue
		}
		set, err := compileGlobSet(p, true, nocase, minimatchBraceMax)
		if err != nil {
			return nil, fmt.Errorf("workspaces pattern %q %w", "!"+p, err)
		}
		for _, m := range set {
			ign.all = append(ign.all, m)
			if last := m.parts[len(m.parts)-1]; last.globstar {
				ign.children = append(ign.children, m)
			}
		}
	}
	return ign, nil
}

func (g *globIgnore) ignored(rel string) bool {
	if rel == "" {
		rel = "."
	}
	for _, m := range g.all {
		if m.match(rel, false) || m.match(rel+"/", false) {
			return true
		}
	}
	return false
}

func (g *globIgnore) childrenIgnored(rel string) bool {
	if rel == "" {
		rel = "."
	}
	for _, m := range g.children {
		if m.match(rel+"/", false) {
			return true
		}
	}
	return false
}

// globHas is whether glob, walking a pattern from the directory it runs
// in, returns the directory rel below it (rel is a path without symbolic
// links, so glob's rules for following them do not matter). It follows
// glob's walker: literal parts are resolved without a walk, the entries of
// a directory are tested against the magic part, a directory is walked
// only when no ignore pattern ignores its children, and a result is kept
// when no ignore pattern ignores it.
func globHas(rel []string, m *mmPattern, ign *globIgnore) bool {
	n := len(rel)
	path := func(i int) string { return strings.Join(rel[:i], "/") }
	result := func() bool { return !ign.ignored(path(n)) }
	var walkCB2, processPatterns, walkCB3 func(i int, pat []mmPart) bool
	walkCB2 = func(i int, pat []mmPart) bool {
		if ign.childrenIgnored(path(i)) {
			return false
		}
		return processPatterns(i, pat)
	}
	processPatterns = func(i int, pat []mmPart) bool {
		for len(pat) > 1 && !pat[0].globstar && pat[0].seg == nil {
			if i >= n || rel[i] != pat[0].lit {
				return false
			}
			i++
			pat = pat[1:]
		}
		p, rest := pat[0], pat[1:]
		switch {
		case p.globstar:
			if (len(rest) == 0 || (len(rest) == 1 && rest[0].seg == nil && rest[0].lit == "")) && i == n && result() {
				return true
			}
			return walkCB3(i, pat)
		case p.seg != nil:
			return walkCB3(i, pat)
		case p.lit == "":
			return i == n && result()
		default:
			return i == n-1 && rel[i] == p.lit && result()
		}
	}
	testNext := func(i int, p mmPart, rest []mmPart) bool {
		if !p.matchPart(rel[i], m.nocase) {
			return false
		}
		if len(rest) == 0 {
			return i+1 == n && result()
		}
		return walkCB2(i+1, rest)
	}
	walkCB3 = func(i int, pat []mmPart) bool {
		if i >= n {
			return false
		}
		e := rel[i]
		p, rest := pat[0], pat[1:]
		if !p.globstar {
			return testNext(i, p, rest)
		}
		if m.dot || !strings.HasPrefix(e, ".") {
			if len(rest) == 0 && i+1 == n && result() {
				return true
			}
			if walkCB2(i+1, pat) {
				return true
			}
		}
		if len(rest) > 0 {
			rp := rest[0]
			if rp.seg != nil || (!rp.globstar && rp.lit != "") {
				return testNext(i, rp, rest[1:])
			}
		}
		return false
	}
	return walkCB2(0, m.parts)
}

// workspacePatterns is @npmcli/map-workspaces's getPatterns and
// appendNegatedPatterns of a package.json's workspaces value: the patterns
// and the negated ones, each without its leading ./ or /.
func workspacePatterns(ws any) (patterns, negated []string, err error) {
	if o, ok := ws.(map[string]any); ok {
		if p, ok := o["packages"].([]any); ok {
			ws = p
		}
	}
	list, ok := ws.([]any)
	if !ok {
		return nil, nil, errors.New("workspaces config expects an Array")
	}
	compiled := map[string]globSet{}
	compile := func(p string) (globSet, error) {
		if m, ok := compiled[p]; ok {
			return m, nil
		}
		m, err := compileGlobSet(p, false, false, minimatchBraceMax)
		if err != nil {
			return nil, fmt.Errorf("workspaces pattern %q %w", p, err)
		}
		compiled[p] = m
		return m, nil
	}
	for _, v := range list {
		pattern, ok := v.(string)
		if !ok {
			return nil, nil, fmt.Errorf("workspaces pattern %s is not a string", jsString(v))
		}
		excl := len(pattern) - len(strings.TrimLeft(pattern, "!"))
		pattern = pattern[excl:]
		// pattern.replace(/^\.?\/+/, ''): /foo => foo
		if strings.HasPrefix(pattern, "./") {
			pattern = strings.TrimLeft(pattern[1:], "/")
		} else {
			pattern = strings.TrimLeft(pattern, "/")
		}
		if excl%2 == 1 {
			if _, err := compile(pattern); err != nil {
				return nil, nil, err
			}
			negated = append(negated, pattern)
			continue
		}
		if _, err := compile(pattern); err != nil {
			return nil, nil, err
		}
		// A pattern drops the negated patterns before it that match it,
		// with splice in a loop that then skips the next one.
		for i := 0; i < len(negated); i++ {
			nm, _ := compile(negated[i])
			if nm.match(pattern, false) {
				negated = append(negated[:i], negated[i+1:]...)
			}
		}
		patterns = append(patterns, pattern)
	}
	// The negated patterns remove the patterns they match.
	for _, neg := range negated {
		nm, _ := compile(neg)
		kept := patterns[:0]
		for _, p := range patterns {
			if !nm.match(p, false) {
				kept = append(kept, p)
			}
		}
		patterns = kept
	}
	return patterns, negated, nil
}

// globNocase is glob's default nocase, which its Ignore applies.
var globNocase = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// isWorkspace is whether mapWorkspaces({cwd: root, pkg}), for a package.json
// whose workspaces are ws, lists dir, a directory below root without
// symbolic links; err is an error mapWorkspaces throws. On darwin and
// Windows glob finds entries without regard to case (and, for a name after
// **, to Unicode normalization), but mapWorkspaces then keeps only what a
// pattern matches as it is written and npm compares paths as strings, so
// case matters to whether dir is listed. Ramune leaves out two corners of
// that: a directory that glob finds only without regard to case, but that
// another pattern matches in part; and one whose name the patterns also
// spell in another case (as {A..z} does), which glob may list under that
// spelling, so that npm does not list dir.
func isWorkspace(root string, ws any, dir string) (bool, error) {
	patterns, negated, err := workspacePatterns(ws)
	if err != nil || len(patterns) == 0 {
		return false, err
	}
	ign, err := newGlobIgnore(append([]string{"**/node_modules/**"}, negated...), globNocase)
	if err != nil {
		return false, err
	}
	// glob compiles every pattern, with the slash that mapWorkspaces adds
	// so that it matches directories, before it walks.
	walks := make([]globSet, 0, len(patterns))
	for _, p := range patterns {
		gp := p
		if !strings.HasSuffix(gp, "/") {
			gp += "/"
		}
		set, err := compileGlobSet(gp, false, false, globBraceMax)
		if err != nil {
			return false, fmt.Errorf("workspaces pattern %q %w", p, err)
		}
		walks = append(walks, set)
	}
	r, err := filepath.Rel(root, dir)
	if err != nil {
		return false, nil
	}
	rel := strings.Split(filepath.ToSlash(r), "/")
	relPath := strings.Join(rel, "/")
	found := false
walk:
	for _, set := range walks {
		for _, gm := range set {
			if globHas(rel, gm, ign) {
				found = true
				break walk
			}
		}
	}
	if !found {
		return false, nil
	}
	// mapWorkspaces keeps a match that some pattern matches in part, and
	// that has a package.json.
	kept := false
	for _, p := range patterns {
		pm, _ := compileGlobSet(p, false, false, minimatchBraceMax)
		if pm.match(relPath, true) {
			kept = true
			break
		}
	}
	if !kept {
		return false, nil
	}
	_, missing, err := readNPMPackageJSON(dir)
	return !missing && err == nil, err
}

// findLocalPrefix is @npmcli/config's loadLocalPrefix from dir, a path
// without symbolic links: the nearest directory with a package.json file
// or a node_modules directory (else dir), or, when workspaces is set and a
// project above it lists that directory among its workspaces, that
// project; member is then the workspace's directory.
func findLocalPrefix(dir string, workspaces bool) (prefix, member string, err error) {
	isFile := func(p string) bool { fi, err := os.Stat(p); return err == nil && !fi.IsDir() }
	isDir := func(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
	for p := dir; ; {
		hasPackageJSON := isFile(filepath.Join(p, "package.json"))
		switch {
		case prefix == "" && (hasPackageJSON || isDir(filepath.Join(p, "node_modules"))):
			prefix = p
			if !workspaces {
				return prefix, "", nil
			}
		case prefix != "" && hasPackageJSON:
			// npm passes over a package.json that does not read or
			// normalize, and one without workspaces.
			content, missing, err := readNPMPackageJSON(p)
			pkg, _ := content.(map[string]any)
			if missing || err != nil || !jsTruthy(pkg["workspaces"]) {
				break
			}
			in, err := isWorkspace(p, pkg["workspaces"], prefix)
			if err != nil {
				return "", "", fmt.Errorf("%s: %w", filepath.Join(p, "package.json"), err)
			}
			if in {
				return p, prefix, nil
			}
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	if prefix == "" {
		prefix = dir
	}
	return prefix, "", nil
}

// readNPMPackageJSON reads dir's package.json as @npmcli/package-json's
// normalize reads it for npm: missing when it is not there (ENOENT or
// ENOTDIR), else err when reading, parsing or normalizing it throws.
func readNPMPackageJSON(dir string) (content any, missing bool, err error) {
	file := filepath.Join(dir, "package.json")
	b, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("could not read package.json: %w", err)
	}
	// json-parse-even-better-errors removes a byte order mark; numbers stay
	// text, as JSON.parse reads any of them.
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&content); err != nil {
		return nil, false, fmt.Errorf("invalid package.json %s: %w", file, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false, fmt.Errorf("invalid package.json %s: unexpected data after the JSON value", file)
	}
	switch c := content.(type) {
	case []any:
		return c, false, nil
	case map[string]any:
		if normalizeThrows(c) {
			return nil, false, fmt.Errorf("invalid package.json %s: npm cannot normalize it", file)
		}
		return c, false, nil
	}
	// normalize throws for null and the other values that are not objects.
	return nil, false, fmt.Errorf("invalid package.json %s: not an object", file)
}

// normalizeThrows is whether @npmcli/package-json's normalize, with the
// steps npm runs on the package.json files of workspaces, throws for pkg.
func normalizeThrows(pkg map[string]any) bool {
	// binDir: secureAndUnixifyPath of a directories.bin that is not a
	// string, when there is no bin; else bin's normalization, which takes
	// path.basename of each element of an array.
	if dirs, ok := pkg["directories"].(map[string]any); ok && jsTruthy(dirs["bin"]) && !jsTruthy(pkg["bin"]) {
		if _, ok := dirs["bin"].(string); !ok {
			return true
		}
	} else if bin, ok := pkg["bin"].([]any); ok {
		for _, k := range bin {
			if _, ok := k.(string); !ok {
				return true
			}
		}
	}
	// `${data.name ?? ''}@${data.version ?? ''}`
	return jsToStringThrows(pkg["name"]) || jsToStringThrows(pkg["version"])
}

// jsToStringThrows is whether ToString of a JSON value throws: an object
// with its own toString, which is not a function, has no primitive value,
// and an array's is its elements'.
func jsToStringThrows(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		_, own := v["toString"]
		return own
	case []any:
		for _, e := range v {
			if jsToStringThrows(e) {
				return true
			}
		}
	}
	return false
}

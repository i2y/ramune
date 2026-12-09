package registry

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// This file is brace-expansion 5.0.12 and balanced-match 4.0.4, with which
// minimatch 10 expands braces, for the patterns Ramune accepts (no
// backslashes, no NUL characters). It keeps brace-expansion's limits: an
// expansion stops at a number of results (100,000 for minimatch, 10,000
// for glob's patterns) or 4,000,000 characters, and past 1,000 levels of
// nesting or 1,000 rewrites of {a},b} the rest of a pattern stays as it
// is. Lengths are JavaScript's, in UTF-16 code units,
// and the numbers of sequences are JavaScript's numbers.
//
// brace-expansion holds the braces that do not expand as placeholders of
// a random length. Where that length decides whether an expansion reaches
// the limit on characters, npm's patterns are random, and braceExpand
// returns errBraceLength.

// errBraceLength is a pattern whose expansion npm cuts short at a random
// point, or not at all.
var errBraceLength = errors.New("expands to so many characters that npm cuts its expansion short at random")

const (
	// minimatchBraceMax is brace-expansion's limit on the number of
	// results, which minimatch keeps; globBraceMax is glob's, which glob
	// gives the minimatch of each pattern it walks (braceExpandMax).
	minimatchBraceMax = 100_000
	globBraceMax      = 10_000

	braceMaxLength   = 4_000_000
	braceMaxDepth    = 1_000
	braceMaxRewrites = 1_000
)

// braceOpen and braceClose stand for brace-expansion's placeholders, which
// are '\0OPEN' and '\0CLOSE', String(Math.random()) and '\0': 1 to 24
// characters longer than these. Ramune refuses patterns with NUL
// characters, so none holds them.
const (
	braceOpen  = "\x00OPEN\x00"
	braceClose = "\x00CLOSE\x00"
	// The shortest and the longest String(Math.random()): "0", and
	// "0.00000" followed by 17 digits.
	braceRandomLo = 1
	braceRandomHi = 24
)

var (
	braceNumericSequence = regexp.MustCompile(`^-?\d+\.\.-?\d+(?:\.\.-?\d+)?$`)
	braceAlphaSequence   = regexp.MustCompile(`^[a-zA-Z]\.\.[a-zA-Z](?:\.\.-?\d+)?$`)
)

// braceExpand is minimatch's braceExpand, without duplicates as a
// Minimatch keeps it: the pattern itself when no '{' is followed by a '}'
// with no '{' or line terminator between them, else brace-expansion's
// expand with up to max results.
func braceExpand(pattern string, max int) ([]string, error) {
	if !hasBraceSet(pattern) {
		return []string{pattern}, nil
	}
	if strings.ContainsRune(pattern, 0) {
		return nil, errGlobSyntax
	}
	str := pattern
	// Bash keeps a leading {} as it is.
	if strings.HasPrefix(str, "{}") {
		str = braceOpen + braceClose + str[2:]
	}
	e := &braceExpander{max: max}
	out := e.expand(str, 0, true)
	if e.random {
		return nil, errBraceLength
	}
	seen := make(map[string]bool, len(out))
	globs := make([]string, 0, len(out))
	for _, s := range out {
		s = strings.ReplaceAll(strings.ReplaceAll(s, braceOpen, "{"), braceClose, "}")
		if !seen[s] {
			seen[s] = true
			globs = append(globs, s)
		}
	}
	return globs, nil
}

// hasBraceSet is /\{(?:(?!\{).)*\}/.test(s).
func hasBraceSet(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '{' {
			continue
		}
		for j := i + 1; j < len(s); j++ {
			if s[j] == '}' {
				return true
			}
			if s[j] == '{' || lineTerminatorAt(s, j) {
				break
			}
		}
	}
	return false
}

// lineTerminatorAt is whether s[i:] starts with a line terminator, which
// . does not match in a JavaScript regular expression.
func lineTerminatorAt(s string, i int) bool {
	return s[i] == '\n' || s[i] == '\r' || strings.HasPrefix(s[i:], " ") || strings.HasPrefix(s[i:], " ")
}

// braceLen is the JavaScript length of strings that may hold
// placeholders: lo with the shortest placeholders, hi with the longest.
type braceLen struct{ lo, hi int }

func (l braceLen) plus(m braceLen) braceLen {
	return braceLen{l.lo + m.lo, l.hi + m.hi}
}

func braceLength(s string) braceLen {
	n := utf16Len(s)
	p := strings.Count(s, braceOpen) + strings.Count(s, braceClose)
	return braceLen{n + p*braceRandomLo, n + p*braceRandomHi}
}

// braceExpander expands braces into up to max results; random records a
// length that the placeholders' length decides.
type braceExpander struct {
	max    int
	random bool
}

// over is whether brace-expansion finds a length past braceMaxLength.
// Every such test whose answer the placeholders' length does not decide
// is answered alike for every length, so brace-expansion then takes the
// same steps as Ramune.
func (e *braceExpander) over(l braceLen) bool {
	if l.lo <= braceMaxLength && l.hi > braceMaxLength {
		e.random = true
	}
	return l.lo > braceMaxLength
}

// combine is brace-expansion's combine: acc[a] + pre + values[v] for every
// combination, up to e.max results and braceMaxLength characters.
func (e *braceExpander) combine(acc []string, pre string, values []string, dropEmpties bool) []string {
	out := []string{}
	var length braceLen
	for _, a := range acc {
		for _, v := range values {
			if len(out) >= e.max {
				return out
			}
			s := a + pre + v
			if dropEmpties && s == "" {
				continue
			}
			l := length.plus(braceLength(s))
			if e.over(l) {
				return out
			}
			out = append(out, s)
			length = l
		}
	}
	return out
}

// expand is brace-expansion's expand_.
func (e *braceExpander) expand(str string, depth int, isTop bool) []string {
	// Past the depth, the rest stays as it is.
	if depth > braceMaxDepth {
		return []string{str}
	}
	acc := []string{""}
	rewrites := 0
	dropEmpties := false
	firstGroup := true
	for {
		pre, body, post, ok := balancedBraces(str)
		if !ok {
			return e.combine(acc, str, []string{""}, dropEmpties)
		}
		if strings.HasSuffix(pre, "$") {
			acc = e.combine(acc, pre+"{"+body+"}", []string{""}, dropEmpties && post == "")
			firstGroup = false
			if post == "" {
				break
			}
			str = post
			continue
		}
		isAlpha := braceAlphaSequence.MatchString(body)
		isSequence := isAlpha || braceNumericSequence.MatchString(body)
		if !isSequence && !strings.Contains(body, ",") {
			// {a},b}
			if rewrites < braceMaxRewrites && braceRewrites(post) {
				rewrites++
				str = pre + "{" + body + braceClose + post
				isTop = true
				continue
			}
			return e.combine(acc, pre+"{"+body+"}"+post, []string{""}, dropEmpties)
		}
		if firstGroup {
			dropEmpties = isTop && !isSequence
			firstGroup = false
		}
		var values []string
		if isSequence {
			values = e.sequence(body, isAlpha)
		} else {
			n := braceCommaParts(body)
			if len(n) == 1 {
				// x{{a,b}}y ==> x{a}y x{b}y
				sub := e.expand(n[0], depth+1, false)
				n = make([]string, len(sub))
				for i, s := range sub {
					n[i] = "{" + s + "}"
				}
				if len(n) == 1 {
					acc = e.combine(acc, pre+n[0], []string{""}, dropEmpties && post == "")
					if post == "" {
						break
					}
					str = post
					continue
				}
			}
			// The values that combine would drop count against no limit.
			dropsEmpties := dropEmpties && post == "" && pre == ""
			for _, a := range acc {
				if a != "" {
					dropsEmpties = false
					break
				}
			}
			values = []string{}
			var length braceLen
		parts:
			for _, part := range n {
				for _, v := range e.expand(part, depth+1, false) {
					if dropsEmpties && v == "" {
						continue
					}
					if len(values) >= e.max {
						break parts
					}
					l := length.plus(braceLength(v))
					if e.over(l) {
						break parts
					}
					values = append(values, v)
					length = l
				}
			}
		}
		acc = e.combine(acc, pre, values, dropEmpties && post == "")
		if post == "" {
			break
		}
		str = post
	}
	return acc
}

// braceRewrites is /,(?!,).*\}/.test(post).
func braceRewrites(post string) bool {
	for i := 0; i < len(post); i++ {
		if post[i] != ',' || (i+1 < len(post) && post[i+1] == ',') {
			continue
		}
		for j := i + 1; j < len(post) && !lineTerminatorAt(post, j); j++ {
			if post[j] == '}' {
				return true
			}
		}
	}
	return false
}

// sequence is brace-expansion's expandSequence of a body such as 1..5,
// 01..10..3 or a..e, in JavaScript's numbers.
func (e *braceExpander) sequence(body string, isAlpha bool) []string {
	n := strings.Split(body, "..")
	x, y := braceNumeric(n[0]), braceNumeric(n[1])
	width := max(len(n[0]), len(n[1]))
	incr := 1.0
	if len(n) == 3 {
		incr = math.Max(math.Abs(braceNumeric(n[2])), 1)
	}
	reverse := y < x
	if reverse {
		incr = -incr
	}
	pad := false
	for _, s := range n {
		// /^-?0\d/
		s = strings.TrimPrefix(s, "-")
		pad = pad || len(s) > 1 && s[0] == '0' && '0' <= s[1] && s[1] <= '9'
	}
	out := []string{}
	length := 0
	for i := x; (reverse && i >= y || !reverse && i <= y) && len(out) < e.max; i += incr {
		var c string
		if isAlpha {
			// i stays between two letters' codes.
			if c = string(rune(i)); c == `\` {
				c = ""
			}
		} else {
			// i is never NaN here: NaN ends the loop.
			switch {
			case math.IsInf(i, 1):
				c = "Infinity"
			case math.IsInf(i, -1):
				c = "-Infinity"
			default:
				c = jsNumberToString(i)
			}
			if need := width - len(c); pad && need > 0 {
				z := strings.Repeat("0", need)
				if i < 0 {
					c = "-" + z + c[1:]
				} else {
					c = z + c
				}
			}
		}
		if length+len(c) > braceMaxLength {
			break
		}
		out = append(out, c)
		length += len(c)
	}
	return out
}

// braceNumeric is brace-expansion's numeric: parseInt(s, 10) of a
// sequence's number, ±Infinity past a float64's range, or the code of its
// letter.
func braceNumeric(s string) float64 {
	if c := s[0]; c == '-' || '0' <= c && c <= '9' {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	return float64(s[0])
}

// braceCommaParts is brace-expansion's parseCommaParts: the body split at
// the commas outside nested brace sets.
func braceCommaParts(str string) []string {
	var parts []string
	carry := ""
	for {
		pre, body, post, ok := balancedBraces(str)
		if !ok {
			tail := strings.Split(str, ",")
			tail[0] = carry + tail[0]
			return append(parts, tail...)
		}
		p := strings.Split(pre, ",")
		p[0] = carry + p[0]
		p[len(p)-1] += "{" + body + "}"
		if post == "" {
			return append(parts, p...)
		}
		carry = p[len(p)-1]
		parts = append(parts, p[:len(p)-1]...)
		str = post
	}
}

// balancedBraces is balanced-match 4's balanced('{', '}', str).
func balancedBraces(str string) (pre, body, post string, ok bool) {
	indexFrom := func(c byte, from int) int {
		from = max(from, 0)
		if from > len(str) {
			return -1
		}
		if i := strings.IndexByte(str[from:], c); i >= 0 {
			return from + i
		}
		return -1
	}
	ai := indexFrom('{', 0)
	bi := indexFrom('}', ai+1)
	if ai < 0 || bi <= 0 {
		return "", "", "", false
	}
	var begs []int
	left, right := len(str), -1
	start, end := -1, -1
	for i := ai; i >= 0 && start < 0; {
		switch {
		case i == ai:
			begs = append(begs, i)
			ai = indexFrom('{', i+1)
		case len(begs) == 1:
			start, end = begs[0], bi
			begs = begs[:0]
		default:
			if n := len(begs); n > 0 {
				beg := begs[n-1]
				begs = begs[:n-1]
				if beg < left {
					left, right = beg, bi
				}
			}
			bi = indexFrom('}', i+1)
		}
		if ai < bi && ai >= 0 {
			i = ai
		} else {
			i = bi
		}
	}
	if start < 0 && len(begs) > 0 && right >= 0 {
		start, end = left, right
	}
	if start < 0 {
		return "", "", "", false
	}
	return str[:start], str[start+1 : end], str[end+1:], true
}

package registry

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// This file is brace-expansion 5.0.12, which minimatch 10 expands braces
// with, for patterns without backslashes, which Ramune refuses. Where
// brace-expansion would cut an expansion short (more than braceMax
// results, or nesting or rewriting past its limits), Ramune stops with an
// error instead.

// errBraceLimit is a pattern whose braces expand past the limits.
var errBraceLimit = errors.New("expands to too many patterns")

const (
	braceMax         = 10_000 // brace-expansion's is 100,000
	braceMaxLength   = 4_000_000
	braceMaxDepth    = 1_000
	braceMaxRewrites = 1_000
)

// The placeholders of braces that do not expand: brace-expansion's are
// random, and Ramune refuses patterns with NUL characters.
const (
	braceOpen  = "\x00OPEN\x00"
	braceClose = "\x00CLOSE\x00"
)

var (
	braceNumericSequence = regexp.MustCompile(`^-?\d+\.\.-?\d+(?:\.\.-?\d+)?$`)
	braceAlphaSequence   = regexp.MustCompile(`^[a-zA-Z]\.\.[a-zA-Z](?:\.\.-?\d+)?$`)
)

// braceExpand is minimatch's braceExpand: the pattern itself when no
// '{' is followed by a '}' with no '{' or line terminator between them,
// else brace-expansion's expand, without duplicates.
func braceExpand(pattern string) ([]string, error) {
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
	e := &braceExpander{}
	out := e.expand(str, 0, true)
	if e.cut {
		return nil, errBraceLimit
	}
	seen := map[string]bool{}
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

// braceExpander expands braces; cut records that a limit cut an expansion
// short.
type braceExpander struct {
	cut bool
}

// combine is brace-expansion's combine: acc[a] + pre + values[v] for every
// combination.
func (e *braceExpander) combine(acc []string, pre string, values []string, dropEmpties bool) []string {
	out := []string{}
	length := 0
	for _, a := range acc {
		for _, v := range values {
			if len(out) >= braceMax {
				e.cut = true
				return out
			}
			s := a + pre + v
			if dropEmpties && s == "" {
				continue
			}
			if length+len(s) > braceMaxLength {
				e.cut = true
				return out
			}
			out = append(out, s)
			length += len(s)
		}
	}
	return out
}

// expand is brace-expansion's expand_.
func (e *braceExpander) expand(str string, depth int, isTop bool) []string {
	if depth > braceMaxDepth {
		e.cut = true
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
			if braceRewrites(post) {
				if rewrites >= braceMaxRewrites {
					e.cut = true
				} else {
					rewrites++
					str = pre + "{" + body + braceClose + post
					isTop = true
					continue
				}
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
			dropsEmpties := dropEmpties && post == "" && pre == ""
			for _, a := range acc {
				if a != "" {
					dropsEmpties = false
					break
				}
			}
			values = []string{}
			length := 0
		parts:
			for _, part := range n {
				for _, v := range e.expand(part, depth+1, false) {
					if dropsEmpties && v == "" {
						continue
					}
					if len(values) >= braceMax || length+len(v) > braceMaxLength {
						e.cut = true
						break parts
					}
					values = append(values, v)
					length += len(v)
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
// 01..10..3 or a..e.
func (e *braceExpander) sequence(body string, isAlpha bool) []string {
	n := strings.Split(body, "..")
	numeric := func(s string) (int, bool) {
		if isAlpha && s[0] != '-' && (s[0] < '0' || s[0] > '9') {
			return int(s[0]), true
		}
		// Integers past 2^53 lose precision in JavaScript.
		v, err := strconv.Atoi(s)
		return v, err == nil && -1<<53 < v && v < 1<<53
	}
	x, okx := numeric(n[0])
	y, oky := numeric(n[1])
	incr := 1
	if len(n) == 3 {
		v, ok := numeric(n[2])
		if !ok {
			e.cut = true
			return nil
		}
		incr = max(v, -v, 1)
	}
	if !okx || !oky {
		e.cut = true
		return nil
	}
	width := max(len(n[0]), len(n[1]))
	reverse := y < x
	if reverse {
		incr = -incr
	}
	pad := false
	for _, s := range n {
		// /^-?0\d/
		s = strings.TrimPrefix(s, "-")
		if len(s) >= 2 && s[0] == '0' && s[1] >= '0' && s[1] <= '9' {
			pad = true
		}
	}
	out := []string{}
	length := 0
	for i := x; (!reverse && i <= y) || (reverse && i >= y); i += incr {
		if len(out) >= braceMax {
			e.cut = true
			break
		}
		var c string
		if isAlpha {
			c = string(rune(i))
			if c == `\` {
				c = ""
			}
		} else {
			c = strconv.Itoa(i)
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
			e.cut = true
			break
		}
		out = append(out, c)
		length += len(c)
	}
	return out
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

package registry

// A translation of node-semver 7.8.6, the copy npm 11.21.3 bundles
// (classes/semver.js, classes/range.js, classes/comparator.js,
// internal/re.js, internal/identifiers.js and ranges/subset.js): versions,
// ranges and their desugaring (hyphen ranges, X-ranges, tildes, carets,
// stars), Range.test with its prerelease rule, and subset. The regular
// expressions are node-semver's sources; Go's RE2 needs no protection from
// catastrophic backtracking, so they are the plain ones rather than
// node-semver's length-bounded copies, which match the same text once a
// range's whitespace is collapsed (Range does that first). JavaScript's
// \s is spelled out (jsSpace) because Go's \s is ASCII only.

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	semverMaxLength = 256
	maxSafeInteger  = 1<<53 - 1
)

// jsSpace is the set of code points JavaScript's \s matches.
const jsSpace = `\t\n\x0B\f\r \x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}\x{FEFF}`

// semverOptions are node-semver's loose and includePrerelease options.
type semverOptions struct {
	loose             bool
	includePrerelease bool
}

var (
	semverLoose = semverOptions{loose: true}
	semverPre   = semverOptions{includePrerelease: true}
)

type semverRegexps struct {
	full, loose                   *regexp.Regexp
	xrange, xrangeLoose           *regexp.Regexp
	tilde, tildeLoose, tildeTrim  *regexp.Regexp
	caret, caretLoose, caretTrim  *regexp.Regexp
	comparator, comparatorLoose   *regexp.Regexp
	comparatorTrim                *regexp.Regexp
	hyphenRange, hyphenRangeLoose *regexp.Regexp
	star, gte0, gte0Pre, build    *regexp.Regexp
	buildStrip, spaces, numeric   *regexp.Regexp
}

var semverRe = func() *semverRegexps {
	s := `[` + jsSpace + `]`
	numericIdentifier := `0|[1-9]\d*`
	numericIdentifierLoose := `\d+`
	letterDashNumber := `[a-zA-Z0-9-]`
	nonNumericIdentifier := `\d*[a-zA-Z-]` + letterDashNumber + `*`
	mainVersion := `(` + numericIdentifier + `)\.(` + numericIdentifier + `)\.(` + numericIdentifier + `)`
	mainVersionLoose := `(` + numericIdentifierLoose + `)\.(` + numericIdentifierLoose + `)\.(` + numericIdentifierLoose + `)`
	prereleaseIdentifier := `(?:` + nonNumericIdentifier + `|` + numericIdentifier + `)`
	prereleaseIdentifierLoose := `(?:` + nonNumericIdentifier + `|` + numericIdentifierLoose + `)`
	prerelease := `(?:-(` + prereleaseIdentifier + `(?:\.` + prereleaseIdentifier + `)*))`
	prereleaseLoose := `(?:-?(` + prereleaseIdentifierLoose + `(?:\.` + prereleaseIdentifierLoose + `)*))`
	buildIdentifier := letterDashNumber + `+`
	build := `(?:\+(` + buildIdentifier + `(?:\.` + buildIdentifier + `)*))`
	fullPlain := `v?` + mainVersion + prerelease + `?` + build + `?`
	loosePlain := `[v=` + jsSpace + `]*` + mainVersionLoose + prereleaseLoose + `?` + build + `?`
	gtlt := `((?:<|>)?=?)`
	xrangeIdentifierLoose := numericIdentifierLoose + `|x|X|\*`
	xrangeIdentifier := numericIdentifier + `|x|X|\*`
	xrangePlain := `[v=` + jsSpace + `]*(` + xrangeIdentifier + `)` +
		`(?:\.(` + xrangeIdentifier + `)` +
		`(?:\.(` + xrangeIdentifier + `)` +
		`(?:` + prerelease + `)?` + build + `?` +
		`)?)?`
	xrangePlainLoose := `[v=` + jsSpace + `]*(` + xrangeIdentifierLoose + `)` +
		`(?:\.(` + xrangeIdentifierLoose + `)` +
		`(?:\.(` + xrangeIdentifierLoose + `)` +
		`(?:` + prereleaseLoose + `)?` + build + `?` +
		`)?)?`
	loneTilde := `(?:~>?)`
	loneCaret := `(?:\^)`
	return &semverRegexps{
		full:             regexp.MustCompile(`^` + fullPlain + `$`),
		loose:            regexp.MustCompile(`^` + loosePlain + `$`),
		xrange:           regexp.MustCompile(`^` + gtlt + s + `*` + xrangePlain + `$`),
		xrangeLoose:      regexp.MustCompile(`^` + gtlt + s + `*` + xrangePlainLoose + `$`),
		tilde:            regexp.MustCompile(`^` + loneTilde + xrangePlain + `$`),
		tildeLoose:       regexp.MustCompile(`^` + loneTilde + xrangePlainLoose + `$`),
		tildeTrim:        regexp.MustCompile(`(` + s + `*)` + loneTilde + s + `+`),
		caret:            regexp.MustCompile(`^` + loneCaret + xrangePlain + `$`),
		caretLoose:       regexp.MustCompile(`^` + loneCaret + xrangePlainLoose + `$`),
		caretTrim:        regexp.MustCompile(`(` + s + `*)` + loneCaret + s + `+`),
		comparator:       regexp.MustCompile(`^` + gtlt + s + `*(` + fullPlain + `)$|^$`),
		comparatorLoose:  regexp.MustCompile(`^` + gtlt + s + `*(` + loosePlain + `)$|^$`),
		comparatorTrim:   regexp.MustCompile(`(` + s + `*)` + gtlt + s + `*(` + loosePlain + `|` + xrangePlain + `)`),
		hyphenRange:      regexp.MustCompile(`^` + s + `*(` + xrangePlain + `)` + s + `+-` + s + `+(` + xrangePlain + `)` + s + `*$`),
		hyphenRangeLoose: regexp.MustCompile(`^` + s + `*(` + xrangePlainLoose + `)` + s + `+-` + s + `+(` + xrangePlainLoose + `)` + s + `*$`),
		star:             regexp.MustCompile(`(<|>)?=?` + s + `*\*`),
		gte0:             regexp.MustCompile(`^` + s + `*>=` + s + `*0\.0\.0` + s + `*$`),
		gte0Pre:          regexp.MustCompile(`^` + s + `*>=` + s + `*0\.0\.0-0` + s + `*$`),
		build:            regexp.MustCompile(build),
		buildStrip:       regexp.MustCompile(build),
		spaces:           regexp.MustCompile(s + `+`),
		numeric:          regexp.MustCompile(`^[0-9]+$`),
	}
}()

// jsTrim is String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, isJSSpace)
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// splitJSSpace is s.split(/\s+/).
func splitJSSpace(s string) []string {
	return semverRe.spaces.Split(s, -1)
}

// prereleaseID is one identifier of a prerelease or build: a number when
// it is all digits and below Number.MAX_SAFE_INTEGER, as node-semver
// converts it, otherwise the string.
type prereleaseID struct {
	str   string
	num   uint64
	isNum bool
}

func (id prereleaseID) String() string {
	if id.isNum {
		return strconv.FormatUint(id.num, 10)
	}
	return id.str
}

func parsePrereleaseID(s string) prereleaseID {
	if semverRe.numeric.MatchString(s) {
		if n, err := strconv.ParseUint(s, 10, 64); err == nil && n < maxSafeInteger {
			return prereleaseID{num: n, isNum: true}
		}
	}
	return prereleaseID{str: s}
}

// jsNumber is +s for an identifier: its numeric value when it is all
// digits.
func (id prereleaseID) jsNumber() (float64, bool) {
	if id.isNum {
		return float64(id.num), true
	}
	if semverRe.numeric.MatchString(id.str) {
		f, _ := strconv.ParseFloat(id.str, 64)
		return f, true
	}
	return 0, false
}

// compareIdentifiers is internal/identifiers.js's.
func compareIdentifiers(a, b prereleaseID) int {
	an, aNum := a.jsNumber()
	bn, bNum := b.jsNumber()
	if aNum && bNum {
		switch {
		case an == bn:
			return 0
		case an < bn:
			return -1
		}
		return 1
	}
	switch {
	case aNum && !bNum:
		return -1
	case bNum && !aNum:
		return 1
	case a.str == b.str:
		return 0
	case a.str < b.str:
		return -1
	}
	return 1
}

// strictEqual is a === b of two identifiers.
func (id prereleaseID) strictEqual(o prereleaseID) bool {
	if id.isNum != o.isNum {
		return false
	}
	if id.isNum {
		return id.num == o.num
	}
	return id.str == o.str
}

// semVer is a parsed version (classes/semver.js).
type semVer struct {
	major, minor, patch uint64
	prerelease          []prereleaseID
	build               []string
	version             string // the formatted version, without build
}

func parseVersion(version string, loose bool) (*semVer, error) {
	if len(version) > semverMaxLength {
		return nil, fmt.Errorf("version is longer than %d characters", semverMaxLength)
	}
	re := semverRe.full
	if loose {
		re = semverRe.loose
	}
	m := re.FindStringSubmatch(jsTrim(version))
	if m == nil {
		return nil, fmt.Errorf("Invalid Version: %s", version)
	}
	v := &semVer{}
	for i, p := range []*uint64{&v.major, &v.minor, &v.patch} {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil || n > maxSafeInteger {
			return nil, fmt.Errorf("Invalid %s version", [...]string{"major", "minor", "patch"}[i])
		}
		*p = n
	}
	if m[4] != "" {
		for _, id := range strings.Split(m[4], ".") {
			v.prerelease = append(v.prerelease, parsePrereleaseID(id))
		}
	}
	if m[5] != "" {
		v.build = strings.Split(m[5], ".")
	}
	v.format()
	return v, nil
}

func (v *semVer) format() {
	var b strings.Builder
	b.WriteString(strconv.FormatUint(v.major, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.minor, 10))
	b.WriteByte('.')
	b.WriteString(strconv.FormatUint(v.patch, 10))
	for i, id := range v.prerelease {
		if i == 0 {
			b.WriteByte('-')
		} else {
			b.WriteByte('.')
		}
		b.WriteString(id.String())
	}
	v.version = b.String()
}

func (v *semVer) String() string { return v.version }

func (v *semVer) compareMain(o *semVer) int {
	for _, p := range [][2]uint64{{v.major, o.major}, {v.minor, o.minor}, {v.patch, o.patch}} {
		if p[0] < p[1] {
			return -1
		}
		if p[0] > p[1] {
			return 1
		}
	}
	return 0
}

func (v *semVer) comparePre(o *semVer) int {
	switch {
	case len(v.prerelease) > 0 && len(o.prerelease) == 0:
		return -1
	case len(v.prerelease) == 0 && len(o.prerelease) > 0:
		return 1
	case len(v.prerelease) == 0 && len(o.prerelease) == 0:
		return 0
	}
	for i := 0; ; i++ {
		switch {
		case i >= len(v.prerelease) && i >= len(o.prerelease):
			return 0
		case i >= len(o.prerelease):
			return 1
		case i >= len(v.prerelease):
			return -1
		case v.prerelease[i].strictEqual(o.prerelease[i]):
			continue
		}
		return compareIdentifiers(v.prerelease[i], o.prerelease[i])
	}
}

// compareVersions is SemVer.prototype.compare.
func compareVersions(a, b *semVer) int {
	if a.version == b.version {
		return 0
	}
	if c := a.compareMain(b); c != 0 {
		return c
	}
	return a.comparePre(b)
}

// comparator is classes/comparator.js's; a nil semver is ANY.
type comparator struct {
	operator string
	semver   *semVer
	value    string
}

func parseComparator(comp string, opts semverOptions) (*comparator, error) {
	comp = strings.Join(splitJSSpace(jsTrim(comp)), " ")
	re := semverRe.comparator
	if opts.loose {
		re = semverRe.comparatorLoose
	}
	m := re.FindStringSubmatchIndex(comp)
	if m == nil {
		return nil, fmt.Errorf("Invalid comparator: %s", comp)
	}
	c := &comparator{}
	if m[2] >= 0 {
		c.operator = comp[m[2]:m[3]]
	}
	if c.operator == "=" {
		c.operator = ""
	}
	if m[4] >= 0 && m[5] > m[4] {
		v, err := parseVersion(comp[m[4]:m[5]], opts.loose)
		if err != nil {
			return nil, err
		}
		c.semver = v
		c.value = c.operator + v.version
	}
	return c, nil
}

func (c *comparator) String() string { return c.value }

func (c *comparator) test(v *semVer) bool {
	if c.semver == nil {
		return true
	}
	return cmpVersions(v, c.operator, c.semver)
}

func cmpVersions(a *semVer, op string, b *semVer) bool {
	c := compareVersions(a, b)
	switch op {
	case "", "=", "==":
		return c == 0
	case "!=":
		return c != 0
	case ">":
		return c > 0
	case ">=":
		return c >= 0
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	}
	return false
}

func (c *comparator) isNullSet() bool { return c.value == "<0.0.0-0" }
func (c *comparator) isAny() bool     { return c.value == "" }

// semRange is classes/range.js's Range: a union of comparator sets.
type semRange struct {
	set  [][]*comparator
	opts semverOptions
}

type rangeKey struct {
	opts  semverOptions
	value string
}

var rangeCache sync.Map // rangeKey -> *semRange or error

func parseRange(rng string, opts semverOptions) (*semRange, error) {
	key := rangeKey{opts, rng}
	if cached, ok := rangeCache.Load(key); ok {
		if err, isErr := cached.(error); isErr {
			return nil, err
		}
		return cached.(*semRange), nil
	}
	r, err := newRange(rng, opts)
	if err != nil {
		rangeCache.Store(key, err)
		return nil, err
	}
	rangeCache.Store(key, r)
	return r, nil
}

func newRange(rng string, opts semverOptions) (*semRange, error) {
	raw := strings.Join(splitJSSpace(jsTrim(rng)), " ")
	r := &semRange{opts: opts}
	for _, part := range strings.Split(raw, "||") {
		comps, err := parseRangePart(jsTrim(part), opts)
		if err != nil {
			return nil, err
		}
		if len(comps) > 0 {
			r.set = append(r.set, comps)
		}
	}
	if len(r.set) == 0 {
		return nil, fmt.Errorf("Invalid SemVer Range: %s", raw)
	}
	if len(r.set) > 1 {
		first := r.set[0]
		var kept [][]*comparator
		for _, c := range r.set {
			if !c[0].isNullSet() {
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			kept = [][]*comparator{first}
		} else if len(kept) > 1 {
			for _, c := range kept {
				if len(c) == 1 && c[0].isAny() {
					kept = [][]*comparator{c}
					break
				}
			}
		}
		r.set = kept
	}
	return r, nil
}

// replaceFirst is String.prototype.replace with a non-global regexp and a
// replacement function, which receives "" for a group that did not take
// part (node-semver's isX treats undefined and "" alike).
func replaceFirst(s string, re *regexp.Regexp, fn func(groups []string) string) string {
	m := re.FindStringSubmatchIndex(s)
	if m == nil {
		return s
	}
	groups := make([]string, len(m)/2)
	for i := range groups {
		if m[2*i] >= 0 {
			groups[i] = s[m[2*i]:m[2*i+1]]
		}
	}
	return s[:m[0]] + fn(groups) + s[m[1]:]
}

func parseRangePart(rng string, opts semverOptions) ([]*comparator, error) {
	rng = semverRe.buildStrip.ReplaceAllString(rng, "")
	hr := semverRe.hyphenRange
	if opts.loose {
		hr = semverRe.hyphenRangeLoose
	}
	rng = replaceFirst(rng, hr, func(g []string) string { return hyphenReplace(g, opts.includePrerelease) })
	rng = semverRe.comparatorTrim.ReplaceAllString(rng, "${1}${2}${3}")
	rng = semverRe.tildeTrim.ReplaceAllString(rng, "${1}~")
	rng = semverRe.caretTrim.ReplaceAllString(rng, "${1}^")

	var parsed []string
	for _, comp := range strings.Split(rng, " ") {
		parsed = append(parsed, parseComparatorString(comp, opts))
	}
	var list []string
	for _, comp := range splitJSSpace(strings.Join(parsed, " ")) {
		list = append(list, replaceGTE0(comp, opts))
	}
	if opts.loose {
		kept := list[:0]
		for _, comp := range list {
			if semverRe.comparatorLoose.MatchString(comp) {
				kept = append(kept, comp)
			}
		}
		list = kept
	}

	var order []string
	byValue := map[string]*comparator{}
	for _, comp := range list {
		c, err := parseComparator(comp, opts)
		if err != nil {
			return nil, err
		}
		if c.isNullSet() {
			return []*comparator{c}, nil
		}
		if _, seen := byValue[c.value]; !seen {
			order = append(order, c.value)
		}
		byValue[c.value] = c
	}
	if len(order) > 1 {
		if _, ok := byValue[""]; ok {
			delete(byValue, "")
		}
	}
	result := make([]*comparator, 0, len(order))
	for _, v := range order {
		if c, ok := byValue[v]; ok {
			result = append(result, c)
		}
	}
	return result, nil
}

func parseComparatorString(comp string, opts semverOptions) string {
	comp = replaceFirst(comp, semverRe.build, func([]string) string { return "" })
	comp = mapSpaceSeparated(jsTrim(comp), func(c string) string { return replaceCaret(c, opts) })
	comp = mapSpaceSeparated(jsTrim(comp), func(c string) string { return replaceTilde(c, opts) })
	comp = mapSpaceSeparated(comp, func(c string) string { return replaceXRange(c, opts) })
	return replaceFirst(jsTrim(comp), semverRe.star, func([]string) string { return "" })
}

func mapSpaceSeparated(s string, fn func(string) string) string {
	parts := splitJSSpace(s)
	for i, p := range parts {
		parts[i] = fn(p)
	}
	return strings.Join(parts, " ")
}

func isX(id string) bool {
	return id == "" || strings.ToLower(id) == "x" || id == "*"
}

// plusOne is +id + 1 of a numeric version component.
func plusOne(id string) string {
	n, err := strconv.ParseFloat(id, 64)
	if err != nil {
		return "NaN"
	}
	return formatJSNumber(n + 1)
}

func formatJSNumber(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func replaceTilde(comp string, opts semverOptions) string {
	re := semverRe.tilde
	if opts.loose {
		re = semverRe.tildeLoose
	}
	z := ""
	if opts.includePrerelease {
		z = "-0"
	}
	return replaceFirst(comp, re, func(g []string) string {
		M, m, p, pr := g[1], g[2], g[3], g[4]
		switch {
		case isX(M):
			return ""
		case isX(m):
			return ">=" + M + ".0.0" + z + " <" + plusOne(M) + ".0.0-0"
		case isX(p):
			return ">=" + M + "." + m + ".0" + z + " <" + M + "." + plusOne(m) + ".0-0"
		case pr != "":
			return ">=" + M + "." + m + "." + p + "-" + pr + " <" + M + "." + plusOne(m) + ".0-0"
		}
		return ">=" + M + "." + m + "." + p + " <" + M + "." + plusOne(m) + ".0-0"
	})
}

func replaceCaret(comp string, opts semverOptions) string {
	re := semverRe.caret
	if opts.loose {
		re = semverRe.caretLoose
	}
	z := ""
	if opts.includePrerelease {
		z = "-0"
	}
	return replaceFirst(comp, re, func(g []string) string {
		M, m, p, pr := g[1], g[2], g[3], g[4]
		switch {
		case isX(M):
			return ""
		case isX(m):
			return ">=" + M + ".0.0" + z + " <" + plusOne(M) + ".0.0-0"
		case isX(p):
			if M == "0" {
				return ">=" + M + "." + m + ".0" + z + " <" + M + "." + plusOne(m) + ".0-0"
			}
			return ">=" + M + "." + m + ".0" + z + " <" + plusOne(M) + ".0.0-0"
		case pr != "":
			if M == "0" {
				if m == "0" {
					return ">=" + M + "." + m + "." + p + "-" + pr + " <" + M + "." + m + "." + plusOne(p) + "-0"
				}
				return ">=" + M + "." + m + "." + p + "-" + pr + " <" + M + "." + plusOne(m) + ".0-0"
			}
			return ">=" + M + "." + m + "." + p + "-" + pr + " <" + plusOne(M) + ".0.0-0"
		}
		if M == "0" {
			if m == "0" {
				return ">=" + M + "." + m + "." + p + " <" + M + "." + m + "." + plusOne(p) + "-0"
			}
			return ">=" + M + "." + m + "." + p + " <" + M + "." + plusOne(m) + ".0-0"
		}
		return ">=" + M + "." + m + "." + p + " <" + plusOne(M) + ".0.0-0"
	})
}

func replaceXRange(comp string, opts semverOptions) string {
	comp = jsTrim(comp)
	re := semverRe.xrange
	if opts.loose {
		re = semverRe.xrangeLoose
	}
	return replaceFirst(comp, re, func(g []string) string {
		ret, gtlt, M, m, p := g[0], g[1], g[2], g[3], g[4]
		if (isX(M) && !isX(m)) || (isX(m) && p != "" && !isX(p)) {
			return comp
		}
		xM := isX(M)
		xm := xM || isX(m)
		xp := xm || isX(p)
		anyX := xp
		if gtlt == "=" && anyX {
			gtlt = ""
		}
		pr := ""
		if opts.includePrerelease {
			pr = "-0"
		}
		switch {
		case xM:
			if gtlt == ">" || gtlt == "<" {
				return "<0.0.0-0"
			}
			return "*"
		case gtlt != "" && anyX:
			if xm {
				m = "0"
			}
			p = "0"
			switch gtlt {
			case ">":
				gtlt = ">="
				if xm {
					M = plusOne(M)
					m = "0"
					p = "0"
				} else {
					m = plusOne(m)
					p = "0"
				}
			case "<=":
				gtlt = "<"
				if xm {
					M = plusOne(M)
				} else {
					m = plusOne(m)
				}
			}
			if gtlt == "<" {
				pr = "-0"
			}
			return gtlt + M + "." + m + "." + p + pr
		case xm:
			return ">=" + M + ".0.0" + pr + " <" + plusOne(M) + ".0.0-0"
		case xp:
			return ">=" + M + "." + m + ".0" + pr + " <" + M + "." + plusOne(m) + ".0-0"
		}
		return ret
	})
}

func replaceGTE0(comp string, opts semverOptions) string {
	re := semverRe.gte0
	if opts.includePrerelease {
		re = semverRe.gte0Pre
	}
	return replaceFirst(jsTrim(comp), re, func([]string) string { return "" })
}

func hyphenReplace(g []string, incPr bool) string {
	from, fM, fm, fp, fpr := g[1], g[2], g[3], g[4], g[5]
	to, tM, tm, tp, tpr := g[7], g[8], g[9], g[10], g[11]
	pre := ""
	if incPr {
		pre = "-0"
	}
	switch {
	case isX(fM):
		from = ""
	case isX(fm):
		from = ">=" + fM + ".0.0" + pre
	case isX(fp):
		from = ">=" + fM + "." + fm + ".0" + pre
	case fpr != "":
		from = ">=" + from
	default:
		from = ">=" + from + pre
	}
	switch {
	case isX(tM):
		to = ""
	case isX(tm):
		to = "<" + plusOne(tM) + ".0.0-0"
	case isX(tp):
		to = "<" + tM + "." + plusOne(tm) + ".0-0"
	case tpr != "":
		to = "<=" + tM + "." + tm + "." + tp + "-" + tpr
	case incPr:
		to = "<" + tM + "." + tm + "." + plusOne(tp) + "-0"
	default:
		to = "<=" + to
	}
	return jsTrim(from + " " + to)
}

// test is Range.prototype.test.
func (r *semRange) test(v *semVer) bool {
	if v == nil {
		return false
	}
	for _, set := range r.set {
		if testSet(set, v, r.opts) {
			return true
		}
	}
	return false
}

func testSet(set []*comparator, v *semVer, opts semverOptions) bool {
	for _, c := range set {
		if !c.test(v) {
			return false
		}
	}
	if len(v.prerelease) > 0 && !opts.includePrerelease {
		// A prerelease satisfies the set only when a comparator names a
		// prerelease of the same major.minor.patch.
		for _, c := range set {
			if c.semver == nil {
				continue
			}
			if len(c.semver.prerelease) > 0 && c.semver.major == v.major && c.semver.minor == v.minor && c.semver.patch == v.patch {
				return true
			}
		}
		return false
	}
	return true
}

// satisfies is semver.satisfies: false where the range or the version is
// invalid.
func satisfies(version, rng string, opts semverOptions) bool {
	r, err := parseRange(rng, opts)
	if err != nil {
		return false
	}
	v, err := parseVersion(version, opts.loose)
	if err != nil {
		return false
	}
	return r.test(v)
}

// validVersion is semver.valid: the formatted version, or false.
func validVersion(version string, loose bool) (string, bool) {
	v, err := parseVersion(version, loose)
	if err != nil {
		return "", false
	}
	return v.version, true
}

// validRange is semver.validRange != null.
func validRange(rng string, loose bool) bool {
	_, err := parseRange(rng, semverOptions{loose: loose})
	return err == nil
}

// cleanVersion is semver.clean.
func cleanVersion(version string, loose bool) (string, bool) {
	s := strings.TrimLeft(jsTrim(version), "=v")
	return validVersion(s, loose)
}

// intersectsRange is semver.intersects(r1, r2) (Range#intersects): some
// comparator set of each range, both satisfiable, has every comparator of
// the one intersect every comparator of the other. The error is the one
// node-semver throws for an invalid range.
func intersectsRange(r1, r2 string, opts semverOptions) (bool, error) {
	a, err := parseRange(r1, opts)
	if err != nil {
		return false, err
	}
	b, err := parseRange(r2, opts)
	if err != nil {
		return false, err
	}
	for _, as := range a.set {
		if !isSatisfiable(as, opts) {
			continue
		}
		for _, bs := range b.set {
			if isSatisfiable(bs, opts) && setsIntersect(as, bs, opts) {
				return true, nil
			}
		}
	}
	return false, nil
}

func setsIntersect(as, bs []*comparator, opts semverOptions) bool {
	for _, x := range as {
		for _, y := range bs {
			if !x.intersects(y, opts) {
				return false
			}
		}
	}
	return true
}

// isSatisfiable is classes/range.js's: each comparator of the set
// intersects those before it.
func isSatisfiable(comps []*comparator, opts semverOptions) bool {
	remaining := append([]*comparator(nil), comps...)
	if len(remaining) == 0 {
		return true
	}
	test := remaining[len(remaining)-1]
	remaining = remaining[:len(remaining)-1]
	for len(remaining) > 0 {
		for _, other := range remaining {
			if !test.intersects(other, opts) {
				return false
			}
		}
		test = remaining[len(remaining)-1]
		remaining = remaining[:len(remaining)-1]
	}
	return true
}

// intersects is Comparator#intersects.
func (c *comparator) intersects(o *comparator, opts semverOptions) bool {
	if c.operator == "" {
		if c.value == "" {
			return true
		}
		r, err := parseRange(o.value, opts)
		if err != nil {
			return false
		}
		v, err := parseVersion(c.value, opts.loose)
		if err != nil {
			return false
		}
		return r.test(v)
	}
	if o.operator == "" {
		if o.value == "" {
			return true
		}
		r, err := parseRange(c.value, opts)
		if err != nil {
			return false
		}
		return r.test(o.semver)
	}
	if c.semver == nil || o.semver == nil {
		// An operator with no version: range parsing never makes one.
		return false
	}
	// Nothing can be lower than these.
	if opts.includePrerelease && (c.value == "<0.0.0-0" || o.value == "<0.0.0-0") {
		return false
	}
	if !opts.includePrerelease && (strings.HasPrefix(c.value, "<0.0.0") || strings.HasPrefix(o.value, "<0.0.0")) {
		return false
	}
	// The same direction.
	if strings.HasPrefix(c.operator, ">") && strings.HasPrefix(o.operator, ">") {
		return true
	}
	if strings.HasPrefix(c.operator, "<") && strings.HasPrefix(o.operator, "<") {
		return true
	}
	// The same version, both sides inclusive.
	if c.semver.version == o.semver.version && strings.Contains(c.operator, "=") && strings.Contains(o.operator, "=") {
		return true
	}
	// Opposite directions that overlap.
	cmp := compareVersions(c.semver, o.semver)
	if cmp < 0 && strings.HasPrefix(c.operator, ">") && strings.HasPrefix(o.operator, "<") {
		return true
	}
	if cmp > 0 && strings.HasPrefix(c.operator, "<") && strings.HasPrefix(o.operator, ">") {
		return true
	}
	return false
}

// subsetRange is semver.subset(sub, dom): every version sub allows, dom
// allows too.
func subsetRange(sub, dom string, opts semverOptions) bool {
	if sub == dom {
		return true
	}
	subR, err := parseRange(sub, opts)
	if err != nil {
		return false
	}
	domR, err := parseRange(dom, opts)
	if err != nil {
		return false
	}
	sawNonNull := false
outer:
	for _, simpleSub := range subR.set {
		for _, simpleDom := range domR.set {
			isSub, nonNull := simpleSubset(simpleSub, simpleDom, opts)
			sawNonNull = sawNonNull || nonNull
			if isSub {
				continue outer
			}
		}
		if sawNonNull {
			return false
		}
	}
	return true
}

var (
	minimumVersionWithPreRelease = mustComparator(">=0.0.0-0")
	minimumVersion               = mustComparator(">=0.0.0")
)

func mustComparator(s string) []*comparator {
	c, err := parseComparator(s, semverOptions{})
	if err != nil {
		panic(err)
	}
	return []*comparator{c}
}

// simpleSubset returns subset.js's simpleSubset as (result, result !==
// null): true, false, or null (the sets cannot both be satisfied).
func simpleSubset(sub, dom []*comparator, opts semverOptions) (bool, bool) {
	if len(sub) == 1 && sub[0].semver == nil {
		if len(dom) == 1 && dom[0].semver == nil {
			return true, true
		} else if opts.includePrerelease {
			sub = minimumVersionWithPreRelease
		} else {
			sub = minimumVersion
		}
	}
	if len(dom) == 1 && dom[0].semver == nil {
		if opts.includePrerelease {
			return true, true
		}
		dom = minimumVersion
	}

	var eqSet []*semVer
	var gt, lt *comparator
	for _, c := range sub {
		switch c.operator {
		case ">", ">=":
			gt = higherGT(gt, c)
		case "<", "<=":
			lt = lowerLT(lt, c)
		default:
			dup := false
			for _, e := range eqSet {
				if e == c.semver {
					dup = true
				}
			}
			if !dup {
				eqSet = append(eqSet, c.semver)
			}
		}
	}
	if len(eqSet) > 1 {
		return false, false
	}
	gtltComp, haveComp := 0, false
	if gt != nil && lt != nil {
		gtltComp, haveComp = compareVersions(gt.semver, lt.semver), true
		if gtltComp > 0 {
			return false, false
		} else if gtltComp == 0 && (gt.operator != ">=" || lt.operator != "<=") {
			return false, false
		}
	}
	notEqual := !haveComp || gtltComp != 0

	for _, eq := range eqSet {
		if gt != nil && !satisfies(eq.version, gt.String(), opts) {
			return false, false
		}
		if lt != nil && !satisfies(eq.version, lt.String(), opts) {
			return false, false
		}
		for _, c := range dom {
			if !satisfies(eq.version, c.String(), opts) {
				return false, true
			}
		}
		return true, true
	}

	var hasDomLT, hasDomGT bool
	var needDomLTPre, needDomGTPre *semVer
	if lt != nil && !opts.includePrerelease && len(lt.semver.prerelease) > 0 {
		needDomLTPre = lt.semver
	}
	if gt != nil && !opts.includePrerelease && len(gt.semver.prerelease) > 0 {
		needDomGTPre = gt.semver
	}
	if needDomLTPre != nil && len(needDomLTPre.prerelease) == 1 && lt.operator == "<" &&
		needDomLTPre.prerelease[0].isNum && needDomLTPre.prerelease[0].num == 0 {
		needDomLTPre = nil
	}

	for _, c := range dom {
		hasDomGT = hasDomGT || c.operator == ">" || c.operator == ">="
		hasDomLT = hasDomLT || c.operator == "<" || c.operator == "<="
		if gt != nil {
			if needDomGTPre != nil && c.semver != nil && len(c.semver.prerelease) > 0 &&
				c.semver.major == needDomGTPre.major && c.semver.minor == needDomGTPre.minor && c.semver.patch == needDomGTPre.patch {
				needDomGTPre = nil
			}
			if c.operator == ">" || c.operator == ">=" {
				higher := higherGT(gt, c)
				if higher == c && higher != gt {
					return false, true
				}
			} else if gt.operator == ">=" && !c.test(gt.semver) {
				return false, true
			}
		}
		if lt != nil {
			if needDomLTPre != nil && c.semver != nil && len(c.semver.prerelease) > 0 &&
				c.semver.major == needDomLTPre.major && c.semver.minor == needDomLTPre.minor && c.semver.patch == needDomLTPre.patch {
				needDomLTPre = nil
			}
			if c.operator == "<" || c.operator == "<=" {
				lower := lowerLT(lt, c)
				if lower == c && lower != lt {
					return false, true
				}
			} else if lt.operator == "<=" && !c.test(lt.semver) {
				return false, true
			}
		}
		if c.operator == "" && (lt != nil || gt != nil) && notEqual {
			return false, true
		}
	}
	if gt != nil && hasDomLT && lt == nil && notEqual {
		return false, true
	}
	if lt != nil && hasDomGT && gt == nil && notEqual {
		return false, true
	}
	if needDomGTPre != nil || needDomLTPre != nil {
		return false, true
	}
	return true, true
}

func higherGT(a, b *comparator) *comparator {
	if a == nil {
		return b
	}
	comp := compareVersions(a.semver, b.semver)
	switch {
	case comp > 0:
		return a
	case comp < 0:
		return b
	case b.operator == ">" && a.operator == ">=":
		return b
	}
	return a
}

func lowerLT(a, b *comparator) *comparator {
	if a == nil {
		return b
	}
	comp := compareVersions(a.semver, b.semver)
	switch {
	case comp < 0:
		return a
	case comp > 0:
		return b
	case b.operator == "<" && a.operator == "<=":
		return b
	}
	return a
}

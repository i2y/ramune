package jsrt

import (
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// Exact ECMAScript string semantics.
//
// JavaScript strings are sequences of UTF-16 code units; Go strings are
// byte sequences. The helpers here operate on UTF-16 code units. Strings
// crossing the bridge never contain lone surrogates — both engines map
// them to U+FFFD and the hybrid shim falls back to the JavaScript
// implementation for arguments that carry them — and any operation that
// would produce one panics with ErrLoneSurrogate, which the bridge
// recovers into an error so the shim falls back for that call too.
// Concatenation of well-formed strings is well-formed, so the + operator
// needs no helper.
//
// decodeUTF16 is cache-backed: repeated operations on the same string
// (the per-unit loops extraction exists to accelerate) pay for one
// decode, not one per call.

// ErrLoneSurrogate is the dedicated panic value for operations whose
// result would contain a lone surrogate. JavaScript produces such
// strings happily, but they cannot cross the bridge losslessly, so the
// exact answer is to not compute natively: the bridge recovers the
// panic into an error and the hybrid shim runs the JavaScript
// implementation for the call.
var ErrLoneSurrogate = errors.New("jsrt: string operation produced a lone surrogate")

// u16entry is one cached decode. The string field pins the memory, so
// the data pointer cannot be reused by a different string while the
// entry lives: a hit on (data, n) is necessarily the same string.
type u16entry struct {
	s     string
	data  *byte
	n     int
	ascii bool
	units []uint16 // nil when ascii — code units are the bytes themselves
}

const u16cacheSize = 8

var u16cache [u16cacheSize]atomic.Pointer[u16entry]
var u16cacheNext atomic.Uint32

// lookupU16 answers the cache entry for s, decoding on a miss. Races
// can only cost a duplicate decode: entries are immutable once
// published and a slower goroutine simply overwrites a slot with an
// equivalent entry.
func lookupU16(s string) *u16entry {
	var data *byte
	if len(s) > 0 {
		data = unsafe.StringData(s)
	}
	for i := 0; i < u16cacheSize; i++ {
		if e := u16cache[i].Load(); e != nil && e.data == data && e.n == len(s) {
			return e
		}
	}
	e := &u16entry{s: s, data: data, n: len(s)}
	e.ascii = true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			e.ascii = false
			break
		}
	}
	if !e.ascii {
		e.units = decodeUTF16Units(s)
	}
	slot := u16cacheNext.Add(1) % u16cacheSize
	u16cache[slot].Store(e)
	return e
}

// decodeUTF16 decodes a Go string into UTF-16 code units. The slice is
// freshly allocated for ASCII strings (their units are not cached) and
// shared for non-ASCII ones — callers must not mutate it.
func decodeUTF16(s string) []uint16 {
	e := lookupU16(s)
	if e.ascii {
		out := make([]uint16, len(s))
		for i := 0; i < len(s); i++ {
			out[i] = uint16(s[i])
		}
		return out
	}
	return e.units
}

// decodeUTF16Units is the uncached decode behind lookupU16. Go strings
// here are valid UTF-8 without surrogate byte patterns: bridge input is
// U+FFFD-cleaned and no operation can produce a lone surrogate without
// panicking first.
func decodeUTF16Units(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			out = append(out, uint16(c))
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			out = append(out, 0xFFFD)
			i++
			continue
		}
		if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			out = append(out, uint16(hi), uint16(lo))
		} else {
			out = append(out, uint16(r))
		}
		i += size
	}
	return out
}

// encodeWTF8 encodes UTF-16 code units as a Go string. The name is
// historical: with lone surrogates panicking instead of encoding, the
// output is ordinary UTF-8. Any unpaired surrogate in the input is a
// value this operation would produce, so it panics with
// ErrLoneSurrogate instead — inputs across the bridge never contain
// lone surrogates, so one can only appear here by being produced.
func encodeWTF8(units []uint16) string {
	var b strings.Builder
	b.Grow(len(units))
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u >= 0xD800 && u <= 0xDBFF:
			if i+1 < len(units) && units[i+1] >= 0xDC00 && units[i+1] <= 0xDFFF {
				b.WriteRune(utf16.DecodeRune(rune(u), rune(units[i+1])))
				i++
				continue
			}
			panic(ErrLoneSurrogate)
		case u >= 0xDC00 && u <= 0xDFFF:
			panic(ErrLoneSurrogate)
		default:
			b.WriteRune(rune(u))
		}
	}
	return b.String()
}

func clampLo(i, length int) int {
	if i < 0 {
		return 0
	}
	if i > length {
		return length
	}
	return i
}

// StrLen is the JavaScript string .length: the count of UTF-16 code units.
func StrLen(s string) int {
	e := lookupU16(s)
	if e.ascii {
		return len(s)
	}
	return len(e.units)
}

// CharAt implements String.prototype.charAt: the single UTF-16 unit at
// the index as a one-unit string, or "" when out of range.
func CharAt(s string, i int) string {
	e := lookupU16(s)
	if e.ascii {
		if i < 0 || i >= len(s) {
			return ""
		}
		return s[i : i+1]
	}
	if i < 0 || i >= len(e.units) {
		return ""
	}
	return encodeWTF8(e.units[i : i+1])
}

// CharCodeAt implements String.prototype.charCodeAt: the unit value, or
// NaN out of range.
func CharCodeAt(s string, i int) float64 {
	e := lookupU16(s)
	if e.ascii {
		if i < 0 || i >= len(s) {
			return math.NaN()
		}
		return float64(s[i])
	}
	if i < 0 || i >= len(e.units) {
		return math.NaN()
	}
	return float64(e.units[i])
}

// sliceUnits implements the shared index logic of String.prototype.slice:
// negative indexes count from the end, clamped to [0, len].
func sliceUnits(units []uint16, start, end int, hasEnd bool) []uint16 {
	n := len(units)
	if start < 0 {
		start = n + start
		if start < 0 {
			start = 0
		}
	} else if start > n {
		start = n
	}
	e := n
	if hasEnd {
		e = end
		if e < 0 {
			e = n + e
			if e < 0 {
				e = 0
			}
		} else if e > n {
			e = n
		}
	}
	if e < start {
		e = start
	}
	return units[start:e]
}

// Slice implements String.prototype.slice. Negative indexes count from
// the end of the string.
func Slice(s string, start, end int, hasEnd bool) string {
	return encodeWTF8(sliceUnits(decodeUTF16(s), start, end, hasEnd))
}

// Substring implements String.prototype.substring: negatives clamp to
// zero and the two indexes swap when start > end.
func Substring(s string, start, end int, hasEnd bool) string {
	units := decodeUTF16(s)
	n := len(units)
	start = clampLo(start, n)
	e := n
	if hasEnd {
		e = clampLo(end, n)
	}
	if start > e {
		start, e = e, start
	}
	return encodeWTF8(units[start:e])
}

// IndexOf implements String.prototype.indexOf in UTF-16 units. The
// result is a JavaScript number, hence float64.
func IndexOf(s, sub string, pos int) float64 {
	units := decodeUTF16(s)
	needle := decodeUTF16(sub)
	pos = clampLo(pos, len(units))
	if len(needle) == 0 {
		return float64(pos)
	}
	for i := pos; i+len(needle) <= len(units); i++ {
		if unitsMatch(units[i:i+len(needle)], needle) {
			return float64(i)
		}
	}
	return -1
}

// LastIndexOf implements String.prototype.lastIndexOf in UTF-16 units.
func LastIndexOf(s, sub string, pos int, hasPos bool) float64 {
	units := decodeUTF16(s)
	needle := decodeUTF16(sub)
	n := len(units)
	if len(needle) == 0 {
		if !hasPos {
			return float64(n)
		}
		return float64(clampLo(pos, n))
	}
	start := n - len(needle)
	if hasPos {
		if pos < start {
			start = pos
		}
	}
	for i := start; i >= 0; i-- {
		if i+len(needle) <= n && unitsMatch(units[i:i+len(needle)], needle) {
			return float64(i)
		}
	}
	return -1
}

func unitsMatch(a, b []uint16) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Includes implements String.prototype.includes in UTF-16 units.
func Includes(s, sub string, pos int) bool {
	return IndexOf(s, sub, pos) >= 0
}

// StartsWith implements String.prototype.startsWith in UTF-16 units.
func StartsWith(s, sub string, pos int) bool {
	units := decodeUTF16(s)
	needle := decodeUTF16(sub)
	pos = clampLo(pos, len(units))
	if pos+len(needle) > len(units) {
		return false
	}
	return unitsMatch(units[pos:pos+len(needle)], needle)
}

// EndsWith implements String.prototype.endsWith in UTF-16 units. pos,
// when given, is the length the string is treated as having.
func EndsWith(s, sub string, pos int, hasPos bool) bool {
	units := decodeUTF16(s)
	needle := decodeUTF16(sub)
	end := len(units)
	if hasPos {
		end = clampLo(pos, len(units))
	}
	if end-len(needle) < 0 {
		return false
	}
	return unitsMatch(units[end-len(needle):end], needle)
}

// PadStart implements String.prototype.padStart exactly: a string already
// at or beyond the target length is returned unchanged; the pad string
// repeats and truncates in UTF-16 units.
func PadStart(s string, targetLen int, pad string) string {
	units := decodeUTF16(s)
	if targetLen <= len(units) {
		return s
	}
	padUnits := decodeUTF16(pad)
	if len(padUnits) == 0 {
		return s
	}
	need := targetLen - len(units)
	out := make([]uint16, 0, targetLen)
	for len(out) < need {
		for _, u := range padUnits {
			if len(out) >= need {
				break
			}
			out = append(out, u)
		}
	}
	out = append(out, units...)
	return encodeWTF8(out)
}

// PadEnd implements String.prototype.padEnd.
func PadEnd(s string, targetLen int, pad string) string {
	units := decodeUTF16(s)
	if targetLen <= len(units) {
		return s
	}
	padUnits := decodeUTF16(pad)
	if len(padUnits) == 0 {
		return s
	}
	out := append([]uint16{}, units...)
	for len(out) < targetLen {
		for _, u := range padUnits {
			if len(out) >= targetLen {
				break
			}
			out = append(out, u)
		}
	}
	return encodeWTF8(out)
}

// Repeat implements String.prototype.repeat in UTF-16 units. The count is
// already truncated and range-checked positive by the emitter (negative
// and Infinity counts throw in JavaScript, which the picker rejects).
func Repeat(s string, count int) string {
	if count < 0 || count > 1<<30 {
		// JavaScript throws a RangeError for negative or infinite
		// counts. The panic is recovered by the native-module bridge
		// and the hybrid shim falls back to the JavaScript
		// implementation, which throws exactly.
		panic("jsrt.Repeat: invalid count")
	}
	if count == 0 {
		return ""
	}
	var b strings.Builder
	for i := 0; i < count; i++ {
		b.WriteString(s)
	}
	return b.String()
}

// isJSWhitespace reports whether u is whitespace or a line terminator in
// the ECMAScript sense: exactly the set WhiteSpace + LineTerminator —
// U+0009-U+000D, U+0020, U+00A0, U+1680, U+2000-U+200A, U+2028, U+2029,
// U+202F, U+205F, U+3000, U+FEFF. Note U+0085 (NEL) is NOT included and
// U+FEFF is, both opposite to Go's unicode.IsSpace.
func isJSWhitespace(u uint16) bool {
	switch {
	case u >= 0x09 && u <= 0x0D:
		return true
	case u == 0x20 || u == 0xA0 || u == 0x1680:
		return true
	case u >= 0x2000 && u <= 0x200A:
		return true
	case u == 0x2028 || u == 0x2029 || u == 0x202F || u == 0x205F || u == 0x3000:
		return true
	case u == 0xFEFF:
		return true
	}
	return false
}

// Trim implements String.prototype.trim with the ECMAScript whitespace set.
func Trim(s string) string {
	units := decodeUTF16(s)
	a, b := 0, len(units)
	for a < b && isJSWhitespace(units[a]) {
		a++
	}
	for b > a && isJSWhitespace(units[b-1]) {
		b--
	}
	return encodeWTF8(units[a:b])
}

// TrimStart implements String.prototype.trimStart.
func TrimStart(s string) string {
	units := decodeUTF16(s)
	a := 0
	for a < len(units) && isJSWhitespace(units[a]) {
		a++
	}
	return encodeWTF8(units[a:])
}

// TrimEnd implements String.prototype.trimEnd.
func TrimEnd(s string) string {
	units := decodeUTF16(s)
	b := len(units)
	for b > 0 && isJSWhitespace(units[b-1]) {
		b--
	}
	return encodeWTF8(units[:b])
}

func trimJSWhitespaceStart(s string) string {
	return TrimStart(s)
}

// Split implements String.prototype.split for a string separator in
// UTF-16 units. limit < 0 means no limit. The empty separator splits
// between every unit, as JavaScript does.
func Split(s, sep string, limit int) []string {
	units := decodeUTF16(s)
	if limit == 0 {
		return []string{}
	}
	neg := limit < 0
	if len(sep) == 0 || len(decodeUTF16(sep)) == 0 {
		out := make([]string, 0, len(units))
		for i := range units {
			out = append(out, encodeWTF8(units[i:i+1]))
			if !neg && len(out) >= limit {
				break
			}
		}
		return out
	}
	needle := decodeUTF16(sep)
	var out []string
	pos := 0
	for pos <= len(units) {
		idx := -1
		for i := pos; i+len(needle) <= len(units); i++ {
			if unitsMatch(units[i:i+len(needle)], needle) {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		out = append(out, encodeWTF8(units[pos:idx]))
		if !neg && len(out) >= limit {
			return out
		}
		pos = idx + len(needle)
	}
	out = append(out, encodeWTF8(units[pos:]))
	if !neg && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ReplaceAll implements String.prototype.replaceAll for string arguments
// in UTF-16 units. replace (first-only) shares the implementation with a
// count of one.
func ReplaceAll(s, search, replacement string, firstOnly bool) string {
	if search == "" {
		// Empty search matches at every position, before the first unit
		// included.
		units := decodeUTF16(s)
		rep := decodeUTF16(replacement)
		var out []uint16
		out = append(out, rep...)
		if firstOnly {
			out = append(out, units...)
			return encodeWTF8(out)
		}
		for i := range units {
			out = append(out, units[i])
			out = append(out, rep...)
		}
		return encodeWTF8(out)
	}
	units := decodeUTF16(s)
	needle := decodeUTF16(search)
	rep := decodeUTF16(replacement)
	var out []uint16
	pos := 0
	for {
		idx := -1
		for i := pos; i+len(needle) <= len(units); i++ {
			if unitsMatch(units[i:i+len(needle)], needle) {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		out = append(out, units[pos:idx]...)
		out = append(out, rep...)
		pos = idx + len(needle)
		if firstOnly {
			break
		}
	}
	out = append(out, units[pos:]...)
	return encodeWTF8(out)
}

// StrCompare compares two strings by UTF-16 code unit values, as the
// JavaScript relational operators do. Returns -1, 0 or 1.
func StrCompare(a, b string) int {
	au := decodeUTF16(a)
	bu := decodeUTF16(b)
	for i := 0; i < len(au) && i < len(bu); i++ {
		if au[i] != bu[i] {
			if au[i] < bu[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(au) < len(bu):
		return -1
	case len(au) > len(bu):
		return 1
	}
	return 0
}

// Unicode full case mapping. Go's strings.ToUpper/ToLower implement
// simple case mapping only; JavaScript applies the full Unicode default
// case conversion, including the SpecialCasing multi-character mappings
// (ß -> SS) and the Final_Sigma context rule for Greek sigma.

// upperSpecial holds the unconditional full uppercase mappings from
// Unicode SpecialCasing.txt (status field empty) for code points whose
// simple mapping is a single character or absent. Keyed by rune.
var upperSpecial = map[rune][]rune{
	0x00DF: []rune("SS"), // ß
	0x0149: []rune("ʼN"),
	0x01F0: []rune("J̌"),
	0x0390: []rune("Ϊ́"),
	0x03B0: []rune("Ϋ́"),
	0x0587: []rune("ԵՒ"),
	0x1E96: []rune("H̱"),
	0x1E97: []rune("T̈"),
	0x1E98: []rune("W̊"),
	0x1E99: []rune("Y̊"),
	0x1E9A: []rune("Aʾ"),
	0x1E9E: []rune("SS"), // ẞ capital sharp s lowercases opposite way
	0x1F50: []rune("Υ̓"),
	0x1F52: []rune("Υ̓̀"),
	0x1F54: []rune("Υ̓́"),
	0x1F56: []rune("Υ̓͂"),
	0x1FB6: []rune("Α͂"),
	0x1FC6: []rune("Η͂"),
	0x1FD6: []rune("Ι͂"),
	0x1FE6: []rune("Υ͂"),
	0x1FF6: []rune("Ω͂"),
	0xFB00: []rune("FF"),
	0xFB01: []rune("FI"),
	0xFB02: []rune("FL"),
	0xFB03: []rune("FFI"),
	0xFB04: []rune("FFL"),
	0xFB05: []rune("ST"),
	0xFB06: []rune("ST"),
	0xFB13: []rune("ՄՆ"),
	0xFB14: []rune("ՄԵ"),
	0xFB15: []rune("ՄԻ"),
	0xFB16: []rune("ՎՆ"),
	0xFB17: []rune("ՄԽ"),
}

// init completes the uppercase special table with the Greek iota
// subscript combinations, which map to a capital base letter plus capital
// iota.
func init() {
	for base := rune(0x1F80); base <= 0x1F87; base++ {
		upperSpecial[base] = []rune{rune(0x1F08) + (base - 0x1F80), 0x0399}
	}
	for base := rune(0x1F88); base <= 0x1F8F; base++ {
		upperSpecial[base] = []rune{rune(0x1F08) + (base - 0x1F88), 0x0399}
	}
	for base := rune(0x1F90); base <= 0x1F97; base++ {
		upperSpecial[base] = []rune{rune(0x1F28) + (base - 0x1F90), 0x0399}
	}
	for base := rune(0x1F98); base <= 0x1F9F; base++ {
		upperSpecial[base] = []rune{rune(0x1F28) + (base - 0x1F98), 0x0399}
	}
	for base := rune(0x1FA0); base <= 0x1FA7; base++ {
		upperSpecial[base] = []rune{rune(0x1F68) + (base - 0x1FA0), 0x0399}
	}
	for base := rune(0x1FA8); base <= 0x1FAF; base++ {
		upperSpecial[base] = []rune{rune(0x1F68) + (base - 0x1FA8), 0x0399}
	}
	upperSpecial[0x1FB2] = []rune("Ὰͅ")
	upperSpecial[0x1FB3] = []rune("ΑΙ")
	upperSpecial[0x1FB4] = []rune("ΆΙ")
	upperSpecial[0x1FB7] = []rune("Α͂Ι")
	upperSpecial[0x1FBC] = []rune("ΑΙ")
	upperSpecial[0x1FC2] = []rune("Ὴͅ")
	upperSpecial[0x1FC3] = []rune("ΗΙ")
	upperSpecial[0x1FC4] = []rune("ΉΙ")
	upperSpecial[0x1FC7] = []rune("Η͂Ι")
	upperSpecial[0x1FCC] = []rune("ΗΙ")
	upperSpecial[0x1FF2] = []rune("Ὼͅ")
	upperSpecial[0x1FF3] = []rune("ΩΙ")
	upperSpecial[0x1FF4] = []rune("ΏΙ")
	upperSpecial[0x1FF7] = []rune("Ω͂Ι")
	upperSpecial[0x1FFC] = []rune("ΩΙ")
}

// ToUpper implements String.prototype.toUpperCase: Unicode default full
// case conversion, operating per Unicode scalar value. Surrogate pairs
// are decoded to scalars; lone surrogates pass through unchanged.
func ToUpper(s string) string {
	units := decodeUTF16(s)
	var out []uint16
	for i := 0; i < len(units); i++ {
		r, size := scalarAt(units, i)
		i += size - 1
		if sp, ok := upperSpecial[r]; ok && len(sp) > 0 {
			for _, rr := range sp {
				out = appendUnits(out, rr)
			}
			continue
		}
		out = appendUnits(out, unicode.ToUpper(r))
	}
	return encodeWTF8(out)
}

// lowerSpecial holds the unconditional full lowercase mappings that
// differ from the simple mapping.
var lowerSpecial = map[rune][]rune{
	0x0130: []rune("i̇"), // İ -> i + combining dot above
}

// ToLower implements String.prototype.toLowerCase, including the
// Final_Sigma rule: Greek capital sigma becomes ς at the end of a cased
// word and σ elsewhere.
func ToLower(s string) string {
	units := decodeUTF16(s)
	var out []uint16
	for i := 0; i < len(units); i++ {
		r, size := scalarAt(units, i)
		i += size - 1
		if sp, ok := lowerSpecial[r]; ok {
			for _, rr := range sp {
				out = appendUnits(out, rr)
			}
			continue
		}
		if r == 0x03A3 { // Σ
			if isFinalSigma(units, i) {
				out = append(out, 0x03C2) // ς
			} else {
				out = append(out, 0x03C3) // σ
			}
			continue
		}
		out = appendUnits(out, unicode.ToLower(r))
	}
	return encodeWTF8(out)
}

// scalarAt decodes the Unicode scalar starting at unit index i, giving
// the rune and its length in units.
func scalarAt(units []uint16, i int) (rune, int) {
	u := units[i]
	if u >= 0xD800 && u <= 0xDBFF && i+1 < len(units) && units[i+1] >= 0xDC00 && units[i+1] <= 0xDFFF {
		return utf16.DecodeRune(rune(u), rune(units[i+1])), 2
	}
	return rune(u), 1
}

func appendUnits(out []uint16, r rune) []uint16 {
	if r > 0xFFFF {
		hi, lo := utf16.EncodeRune(r)
		return append(out, uint16(hi), uint16(lo))
	}
	return append(out, uint16(r))
}

// isCased approximates the Unicode Cased property, close enough for the
// sigma rule's context: letters in the Lu/Ll/Lt categories plus the
// modifier letters the derived property counts.
func isCased(r rune) bool {
	return unicode.Is(unicode.Lu, r) || unicode.Is(unicode.Ll, r) || unicode.Is(unicode.Lt, r)
}

// isCaseIgnorable approximates Case_Ignorable: Mn, Me, Cf, Lm, Sk plus
// apostrophe-like punctuation the derived property includes.
func isCaseIgnorable(r rune) bool {
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Lm, r) || unicode.Is(unicode.Sk, r) {
		return true
	}
	switch r {
	case '\'', 0x00AD:
		return true
	}
	return false
}

// isFinalSigma implements the Final_Sigma context: before the sigma there
// is a cased letter followed only by case-ignorable characters, and after
// it there is no cased letter before a non-case-ignorable character.
func isFinalSigma(units []uint16, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		r, size := scalarAt(units, j)
		if size == 2 {
			j-- // consume the high half on the next loop step correctly
		}
		if isCased(r) {
			before = true
			break
		}
		if !isCaseIgnorable(r) {
			break
		}
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(units); j++ {
		r, size := scalarAt(units, j)
		if size == 2 {
			j++
		}
		if isCased(r) {
			return false
		}
		if !isCaseIgnorable(r) {
			return true
		}
	}
	return true
}

// FromCharCode implements String.fromCharCode: each value is one UTF-16
// code unit (the number is truncated modulo 2^16 as ToUint16). A
// surrogate value produces a lone surrogate unless paired by the
// caller's own arguments — which is exactly when this panics for the
// shim fallback.
func FromCharCode(codes ...float64) string {
	units := make([]uint16, len(codes))
	for i, c := range codes {
		units[i] = uint16(int64(ToUint32(c)) & 0xFFFF)
	}
	return encodeWTF8(units)
}

// FromCodePoint implements String.fromCodePoint: values above 0xFFFF
// encode as surrogate pairs; out-of-range values throw in JavaScript,
// which the panic-to-fallback path reproduces exactly.
func FromCodePoint(codes ...float64) string {
	var units []uint16
	for _, c := range codes {
		if c < 0 || c > 0x10FFFF || c != math.Trunc(c) || math.IsNaN(c) {
			panic(ErrLoneSurrogate) // RangeError in JS; any panic falls back exactly
		}
		u := uint32(int64(c))
		if u > 0xFFFF {
			u -= 0x10000
			units = append(units, uint16(0xD800+(u>>10)), uint16(0xDC00+(u&0x3FF)))
		} else {
			units = append(units, uint16(u))
		}
	}
	return encodeWTF8(units)
}

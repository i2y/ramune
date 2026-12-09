package jsrt

import (
	"math"
	"strconv"
	"strings"
)

// This file implements the exact ECMAScript number semantics that the
// hybrid transpiler lowers to: Number::toString, the Math functions whose
// results ECMA-262 fully specifies, the % operator (IEEE remainder) and
// floating division (which may divide by zero in JavaScript, a compile-time
// error for constants in Go).

// FormatNumber converts x to the string JavaScript's Number::toString
// produces: shortest round-trip decimal digits with the spec's notation
// rules (decimal notation for exponents -6 < n <= 21, exponential
// otherwise), "NaN", "Infinity", "-Infinity", and "0" for -0.
func FormatNumber(x float64) string {
	if math.IsNaN(x) {
		return "NaN"
	}
	if math.IsInf(x, 1) {
		return "Infinity"
	}
	if math.IsInf(x, -1) {
		return "-Infinity"
	}
	if x == 0 {
		return "0" // covers -0 as the spec requires
	}
	neg := x < 0
	if neg {
		x = -x
	}
	// Go's shortest 'e' format yields the same minimal round-trip digits
	// the spec picks: d[.ddd]e±E. Parse into digits and decimal exponent.
	s := strconv.FormatFloat(x, 'e', -1, 64)
	ei := strings.IndexByte(s, 'e')
	mant := s[:ei]
	exp, _ := strconv.Atoi(s[ei+1:])
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	// value = digits x 10^(n-k) with n = exp+1.
	n := exp + 1
	var out string
	switch {
	case k <= n && n <= 21:
		out = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		var b strings.Builder
		b.WriteByte(digits[0])
		if k > 1 {
			b.WriteByte('.')
			b.WriteString(digits[1:])
		}
		b.WriteByte('e')
		if n-1 >= 0 {
			b.WriteByte('+')
		} else {
			b.WriteByte('-')
		}
		m := n - 1
		if m < 0 {
			m = -m
		}
		b.WriteString(strconv.Itoa(m))
		out = b.String()
	}
	if neg {
		return "-" + out
	}
	return out
}

// Round implements Math.round exactly: the integer closest to x, with
// half-way cases rounding toward +Inf. NaN and the infinities pass
// through, and the sign of zero is preserved (Math.round(-0.4) is -0).
func Round(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		return x
	}
	if x >= -0.5 && x < 0 {
		// Math.round of a value in [-0.5, 0) is -0: the -0.5 tie rounds
		// toward +Infinity, landing on -0 rather than +0.
		return math.Copysign(0, x)
	}
	if x < 0 {
		// Negative half-way cases round toward +Inf, i.e. toward the
		// ceiling side; floor-based rounding handles this directly.
		return roundExact(x)
	}
	return roundExact(x)
}

// roundExact is the spec algorithm without the floating-point addition
// artifact: Math.round(x) is the integer closest to x, ties toward +Inf.
func roundExact(x float64) float64 {
	f := math.Floor(x)
	diff := x - f
	if diff < 0.5 {
		return f
	}
	if diff > 0.5 {
		return f + 1
	}
	// Exactly half way (diff == 0.5): round toward +Inf.
	return f + 1
}

// Pow implements Math.pow. Go's math.Pow already follows the same special
// cases except two ECMA-262 rules: 1**NaN is NaN and (-1)**±Inf is NaN.
func Pow(x, y float64) float64 {
	if math.IsNaN(y) {
		return math.NaN()
	}
	if math.IsInf(y, 0) && (x == 1 || x == -1) {
		return math.NaN()
	}
	return math.Pow(x, y)
}

// Mod implements the JavaScript % operator: IEEE 754 remainder, which is
// exactly Go's math.Mod for float64.
func Mod(x, y float64) float64 {
	return math.Mod(x, y)
}

// Div is floating-point division. Routing division through a function
// keeps constant divisors of zero (x / 0 in the source) buildable Go, and
// the runtime result matches JavaScript: ±Infinity or NaN.
func Div(x, y float64) float64 {
	return x / y
}

// Fround implements Math.fround: round to the nearest float32, preserving
// -0, NaN and infinities.
func Fround(x float64) float64 {
	return float64(float32(x))
}

// Clz32 implements Math.clz32: leading zeros of the uint32 conversion.
func Clz32(x float64) float64 {
	u := uint32(int64(x))
	if u == 0 {
		return 32
	}
	n := 0
	for u&(1<<31) == 0 {
		n++
		u <<= 1
	}
	return float64(n)
}

// Imul implements Math.imul: 32-bit signed multiplication modulo 2^32.
func Imul(x, y float64) float64 {
	a := uint32(int64(x))
	b := uint32(int64(y))
	return float64(int32(a * b))
}

// ParseFloat implements the JavaScript parseFloat for the string argument
// form: skip whitespace, then consume the longest valid decimal or
// Infinity prefix; NaN when no digits can be consumed.
func ParseFloat(s string) float64 {
	s = trimJSWhitespaceStart(s)
	if strings.HasPrefix(s, "Infinity") || strings.HasPrefix(s, "+Infinity") {
		return math.Inf(1)
	}
	if strings.HasPrefix(s, "-Infinity") {
		return math.Inf(-1)
	}
	i := 0
	seenDigit := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		seenDigit = true
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			seenDigit = true
		}
	}
	if !seenDigit {
		// A leading "." followed by digits is valid; handle ".5".
		return math.NaN()
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k > j {
			i = k
		}
	}
	f, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

// ParseInt implements JavaScript parseInt for a string argument with a
// radix of 0 or 10 (the only forms the picker accepts): whitespace, an
// optional sign, hex prefix detection for radix 0, then digits.
func ParseInt(s string, radix int) float64 {
	s = trimJSWhitespaceStart(s)
	neg := false
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if radix == 0 {
		radix = 10
		if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
			radix = 16
			s = s[2:]
		}
	} else if radix == 16 {
		if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
			s = s[2:]
		}
	}
	i := 0
	for i < len(s) && isDigitForRadix(s[i], radix) {
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	u, err := strconv.ParseUint(s[:i], radix, 64)
	var f float64
	if err != nil {
		// Overflow: digits still consumed; parse as float.
		f, _ = strconv.ParseFloat(digitsToDecimal(s[:i], radix), 64)
	} else {
		f = float64(u)
	}
	if neg {
		return -f
	}
	return f
}

func isDigitForRadix(c byte, radix int) bool {
	v := -1
	switch {
	case c >= '0' && c <= '9':
		v = int(c - '0')
	case c >= 'a' && c <= 'z':
		v = int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		v = int(c-'A') + 10
	}
	return v >= 0 && v < radix
}

func digitsToDecimal(digits string, radix int) string {
	// Only used on overflow; approximate through float accumulation.
	f := 0.0
	for i := 0; i < len(digits); i++ {
		f = f*float64(radix) + float64(digitVal(digits[i]))
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func digitVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	default:
		return int(c-'A') + 10
	}
}

// ToString implements the JavaScript String(x) conversion for the
// primitive values that cross the bridge: numbers use exact
// Number::toString, booleans become "true"/"false", nil becomes "".
func ToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return FormatNumber(x)
	case float32:
		return FormatNumber(float64(x))
	case int:
		return FormatNumber(float64(x))
	case int64:
		return FormatNumber(float64(x))
	}
	return FormatNumber(0)
}

// ToInt32 implements the ECMAScript ToInt32 conversion: the value is
// truncated toward zero and reduced modulo 2^32 into [-2^31, 2^31).
func ToInt32(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		return 0
	}
	m := math.Mod(math.Trunc(x), 4294967296)
	if m >= 2147483648 {
		m -= 4294967296
	} else if m < -2147483648 {
		m += 4294967296
	}
	return m
}

// ToUint32 implements the ECMAScript ToUint32 conversion.
func ToUint32(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 {
		return 0
	}
	m := math.Mod(math.Trunc(x), 4294967296)
	if m < 0 {
		m += 4294967296
	}
	return m
}

func int32bits(x float64) int32 { return int32(int64(ToInt32(x))) }

// BitwiseOr, BitwiseAnd and BitwiseXor implement the JavaScript bitwise
// operators, which are 32-bit operations on ToInt32 operands.
func BitwiseOr(a, b float64) float64 {
	return float64(int32bits(a) | int32bits(b))
}

func BitwiseAnd(a, b float64) float64 {
	return float64(int32bits(a) & int32bits(b))
}

func BitwiseXor(a, b float64) float64 {
	return float64(int32bits(a) ^ int32bits(b))
}

// Shl implements JavaScript `<<`: the shift count is ToUint32 masked to
// five bits, the arithmetic is 32-bit with wraparound.
func Shl(a, b float64) float64 {
	n := uint32(int64(ToUint32(b))) & 31
	return float64(int32bits(a) << n)
}

// Shr implements JavaScript `>>` (sign-propagating, 32-bit).
func Shr(a, b float64) float64 {
	n := uint32(int64(ToUint32(b))) & 31
	return float64(int32bits(a) >> n)
}

// Ushr implements JavaScript `>>>`: the result is the uint32 value, a
// non-negative number up to 4294967295.
func Ushr(a, b float64) float64 {
	n := uint32(int64(ToUint32(b))) & 31
	return float64(uint32(int64(ToUint32(a))) >> n)
}

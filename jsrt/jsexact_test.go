package jsrt

import (
	"math"
	"testing"
)

func TestFormatNumber(t *testing.T) {
	cases := map[float64]string{
		0:               "0",
		1:               "1",
		1234567:         "1234567",
		1e21:            "1e+21",
		1e20:            "100000000000000000000",
		1e-7:            "1e-7",
		1e-6:            "0.000001",
		123e-20:         "1.23e-18",
		1.5:             "1.5",
		-2.5:            "-2.5",
		100:             "100",
		123.456:         "123.456",
		5e-324:          "5e-324",
		math.MaxFloat64: "1.7976931348623157e+308",
	}
	for in, want := range cases {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%v) = %q, want %q", in, got, want)
		}
	}
	a, b := 0.1, 0.2
	if got := FormatNumber(a + b); got != "0.30000000000000004" {
		t.Errorf("FormatNumber(0.1+0.2) = %q, want 0.30000000000000004", got)
	}
	if got := FormatNumber(math.NaN()); got != "NaN" {
		t.Errorf("FormatNumber(NaN) = %q", got)
	}
	if got := FormatNumber(math.Inf(1)); got != "Infinity" {
		t.Errorf("FormatNumber(Inf) = %q", got)
	}
	if got := FormatNumber(math.Inf(-1)); got != "-Infinity" {
		t.Errorf("FormatNumber(-Inf) = %q", got)
	}
}

func TestRoundExact(t *testing.T) {
	cases := []struct {
		in, want float64
	}{
		{-2.5, -2},
		{2.5, 3},
		{-2.4, -2},
		{0.49999999999999994, 0},
		{0.5, 1},
		{-0.5, 0}, // -0 actually; sign checked below
		{3.2, 3},
		{3.7, 4},
	}
	for _, c := range cases {
		if got := Round(c.in); got != c.want {
			t.Errorf("Round(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := Round(-0.4); got != 0 || !math.Signbit(got) {
		t.Errorf("Round(-0.4) = %v (signbit %v), want -0", got, math.Signbit(got))
	}
	if got := Round(-0.5); got != 0 || !math.Signbit(got) {
		t.Errorf("Round(-0.5) = %v, want -0", got)
	}
}

func TestPowSpecialCases(t *testing.T) {
	if got := Pow(1, math.NaN()); !math.IsNaN(got) {
		t.Errorf("Pow(1, NaN) = %v, want NaN", got)
	}
	if got := Pow(-1, math.Inf(1)); !math.IsNaN(got) {
		t.Errorf("Pow(-1, +Inf) = %v, want NaN", got)
	}
	if got := Pow(-1, math.Inf(-1)); !math.IsNaN(got) {
		t.Errorf("Pow(-1, -Inf) = %v, want NaN", got)
	}
	if got := Pow(2, 10); got != 1024 {
		t.Errorf("Pow(2,10) = %v", got)
	}
	if got := Pow(math.NaN(), 0); got != 1 {
		t.Errorf("Pow(NaN, 0) = %v, want 1", got)
	}
}

func TestUTF16Strings(t *testing.T) {
	// "😀" is two UTF-16 code units.
	if got := StrLen("😀"); got != 2 {
		t.Errorf("StrLen(😀) = %v, want 2", got)
	}
	if got := StrLen("héllo"); got != 5 {
		t.Errorf("StrLen(héllo) = %v, want 5", got)
	}
	if got := Slice("😀x", 0, 2, true); got != "😀" {
		t.Errorf("Slice(😀x,0,2) = %q, want 😀", got)
	}
	// Slicing inside a surrogate pair would yield a lone surrogate, which
	// cannot cross the bridge losslessly: the operation panics with
	// ErrLoneSurrogate so the hybrid shim runs the JavaScript
	// implementation for the call instead.
	mustPanicLone(t, "Slice(😀x,0,1)", func() { Slice("😀x", 0, 1, true) })
	mustPanicLone(t, "CharAt(😀,1)", func() { CharAt("😀", 1) })
	mustPanicLone(t, `Substring(a😀,0,2)`, func() { Substring("a😀", 0, 2, true) })
	// Slicing a pair apart and joining it again panics at the slice —
	// the intermediate lone string counts, even though the joined result
	// would be well-formed. The shim fallback is slower but exact.
	mustPanicLone(t, "slice+join", func() {
		_ = Slice("😀", 0, 1, true) + Slice("😀", 1, 2, true)
	})
	if got := CharCodeAt("😀", 0); got != 0xD83D {
		t.Errorf("CharCodeAt(😀,0) = %x, want d83d", uint32(got))
	}
	if got := CharCodeAt("😀", 1); got != 0xDE00 {
		t.Errorf("CharCodeAt(😀,1) = %x, want de00", uint32(got))
	}
	if got := CharCodeAt("abc", 10); !math.IsNaN(got) {
		t.Errorf("CharCodeAt(abc,10) = %v, want NaN", got)
	}
	if got := CharAt("abc", 10); got != "" {
		t.Errorf("CharAt(abc,10) = %q, want empty", got)
	}
	if got := CharAt("héllo", 1); got != "é" {
		t.Errorf("CharAt(héllo,1) = %q", got)
	}
	if got := IndexOf("héllo", "l", 0); got != 2 {
		t.Errorf("IndexOf(héllo,l) = %v, want 2", got)
	}
	if got := IndexOf("😀x😀", "😀", 1); got != 3 {
		t.Errorf("IndexOf(😀x😀,😀,1) = %v, want 3", got)
	}
}

func TestPadExact(t *testing.T) {
	if got := PadStart("5", 4, "ab"); got != "aba5" {
		t.Errorf("PadStart(5,4,ab) = %q, want aba5", got)
	}
	if got := PadStart("hello", 4, "ab"); got != "hello" {
		t.Errorf("PadStart(hello,4) = %q, want unchanged NEL-wrapped hello", got)
	}
	if got := PadEnd("5", 4, "ab"); got != "5aba" {
		t.Errorf("PadEnd(5,4,ab) = %q, want 5aba", got)
	}
	if got := PadStart("5", 3, ""); got != "5" {
		t.Errorf("PadStart with empty pad = %q", got)
	}
}

func TestTrimExact(t *testing.T) {
	// U+FEFF is JavaScript whitespace; U+0085 is not (both opposite in Go).
	if got := Trim("\ufeffx\ufeff"); got != "x" {
		t.Errorf("Trim FEFF-x-FEFF = %q, want x", got)
	}
	if got := Trim("\u0085x\u0085"); got != "\u0085x\u0085" {
		t.Errorf("Trim(NEL x NEL) = %q, want unchanged NEL-wrapped", got)
	}
	if got := TrimStart("  x  "); got != "x  " {
		t.Errorf("TrimStart = %q", got)
	}
	if got := TrimEnd("  x  "); got != "  x" {
		t.Errorf("TrimEnd = %q", got)
	}
}

func TestCaseMapping(t *testing.T) {
	if got := ToUpper("straße"); got != "STRASSE" {
		t.Errorf("ToUpper(straße) = %q, want STRASSE", got)
	}
	if got := ToLower("ΑΣΑΣ"); len(got) == 0 {
		t.Errorf("ToLower empty")
	}
	// Final sigma: word-final capital sigma lowercases to ς.
	if got := ToLower("ΟΣ"); got != "ος" {
		t.Errorf("ToLower(ΟΣ) = %q, want ος (final sigma)", got)
	}
	if got := ToLower("ΟΣΑ"); got != "οσα" {
		t.Errorf("ToLower(ΟΣΑ) = %q, want οσα (medial sigma)", got)
	}
	if got := ToUpper("ﬀ"); got != "FF" {
		t.Errorf("ToUpper(ﬀ) = %q, want FF", got)
	}
}

func TestParseFloatExact(t *testing.T) {
	if got := ParseFloat("3.14abc"); got != 3.14 {
		t.Errorf("ParseFloat(3.14abc) = %v, want 3.14", got)
	}
	if got := ParseFloat(""); !math.IsNaN(got) {
		t.Errorf("ParseFloat() = %v, want NaN", got)
	}
	if got := ParseFloat("  2.5"); got != 2.5 {
		t.Errorf("ParseFloat('  2.5') = %v", got)
	}
	if got := ParseFloat("Infinity"); !math.IsInf(got, 1) {
		t.Errorf("ParseFloat(Infinity) = %v", got)
	}
	if got := ParseFloat(".5"); got != 0.5 {
		t.Errorf("ParseFloat(.5) = %v, want 0.5", got)
	}
}

func TestStrCompareUTF16(t *testing.T) {
	// U+FFFF vs a supplementary character: in UTF-16, U+FFFF (0xFFFF)
	// is greater than any high surrogate (0xD800-0xDBFF), so "￿" > "😀".
	// UTF-8 byte order gives the opposite answer.
	if got := StrCompare("￿", "😀"); got <= 0 {
		t.Errorf("StrCompare(FFFF, 😀) = %v, want > 0 (UTF-16 unit order)", got)
	}
	if got := StrCompare("abc", "abc"); got != 0 {
		t.Errorf("StrCompare equal = %v", got)
	}
	if got := StrCompare("ab", "abc"); got >= 0 {
		t.Errorf("StrCompare prefix = %v, want < 0", got)
	}
}

func TestSplitExact(t *testing.T) {
	got := Split("a,b,c", ",", -1)
	if len(got) != 3 || got[0] != "a" || got[2] != "c" {
		t.Errorf("Split a,b,c = %v", got)
	}
	// Empty separator splits into UTF-16 units; on BMP text that is one
	// string per unit.
	got = Split("abx", "", -1)
	if len(got) != 3 || got[0] != "a" || got[2] != "x" {
		t.Errorf("Split(abx, '') = %v, want [a b x]", got)
	}
	// On astral text the split would cut the pair into lone surrogates,
	// so it panics for the shim fallback.
	mustPanicLone(t, "Split(😀x, '')", func() { Split("😀x", "", -1) })
}

func TestDivMod(t *testing.T) {
	if got := Div(5, 2); got != 2.5 {
		t.Errorf("Div(5,2) = %v", got)
	}
	if got := Div(1, 0); !math.IsInf(got, 1) {
		t.Errorf("Div(1,0) = %v, want +Inf", got)
	}
	if got := Mod(-7, 2); got != -1 {
		t.Errorf("Mod(-7,2) = %v, want -1", got)
	}
	if got := Mod(5.5, 2); got != 1.5 {
		t.Errorf("Mod(5.5,2) = %v", got)
	}
}

// mustPanicLone fails the test unless f panics with ErrLoneSurrogate.
func mustPanicLone(t *testing.T, what string, f func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("%s did not panic; want ErrLoneSurrogate", what)
			return
		}
		if r != ErrLoneSurrogate {
			t.Errorf("%s panicked with %v; want ErrLoneSurrogate", what, r)
		}
	}()
	f()
}

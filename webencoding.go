package ramune

//go:generate go run webencoding_gen.go

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// This file implements the byte-level part of the WHATWG Encoding Standard.
// The JavaScript wrapper keeps the small amount of decoder state on each
// TextDecoder object and passes it through this stateless entry point.

const webencHeaderLen = 9

const (
	webencISOASCII uint32 = iota
	webencISORoman
	webencISOKatakana
	webencISOJIS0208
)

type webencState struct {
	mode       uint32
	lastEscape bool
	bomSeen    bool
	pending    []byte
}

func packWebencState(st webencState) uint32 {
	v := st.mode & 3
	if st.lastEscape {
		v |= 1 << 2
	}
	if st.bomSeen {
		v |= 1 << 3
	}
	v |= uint32(len(st.pending)&3) << 4
	for i := 0; i < len(st.pending) && i < 3; i++ {
		v |= uint32(st.pending[i]) << (8 + 8*i)
	}
	return v
}

func unpackWebencState(v uint32) webencState {
	n := int((v >> 4) & 3)
	st := webencState{
		mode:       v & 3,
		lastEscape: v&(1<<2) != 0,
		bomSeen:    v&(1<<3) != 0,
		pending:    make([]byte, 0, n),
	}
	for i := 0; i < n; i++ {
		st.pending = append(st.pending, byte(v>>(8+8*i)))
	}
	return st
}

func asciiLowerLabel(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// resolveWebEncoding is the Standard's "get an encoding": strip leading and
// trailing ASCII whitespace, ASCII-lowercase, and look up the label table.
func resolveWebEncoding(label string) (string, bool) {
	label = strings.Trim(label, "\t\n\f\r ")
	name, ok := whatwgEncodingLabels[asciiLowerLabel(label)]
	return name, ok
}

func goWebEncodingLabel(args []any) (any, error) {
	if len(args) < 1 {
		return "", nil
	}
	label, _ := args[0].(string)
	name, ok := resolveWebEncoding(label)
	if !ok {
		return "", nil
	}
	return name, nil
}

// goWebEncodingDecode decodes input for a canonical encoding name. The return
// value is a string with a nine character header: one error digit and eight
// hexadecimal digits of packed state, followed by the decoded text.
func goWebEncodingDecode(args []any) (any, error) {
	if len(args) < 5 {
		return nil, fmt.Errorf("webencoding decode: encoding, bytes, flush, state, fatal required")
	}
	enc, _ := args[0].(string)
	var input []byte
	switch b := args[1].(type) {
	case []byte:
		input = b
	case nil:
	default:
		return nil, fmt.Errorf("webencoding decode: bytes argument has type %T", args[1])
	}
	flush, _ := args[2].(bool)
	var stateBits uint32
	switch n := args[3].(type) {
	case float64:
		stateBits = uint32(n)
	case int:
		stateBits = uint32(n)
	}
	fatal, _ := args[4].(bool)
	text, newState, invalid := decodeWHATWG(enc, input, stateBits, flush, fatal)
	var b strings.Builder
	b.Grow(webencHeaderLen + len(text))
	if invalid {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	const hex = "0123456789abcdef"
	for shift := 28; shift >= 0; shift -= 4 {
		b.WriteByte(hex[(newState>>uint(shift))&15])
	}
	b.WriteString(text)
	return b.String(), nil
}

func decodeWHATWG(enc string, input []byte, stateBits uint32, flush bool, fatal bool) (string, uint32, bool) {
	st := unpackWebencState(stateBits)
	data := make([]byte, 0, len(st.pending)+len(input))
	data = append(data, st.pending...)
	data = append(data, input...)

	// Strip the encoding's BOM once, at the very start of the byte stream. A
	// possible split BOM is held back in streaming mode until it can be decided.
	if enc == "utf-8" || enc == "utf-16le" || enc == "utf-16be" {
		var bom []byte
		switch enc {
		case "utf-8":
			bom = []byte{0xef, 0xbb, 0xbf}
		case "utf-16le":
			bom = []byte{0xff, 0xfe}
		default:
			bom = []byte{0xfe, 0xff}
		}
		if !st.bomSeen && len(data) > 0 {
			prefix := true
			for i := 0; i < len(data) && i < len(bom); i++ {
				if data[i] != bom[i] {
					prefix = false
					break
				}
			}
			if len(data) < len(bom) && prefix && !flush {
				st.pending = append([]byte(nil), data...)
				return "", packWebencState(st), false
			}
			st.bomSeen = true
			if len(data) >= len(bom) && data[0] == bom[0] && data[1] == bom[1] && (len(bom) == 2 || data[2] == bom[2]) {
				data = data[len(bom):]
			}
		}
	}

	var text string
	var pending []byte
	var invalid bool
	switch enc {
	case "utf-8":
		text, pending, invalid = decodeUTF8WHATWG(data, flush)
	case "utf-16le":
		text, pending, invalid = decodeUTF16WHATWG(data, flush, true)
	case "utf-16be":
		text, pending, invalid = decodeUTF16WHATWG(data, flush, false)
	case "x-user-defined":
		text, invalid = decodeXUserDefined(data)
	case "gbk", "gb18030":
		text, pending, invalid = decodeGB18030WHATWG(data, flush)
	case "big5":
		text, pending, invalid = decodeBig5WHATWG(data, flush)
	case "shift_jis":
		text, pending, invalid = decodeShiftJISWHATWG(data, flush)
	case "euc-jp":
		text, pending, invalid = decodeEUCJPWHATWG(data, flush)
	case "euc-kr":
		text, pending, invalid = decodeEUCKRWHATWG(data, flush)
	case "iso-2022-jp":
		var mode uint32
		var lastEsc bool
		text, pending, mode, lastEsc, invalid = decodeISO2022JPWHATWG(data, flush, st.mode, st.lastEscape)
		st.mode, st.lastEscape = mode, lastEsc
	default:
		text, invalid = decodeSingleByteWHATWG(enc, data)
	}
	st.pending = pending
	if invalid && fatal {
		// As browsers do, drop the bytes after a fatal streaming error and reset.
		st.pending = nil
	}
	return text, packWebencState(st), invalid
}

func emitReplacement(out *strings.Builder, invalid *bool) {
	out.WriteRune('\ufffd')
	*invalid = true
}

func decodeUTF8WHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b0 := src[i]
		if b0 < 0x80 {
			out.WriteByte(b0)
			i++
			continue
		}
		size := 0
		var lo, hi byte = 0x80, 0xbf
		switch {
		case b0 >= 0xc2 && b0 <= 0xdf:
			size = 2
		case b0 == 0xe0:
			size, lo, hi = 3, 0xa0, 0xbf
		case b0 >= 0xe1 && b0 <= 0xec:
			size = 3
		case b0 == 0xed:
			size, lo, hi = 3, 0x80, 0x9f
		case b0 >= 0xee && b0 <= 0xef:
			size = 3
		case b0 == 0xf0:
			size, lo, hi = 4, 0x90, 0xbf
		case b0 >= 0xf1 && b0 <= 0xf3:
			size = 4
		case b0 == 0xf4:
			size, lo, hi = 4, 0x80, 0x8f
		default:
			emitReplacement(&out, &invalid)
			i++
			continue
		}

		valid := 1
		for valid < size && i+valid < len(src) {
			c := src[i+valid]
			lo2, hi2 := byte(0x80), byte(0xbf)
			if valid == 1 {
				lo2, hi2 = lo, hi
			}
			if c < lo2 || c > hi2 {
				break
			}
			valid++
		}
		if valid < size {
			if valid == len(src)-i && !flush {
				// A structurally valid but incomplete sequence is the streaming state.
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			// Consume only the maximal valid subpart; the offending byte is decoded again.
			emitReplacement(&out, &invalid)
			i += valid
			continue
		}
		r, _ := utf8.DecodeRune(src[i : i+size])
		out.WriteRune(r)
		i += size
	}
	return out.String(), nil, invalid
}

func decodeUTF16WHATWG(src []byte, flush bool, little bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src) / 2)
	invalid := false
	unit := func(pos int) uint16 {
		if little {
			return uint16(src[pos]) | uint16(src[pos+1])<<8
		}
		return uint16(src[pos])<<8 | uint16(src[pos+1])
	}
	for i := 0; i < len(src); {
		if i+1 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			break
		}
		u := unit(i)
		if u < 0xd800 || u > 0xdfff {
			out.WriteRune(rune(u))
			i += 2
			continue
		}
		if u >= 0xdc00 {
			emitReplacement(&out, &invalid)
			i += 2
			continue
		}
		if i+3 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			// A high surrogate followed by the first byte of another code unit is
			// a single truncated end-of-queue error, not two independent errors.
			break
		}
		u2 := unit(i + 2)
		if u2 >= 0xdc00 && u2 <= 0xdfff {
			out.WriteRune(0x10000 + ((rune(u) - 0xd800) << 10) + rune(u2) - 0xdc00)
			i += 4
			continue
		}
		emitReplacement(&out, &invalid)
		i += 2
	}
	return out.String(), nil, invalid
}

func decodeXUserDefined(src []byte) (string, bool) {
	var out strings.Builder
	out.Grow(len(src))
	for _, b := range src {
		if b < 0x80 {
			out.WriteByte(b)
		} else {
			out.WriteRune(0xf780 + rune(b) - 0x80)
		}
	}
	return out.String(), false
}

func decodeSingleByteWHATWG(enc string, src []byte) (string, bool) {
	index := whatwgSingleByteIndexes[enc]
	if index == nil {
		return "", false
	}
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for _, b := range src {
		if b < 0x80 {
			out.WriteByte(b)
			continue
		}
		cp := index[b-0x80]
		if cp == 0 {
			emitReplacement(&out, &invalid)
		} else {
			out.WriteRune(rune(cp))
		}
	}
	return out.String(), invalid
}

// lookupPairError reports the replacement and consume count for a failed
// two-byte sequence. ASCII trail bytes are restored to the input, as the
// legacy decoder algorithms require.
func pairErrorConsume(trail byte) int {
	if trail < 0x80 {
		return 1
	}
	return 2
}

func decodeBig5WHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b := src[i]
		if b < 0x80 {
			out.WriteByte(b)
			i++
			continue
		}
		if b < 0x81 || b == 0xff {
			emitReplacement(&out, &invalid)
			i++
			continue
		}
		if i+1 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			break
		}
		t := src[i+1]
		var off int
		valid := true
		switch {
		case t >= 0x40 && t <= 0x7e:
			off = int(t) - 0x40
		case t >= 0xa1 && t <= 0xfe:
			off = int(t) - 0x62
		default:
			valid = false
		}
		if !valid {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(t)
			continue
		}
		p := int(b-0x81)*157 + off
		switch p {
		case 1133:
			out.WriteString("\u00ca\u0304")
			i += 2
			continue
		case 1135:
			out.WriteString("\u00ca\u030c")
			i += 2
			continue
		case 1164:
			out.WriteString("\u00ea\u0304")
			i += 2
			continue
		case 1166:
			out.WriteString("\u00ea\u030c")
			i += 2
			continue
		}
		if p >= len(whatwgBig5Decode) || whatwgBig5Decode[p] == 0 {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(t)
			continue
		}
		out.WriteRune(rune(whatwgBig5Decode[p]))
		i += 2
	}
	return out.String(), nil, invalid
}

func decodeShiftJISWHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b := src[i]
		switch {
		case b <= 0x80:
			out.WriteRune(rune(b))
			i++
			continue
		case b >= 0xa1 && b <= 0xdf:
			out.WriteRune(0xff61 + rune(b) - 0xa1)
			i++
			continue
		case !((b >= 0x81 && b <= 0x9f) || (b >= 0xe0 && b <= 0xfc)):
			emitReplacement(&out, &invalid)
			i++
			continue
		}
		if i+1 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			break
		}
		t := src[i+1]
		validTrail := (t >= 0x40 && t <= 0x7e) || (t >= 0x80 && t <= 0xfc)
		if !validTrail {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(t)
			continue
		}
		leadOffset, trailOffset := 0xc1, 0x41
		if b < 0xa0 {
			leadOffset = 0x81
		}
		if t < 0x7f {
			trailOffset = 0x40
		}
		p := int(b-byte(leadOffset))*188 + int(t) - trailOffset
		if p >= 8836 && p <= 10715 {
			out.WriteRune(0xe000 + rune(p) - 8836)
			i += 2
			continue
		}
		if p >= len(whatwgJIS0208Decode) || whatwgJIS0208Decode[p] == 0 {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(t)
			continue
		}
		out.WriteRune(rune(whatwgJIS0208Decode[p]))
		i += 2
	}
	return out.String(), nil, invalid
}

func decodeEUCJPWHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b := src[i]
		if b < 0x80 {
			out.WriteByte(b)
			i++
			continue
		}
		if b == 0x8e {
			if i+1 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), invalid
				}
				emitReplacement(&out, &invalid)
				break
			}
			t := src[i+1]
			if t >= 0xa1 && t <= 0xdf {
				out.WriteRune(0xff61 + rune(t) - 0xa1)
			} else {
				emitReplacement(&out, &invalid)
				i += pairErrorConsume(t)
				continue
			}
			i += 2
			continue
		}
		if b == 0x8f {
			avail := len(src) - i
			if avail < 3 {
				validPrefix := true
				if avail >= 2 && (src[i+1] < 0xa1 || src[i+1] > 0xfe) {
					validPrefix = false
				}
				if validPrefix && !flush {
					return out.String(), append([]byte(nil), src[i:]...), invalid
				}
			}
			if avail >= 2 && (src[i+1] < 0xa1 || src[i+1] > 0xfe) {
				emitReplacement(&out, &invalid)
				i += pairErrorConsume(src[i+1])
				continue
			}
			if avail >= 3 && (src[i+2] < 0xa1 || src[i+2] > 0xfe) {
				emitReplacement(&out, &invalid)
				if src[i+2] < 0x80 {
					i += 2 // an ASCII third byte is restored to the input
				} else {
					i += 3
				}
				continue
			}
			if avail < 3 {
				emitReplacement(&out, &invalid)
				break
			}
			p := int(src[i+1]-0xa1)*94 + int(src[i+2]-0xa1)
			if p >= len(whatwgJIS0212Decode) || whatwgJIS0212Decode[p] == 0 {
				emitReplacement(&out, &invalid)
			} else {
				out.WriteRune(rune(whatwgJIS0212Decode[p]))
			}
			i += 3
			continue
		}
		if b >= 0xa1 && b <= 0xfe {
			if i+1 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), invalid
				}
				emitReplacement(&out, &invalid)
				break
			}
			t := src[i+1]
			if t < 0xa1 || t > 0xfe {
				emitReplacement(&out, &invalid)
				i += pairErrorConsume(t)
				continue
			}
			p := int(b-0xa1)*94 + int(t-0xa1)
			if whatwgJIS0208Decode[p] == 0 {
				emitReplacement(&out, &invalid)
				i += pairErrorConsume(t)
			} else {
				out.WriteRune(rune(whatwgJIS0208Decode[p]))
				i += 2
			}
			continue
		}
		emitReplacement(&out, &invalid)
		i++
	}
	return out.String(), nil, invalid
}

func decodeEUCKRWHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b := src[i]
		if b < 0x80 {
			out.WriteByte(b)
			i++
			continue
		}
		if b < 0x81 || b == 0xff {
			emitReplacement(&out, &invalid)
			i++
			continue
		}
		if i+1 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			break
		}
		t := src[i+1]
		p := -1
		if t >= 0x41 && t <= 0xfe {
			p = int(b-0x81)*190 + int(t-0x41)
		}
		if p < 0 || p >= len(whatwgEUCKRDecode) || whatwgEUCKRDecode[p] == 0 {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(t)
			continue
		}
		out.WriteRune(rune(whatwgEUCKRDecode[p]))
		i += 2
	}
	return out.String(), nil, invalid
}

func gbkIndex(lead, trail byte) int {
	var off int
	if trail >= 0x40 && trail <= 0x7e {
		off = int(trail) - 0x40
	} else {
		off = int(trail) - 0x41
	}
	return int(lead-0x81)*190 + off
}

func gb18030RangeDecode(pointer int) rune {
	i := sort.Search(len(whatwgGB18030Ranges), func(i int) bool {
		return int(whatwgGB18030Ranges[i][0]) > pointer
	}) - 1
	if i < 0 {
		return '\ufffd'
	}
	return rune(int(whatwgGB18030Ranges[i][1]) + pointer - int(whatwgGB18030Ranges[i][0]))
}

func decodeGB18030WHATWG(src []byte, flush bool) (string, []byte, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	for i := 0; i < len(src); {
		b := src[i]
		if b < 0x80 {
			out.WriteByte(b)
			i++
			continue
		}
		if b == 0x80 {
			out.WriteRune(0x20ac)
			i++
			continue
		}
		if b == 0xff {
			emitReplacement(&out, &invalid)
			i++
			continue
		}
		if i+1 >= len(src) {
			if !flush {
				return out.String(), append([]byte(nil), src[i:]...), invalid
			}
			emitReplacement(&out, &invalid)
			break
		}
		c1 := src[i+1]
		if c1 >= 0x30 && c1 <= 0x39 {
			// A possible four-byte sequence. Structural failure consumes the lead
			// alone and replays every later byte; EOF consumes the whole fragment.
			if i+2 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), invalid
				}
				emitReplacement(&out, &invalid)
				break
			}
			c2 := src[i+2]
			if c2 < 0x81 || c2 > 0xfe {
				emitReplacement(&out, &invalid)
				i++
				continue
			}
			if i+3 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), invalid
				}
				emitReplacement(&out, &invalid)
				break
			}
			c3 := src[i+3]
			if c3 < 0x30 || c3 > 0x39 {
				emitReplacement(&out, &invalid)
				i++
				continue
			}
			pointer := ((int(b-0x81)*10+int(c1-0x30))*126+int(c2-0x81))*10 + int(c3-0x30)
			var r rune
			ok := false
			if pointer < 39420 {
				if pointer == 7457 {
					r = 0xe7c7
				} else {
					r = gb18030RangeDecode(pointer)
				}
				ok = true
			} else if pointer >= 189000 && pointer <= 1237575 {
				r, ok = rune(pointer-189000+0x10000), true
			}
			if !ok {
				emitReplacement(&out, &invalid)
			} else {
				out.WriteRune(r)
			}
			i += 4
			continue
		}

		validTrail := (c1 >= 0x40 && c1 <= 0x7e) || (c1 >= 0x80 && c1 <= 0xfe)
		if !validTrail {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(c1)
			continue
		}
		idx := gbkIndex(b, c1)
		if idx < 0 || idx >= len(whatwgGBKDecode) || whatwgGBKDecode[idx] == 0 {
			emitReplacement(&out, &invalid)
			i += pairErrorConsume(c1)
			continue
		}
		out.WriteRune(rune(whatwgGBKDecode[idx]))
		i += 2
	}
	return out.String(), nil, invalid
}

// ISO-2022-JP is the one stateful encoding in the Standard. Valid adjacent
// escape sequences are errors; producing any character clears that condition.
func decodeISO2022JPWHATWG(src []byte, flush bool, mode uint32, lastEsc bool) (string, []byte, uint32, bool, bool) {
	var out strings.Builder
	out.Grow(len(src))
	invalid := false
	emit := func(r rune) {
		out.WriteRune(r)
		lastEsc = false
	}
	emitErr := func() {
		emitReplacement(&out, &invalid)
		lastEsc = false
	}
	for i := 0; i < len(src); {
		b := src[i]
		if b == 0x1b {
			if i+1 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), mode, lastEsc, invalid
				}
				emitErr()
				i++
				continue
			}
			b1 := src[i+1]
			if b1 != 0x24 && b1 != 0x28 {
				emitErr()
				i++
				continue
			}
			if i+2 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), mode, lastEsc, invalid
				}
				emitErr()
				i++
				continue
			}
			b2 := src[i+2]
			newMode := uint32(0xffffffff)
			if b1 == 0x24 && (b2 == 0x40 || b2 == 0x42) {
				newMode = webencISOJIS0208
			} else if b1 == 0x28 {
				switch b2 {
				case 0x42:
					newMode = webencISOASCII
				case 0x4a:
					newMode = webencISORoman
				case 0x49:
					newMode = webencISOKatakana
				}
			}
			if newMode == 0xffffffff {
				emitErr()
				i++
				continue
			}
			if lastEsc {
				emitErr()
			}
			mode = newMode
			lastEsc = true
			i += 3
			continue
		}

		switch mode {
		case webencISOASCII, webencISORoman:
			if b == 0x0e || b == 0x0f || b >= 0x80 {
				emitErr()
			} else if mode == webencISORoman && b == 0x5c {
				emit(0x00a5)
			} else if mode == webencISORoman && b == 0x7e {
				emit(0x203e)
			} else {
				emit(rune(b))
			}
			i++
		case webencISOKatakana:
			if b >= 0x21 && b <= 0x5f {
				emit(0xff61 + rune(b) - 0x21)
			} else {
				emitErr()
			}
			i++
		default: // JIS X 0208 pairs
			if b < 0x21 || b > 0x7e {
				emitErr()
				i++
				continue
			}
			if i+1 >= len(src) {
				if !flush {
					return out.String(), append([]byte(nil), src[i:]...), mode, lastEsc, invalid
				}
				emitErr()
				i++
				continue
			}
			t := src[i+1]
			if t == 0x1b {
				emitErr()
				i++
				continue
			}
			if t < 0x21 || t > 0x7e {
				emitErr()
				i += 2
				continue
			}
			p := int(b-0x21)*94 + int(t-0x21)
			if p < len(whatwgJIS0208Decode) && whatwgJIS0208Decode[p] != 0 {
				emit(rune(whatwgJIS0208Decode[p]))
			} else {
				emitErr()
			}
			i += 2
		}
	}
	return out.String(), nil, mode, lastEsc, invalid
}

// --- UTF-8 encoding ---

func appendUTF8Rune(dst []byte, r rune) []byte {
	var buf [4]byte
	n := utf8.EncodeRune(buf[:], r)
	return append(dst, buf[:n]...)
}

// nextScalarValue returns the scalar value that starts at s[i] in the UTF-8
// form a JavaScript string has in Go, and the bytes it takes. The JavaScript
// layer replaces lone surrogates before calling; anything that still does not
// decode is U+FFFD, and a lone surrogate in WTF-8 counts as one.
func nextScalarValue(s string, i int) (rune, int) {
	r, size := utf8.DecodeRuneInString(s[i:])
	if r != utf8.RuneError || size > 1 {
		return r, size
	}
	if c := s[i]; c == 0xed && i+2 < len(s) && s[i+1] >= 0xa0 && s[i+1] <= 0xbf && s[i+2] >= 0x80 && s[i+2] <= 0xbf {
		return utf8.RuneError, 3
	}
	return utf8.RuneError, 1
}

// encodeUSVUTF8 returns the UTF-8 encoding of s as a scalar value string.
func encodeUSVUTF8(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if c := s[i]; c < 0x80 {
			out = append(out, c)
			i++
			continue
		}
		r, size := nextScalarValue(s, i)
		out = utf8.AppendRune(out, r)
		i += size
	}
	return out
}

func goWebEncodingEncode(args []any) (any, error) {
	if len(args) < 1 {
		return []byte{}, nil
	}
	s, _ := args[0].(string)
	return encodeUSVUTF8(s), nil
}

// goWebEncodingEncodeInto encodes as much of the string args[0] as fits in
// args[1] bytes and returns a Uint8Array whose first eight bytes are the
// big-endian counts of UTF-16 code units read and bytes written, followed by
// the bytes written. It stops at the first scalar value that does not fit, so
// a small destination costs no more than the bytes it takes.
func goWebEncodingEncodeInto(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("encodeInto: source and capacity required")
	}
	s, _ := args[0].(string)
	capacity := 0
	switch n := args[1].(type) {
	case float64:
		capacity = int(n)
	case int:
		capacity = n
	}
	out := make([]byte, 8, 8+max(0, min(capacity, len(s))))
	readUnits, written := 0, 0
	for i := 0; i < len(s); {
		r, size := nextScalarValue(s, i)
		n := utf8.RuneLen(r)
		if written+n > capacity {
			break
		}
		out = utf8.AppendRune(out, r)
		written += n
		readUnits++
		if r > 0xffff {
			readUnits++
		}
		i += size
	}
	out[0] = byte(readUnits >> 24)
	out[1] = byte(readUnits >> 16)
	out[2] = byte(readUnits >> 8)
	out[3] = byte(readUnits)
	out[4] = byte(written >> 24)
	out[5] = byte(written >> 16)
	out[6] = byte(written >> 8)
	out[7] = byte(written)
	return out, nil
}

func (r *Runtime) installWebEncoding() error {
	if err := r.registerFuncLocked("__go_webenc_label", goWebEncodingLabel); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_webenc_decode", goWebEncodingDecode); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_webenc_encode", goWebEncodingEncode); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_webenc_encodeinto", goWebEncodingEncodeInto); err != nil {
		return err
	}
	// JavaScriptCore's JIT converts UTF-8 in less time than a call into Go
	// that carries the bytes takes, at every size. Ekuma interprets the
	// conversion loops but calls Go cheaply, and Go is faster there from
	// about eight bytes up, so Go converts every encoding on Ekuma.
	return r.execLocked(webEncodingJSSource(r.Engine() != "ekuma"))
}

func (r *Runtime) installWebEncodingStreams() error {
	return r.execLocked(webEncodingStreamsJSSource())
}

//go:build !jsc

package ramune

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/hajimehoshi/ekuma"
)

// installNodeNativesLocked registers __go_node_natives, which the buffer
// bindings (nodebinding/string_bytes.js) call once to get Go versions of the
// loops over every byte or code unit of a buffer or string. Ekuma interprets
// these loops 10 to 50 times slower than JSC compiles them; in Go they run at
// memory speed. The JavaScript side validates every argument and passes only
// Uint8Arrays it made, with their lengths, so the functions trust them. The
// object is made on the first call, which happens only when the buffer module
// loads. JSC has no such functions: its JIT runs the JavaScript loops as fast.
func (r *Runtime) installNodeNativesLocked() error {
	var natives ekuma.Value
	made := false
	fn := r.vm.FuncOf("__go_node_natives", func(_ context.Context, _ ekuma.Value, _ []ekuma.Value) (any, error) {
		if !made {
			natives = r.vm.ValueOf(r.nodeNativeFuncs())
			made = true
		}
		return natives, nil
	})
	if err := r.vm.Global().Set(context.Background(), "__go_node_natives", fn); err != nil {
		return r.jsError("installNodeNatives", err)
	}
	return nil
}

// ekumaMaxStringBytes is Ekuma's limit on the length of a string, in bytes of
// its WTF-8 representation (MaxStringLength in its internal/storage). Go can
// make longer strings than JavaScript can, so the functions that return a
// string return false instead of one over the limit, and the JavaScript side
// throws ERR_STRING_TOO_LONG.
const ekumaMaxStringBytes = 1<<(27+3*(strconv.IntSize/64)) - 1

// jsString returns s, or false when s is too long for Ekuma.
func jsString(s string) any {
	if len(s) > ekumaMaxStringBytes {
		return false
	}
	return s
}

// errNativeArgs is thrown by a native called with the wrong arguments.
var errNativeArgs = errors.New("ramune: wrong arguments to a Node native")

// checkedNative makes f throw errNativeArgs, instead of panicking, when it
// gets fewer than arity arguments or a value of the wrong type: Ekuma's
// accessors (Value.Int, Value.Bool, CopyBytesToGo, CopyBytesToJS) panic with
// a *ekuma.ValueError for those. Any other panic goes on.
func checkedNative(arity int, f ekuma.Func) ekuma.Func {
	return func(ctx context.Context, this ekuma.Value, args []ekuma.Value) (result any, err error) {
		if len(args) < arity {
			return nil, errNativeArgs
		}
		defer func() {
			if p := recover(); p != nil {
				var ve *ekuma.ValueError
				if e, ok := p.(error); !ok || !errors.As(e, &ve) {
					panic(p)
				}
				result, err = nil, errNativeArgs
			}
		}()
		return f(ctx, this, args)
	}
}

// nodeNativeArity is the number of arguments each native takes.
var nodeNativeArity = map[string]int{
	"latin1Slice": 2, "asciiSlice": 2, "utf8Slice": 2, "ucs2Slice": 2,
	"utf8Write": 3, "latin1Write": 3, "ucs2Write": 3,
	"utf8Length": 1, "utf16LengthOfUtf8": 2, "isUtf8": 2, "isAscii": 2, "isLatin1": 1,
	"compare": 3, "indexOf": 6,
}

func (r *Runtime) nodeNativeFuncs() map[string]any {
	funcs := map[string]ekuma.Func{
		// latin1Slice(bytes, n): each byte as the code unit of the same value.
		"latin1Slice": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			b := goBytes(args[0], args[1].Int())
			return jsString(latin1String(b, 0xff)), nil
		},
		// asciiSlice(bytes, n): each byte with its high bit cleared.
		"asciiSlice": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			b := goBytes(args[0], args[1].Int())
			return jsString(latin1String(b, 0x7f)), nil
		},
		// utf8Slice(bytes, n): the WHATWG UTF-8 decode.
		"utf8Slice": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			b := goBytes(args[0], args[1].Int())
			if utf8.Valid(b) {
				return jsString(string(b)), nil
			}
			return jsString(string(appendUTF8Decoded(make([]byte, 0, len(b)+len(b)/2), b))), nil
		},
		// ucs2Slice(bytes, n): the UTF-16LE code units, or undefined when they
		// include an unpaired surrogate, which a Go string cannot hold.
		"ucs2Slice": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			b := goBytes(args[0], args[1].Int())
			units := make([]uint16, len(b)/2)
			for i := range units {
				units[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			}
			if !wellFormedUTF16(units) {
				return ekuma.Undefined(), nil
			}
			return jsString(string(utf16.Decode(units))), nil
		},
		// utf8Write(bytes, max, s): the UTF-8 of s, unpaired surrogates as
		// U+FFFD, as many whole characters as fit in max bytes.
		"utf8Write": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if args[2].Type() != ekuma.TypeString {
				return nil, errNativeArgs
			}
			s := args[2].String()
			n := min(max(args[1].Int(), 0), len(s))
			for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
				n--
			}
			return ekuma.CopyBytesToJS(args[0], []byte(s[:n])), nil
		},
		// latin1Write(bytes, n, s): the low byte of each of the first n code
		// units of the well-formed string s.
		"latin1Write": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if args[2].Type() != ekuma.TypeString {
				return nil, errNativeArgs
			}
			n := max(args[1].Int(), 0)
			s := args[2].String()
			out := make([]byte, 0, n)
			for _, c := range s {
				if len(out) == n {
					break
				}
				if c < 0x10000 {
					out = append(out, byte(c))
					continue
				}
				hi, lo := utf16.EncodeRune(c)
				out = append(out, byte(hi))
				if len(out) < n {
					out = append(out, byte(lo))
				}
			}
			return ekuma.CopyBytesToJS(args[0], out), nil
		},
		// ucs2Write(bytes, n, s): the first n/2 UTF-16LE code units of the
		// well-formed string s.
		"ucs2Write": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if args[2].Type() != ekuma.TypeString {
				return nil, errNativeArgs
			}
			n := max(args[1].Int(), 0) &^ 1
			s := args[2].String()
			out := make([]byte, 0, n)
			for _, c := range s {
				if len(out) == n {
					break
				}
				if c < 0x10000 {
					out = append(out, byte(c), byte(c>>8))
					continue
				}
				hi, lo := utf16.EncodeRune(c)
				out = append(out, byte(hi), byte(hi>>8))
				if len(out) < n {
					out = append(out, byte(lo), byte(lo>>8))
				}
			}
			return ekuma.CopyBytesToJS(args[0], out), nil
		},
		// utf8Length(s): the UTF-8 length of s with 3 bytes for an unpaired
		// surrogate, which is the length of String's U+FFFD replacement.
		"utf8Length": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if args[0].Type() != ekuma.TypeString {
				return nil, errNativeArgs
			}
			return len(args[0].String()), nil
		},
		// utf16LengthOfUtf8(bytes, n): the code units of the WHATWG decode.
		"utf16LengthOfUtf8": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			return utf16LengthOfUTF8(goBytes(args[0], args[1].Int())), nil
		},
		"isUtf8": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			return utf8.Valid(goBytes(args[0], args[1].Int())), nil
		},
		"isAscii": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			for _, c := range goBytes(args[0], args[1].Int()) {
				if c >= 0x80 {
					return false, nil
				}
			}
			return true, nil
		},
		// isLatin1(s): whether every code unit of s is at most 0xFF. An
		// unpaired surrogate reads as U+FFFD, which is above it as well.
		"isLatin1": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			if args[0].Type() != ekuma.TypeString {
				return nil, errNativeArgs
			}
			for _, c := range args[0].String() {
				if c > 0xff {
					return false, nil
				}
			}
			return true, nil
		},
		// compare(a, b, n): memcmp of n bytes as -1, 0 or 1.
		"compare": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			n := args[2].Int()
			return bytes.Compare(goBytes(args[0], n), goBytes(args[1], n)), nil
		},
		// indexOf(hay, hayLength, needle, needleLength, start, isForward):
		// nbytes::SearchString, the first match at or after start or the last
		// at or before it, or -1.
		"indexOf": func(_ context.Context, _ ekuma.Value, args []ekuma.Value) (any, error) {
			hay := goBytes(args[0], args[1].Int())
			needle := goBytes(args[2], args[3].Int())
			start := min(max(args[4].Int(), 0), len(hay))
			if len(hay) < len(needle) {
				return -1, nil
			}
			if args[5].Bool() {
				if start > len(hay)-len(needle) {
					return -1, nil
				}
				i := bytes.Index(hay[start:], needle)
				if i < 0 {
					return -1, nil
				}
				return start + i, nil
			}
			last := min(start, len(hay)-len(needle))
			return bytes.LastIndex(hay[:last+len(needle)], needle), nil
		},
	}
	out := make(map[string]any, len(funcs)+1)
	for name, f := range funcs {
		arity, ok := nodeNativeArity[name]
		if !ok {
			panic("ramune: no arity for the Node native " + name)
		}
		out[name] = r.vm.FuncOf(name, checkedNative(arity, f))
	}
	// The kStringMaxLength of buffer.constants: the longest string of code
	// units that are each one byte in WTF-8.
	out["kStringMaxLength"] = ekumaMaxStringBytes
	return out
}

// goBytes copies the first n bytes of the Uint8Array v.
func goBytes(v ekuma.Value, n int) []byte {
	b := make([]byte, max(n, 0))
	return b[:ekuma.CopyBytesToGo(b, v)]
}

// latin1String returns the string whose code units are the bytes of b, each
// masked with mask. ASCII bytes are their own UTF-8, whatever the mask.
func latin1String(b []byte, mask byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		c &= mask
		if c < 0x80 {
			out = append(out, c)
		} else {
			out = append(out, 0xc0|c>>6, 0x80|c&0x3f)
		}
	}
	return string(out)
}

// wellFormedUTF16 reports whether units has no unpaired surrogate.
func wellFormedUTF16(units []uint16) bool {
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u < 0xd800 || u > 0xdfff:
		case u <= 0xdbff && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff:
			i++
		default:
			return false
		}
	}
	return true
}

// utf8Sequence reads the UTF-8 sequence at the start of b as the WHATWG
// decoder does. It returns the code point and the length of the sequence, or
// ok false and the length of the maximal subpart of an ill-formed sequence,
// which the decoder replaces with one U+FFFD.
func utf8Sequence(b []byte) (cp rune, n int, ok bool) {
	c := b[0]
	var need int
	lower, upper := byte(0x80), byte(0xbf)
	switch {
	case c < 0x80:
		return rune(c), 1, true
	case c >= 0xc2 && c <= 0xdf:
		need, cp = 1, rune(c&0x1f)
	case c >= 0xe0 && c <= 0xef:
		if c == 0xe0 {
			lower = 0xa0
		} else if c == 0xed {
			upper = 0x9f
		}
		need, cp = 2, rune(c&0x0f)
	case c >= 0xf0 && c <= 0xf4:
		if c == 0xf0 {
			lower = 0x90
		} else if c == 0xf4 {
			upper = 0x8f
		}
		need, cp = 3, rune(c&0x07)
	default:
		return 0, 1, false
	}
	for i := 1; i <= need; i++ {
		if i >= len(b) || b[i] < lower || b[i] > upper {
			return 0, i, false
		}
		cp = cp<<6 | rune(b[i]&0x3f)
		lower, upper = 0x80, 0xbf
	}
	return cp, need + 1, true
}

// appendUTF8Decoded appends the WHATWG UTF-8 decode of b, as UTF-8.
func appendUTF8Decoded(dst, b []byte) []byte {
	for len(b) > 0 {
		_, n, ok := utf8Sequence(b)
		if ok {
			dst = append(dst, b[:n]...)
		} else {
			dst = utf8.AppendRune(dst, utf8.RuneError)
		}
		b = b[n:]
	}
	return dst
}

// utf16LengthOfUTF8 returns the number of UTF-16 code units in the WHATWG
// UTF-8 decode of b.
func utf16LengthOfUTF8(b []byte) int {
	units := 0
	for len(b) > 0 {
		if b[0] < 0x80 {
			units++
			b = b[1:]
			continue
		}
		cp, n, ok := utf8Sequence(b)
		if ok && cp >= 0x10000 {
			units += 2
		} else {
			units++
		}
		b = b[n:]
	}
	return units
}

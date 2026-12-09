// The natives of Node.js v26.14.0's internalBinding('url') and
// internalBinding('encoding_binding') (src/node_url.cc, src/encoding_binding.cc)
// over the runtime's WHATWG URL parser (weburl.go), where Node.js uses ada.
//
// idnaToUnicode and punycodeToRunes are translated from ada 4.0.0
// (https://github.com/ada-url/ada), which Node.js v26.14.0 bundles:
//
// Copyright 2023 Yagiz Nizipli and Daniel Lemire
//
// Permission is hereby granted, free of charge, to any person obtaining a copy of
// this software and associated documentation files (the "Software"), to deal in
// the Software without restriction, including without limitation the rights to
// use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
// the Software, and to permit persons to whom the Software is furnished to do so,
// subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
// FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
// COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
// IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
// CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

package ramune

import (
	"fmt"
	"strings"
)

// goNodeURL is __go_node_url(op, ...), what nodebinding/url.js,
// nodebinding/encoding_binding.js and the runtime's internal/url
// (nodecompat.go) ask of Node.js's C++:
//
//   - ("domainToASCII", domain), ("domainToUnicode", domain): node_url.cc's
//     DomainToASCII and DomainToUnicode; "" where domain is not one.
//   - ("toASCII", domain), ("toUnicode", domain): encoding_binding.cc's
//     ToASCII (ada::idna::to_ascii, "" where it fails) and ToUnicode.
//   - ("format", href, fragment, unicode, search, auth): node_url.cc's
//     Format; null where href is not a URL, which Node.js never expects.
//   - ("fileHostname", href, hostname): the file URL href once its hostname
//     is set to hostname, as node_url.cc's PathToFileURL sets a UNC path's;
//     null where href is not a file URL, "" where the setter fails.
//   - ("encodePathChars", path, windows): "file://" and path as
//     node_url.cc's EncodePathChars gives it to the URL parser in
//     PathToFileURL (encodeFilePathChars).
func goNodeURL(args []any) (any, error) {
	op, _ := goFuncArg(args, 0).(string)
	input, _ := goFuncArg(args, 1).(string)
	switch op {
	case "domainToASCII":
		if host, ok := nodeURLHostname(input); ok {
			return host, nil
		}
		return "", nil
	case "domainToUnicode":
		if host, ok := nodeURLHostname(input); ok {
			return idnaToUnicode(host), nil
		}
		return "", nil
	case "toASCII":
		return idnaToASCII(input), nil
	case "toUnicode":
		return idnaToUnicode(input), nil
	case "format":
		fragment, _ := goFuncArg(args, 2).(bool)
		unicode, _ := goFuncArg(args, 3).(bool)
		search, _ := goFuncArg(args, 4).(bool)
		auth, _ := goFuncArg(args, 5).(bool)
		href, ok := nodeURLFormat(input, fragment, unicode, search, auth)
		if !ok {
			return nil, nil
		}
		return href, nil
	case "fileHostname":
		hostname, _ := goFuncArg(args, 2).(string)
		u, err := parseWhatwgURL(input, nil)
		if err != nil || u.scheme != "file" {
			return nil, nil
		}
		if !parseURLStateOverride(hostname, u, stateHostname) {
			return "", nil
		}
		return u.serialize(), nil
	case "encodePathChars":
		windows, _ := goFuncArg(args, 2).(bool)
		return encodeFilePathChars(input, windows), nil
	}
	return nil, fmt.Errorf("__go_node_url: unknown operation %q", op)
}

// filePathEscapes are the characters node_url.cc's EncodePathChars
// percent-encodes: those RFC 1738 calls unsafe in a URL that the URL
// parser would not encode or would take as a delimiter.
var filePathEscapes = [256]string{
	0: "%00", '\t': "%09", '\n': "%0A", '\r': "%0D", ' ': "%20", '"': "%22", '#': "%23", '%': "%25",
	'?': "%3F", '[': "%5B", '\\': "%5C", ']': "%5D", '^': "%5E", '|': "%7C", '~': "%7E",
}

// encodeFilePathChars is "file://" and path with node_url.cc's
// EncodePathChars applied, the href PathToFileURL gives the URL parser: the
// escapes above, and on Windows each backslash a slash. Only ASCII is
// escaped, so the bytes of other characters' UTF-8 pass as they are, and
// the parser percent-encodes them.
func encodeFilePathChars(path string, windows bool) string {
	var b strings.Builder
	b.Grow(len("file://") + len(path) + 8)
	b.WriteString("file://")
	for i := 0; i < len(path); i++ {
		c := path[i]
		if windows && c == '\\' {
			b.WriteByte('/')
			continue
		}
		if escape := filePathEscapes[c]; escape != "" {
			b.WriteString(escape)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// nodeURLHostname is node_url.cc's way to take a domain: the hostname of
// ws://x once ada's set_hostname is given input, and whether it took it,
// which the WHATWG hostname setter does not tell. A special scheme's
// hostname state ends the domain at /, \, ? or #, so example.com/path is
// example.com.
func nodeURLHostname(input string) (string, bool) {
	if input == "" {
		return "", false
	}
	u, err := parseWhatwgURL("ws://x", nil)
	if err != nil {
		return "", false
	}
	if !parseURLStateOverride(input, u, stateHostname) {
		return "", false
	}
	return u.host, true
}

// nodeURLFormat is node_url.cc's Format: href without the components
// url.format() leaves out, which ada clears as they are, without the URL's
// setters, and with its host's labels decoded (idnaToUnicode) for unicode.
func nodeURLFormat(href string, fragment, unicode, search, auth bool) (string, bool) {
	u, err := parseWhatwgURL(href, nil)
	if err != nil {
		return "", false
	}
	if !fragment {
		u.fragment, u.hasFragment = "", false
	}
	if unicode && u.hasHost {
		u.host = idnaToUnicode(u.host)
	}
	if !search {
		u.query, u.hasQuery = "", false
	}
	if !auth {
		u.username, u.password = "", ""
	}
	return u.serialize(), true
}

// idnaMaxDomainBytes is ada's max_domain_input_bytes: to_ascii fails for a
// longer domain, and to_unicode returns it as it is.
const idnaMaxDomainBytes = 16384

// idnaToASCII is ada::idna::to_ascii: UTS #46 ToASCII with the WHATWG URL
// Standard's options, which the runtime's host parser uses (urlIDNAProfile),
// or "" where that fails. It does not reject the forbidden domain code
// points, which ada's host parser does.
func idnaToASCII(input string) string {
	if len(input) > idnaMaxDomainBytes {
		return ""
	}
	ascii, err := urlIDNAProfile.ToASCII(input)
	if err != nil {
		return ""
	}
	return ascii
}

// idnaToUnicode is ada::idna::to_unicode: UTS #46 ToUnicode, which never
// fails. An ASCII label that begins with "xn--" becomes the label its
// Punycode encodes (punycodeToRunes), unless that is ASCII, or UTS #46
// processing would change it, or it is not a valid label: ada checks those
// with its own tables, the runtime with its host parser's profile. Every
// other label stays as it is, and so does a domain over idnaMaxDomainBytes.
func idnaToUnicode(input string) string {
	if len(input) > idnaMaxDomainBytes {
		return input
	}
	labels := strings.Split(input, ".")
	for i, label := range labels {
		if !strings.HasPrefix(label, "xn--") || !isASCIIBytes(label) {
			continue
		}
		decoded, ok := punycodeToRunes(label[4:])
		if !ok || !stableUnicodeLabel(decoded) {
			continue
		}
		labels[i] = string(decoded)
	}
	return strings.Join(labels, ".")
}

// stableUnicodeLabel reports whether label is one ada::idna::to_unicode
// takes from Punycode: not all ASCII, valid code points, and unchanged and
// valid under UTS #46 mapping, normalization and label validation.
func stableUnicodeLabel(label []rune) bool {
	ascii := true
	for _, r := range label {
		if r > 0x10FFFF || (r >= 0xD800 && r <= 0xDFFF) {
			return false
		}
		if r >= 0x80 {
			ascii = false
		}
	}
	if ascii {
		return false
	}
	s := string(label)
	mapped, err := urlIDNAProfile.ToUnicode(s)
	return err == nil && mapped == s
}

func isASCIIBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// punycodeToRunes is ada::idna::punycode_to_utf32: the code points the
// Punycode input (RFC 3492, without the "xn--" prefix) encodes. Its digits
// are lowercase letters and decimal digits. It fails where input is not
// Punycode, where a value overflows 31 bits, and where the label decodes to
// one that begins with "xn--" (whatwg/url#803).
func punycodeToRunes(input string) ([]rune, bool) {
	const (
		base        = 36
		tmin        = 1
		tmax        = 26
		initialBias = 72
		initialN    = 128
	)
	out := make([]rune, 0, len(input))
	n := uint32(initialN)
	i := int32(0)
	bias := int32(initialBias)
	if end := strings.LastIndexByte(input, '-'); end >= 0 {
		for j := 0; j < end; j++ {
			if input[j] >= 0x80 {
				return nil, false
			}
			out = append(out, rune(input[j]))
		}
		input = input[end+1:]
	}
	for len(input) > 0 {
		oldi := i
		w := int32(1)
		for k := int32(base); ; k += base {
			if len(input) == 0 {
				return nil, false
			}
			digit := punycodeDigit(input[0])
			input = input[1:]
			if digit < 0 {
				return nil, false
			}
			if digit > (0x7fffffff-i)/w {
				return nil, false
			}
			i += digit * w
			t := k - bias
			if k <= bias {
				t = tmin
			} else if k >= bias+tmax {
				t = tmax
			}
			if digit < t {
				break
			}
			if w > 0x7fffffff/(base-t) {
				return nil, false
			}
			w *= base - t
		}
		written := int32(len(out))
		bias = punycodeAdapt(i-oldi, written+1, oldi == 0)
		if i/(written+1) > int32(0x7fffffff-n) {
			return nil, false
		}
		n += uint32(i / (written + 1))
		i %= written + 1
		if n < 0x80 {
			return nil, false
		}
		out = append(out, 0)
		copy(out[i+1:], out[i:])
		out[i] = rune(n)
		i++
	}
	if len(out) >= 4 && out[0] == 'x' && out[1] == 'n' && out[2] == '-' && out[3] == '-' {
		return nil, false
	}
	return out, true
}

// punycodeDigit is ada's char_to_digit_value: a to z are 0 to 25, 0 to 9
// are 26 to 35, and anything else, an uppercase letter too, is -1.
func punycodeDigit(c byte) int32 {
	switch {
	case c >= 'a' && c <= 'z':
		return int32(c - 'a')
	case c >= '0' && c <= '9':
		return int32(c-'0') + 26
	}
	return -1
}

// punycodeAdapt is RFC 3492's bias adaptation.
func punycodeAdapt(d, n int32, firstTime bool) int32 {
	const (
		base = 36
		tmin = 1
		tmax = 26
		skew = 38
		damp = 700
	)
	if firstTime {
		d /= damp
	} else {
		d /= 2
	}
	d += d / n
	k := int32(0)
	for d > ((base-tmin)*tmax)/2 {
		d /= base - tmin
		k += base
	}
	return k + ((base-tmin+1)*d)/(d+skew)
}

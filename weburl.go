package ramune

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

type urlEncodeSet int

const (
	urlEncodeC0 urlEncodeSet = iota
	urlEncodeFragment
	urlEncodeQuery
	urlEncodeSpecialQuery
	urlEncodePath
	urlEncodeUserinfo
)

func urlNeedsPercentEncode(r rune, set urlEncodeSet) bool {
	if r <= 0x1f || r > 0x7e {
		return true
	}
	switch set {
	case urlEncodeC0:
		return false
	case urlEncodeFragment:
		switch r {
		case ' ', '"', '<', '>', '`':
			return true
		}
	case urlEncodeQuery:
		switch r {
		case ' ', '"', '#', '<', '>':
			return true
		}
	case urlEncodeSpecialQuery:
		switch r {
		case ' ', '"', '#', '<', '>', '\'':
			return true
		}
	case urlEncodePath:
		switch r {
		case ' ', '"', '#', '<', '>', '?', '^', '`', '{', '}':
			return true
		}
	case urlEncodeUserinfo:
		switch r {
		case ' ', '"', '#', '<', '>', '?', '^', '`', '{', '}', '/', ':', ';', '=', '@', '[', '\\', ']', '|':
			return true
		}
	}
	return false
}

const urlHexUpper = "0123456789ABCDEF"

func appendPercentEncodedRune(b *strings.Builder, r rune, set urlEncodeSet) {
	if !urlNeedsPercentEncode(r, set) {
		b.WriteRune(r)
		return
	}
	var buf [utf8.UTFMax]byte
	n := utf8.EncodeRune(buf[:], r)
	for _, c := range buf[:n] {
		b.WriteByte('%')
		b.WriteByte(urlHexUpper[c>>4])
		b.WriteByte(urlHexUpper[c&15])
	}
}

func percentEncodeString(s string, set urlEncodeSet) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		appendPercentEncodedRune(&b, r, set)
	}
	return b.String()
}

func urlHexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func percentDecodeUTF8(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if hi, ok := urlHexValue(s[i+1]); ok {
				if lo, ok := urlHexValue(s[i+2]); ok {
					out = append(out, hi<<4|lo)
					i += 2
					continue
				}
			}
		}
		out = append(out, s[i])
	}
	return utf8ReplacementDecode(out)
}

func utf8ReplacementDecode(input []byte) string {
	var out strings.Builder
	out.Grow(len(input))
	for len(input) > 0 {
		r, size := utf8.DecodeRune(input)
		if r == utf8.RuneError && size == 1 {
			out.WriteRune('\uFFFD')
			input = input[1:]
			continue
		}
		out.WriteRune(r)
		input = input[size:]
	}
	return out.String()
}

func formDecode(s string) string {
	return percentDecodeUTF8(strings.ReplaceAll(s, "+", " "))
}

func formParsePairs(s string) []any {
	pairs := make([]any, 0)
	for _, piece := range strings.Split(s, "&") {
		if piece == "" {
			continue
		}
		name, value, found := strings.Cut(piece, "=")
		if !found {
			value = ""
		}
		pairs = append(pairs, []any{formDecode(name), formDecode(value)})
	}
	return pairs
}

func isSpecialScheme(scheme string) bool {
	switch scheme {
	case "ftp", "file", "http", "https", "ws", "wss":
		return true
	}
	return false
}

func defaultPortForScheme(scheme string) (int, bool) {
	switch scheme {
	case "ftp":
		return 21, true
	case "http", "ws":
		return 80, true
	case "https", "wss":
		return 443, true
	}
	return 0, false
}

type webURL struct {
	scheme      string
	username    string
	password    string
	host        string
	hasHost     bool
	port        int
	hasPort     bool
	path        []string
	opaquePath  string
	opaque      bool
	query       string
	hasQuery    bool
	fragment    string
	hasFragment bool
}

func copyStringSlice(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func (u *webURL) clone() *webURL {
	if u == nil {
		return nil
	}
	out := *u
	out.path = copyStringSlice(u.path)
	return &out
}

func (u *webURL) copyFrom(other *webURL) {
	if other == nil {
		return
	}
	*u = *other.clone()
	u.fragment = ""
	u.hasFragment = false
}

func (u *webURL) special() bool { return isSpecialScheme(u.scheme) }

func (u *webURL) includesCredentials() bool { return u.username != "" || u.password != "" }

func (u *webURL) cannotHaveUsernamePasswordPort() bool {
	return !u.hasHost || u.host == "" || u.scheme == "file"
}

func isASCIIAlpha(r rune) bool        { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }
func isASCIIDigit(r rune) bool        { return r >= '0' && r <= '9' }
func isASCIIAlphanumeric(r rune) bool { return isASCIIAlpha(r) || isASCIIDigit(r) }

func lowerASCII(r rune) rune {
	if r >= 'A' && r <= 'Z' {
		return r + ('a' - 'A')
	}
	return r
}

func isWindowsDriveLetter(s string) bool {
	if len(s) != 2 {
		return false
	}
	r0 := rune(s[0])
	return isASCIIAlpha(r0) && (s[1] == ':' || s[1] == '|')
}

func isNormalizedWindowsDriveLetter(s string) bool {
	return len(s) == 2 && isASCIIAlpha(rune(s[0])) && s[1] == ':'
}

func startsWindowsDriveLetter(input []rune, pos int) bool {
	if pos+1 >= len(input) || !isASCIIAlpha(input[pos]) || (input[pos+1] != ':' && input[pos+1] != '|') {
		return false
	}
	if pos+2 >= len(input) {
		return true
	}
	switch input[pos+2] {
	case '/', '\\', '?', '#':
		return true
	}
	return false
}

func isSingleDotSegment(s string) bool {
	s = strings.ToLower(s)
	return s == "." || s == "%2e"
}

func isDoubleDotSegment(s string) bool {
	s = strings.ToLower(s)
	return s == ".." || s == ".%2e" || s == "%2e." || s == "%2e%2e"
}

func (u *webURL) shortenPath() {
	if len(u.path) == 0 {
		return
	}
	if u.scheme == "file" && len(u.path) == 1 && isNormalizedWindowsDriveLetter(u.path[0]) {
		return
	}
	u.path = u.path[:len(u.path)-1]
}

func (u *webURL) pathname() string {
	if u.opaque {
		return u.opaquePath
	}
	var b strings.Builder
	for _, segment := range u.path {
		b.WriteByte('/')
		b.WriteString(segment)
	}
	if len(u.path) == 0 && u.hasHost && u.special() {
		return "/"
	}
	return b.String()
}

func (u *webURL) serializedPath() string {
	if u.opaque {
		return u.opaquePath
	}
	var b strings.Builder
	if !u.hasHost && len(u.path) > 1 && u.path[0] == "" {
		b.WriteString("/.")
	}
	for _, segment := range u.path {
		b.WriteByte('/')
		b.WriteString(segment)
	}
	if len(u.path) == 0 && u.hasHost && u.special() {
		b.WriteByte('/')
	}
	return b.String()
}

func (u *webURL) serialize() string {
	var b strings.Builder
	b.WriteString(u.scheme)
	b.WriteByte(':')
	if u.hasHost {
		b.WriteString("//")
		if u.includesCredentials() {
			b.WriteString(u.username)
			if u.password != "" {
				b.WriteByte(':')
				b.WriteString(u.password)
			}
			b.WriteByte('@')
		}
		b.WriteString(u.host)
		if u.hasPort {
			fmt.Fprintf(&b, ":%d", u.port)
		}
	}
	b.WriteString(u.serializedPath())
	if u.hasQuery {
		b.WriteByte('?')
		b.WriteString(u.query)
	}
	if u.hasFragment {
		b.WriteByte('#')
		b.WriteString(u.fragment)
	}
	return b.String()
}

func (u *webURL) origin() string {
	if u.scheme == "blob" {
		inner, err := parseWhatwgURL(u.opaquePath, nil)
		if err != nil {
			return "null"
		}
		if inner.scheme != "http" && inner.scheme != "https" {
			return "null"
		}
		return inner.tupleOrigin()
	}
	switch u.scheme {
	case "ftp", "http", "https", "ws", "wss":
		return u.tupleOrigin()
	}
	return "null"
}

func (u *webURL) tupleOrigin() string {
	if !u.hasHost {
		return "null"
	}
	var b strings.Builder
	b.WriteString(u.scheme)
	b.WriteString("://")
	b.WriteString(u.host)
	if u.hasPort {
		fmt.Fprintf(&b, ":%d", u.port)
	}
	return b.String()
}

// webURLRecordSeparator joins the fields of a URL record that crosses to
// JavaScript as one string. No field contains it: the parser percent-encodes
// every C0 control in every component, and a scheme or port has none.
const webURLRecordSeparator = "\x01"

// webURLRecordFields is the number of fields encode writes.
const webURLRecordFields = 12

// encode returns u as one string for the JavaScript URL class: flags (h:
// host, p: port, o: opaque path, q: query, f: fragment), scheme, username,
// password, host, port, path, query, fragment, and then the href, origin and
// pathname getters' values. The path is the opaque path, or "/" before each
// segment; no segment contains "/", which ends one in the parser. One string
// takes a single conversion where an object takes one per field.
func (u *webURL) encode() string {
	flags := make([]byte, 0, 5)
	if u.hasHost {
		flags = append(flags, 'h')
	}
	if u.hasPort {
		flags = append(flags, 'p')
	}
	path := u.opaquePath
	if u.opaque {
		flags = append(flags, 'o')
	} else {
		var b strings.Builder
		for _, segment := range u.path {
			b.WriteByte('/')
			b.WriteString(segment)
		}
		path = b.String()
	}
	if u.hasQuery {
		flags = append(flags, 'q')
	}
	if u.hasFragment {
		flags = append(flags, 'f')
	}
	port := ""
	if u.hasPort {
		port = strconv.Itoa(u.port)
	}
	return strings.Join([]string{
		string(flags), u.scheme, u.username, u.password, u.host, port, path,
		u.query, u.fragment, u.serialize(), u.origin(), u.pathname(),
	}, webURLRecordSeparator)
}

// decodeWebURLRecord is the inverse of encode; the getter values it ignores.
func decodeWebURLRecord(s string) (*webURL, bool) {
	f := strings.Split(s, webURLRecordSeparator)
	if len(f) != webURLRecordFields {
		return nil, false
	}
	flags := f[0]
	u := &webURL{scheme: f[1], username: f[2], password: f[3]}
	if strings.IndexByte(flags, 'h') >= 0 {
		u.host, u.hasHost = f[4], true
	}
	if strings.IndexByte(flags, 'p') >= 0 {
		port, err := strconv.Atoi(f[5])
		if err != nil {
			return nil, false
		}
		u.port, u.hasPort = port, true
	}
	if strings.IndexByte(flags, 'o') >= 0 {
		u.opaquePath, u.opaque = f[6], true
	} else if f[6] != "" {
		if f[6][0] != '/' {
			return nil, false
		}
		u.path = strings.Split(f[6][1:], "/")
	}
	if strings.IndexByte(flags, 'q') >= 0 {
		u.query, u.hasQuery = f[7], true
	}
	if strings.IndexByte(flags, 'f') >= 0 {
		u.fragment, u.hasFragment = f[8], true
	}
	return u, true
}

var urlIDNAProfile = idna.New(
	idna.MapForLookup(),
	idna.StrictDomainName(false),
	idna.CheckHyphens(false),
	idna.CheckJoiners(true),
	idna.VerifyDNSLength(false),
	idna.BidiRule(),
	idna.Transitional(false),
)

func isForbiddenHostCodePoint(r rune) bool {
	if r == 0x00 || r == 0x09 || r == 0x0a || r == 0x0d || r == ' ' {
		return true
	}
	switch r {
	case '#', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|':
		return true
	}
	return false
}

func isForbiddenDomainCodePoint(r rune) bool {
	if r <= 0x1f || r == 0x7f || r == '%' {
		return true
	}
	switch r {
	case 0x00, 0x09, 0x0a, 0x0d, ' ', '#', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|':
		return true
	}
	return false
}

func parseIPv4Number(input string) (uint64, bool) {
	if input == "" {
		return 0, false
	}
	radix := uint64(10)
	digits := input
	if len(input) >= 2 && input[0] == '0' && (input[1] == 'x' || input[1] == 'X') {
		radix = 16
		digits = input[2:]
	} else if len(input) >= 2 && input[0] == '0' {
		radix = 8
		digits = input[1:]
	}
	if digits == "" {
		return 0, true
	}
	var n uint64
	for i := 0; i < len(digits); i++ {
		v, ok := urlHexValue(digits[i])
		if !ok || uint64(v) >= radix {
			return 0, false
		}
		n = n*radix + uint64(v)
		if n > 0xffffffff {
			return 0, false
		}
	}
	return n, true
}

func splitIPv4Parts(input string) []string {
	parts := strings.Split(input, ".")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

func domainEndsInNumber(input string) bool {
	parts := splitIPv4Parts(input)
	if len(parts) == 0 {
		return false
	}
	last := parts[len(parts)-1]
	if last == "" {
		return false
	}
	allDigits := true
	for i := 0; i < len(last); i++ {
		if last[i] < '0' || last[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return true
	}
	if len(last) >= 2 && last[0] == '0' && (last[1] == 'x' || last[1] == 'X') {
		for i := 2; i < len(last); i++ {
			if _, ok := urlHexValue(last[i]); !ok {
				return false
			}
		}
		return true
	}
	return false
}

func parseIPv4(input string) (string, error) {
	parts := splitIPv4Parts(input)
	if len(parts) > 4 {
		return "", fmt.Errorf("too many IPv4 parts")
	}
	numbers := make([]uint64, len(parts))
	for i, part := range parts {
		n, ok := parseIPv4Number(part)
		if !ok {
			return "", fmt.Errorf("invalid IPv4 number")
		}
		if i < len(parts)-1 && n > 255 {
			return "", fmt.Errorf("IPv4 part out of range")
		}
		numbers[i] = n
	}
	if len(numbers) == 0 {
		return "", fmt.Errorf("empty IPv4 address")
	}
	last := numbers[len(numbers)-1]
	limit := uint64(1) << uint(8*(5-len(numbers)))
	if last >= limit {
		return "", fmt.Errorf("IPv4 last part out of range")
	}
	value := last
	for i, n := range numbers[:len(numbers)-1] {
		value += n << uint(8*(3-i))
	}
	return fmt.Sprintf("%d.%d.%d.%d", value>>24&0xff, value>>16&0xff, value>>8&0xff, value&0xff), nil
}

func serializeIPv6(addr netip.Addr) string {
	bytes := addr.As16()
	pieces := make([]uint16, 8)
	for i := range pieces {
		pieces[i] = uint16(bytes[2*i])<<8 | uint16(bytes[2*i+1])
	}
	bestStart, bestLen := -1, 0
	for i := 0; i < 8; {
		if pieces[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && pieces[j] == 0 {
			j++
		}
		if j-i > bestLen {
			bestStart, bestLen = i, j-i
		}
		i = j
	}
	if bestLen < 2 {
		bestStart, bestLen = -1, 0
	}
	var b strings.Builder
	for i := 0; i < 8; i++ {
		if i == bestStart {
			b.WriteString("::")
			i += bestLen - 1
			continue
		}
		if b.Len() > 0 && !strings.HasSuffix(b.String(), ":") {
			b.WriteByte(':')
		}
		fmt.Fprintf(&b, "%x", pieces[i])
	}
	return b.String()
}

func parseIPv6Host(input string) (string, error) {
	if !strings.HasPrefix(input, "[") || !strings.HasSuffix(input, "]") {
		return "", fmt.Errorf("IPv6 host must be bracketed")
	}
	inside := input[1 : len(input)-1]
	if strings.ContainsAny(inside, "%") {
		return "", fmt.Errorf("IPv6 zones are not supported")
	}
	addr, err := netip.ParseAddr(inside)
	if err != nil || !addr.Is6() {
		return "", fmt.Errorf("invalid IPv6 host")
	}
	return "[" + serializeIPv6(addr) + "]", nil
}

func parseOpaqueHost(input string) (string, error) {
	for _, r := range input {
		if isForbiddenHostCodePoint(r) {
			return "", fmt.Errorf("forbidden host code point")
		}
	}
	return percentEncodeString(input, urlEncodeC0), nil
}

// parseDomain is the URL Standard's domain parser with beStrict false. An
// ASCII domain is returned ASCII-lowercased whatever UTS #46 says of it
// (its strict ToASCII only reports a validation error), so the parser and
// domain to Unicode roundtrip on input such as xn--8i7caa; any other
// domain goes through UTS #46 ToASCII. The forbidden domain code points
// fail either.
func parseDomain(domain string) (string, error) {
	var result string
	if isASCIIString(domain) {
		result = strings.ToLower(domain)
	} else {
		for _, label := range strings.Split(domain, ".") {
			if len(label) >= 4 && strings.EqualFold(label[:4], "xn--") {
				if unicodeLabel, err := idna.Punycode.ToUnicode(label); err == nil && len(unicodeLabel) >= 4 && strings.HasPrefix(unicodeLabel, "xn--") {
					return "", fmt.Errorf("invalid A-label")
				}
			}
		}
		var err error
		if result, err = urlIDNAProfile.ToASCII(domain); err != nil {
			return "", err
		}
	}
	if result == "" {
		return "", fmt.Errorf("empty domain")
	}
	return result, nil
}

// isASCIIString reports whether s has only ASCII code points.
func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func parseHost(input string, special bool) (string, error) {
	if strings.HasPrefix(input, "[") {
		return parseIPv6Host(input)
	}
	if !special {
		return parseOpaqueHost(input)
	}
	if input == "" {
		return "", fmt.Errorf("empty special host")
	}
	decoded := percentDecodeUTF8(input)
	ascii, err := parseDomain(decoded)
	if err != nil {
		return "", err
	}
	for _, r := range ascii {
		if isForbiddenDomainCodePoint(r) {
			return "", fmt.Errorf("forbidden domain code point")
		}
	}
	if domainEndsInNumber(ascii) {
		return parseIPv4(ascii)
	}
	return ascii, nil
}

type urlParserState int

const (
	stateSchemeStart urlParserState = iota
	stateScheme
	stateNoScheme
	stateSpecialRelativeOrAuthority
	statePathOrAuthority
	stateRelative
	stateRelativeSlash
	stateSpecialAuthoritySlashes
	stateSpecialAuthorityIgnoreSlashes
	stateAuthority
	stateHost
	stateHostname
	statePort
	stateFile
	stateFileSlash
	stateFileHost
	statePathStart
	statePath
	stateOpaquePath
	stateQuery
	stateFragment
)

const urlEOF rune = -1

type urlParser struct {
	input             []rune
	pointer           int
	state             urlParserState
	stateOverride     bool
	url               *webURL
	base              *webURL
	buffer            strings.Builder
	atSeen            bool
	passwordTokenSeen bool
	insideBrackets    bool
	failure           bool
	done              bool
}

func preprocessURLInput(input string, trimC0Space bool) string {
	if trimC0Space {
		input = strings.TrimFunc(input, func(r rune) bool { return r >= 0 && r <= 0x20 })
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, input)
}

func newURLParser(input string, url *webURL, base *webURL, override bool, state urlParserState) *urlParser {
	return &urlParser{
		input:         []rune(input),
		state:         state,
		stateOverride: override,
		url:           url,
		base:          base,
	}
}

func (p *urlParser) peek(pos int) rune {
	if pos < 0 || pos >= len(p.input) {
		return urlEOF
	}
	return p.input[pos]
}

func (p *urlParser) next() rune { return p.peek(p.pointer + 1) }

func (p *urlParser) resetBuffer() { p.buffer.Reset() }

func (p *urlParser) bufferString() string { return p.buffer.String() }

func (p *urlParser) fail() { p.failure = true }

func (p *urlParser) run() bool {
	for !p.done && !p.failure {
		if p.pointer > len(p.input) {
			break
		}
		c := urlEOF
		if p.pointer < len(p.input) {
			c = p.input[p.pointer]
		}
		consume := p.step(c)
		if consume {
			p.pointer++
		}
	}
	return !p.failure
}

func (p *urlParser) step(c rune) bool {
	switch p.state {
	case stateSchemeStart:
		return p.stepSchemeStart(c)
	case stateScheme:
		return p.stepScheme(c)
	case stateNoScheme:
		return p.stepNoScheme(c)
	case stateSpecialRelativeOrAuthority:
		return p.stepSpecialRelativeOrAuthority(c)
	case statePathOrAuthority:
		return p.stepPathOrAuthority(c)
	case stateRelative:
		return p.stepRelative(c)
	case stateRelativeSlash:
		return p.stepRelativeSlash(c)
	case stateSpecialAuthoritySlashes:
		return p.stepSpecialAuthoritySlashes(c)
	case stateSpecialAuthorityIgnoreSlashes:
		return p.stepSpecialAuthorityIgnoreSlashes(c)
	case stateAuthority:
		return p.stepAuthority(c)
	case stateHost, stateHostname:
		return p.stepHost(c)
	case statePort:
		return p.stepPort(c)
	case stateFile:
		return p.stepFile(c)
	case stateFileSlash:
		return p.stepFileSlash(c)
	case stateFileHost:
		return p.stepFileHost(c)
	case statePathStart:
		return p.stepPathStart(c)
	case statePath:
		return p.stepPath(c)
	case stateOpaquePath:
		return p.stepOpaquePath(c)
	case stateQuery:
		return p.stepQuery(c)
	case stateFragment:
		return p.stepFragment(c)
	}
	p.fail()
	return true
}

func (p *urlParser) stepSchemeStart(c rune) bool {
	if isASCIIAlpha(c) {
		p.buffer.WriteRune(lowerASCII(c))
		p.state = stateScheme
		return true
	}
	if p.stateOverride {
		p.fail()
		return true
	}
	p.state = stateNoScheme
	return false
}

func (p *urlParser) stepScheme(c rune) bool {
	if isASCIIAlphanumeric(c) || c == '+' || c == '-' || c == '.' {
		p.buffer.WriteRune(lowerASCII(c))
		return true
	}
	if c != ':' {
		if p.stateOverride {
			p.fail()
			return true
		}
		p.resetBuffer()
		p.state = stateNoScheme
		p.pointer = -1
		return true
	}

	scheme := p.bufferString()
	if p.stateOverride {
		if isSpecialScheme(scheme) != p.url.special() {
			p.done = true
			return true
		}
		if (p.url.includesCredentials() || p.url.hasPort) && scheme == "file" {
			p.done = true
			return true
		}
		if p.url.scheme == "file" && p.url.host == "" {
			p.done = true
			return true
		}
	}
	p.url.scheme = scheme
	if p.stateOverride {
		if p.url.hasPort {
			if def, ok := defaultPortForScheme(scheme); ok && p.url.port == def {
				p.url.hasPort = false
				p.url.port = 0
			}
		}
		p.done = true
		return true
	}
	p.resetBuffer()
	if scheme == "file" {
		p.url.host = ""
		p.url.hasHost = true
		p.state = stateFile
	} else if isSpecialScheme(scheme) && p.base != nil && p.base.scheme == scheme {
		p.state = stateSpecialRelativeOrAuthority
	} else if isSpecialScheme(scheme) {
		p.state = stateSpecialAuthoritySlashes
	} else if p.next() == '/' {
		p.state = statePathOrAuthority
		p.pointer++
	} else {
		p.url.opaque = true
		p.state = stateOpaquePath
	}
	return true
}

func (p *urlParser) stepNoScheme(c rune) bool {
	if p.base == nil || (p.base.opaque && c != '#') {
		p.fail()
		return true
	}
	if p.base.opaque && c == '#' {
		p.url.copyFrom(p.base)
		p.url.fragment = ""
		p.url.hasFragment = true
		p.state = stateFragment
		return true
	}
	if p.base.scheme != "file" {
		p.state = stateRelative
	} else {
		p.url.scheme = "file"
		p.state = stateFile
	}
	return false
}

func (p *urlParser) stepSpecialRelativeOrAuthority(c rune) bool {
	if c == '/' && p.next() == '/' {
		p.state = stateSpecialAuthorityIgnoreSlashes
		p.pointer++
		return true
	}
	p.state = stateRelative
	return false
}

func (p *urlParser) stepPathOrAuthority(c rune) bool {
	if c == '/' {
		p.state = stateAuthority
		return true
	}
	p.state = statePath
	return false
}

func (p *urlParser) stepRelative(c rune) bool {
	p.url.copyFrom(p.base)
	special := p.url.special()
	if c == urlEOF {
		p.done = true
		return true
	}
	if c == '/' || (special && c == '\\') {
		p.url.path = nil
		p.url.query = ""
		p.url.hasQuery = false
		p.state = stateRelativeSlash
		return true
	}
	if c == '?' {
		p.url.query = ""
		p.url.hasQuery = true
		p.state = stateQuery
		return true
	}
	if c == '#' {
		p.url.fragment = ""
		p.url.hasFragment = true
		p.state = stateFragment
		return true
	}
	p.url.query = ""
	p.url.hasQuery = false
	p.url.shortenPath()
	p.state = statePath
	return false
}

func (p *urlParser) stepRelativeSlash(c rune) bool {
	special := p.url.special()
	if c == '/' || (special && c == '\\') {
		p.url.username = ""
		p.url.password = ""
		p.url.host = ""
		p.url.hasHost = false
		p.url.port = 0
		p.url.hasPort = false
		if special {
			p.state = stateSpecialAuthorityIgnoreSlashes
		} else {
			p.state = stateAuthority
		}
		return true
	}
	p.url.path = nil
	p.state = statePath
	return false
}

func (p *urlParser) stepSpecialAuthoritySlashes(c rune) bool {
	if c == '/' && p.next() == '/' {
		p.state = stateSpecialAuthorityIgnoreSlashes
		p.pointer++
		return true
	}
	p.state = stateSpecialAuthorityIgnoreSlashes
	return false
}

func (p *urlParser) stepSpecialAuthorityIgnoreSlashes(c rune) bool {
	if c == '/' || c == '\\' {
		return true
	}
	p.state = stateAuthority
	return false
}

func (p *urlParser) processUserinfo() {
	input := p.bufferString()
	for _, r := range input {
		if r == ':' && !p.passwordTokenSeen {
			p.passwordTokenSeen = true
			continue
		}
		var encoded strings.Builder
		appendPercentEncodedRune(&encoded, r, urlEncodeUserinfo)
		if p.passwordTokenSeen {
			p.url.password += encoded.String()
		} else {
			p.url.username += encoded.String()
		}
	}
}

func (p *urlParser) stepAuthority(c rune) bool {
	special := p.url.special()
	if c == '@' {
		if p.atSeen {
			current := p.bufferString()
			p.resetBuffer()
			p.buffer.WriteString("%40")
			p.buffer.WriteString(current)
		}
		p.atSeen = true
		p.processUserinfo()
		p.resetBuffer()
		return true
	}
	if c == urlEOF || c == '/' || c == '?' || c == '#' || (special && c == '\\') {
		if p.atSeen && p.bufferString() == "" {
			p.fail()
			return true
		}
		p.pointer -= utf8.RuneCountInString(p.bufferString()) + 1
		p.resetBuffer()
		p.state = stateHost
		return true
	}
	p.buffer.WriteRune(c)
	return true
}

func (p *urlParser) stepHost(c rune) bool {
	if p.stateOverride && p.url.scheme == "file" {
		p.state = stateFileHost
		return false
	}
	special := p.url.special()
	if c == ':' && !p.insideBrackets && p.state != stateHostname {
		if p.bufferString() == "" {
			p.fail()
			return true
		}
		host, err := parseHost(p.bufferString(), special)
		if err != nil {
			p.fail()
			return true
		}
		p.url.host = host
		p.url.hasHost = true
		p.resetBuffer()
		p.state = statePort
		return true
	}
	if c == urlEOF || c == '/' || c == '?' || c == '#' || (special && c == '\\') {
		if special && p.bufferString() == "" {
			p.fail()
			return true
		}
		if p.stateOverride && p.bufferString() == "" && (p.url.includesCredentials() || p.url.hasPort) {
			p.done = true
			return true
		}
		host, err := parseHost(p.bufferString(), special)
		if err != nil {
			p.fail()
			return true
		}
		p.url.host = host
		p.url.hasHost = true
		p.resetBuffer()
		if p.stateOverride {
			p.done = true
			return true
		}
		p.state = statePathStart
		return false
	}
	if c == '[' {
		p.insideBrackets = true
	} else if c == ']' {
		p.insideBrackets = false
	}
	p.buffer.WriteRune(c)
	return true
}

func (p *urlParser) stepPort(c rune) bool {
	special := p.url.special()
	if isASCIIDigit(c) {
		p.buffer.WriteRune(c)
		return true
	}
	if c == urlEOF || c == '/' || c == '?' || c == '#' || (special && c == '\\') || p.stateOverride {
		if p.bufferString() != "" {
			portText := strings.TrimLeft(p.bufferString(), "0")
			port := 0
			if portText == "" {
				portText = "0"
			}
			if len(portText) > 5 {
				p.fail()
				return true
			}
			for i := 0; i < len(portText); i++ {
				port = port*10 + int(portText[i]-'0')
			}
			if port > 65535 {
				p.fail()
				return true
			}
			if def, ok := defaultPortForScheme(p.url.scheme); ok && port == def {
				p.url.port = 0
				p.url.hasPort = false
			} else {
				p.url.port = port
				p.url.hasPort = true
			}
		}
		p.resetBuffer()
		if p.stateOverride {
			p.done = true
			return true
		}
		p.state = statePathStart
		return false
	}
	p.fail()
	return true
}

func (p *urlParser) stepFile(c rune) bool {
	if c == '/' || c == '\\' {
		p.state = stateFileSlash
		return true
	}
	if p.base != nil && p.base.scheme == "file" {
		p.url.host = p.base.host
		p.url.hasHost = p.base.hasHost
		if c == urlEOF {
			p.url.path = copyStringSlice(p.base.path)
			p.url.query = p.base.query
			p.url.hasQuery = p.base.hasQuery
			p.done = true
			return true
		}
		if c == '?' {
			p.url.path = copyStringSlice(p.base.path)
			p.url.query = ""
			p.url.hasQuery = true
			p.state = stateQuery
			return true
		}
		if c == '#' {
			p.url.path = copyStringSlice(p.base.path)
			p.url.query = p.base.query
			p.url.hasQuery = p.base.hasQuery
			p.url.fragment = ""
			p.url.hasFragment = true
			p.state = stateFragment
			return true
		}
		if startsWindowsDriveLetter(p.input, p.pointer) {
			p.url.path = nil
		} else {
			p.url.path = copyStringSlice(p.base.path)
			p.url.shortenPath()
		}
		p.url.query = ""
		p.url.hasQuery = false
		p.state = statePath
		return false
	}
	if c == urlEOF {
		p.done = true
		return true
	}
	if c == '?' {
		p.url.query = ""
		p.url.hasQuery = true
		p.state = stateQuery
		return true
	}
	if c == '#' {
		p.url.fragment = ""
		p.url.hasFragment = true
		p.state = stateFragment
		return true
	}
	p.state = statePath
	return false
}

func (p *urlParser) stepFileSlash(c rune) bool {
	if c == '/' || c == '\\' {
		p.state = stateFileHost
		return true
	}
	if p.base != nil && p.base.scheme == "file" {
		p.url.host = p.base.host
		p.url.hasHost = p.base.hasHost
		if !startsWindowsDriveLetter(p.input, p.pointer) && len(p.base.path) > 0 && isNormalizedWindowsDriveLetter(p.base.path[0]) {
			p.url.path = append(p.url.path, p.base.path[0])
		}
	}
	p.state = statePath
	return false
}

func (p *urlParser) stepFileHost(c rune) bool {
	if c == urlEOF || c == '/' || c == '\\' || c == '?' || c == '#' {
		buffer := p.bufferString()
		if !p.stateOverride && isWindowsDriveLetter(buffer) {
			p.url.host = ""
			p.url.hasHost = true
			p.state = statePath
			return false
		}
		if buffer == "" {
			p.url.host = ""
			p.url.hasHost = true
		} else {
			host, err := parseHost(buffer, true)
			if err != nil {
				p.fail()
				return true
			}
			if host == "localhost" {
				host = ""
			}
			p.url.host = host
			p.url.hasHost = true
		}
		p.resetBuffer()
		if p.stateOverride {
			p.done = true
			return true
		}
		p.state = statePathStart
		return false
	}
	p.buffer.WriteRune(c)
	return true
}

func (p *urlParser) stepPathStart(c rune) bool {
	if c == urlEOF {
		p.done = true
		return true
	}
	if !p.stateOverride && c == '?' {
		p.state = stateQuery
		return true
	}
	if !p.stateOverride && c == '#' {
		p.state = stateFragment
		return true
	}
	if c == '/' || (p.url.special() && c == '\\') {
		p.state = statePath
		return true
	}
	p.state = statePath
	return false
}

func (p *urlParser) finishPathSegment(isSeparator bool) {
	buffer := p.bufferString()
	if isDoubleDotSegment(buffer) {
		p.url.shortenPath()
		if !isSeparator {
			p.url.path = append(p.url.path, "")
		}
	} else if isSingleDotSegment(buffer) {
		if !isSeparator {
			p.url.path = append(p.url.path, "")
		}
	} else {
		if p.url.scheme == "file" && len(p.url.path) == 0 && isWindowsDriveLetter(buffer) {
			buffer = buffer[:1] + ":"
		}
		p.url.path = append(p.url.path, buffer)
	}
	p.resetBuffer()
}

func (p *urlParser) stepPath(c rune) bool {
	isSeparator := c == '/' || (p.url.special() && c == '\\')
	terminates := c == urlEOF || isSeparator || (!p.stateOverride && (c == '?' || c == '#'))
	if terminates {
		p.finishPathSegment(isSeparator)
		if !p.stateOverride && c == '?' {
			p.state = stateQuery
			return true
		}
		if !p.stateOverride && c == '#' {
			p.state = stateFragment
			return true
		}
		if c == urlEOF {
			p.done = true
		}
		return true
	}
	appendPercentEncodedRune(&p.buffer, c, urlEncodePath)
	return true
}

func (p *urlParser) stepOpaquePath(c rune) bool {
	if c == urlEOF {
		p.done = true
		return true
	}
	if !p.stateOverride && c == '?' {
		p.resetBuffer()
		p.state = stateQuery
		return true
	}
	if !p.stateOverride && c == '#' {
		p.resetBuffer()
		p.state = stateFragment
		return true
	}
	if c == ' ' && (p.next() == '?' || p.next() == '#') {
		p.buffer.WriteString("%20")
	} else {
		appendPercentEncodedRune(&p.buffer, c, urlEncodeC0)
	}
	p.url.opaquePath = p.bufferString()
	return true
}

func (p *urlParser) stepQuery(c rune) bool {
	if c == urlEOF || (!p.stateOverride && c == '#') {
		p.url.query = p.bufferString()
		p.url.hasQuery = true
		p.resetBuffer()
		if !p.stateOverride && c == '#' {
			p.state = stateFragment
		} else {
			p.done = true
		}
		return true
	}
	set := urlEncodeQuery
	if p.url.special() {
		set = urlEncodeSpecialQuery
	}
	appendPercentEncodedRune(&p.buffer, c, set)
	return true
}

func (p *urlParser) stepFragment(c rune) bool {
	if c == urlEOF {
		p.url.fragment = p.bufferString()
		p.url.hasFragment = true
		p.resetBuffer()
		p.done = true
		return true
	}
	appendPercentEncodedRune(&p.buffer, c, urlEncodeFragment)
	return true
}

func parseWhatwgURL(input string, base *webURL) (*webURL, error) {
	input = preprocessURLInput(input, true)
	u := &webURL{}
	p := newURLParser(input, u, base, false, stateSchemeStart)
	if !p.run() {
		return nil, fmt.Errorf("invalid URL")
	}
	return u, nil
}

func parseWhatwgURLWithBase(input, base string, hasBase bool) (*webURL, error) {
	var baseURL *webURL
	if hasBase {
		var err error
		baseURL, err = parseWhatwgURL(base, nil)
		if err != nil {
			return nil, err
		}
	}
	return parseWhatwgURL(input, baseURL)
}

func parseURLStateOverride(input string, u *webURL, state urlParserState) bool {
	input = preprocessURLInput(input, false)
	p := newURLParser(input, u, nil, true, state)
	return p.run()
}

func applyURLSetter(u *webURL, property, value string) *webURL {
	out := u.clone()
	switch property {
	case "protocol":
		parseURLStateOverride(value+":", out, stateSchemeStart)
	case "username":
		if !out.cannotHaveUsernamePasswordPort() {
			out.username = percentEncodeString(value, urlEncodeUserinfo)
		}
	case "password":
		if !out.cannotHaveUsernamePasswordPort() {
			out.password = percentEncodeString(value, urlEncodeUserinfo)
		}
	case "host":
		if !out.opaque {
			parseURLStateOverride(value, out, stateHost)
		}
	case "hostname":
		if !out.opaque {
			parseURLStateOverride(value, out, stateHostname)
		}
	case "port":
		if !out.cannotHaveUsernamePasswordPort() {
			if value == "" {
				out.port = 0
				out.hasPort = false
			} else {
				parseURLStateOverride(value, out, statePort)
			}
		}
	case "pathname":
		if !out.opaque {
			out.path = nil
			parseURLStateOverride(value, out, statePathStart)
			if !out.hasHost && len(out.path) == 0 {
				out.path = append(out.path, "")
			}
		}
	case "search":
		if value == "" {
			out.query = ""
			out.hasQuery = false
		} else {
			if strings.HasPrefix(value, "?") {
				value = value[1:]
			}
			parseURLStateOverride(value, out, stateQuery)
		}
	case "hash":
		if value == "" {
			out.fragment = ""
			out.hasFragment = false
		} else {
			if strings.HasPrefix(value, "#") {
				value = value[1:]
			}
			parseURLStateOverride(value, out, stateFragment)
		}
	}
	return out
}

// goWebURLParse parses args[0] against the base args[1] when args[2] is
// true, and returns the encoded URL record, or "" for failure.
func goWebURLParse(args []any) (any, error) {
	if len(args) < 3 {
		return "", nil
	}
	input, _ := args[0].(string)
	base, _ := args[1].(string)
	hasBase, _ := args[2].(bool)
	u, err := parseWhatwgURLWithBase(input, base, hasBase)
	if err != nil {
		return "", nil
	}
	return u.encode(), nil
}

// goWebURLSet runs the setter args[1] with the value args[2] on the encoded
// URL record args[0], and returns the encoded result, or "" when the record
// does not decode.
func goWebURLSet(args []any) (any, error) {
	if len(args) < 3 {
		return "", nil
	}
	record, _ := args[0].(string)
	u, ok := decodeWebURLRecord(record)
	if !ok {
		return "", nil
	}
	property, _ := args[1].(string)
	value, _ := args[2].(string)
	return applyURLSetter(u, property, value).encode(), nil
}

func goWebURLFormParse(args []any) (any, error) {
	if len(args) < 1 {
		return []any{}, nil
	}
	input, _ := args[0].(string)
	return formParsePairs(input), nil
}

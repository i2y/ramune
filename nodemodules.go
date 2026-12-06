package ramune

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unicode/utf8"
)

// The file system side of Node's module resolution, for the resolution in
// nodecompat.go (a translation of lib/internal/modules/cjs/loader.js and
// lib/internal/modules/package_json_reader.js) and Node's own
// lib/internal/modules/esm/resolve.js on the lazy module graph: Go ports of
// the package.json reader of src/node_modules.cc (BindingData::GetPackageJSON,
// ParsePackageJSON, ReadPackageJSON and GetNearestParentPackageJSON) and of
// InternalModuleStat (src/node_file.cc).

// packageConfig is a package.json as Node's reader keeps it
// (BindingData::PackageConfig): the fields the module loaders read, with
// exports and imports as their raw JSON text (or the string, for a string
// value), which the loaders parse when they use them.
type packageConfig struct {
	filePath  string
	name      *string
	main      *string
	typ       string // "commonjs", "module" or "none"
	imports   *string
	exports   *string
	isPrivate *bool
}

// serialize is PackageConfig::Serialize: [name, main, type, imports,
// exports, filePath, private], with nil where the file sets nothing.
func (c *packageConfig) serialize() []any {
	opt := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	var private any
	if c.isPrivate != nil {
		private = *c.isPrivate
	}
	return []any{opt(c.name), opt(c.main), c.typ, opt(c.imports), opt(c.exports), c.filePath, private}
}

// packageConfigCache is Node's package_configs_: each package.json read,
// by path, for the life of the Runtime (as for the life of Node's process),
// nil for a path where there is none. A file that does not parse is not
// kept, so each read reports it again.
type packageConfigCache struct {
	mu      sync.Mutex
	configs map[string]*packageConfig
}

// packageConfigFailure is a package.json that exists but that Node's reader
// does not take: one it cannot read (kind "read", with libuv's message for
// the error as the reason) or parse (kind "invalid"). The package.json
// natives return it, as {kind, path, reason}, for the JavaScript side to
// throw Node's error for it (ERR_INVALID_PACKAGE_CONFIG).
type packageConfigFailure struct {
	kind   string
	path   string
	reason string
}

func (f *packageConfigFailure) toJS() map[string]any {
	return map[string]any{"kind": f.kind, "path": f.path, "reason": f.reason}
}

// getPackageJSON is BindingData::GetPackageJSON: the configuration of the
// package.json at path, nil if there is none (no file, a path component
// that is not a directory, or a directory), or the failure of one that
// cannot be read or parsed.
func (r *Runtime) getPackageJSON(path string) (*packageConfig, *packageConfigFailure) {
	cache := r.packageConfigs
	cache.mu.Lock()
	c, cached := cache.configs[path]
	cache.mu.Unlock()
	if cached {
		return c, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EISDIR) {
			cache.mu.Lock()
			cache.configs[path] = nil
			cache.mu.Unlock()
			return nil, nil
		}
		return nil, &packageConfigFailure{kind: "read", path: path, reason: uvErrorMessage(err)}
	}
	c, ok := parsePackageJSON(path, data)
	if !ok {
		return nil, &packageConfigFailure{kind: "invalid", path: path}
	}
	cache.mu.Lock()
	cache.configs[path] = c
	cache.mu.Unlock()
	return c, nil
}

// uvErrorMessage returns libuv's uv_strerror message for the errno of err,
// for the errors reading a file can give, or err's own message.
func uvErrorMessage(err error) string {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err.Error()
	}
	switch errno {
	case syscall.EACCES:
		return "permission denied"
	case syscall.EPERM:
		return "operation not permitted"
	case syscall.EIO:
		return "i/o error"
	case syscall.ELOOP:
		return "too many symbolic links encountered"
	case syscall.ENAMETOOLONG:
		return "name too long"
	case syscall.EMFILE:
		return "too many open files"
	case syscall.ENFILE:
		return "file table overflow"
	case syscall.ENOMEM:
		return "not enough memory"
	}
	return errno.Error()
}

// goReadPackageJSONFunc is BindingData::ReadPackageJSON:
// __go_read_package_json(path, checked) returns the serialized
// configuration of the package.json at path, null if there is none, or the
// failure of one that cannot be read or parsed. When checked is true, as
// for Node's readPackageJSON, reading it needs read permission; the search
// for the package.json of a package scope (Node's GetPackageScopeConfig)
// reads without that check, as Node's does.
func (r *Runtime) goReadPackageJSONFunc() GoFunc {
	return func(args []any) (any, error) {
		path := goFuncStringArg(args, 0)
		if goFuncBoolArg(args, 1) {
			if err := r.perms.CheckRead(path); err != nil {
				return nil, err
			}
		}
		c, failure := r.getPackageJSON(path)
		if failure != nil {
			return failure.toJS(), nil
		}
		if c == nil {
			return nil, nil
		}
		return c.serialize(), nil
	}
}

// goNearestParentPackageJSONFunc is BindingData::GetNearestParentPackageJSON
// and TraverseParent: __go_nearest_parent_package_json(checkPath) returns the
// serialized configuration of the package.json nearest to checkPath (a file,
// or a directory when it ends in a separator), looking in its directory and
// then each parent, but not in the root, and not past a directory named
// node_modules or one the permissions do not let it read; null if there is
// none, or the failure of one that cannot be read or parsed.
func (r *Runtime) goNearestParentPackageJSONFunc() GoFunc {
	return func(args []any) (any, error) {
		checkPath := goFuncStringArg(args, 0)
		current := checkPath
		for {
			// std::filesystem's parent_path, as filepath.Dir: the parent of
			// "a/b/" is "a/b".
			current = filepath.Dir(current)
			if filepath.Dir(current) == current {
				return nil, nil
			}
			if r.perms.CheckRead(current) != nil {
				return nil, nil
			}
			if filepath.Base(current) == "node_modules" {
				return nil, nil
			}
			c, failure := r.getPackageJSON(filepath.Join(current, "package.json"))
			if failure != nil {
				return failure.toJS(), nil
			}
			if c != nil {
				return c.serialize(), nil
			}
		}
	}
}

// goModuleStatFunc is InternalModuleStat: __go_module_stat(path) is 0 for a
// file (anything stat finds that is not a directory), 1 for a directory, and
// negative when stat fails. stat follows symbolic links.
func goModuleStatFunc(args []any) (any, error) {
	path := goFuncStringArg(args, 0)
	info, err := os.Stat(path)
	if err != nil {
		return -1, nil
	}
	if info.IsDir() {
		return 1, nil
	}
	return 0, nil
}

// goModuleRealpathFunc returns the real path of a module's file:
// __go_module_realpath(path) is path with every symbolic link resolved, as
// fs.realpathSync gives it to Node's loaders.
func goModuleRealpathFunc(args []any) (any, error) {
	path := goFuncStringArg(args, 0)
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	return filepath.Abs(real)
}

// goModuleExtensionlessFormatFunc is GetFormatOfExtensionlessFile (Node's
// src/node_file.cc): __go_module_extensionless_format(path) is 1
// (EXTENSIONLESS_FORMAT_WASM) for a file that starts as WebAssembly modules
// do, and 0 (EXTENSIONLESS_FORMAT_JAVASCRIPT) otherwise, also when the file
// cannot be read. It needs read permission.
func (r *Runtime) goModuleExtensionlessFormatFunc() GoFunc {
	return func(args []any) (any, error) {
		path := goFuncStringArg(args, 0)
		if err := r.perms.CheckRead(path); err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return 0, nil
		}
		defer f.Close()
		var header [4]byte
		if n, _ := f.Read(header[:]); n == len(header) && header == [4]byte{0x00, 0x61, 0x73, 0x6d} {
			return 1, nil
		}
		return 0, nil
	}
}

// parsePackageJSON is BindingData::ParsePackageJSON (Node's
// src/node_modules.cc) over the on-demand parser of simdjson 5.1.1, which
// Node v26.14.0 bundles. It takes what Node takes, and the same fields from
// it, also from texts that are not valid JSON:
//
//   - The first stage (simdjsonTokens) checks the whole text, after a UTF-8
//     byte order mark: valid UTF-8, strings that end, and no unescaped control
//     characters in them. It splits the text into tokens.
//   - The text is an object whose last token is a closing brace
//     (check_root_object). Nothing checks what follows the object's own end.
//   - The fields are read in order, a later one replacing an earlier one.
//     Keys compare with the names Node reads as they are written, escapes
//     and all. "name" must be a string; "main" is kept when it is one;
//     "exports" and "imports" are kept as the text of an object or array
//     value (raw_json) or as the string of a string value, and other values
//     are skipped; "type" must be a string, and is kept when it is "commonjs"
//     or "module"; "private" is kept when it is a boolean; an object value of
//     "scripts" is read as exports are (and not kept).
//   - Values are skipped by their tokens' brackets (skip_child), which is all
//     the second stage checks of them.
func parsePackageJSON(path string, data []byte) (*packageConfig, bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	tokens, ok := simdjsonTokens(data)
	if !ok {
		return nil, false
	}
	it := &jsonIterator{data: data, tokens: tokens, depth: 1}
	// document::get_object: the first token opens an object, and the last
	// one closes one.
	if it.char(0) != '{' || it.char(len(tokens)-1) != '}' {
		return nil, false
	}
	it.pos = 1
	c := &packageConfig{filePath: path, typ: "none"}
	if it.char(it.pos) == '}' {
		return c, true
	}
	for {
		// field::start: a key, which is a string, and a colon; the value is
		// a level deeper.
		keyStart := it.tokenStart(it.pos)
		if it.next() != '"' || it.next() != ':' {
			return nil, false
		}
		it.depth = 2
		if !c.setField(it, rawJSONString(data, keyStart)) {
			return nil, false
		}
		// object_iterator::operator++: what is left of the value, and then
		// a comma or the end of the object (has_next_field).
		if !it.skipChild(1) {
			return nil, false
		}
		switch it.next() {
		case '}':
			return c, true
		case ',':
		default:
			return nil, false
		}
	}
}

// setField reads the value of the field whose key is written key, as
// ParsePackageJSON does; it reports false for what makes Node reject the
// package.json.
func (c *packageConfig) setField(it *jsonIterator, key []byte) bool {
	switch string(key) {
	case "name":
		s, ok := it.getString()
		if !ok {
			return false
		}
		c.name = &s
	case "main":
		if s, ok := it.getString(); ok {
			c.main = &s
		}
	case "exports", "imports":
		var value string
		switch it.char(it.pos) {
		case '{', '[':
			raw, ok := it.rawJSON()
			if !ok {
				return false
			}
			value = raw
		case '"':
			s, ok := it.getString()
			if !ok {
				return false
			}
			value = s
		default:
			return true
		}
		if string(key) == "exports" {
			c.exports = &value
		} else {
			c.imports = &value
		}
	case "type":
		s, ok := it.getString()
		if !ok {
			return false
		}
		if s == "commonjs" || s == "module" {
			c.typ = s
		}
	case "private":
		if b, ok := it.getBool(); ok {
			c.isPrivate = &b
		}
	case "scripts":
		if it.char(it.pos) == '{' {
			if _, ok := it.rawJSON(); !ok {
				return false
			}
		}
	}
	return true
}

// simdjsonTokens is the first stage of simdjson (json_scanner and its
// string scanner): the offsets of the tokens of data, which are its
// structural characters ({ } [ ] : ,) and the starts of its other runs (a
// string, or a scalar, which a quote right after it continues), outside
// strings. ok is false for invalid UTF-8, a string that does not end, a
// control character in a string, or a text without tokens. A backslash
// escapes the byte after it, inside strings or not.
func simdjsonTokens(data []byte) (tokens []int, ok bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	escaped := false
	inString := false // from a string's opening quote to before its closing one
	afterNonquoteScalar := false
	for i, b := range data {
		isEscaped := escaped
		escaped = b == '\\' && !isEscaped
		quote := b == '"' && !isEscaped
		if quote {
			inString = !inString
		}
		if inString && b < 0x20 {
			return nil, false
		}
		structural := b == '{' || b == '}' || b == '[' || b == ']' || b == ':' || b == ','
		scalar := !structural && b != ' ' && b != '\t' && b != '\n' && b != '\r'
		// The string tail is the bytes of a string after its opening quote,
		// its closing quote included.
		stringTail := inString != quote
		if (structural || (scalar && !afterNonquoteScalar)) && !stringTail {
			tokens = append(tokens, i)
		}
		afterNonquoteScalar = scalar && !quote
	}
	if inString || len(tokens) == 0 {
		return nil, false
	}
	return tokens, true
}

// jsonIterator is simdjson's json_iterator over the tokens of a text: the
// current token and the depth.
type jsonIterator struct {
	data   []byte
	tokens []int
	pos    int
	depth  int
}

// tokenStart returns the offset of token i; past the last token, the end of
// the text, where the padding simdjson adds (white space) starts.
func (it *jsonIterator) tokenStart(i int) int {
	if i < len(it.tokens) {
		return it.tokens[i]
	}
	return len(it.data)
}

// char returns the first byte of token i, or a space past the last token.
func (it *jsonIterator) char(i int) byte {
	if i < len(it.tokens) {
		return it.data[it.tokens[i]]
	}
	return ' '
}

// next returns the first byte of the current token, and moves past it
// (return_current_and_advance).
func (it *jsonIterator) next() byte {
	b := it.char(it.pos)
	it.pos++
	return b
}

// skipChild is json_iterator::skip_child: it moves past the rest of the
// value at the current depth, by the brackets of its tokens, until the depth
// is parentDepth.
func (it *jsonIterator) skipChild(parentDepth int) bool {
	if it.depth <= parentDepth {
		return true
	}
	switch it.next() {
	case '[', '{', ':', ',':
	case ']', '}':
		it.depth--
		if it.depth <= parentDepth {
			return true
		}
	case '"':
		if it.pos < len(it.tokens) && it.char(it.pos) == ':' {
			// A key, and its colon.
			it.pos++
			break
		}
		fallthrough
	default:
		it.depth--
		if it.depth <= parentDepth {
			return true
		}
	}
	for it.pos < len(it.tokens) {
		switch it.next() {
		case '[', '{':
			it.depth++
		case ']', '}':
			it.depth--
			if it.depth <= parentDepth {
				return true
			}
		}
	}
	return false
}

// getString is value::get_string: the string the value is, unescaped. A
// value that is not a string fails and stays (INCORRECT_TYPE); a string with
// an escape that is not valid fails after it is consumed (STRING_ERROR).
func (it *jsonIterator) getString() (string, bool) {
	if it.char(it.pos) != '"' {
		return "", false
	}
	start := it.tokenStart(it.pos)
	it.pos++
	it.depth--
	return unescapeJSONString(it.data, start)
}

// getBool is value::get_bool (parse_bool): true or false, which a structural
// character, white space or the end of the text must follow. A value that is
// not a boolean stays.
func (it *jsonIterator) getBool() (bool, bool) {
	if it.pos >= len(it.tokens) {
		return false, false
	}
	start := it.tokens[it.pos]
	var value bool
	var end int
	switch rest := it.data[start:]; {
	case bytes.HasPrefix(rest, []byte("true")):
		value, end = true, start+4
	case bytes.HasPrefix(rest, []byte("false")):
		value, end = false, start+5
	default:
		return false, false
	}
	if end < len(it.data) {
		switch it.data[end] {
		case '\t', '\n', '\r', ' ', ',', ':', '[', ']', '{', '}':
		default:
			return false, false
		}
	}
	it.pos++
	it.depth--
	return value, true
}

// rawJSON is value::raw_json for an object or array value: its text, from
// its first token to the end of the first byte of the last token its
// consume() takes. An object's consume() reads its first key and colon as a
// field (field_key and field_value), and then skips; an array's skips.
func (it *jsonIterator) rawJSON() (string, bool) {
	start := it.tokenStart(it.pos)
	if it.next() == '[' {
		if it.char(it.pos) == ']' {
			it.pos++
			it.depth--
		} else {
			it.depth++
		}
	} else {
		switch it.char(it.pos) {
		case '}':
			it.pos++
			it.depth--
		case '"':
			it.pos++
			if it.next() != ':' {
				return "", false
			}
			it.depth++
		}
	}
	if !it.skipChild(1) {
		return "", false
	}
	end := min(it.tokenStart(it.pos-1)+1, len(it.data))
	return string(it.data[start:end]), true
}

// rawJSONString returns the text of the string that starts at offset start
// (a quote) as it is written, without its quotes.
func rawJSONString(data []byte, start int) []byte {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return data[start+1 : i]
		}
	}
	return data[start+1:]
}

// unescapeJSONString is simdjson's parse_string: the string that starts at
// offset start (a quote), its escapes replaced. A \u escape of a high
// surrogate must be followed by one of a low surrogate.
func unescapeJSONString(data []byte, start int) (string, bool) {
	var out []byte
	for i := start + 1; i < len(data); {
		b := data[i]
		switch b {
		case '"':
			return string(out), true
		case '\\':
			if i+1 >= len(data) {
				return "", false
			}
			switch e := data[i+1]; e {
			case '"', '\\', '/':
				out = append(out, e)
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'u':
				r, ok := hex4(data, i+2)
				if !ok {
					return "", false
				}
				i += 6
				switch {
				case r >= 0xD800 && r <= 0xDBFF:
					if i+1 >= len(data) || data[i] != '\\' || data[i+1] != 'u' {
						return "", false
					}
					low, ok := hex4(data, i+2)
					if !ok || low < 0xDC00 || low > 0xDFFF {
						return "", false
					}
					r = 0x10000 + (r-0xD800)<<10 + (low - 0xDC00)
					i += 6
				case r >= 0xDC00 && r <= 0xDFFF:
					return "", false
				}
				out = utf8.AppendRune(out, r)
				continue
			default:
				return "", false
			}
			i += 2
		default:
			out = append(out, b)
			i++
		}
	}
	return "", false
}

// hex4 returns the value of the four hexadecimal digits at data[i:].
func hex4(data []byte, i int) (rune, bool) {
	if i+4 > len(data) {
		return 0, false
	}
	var r rune
	for _, b := range data[i : i+4] {
		r <<= 4
		switch {
		case b >= '0' && b <= '9':
			r |= rune(b - '0')
		case b >= 'a' && b <= 'f':
			r |= rune(b-'a') + 10
		case b >= 'A' && b <= 'F':
			r |= rune(b-'A') + 10
		default:
			return 0, false
		}
	}
	return r, true
}

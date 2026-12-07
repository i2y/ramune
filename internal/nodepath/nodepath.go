// Package nodepath is the part of Node.js v26.14.0's lib/path.js that
// Ramune's CommonJS loader uses, translated to Go: resolve, normalize,
// join, dirname, basename (without a suffix), extname and isAbsolute of
// path.posix and path.win32.
//
// Node's strings are UTF-16 and these are UTF-8. Every decision of the
// functions is on an ASCII code unit (a separator, a dot, a colon or a
// drive letter), which is one byte here, and they slice only at those, so
// byte indices give Node's results. The exception is a slice that ends one
// code unit before the end of a string, which isWindowsReservedName makes.
//
// The callers validate the arguments as Node does (they are strings), and
// read the working directory where Node's path.resolve does (Resolve).
package nodepath

import (
	"strings"
	"unicode/utf8"
)

// Path is path.posix or path.win32.
type Path struct {
	win32 bool
}

var (
	// Posix is Node's path.posix as it is on POSIX systems.
	Posix = Path{}
	// Win32 is Node's path.win32 as it is on Windows. Elsewhere Node's
	// path.win32.resolve also turns the forward slashes of the working
	// directory it returns as it is into backslashes.
	Win32 = Path{win32: true}
)

// Sep is path.sep.
func (p Path) Sep() string {
	if p.win32 {
		return `\`
	}
	return "/"
}

// Delimiter is path.delimiter.
func (p Path) Delimiter() string {
	if p.win32 {
		return ";"
	}
	return ":"
}

func isPathSeparator(code byte) bool {
	return code == '/' || code == '\\'
}

func isPosixPathSeparator(code byte) bool {
	return code == '/'
}

func isWindowsDeviceRoot(code byte) bool {
	return code >= 'A' && code <= 'Z' || code >= 'a' && code <= 'z'
}

// charCodeAt is path[i] where Node's StringPrototypeCharCodeAt gives NaN
// past the end, which no comparison matches; 0 matches none of them either.
func charCodeAt(path string, i int) byte {
	if i < 0 || i >= len(path) {
		return 0
	}
	return path[i]
}

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	"COM\u00b9": true, "COM\u00b2": true, "COM\u00b3": true,
	"LPT\u00b9": true, "LPT\u00b2": true, "LPT\u00b3": true,
}

// isWindowsReservedName is Node's function: whether the code units of path
// before colonIndex (a byte index here), in upper case, name a reserved
// device.
//
// Node also calls it with -1, where path has no colon, and
// String.prototype.slice then drops the last code unit. When that is half
// of a surrogate pair, the other half stays, and no reserved name has one.
//
// Upper-casing only ASCII letters gives JavaScript's toUpperCase answer:
// the other characters whose upper case has ASCII letters (ı, ſ, ß, the
// ligatures, ŉ and the like) give none of C, O, N, P, R, A, U, X, L, M and
// T alone.
func isWindowsReservedName(path string, colonIndex int) bool {
	var name string
	if colonIndex >= 0 {
		name = path[:colonIndex]
	} else {
		r, size := utf8.DecodeLastRuneInString(path)
		if r > 0xffff {
			return false
		}
		name = path[:len(path)-size]
	}
	if len(name) < 3 || len(name) > 5 {
		return false
	}
	var upper [5]byte
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		upper[i] = c
	}
	return windowsReservedNames[string(upper[:len(name)])]
}

// equalFoldDevice compares two devices of path.win32.resolve, which Node
// compares in lower case. Resolve compares only when the device it has is
// a drive (X:), since a UNC device ends the resolution, and a drive equals
// another device in lower case only when that device is the same drive
// with its ASCII letter in either case.
func equalFoldDevice(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// normalizeString resolves the . and .. elements of path with directory
// names.
func normalizeString(path string, allowAboveRoot bool, separator byte, isSeparator func(byte) bool) string {
	res := make([]byte, 0, len(path))
	lastSegmentLength := 0
	lastSlash := -1
	dots := 0
	var code byte
	for i := 0; i <= len(path); i++ {
		if i < len(path) {
			code = path[i]
		} else if isSeparator(code) {
			break
		} else {
			code = '/'
		}

		if isSeparator(code) {
			if lastSlash == i-1 || dots == 1 {
				// NOOP
			} else if dots == 2 {
				if len(res) < 2 || lastSegmentLength != 2 ||
					res[len(res)-1] != '.' || res[len(res)-2] != '.' {
					if len(res) > 2 {
						lastSlashIndex := len(res) - lastSegmentLength - 1
						if lastSlashIndex == -1 {
							res = res[:0]
							lastSegmentLength = 0
						} else {
							res = res[:lastSlashIndex]
							lastSegmentLength = len(res) - 1 - lastIndexByte(res, separator)
						}
						lastSlash = i
						dots = 0
						continue
					} else if len(res) != 0 {
						res = res[:0]
						lastSegmentLength = 0
						lastSlash = i
						dots = 0
						continue
					}
				}
				if allowAboveRoot {
					if len(res) > 0 {
						res = append(res, separator, '.', '.')
					} else {
						res = append(res, '.', '.')
					}
					lastSegmentLength = 2
				}
			} else {
				if len(res) > 0 {
					res = append(res, separator)
				}
				res = append(res, path[lastSlash+1:i]...)
				lastSegmentLength = i - lastSlash - 1
			}
			lastSlash = i
			dots = 0
		} else if code == '.' && dots != -1 {
			dots++
		} else {
			dots = -1
		}
	}
	return string(res)
}

func lastIndexByte(b []byte, c byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// Resolve is path.resolve(...args).
//
// Node reads a working directory when the arguments do not make an absolute
// path: process.cwd(), or for path.win32, when they name a drive without a
// root, the drive's directory (process.env['=X:'] for drive X:, then
// process.cwd(), and the drive's root when that one is on another drive).
// Where Node reads it and dir is nil, Resolve returns false and the device
// whose directory Node reads: "" for process.cwd(), or the drive. Given that
// directory as dir, Resolve finishes as Node does and returns true.
func (p Path) Resolve(args []string, dir *string) (resolved string, device string, ok bool) {
	if p.win32 {
		return win32Resolve(args, dir)
	}
	return posixResolve(args, dir)
}

func posixResolve(args []string, dir *string) (string, string, bool) {
	if len(args) == 0 || len(args) == 1 && (args[0] == "" || args[0] == ".") {
		if dir == nil {
			return "", "", false
		}
		if cwd := *dir; charCodeAt(cwd, 0) == '/' {
			return cwd, "", true
		}
	}
	resolvedPath := ""
	resolvedAbsolute := false

	for i := len(args) - 1; i >= 0 && !resolvedAbsolute; i-- {
		path := args[i]
		// Skip empty entries
		if len(path) == 0 {
			continue
		}
		resolvedPath = path + "/" + resolvedPath
		resolvedAbsolute = path[0] == '/'
	}

	if !resolvedAbsolute {
		if dir == nil {
			return "", "", false
		}
		cwd := *dir
		resolvedPath = cwd + "/" + resolvedPath
		resolvedAbsolute = charCodeAt(cwd, 0) == '/'
	}

	// Normalize the path
	resolvedPath = normalizeString(resolvedPath, !resolvedAbsolute, '/', isPosixPathSeparator)

	if resolvedAbsolute {
		return "/" + resolvedPath, "", true
	}
	if len(resolvedPath) > 0 {
		return resolvedPath, "", true
	}
	return ".", "", true
}

func win32Resolve(args []string, dir *string) (string, string, bool) {
	resolvedDevice := ""
	resolvedTail := ""
	resolvedAbsolute := false

	for i := len(args) - 1; i >= -1; i-- {
		var path string
		if i >= 0 {
			path = args[i]
			// Skip empty entries
			if len(path) == 0 {
				continue
			}
		} else {
			if dir == nil {
				return "", resolvedDevice, false
			}
			path = *dir
			// Fast path for current directory
			if len(resolvedDevice) == 0 && (len(args) == 0 ||
				len(args) == 1 && (args[0] == "" || args[0] == ".") && isPathSeparator(charCodeAt(path, 0))) {
				return path, "", true
			}
		}

		length := len(path)
		rootEnd := 0
		device := ""
		isAbsolute := false
		// The working directory can be empty (process.cwd() replaced).
		code := charCodeAt(path, 0)

		// Try to match a root
		if length == 1 {
			if isPathSeparator(code) {
				// `path` contains just a path separator
				rootEnd = 1
				isAbsolute = true
			}
		} else if isPathSeparator(code) {
			// Possible UNC root

			// If we started with a separator, we know we at least have an
			// absolute path of some kind (UNC or otherwise)
			isAbsolute = true

			if isPathSeparator(path[1]) {
				// Matched double path separator at beginning
				j := 2
				last := j
				// Match 1 or more non-path separators
				for j < length && !isPathSeparator(path[j]) {
					j++
				}
				if j < length && j != last {
					firstPart := path[last:j]
					// Matched!
					last = j
					// Match 1 or more path separators
					for j < length && isPathSeparator(path[j]) {
						j++
					}
					if j < length && j != last {
						// Matched!
						last = j
						// Match 1 or more non-path separators
						for j < length && !isPathSeparator(path[j]) {
							j++
						}
						if j == length || j != last {
							if firstPart != "." && firstPart != "?" {
								// We matched a UNC root
								device = `\\` + firstPart + `\` + path[last:j]
								rootEnd = j
							} else {
								// We matched a device root (e.g. \\\\.\\PHYSICALDRIVE0)
								device = `\\` + firstPart
								rootEnd = 4
							}
						}
					}
				}
			} else {
				rootEnd = 1
			}
		} else if isWindowsDeviceRoot(code) && path[1] == ':' {
			// Possible device root
			device = path[:2]
			rootEnd = 2
			if length > 2 && isPathSeparator(path[2]) {
				// Treat separator following drive name as an absolute path
				// indicator
				isAbsolute = true
				rootEnd = 3
			}
		}

		if len(device) > 0 {
			if len(resolvedDevice) > 0 {
				if !equalFoldDevice(device, resolvedDevice) {
					// This path points to another device so it is not applicable
					continue
				}
			} else {
				resolvedDevice = device
			}
		}

		if resolvedAbsolute {
			if len(resolvedDevice) > 0 {
				break
			}
		} else {
			resolvedTail = path[rootEnd:] + `\` + resolvedTail
			resolvedAbsolute = isAbsolute
			if isAbsolute && len(resolvedDevice) > 0 {
				break
			}
		}
	}

	// Normalize the tail path
	resolvedTail = normalizeString(resolvedTail, !resolvedAbsolute, '\\', isPathSeparator)

	if resolvedAbsolute {
		return resolvedDevice + `\` + resolvedTail, "", true
	}
	if s := resolvedDevice + resolvedTail; s != "" {
		return s, "", true
	}
	return ".", "", true
}

// Normalize is path.normalize(path).
func (p Path) Normalize(path string) string {
	if p.win32 {
		return win32Normalize(path)
	}
	return posixNormalize(path)
}

func posixNormalize(path string) string {
	if len(path) == 0 {
		return "."
	}

	isAbsolute := path[0] == '/'
	trailingSeparator := path[len(path)-1] == '/'

	// Normalize the path
	path = normalizeString(path, !isAbsolute, '/', isPosixPathSeparator)

	if len(path) == 0 {
		if isAbsolute {
			return "/"
		}
		if trailingSeparator {
			return "./"
		}
		return "."
	}
	if trailingSeparator {
		path += "/"
	}

	if isAbsolute {
		return "/" + path
	}
	return path
}

func win32Normalize(path string) string {
	length := len(path)
	if length == 0 {
		return "."
	}
	rootEnd := 0
	device := ""
	hasDevice := false
	isAbsolute := false
	code := path[0]

	// Try to match a root
	if length == 1 {
		// `path` contains just a single char, exit early to avoid
		// unnecessary work
		if isPosixPathSeparator(code) {
			return `\`
		}
		return path
	}
	if isPathSeparator(code) {
		// Possible UNC root

		// If we started with a separator, we know we at least have an absolute
		// path of some kind (UNC or otherwise)
		isAbsolute = true

		if isPathSeparator(path[1]) {
			// Matched double path separator at beginning
			j := 2
			last := j
			// Match 1 or more non-path separators
			for j < length && !isPathSeparator(path[j]) {
				j++
			}
			if j < length && j != last {
				firstPart := path[last:j]
				// Matched!
				last = j
				// Match 1 or more path separators
				for j < length && isPathSeparator(path[j]) {
					j++
				}
				if j < length && j != last {
					// Matched!
					last = j
					// Match 1 or more non-path separators
					for j < length && !isPathSeparator(path[j]) {
						j++
					}
					if j == length || j != last {
						if firstPart == "." || firstPart == "?" {
							// We matched a device root (e.g. \\\\.\\PHYSICALDRIVE0)
							device = `\\` + firstPart
							hasDevice = true
							rootEnd = 4
							colonIndex := strings.IndexByte(path, ':')
							// Special case: handle \\?\COM1: or similar reserved device paths
							possibleDevice := ""
							if colonIndex+1 > 4 {
								possibleDevice = path[4 : colonIndex+1]
							}
							if isWindowsReservedName(possibleDevice, len(possibleDevice)-1) {
								device = `\\?\` + possibleDevice
								rootEnd = 4 + len(possibleDevice)
							}
						} else if j == length {
							// We matched a UNC root only
							// Return the normalized version of the UNC root since there
							// is nothing left to process
							return `\\` + firstPart + `\` + path[last:] + `\`
						} else {
							// We matched a UNC root with leftovers
							device = `\\` + firstPart + `\` + path[last:j]
							hasDevice = true
							rootEnd = j
						}
					}
				}
			}
		} else {
			rootEnd = 1
		}
	} else {
		colonIndex := strings.IndexByte(path, ':')
		if colonIndex > 0 {
			if isWindowsDeviceRoot(code) && colonIndex == 1 {
				device = path[:2]
				hasDevice = true
				rootEnd = 2
				if length > 2 && isPathSeparator(path[2]) {
					isAbsolute = true
					rootEnd = 3
				}
			} else if isWindowsReservedName(path, colonIndex) {
				device = path[:colonIndex+1]
				hasDevice = true
				rootEnd = colonIndex + 1
			}
		}
	}

	tail := ""
	if rootEnd < length {
		tail = normalizeString(path[rootEnd:], !isAbsolute, '\\', isPathSeparator)
	}
	if len(tail) == 0 && !isAbsolute {
		tail = "."
	}
	if len(tail) > 0 && isPathSeparator(path[length-1]) {
		tail += `\`
	}
	if !isAbsolute && !hasDevice && strings.IndexByte(path, ':') >= 0 {
		// If the original path was not absolute and if we have not been able to
		// resolve it relative to a particular device, we need to ensure that the
		// `tail` has not become something that Windows might interpret as an
		// absolute path. See CVE-2024-36139.
		if len(tail) >= 2 && isWindowsDeviceRoot(tail[0]) && tail[1] == ':' {
			return `.\` + tail
		}
		for index := strings.IndexByte(path, ':'); index != -1; {
			if index == length-1 || isPathSeparator(path[index+1]) {
				return `.\` + tail
			}
			next := strings.IndexByte(path[index+1:], ':')
			if next == -1 {
				break
			}
			index += 1 + next
		}
	}
	if isWindowsReservedName(path, strings.IndexByte(path, ':')) {
		return `.\` + device + tail
	}
	if !hasDevice {
		if isAbsolute {
			return `\` + tail
		}
		return tail
	}
	if isAbsolute {
		return device + `\` + tail
	}
	return device + tail
}

// IsAbsolute is path.isAbsolute(path).
func (p Path) IsAbsolute(path string) bool {
	if !p.win32 {
		return len(path) > 0 && path[0] == '/'
	}
	length := len(path)
	if length == 0 {
		return false
	}
	code := path[0]
	return isPathSeparator(code) ||
		// Possible device root
		length > 2 && isWindowsDeviceRoot(code) && path[1] == ':' && isPathSeparator(path[2])
}

// Join is path.join(...args).
func (p Path) Join(args []string) string {
	if p.win32 {
		return win32Join(args)
	}
	if len(args) == 0 {
		return "."
	}
	path := make([]string, 0, len(args))
	for _, arg := range args {
		if len(arg) > 0 {
			path = append(path, arg)
		}
	}
	if len(path) == 0 {
		return "."
	}
	return posixNormalize(strings.Join(path, "/"))
}

func win32Join(args []string) string {
	if len(args) == 0 {
		return "."
	}

	path := make([]string, 0, len(args))
	for _, arg := range args {
		if len(arg) > 0 {
			path = append(path, arg)
		}
	}

	if len(path) == 0 {
		return "."
	}

	firstPart := path[0]
	joined := strings.Join(path, `\`)

	// Make sure that the joined path doesn't start with two slashes, because
	// normalize() will mistake it for a UNC path then.
	//
	// This step is skipped when it is very clear that the user actually
	// intended to point at a UNC path. This is assumed when the first
	// non-empty string arguments starts with exactly two slashes followed by
	// at least one more non-slash character.
	//
	// Note that for normalize() to treat a path as a UNC path it needs to
	// have at least 2 components, so we don't filter for that here.
	// This means that the user can use join to construct UNC paths from
	// a server name and a share name; for example:
	//   path.join('//server', 'share') -> '\\\\server\\share\\')
	needsReplace := true
	slashCount := 0
	if isPathSeparator(firstPart[0]) {
		slashCount++
		firstLen := len(firstPart)
		if firstLen > 1 && isPathSeparator(firstPart[1]) {
			slashCount++
			if firstLen > 2 {
				if isPathSeparator(firstPart[2]) {
					slashCount++
				} else {
					// We matched a UNC path in the first part
					needsReplace = false
				}
			}
		}
	}
	if needsReplace {
		// Find any more consecutive slashes we need to replace
		for slashCount < len(joined) && isPathSeparator(joined[slashCount]) {
			slashCount++
		}

		// Replace the slashes if needed
		if slashCount >= 2 {
			joined = `\` + joined[slashCount:]
		}
	}

	// Skip normalization when reserved device names are present
	reserved := false
	for part := range strings.SplitSeq(joined, `\`) {
		// Node skips the empty parts consecutive backslashes and the ends
		// make, which have no colon.
		if colonIndex := strings.IndexByte(part, ':'); colonIndex != -1 && isWindowsReservedName(part, colonIndex) {
			reserved = true
			break
		}
	}
	if reserved {
		// Replace forward slashes with backslashes
		return strings.ReplaceAll(joined, "/", `\`)
	}

	return win32Normalize(joined)
}

// Dirname is path.dirname(path).
func (p Path) Dirname(path string) string {
	if p.win32 {
		return win32Dirname(path)
	}
	if len(path) == 0 {
		return "."
	}
	hasRoot := path[0] == '/'
	end := -1
	matchedSlash := true
	for i := len(path) - 1; i >= 1; i-- {
		if path[i] == '/' {
			if !matchedSlash {
				end = i
				break
			}
		} else {
			// We saw the first non-path separator
			matchedSlash = false
		}
	}

	if end == -1 {
		if hasRoot {
			return "/"
		}
		return "."
	}
	if hasRoot && end == 1 {
		return "//"
	}
	return path[:end]
}

func win32Dirname(path string) string {
	length := len(path)
	if length == 0 {
		return "."
	}
	rootEnd := -1
	offset := 0
	code := path[0]

	if length == 1 {
		// `path` contains just a path separator, exit early to avoid
		// unnecessary work or a dot.
		if isPathSeparator(code) {
			return path
		}
		return "."
	}

	// Try to match a root
	if isPathSeparator(code) {
		// Possible UNC root

		rootEnd = 1
		offset = 1

		if isPathSeparator(path[1]) {
			// Matched double path separator at the beginning
			j := 2
			last := j
			// Match 1 or more non-path separators
			for j < length && !isPathSeparator(path[j]) {
				j++
			}
			if j < length && j != last {
				// Matched!
				last = j
				// Match 1 or more path separators
				for j < length && isPathSeparator(path[j]) {
					j++
				}
				if j < length && j != last {
					// Matched!
					last = j
					// Match 1 or more non-path separators
					for j < length && !isPathSeparator(path[j]) {
						j++
					}
					if j == length {
						// We matched a UNC root only
						return path
					}
					if j != last {
						// We matched a UNC root with leftovers

						// Offset by 1 to include the separator after the UNC root to
						// treat it as a "normal root" on top of a (UNC) root
						rootEnd = j + 1
						offset = j + 1
					}
				}
			}
		}
		// Possible device root
	} else if isWindowsDeviceRoot(code) && path[1] == ':' {
		if length > 2 && isPathSeparator(path[2]) {
			rootEnd = 3
		} else {
			rootEnd = 2
		}
		offset = rootEnd
	}

	end := -1
	matchedSlash := true
	for i := length - 1; i >= offset; i-- {
		if isPathSeparator(path[i]) {
			if !matchedSlash {
				end = i
				break
			}
		} else {
			// We saw the first non-path separator
			matchedSlash = false
		}
	}

	if end == -1 {
		if rootEnd == -1 {
			return "."
		}
		end = rootEnd
	}
	return path[:end]
}

// Basename is path.basename(path), without a suffix.
func (p Path) Basename(path string) string {
	start := 0
	end := -1
	matchedSlash := true
	isSeparator := isPosixPathSeparator
	if p.win32 {
		isSeparator = isPathSeparator
		// Check for a drive letter prefix so as not to mistake the following
		// path separator as an extra separator at the end of the path that can be
		// disregarded
		if len(path) >= 2 && isWindowsDeviceRoot(path[0]) && path[1] == ':' {
			start = 2
		}
	}

	for i := len(path) - 1; i >= start; i-- {
		if isSeparator(path[i]) {
			// If we reached a path separator that was not part of a set of path
			// separators at the end of the string, stop now
			if !matchedSlash {
				start = i + 1
				break
			}
		} else if end == -1 {
			// We saw the first non-path separator, mark this as the end of our
			// path component
			matchedSlash = false
			end = i + 1
		}
	}

	if end == -1 {
		return ""
	}
	return path[start:end]
}

// Extname is path.extname(path).
func (p Path) Extname(path string) string {
	start := 0
	startDot := -1
	startPart := 0
	end := -1
	matchedSlash := true
	// Track the state of characters (if any) we see before our first dot and
	// after any path separator we find
	preDotState := 0
	isSeparator := isPosixPathSeparator
	if p.win32 {
		isSeparator = isPathSeparator
		// Check for a drive letter prefix so as not to mistake the following
		// path separator as an extra separator at the end of the path that can be
		// disregarded
		if len(path) >= 2 && path[1] == ':' && isWindowsDeviceRoot(path[0]) {
			start = 2
			startPart = 2
		}
	}

	for i := len(path) - 1; i >= start; i-- {
		code := path[i]
		if isSeparator(code) {
			// If we reached a path separator that was not part of a set of path
			// separators at the end of the string, stop now
			if !matchedSlash {
				startPart = i + 1
				break
			}
			continue
		}
		if end == -1 {
			// We saw the first non-path separator, mark this as the end of our
			// extension
			matchedSlash = false
			end = i + 1
		}
		if code == '.' {
			// If this is our first dot, mark it as the start of our extension
			if startDot == -1 {
				startDot = i
			} else if preDotState != 1 {
				preDotState = 1
			}
		} else if startDot != -1 {
			// We saw a non-dot and non-path separator before our dot, so we should
			// have a good chance at having a non-empty extension
			preDotState = -1
		}
	}

	if startDot == -1 ||
		end == -1 ||
		// We saw a non-dot character immediately before the dot
		preDotState == 0 ||
		// The (right-most) trimmed path component is exactly '..'
		preDotState == 1 && startDot == end-1 && startDot == startPart+1 {
		return ""
	}
	return path[startDot:end]
}

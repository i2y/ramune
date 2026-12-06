// Command nodeconstants writes the tables of internal/nodeconst: the
// constants of Node.js v26.14.0's internalBinding('constants') that depend on
// the platform (os.constants and fs.constants), and the errors of its
// internalBinding('uv').
//
//	go run ./scripts/nodeconstants <node>
//
// <node> is a directory holding these files of Node.js v26.14.0, at their
// paths in Node's repository: src/node_constants.cc, deps/uv/include/uv.h
// and deps/uv/include/uv/{errno,unix,win}.h.
//
// Node defines a constant when the system's headers define its macro
// (#ifdef E2BIG), and libuv's error codes are negated errno values or libuv's
// own numbers. The command runs the preprocessor directives of those files as
// a compiler for the platform would, with the macros of the platform's
// system headers, then evaluates each NODE_DEFINE_CONSTANT of the functions
// that fill those objects and each code of libuv's UV_ERRNO_MAP. The system
// macros come from:
//
//   - darwin and linux: Go's syscall package (GOROOT's
//     src/syscall/zerrors_<goos>_<goarch>.go, generated from the system
//     headers), with the macros below that it does not have (unistd.h's
//     access modes, dlfcn.h's flags) and without the ones the headers Node is
//     built with no longer define;
//   - windows: the Universal CRT's and Winsock's values below, which Go's
//     syscall package does not use.
//
// Each platform's tables go to a file of their own, so a program holds its
// platform's only. A platform with several architectures in one file
// (darwin, windows) must give the same tables for each.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// nodeVersion is the Node.js release whose files the command reads.
const nodeVersion = "v26.14.0"

// outputDir is where the tables go, relative to the module root.
const outputDir = "internal/nodeconst"

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/nodeconstants <node source directory>")
	}
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "nodeconstants:", err)
		os.Exit(1)
	}
}

// A platform is one file of tables.
type platform struct {
	// file names the file, zconst_<file>.go, whose suffix is its build
	// constraint.
	file string
	// variants are the GOOS_GOARCH of Go's syscall tables the platform's
	// tables are made from, all of which must give the same tables. Windows
	// has none.
	variants []string
	// defines are the further macros of the compiler and the system headers,
	// by name, with their bodies.
	defines map[string]string
	// undefined are macros of Go's tables that the system headers Node is
	// built with do not define.
	undefined []string
}

// accessModes are unistd.h's, which Go's syscall package does not all have.
var accessModes = map[string]string{"F_OK": "0", "R_OK": "4", "W_OK": "2", "X_OK": "1"}

// darwinDefines are Apple clang's and the macOS SDK's.
var darwinDefines = map[string]string{
	"__APPLE__": "1",
	"__MACH__":  "1",
	// Node's own, on every system but Windows (node.gypi).
	"__POSIX__": "1",
	// <dlfcn.h>
	"RTLD_LAZY":   "0x1",
	"RTLD_NOW":    "0x2",
	"RTLD_LOCAL":  "0x4",
	"RTLD_GLOBAL": "0x8",
}

// glibcDefines are g++'s and glibc's. g++ defines _GNU_SOURCE.
var glibcDefines = map[string]string{
	"__linux__":   "1",
	"__POSIX__":   "1",
	"_GNU_SOURCE": "1",
}

// glibcDlfcn are glibc's bits/dlfcn.h; MIPS has its own.
var (
	glibcDlfcn     = map[string]string{"RTLD_LAZY": "0x00001", "RTLD_NOW": "0x00002", "RTLD_DEEPBIND": "0x00008", "RTLD_GLOBAL": "0x00100", "RTLD_LOCAL": "0"}
	glibcMIPSDlfcn = map[string]string{"RTLD_LAZY": "0x0001", "RTLD_NOW": "0x0002", "RTLD_DEEPBIND": "0x00010", "RTLD_GLOBAL": "0x0004", "RTLD_LOCAL": "0"}
)

// glibcUndefined are macros that some of Go's Linux tables have and glibc no
// longer defines: SIGUNUSED went in glibc 2.26 (signal(7)).
var glibcUndefined = []string{"SIGUNUSED"}

// archDefines are the compilers' architecture macros, by GOARCH.
var archDefines = map[string]string{
	"386":      "__i386__",
	"amd64":    "__x86_64__",
	"arm":      "__arm__",
	"arm64":    "__aarch64__",
	"loong64":  "__loongarch__",
	"mips":     "__mips__",
	"mipsle":   "__mips__",
	"mips64":   "__mips__",
	"mips64le": "__mips__",
	"ppc64":    "__powerpc__",
	"ppc64le":  "__powerpc__",
	"riscv64":  "__riscv",
	"s390x":    "__s390x__",
}

// windowsDefines are the Universal CRT's and Winsock's, as MSVC and clang-cl
// see them. The CRT's values are those of the ABI that MinGW-w64's headers
// share; which names exist follows the Universal CRT's headers.
var windowsDefines = map[string]string{
	"_WIN32": "1",
	// <corecrt.h>: the POSIX names without a leading underscore are
	// declared (__STDC__ is not defined).
	"_CRT_INTERNAL_NONSTDC_NAMES": "1",

	// <errno.h>
	"EPERM": "1", "ENOENT": "2", "ESRCH": "3", "EINTR": "4", "EIO": "5", "ENXIO": "6",
	"E2BIG": "7", "ENOEXEC": "8", "EBADF": "9", "ECHILD": "10", "EAGAIN": "11", "ENOMEM": "12",
	"EACCES": "13", "EFAULT": "14", "EBUSY": "16", "EEXIST": "17", "EXDEV": "18", "ENODEV": "19",
	"ENOTDIR": "20", "EISDIR": "21", "EINVAL": "22", "ENFILE": "23", "EMFILE": "24", "ENOTTY": "25",
	"EFBIG": "27", "ENOSPC": "28", "ESPIPE": "29", "EROFS": "30", "EMLINK": "31", "EPIPE": "32",
	"EDOM": "33", "ERANGE": "34", "EDEADLK": "36", "ENAMETOOLONG": "38", "ENOLCK": "39",
	"ENOSYS": "40", "ENOTEMPTY": "41", "EILSEQ": "42", "STRUNCATE": "80", "EDEADLOCK": "EDEADLK",
	// <errno.h>'s POSIX supplement
	"EADDRINUSE": "100", "EADDRNOTAVAIL": "101", "EAFNOSUPPORT": "102", "EALREADY": "103",
	"EBADMSG": "104", "ECANCELED": "105", "ECONNABORTED": "106", "ECONNREFUSED": "107",
	"ECONNRESET": "108", "EDESTADDRREQ": "109", "EHOSTUNREACH": "110", "EIDRM": "111",
	"EINPROGRESS": "112", "EISCONN": "113", "ELOOP": "114", "EMSGSIZE": "115", "ENETDOWN": "116",
	"ENETRESET": "117", "ENETUNREACH": "118", "ENOBUFS": "119", "ENODATA": "120", "ENOLINK": "121",
	"ENOMSG": "122", "ENOPROTOOPT": "123", "ENOSR": "124", "ENOSTR": "125", "ENOTCONN": "126",
	"ENOTRECOVERABLE": "127", "ENOTSOCK": "128", "ENOTSUP": "129", "EOPNOTSUPP": "130",
	"EOTHER": "131", "EOVERFLOW": "132", "EOWNERDEAD": "133", "EPROTO": "134",
	"EPROTONOSUPPORT": "135", "EPROTOTYPE": "136", "ETIME": "137", "ETIMEDOUT": "138",
	"ETXTBSY": "139", "EWOULDBLOCK": "140",

	// <signal.h>
	"SIGINT": "2", "SIGILL": "4", "SIGABRT_COMPAT": "6", "SIGFPE": "8", "SIGSEGV": "11",
	"SIGTERM": "15", "SIGBREAK": "21", "SIGABRT": "22",

	// <fcntl.h>
	"_O_RDONLY": "0x0000", "_O_WRONLY": "0x0001", "_O_RDWR": "0x0002", "_O_APPEND": "0x0008",
	"_O_CREAT": "0x0100", "_O_TRUNC": "0x0200", "_O_EXCL": "0x0400", "_O_TEXT": "0x4000",
	"_O_BINARY": "0x8000", "_O_WTEXT": "0x10000", "_O_U16TEXT": "0x20000", "_O_U8TEXT": "0x40000",
	"_O_RAW": "_O_BINARY", "_O_NOINHERIT": "0x0080", "_O_TEMPORARY": "0x0040",
	"_O_SHORT_LIVED": "0x1000", "_O_OBTAIN_DIR": "0x2000", "_O_SEQUENTIAL": "0x0020",
	"_O_RANDOM": "0x0010",
	"O_RDONLY":  "_O_RDONLY", "O_WRONLY": "_O_WRONLY", "O_RDWR": "_O_RDWR", "O_APPEND": "_O_APPEND",
	"O_CREAT": "_O_CREAT", "O_TRUNC": "_O_TRUNC", "O_EXCL": "_O_EXCL", "O_TEXT": "_O_TEXT",
	"O_BINARY": "_O_BINARY", "O_RAW": "_O_BINARY", "O_TEMPORARY": "_O_TEMPORARY",
	"O_NOINHERIT": "_O_NOINHERIT", "O_SEQUENTIAL": "_O_SEQUENTIAL", "O_RANDOM": "_O_RANDOM",

	// <sys/stat.h>
	"_S_IFMT": "0xF000", "_S_IFDIR": "0x4000", "_S_IFCHR": "0x2000", "_S_IFIFO": "0x1000",
	"_S_IFREG": "0x8000", "_S_IREAD": "0x0100", "_S_IWRITE": "0x0080", "_S_IEXEC": "0x0040",
	"S_IFMT": "_S_IFMT", "S_IFDIR": "_S_IFDIR", "S_IFCHR": "_S_IFCHR", "S_IFREG": "_S_IFREG",
	"S_IREAD": "_S_IREAD", "S_IWRITE": "_S_IWRITE", "S_IEXEC": "_S_IEXEC",

	// <winerror.h>, through <winsock2.h>
	"WSABASEERR": "10000",
	"WSAEINTR":   "10004", "WSAEBADF": "10009", "WSAEACCES": "10013", "WSAEFAULT": "10014",
	"WSAEINVAL": "10022", "WSAEMFILE": "10024", "WSAEWOULDBLOCK": "10035",
	"WSAEINPROGRESS": "10036", "WSAEALREADY": "10037", "WSAENOTSOCK": "10038",
	"WSAEDESTADDRREQ": "10039", "WSAEMSGSIZE": "10040", "WSAEPROTOTYPE": "10041",
	"WSAENOPROTOOPT": "10042", "WSAEPROTONOSUPPORT": "10043", "WSAESOCKTNOSUPPORT": "10044",
	"WSAEOPNOTSUPP": "10045", "WSAEPFNOSUPPORT": "10046", "WSAEAFNOSUPPORT": "10047",
	"WSAEADDRINUSE": "10048", "WSAEADDRNOTAVAIL": "10049", "WSAENETDOWN": "10050",
	"WSAENETUNREACH": "10051", "WSAENETRESET": "10052", "WSAECONNABORTED": "10053",
	"WSAECONNRESET": "10054", "WSAENOBUFS": "10055", "WSAEISCONN": "10056",
	"WSAENOTCONN": "10057", "WSAESHUTDOWN": "10058", "WSAETOOMANYREFS": "10059",
	"WSAETIMEDOUT": "10060", "WSAECONNREFUSED": "10061", "WSAELOOP": "10062",
	"WSAENAMETOOLONG": "10063", "WSAEHOSTDOWN": "10064", "WSAEHOSTUNREACH": "10065",
	"WSAENOTEMPTY": "10066", "WSAEPROCLIM": "10067", "WSAEUSERS": "10068", "WSAEDQUOT": "10069",
	"WSAESTALE": "10070", "WSAEREMOTE": "10071", "WSASYSNOTREADY": "10091",
	"WSAVERNOTSUPPORTED": "10092", "WSANOTINITIALISED": "10093", "WSAEDISCON": "10101",
	"WSAENOMORE": "10102", "WSAECANCELLED": "10103", "WSAEINVALIDPROCTABLE": "10104",
	"WSAEINVALIDPROVIDER": "10105", "WSAEPROVIDERFAILEDINIT": "10106",
	"WSASYSCALLFAILURE": "10107", "WSASERVICE_NOT_FOUND": "10108", "WSATYPE_NOT_FOUND": "10109",
	"WSA_E_NO_MORE": "10110", "WSA_E_CANCELLED": "10111", "WSAEREFUSED": "10112",
}

func platforms() []platform {
	ps := []platform{{
		file:     "darwin",
		variants: []string{"darwin_amd64", "darwin_arm64"},
		defines:  darwinDefines,
	}}
	for _, arch := range []string{"386", "amd64", "arm", "arm64", "loong64", "mips", "mips64", "mips64le", "mipsle", "ppc64", "ppc64le", "riscv64", "s390x"} {
		defines := maps.Clone(glibcDefines)
		if strings.HasPrefix(arch, "mips") {
			maps.Copy(defines, glibcMIPSDlfcn)
		} else {
			maps.Copy(defines, glibcDlfcn)
		}
		ps = append(ps, platform{
			file:      "linux_" + arch,
			variants:  []string{"linux_" + arch},
			defines:   defines,
			undefined: glibcUndefined,
		})
	}
	return append(ps, platform{file: "windows", defines: windowsDefines})
}

// The fields of the tables, in the order the file lists them.
var fields = []string{"OS", "Dlopen", "Errno", "Signals", "Priority", "Fs"}

// constantObjects are the objects of CreatePerContextProperties whose
// constants the tables hold, by their variable there.
var constantObjects = map[string]string{
	"os_constants":       "OS",
	"dlopen_constants":   "Dlopen",
	"err_constants":      "Errno",
	"sig_constants":      "Signals",
	"priority_constants": "Priority",
	"fs_constants":       "Fs",
}

type constant struct {
	name  string
	value int64
}

type uvError struct {
	value         int64
	name, message string
}

type tables struct {
	constants map[string][]constant // by field
	uv        []uvError
}

func run(nodeDir string) error {
	read := func(path string) (string, error) {
		b, err := os.ReadFile(filepath.Join(nodeDir, filepath.FromSlash(path)))
		return string(b), err
	}
	files := map[string]string{}
	for _, path := range []string{"src/node_constants.cc", "deps/uv/include/uv.h", "deps/uv/include/uv/errno.h", "deps/uv/include/uv/unix.h", "deps/uv/include/uv/win.h"} {
		text, err := read(path)
		if err != nil {
			return err
		}
		files[path] = text
	}
	for _, p := range platforms() {
		var got *tables
		variants := p.variants
		if len(variants) == 0 {
			variants = []string{""}
		}
		for _, v := range variants {
			macros, err := systemMacros(p, v)
			if err != nil {
				return fmt.Errorf("%s: %w", p.file, err)
			}
			t, err := evaluate(files, macros)
			if err != nil {
				return fmt.Errorf("%s (%s): %w", p.file, v, err)
			}
			if got != nil && !t.equal(got) {
				return fmt.Errorf("%s: %s gives other tables than %s", p.file, v, variants[0])
			}
			got = t
		}
		src, err := got.source(p.file)
		if err != nil {
			return fmt.Errorf("%s: %w", p.file, err)
		}
		if err := os.WriteFile(filepath.Join(outputDir, "zconst_"+p.file+".go"), src, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// zerrorsLine is a constant of Go's syscall tables: a name and an integer,
// bare or as an Errno or Signal.
var zerrorsLine = regexp.MustCompile(`^\s+([A-Z][A-Z0-9_]*)\s*=\s*(?:Errno|Signal)?\(?(-?0x[0-9a-f]+|-?[0-9]+)\)?\s*$`)

// zerrorsName are the names Node's constants and libuv's error codes test.
var zerrorsName = regexp.MustCompile(`^(E[A-Z0-9]+|SIG[A-Z0-9]+|O_[A-Z0-9_]+|S_I[A-Z0-9]+|[FRWX]_OK)$`)

// systemMacros returns the macros of a platform's system headers and
// compiler, for one variant (GOOS_GOARCH of Go's tables, or "").
func systemMacros(p platform, variant string) (map[string]string, error) {
	macros := map[string]string{}
	if variant != "" {
		goroot, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			return nil, fmt.Errorf("go env GOROOT: %w", err)
		}
		path := filepath.Join(strings.TrimSpace(string(goroot)), "src", "syscall", "zerrors_"+variant+".go")
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(string(b), "\n") {
			m := zerrorsLine.FindStringSubmatch(line)
			if m == nil || !zerrorsName.MatchString(m[1]) {
				continue
			}
			if old, ok := macros[m[1]]; ok && old != m[2] {
				return nil, fmt.Errorf("%s: %s is both %s and %s", path, m[1], old, m[2])
			}
			macros[m[1]] = m[2]
		}
		for _, name := range p.undefined {
			delete(macros, name)
		}
		for name, value := range accessModes {
			if old, ok := macros[name]; ok && mustInt(old) != mustInt(value) {
				return nil, fmt.Errorf("%s: %s is %s, not %s", path, name, old, value)
			}
			macros[name] = value
		}
		_, arch, _ := strings.Cut(variant, "_")
		def, ok := archDefines[arch]
		if !ok {
			return nil, fmt.Errorf("no architecture macro for %s", arch)
		}
		macros[def] = "1"
	}
	for name, body := range p.defines {
		if old, ok := macros[name]; ok && old != body {
			return nil, fmt.Errorf("%s is both %s and %s", name, old, body)
		}
		macros[name] = body
	}
	return macros, nil
}

func mustInt(s string) int64 {
	v, err := strconv.ParseInt(s, 0, 64)
	if err != nil {
		panic(err)
	}
	return v
}

// nodeConstantLine is a NODE_DEFINE_CONSTANT statement.
var nodeConstantLine = regexp.MustCompile(`^\s*NODE_DEFINE_CONSTANT\((\w+),\s*(\w+)\);\s*$`)

// defineCallLine is a call of a function that fills a constants object.
var defineCallLine = regexp.MustCompile(`^\s*(Define\w+Constants)\((\w+)\);\s*$`)

// functionLine starts a function definition.
var functionLine = regexp.MustCompile(`^void (\w+)\(`)

// evaluate runs the preprocessor over libuv's headers and node_constants.cc
// with the given system macros and returns the tables.
func evaluate(files map[string]string, system map[string]string) (*tables, error) {
	pp := newPreprocessor(files)
	for name, body := range system {
		if err := pp.define(name, body); err != nil {
			return nil, err
		}
	}
	// libuv's error codes are the enumerators of uv_errno_t, UV_<name> =
	// UV__<name> for each entry of UV_ERRNO_MAP, which take their values
	// where the enumeration expands the map: uv.h undefines UV__ERR at its
	// end.
	var uv []uvError
	err := pp.run("deps/uv/include/uv.h", func(line string) error {
		if strings.TrimSpace(line) != "UV_ERRNO_MAP(XX)" || uv != nil {
			return nil
		}
		xx, ok := pp.macros["XX"]
		if !ok || !xx.function || tokensText(xx.body) != "UV_ ## code = UV__ ## code ," {
			return errors.New("UV_ERRNO_MAP(XX) is not uv_errno_t's")
		}
		var err error
		uv, err = pp.errnoMap()
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(uv) == 0 {
		return nil, errors.New("uv.h does not define uv_errno_t")
	}
	// The enumerators node_constants.cc uses, which are not macros.
	for _, enum := range []string{"uv_dirent_type_t", "uv_udp_flags"} {
		if err := pp.defineEnum(enum); err != nil {
			return nil, err
		}
	}

	// The constants of each Define function, and which object each fills.
	// A constant is evaluated where it is defined, since the macros it uses
	// may be undefined after it; only the functions that fill the objects
	// of the tables must have values for all of theirs.
	type defined struct {
		constant
		err error
	}
	byFunction := map[string][]defined{}
	fills := map[string][]string{} // object variable → functions, in call order
	var direct []constant          // NODE_DEFINE_CONSTANT on os_constants
	function := ""
	err = pp.run("src/node_constants.cc", func(line string) error {
		if m := functionLine.FindStringSubmatch(line); m != nil {
			function = m[1]
			return nil
		}
		if strings.TrimRight(line, " \t") == "}" {
			function = ""
			return nil
		}
		if m := nodeConstantLine.FindStringSubmatch(line); m != nil {
			value, err := pp.value(m[2])
			if m[1] == "target" {
				byFunction[function] = append(byFunction[function], defined{constant{m[2], value}, err})
				return nil
			}
			if function != "CreatePerContextProperties" || m[1] != "os_constants" {
				return fmt.Errorf("%s: unexpected NODE_DEFINE_CONSTANT(%s, %s)", function, m[1], m[2])
			}
			if err != nil {
				return fmt.Errorf("%s: %w", m[2], err)
			}
			direct = append(direct, constant{m[2], value})
			return nil
		}
		if function == "CreatePerContextProperties" {
			if m := defineCallLine.FindStringSubmatch(line); m != nil {
				fills[m[2]] = append(fills[m[2]], m[1])
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	t := &tables{constants: map[string][]constant{"OS": direct}, uv: uv}
	for variable, field := range constantObjects {
		if field == "OS" {
			continue
		}
		if len(fills[variable]) == 0 {
			return nil, fmt.Errorf("no Define function fills %s", variable)
		}
		for _, fn := range fills[variable] {
			for _, d := range byFunction[fn] {
				if d.err != nil {
					return nil, fmt.Errorf("%s: %s: %w", fn, d.name, d.err)
				}
				t.constants[field] = append(t.constants[field], d.constant)
			}
		}
	}
	for field := range t.constants {
		seen := map[string]bool{}
		for _, c := range t.constants[field] {
			if seen[c.name] {
				return nil, fmt.Errorf("%s defines %s twice", field, c.name)
			}
			seen[c.name] = true
		}
	}

	return t, nil
}

// errnoMap evaluates the entries of UV_ERRNO_MAP: the code UV__<name> of
// each, with its name and message. No two have one code: libuv's
// uv_err_name_r and uv_strerror_r switch over the codes, which would not
// compile.
func (pp *preprocessor) errnoMap() ([]uvError, error) {
	m, ok := pp.macros["UV_ERRNO_MAP"]
	if !ok || !m.function || len(m.params) != 1 {
		return nil, errors.New("uv.h has no UV_ERRNO_MAP(XX)")
	}
	var out []uvError
	body := m.body
	for i := 0; i < len(body); i++ {
		if body[i].text != m.params[0] {
			continue
		}
		if i+5 >= len(body) || body[i+1].text != "(" || body[i+2].kind != tokIdent || body[i+3].text != "," || body[i+4].kind != tokString || body[i+5].text != ")" {
			return nil, fmt.Errorf("UV_ERRNO_MAP: unexpected entry at %q", body[i+1].text)
		}
		name := body[i+2].text
		message, err := strconv.Unquote(body[i+4].text)
		if err != nil {
			return nil, fmt.Errorf("UV_ERRNO_MAP: %s: %w", name, err)
		}
		value, err := pp.value("UV__" + name)
		if err != nil {
			return nil, fmt.Errorf("UV__%s: %w", name, err)
		}
		if j := slices.IndexFunc(out, func(e uvError) bool { return e.value == value }); j >= 0 {
			return nil, fmt.Errorf("UV_ERRNO_MAP: %s and %s are both %d", out[j].name, name, value)
		}
		out = append(out, uvError{value, name, message})
		i += 5
	}
	return out, nil
}

// tokensText is the text of tokens, separated by spaces.
func tokensText(toks []token) string {
	texts := make([]string, len(toks))
	for i, t := range toks {
		texts[i] = t.text
	}
	return strings.Join(texts, " ")
}

func (t *tables) equal(u *tables) bool {
	if !slices.Equal(t.uv, u.uv) {
		return false
	}
	for _, f := range fields {
		if !slices.Equal(t.constants[f], u.constants[f]) {
			return false
		}
	}
	return true
}

// source returns the Go file of a platform's tables.
func (t *tables) source(file string) ([]byte, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by scripts/nodeconstants from Node.js %s; DO NOT EDIT.\n\n", nodeVersion)
	constraint := strings.ReplaceAll(file, "_", " && ")
	fmt.Fprintf(&b, "//go:build %s\n\npackage nodeconst\n\nvar tables = &Tables{\n", constraint)
	for _, f := range fields {
		if len(t.constants[f]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%s: []Constant{\n", f)
		for _, c := range t.constants[f] {
			fmt.Fprintf(&b, "{%q, %d},\n", c.name, c.value)
		}
		b.WriteString("},\n")
	}
	b.WriteString("UV: []UVError{\n")
	for _, e := range t.uv {
		fmt.Fprintf(&b, "{%d, %q, %q},\n", e.value, e.name, e.message)
	}
	b.WriteString("},\n}\n")
	return format.Source(b.Bytes())
}

// The preprocessor: the directives of C and C++ that the files use, over
// integer constant expressions.

type tokKind int

const (
	tokIdent tokKind = iota
	tokNumber
	tokString
	tokChar
	tokPunct
)

type token struct {
	kind tokKind
	text string
}

type macro struct {
	function bool
	params   []string
	body     []token
}

type preprocessor struct {
	files  map[string]string
	macros map[string]*macro
}

func newPreprocessor(files map[string]string) *preprocessor {
	return &preprocessor{files: files, macros: map[string]*macro{}}
}

// define defines an object-like macro.
func (pp *preprocessor) define(name, body string) error {
	toks, err := tokenize(body)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	pp.macros[name] = &macro{body: toks}
	return nil
}

// includes are the files the run follows into, by the name a directive
// gives, relative to the including file's directory.
func (pp *preprocessor) include(from, name string) (string, bool) {
	path := filepath.ToSlash(filepath.Join(filepath.Dir(from), name))
	if _, ok := pp.files[path]; ok {
		return path, true
	}
	return "", false
}

// conditional is an #if group being read.
type conditional struct {
	outer  bool // the enclosing group is active
	active bool // the current branch is active
	taken  bool // a branch of the group has been taken
}

// run reads a file's directives, following the includes it has, and gives
// each line of code in an active branch to code, if not nil.
func (pp *preprocessor) run(path string, code func(line string) error) error {
	var stack []conditional
	active := func() bool { return len(stack) == 0 || stack[len(stack)-1].active }
	lines := logicalLines(stripComments(pp.files[path]))
	for n, line := range lines {
		fail := func(err error) error { return fmt.Errorf("%s:%d: %w", path, n+1, err) }
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			if active() && code != nil && trimmed != "" {
				if err := code(line); err != nil {
					return fail(err)
				}
			}
			continue
		}
		rest := strings.TrimSpace(trimmed[1:])
		directive := rest
		if i := strings.IndexFunc(rest, func(r rune) bool { return !isIdentRune(r) }); i >= 0 {
			directive, rest = rest[:i], strings.TrimSpace(rest[i:])
		} else {
			rest = ""
		}
		switch directive {
		case "if", "ifdef", "ifndef":
			c := conditional{outer: active()}
			if c.outer {
				var v bool
				switch directive {
				case "if":
					x, err := pp.condition(rest)
					if err != nil {
						return fail(err)
					}
					v = x
				case "ifdef":
					_, v = pp.macros[rest]
				case "ifndef":
					_, defined := pp.macros[rest]
					v = !defined
				}
				c.active, c.taken = v, v
			}
			stack = append(stack, c)
		case "elif":
			if len(stack) == 0 {
				return fail(errors.New("#elif outside #if"))
			}
			c := &stack[len(stack)-1]
			if !c.outer || c.taken {
				c.active = false
				continue
			}
			v, err := pp.condition(rest)
			if err != nil {
				return fail(err)
			}
			c.active, c.taken = v, v
		case "else":
			if len(stack) == 0 {
				return fail(errors.New("#else outside #if"))
			}
			c := &stack[len(stack)-1]
			c.active = c.outer && !c.taken
			c.taken = true
		case "endif":
			if len(stack) == 0 {
				return fail(errors.New("#endif outside #if"))
			}
			stack = stack[:len(stack)-1]
		default:
			if !active() {
				continue
			}
			switch directive {
			case "define":
				if err := pp.defineDirective(rest); err != nil {
					return fail(err)
				}
			case "undef":
				delete(pp.macros, rest)
			case "include":
				if name, ok := strings.CutPrefix(rest, `"`); ok {
					name = strings.TrimSuffix(name, `"`)
					if inc, ok := pp.include(path, name); ok {
						if err := pp.run(inc, code); err != nil {
							return err
						}
					}
				}
			case "error":
				return fail(fmt.Errorf("#error %s", rest))
			}
		}
	}
	if len(stack) != 0 {
		return fmt.Errorf("%s: unterminated #if", path)
	}
	return nil
}

// defineDirective reads the rest of a #define line.
func (pp *preprocessor) defineDirective(rest string) error {
	i := strings.IndexFunc(rest, func(r rune) bool { return !isIdentRune(r) })
	if i < 0 {
		pp.macros[rest] = &macro{}
		return nil
	}
	name, rest := rest[:i], rest[i:]
	m := &macro{}
	if strings.HasPrefix(rest, "(") {
		end := strings.Index(rest, ")")
		if end < 0 {
			return fmt.Errorf("#define %s: unterminated parameters", name)
		}
		m.function = true
		for p := range strings.SplitSeq(rest[1:end], ",") {
			if p = strings.TrimSpace(p); p != "" {
				m.params = append(m.params, p)
			}
		}
		rest = rest[end+1:]
	}
	toks, err := tokenize(rest)
	if err != nil {
		return fmt.Errorf("#define %s: %w", name, err)
	}
	m.body = toks
	pp.macros[name] = m
	return nil
}

// defineEnum defines the enumerators of a C enumeration of uv.h, which is
// either "typedef enum {...} name;" or "enum name {...};", as macros.
func (pp *preprocessor) defineEnum(name string) error {
	text := stripComments(pp.files["deps/uv/include/uv.h"])
	q := regexp.QuoteMeta(name)
	re := regexp.MustCompile(`(?s)(?:typedef enum\s*\{([^}]*)\}\s*` + q + `\s*;|enum ` + q + `\s*\{([^}]*)\}\s*;)`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("uv.h has no enum %s", name)
	}
	body := m[1] + m[2]
	if strings.Contains(body, "#") {
		return fmt.Errorf("enum %s has directives", name)
	}
	next := int64(0)
	for item := range strings.SplitSeq(body, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		enumerator, expr, explicit := strings.Cut(item, "=")
		enumerator = strings.TrimSpace(enumerator)
		value := next
		if explicit {
			toks, err := tokenize(expr)
			if err != nil {
				return err
			}
			if value, err = pp.evalTokens(toks, false); err != nil {
				return fmt.Errorf("%s: %w", enumerator, err)
			}
		}
		if err := pp.define(enumerator, strconv.FormatInt(value, 10)); err != nil {
			return err
		}
		next = value + 1
	}
	return nil
}

// condition evaluates the expression of an #if or #elif.
func (pp *preprocessor) condition(expr string) (bool, error) {
	toks, err := tokenize(expr)
	if err != nil {
		return false, err
	}
	// defined X and defined(X) are evaluated before macros are expanded.
	var out []token
	for i := 0; i < len(toks); i++ {
		if toks[i].text != "defined" || toks[i].kind != tokIdent {
			out = append(out, toks[i])
			continue
		}
		name := ""
		switch {
		case i+1 < len(toks) && toks[i+1].kind == tokIdent:
			name = toks[i+1].text
			i++
		case i+3 < len(toks) && toks[i+1].text == "(" && toks[i+2].kind == tokIdent && toks[i+3].text == ")":
			name = toks[i+2].text
			i += 3
		default:
			return false, fmt.Errorf("malformed defined in %q", expr)
		}
		v := "0"
		if _, ok := pp.macros[name]; ok {
			v = "1"
		}
		out = append(out, token{tokNumber, v})
	}
	v, err := pp.evalTokens(out, true)
	return v != 0, err
}

// value evaluates a macro as an integer constant expression.
func (pp *preprocessor) value(name string) (int64, error) {
	if _, ok := pp.macros[name]; !ok {
		return 0, errors.New("not defined")
	}
	return pp.evalTokens([]token{{tokIdent, name}}, false)
}

// evalTokens expands the macros of an expression and evaluates it. In an
// #if, identifiers that remain are 0; elsewhere they are an error.
func (pp *preprocessor) evalTokens(toks []token, inIf bool) (int64, error) {
	expanded, err := pp.expand(toks, nil)
	if err != nil {
		return 0, err
	}
	for i, t := range expanded {
		if t.kind != tokIdent {
			continue
		}
		if !inIf {
			return 0, fmt.Errorf("%s is not a constant", t.text)
		}
		expanded[i] = token{tokNumber, "0"}
	}
	e := &evaluator{toks: expanded}
	v, err := e.conditional()
	if err != nil {
		return 0, err
	}
	if e.pos != len(e.toks) {
		return 0, fmt.Errorf("unexpected %q", e.toks[e.pos].text)
	}
	return v, nil
}

// expand replaces the macros of toks, except those being expanded.
func (pp *preprocessor) expand(toks []token, hidden []string) ([]token, error) {
	var out []token
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		m, ok := pp.macros[t.text]
		if t.kind != tokIdent || !ok || slices.Contains(hidden, t.text) {
			out = append(out, t)
			continue
		}
		body := m.body
		if m.function {
			if i+1 >= len(toks) || toks[i+1].text != "(" {
				out = append(out, t)
				continue
			}
			args, end, err := arguments(toks, i+1)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", t.text, err)
			}
			if len(args) != len(m.params) {
				return nil, fmt.Errorf("%s takes %d arguments, not %d", t.text, len(m.params), len(args))
			}
			body = nil
			for _, b := range m.body {
				if p := slices.Index(m.params, b.text); p >= 0 && b.kind == tokIdent {
					body = append(body, args[p]...)
				} else {
					body = append(body, b)
				}
			}
			i = end
		}
		expanded, err := pp.expand(body, append(slices.Clone(hidden), t.text))
		if err != nil {
			return nil, err
		}
		out = append(out, expanded...)
	}
	return out, nil
}

// arguments reads the arguments of a call of a function-like macro, from the
// opening parenthesis at open, and returns them with the index of the
// closing one.
func arguments(toks []token, open int) ([][]token, int, error) {
	var args [][]token
	var cur []token
	depth := 0
	for i := open + 1; i < len(toks); i++ {
		switch t := toks[i]; {
		case t.text == "(":
			depth++
		case t.text == ")" && depth > 0:
			depth--
		case t.text == ")":
			return append(args, cur), i, nil
		case t.text == "," && depth == 0:
			args = append(args, cur)
			cur = nil
			continue
		}
		cur = append(cur, toks[i])
	}
	return nil, 0, errors.New("unterminated arguments")
}

// evaluator evaluates an integer constant expression of tokens, with C's
// precedence.
type evaluator struct {
	toks []token
	pos  int
}

func (e *evaluator) peek() string {
	if e.pos < len(e.toks) {
		return e.toks[e.pos].text
	}
	return ""
}

func (e *evaluator) conditional() (int64, error) {
	c, err := e.binary(0)
	if err != nil || e.peek() != "?" {
		return c, err
	}
	e.pos++
	a, err := e.conditional()
	if err != nil {
		return 0, err
	}
	if e.peek() != ":" {
		return 0, errors.New("missing : in conditional expression")
	}
	e.pos++
	b, err := e.conditional()
	if err != nil {
		return 0, err
	}
	if c != 0 {
		return a, nil
	}
	return b, nil
}

// binaryOps are C's binary operators by precedence, lowest first.
var binaryOps = [][]string{
	{"||"}, {"&&"}, {"|"}, {"^"}, {"&"}, {"==", "!="}, {"<", ">", "<=", ">="}, {"<<", ">>"}, {"+", "-"}, {"*", "/", "%"},
}

func (e *evaluator) binary(level int) (int64, error) {
	if level == len(binaryOps) {
		return e.unary()
	}
	x, err := e.binary(level + 1)
	if err != nil {
		return 0, err
	}
	for slices.Contains(binaryOps[level], e.peek()) {
		op := e.peek()
		e.pos++
		y, err := e.binary(level + 1)
		if err != nil {
			return 0, err
		}
		b := func(v bool) int64 {
			if v {
				return 1
			}
			return 0
		}
		switch op {
		case "||":
			x = b(x != 0 || y != 0)
		case "&&":
			x = b(x != 0 && y != 0)
		case "|":
			x |= y
		case "^":
			x ^= y
		case "&":
			x &= y
		case "==":
			x = b(x == y)
		case "!=":
			x = b(x != y)
		case "<":
			x = b(x < y)
		case ">":
			x = b(x > y)
		case "<=":
			x = b(x <= y)
		case ">=":
			x = b(x >= y)
		case "<<":
			x <<= y
		case ">>":
			x >>= y
		case "+":
			x += y
		case "-":
			x -= y
		case "*":
			x *= y
		case "/", "%":
			if y == 0 {
				return 0, errors.New("division by zero")
			}
			if op == "/" {
				x /= y
			} else {
				x %= y
			}
		}
	}
	return x, nil
}

func (e *evaluator) unary() (int64, error) {
	switch e.peek() {
	case "!", "~", "-", "+":
		op := e.peek()
		e.pos++
		x, err := e.unary()
		if err != nil {
			return 0, err
		}
		switch op {
		case "!":
			if x == 0 {
				return 1, nil
			}
			return 0, nil
		case "~":
			return ^x, nil
		case "-":
			return -x, nil
		}
		return x, nil
	case "(":
		e.pos++
		x, err := e.conditional()
		if err != nil {
			return 0, err
		}
		if e.peek() != ")" {
			return 0, errors.New("missing )")
		}
		e.pos++
		return x, nil
	}
	if e.pos >= len(e.toks) {
		return 0, errors.New("unexpected end of expression")
	}
	t := e.toks[e.pos]
	if t.kind != tokNumber {
		return 0, fmt.Errorf("unexpected %q", t.text)
	}
	e.pos++
	text := strings.TrimRight(t.text, "uUlL")
	v, err := strconv.ParseInt(text, 0, 64)
	if err != nil {
		return 0, fmt.Errorf("number %q: %w", t.text, err)
	}
	return v, nil
}

// puncts are the punctuators the tokenizer knows, longest first.
var puncts = []string{"...", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||", "##", "->", "(", ")", ",", "!", "~", "-", "+", "*", "/", "%", "<", ">", "&", "^", "|", "?", ":", "#", "[", "]", "{", "}", ";", ".", "="}

func isIdentRune(r rune) bool {
	return r == '_' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9'
}

func tokenize(s string) ([]token, error) {
	var toks []token
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			j := i
			for j < len(s) && isIdentRune(rune(s[j])) {
				j++
			}
			toks = append(toks, token{tokIdent, s[i:j]})
			i = j
		case '0' <= c && c <= '9':
			j := i
			for j < len(s) && (isIdentRune(rune(s[j])) || s[j] == '.') {
				j++
			}
			toks = append(toks, token{tokNumber, s[i:j]})
			i = j
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated literal in %q", s)
			}
			kind := tokString
			if c == '\'' {
				kind = tokChar
			}
			toks = append(toks, token{kind, s[i : j+1]})
			i = j + 1
		default:
			matched := false
			for _, p := range puncts {
				if strings.HasPrefix(s[i:], p) {
					toks = append(toks, token{tokPunct, p})
					i += len(p)
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("unexpected %q in %q", c, s)
			}
		}
	}
	return toks, nil
}

// stripComments replaces the comments of C or C++ source with spaces, keeping
// its line breaks, and leaves string and character literals as they are. A
// literal ends at the end of its line.
func stripComments(src string) string {
	b := []byte(src)
	for i := 0; i < len(b); i++ {
		switch {
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			b[i], b[i+1] = ' ', ' '
			for i += 2; i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/'); i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			if i < len(b) {
				b[i], b[i+1] = ' ', ' '
				i++
			}
		case b[i] == '"' || b[i] == '\'':
			quote := b[i]
			for i++; i < len(b) && b[i] != quote && b[i] != '\n'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		}
	}
	return string(b)
}

// logicalLines splits source into lines, joining a line that ends in a
// backslash with the next, and keeps the count of lines by leaving the joined
// ones empty.
func logicalLines(src string) []string {
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		for j := i; strings.HasSuffix(strings.TrimRight(lines[i], " \t\r"), "\\") && j+1 < len(lines); {
			j++
			lines[i] = strings.TrimSuffix(strings.TrimRight(lines[i], " \t\r"), "\\") + " " + lines[j]
			lines[j] = ""
		}
	}
	return lines
}

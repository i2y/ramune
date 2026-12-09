package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// NodeVersion is the Node.js version whose APIs Ramune implements: the
// version npm's engine checks compare package engines with.
const NodeVersion = "26.14.0"

// platform is the os, cpu and libc npm-install-checks compares a
// package's os, cpu and libc fields with.
type platform struct {
	os, cpu, libc string
}

var currentPlatform = sync.OnceValue(func() platform {
	p := platform{os: nodePlatformName(runtime.GOOS), cpu: nodeArchName(runtime.GOARCH)}
	if p.os == "linux" {
		p.libc = linuxLibcFamily()
	}
	return p
})

// nodePlatformName is process.platform for a GOOS.
func nodePlatformName(goos string) string {
	switch goos {
	case "windows":
		return "win32"
	case "solaris", "illumos":
		return "sunos"
	}
	return goos
}

// nodeArchName is process.arch for a GOARCH.
func nodeArchName(goarch string) string {
	switch goarch {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	case "mipsle":
		return "mipsel"
	case "ppc64le":
		return "ppc64"
	}
	return goarch
}

// linuxLibcFamily is npm-install-checks' libc family: what /usr/bin/ldd
// says it is, else the C library's dynamic loader found on the system
// (where Node reads its own process's report).
func linuxLibcFamily() string {
	if content, err := os.ReadFile("/usr/bin/ldd"); err == nil {
		switch {
		case strings.Contains(string(content), "musl"):
			return "musl"
		case strings.Contains(string(content), "GNU C Library"):
			return "glibc"
		}
		return ""
	}
	if m, _ := filepath.Glob("/lib/ld-musl-*.so.1"); len(m) > 0 {
		return "musl"
	}
	for _, pattern := range []string{"/lib*/ld-linux*.so*", "/lib/*/ld-linux*.so*", "/lib*/libc.so.6", "/lib/*/libc.so.6"} {
		if m, _ := filepath.Glob(pattern); len(m) > 0 {
			return "glibc"
		}
	}
	return ""
}

// checkList is npm-install-checks' checkList: value matches none of the
// list's negated (!) entries, and one of the others if there are any;
// "any" alone matches everything.
func checkList(value string, list []string) bool {
	if len(list) == 1 && list[0] == "any" {
		return true
	}
	negated := 0
	match := false
	for _, entry := range list {
		if test, ok := strings.CutPrefix(entry, "!"); ok {
			negated++
			if value == test {
				return false
			}
		} else {
			match = match || value == entry
		}
	}
	return match || negated == len(list)
}

// platformError is EBADPLATFORM.
type platformError struct {
	pkg      string
	m        *manifest
	platform platform
}

func (e *platformError) Error() string {
	var want []string
	for _, f := range []struct {
		name string
		list []string
	}{{"os", e.m.OS}, {"cpu", e.m.CPU}, {"libc", e.m.Libc}} {
		if f.list != nil {
			want = append(want, fmt.Sprintf("%s %s", f.name, strings.Join(f.list, ",")))
		}
	}
	current := fmt.Sprintf("os %s, cpu %s", e.platform.os, e.platform.cpu)
	if e.platform.libc != "" {
		current += ", libc " + e.platform.libc
	}
	return fmt.Sprintf("unsupported platform for %s: wants %s (current: %s)", e.pkg, strings.Join(want, ", "), current)
}

// checkPlatform is npm-install-checks' checkPlatform.
func checkPlatform(m *manifest, p platform) bool {
	if m.OS != nil && !checkList(p.os, m.OS) {
		return false
	}
	if m.CPU != nil && !checkList(p.cpu, m.CPU) {
		return false
	}
	if m.Libc != nil && (p.libc == "" || !checkList(p.libc, m.Libc)) {
		return false
	}
	return true
}

// engineOK is npm-install-checks' checkEngine for Node's version: the
// npm engine is not checked, as npm itself does not check it when it
// picks versions.
func engineOK(m *manifest) bool {
	if m.enginesNodeInvalid {
		return false
	}
	node, ok := m.Engines["node"]
	if !ok || node == "" {
		return true
	}
	return satisfies(NodeVersion, node, semverPre)
}

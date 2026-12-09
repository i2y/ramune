package ramune

import (
	"net/netip"
	"strings"
)

// lookupHostsFile is glibc's files source for hosts: the lines of
// /etc/hosts as nss_files/files-hosts.c's parse_line reads them (through
// files-parse.c's LINE_PARSER), matched as its gethostbyname3_r and
// gethostbyname4_r match them. A '#' ends a line; fields are separated by
// C's isspace; the first is the address, the second the canonical name and
// the rest aliases. A line matches when the canonical name or an alias is
// host, compared as __strcasecmp compares in the C locale, and gives one
// address, in file order. family 4 takes an IPv4 address, an IPv4-mapped
// IPv6 address as its IPv4 address and ::1 as 127.0.0.1; family 6 takes an
// IPv6 address; family 0 takes either, in its own family. An address
// inet_pton does not parse, such as one with a zone, skips the line.
func lookupHostsFile(contents, host string, family int) []netip.Addr {
	var out []netip.Addr
	for _, line := range strings.Split(contents, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := cFields(line)
		if len(f) < 2 {
			continue
		}
		match := false
		for _, name := range f[1:] {
			if asciiEqualFold(name, host) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		a, err := netip.ParseAddr(f[0])
		if err != nil || a.Zone() != "" {
			continue
		}
		switch family {
		case 4:
			if a.Is4() {
				out = append(out, a)
			} else if a.Is4In6() {
				out = append(out, a.Unmap())
			} else if a == netip.IPv6Loopback() {
				out = append(out, netip.AddrFrom4([4]byte{127, 0, 0, 1}))
			}
		case 6:
			if a.Is6() {
				out = append(out, a)
			}
		default:
			out = append(out, a)
		}
	}
	return out
}

// cFields splits s around runs of C's isspace characters.
func cFields(s string) []string {
	var out []string
	start := -1
	for i := 0; i < len(s); i++ {
		if cIsSpace(s[i]) {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// asciiEqualFold reports whether a and b are equal with ASCII letters
// compared without case, as the C locale's strcasecmp compares them.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

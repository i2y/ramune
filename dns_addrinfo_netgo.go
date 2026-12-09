//go:build linux && netgo

package ramune

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"github.com/i2y/ramune/internal/addrselect"
)

// The netgo lookup uses Go's resolver, which reads /etc/hosts,
// /etc/resolv.conf and the files/dns ordering of nsswitch.conf but cannot
// use libc's other nsswitch modules or their caches. AI_ADDRCONFIG uses
// glibc check_pf's exact loopback rules and decides the lookup family before
// the resolver runs.

func netgoResolver() *net.Resolver {
	return &net.Resolver{PreferGo: true}
}

func netgoDNSErrorStatus(err error) int {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return uvEAINoname
		}
		if dnsErr.IsTimeout || dnsErr.IsTemporary {
			return uvEAIAgain
		}
	}
	return uvEAIFail
}

func netgoMappedAddress(ip net.IP) string {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ""
	}
	a = a.Unmap()
	if !a.Is4() {
		return ""
	}
	return netip.AddrFrom16(a.As16()).String()
}

func netgoFilesLookup(host string, family int) (int, []netip.Addr) {
	b, err := os.ReadFile("/etc/hosts")
	if err != nil {
		return nssUnavail, nil
	}
	ips := lookupHostsFile(string(b), host, family)
	if len(ips) == 0 {
		return nssNotFound, nil
	}
	return nssSuccess, ips
}

func netgoDNSLookup(host string, family int) (int, []netip.Addr) {
	network := map[int]string{0: "ip", 4: "ip4", 6: "ip6"}[family]
	ips, err := netgoResolver().LookupIP(context.Background(), network, host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			if dnsErr.IsNotFound {
				return nssNotFound, nil
			}
			if dnsErr.IsTimeout || dnsErr.IsTemporary {
				return nssTryAgain, nil
			}
		}
		var addrErr *net.AddrError
		if errors.As(err, &addrErr) {
			return nssNotFound, nil
		}
		return nssUnavail, nil
	}
	if len(ips) == 0 {
		return nssNotFound, nil
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if a, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, a)
		}
	}
	return nssSuccess, out
}

// netgoLookupFamily consults files and dns in nsswitch order. Sources pure
// Go does not implement, such as mdns4_minimal, myhostname and resolve, are
// skipped. Go's dns source still reads /etc/hosts itself. For the names
// glibc's files rules match, that is harmless because files SUCCESS stops the
// search; when glibc files does not match, Go can differ because it normalizes
// trailing dots and ASCII-lowercase names into one hosts key and has no
// per-family line conversion. Those names can still produce Go's hosts answer.
func netgoLookupFamily(host string, family int) (int, []netip.Addr) {
	contents := ""
	if b, err := os.ReadFile("/etc/nsswitch.conf"); err == nil {
		contents = string(b)
	}
	last := nssNotFound
	for _, src := range parseNSSwitchHosts(contents) {
		var status int
		var ips []netip.Addr
		switch src.name {
		case "files":
			status, ips = netgoFilesLookup(host, family)
		case "dns":
			status, ips = netgoDNSLookup(host, family)
		default:
			continue
		}
		last = status
		if nssAction(src, status) {
			return status, ips
		}
	}
	return last, nil
}

func netgoNSSStatus(status int) int {
	switch status {
	case nssNotFound:
		return uvEAINoname
	case nssTryAgain:
		return uvEAIAgain
	default:
		return uvEAIFail
	}
}

// libcGetaddrinfo is uv__getaddrinfo_work over glibc's files source, Go's
// resolver as the dns source, and glibc's nsswitch ordering. AI_V4MAPPED and
// AI_ALL have getaddrinfo's AF_INET6 meaning; AI_ADDRCONFIG has already
// narrowed or rejected the requested family before this point.
func libcGetaddrinfo(host string, family, hints int) (int, []string) {
	ascii := lookupASCII(host)
	if hints&netgoAIAddrConfig != 0 {
		// When the addresses cannot be read, glibc's __check_pf counts
		// both families as configured.
		seen4, seen6 := true, true
		if addrs, err := net.InterfaceAddrs(); err == nil {
			seen4, seen6 = addrConfigFamilies(addrs)
		}
		var unavailable bool
		family, unavailable = addrConfigDecision(family, hints, seen4, seen6)
		if unavailable {
			return uvEAINoname, nil
		}
	}
	status, ips := netgoLookupFamily(ascii, family)
	var mapped []netip.Addr
	if family == 6 && hints&netgoAIV4Mapped != 0 && (hints&netgoAIAll != 0 || len(ips) == 0) {
		_, ips4 := netgoLookupFamily(ascii, 4)
		for _, ip := range ips4 {
			b := ip.As4()
			mapped = append(mapped, netip.AddrFrom16([16]byte{10: 0xff, 11: 0xff, 12: b[0], 13: b[1], 14: b[2], 15: b[3]}))
		}
	}
	if family == 6 {
		if hints&netgoAIAll != 0 {
			ips = append(ips, mapped...)
		} else if len(ips) == 0 {
			ips = mapped
		}
	}
	if len(ips) == 0 {
		return netgoNSSStatus(status), nil
	}
	addrselect.Sort(ips)
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.String()
	}
	return 0, out
}

func netgoServiceName(port int) string {
	if b, err := os.ReadFile("/etc/services"); err == nil {
		if name, ok := lookupServiceName(string(b), port, "tcp"); ok {
			return name
		}
	}
	return strconv.Itoa(port)
}

// libcGetnameinfo is uv__getnameinfo_work with NI_NAMEREQD over Go's reverse
// resolver and the services file. NI_DGRAM is not set, so the service lookup
// is getservbyport's default tcp lookup. A host no reverse answer names is
// EAI_NONAME, as NI_NAMEREQD makes it.
func libcGetnameinfo(ip string, port int) (int, string, string) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return uvEAIFamily, "", ""
	}
	a = a.Unmap().WithZone("")
	if !a.Is4() && !a.Is6() {
		return uvEAIFamily, "", ""
	}
	names, err := netgoResolver().LookupAddr(context.Background(), a.String())
	if err != nil {
		return netgoDNSErrorStatus(err), "", ""
	}
	if len(names) == 0 {
		return uvEAINoname, "", ""
	}
	host := strings.TrimSuffix(names[0], ".")
	service := netgoServiceName(port)
	// The libc call uses NI_MAXHOST bytes including the NUL and a 32-byte
	// service buffer. A name that does not fit is EAI_OVERFLOW there too.
	if len(host)+1 > 1025 || len(service)+1 > 32 {
		return uvEAIOverflow, "", ""
	}
	return 0, host, service
}

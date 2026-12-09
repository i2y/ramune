package ramune

import "net"

const (
	netgoAIV4Mapped   = 0x8
	netgoAIAll        = 0x10
	netgoAIAddrConfig = 0x20
)

var (
	addrConfigLoopback4 = net.IPv4(127, 0, 0, 1)
	addrConfigLoopback6 = net.ParseIP("::1")
)

// addrConfigFamilies is glibc check_pf's result: every IPv4 address except
// exactly 127.0.0.1 counts, and every IPv6 address except exactly ::1 counts.
func addrConfigFamilies(addrs []net.Addr) (seen4, seen6 bool) {
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		if ip4 := ipnet.IP.To4(); ip4 != nil {
			if !ip4.Equal(addrConfigLoopback4) {
				seen4 = true
			}
		} else if ip := ipnet.IP.To16(); ip != nil && !ip.Equal(addrConfigLoopback6) {
			seen6 = true
		}
	}
	return seen4, seen6
}

// addrConfigDecision applies AI_ADDRCONFIG before the lookup, as glibc does.
// The boolean is the immediate EAI_NONAME result for an unavailable explicit
// family.
func addrConfigDecision(family, hints int, seen4, seen6 bool) (int, bool) {
	if hints&netgoAIAddrConfig == 0 {
		return family, false
	}
	switch family {
	case 4:
		if !seen4 {
			return family, true
		}
	case 6:
		if !seen6 {
			return family, true
		}
	case 0:
		if seen4 && !seen6 {
			return 4, false
		}
		if seen6 && !seen4 {
			return 6, false
		}
	}
	return family, false
}

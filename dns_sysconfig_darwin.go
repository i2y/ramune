//go:build darwin

package ramune

import (
	"encoding/binary"
	"net/netip"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// dns_configuration_copy's private configd structures, in the layout of the
// dnsinfo.h c-ares vendors (deps/cares/src/lib/thirdparty/apple/dnsinfo.h,
// from configd's dnsinfo/dnsinfo.h). Every structure there is declared under
// #pragma pack(4), and every pointer field is a DNS_PTR union with a
// uint64_t, so a pointer takes 8 bytes at 4-byte alignment: dns_config_t's
// resolver pointer is at offset 4, not 8. The arrays the pointers lead to
// (dns_resolver_t **, struct sockaddr **, char **) hold native pointers.
const (
	dnsConfigNResolver           = 0  // int32_t
	dnsConfigResolver            = 4  // dns_resolver_t **
	dnsResolverDomain            = 0  // char *
	dnsResolverNNameserver       = 8  // int32_t
	dnsResolverNameserver        = 12 // struct sockaddr **
	dnsResolverPort              = 20 // uint16_t, then 2 bytes of padding
	dnsResolverNSearch           = 24 // int32_t
	dnsResolverSearch            = 28 // char **
	dnsResolverNSortaddr         = 36 // int32_t
	dnsResolverSortaddr          = 40 // dns_sortaddr_t **
	dnsResolverOptions           = 48 // char *
	dnsResolverTimeout           = 56 // uint32_t
	dnsResolverSearchOrder       = 60 // uint32_t
	dnsResolverIfIndex           = 64 // uint32_t
	dnsResolverFlags             = 68 // uint32_t
	dnsResolverReachFlags        = 72 // uint32_t
	dnsResolverServiceIdentifier = 76 // uint32_t
	dnsResolverCID               = 80 // char *
	dnsResolverIfName            = 88 // char *
	scFlagsReachable             = 1 << 1
	scFlagsConnectionOnTraffic   = 1 << 3
)

var dnsConfigAPI struct {
	once       sync.Once
	copy, free uintptr
}

func loadDNSConfigAPI() {
	dnsConfigAPI.once.Do(func() {
		for _, name := range []string{
			"/usr/lib/libSystem.dylib",
			"/System/Library/Frameworks/SystemConfiguration.framework/SystemConfiguration",
		} {
			h, err := purego.Dlopen(name, purego.RTLD_LAZY)
			if err != nil {
				continue
			}
			cp, _ := purego.Dlsym(h, "dns_configuration_copy")
			fr, _ := purego.Dlsym(h, "dns_configuration_free")
			if cp != 0 && fr != 0 {
				dnsConfigAPI.copy, dnsConfigAPI.free = cp, fr
				return
			}
		}
	})
}

// The fields are read byte by byte: under pack(4) a pointer can sit at an
// offset that is not a multiple of 8. Darwin's architectures are little-endian.
func bytesAt(base uintptr, off, n int) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(base+uintptr(off))), n)
}

func ptrAt(base uintptr, off int) uintptr {
	return uintptr(binary.LittleEndian.Uint64(bytesAt(base, off, 8)))
}

func intAt(base uintptr, off int) int {
	return int(int32(binary.LittleEndian.Uint32(bytesAt(base, off, 4))))
}

func uint32At(base uintptr, off int) uint32 {
	return binary.LittleEndian.Uint32(bytesAt(base, off, 4))
}

func uint16At(base uintptr, off int) uint16 {
	return binary.LittleEndian.Uint16(bytesAt(base, off, 2))
}

// readDarwinSockaddr converts one configd sockaddr to an IP and a host-order
// port. Darwin sockaddrs start with a length byte and a family byte.
func readDarwinSockaddr(sa uintptr) (netip.Addr, int, bool) {
	if sa == 0 {
		return netip.Addr{}, 0, false
	}
	family := int(*(*byte)(unsafe.Pointer(sa + 1)))
	port := int(binary.BigEndian.Uint16(unsafe.Slice((*byte)(unsafe.Pointer(sa+2)), 2)))
	switch family {
	case 2:
		var b [4]byte
		copy(b[:], unsafe.Slice((*byte)(unsafe.Pointer(sa+4)), 4))
		return netip.AddrFrom4(b), port, true
	case 30:
		var b [16]byte
		copy(b[:], unsafe.Slice((*byte)(unsafe.Pointer(sa+8)), 16))
		a := netip.AddrFrom16(b)
		if scope := binary.LittleEndian.Uint32(unsafe.Slice((*byte)(unsafe.Pointer(sa+24)), 4)); scope != 0 {
			a = a.WithZone(itoa(int(scope)))
		}
		return a, port, true
	}
	return netip.Addr{}, 0, false
}

func appendSearchOption(cfg *dnsResolverConfig, opt string) {
	for _, line := range []string{"options " + opt} {
		parsed := parseResolvConfText(line)
		if parsed.NDots != 1 {
			cfg.NDots = parsed.NDots
		}
		if parsed.Timeout != 2000 {
			cfg.Timeout = parsed.Timeout
		}
		if parsed.Tries != 3 {
			cfg.Tries = parsed.Tries
		}
		cfg.Rotate = cfg.Rotate || parsed.Rotate
		cfg.UseTCP = cfg.UseTCP || parsed.UseTCP
	}
}

// darwinResolverConfig is ares_init_sysconfig_macos. It returns false when
// configd cannot be reached; the caller then uses /etc/resolv.conf, c-ares's
// fallback on macOS.
func parseDarwinResolverConfig(p uintptr) dnsResolverConfig {
	cfg := dnsResolverConfig{NDots: 1, Timeout: 2000, Tries: 3}
	n := intAt(p, dnsConfigNResolver)
	resolvers := ptrAt(p, dnsConfigResolver)
	seenSearch := map[string]bool{}
	for i := 0; i < n; i++ {
		r := ptrAt(resolvers+uintptr(i)*8, 0)
		if r == 0 {
			continue
		}
		// Domain-specific resolvers are for scoped query routing, which c-ares
		// does not implement; ares_sysconfig_mac.c skips them.
		if ptrAt(r, dnsResolverDomain) != 0 {
			continue
		}
		reach := uint32At(r, dnsResolverReachFlags)
		if reach&(scFlagsReachable|scFlagsConnectionOnTraffic) == 0 {
			continue
		}
		count := intAt(r, dnsResolverNNameserver)
		if count <= 0 {
			continue
		}
		if searchp := ptrAt(r, dnsResolverSearch); searchp != 0 {
			for j, ns := 0, intAt(r, dnsResolverNSearch); j < ns; j++ {
				if sp := ptrAt(searchp+uintptr(j)*8, 0); sp != 0 {
					d := cStringAt(sp)
					if d != "" && !seenSearch[d] {
						seenSearch[d] = true
						cfg.Domains = append(cfg.Domains, d)
					}
				}
			}
		}
		if op := ptrAt(r, dnsResolverOptions); op != 0 {
			appendSearchOption(&cfg, cStringAt(op))
		}
		port := int(uint16At(r, dnsResolverPort))
		servers := ptrAt(r, dnsResolverNameserver)
		for j := 0; j < count; j++ {
			sa := ptrAt(servers+uintptr(j)*8, 0)
			ip, p2, ok := readDarwinSockaddr(sa)
			if !ok || isBlacklistedDNSServer(ip) {
				continue
			}
			if p2 == 0 {
				p2 = port
			}
			if p2 == 0 {
				p2 = 53
			}
			cfg.Servers = append(cfg.Servers, dnsServer{IP: ip, Port: p2})
		}
	}
	return cfg
}

func darwinResolverConfig() (dnsResolverConfig, bool) {
	loadDNSConfigAPI()
	cfg := dnsResolverConfig{NDots: 1, Timeout: 2000, Tries: 3}
	if dnsConfigAPI.copy == 0 {
		return cfg, false
	}
	p, _, _ := purego.SyscallN(dnsConfigAPI.copy)
	if p == 0 {
		return cfg, false
	}
	cfg = parseDarwinResolverConfig(p)
	purego.SyscallN(dnsConfigAPI.free, p)
	return cfg, len(cfg.Servers) != 0
}

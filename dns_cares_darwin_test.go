//go:build darwin

package ramune

import (
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// TestDarwinResolverConfig reads the host's configuration through
// dns_configuration_copy and checks every server against the nameservers
// scutil --dns prints, which reads the same configuration.
func TestDarwinResolverConfig(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin resolver configuration")
	}
	cfg, ok := darwinResolverConfig()
	if !ok || len(cfg.Servers) == 0 {
		// Sandboxes can deny the configd service even though libSystem and the
		// private symbols load. The parser itself is covered by
		// TestParseDarwinResolverConfigFixture.
		t.Skipf("dns_configuration_copy returned no configuration: ok=%v servers=%#v", ok, cfg.Servers)
	}
	for _, server := range cfg.Servers {
		if !server.IP.IsValid() || server.Port == 0 {
			t.Fatalf("bad server %#v", server)
		}
	}
	out, err := exec.Command("/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		t.Logf("servers %v; scutil --dns: %v", cfg.Servers, err)
		return
	}
	// The first section is the configuration dns_configuration_copy's
	// resolver array holds; the scoped resolvers follow it.
	text := string(out)
	if i := strings.Index(text, "DNS configuration (for scoped queries)"); i >= 0 {
		text = text[:i]
	}
	listed := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*nameserver\[\d+\]\s*:\s*(\S+)`).FindAllStringSubmatch(text, -1) {
		listed[m[1]] = true
	}
	for _, server := range cfg.Servers {
		if !listed[server.IP.String()] {
			t.Fatalf("server %v is not one scutil --dns lists: %v", server, listed)
		}
	}
	t.Logf("servers %v, search %v", cfg.Servers, cfg.Domains)
}

// TestParseDarwinResolverConfigFixture lays out a configuration at the
// offsets dnsinfo.h's #pragma pack(4) structures have (written out here, not
// taken from the reader's constants), with a reachable resolver, a
// domain-specific one and an unreachable one.
func TestParseDarwinResolverConfigFixture(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin resolver configuration")
	}
	// The configuration lives outside Go's heap, as configd's does, so that
	// the reader's pointer arithmetic is valid under checkptr (-race).
	mem, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(mem)
	base := uintptr(unsafe.Pointer(&mem[0]))
	at := func(off int) unsafe.Pointer { return unsafe.Pointer(base + uintptr(off)) }
	// Pointers at 4-byte offsets are written byte by byte.
	putptr := func(off int, v uintptr) {
		b := unsafe.Slice((*byte)(at(off)), 8)
		for i := range b {
			b[i] = byte(uint64(v) >> (8 * i))
		}
	}
	putint := func(off int, v int32) { *(*int32)(at(off)) = v }
	putu32 := func(off int, v uint32) { *(*uint32)(at(off)) = v }
	putu16 := func(off int, v uint16) { *(*uint16)(at(off)) = v }
	putstr := func(off int, v string) { copy(unsafe.Slice((*byte)(at(off)), len(v)+1), v) }
	putsockaddr4 := func(off int, ip [4]byte, port uint16) {
		*(*byte)(at(off)) = 16
		*(*byte)(at(off + 1)) = 2
		*(*byte)(at(off + 2)) = byte(port >> 8)
		*(*byte)(at(off + 3)) = byte(port)
		copy(unsafe.Slice((*byte)(at(off+4)), 4), ip[:])
	}

	// dns_config_t: n_resolver at 0, resolver at 4.
	resolverArray := 0x100
	putint(0, 3)
	putptr(4, base+uintptr(resolverArray))
	resolvers := []int{0x200, 0x300, 0x400}
	for i, r := range resolvers {
		putptr(resolverArray+8*i, base+uintptr(r))
	}
	// dns_resolver_t: domain 0, n_nameserver 8, nameserver 12, port 20,
	// n_search 24, search 28, options 48, reach_flags 72.
	resolver := func(r, servers, sockaddr int, ip [4]byte) {
		putint(r+8, 1)
		putptr(r+12, base+uintptr(servers))
		putu16(r+20, 53)
		putptr(servers, base+uintptr(sockaddr))
		putsockaddr4(sockaddr, ip, 0)
	}
	resolver(resolvers[0], 0x500, 0x520, [4]byte{192, 0, 2, 8})
	putu32(resolvers[0]+72, scFlagsReachable)
	putint(resolvers[0]+24, 1)
	putptr(resolvers[0]+28, base+0x540)
	putptr(0x540, base+0x560)
	putstr(0x560, "example.test")
	putptr(resolvers[0]+48, base+0x580)
	putstr(0x580, "ndots:2 timeout:3 attempts:4 rotate use-vc")
	// Domain-specific: skipped, as ares_sysconfig_mac.c skips it.
	resolver(resolvers[1], 0x600, 0x620, [4]byte{198, 51, 100, 1})
	putu32(resolvers[1]+72, scFlagsReachable)
	putptr(resolvers[1], base+0x640)
	putstr(0x640, "local")
	// Not reachable: skipped.
	resolver(resolvers[2], 0x700, 0x720, [4]byte{203, 0, 113, 1})

	cfg := parseDarwinResolverConfig(base)
	if len(cfg.Servers) != 1 || cfg.Servers[0].IP.String() != "192.0.2.8" || cfg.Servers[0].Port != 53 {
		t.Fatalf("servers %#v", cfg.Servers)
	}
	if len(cfg.Domains) != 1 || cfg.Domains[0] != "example.test" || cfg.NDots != 2 || cfg.Timeout != 3000 || cfg.Tries != 4 || !cfg.Rotate || !cfg.UseTCP {
		t.Fatalf("cfg %#v", cfg)
	}
}

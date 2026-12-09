//go:build darwin || (linux && !netgo)

package nodeos

import (
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	iffUp       = 0x1
	iffLoopback = 0x8
	iffRunning  = 0x40
)

// ifaddrsReader reads the fixed LP64 layout of struct ifaddrs. It is the same
// on Linux and Darwin; Darwin's sockaddr starts with sa_len, Linux's does not.
type ifaddrEntry struct {
	next    uintptr
	name    string
	flags   uint32
	addr    uintptr
	netmask uintptr
}

func readIfaddr(ptr uintptr) ifaddrEntry {
	u32 := func(off int) uint32 { return *(*uint32)(unsafe.Pointer(ptr + uintptr(off))) }
	uptr := func(off int) uintptr { return *(*uintptr)(unsafe.Pointer(ptr + uintptr(off))) }
	return ifaddrEntry{next: uptr(0), name: cStringAt(uptr(8)), flags: u32(16), addr: uptr(24), netmask: uptr(32)}
}

func saFamily(addr uintptr) int {
	if addr == 0 {
		return 0
	}
	if runtime.GOOS == "darwin" {
		return int(*(*byte)(unsafe.Pointer(addr + 1)))
	}
	return int(*(*uint16)(unsafe.Pointer(addr)))
}

func ipv4String(addr uintptr) string {
	if addr == 0 {
		return ""
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(addr+4)), 4)
	return net.IP(b).String()
}

func ipv6String(addr uintptr) string {
	if addr == 0 {
		return ""
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(addr+8)), 16)
	return net.IP(b).String()
}

func scopeID(addr uintptr) uint32 {
	if addr == 0 {
		return 0
	}
	return *(*uint32)(unsafe.Pointer(addr + 24))
}

func interfaceMAC(addr uintptr) [6]byte {
	var mac [6]byte
	if addr == 0 {
		return mac
	}
	var base uintptr
	if runtime.GOOS == "linux" {
		// sockaddr_ll: sll_addr starts at byte 12.
		base = addr + 12
	} else {
		// sockaddr_dl: LLADDR is sdl_data (byte 8) plus sdl_nlen (byte 5).
		base = addr + 8 + uintptr(*(*byte)(unsafe.Pointer(addr + 5)))
	}
	copy(mac[:], unsafe.Slice((*byte)(unsafe.Pointer(base)), 6))
	return mac
}

func macString(b [6]byte) string {
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

func afINET() int  { return syscall.AF_INET }
func afINET6() int { return syscall.AF_INET6 }
func physFamily() int {
	if runtime.GOOS == "linux" {
		return 17 // AF_PACKET on Linux.
	}
	return 18 // AF_LINK on Darwin.
}

func ifaddrExcluded(ent ifaddrEntry, physical bool) bool {
	if ent.flags&iffUp == 0 || ent.flags&iffRunning == 0 || ent.addr == 0 {
		return true
	}
	family := saFamily(ent.addr)
	phys := physFamily()
	if runtime.GOOS == "linux" {
		if family == phys {
			return !physical
		}
		if physical {
			return true
		}
	} else {
		if physical {
			return family != phys
		}
		if family == phys {
			return true
		}
	}
	return family != afINET() && family != afINET6()
}

// InterfaceAddresses is uv_interface_addresses over getifaddrs(3), in
// getifaddrs order, with linux.c's AF_PACKET and bsd-ifaddrs.c's AF_LINK
// physical-address passes.
func InterfaceAddresses() ([]InterfaceAddress, error) {
	loadLibcDB()
	if libcDB.getifaddrs == 0 || libcDB.freeifaddrs == 0 {
		return nil, syscall.ENOSYS
	}
	var list uintptr
	r, _, errno := purego.SyscallN(libcDB.getifaddrs, uintptr(unsafe.Pointer(&list)))
	if r != 0 {
		if errno != 0 {
			return nil, syscall.Errno(errno)
		}
		return nil, syscall.EIO
	}
	if list == 0 {
		return nil, nil
	}
	defer purego.SyscallN(libcDB.freeifaddrs, list)

	type rawEntry struct {
		name            string
		family          int
		addr, netmask   uintptr
		internal, valid bool
	}
	var entries []rawEntry
	for ptr := list; ptr != 0; {
		ent := readIfaddr(ptr)
		ptr = ent.next
		if ifaddrExcluded(ent, false) {
			continue
		}
		entries = append(entries, rawEntry{name: ent.name, family: saFamily(ent.addr), addr: ent.addr, netmask: ent.netmask, internal: ent.flags&iffLoopback != 0, valid: true})
	}
	out := make([]InterfaceAddress, len(entries))
	for i, ent := range entries {
		family := "IPv4"
		address := ipv4String(ent.addr)
		netmask := ipv4String(ent.netmask)
		if ent.family == afINET6() {
			family = "IPv6"
			address = ipv6String(ent.addr)
			netmask = ipv6String(ent.netmask)
			out[i].ScopeID = scopeID(ent.addr)
			out[i].HasScope = true
		}
		out[i].Name = ent.name
		out[i].Address = address
		out[i].Netmask = netmask
		out[i].Family = family
		out[i].Internal = ent.internal
		out[i].MAC = "00:00:00:00:00:00"
	}

	for ptr := list; ptr != 0; {
		ent := readIfaddr(ptr)
		ptr = ent.next
		if ifaddrExcluded(ent, true) {
			continue
		}
		mac := macString(interfaceMAC(ent.addr))
		for i := range out {
			if runtime.GOOS == "linux" {
				// Alias interfaces share the physical address when the entry
				// name is the physical interface's name or that name plus
				// a colon and alias number.
				n := len(ent.name)
				if strings.HasPrefix(out[i].Name, ent.name) && (len(out[i].Name) == n || (len(out[i].Name) > n && out[i].Name[n] == ':')) {
					out[i].MAC = mac
				}
			} else if out[i].Name == ent.name {
				out[i].MAC = mac
			}
		}
	}
	return out, nil
}

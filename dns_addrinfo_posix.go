//go:build darwin || (linux && !netgo)

package ramune

import (
	"encoding/binary"
	"net/netip"
	"runtime"
	"strconv"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var dnsLibc struct {
	once                                                sync.Once
	getaddrinfo, freeaddrinfo, getnameinfo, gaiStrerror uintptr
}

func loadDNSLibc() {
	dnsLibc.once.Do(loadDNSLibcLocked)
}

func loadDNSLibcLocked() {
	names := []string{"/usr/lib/libSystem.B.dylib"}
	if runtime.GOOS == "linux" {
		names = []string{"libc.so.6", "libc.musl-x86_64.so.1", "libc.musl-aarch64.so.1"}
	}
	for _, name := range names {
		lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			continue
		}
		dnsLibc.getaddrinfo, _ = purego.Dlsym(lib, "getaddrinfo")
		dnsLibc.freeaddrinfo, _ = purego.Dlsym(lib, "freeaddrinfo")
		dnsLibc.getnameinfo, _ = purego.Dlsym(lib, "getnameinfo")
		dnsLibc.gaiStrerror, _ = purego.Dlsym(lib, "gai_strerror")
		return
	}
}

func cStringAt(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Pointer(ptr + uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), n))
}

// gaiErrorString is gai_strerror(3). The string is copied before the call
// returns; the C library owns the original.
func gaiErrorString(code int) string {
	loadDNSLibc()
	if dnsLibc.gaiStrerror == 0 {
		return ""
	}
	p, _, _ := purego.SyscallN(dnsLibc.gaiStrerror, uintptr(int32(code)))
	return cStringAt(p)
}

type addrinfoLayout struct {
	size, addrlen, canonname, addr, next int
}

func nativeAddrinfoLayout() addrinfoLayout {
	if strconv.IntSize == 32 {
		if runtime.GOOS == "darwin" {
			return addrinfoLayout{size: 32, addrlen: 16, canonname: 20, addr: 24, next: 28}
		}
		return addrinfoLayout{size: 32, addrlen: 16, addr: 20, canonname: 24, next: 28}
	}
	if runtime.GOOS == "darwin" {
		return addrinfoLayout{size: 48, addrlen: 16, canonname: 24, addr: 32, next: 40}
	}
	return addrinfoLayout{size: 48, addrlen: 16, addr: 24, canonname: 32, next: 40}
}

func aiInt(p uintptr, off int) int {
	return int(*(*int32)(unsafe.Pointer(p + uintptr(off))))
}
func aiPtr(p uintptr, off int) uintptr {
	return *(*uintptr)(unsafe.Pointer(p + uintptr(off)))
}

func afINET6() int {
	if runtime.GOOS == "darwin" {
		return 30
	}
	return 10
}

// readAddrinfoAddress reads the address of one struct addrinfo's ai_addr as
// uv_inet_ntop would print it in cares_wrap.cc's AfterGetAddrInfo.
func readAddrinfoAddress(p uintptr) (string, bool) {
	layout := nativeAddrinfoLayout()
	family := aiInt(p, 4)
	sa := aiPtr(p, layout.addr)
	if sa == 0 {
		return "", false
	}
	switch family {
	case 2:
		var b [4]byte
		copy(b[:], unsafe.Slice((*byte)(unsafe.Pointer(sa+4)), 4))
		return netip.AddrFrom4(b).String(), true
	case afINET6():
		var b [16]byte
		copy(b[:], unsafe.Slice((*byte)(unsafe.Pointer(sa+8)), 16))
		return netip.AddrFrom16(b).String(), true
	}
	return "", false
}

// libcGetaddrinfo is uv__getaddrinfo_work plus the part of AfterGetAddrInfo
// that reads struct addrinfo. It runs on the libuv-style pool in fs_node.go.
func libcGetaddrinfo(host string, family, hints int) (int, []string) {
	loadDNSLibc()
	if dnsLibc.getaddrinfo == 0 || dnsLibc.freeaddrinfo == 0 {
		return uvEAIFail, nil
	}
	ascii := lookupASCII(host)
	hostc := append([]byte(ascii), 0)
	layout := nativeAddrinfoLayout()
	hintsbuf := make([]byte, layout.size)
	af := 0
	switch family {
	case 4:
		af = 2
	case 6:
		af = afINET6()
	}
	*(*int32)(unsafe.Pointer(&hintsbuf[0])) = int32(hints)
	*(*int32)(unsafe.Pointer(&hintsbuf[4])) = int32(af)
	*(*int32)(unsafe.Pointer(&hintsbuf[8])) = 1 // SOCK_STREAM
	var res uintptr
	rc, _, errno := purego.SyscallN(dnsLibc.getaddrinfo,
		uintptr(unsafe.Pointer(&hostc[0])), 0,
		uintptr(unsafe.Pointer(&hintsbuf[0])), uintptr(unsafe.Pointer(&res)))
	status := translateEAI(int(int32(rc)), int(errno))
	if status != 0 {
		runtime.KeepAlive(hostc)
		runtime.KeepAlive(hintsbuf)
		return status, nil
	}
	var out []string
	for p := res; p != 0; p = aiPtr(p, layout.next) {
		if s, ok := readAddrinfoAddress(p); ok {
			out = append(out, s)
		}
	}
	purego.SyscallN(dnsLibc.freeaddrinfo, res)
	runtime.KeepAlive(hostc)
	runtime.KeepAlive(hintsbuf)
	return 0, out
}

func makeSockaddr(ip string, port int) ([]byte, int) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return nil, 0
	}
	if a = a.Unmap(); a.Is4() {
		b := make([]byte, 16)
		if runtime.GOOS == "darwin" {
			b[0], b[1] = 16, 2
		} else {
			binary.LittleEndian.PutUint16(b[:2], 2)
		}
		binary.BigEndian.PutUint16(b[2:4], uint16(port))
		copy(b[4:8], a.AsSlice())
		return b, 2
	}
	if a.Is6() {
		b := make([]byte, 28)
		af := afINET6()
		if runtime.GOOS == "darwin" {
			b[0], b[1] = 28, byte(af)
		} else {
			binary.LittleEndian.PutUint16(b[:2], uint16(af))
		}
		binary.BigEndian.PutUint16(b[2:4], uint16(port))
		copy(b[8:24], a.AsSlice())
		// Node's uv_ip6_addr accepts numeric scope identifiers. Keep the scope
		// for getnameinfo even though cares_wrap's address formatting drops it.
		if z := a.Zone(); z != "" {
			if n, err := strconv.Atoi(z); err == nil {
				binary.LittleEndian.PutUint32(b[24:28], uint32(n))
			}
		}
		return b, af
	}
	return nil, 0
}

// libcGetnameinfo is uv__getnameinfo_work with NI_NAMEREQD.
func libcGetnameinfo(ip string, port int) (int, string, string) {
	loadDNSLibc()
	if dnsLibc.getnameinfo == 0 {
		return uvEAIFail, "", ""
	}
	sa, family := makeSockaddr(ip, port)
	if family == 0 {
		return uvEAIFamily, "", ""
	}
	host := make([]byte, 1025) // NI_MAXHOST on both unix targets
	service := make([]byte, 32)
	flags := 4 // NI_NAMEREQD on darwin and linux
	rc, _, errno := purego.SyscallN(dnsLibc.getnameinfo,
		uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa)),
		uintptr(unsafe.Pointer(&host[0])), uintptr(len(host)),
		uintptr(unsafe.Pointer(&service[0])), uintptr(len(service)), uintptr(flags))
	status := translateEAI(int(int32(rc)), int(errno))
	h, s := "", ""
	if status == 0 {
		if i := indexByte(host, 0); i >= 0 {
			h = string(host[:i])
		}
		if i := indexByte(service, 0); i >= 0 {
			s = string(service[:i])
		}
	}
	runtime.KeepAlive(sa)
	runtime.KeepAlive(host)
	runtime.KeepAlive(service)
	return status, h, s
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

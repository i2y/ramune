//go:build windows

package ramune

import (
	"net/netip"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/net/idna"
	"golang.org/x/sys/windows"
)

// libuv's UV_EAI_* codes, as internal/nodeconst records them.
const (
	uvEAIAddrFamily = -3000
	uvEAIAgain      = -3001
	uvEAIBadFlags   = -3002
	uvEAICanceled   = -3003
	uvEAIFail       = -3004
	uvEAIFamily     = -3005
	uvEAIMemory     = -3006
	uvEAINodata     = -3007
	uvEAINoname     = -3008
	uvEAIOverflow   = -3009
	uvEAIService    = -3010
	uvEAISocktype   = -3011
	uvEAIBadHints   = -3013
	uvEAIProtocol   = -3014
)

func uvEAINonameFn() int { return uvEAINoname }
func uvEAINodataFn() int { return uvEAINodata }
func uvEAIAgainFn() int  { return uvEAIAgain }
func uvEAIFailFn() int   { return uvEAIFail }

func translateWSAGetaddrinfoError(err error) int {
	if err == nil {
		return 0
	}
	if errno, ok := err.(syscall.Errno); ok {
		switch int(errno) {
		case 11001: // WSAHOST_NOT_FOUND
			return uvEAINoname
		case 11002: // WSATRY_AGAIN
			return uvEAIAgain
		case 11003: // WSANO_RECOVERY
			return uvEAIFail
		case 11004: // WSANO_DATA
			return uvEAINodata
		case 10047: // WSAEAFNOSUPPORT
			return uvEAIAddrFamily
		case 10022: // WSAEINVAL
			return uvEAIBadFlags
		case 10008: // WSA_NOT_ENOUGH_MEMORY
			return uvEAIMemory
		case 10044: // WSAESOCKTNOSUPPORT
			return uvEAISocktype
		case 10041: // WSAEPROTOTYPE
			return uvEAIProtocol
		case 10043: // WSAEPROTONOSUPPORT
			return uvEAIProtocol
		}
		return -int(errno)
	}
	return uvEAIFail
}

func lookupASCIIWindows(host string) string {
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		return ascii
	}
	return host
}

// libcGetaddrinfo is libuv's win32 getaddrinfo work item: GetAddrInfoW with
// a SOCK_STREAM hint, then the addresses in the returned order.
func libcGetaddrinfo(host string, family, hints int) (int, []string) {
	name, err := windows.UTF16PtrFromString(lookupASCIIWindows(host))
	if err != nil {
		return uvEAINoname, nil
	}
	af := int32(0)
	switch family {
	case 4:
		af = windows.AF_INET
	case 6:
		af = windows.AF_INET6
	}
	hintsw := windows.AddrinfoW{Flags: int32(hints), Family: af, Socktype: windows.SOCK_STREAM}
	var res *windows.AddrinfoW
	err = windows.GetAddrInfoW(name, nil, &hintsw, &res)
	status := translateWSAGetaddrinfoError(err)
	if status != 0 {
		runtime.KeepAlive(name)
		return status, nil
	}
	var out []string
	for p := res; p != nil; p = p.Next {
		if p.Addr == 0 {
			continue
		}
		switch p.Family {
		case windows.AF_INET:
			sa := (*windows.RawSockaddrInet4)(unsafe.Pointer(p.Addr))
			out = append(out, netip.AddrFrom4(sa.Addr).String())
		case windows.AF_INET6:
			sa := (*windows.RawSockaddrInet6)(unsafe.Pointer(p.Addr))
			out = append(out, netip.AddrFrom16(sa.Addr).String())
		}
	}
	windows.FreeAddrInfoW(res)
	runtime.KeepAlive(name)
	return 0, out
}

var procGetNameInfoW = windows.NewLazySystemDLL("ws2_32.dll").NewProc("GetNameInfoW")

func windowsSockaddr(ip string, port int) (unsafe.Pointer, uintptr, int) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return nil, 0, 0
	}
	if a = a.Unmap(); a.Is4() {
		var raw windows.RawSockaddrInet4
		raw.Family = windows.AF_INET
		raw.Port = uint16(port>>8) | uint16(port<<8)
		copy(raw.Addr[:], a.AsSlice())
		buf := make([]byte, unsafe.Sizeof(raw))
		*(*windows.RawSockaddrInet4)(unsafe.Pointer(&buf[0])) = raw
		return unsafe.Pointer(&buf[0]), uintptr(len(buf)), windows.AF_INET
	}
	if a.Is6() {
		var raw windows.RawSockaddrInet6
		raw.Family = windows.AF_INET6
		raw.Port = uint16(port>>8) | uint16(port<<8)
		copy(raw.Addr[:], a.AsSlice())
		if z := a.Zone(); z != "" {
			if n, err := strconv.Atoi(z); err == nil {
				raw.Scope_id = uint32(n)
			}
		}
		buf := make([]byte, unsafe.Sizeof(raw))
		*(*windows.RawSockaddrInet6)(unsafe.Pointer(&buf[0])) = raw
		return unsafe.Pointer(&buf[0]), uintptr(len(buf)), windows.AF_INET6
	}
	return nil, 0, 0
}

// libcGetnameinfo is uv_getnameinfo on Windows: GetNameInfoW with
// NI_NAMEREQD. The buffers are UTF-16, as the W API's name says.
func libcGetnameinfo(ip string, port int) (int, string, string) {
	sa, salen, family := windowsSockaddr(ip, port)
	if family == 0 {
		return uvEAIFamily, "", ""
	}
	host := make([]uint16, 1025)
	service := make([]uint16, 32)
	rc, _, _ := syscall.SyscallN(procGetNameInfoW.Addr(), uintptr(sa), salen,
		uintptr(unsafe.Pointer(&host[0])), uintptr(len(host)),
		uintptr(unsafe.Pointer(&service[0])), uintptr(len(service)), 4)
	status := translateWSAGetaddrinfoError(syscall.Errno(rc))
	h, s := "", ""
	if status == 0 {
		h = windows.UTF16ToString(host)
		s = windows.UTF16ToString(service)
	}
	runtime.KeepAlive(host)
	runtime.KeepAlive(service)
	return status, h, s
}

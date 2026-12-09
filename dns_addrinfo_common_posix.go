//go:build darwin || linux

package ramune

import (
	"runtime"

	"golang.org/x/net/idna"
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

// The platform's C EAI_* values. macOS uses small positive values; glibc and
// musl use negative values. Missing codes do not appear in the table.
func eaiSystemValues(name string) (int, bool) {
	if runtime.GOOS == "darwin" {
		switch name {
		case "EAI_ADDRFAMILY":
			return 1, true
		case "EAI_AGAIN":
			return 2, true
		case "EAI_BADFLAGS":
			return 3, true
		case "EAI_FAIL":
			return 4, true
		case "EAI_FAMILY":
			return 5, true
		case "EAI_MEMORY":
			return 6, true
		case "EAI_NODATA":
			return 7, true
		case "EAI_NONAME":
			return 8, true
		case "EAI_SERVICE":
			return 9, true
		case "EAI_SOCKTYPE":
			return 10, true
		case "EAI_SYSTEM":
			return 11, true
		case "EAI_BADHINTS":
			return 12, true
		case "EAI_PROTOCOL":
			return 13, true
		case "EAI_OVERFLOW":
			return 14, true
		}
		return 0, false
	}
	switch name {
	case "EAI_BADFLAGS":
		return -1, true
	case "EAI_NONAME":
		return -2, true
	case "EAI_AGAIN":
		return -3, true
	case "EAI_FAIL":
		return -4, true
	case "EAI_NODATA":
		return -5, true
	case "EAI_FAMILY":
		return -6, true
	case "EAI_SOCKTYPE":
		return -7, true
	case "EAI_SERVICE":
		return -8, true
	case "EAI_ADDRFAMILY":
		return -9, true
	case "EAI_MEMORY":
		return -10, true
	case "EAI_SYSTEM":
		return -11, true
	case "EAI_OVERFLOW":
		return -12, true
	case "EAI_CANCELED":
		return -101, true
	}
	return 0, false
}

// translateEAI is uv__getaddrinfo_translate_error. EAI_SYSTEM needs the errno
// value captured by purego's trampoline.
func translateEAI(sysErr, errno int) int {
	if sysErr == 0 {
		return 0
	}
	table := []struct {
		name string
		uv   int
	}{
		{"EAI_ADDRFAMILY", uvEAIAddrFamily}, {"EAI_AGAIN", uvEAIAgain},
		{"EAI_BADFLAGS", uvEAIBadFlags}, {"EAI_BADHINTS", uvEAIBadHints},
		{"EAI_CANCELED", uvEAICanceled}, {"EAI_FAIL", uvEAIFail},
		{"EAI_FAMILY", uvEAIFamily}, {"EAI_MEMORY", uvEAIMemory},
		{"EAI_NODATA", uvEAINodata}, {"EAI_NONAME", uvEAINoname},
		{"EAI_OVERFLOW", uvEAIOverflow}, {"EAI_PROTOCOL", uvEAIProtocol},
		{"EAI_SERVICE", uvEAIService}, {"EAI_SOCKTYPE", uvEAISocktype},
	}
	for _, x := range table {
		if v, ok := eaiSystemValues(x.name); ok && sysErr == v {
			return x.uv
		}
	}
	if v, ok := eaiSystemValues("EAI_SYSTEM"); ok && sysErr == v {
		if errno == 0 {
			return -1
		}
		return -errno
	}
	return uvEAIFail
}

func lookupASCII(host string) string {
	if ascii, err := idna.Lookup.ToASCII(host); err == nil {
		return ascii
	}
	return host
}

//go:build windows

package nodeos

import (
	"net"
	"os"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func Hostname() (string, error) { return os.Hostname() }
func Uname() (Utsname, error) {
	// Windows has no uname(2). Use RtlGetVersion for sysname/release as
	// win/util.c does. The registry ProductName and service-pack decoration
	// of its version field are not available through x/sys/windows, so the
	// closest stable value here is the numeric version.
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	v := windows.RtlGetVersion()
	release := strconv.Itoa(int(v.MajorVersion)) + "." + strconv.Itoa(int(v.MinorVersion)) + "." + strconv.Itoa(int(v.BuildNumber))
	return Utsname{Sysname: "Windows_NT", Release: release, Version: release, Machine: arch}, nil
}
func TotalMemory() uint64 {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	proc := kernel32.NewProc("GetPhysicallyInstalledSystemMemory")
	var kb uint64
	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&kb)))
	if r == 0 {
		return 0
	}
	return kb * 1024
}
func FreeMemory() uint64        { return memoryStatus().AvailPhys }
func AvailableMemory() uint64   { return memoryStatus().AvailPhys }
func ConstrainedMemory() uint64 { return 0 }

type memoryStatusEx struct {
	Length, MemoryLoad                                                                                   uint32
	TotalPhys, AvailPhys, TotalPageFile, AvailPageFile, TotalVirtual, AvailVirtual, AvailExtendedVirtual uint64
}

func memoryStatus() memoryStatusEx {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx").Call(uintptr(unsafe.Pointer(&m)))
	return m
}
func UptimeSeconds() (float64, error) {
	v, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetTickCount64").Call()
	return float64(v) / 1000, nil
}
func Loadavg() [3]float64 { return [3]float64{} }
func ResidentSetMemory() (uint64, error) {
	type counters struct{ cb, pageFaults, peakWorkingSetSize, workingSetSize, quotaPeakPagedPoolUsage, quotaPagedPoolUsage, quotaPeakNonPagedPoolUsage, quotaNonPagedPoolUsage, pagefileUsage, peakPagefileUsage, privateUsage uint32 }
	// PROCESS_MEMORY_COUNTERS uses SIZE_T fields, 64-bit on amd64. Use the
	// documented Ex structure layout through psapi directly.
	type memCounters struct {
		CB                                                                                                                                                                                   uint32
		PageFaultCount                                                                                                                                                                       uint32
		PeakWorkingSetSize, WorkingSetSize, QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage, QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage, PagefileUsage, PeakPagefileUsage, PrivateUsage uintptr
	}
	var c memCounters
	c.CB = uint32(unsafe.Sizeof(c))
	r, _, err := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.CB))
	if r == 0 {
		return 0, err
	}
	return uint64(c.WorkingSetSize), nil
}
func CPUInfos() ([]CPUInfo, error) {
	n := runtime.NumCPU()
	out := make([]CPUInfo, n)
	for i := range out {
		out[i] = CPUInfo{Model: runtime.GOARCH, Speed: 0}
	}
	return out, nil
}
func AvailableParallelism() int                               { return runtime.NumCPU() }
func InterfaceAddresses() ([]InterfaceAddress, error)         { return interfaceAddresses() }
func PasswdEntry(uint32) (Passwd, error)                      { return passwdEntry() }
func UserUID(string) (uint32, bool)                           { return 0, false }
func UserName(uint32) (string, bool)                          { return "", false }
func GroupGID(string) (uint32, bool)                          { return 0, false }
func Priority(pid int) (int, error)                           { return processPriority(pid) }
func SetPriority(pid, priority int) error                     { return setProcessPriority(pid, priority) }
func RusageInfo(thread bool) (Rusage, error)                  { return Rusage{}, nil }
func Credentials() (uint32, uint32, uint32, uint32, []uint32) { return 0, 0, 0, 0, nil }
func SetUID(uint32) error                                     { return syscall.ENOSYS }
func SetEUID(uint32) error                                    { return syscall.ENOSYS }
func SetGID(uint32) error                                     { return syscall.ENOSYS }
func SetEGID(uint32) error                                    { return syscall.ENOSYS }
func SetGroups([]uint32) error                                { return syscall.ENOSYS }
func InitGroups(string, uint32) error                         { return syscall.ENOSYS }

// interfaceAddresses is uv_interface_addresses: GetAdaptersAddresses's up
// adapters, one entry for each unicast address, in the adapter list's order.
func interfaceAddresses() ([]InterfaceAddress, error) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	var size uint32
	var buf []byte
	for {
		var first *windows.IpAdapterAddresses
		if len(buf) != 0 {
			first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		}
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, first, &size)
		if err == nil {
			break
		}
		switch err {
		case windows.ERROR_BUFFER_OVERFLOW:
			buf = make([]byte, size)
			continue
		case windows.ERROR_NO_DATA:
			return nil, nil
		case windows.ERROR_ADDRESS_NOT_ASSOCIATED:
			return nil, uvError(-4088) // UV_EAGAIN
		case windows.ERROR_INVALID_PARAMETER:
			return nil, uvError(-4060) // UV_ENOBUFS
		}
		return nil, err
	}
	if len(buf) == 0 {
		return nil, nil
	}

	var out []InterfaceAddress
	for adapter := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); adapter != nil; adapter = adapter.Next {
		if adapter.OperStatus != windows.IfOperStatusUp || adapter.FirstUnicastAddress == nil {
			continue
		}
		name := windows.UTF16PtrToString(adapter.FriendlyName)
		mac := "00:00:00:00:00:00"
		if adapter.PhysicalAddressLength == 6 {
			mac = net.HardwareAddr(adapter.PhysicalAddress[:6]).String()
		}
		internal := adapter.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK
		for unicast := adapter.FirstUnicastAddress; unicast != nil; unicast = unicast.Next {
			raw := unicast.Address.Sockaddr
			if raw == nil {
				continue
			}
			prefix := int(unicast.OnLinkPrefixLength)
			entry := InterfaceAddress{Name: name, MAC: mac, Internal: internal}
			switch raw.Addr.Family {
			case windows.AF_INET:
				in := (*windows.RawSockaddrInet4)(unsafe.Pointer(raw))
				entry.Family = "IPv4"
				entry.Address = net.IP(in.Addr[:]).String()
				entry.Netmask = net.IP(net.CIDRMask(prefix, 32)).String()
			case windows.AF_INET6:
				in := (*windows.RawSockaddrInet6)(unsafe.Pointer(raw))
				entry.Family = "IPv6"
				entry.Address = net.IP(in.Addr[:]).String()
				entry.Netmask = net.IP(net.CIDRMask(prefix, 128)).String()
				entry.ScopeID = in.Scope_id
				entry.HasScope = true
			default:
				continue
			}
			out = append(out, entry)
		}
	}
	return out, nil
}

// profileDirectory is the profile directory of the process token, the
// fallback of libuv's uv_os_homedir after USERPROFILE.
func profileDirectory() (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_READ, &token); err != nil {
		return "", err
	}
	defer token.Close()
	return token.GetUserProfileDirectory()
}

// passwdEntry is libuv's uv_os_get_passwd on Windows: the user's logon name
// and profile directory, uid and gid -1, and no shell.
func passwdEntry() (Passwd, error) {
	name, err := userName()
	if err != nil {
		return Passwd{}, err
	}
	home, err := profileDirectory()
	if err != nil {
		return Passwd{}, err
	}
	return Passwd{UID: -1, GID: -1, Username: name, HomeDir: home, ShellValid: false}, nil
}

// userName is GetUserNameW, which x/sys/windows does not wrap.
func userName() (string, error) {
	size := uint32(257) // UNLEN + 1
	buf := make([]uint16, size)
	r, _, err := windows.NewLazySystemDLL("advapi32.dll").NewProc("GetUserNameW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		if err == windows.ERROR_INSUFFICIENT_BUFFER && size > uint32(len(buf)) {
			buf = make([]uint16, size)
			r, _, err = windows.NewLazySystemDLL("advapi32.dll").NewProc("GetUserNameW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
			if r != 0 {
				return windows.UTF16ToString(buf), nil
			}
		}
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}

// uvPriorityLowest and the rest are libuv's UV_PRIORITY_* values.
const (
	uvPriorityLow         = 19
	uvPriorityBelowNormal = 10
	uvPriorityNormal      = 0
	uvPriorityAboveNormal = -7
	uvPriorityHigh        = -14
	uvPriorityHighest     = -20
)

// priorityClass is libuv's Windows priority class for a UV_PRIORITY_* value.
func priorityClass(priority int) (uint32, bool) {
	switch {
	case priority < uvPriorityHigh:
		return windows.REALTIME_PRIORITY_CLASS, true
	case priority < uvPriorityAboveNormal:
		return windows.HIGH_PRIORITY_CLASS, true
	case priority < uvPriorityNormal:
		return windows.ABOVE_NORMAL_PRIORITY_CLASS, true
	case priority < uvPriorityBelowNormal:
		return windows.NORMAL_PRIORITY_CLASS, true
	case priority < uvPriorityLow:
		return windows.BELOW_NORMAL_PRIORITY_CLASS, true
	default:
		return windows.IDLE_PRIORITY_CLASS, true
	}
}

// uvPriorityOfClass is the UV_PRIORITY_* value libuv reports for a Windows
// priority class.
func uvPriorityOfClass(class uint32) (int, bool) {
	switch class {
	case windows.REALTIME_PRIORITY_CLASS:
		return uvPriorityHighest, true
	case windows.HIGH_PRIORITY_CLASS:
		return uvPriorityHigh, true
	case windows.ABOVE_NORMAL_PRIORITY_CLASS:
		return uvPriorityAboveNormal, true
	case windows.NORMAL_PRIORITY_CLASS:
		return uvPriorityNormal, true
	case windows.BELOW_NORMAL_PRIORITY_CLASS:
		return uvPriorityBelowNormal, true
	case windows.IDLE_PRIORITY_CLASS:
		return uvPriorityLow, true
	}
	// libuv treats every other class as IDLE_PRIORITY_CLASS's priority.
	return uvPriorityLow, true
}

func priorityProcess(pid int, access uint32) (windows.Handle, error) {
	if pid == 0 {
		return windows.CurrentProcess(), nil
	}
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if err == windows.ERROR_INVALID_PARAMETER {
		return 0, uvError(-4040) // UV_ESRCH
	}
	return h, err
}

// processPriority is uv_os_getpriority: OpenProcess, GetPriorityClass and
// libuv's mapping between priority classes and UV_PRIORITY_* values.
func processPriority(pid int) (int, error) {
	h, err := priorityProcess(pid, windows.PROCESS_QUERY_LIMITED_INFORMATION)
	if err != nil {
		return 0, err
	}
	if h != windows.CurrentProcess() {
		defer windows.CloseHandle(h)
	}
	class, err := windows.GetPriorityClass(h)
	if err != nil {
		return 0, err
	}
	priority, ok := uvPriorityOfClass(class)
	if !ok {
		return 0, syscall.EINVAL
	}
	return priority, nil
}

// setProcessPriority is uv_os_setpriority: OpenProcess and SetPriorityClass.
func setProcessPriority(pid, priority int) error {
	if priority < uvPriorityHighest || priority > uvPriorityLow {
		return uvError(-4071) // UV_EINVAL
	}
	class, _ := priorityClass(priority)
	h, err := priorityProcess(pid, windows.PROCESS_SET_INFORMATION)
	if err != nil {
		return err
	}
	if h != windows.CurrentProcess() {
		defer windows.CloseHandle(h)
	}
	return windows.SetPriorityClass(h, class)
}

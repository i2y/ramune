//go:build windows

package nodeos

import (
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
func InterfaceAddresses() ([]InterfaceAddress, error)         { return nil, syscall.ENOSYS }
func PasswdEntry(uint32) (Passwd, error)                      { return Passwd{}, syscall.ENOSYS }
func UserUID(string) (uint32, bool)                           { return 0, false }
func UserName(uint32) (string, bool)                          { return "", false }
func GroupGID(string) (uint32, bool)                          { return 0, false }
func Priority(pid int) (int, error)                           { return 0, syscall.ENOSYS }
func SetPriority(pid, priority int) error                     { return syscall.ENOSYS }
func RusageInfo(thread bool) (Rusage, error)                  { return Rusage{}, nil }
func Credentials() (uint32, uint32, uint32, uint32, []uint32) { return 0, 0, 0, 0, nil }
func SetUID(uint32) error                                     { return syscall.ENOSYS }
func SetEUID(uint32) error                                    { return syscall.ENOSYS }
func SetGID(uint32) error                                     { return syscall.ENOSYS }
func SetEGID(uint32) error                                    { return syscall.ENOSYS }
func SetGroups([]uint32) error                                { return syscall.ENOSYS }
func InitGroups(string, uint32) error                         { return syscall.ENOSYS }

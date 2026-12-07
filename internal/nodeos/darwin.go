//go:build darwin

package nodeos

import (
	"encoding/binary"
	"os"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

func cstr(chars []byte) string {
	bs := make([]byte, 0, len(chars))
	for _, c := range chars {
		if c == 0 {
			break
		}
		bs = append(bs, byte(c))
	}
	return string(bs)
}

// Uname is uv_os_uname.
func Uname() (Utsname, error) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return Utsname{}, err
	}
	return Utsname{Sysname: cstr(u.Sysname[:]), Release: cstr(u.Release[:]), Version: cstr(u.Version[:]), Machine: cstr(u.Machine[:])}, nil
}

// TotalMemory is uv_get_total_memory (sysctl hw.memsize).
func TotalMemory() uint64 {
	v, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return v
}

var mach struct {
	once                                                                                                                          sync.Once
	hostSelf, hostStatistics, hostProcessorInfo, taskSelfVariable, taskInfo, vmDeallocate, threadSelf, threadInfo, portDeallocate uintptr
}

func loadMach() {
	mach.once.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			panic("nodeos: " + err.Error())
		}
		for _, f := range []struct {
			addr *uintptr
			name string
		}{
			{&mach.hostSelf, "mach_host_self"}, {&mach.hostStatistics, "host_statistics"},
			{&mach.hostProcessorInfo, "host_processor_info"}, {&mach.taskSelfVariable, "mach_task_self_"},
			{&mach.taskInfo, "task_info"}, {&mach.vmDeallocate, "vm_deallocate"},
			{&mach.threadSelf, "mach_thread_self"}, {&mach.threadInfo, "thread_info"}, {&mach.portDeallocate, "mach_port_deallocate"},
		} {
			addr, err := purego.Dlsym(lib, f.name)
			if err != nil {
				panic("nodeos: " + err.Error())
			}
			*f.addr = addr
		}
	})
}

func pageSize() uint64 {
	if v, err := unix.SysctlUint64("hw.pagesize"); err == nil && v != 0 {
		return v
	}
	return uint64(os.Getpagesize())
}

func machHostSelf() uintptr {
	loadMach()
	r, _, _ := purego.SyscallN(mach.hostSelf)
	return r
}

// machTaskSelf reads the mach_task_self_ variable. mach_task_self() is a
// macro for that variable, not an exported function that can be called.
func machTaskSelf() uintptr {
	loadMach()
	return uintptr(*(*uint32)(unsafe.Pointer(mach.taskSelfVariable)))
}

// vmStatistics is host_statistics(mach_host_self(), HOST_VM_INFO, ...).
// vm_statistics_data_t is fifteen natural_t values; the count is in/out.
func vmStatistics() ([15]uint32, bool) {
	var info [15]uint32
	count := uint32(15) // HOST_VM_INFO_COUNT.
	r, _, _ := purego.SyscallN(mach.hostStatistics, machHostSelf(), 2, uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&count)))
	return info, r == 0
}

// FreeMemory is uv_get_free_memory: free_count times sysconf(_SC_PAGESIZE).
func FreeMemory() uint64 {
	info, ok := vmStatistics()
	if !ok {
		return 0
	}
	return uint64(info[0]) * pageSize()
}

// AvailableMemory is uv_get_available_memory: free, inactive and purgeable
// pages times the page size.
func AvailableMemory() uint64 {
	info, ok := vmStatistics()
	if !ok {
		return 0
	}
	return (uint64(info[0]) + uint64(info[2]) + uint64(info[12])) * pageSize()
}

func rlimitMaxMemory() uint64 {
	var result uint64
	for _, resource := range []int{unix.RLIMIT_AS, unix.RLIMIT_DATA} {
		var rl unix.Rlimit
		if unix.Getrlimit(resource, &rl) == nil && rl.Cur != unix.RLIM_INFINITY {
			if result == 0 || rl.Cur < result {
				result = rl.Cur
			}
		}
	}
	return result
}

// ConstrainedMemory is uv_get_constrained_memory on macOS: the rlimit
// constraint, with zero meaning unconstrained.
func ConstrainedMemory() uint64 { return rlimitMaxMemory() }

// UptimeSeconds is uv_uptime: time(NULL) - kern.boottime.tv_sec, a whole
// number of seconds.
func UptimeSeconds() (float64, error) {
	b, err := unix.SysctlRaw("kern.boottime")
	if err != nil || len(b) < 16 {
		return 0, err
	}
	return float64(time.Now().Unix() - int64(binary.LittleEndian.Uint64(b[:8]))), nil
}

// Loadavg is uv_loadavg: sysctl vm.loadavg's fixed-point values divided by
// fscale.
func Loadavg() [3]float64 {
	var out [3]float64
	b, err := unix.SysctlRaw("vm.loadavg")
	if err != nil || len(b) < 24 {
		return out
	}
	fscale := binary.LittleEndian.Uint64(b[16:24])
	if fscale == 0 {
		return out
	}
	for i := 0; i < 3; i++ {
		out[i] = float64(binary.LittleEndian.Uint32(b[i*4:i*4+4])) / float64(fscale)
	}
	return out
}

type machTaskBasicInfo struct {
	VirtualSize     uint64
	ResidentSize    uint64
	ResidentSizeMax uint64
	UserTime        [2]int32
	SystemTime      [2]int32
	Policy          int32
	SuspendCount    int32
}

// ResidentSetMemory is uv_resident_set_memory. libuv uses TASK_BASIC_INFO;
// this uses MACH_TASK_BASIC_INFO (20), whose layout is always the 64-bit
// mach_task_basic_info and whose resident_size is the same quantity.
func ResidentSetMemory() (uint64, error) {
	var info machTaskBasicInfo
	count := uint32(unsafe.Sizeof(info) / 4)
	r, _, _ := purego.SyscallN(mach.taskInfo, machTaskSelf(), 20, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&count)))
	if r != 0 {
		return 0, unix.EINVAL
	}
	return info.ResidentSize, nil
}

// CPUInfos is uv_cpu_info: host_processor_info(PROCESSOR_CPU_LOAD_INFO),
// whose count is the processor count, with ticks converted by the clock tick
// multiplier and the machdep brand string or hw.model.
func CPUInfos() ([]CPUInfo, error) {
	model, err := unix.Sysctl("machdep.cpu.brand_string")
	if err != nil || model == "" {
		model, err = unix.Sysctl("hw.model")
		if err != nil {
			return nil, err
		}
	}
	cpuspeed, _ := unix.SysctlUint64("hw.cpufrequency")
	if cpuspeed == 0 {
		cpuspeed = 2400000000
	}
	var numcpus uint32
	var infoPtr uintptr
	var msgType uint32
	r, _, _ := purego.SyscallN(mach.hostProcessorInfo, machHostSelf(), 2,
		uintptr(unsafe.Pointer(&numcpus)), uintptr(unsafe.Pointer(&infoPtr)), uintptr(unsafe.Pointer(&msgType)))
	if r != 0 {
		return nil, unix.EINVAL
	}
	if infoPtr == 0 || numcpus == 0 {
		return nil, unix.EINVAL
	}
	// processor_cpu_load_info_data_t is four natural_t tick counters:
	// CPU_STATE_USER, CPU_STATE_SYSTEM, CPU_STATE_IDLE and CPU_STATE_NICE.
	count := int(numcpus) * 4
	ticks := make([]uint32, count)
	copy(ticks, unsafe.Slice((*uint32)(unsafe.Pointer(infoPtr)), count))
	// host_processor_info's out count is in natural_t units; vm_deallocate
	// takes bytes.
	purego.SyscallN(mach.vmDeallocate, machTaskSelf(), infoPtr, uintptr(msgType)*4)
	clockTicks := uint64(100) // macOS's _SC_CLK_TCK is 100 on the supported systems.
	multiplier := uint64(1000 / clockTicks)
	out := make([]CPUInfo, int(numcpus))
	for i := range out {
		base := i * 4
		out[i] = CPUInfo{Model: model, Speed: int(cpuspeed / 1000000), Times: CPUTimes{
			User: uint64(ticks[base+0]) * multiplier,
			Nice: uint64(ticks[base+3]) * multiplier,
			Sys:  uint64(ticks[base+1]) * multiplier,
			Idle: uint64(ticks[base+2]) * multiplier,
			IRQ:  0,
		}}
	}
	return out, nil
}

// AvailableParallelism is uv_available_parallelism's Darwin form: the first
// positive of hw.activecpu, hw.logicalcpu and hw.ncpu.
func AvailableParallelism() int {
	for _, name := range []string{"hw.activecpu", "hw.logicalcpu", "hw.ncpu"} {
		if v, err := unix.SysctlUint32(name); err == nil && v > 0 {
			return int(v)
		}
	}
	return 1
}

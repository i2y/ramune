//go:build linux

package nodeos

import (
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

func cstr(chars []byte) string {
	for i, c := range chars {
		if c == 0 {
			return string(chars[:i])
		}
	}
	return string(chars)
}

func Uname() (Utsname, error) {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return Utsname{}, err
	}
	return Utsname{Sysname: cstr(u.Sysname[:]), Release: cstr(u.Release[:]), Version: cstr(u.Version[:]), Machine: cstr(u.Machine[:])}, nil
}

func meminfoValue(what string) uint64 {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	return parseMeminfo(string(b), what)
}

func sysinfoMemory(total bool) uint64 {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0
	}
	if total {
		return uint64(info.Totalram) * uint64(info.Unit)
	}
	return uint64(info.Freeram) * uint64(info.Unit)
}

// TotalMemory is uv_get_total_memory: MemTotal, falling back to sysinfo.
func TotalMemory() uint64 {
	if v := meminfoValue("MemTotal:"); v != 0 {
		return v
	}
	return sysinfoMemory(true)
}

// FreeMemory is uv_get_free_memory: MemAvailable, falling back to sysinfo.
func FreeMemory() uint64 {
	if v := meminfoValue("MemAvailable:"); v != 0 {
		return v
	}
	return sysinfoMemory(false)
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

func readSelfCgroup() (string, bool) {
	b, err := os.ReadFile("/proc/self/cgroup")
	return string(b), err == nil
}

// ConstrainedMemory is uv_get_constrained_memory: the lower of the cgroup
// and address/data rlimit constraints, with zero meaning unconstrained.
func ConstrainedMemory() uint64 {
	var cgroupLimit uint64
	if cgroup, ok := readSelfCgroup(); ok {
		cgroupLimit = cgroupConstrainedMemory(cgroup, "", uint64(os.Getpagesize()))
	}
	rlimit := rlimitMaxMemory()
	if cgroupLimit == 0 {
		return rlimit
	}
	if rlimit == 0 || cgroupLimit < rlimit {
		return cgroupLimit
	}
	return rlimit
}

// AvailableMemory is uv_get_available_memory exactly as linux.c compares the
// constrained total with uv_get_total_memory before subtracting current use.
func AvailableMemory() uint64 {
	cgroup, ok := readSelfCgroup()
	if !ok {
		return 0
	}
	constrained := cgroupConstrainedMemory(cgroup, "", uint64(os.Getpagesize()))
	if constrained == 0 || constrained > TotalMemory() {
		return FreeMemory()
	}
	var current uint64
	if strings.HasPrefix(cgroup, "0::/") {
		current = cgroup2CurrentMemory(cgroup, "")
	} else {
		current = cgroup1CurrentMemory(cgroup, "")
	}
	if constrained < current {
		return 0
	}
	return constrained - current
}

func UptimeSeconds() (float64, error) {
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) != 0 {
			if v, err := strconv.ParseFloat(fields[0], 64); err == nil {
				return v, nil
			}
		}
	}
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return float64(ts.Sec), nil
}

func Loadavg() [3]float64 {
	var out [3]float64
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) >= 3 {
			for i := 0; i < 3; i++ {
				out[i], _ = strconv.ParseFloat(fields[i], 64)
			}
			return out
		}
	}
	var info unix.Sysinfo_t
	if unix.Sysinfo(&info) == nil {
		out[0] = float64(info.Loads[0]) / 65536
		out[1] = float64(info.Loads[1]) / 65536
		out[2] = float64(info.Loads[2]) / 65536
	}
	return out
}

func ResidentSetMemory() (uint64, error) {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, err
	}
	v, ok := linuxProcStatRSS(string(b), uint64(os.Getpagesize()))
	if !ok {
		return 0, unix.EINVAL
	}
	return v, nil
}

var clockTickMS = struct {
	sync.Once
	multiplier uint64
}{}

func clockTickMultiplier() uint64 {
	clockTickMS.Do(func() {
		const atCLKTCK = 17
		clockTickMS.multiplier = 10
		if vec, err := unix.Auxv(); err == nil {
			for _, pair := range vec {
				if pair[0] == atCLKTCK && pair[1] != 0 {
					clockTickMS.multiplier = uint64(1000 / pair[1])
					break
				}
			}
		}
	})
	return clockTickMS.multiplier
}

// CPUInfos is uv_cpu_info: the cpuN rows of /proc/stat in number order, the
// models of /proc/cpuinfo and scaling_cur_freq in kHz converted to MHz.
func CPUInfos() ([]CPUInfo, error) {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, err
	}
	times := parseProcStatCPUTimes(string(stat))
	if len(times) == 0 {
		return nil, unix.EINVAL
	}
	var modelOf map[int]string
	if cpuinfo, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		modelOf = parseProcCPUInfoModels(string(cpuinfo), hostArch())
	} else {
		modelOf = map[int]string{}
	}
	maxcpu := 0
	for n := range times {
		if n+1 > maxcpu {
			maxcpu = n + 1
		}
	}
	multiplier := clockTickMultiplier()
	out := make([]CPUInfo, 0, len(times))
	for n := 0; n < maxcpu; n++ {
		t, ok := times[n]
		if !ok {
			continue
		}
		model := modelOf[n]
		if model == "" {
			model = "unknown"
		}
		var freq uint64
		if b, err := os.ReadFile("/sys/devices/system/cpu/cpu" + strconv.Itoa(n) + "/cpufreq/scaling_cur_freq"); err == nil {
			freq, _ = strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		}
		out = append(out, CPUInfo{Model: model, Speed: int(freq / 1000), Times: CPUTimes{
			User: t.user * multiplier, Nice: t.nice * multiplier, Sys: t.sys * multiplier, Idle: t.idle * multiplier, IRQ: t.irq * multiplier,
		}})
	}
	return out, nil
}

var linuxLibc = struct {
	sync.Once
	sysconff uintptr
}{}

func loadLinuxLibc() {
	linuxLibc.Do(func() {
		for _, name := range []string{"libc.so.6", "libc.musl-x86_64.so.1", "libc.musl-aarch64.so.1"} {
			if lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
				linuxLibc.sysconff, _ = purego.Dlsym(lib, "sysconf")
				return
			}
		}
	})
}

func onlineProcessors() int {
	const scNprocessorsOnline = 84 // glibc and musl's _SC_NPROCESSORS_ONLN.
	loadLinuxLibc()
	if linuxLibc.sysconff != 0 {
		if n, _, _ := purego.SyscallN(linuxLibc.sysconff, scNprocessorsOnline); n > 0 {
			return int(n)
		}
	}
	return 1
}

// AvailableParallelism is core.c's uv_available_parallelism: the affinity
// mask, then sysconf(_SC_NPROCESSORS_ONLN), capped by the cgroup CPU quota.
func AvailableParallelism() int {
	rc := -1
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err == nil {
		rc = set.Count()
	}
	if rc < 0 {
		rc = onlineProcessors()
	}
	if cgroup, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		if quota, ok := cgroupConstrainedCPU(string(cgroup), ""); ok && quota > 0 && quota < int64(rc) {
			rc = int(quota)
		}
	}
	if rc < 1 {
		rc = 1
	}
	return rc
}

// Priority is uv_os_getpriority. x/sys/unix's Linux Getpriority is the raw
// system call, whose result is 20 - nice; convert it to the nice value.
func Priority(pid int) (int, error) {
	if pid == 0 {
		pid = os.Getpid()
	}
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, pid)
	if err != nil {
		return 0, err
	}
	return 20 - raw, nil
}

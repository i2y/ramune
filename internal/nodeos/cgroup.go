package nodeos

import (
	"math"
	"os"
	"strconv"
	"strings"
)

// The functions in this file are the pure parsing and path logic of
// libuv 1.52.1's linux.c cgroup handling. They take the contents of
// /proc/self/cgroup and a root prepended to /sys/fs/cgroup so tests can use
// fixtures; linux.go passes the real contents and an empty root.

func cgroupPath(root, path string) string { return root + path }

func readFileString(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// readUint64 is uv__read_uint64: zero when the file cannot be read or has no
// number, UINT64_MAX for exactly "max\n".
func readUint64(filename string) uint64 {
	b, err := os.ReadFile(filename)
	if err != nil || len(b) > 31 {
		return 0
	}
	s := string(b)
	if s == "max\n" {
		return math.MaxUint64
	}
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f') {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	v, err := strconv.ParseUint(s[start:i], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// cgroup1FindMemoryController is uv__cgroup1_find_memory_controller: the
// memory controller path without its leading slash.
func cgroup1FindMemoryController(cgroup string) (string, bool) {
	start := 0
	for start <= len(cgroup) {
		lineEnd := strings.IndexByte(cgroup[start:], '\n')
		var line string
		if lineEnd < 0 {
			line = cgroup[start:]
			start = len(cgroup) + 1
		} else {
			line = cgroup[start : start+lineEnd]
			start += lineEnd + 1
		}
		first := strings.IndexByte(line, ':')
		if first >= 0 && strings.HasPrefix(line[first:], ":memory:") {
			path := line[first+len(":memory:"):]
			return strings.TrimPrefix(path, "/"), true
		}
		if lineEnd < 0 {
			break
		}
	}
	return "", false
}

func cgroup1MemoryLimits(cgroup, root string, pageSize uint64) (high, max uint64) {
	if path, ok := cgroup1FindMemoryController(cgroup); ok {
		base := cgroupPath(root, "/sys/fs/cgroup/memory/"+path)
		high = readUint64(base + "/memory.soft_limit_in_bytes")
		max = readUint64(base + "/memory.limit_in_bytes")
		if high != 0 && max != 0 {
			return cgroup1LimitSentinel(high, pageSize), cgroup1LimitSentinel(max, pageSize)
		}
	}
	high = readUint64(cgroupPath(root, "/sys/fs/cgroup/memory/memory.soft_limit_in_bytes"))
	max = readUint64(cgroupPath(root, "/sys/fs/cgroup/memory/memory.limit_in_bytes"))
	return cgroup1LimitSentinel(high, pageSize), cgroup1LimitSentinel(max, pageSize)
}

func cgroup1LimitSentinel(v uint64, pageSize uint64) uint64 {
	// LONG_MAX & ~(sysconf(_SC_PAGESIZE) - 1) on the 64-bit unix targets.
	if pageSize == 0 {
		pageSize = 4096
	}
	if v == uint64(math.MaxInt64)&^(pageSize-1) {
		return math.MaxUint64
	}
	return v
}

func cgroup2Path(cgroup string) string {
	const prefix = "0::/"
	if !strings.HasPrefix(cgroup, prefix) {
		return ""
	}
	rest := cgroup[len(prefix):]
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func cgroup2MemoryLimits(cgroup, root string) (high, max uint64) {
	path := cgroup2Path(cgroup)
	base := cgroupPath(root, "/sys/fs/cgroup/"+path)
	max = readUint64(base + "/memory.max")
	high = readUint64(base + "/memory.high")
	return high, max
}

// cgroupConstrainedMemory is uv__get_cgroup_constrained_memory.
func cgroupConstrainedMemory(cgroup, root string, pageSize uint64) uint64 {
	var high, max uint64
	if !strings.HasPrefix(cgroup, "0::/") {
		high, max = cgroup1MemoryLimits(cgroup, root, pageSize)
	} else {
		high, max = cgroup2MemoryLimits(cgroup, root)
	}
	if high == 0 || max == 0 {
		return 0
	}
	if high < max {
		return high
	}
	return max
}

func cgroup1CurrentMemory(cgroup, root string) uint64 {
	if path, ok := cgroup1FindMemoryController(cgroup); ok {
		if current := readUint64(cgroupPath(root, "/sys/fs/cgroup/memory/"+path+"/memory.usage_in_bytes")); current != 0 {
			return current
		}
	}
	return readUint64(cgroupPath(root, "/sys/fs/cgroup/memory/memory.usage_in_bytes"))
}

func cgroup2CurrentMemory(cgroup, root string) uint64 {
	return readUint64(cgroupPath(root, "/sys/fs/cgroup/"+cgroup2Path(cgroup)+"/memory.current"))
}

// cgroupV2ConstrainedCPU is uv__get_cgroupv2_constrained_cpu. The boolean is
// false for the errors for which libuv returns before applying a quota.
func cgroupV2ConstrainedCPU(cgroup, root string) (int64, bool) {
	if !strings.HasPrefix(cgroup, "0::/") {
		return 0, false
	}
	trimmed := cgroup[len("0::/"):]
	if i := strings.IndexByte(trimmed, '\n'); i >= 0 {
		trimmed = trimmed[:i]
	}
	path := cgroupPath(root, "/sys/fs/cgroup/"+trimmed)
	if _, err := os.ReadFile(path + "/cgroup.controllers"); err != nil {
		return 0, false
	}
	minQuota := int64(math.MaxInt64)
	mount := cgroupPath(root, "/sys/fs/cgroup")
	for strings.HasPrefix(path, mount) {
		b, err := os.ReadFile(path + "/cpu.max")
		if err == nil {
			fields := strings.Fields(string(b))
			if len(fields) >= 2 && fields[0] != "max" {
				limit, err1 := strconv.ParseInt(fields[0], 10, 64)
				period, err2 := strconv.ParseInt(fields[1], 10, 64)
				if err1 == nil && err2 == nil && period != 0 {
					quota := limit / period
					if quota == 0 {
						quota = 1
					}
					if quota < minQuota {
						minQuota = quota
					}
				}
			}
		}
		if path == mount {
			break
		}
		i := strings.LastIndexByte(path, '/')
		if i < 0 {
			break
		}
		path = path[:i]
	}
	if minQuota == int64(math.MaxInt64) {
		return 0, true
	}
	return minQuota, true
}

// cgroupV1ConstrainedCPU is uv__get_cgroupv1_constrained_cpu, including its
// search for the literal ":cpu," and the path text that follows it.
func cgroupV1ConstrainedCPU(cgroup, root string) (int64, bool) {
	i := strings.Index(cgroup, ":cpu,")
	if i < 0 {
		return 0, false
	}
	path := cgroup[i+len(":cpu,"):]
	if n := strings.IndexByte(path, '\n'); n >= 0 {
		path = path[:n]
	}
	base := cgroupPath(root, "/sys/fs/cgroup/"+path)
	q, err := os.ReadFile(base + "/cpu.cfs_quota_us")
	if err != nil {
		return 0, false
	}
	p, err := os.ReadFile(base + "/cpu.cfs_period_us")
	if err != nil {
		return 0, false
	}
	quota, err1 := strconv.ParseInt(strings.TrimSpace(string(q)), 10, 64)
	period, err2 := strconv.ParseInt(strings.TrimSpace(string(p)), 10, 64)
	if err1 != nil || err2 != nil || period == 0 {
		return 0, false
	}
	return quota / period, true
}

func cgroupConstrainedCPU(cgroup, root string) (int64, bool) {
	if strings.HasPrefix(cgroup, "0::/") {
		return cgroupV2ConstrainedCPU(cgroup, root)
	}
	return cgroupV1ConstrainedCPU(cgroup, root)
}

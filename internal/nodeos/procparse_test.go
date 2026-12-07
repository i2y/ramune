package nodeos

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func writeFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCgroupV2MemoryLimits(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/b/memory.max"), "1073741824\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/b/memory.high"), "max\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/b/memory.current"), "100\n")
	high, max := cgroup2MemoryLimits("0::/a/b\n", root)
	if high != math.MaxUint64 || max != 1073741824 {
		t.Fatalf("limits = %x %x", high, max)
	}
	if got := cgroup2CurrentMemory("0::/a/b\n", root); got != 100 {
		t.Fatalf("current = %d", got)
	}
}

func TestCgroupV1MemoryControllerAndSentinel(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/memory/a/memory.limit_in_bytes"), "9223372036854771712\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/memory/a/memory.soft_limit_in_bytes"), "536870912\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/memory/a/memory.usage_in_bytes"), "200\n")
	cgroup := "5:cpuacct,cpu:/x\n4:memory:/a\n3:pids:/x\n"
	high, max := cgroup1MemoryLimits(cgroup, root, 4096)
	if high != 536870912 || max != math.MaxUint64 {
		t.Fatalf("limits = %x %x", high, max)
	}
	if got := cgroup1CurrentMemory(cgroup, root); got != 200 {
		t.Fatalf("current = %d", got)
	}
	if got := cgroupConstrainedMemory(cgroup, root, 4096); got != 536870912 {
		t.Fatalf("constrained = %x", got)
	}
}

func TestCgroupV2CPUWalksUp(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/b/cgroup.controllers"), "cpu memory\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/cpu.max"), "200000 100000\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/cpu.max"), "max 100000\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/b/cpu.max"), "50000 100000\n")
	quota, ok := cgroupV2ConstrainedCPU("0::/a/b\n", root)
	if !ok || quota != 1 {
		t.Fatalf("quota = %d %v", quota, ok)
	}
}

func TestCgroupV1CPU(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/cpu.cfs_quota_us"), "200000\n")
	writeFixture(t, filepath.Join(root, "sys/fs/cgroup/a/cpu.cfs_period_us"), "100000\n")
	quota, ok := cgroupV1ConstrainedCPU("3:cpu,/a\n", root)
	if !ok || quota != 2 {
		t.Fatalf("quota = %d %v", quota, ok)
	}
}

func TestParseMeminfo(t *testing.T) {
	contents := "MemTotal:       16384 kB\nMemFree: 1 kB\nMemAvailable:    8192 kB\n"
	if got := parseMeminfo(contents, "MemAvailable:"); got != 8192*1024 {
		t.Fatalf("available = %d", got)
	}
}

func TestParseProcStatCPUTimes(t *testing.T) {
	times := parseProcStatCPUTimes("cpu  1 2 3 4 5 6 7 8 9 10\ncpu0 10 20 30 40 50 60 70 80 90 100\ncpu2 1 2 3 4 5 6 0 0 0 0\n")
	if len(times) != 2 || times[0].user != 10 || times[0].irq != 60 || times[2].idle != 4 {
		t.Fatalf("times = %#v", times)
	}
}

func TestParseCPUInfoModels(t *testing.T) {
	x86 := "processor\t: 0\nmodel name\t: Intel(R) Xeon(R)\n\nprocessor\t: 1\nmodel name\t: Intel(R) Xeon(R)\n\n"
	models := parseProcCPUInfoModels(x86, "amd64")
	if models[0] != "Intel(R) Xeon(R)" || models[1] != "Intel(R) Xeon(R)" {
		t.Fatalf("x86 models = %#v", models)
	}
	arm := "processor\t: 0\nCPU part\t: 0xd0b\n\n"
	if got := parseProcCPUInfoModels(arm, "arm64")[0]; got != "Cortex-A76" {
		t.Fatalf("arm model = %q", got)
	}
}

func TestLinuxProcStatRSS(t *testing.T) {
	contents := "123 (name with spaces) S " + "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 7 rest"
	// The twenty-second space after the closing parenthesis is followed by
	// field 24. Build the line explicitly to avoid counting mistakes.
	fields := []string{"123 (name with spaces) S"}
	for i := 0; i < 20; i++ {
		fields = append(fields, "1")
	}
	fields = append(fields, "7")
	contents = fields[0]
	for _, f := range fields[1:] {
		contents += " " + f
	}
	if got, ok := linuxProcStatRSS(contents, 4096); !ok || got != 7*4096 {
		t.Fatalf("rss = %d %v", got, ok)
	}
}

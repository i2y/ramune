package nodeos

import (
	"runtime"
	"strconv"
	"strings"
)

// Parsing helpers for Linux's /proc and /sys files. They are platform
// independent so their fixtures run in tests on macOS too.

func parseMeminfo(contents, what string) uint64 {
	i := strings.Index(contents, what)
	if i < 0 {
		return 0
	}
	s := contents[i+len(what):]
	j := 0
	for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
		j++
	}
	start := j
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == start {
		return 0
	}
	v, _ := strconv.ParseUint(s[start:j], 10, 64)
	return v * 1024
}

type linuxCPUStat struct {
	user, nice, sys, idle, irq uint64
}

func parseProcStatCPUTimes(contents string) map[int]linuxCPUStat {
	out := map[int]linuxCPUStat{}
	lines := strings.Split(contents, "\n")
	for li, line := range lines {
		if li == 0 || !strings.HasPrefix(line, "cpu") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 7 || len(fields[0]) < 4 {
			continue
		}
		n, err := strconv.Atoi(fields[0][3:])
		if err != nil {
			continue
		}
		var v [6]uint64
		ok := true
		for i := 0; i < 6; i++ {
			v[i], err = strconv.ParseUint(fields[i+1], 10, 64)
			if err != nil {
				ok = false
				break
			}
		}
		if ok {
			out[n] = linuxCPUStat{user: v[0], nice: v[1], sys: v[2], idle: v[3], irq: v[5]}
		}
	}
	return out
}

func linuxModelMarkers(goarch string) (string, string) {
	switch goarch {
	case "ppc64", "ppc64le":
		return "cpu\t\t: ", ""
	case "arm":
		return "model name\t: ", "Processor\t: "
	case "arm64":
		return "CPU part\t: ", ""
	case "mips", "mipsle", "mips64", "mips64le":
		return "cpu model\t\t: ", ""
	case "loong64":
		return "cpu family\t\t: ", ""
	default:
		return "model name\t: ", ""
	}
}

var arm64CPUParts = map[string]string{
	"0x811": "ARM810", "0x920": "ARM920", "0x922": "ARM922", "0x926": "ARM926",
	"0x940": "ARM940", "0x946": "ARM946", "0x966": "ARM966", "0xa20": "ARM1020",
	"0xa22": "ARM1022", "0xa26": "ARM1026", "0xb02": "ARM11 MPCore", "0xb36": "ARM1136",
	"0xb56": "ARM1156", "0xb76": "ARM1176", "0xc05": "Cortex-A5", "0xc07": "Cortex-A7",
	"0xc08": "Cortex-A8", "0xc09": "Cortex-A9", "0xc0d": "Cortex-A17", "0xc0f": "Cortex-A15",
	"0xc0e": "Cortex-A17", "0xc14": "Cortex-R4", "0xc15": "Cortex-R5", "0xc17": "Cortex-R7",
	"0xc18": "Cortex-R8", "0xc20": "Cortex-M0", "0xc21": "Cortex-M1", "0xc23": "Cortex-M3",
	"0xc24": "Cortex-M4", "0xc27": "Cortex-M7", "0xc60": "Cortex-M0+", "0xd01": "Cortex-A32",
	"0xd03": "Cortex-A53", "0xd04": "Cortex-A35", "0xd05": "Cortex-A55", "0xd06": "Cortex-A65",
	"0xd07": "Cortex-A57", "0xd08": "Cortex-A72", "0xd09": "Cortex-A73", "0xd0a": "Cortex-A75",
	"0xd0b": "Cortex-A76", "0xd0c": "Neoverse-N1", "0xd0d": "Cortex-A77", "0xd0e": "Cortex-A76AE",
	"0xd13": "Cortex-R52", "0xd20": "Cortex-M23", "0xd21": "Cortex-M33", "0xd41": "Cortex-A78",
	"0xd42": "Cortex-A78AE", "0xd4a": "Neoverse-E1", "0xd4b": "Cortex-A78C", "0xd4f": "Neoverse-V2",
}

// parseProcCPUInfoModels is read_models of uv_cpu_info: processor numbers to
// model numbers in the small model table. Missing processors keep model zero,
// the table's initial "unknown".
func parseProcCPUInfoModels(contents, goarch string) map[int]string {
	marker, marker2 := linuxModelMarkers(goarch)
	models := []string{"unknown"}
	modelOf := map[int]string{}
	for _, block := range strings.Split(contents, "\n\n") {
		lines := strings.Split(block, "\n")
		cpu := -1
		model := ""
		for _, line := range lines {
			if strings.HasPrefix(line, "processor\t: ") {
				cpu, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "processor\t: ")))
			}
			if model == "" && strings.HasPrefix(line, marker) {
				model = strings.TrimPrefix(line, marker)
			}
			if model == "" && marker2 != "" && strings.HasPrefix(line, marker2) {
				model = strings.TrimPrefix(line, marker2)
			}
		}
		if cpu < 0 || model == "" {
			continue
		}
		if goarch == "arm64" {
			if name, ok := arm64CPUParts[strings.TrimSpace(model)]; ok {
				model = name
			} else {
				model = "unknown"
			}
		}
		known := -1
		for i, m := range models {
			if m == model {
				known = i
				break
			}
		}
		if known < 0 && len(models) < 8 {
			models = append(models, model)
			known = len(models) - 1
		}
		if known >= 0 {
			modelOf[cpu] = models[known]
		}
	}
	return modelOf
}

func linuxProcStatRSS(contents string, pageSize uint64) (uint64, bool) {
	i := strings.LastIndexByte(contents, ')')
	if i < 0 {
		return 0, false
	}
	pos := i
	for n := 1; n <= 22; n++ {
		j := strings.IndexByte(contents[pos+1:], ' ')
		if j < 0 {
			return 0, false
		}
		pos += j + 1
	}
	fields := strings.Fields(contents[pos:])
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || v < 0 {
		return 0, false
	}
	return uint64(v) * pageSize, true
}

func hostArch() string { return runtime.GOARCH }

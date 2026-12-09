package nodeos

import (
	"strconv"
	"strings"
)

// The parsers in this file are platform independent so their fixtures run
// in tests on every host. They follow the rules of glibc's files backend as
// os/user documents them: leading blank space is ignored, lines whose first
// byte is # are comments, and netgroup compatibility entries starting with
// + or - are not user or group records.

func colonDatabaseLine(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", false
	}
	return line, true
}

func parsePasswdLine(line string) (Passwd, bool) {
	line, ok := colonDatabaseLine(line)
	if !ok {
		return Passwd{}, false
	}
	parts := strings.SplitN(line, ":", 7)
	if len(parts) != 7 || parts[0] == "" || parts[0][0] == '+' || parts[0][0] == '-' {
		return Passwd{}, false
	}
	uid, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil {
		return Passwd{}, false
	}
	gid, err := strconv.ParseUint(parts[3], 10, 32)
	if err != nil {
		return Passwd{}, false
	}
	return Passwd{
		UID: int64(uid), GID: int64(gid), Username: parts[0],
		HomeDir: parts[5], Shell: parts[6], ShellValid: true,
	}, true
}

func lookupPasswdUID(contents string, uid uint32) (Passwd, bool) {
	for line := range strings.Lines(contents) {
		entry, ok := parsePasswdLine(line)
		if ok && entry.UID == int64(uid) {
			return entry, true
		}
	}
	return Passwd{}, false
}

func lookupPasswdName(contents, name string) (Passwd, bool) {
	if name == "" {
		return Passwd{}, false
	}
	for line := range strings.Lines(contents) {
		entry, ok := parsePasswdLine(line)
		if ok && entry.Username == name {
			return entry, true
		}
	}
	return Passwd{}, false
}

type groupFileEntry struct {
	name    string
	gid     uint32
	members []string
}

func parseGroupLine(line string) (groupFileEntry, bool) {
	line, ok := colonDatabaseLine(line)
	if !ok {
		return groupFileEntry{}, false
	}
	parts := strings.SplitN(line, ":", 4)
	if len(parts) != 4 || parts[0] == "" || parts[0][0] == '+' || parts[0][0] == '-' {
		return groupFileEntry{}, false
	}
	gid, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil {
		return groupFileEntry{}, false
	}
	return groupFileEntry{name: parts[0], gid: uint32(gid), members: strings.Split(parts[3], ",")}, true
}

func lookupGroupGID(contents, name string) (uint32, bool) {
	if name == "" {
		return 0, false
	}
	for line := range strings.Lines(contents) {
		entry, ok := parseGroupLine(line)
		if ok && entry.name == name {
			return entry.gid, true
		}
	}
	return 0, false
}

func groupHasMember(entry groupFileEntry, user string) bool {
	for _, member := range entry.members {
		if member == user {
			return true
		}
	}
	return false
}

// initGroupIDs is the list initgroups(3) installs: the base group first,
// then each group of the files database that names user, in file order. The
// files backend adds every matching line; only the base group's own id is
// suppressed as a duplicate.
func initGroupIDs(contents, user string, gid uint32) []uint32 {
	out := []uint32{gid}
	if user == "" {
		return out
	}
	for line := range strings.Lines(contents) {
		entry, ok := parseGroupLine(line)
		if !ok || entry.gid == gid || !groupHasMember(entry, user) {
			continue
		}
		out = append(out, entry.gid)
	}
	return out
}

func parseCPUListNumber(text string) (uint64, bool) {
	if text == "" {
		return 0, false
	}
	var n uint64
	max := uint64(int(^uint(0) >> 1))
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, false
		}
		digit := uint64(text[i] - '0')
		if n > (max-digit)/10 {
			return 0, false
		}
		n = n*10 + digit
	}
	return n, true
}

// parseCPUOnline counts the processors of a /sys/devices/system/cpu/online
// list such as "0,2-4,7". The kernel writes the ranges sorted and without
// overlaps; malformed text is not a list.
func parseCPUOnline(contents string) (int, bool) {
	contents = strings.TrimSpace(contents)
	if contents == "" {
		return 0, false
	}
	var total uint64
	for _, part := range strings.Split(contents, ",") {
		firstText, lastText, ranged := strings.Cut(part, "-")
		first, ok := parseCPUListNumber(firstText)
		if !ok {
			return 0, false
		}
		last := first
		if ranged {
			var ok bool
			last, ok = parseCPUListNumber(lastText)
			if !ok || last < first {
				return 0, false
			}
		}
		total += last - first + 1
		if total > uint64(int(^uint(0)>>1)) {
			return 0, false
		}
	}
	return int(total), true
}

// parseProcStatCPUCount counts the cpuN rows of /proc/stat, the fallback
// glibc uses when the sysfs online list is unavailable.
func parseProcStatCPUCount(contents string) int {
	count := 0
	for line := range strings.Lines(contents) {
		if len(line) > 3 && strings.HasPrefix(line, "cpu") && line[3] >= '0' && line[3] <= '9' {
			count++
		}
	}
	return count
}

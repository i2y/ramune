package ramune

import "strings"

// The hosts line of nsswitch.conf as glibc 2.33 and later read it:
// nss/nss_database.c (nss_database_reload_1, process_line) and
// nss/nss_action_parse.c (nss_action_parse).

// The statuses of a source's lookup that an action list names.
const (
	nssSuccess = iota
	nssNotFound
	nssUnavail
	nssTryAgain
	nssStatusCount
)

// nssSource is a source of the hosts line and, for each status of its
// lookup, whether the lookup ends there (return) or goes on to the next
// source (continue, and merge, which getaddrinfo's hosts lookup does not
// merge for Ramune's sources).
type nssSource struct {
	name   string
	action [nssStatusCount]bool
}

// nssDatabases are the databases glibc knows (nss_database.h). A line of
// another database is not glibc's and is skipped; a line of one of these
// whose action list does not parse makes the whole file fail.
var nssDatabases = map[string]bool{
	"aliases": true, "ethers": true, "group": true, "group_compat": true,
	"gshadow": true, "hosts": true, "initgroups": true, "netgroup": true,
	"networks": true, "passwd": true, "passwd_compat": true,
	"protocols": true, "publickey": true, "rpc": true, "services": true,
	"shadow": true, "shadow_compat": true,
}

// nssDefaultHosts is glibc's hosts list when nsswitch.conf has none.
const nssDefaultHosts = "dns [!UNAVAIL=return] files"

// cIsSpace is C's isspace in the C locale.
func cIsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// parseNSSwitchHosts returns the sources of the hosts lookup for the
// contents of nsswitch.conf: those of its last hosts line, as glibc keeps
// the last line of a database, or the default list when it has none. When a
// line of a database glibc knows does not parse, glibc's reload of the file
// fails and getaddrinfo has no source to ask; so does this, which returns no
// sources.
func parseNSSwitchHosts(contents string) []nssSource {
	var hosts []nssSource
	found := false
	for _, line := range strings.Split(contents, "\n") {
		// The file has no quoting: a '#' ends the line.
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if line == "" {
			continue
		}
		i := 0
		for i < len(line) && cIsSpace(line[i]) {
			i++
		}
		start := i
		for i < len(line) && !cIsSpace(line[i]) && line[i] != ':' {
			i++
		}
		if i == len(line) || i == start {
			// A syntax error, which glibc skips.
			continue
		}
		name := line[start:i]
		for i < len(line) && (cIsSpace(line[i]) || line[i] == ':') {
			i++
		}
		if !nssDatabases[name] {
			continue
		}
		sources, ok := parseNSSActions(line[i:])
		if !ok {
			return nil
		}
		if name == "hosts" {
			hosts, found = sources, true
		}
	}
	if !found {
		hosts, _ = parseNSSActions(nssDefaultHosts)
	}
	return hosts
}

// parseNSSActions parses an action list, "source [STATUS=action ...] ...",
// as nss_action_parse does, and reports whether it parsed.
func parseNSSActions(line string) ([]nssSource, bool) {
	sources := []nssSource{}
	i := 0
	for {
		for i < len(line) && cIsSpace(line[i]) {
			i++
		}
		if i == len(line) {
			return sources, true
		}
		start := i
		for i < len(line) && !cIsSpace(line[i]) && line[i] != '[' {
			i++
		}
		if i == start {
			// A '[' with no source before it ends the list.
			return sources, true
		}
		src := nssSource{name: line[start:i]}
		// The defaults: SUCCESS returns, every other status continues.
		src.action[nssSuccess] = true
		for i < len(line) && cIsSpace(line[i]) {
			i++
		}
		if i < len(line) && line[i] == '[' {
			i++
			for i < len(line) && cIsSpace(line[i]) {
				i++
			}
			for {
				not := i < len(line) && line[i] == '!'
				if not {
					i++
				}
				nameStart := i
				for i < len(line) && !cIsSpace(line[i]) && line[i] != '=' && line[i] != ']' {
					i++
				}
				status, ok := nssStatusNamed(line[nameStart:i])
				if !ok {
					return nil, false
				}
				for i < len(line) && cIsSpace(line[i]) {
					i++
				}
				if i == len(line) || line[i] != '=' {
					return nil, false
				}
				i++
				for i < len(line) && cIsSpace(line[i]) {
					i++
				}
				actionStart := i
				for i < len(line) && !cIsSpace(line[i]) && line[i] != '=' && line[i] != ']' {
					i++
				}
				ret, ok := nssActionNamed(line[actionStart:i])
				if !ok {
					return nil, false
				}
				if not {
					// Every status but this one takes the action.
					saved := src.action[status]
					for s := range src.action {
						src.action[s] = ret
					}
					src.action[status] = saved
				} else {
					src.action[status] = ret
				}
				for i < len(line) && cIsSpace(line[i]) {
					i++
				}
				if i == len(line) {
					// The list ended inside the brackets, where C reads
					// the terminating NUL as one more criterion, which
					// does not parse.
					return nil, false
				}
				if line[i] == ']' {
					i++
					break
				}
			}
		}
		sources = append(sources, src)
	}
}

// nssStatusNamed is the status a criterion names, compared as
// __strncasecmp compares them.
func nssStatusNamed(name string) (int, bool) {
	switch {
	case strings.EqualFold(name, "SUCCESS") && len(name) == 7:
		return nssSuccess, true
	case strings.EqualFold(name, "UNAVAIL") && len(name) == 7:
		return nssUnavail, true
	case strings.EqualFold(name, "NOTFOUND") && len(name) == 8:
		return nssNotFound, true
	case strings.EqualFold(name, "TRYAGAIN") && len(name) == 8:
		return nssTryAgain, true
	}
	return 0, false
}

// nssActionNamed reports whether an action returns: RETURN does, CONTINUE
// and MERGE do not.
func nssActionNamed(name string) (ret, ok bool) {
	switch {
	case strings.EqualFold(name, "RETURN") && len(name) == 6:
		return true, true
	case strings.EqualFold(name, "CONTINUE") && len(name) == 8:
		return false, true
	case strings.EqualFold(name, "MERGE") && len(name) == 5:
		return false, true
	}
	return false, false
}

// nssAction reports whether the lookup ends after src's lookup ended with
// status.
func nssAction(src nssSource, status int) bool {
	if status < 0 || status >= nssStatusCount {
		return true
	}
	return src.action[status]
}

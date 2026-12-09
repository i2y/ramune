package ramune

import (
	"strconv"
	"strings"
)

// lookupServiceName is getservbyport(port, protocol) over the files
// database: the first line whose numeric port and protocol match.
func lookupServiceName(contents string, port int, protocol string) (string, bool) {
	for line := range strings.Lines(contents) {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		portText, lineProtocol, ok := strings.Cut(fields[1], "/")
		if !ok || lineProtocol != protocol {
			continue
		}
		n, err := strconv.Atoi(portText)
		if err == nil && n == port && fields[0] != "" {
			return fields[0], true
		}
	}
	return "", false
}

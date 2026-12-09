package ramune

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

const hostsFixture = `127.0.0.1	localhost
::1	localhost ip6-localhost ip6-loopback
fe00::	ip6-localnet
ff00::	ip6-mcastprefix
ff02::1	ip6-allnodes
ff02::2	ip6-allrouters
192.168.215.2	9586d5d6738f
::ffff:192.0.2.1 mappedhost
192.0.2.2 canonical ALIASHOST # comment
fe80::1%eth0 zoned
192.0.2.3	KLOCAL
` + "192.0.2.4 nbsp\u00a0name\n" +
	"\v192.0.2.5\fformfeed\r\n"

func addrs(ss ...string) []netip.Addr {
	out := make([]netip.Addr, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

func TestLookupHostsFile(t *testing.T) {
	for _, tc := range []struct {
		host   string
		family int
		want   []netip.Addr
	}{
		{"LOCALHOST", 4, addrs("127.0.0.1", "127.0.0.1")},
		{"localhost", 6, addrs("::1")},
		{"localhost", 0, addrs("127.0.0.1", "::1")},
		{"mappedhost", 4, addrs("192.0.2.1")},
		{"aliashost", 4, addrs("192.0.2.2")},
		{"ip6-localnet", 4, nil},
		// inet_pton takes no zone, so the line is skipped.
		{"zoned", 0, nil},
		{"zoned", 6, nil},
		// The C locale's strcasecmp folds ASCII only: the Kelvin sign is
		// not a k.
		{"\u212alocal", 4, nil},
		{"klocal", 4, addrs("192.0.2.3")},
		// Fields are separated by C's isspace, which a no-break space
		// is not.
		{"nbsp\u00a0name", 4, addrs("192.0.2.4")},
		{"nbsp", 4, nil},
		// Vertical tab, form feed and carriage return are C spaces.
		{"formfeed", 4, addrs("192.0.2.5")},
	} {
		if got := lookupHostsFile(hostsFixture, tc.host, tc.family); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s/%d = %v, want %v", tc.host, tc.family, got, tc.want)
		}
	}
}

func TestParseNSSwitchHosts(t *testing.T) {
	got := parseNSSwitchHosts("passwd: files\nhosts: files mdns4_minimal [NOTFOUND=return] dns [!UNAVAIL=return]\n")
	if len(got) != 3 || got[0].name != "files" || got[1].name != "mdns4_minimal" || got[2].name != "dns" {
		t.Fatalf("sources = %#v", got)
	}
	if nssAction(got[1], nssNotFound) != true || nssAction(got[1], nssSuccess) != true || nssAction(got[1], nssUnavail) != false {
		t.Fatal("explicit criteria not applied")
	}
	if nssAction(got[2], nssSuccess) != true || nssAction(got[2], nssUnavail) != false || nssAction(got[2], nssNotFound) != true {
		t.Fatal("negated criteria not applied")
	}
	def := parseNSSwitchHosts("")
	if len(def) != 2 || def[0].name != "dns" || def[1].name != "files" {
		t.Fatalf("default = %#v", def)
	}
	if !nssAction(def[0], nssNotFound) || nssAction(def[0], nssUnavail) || !nssAction(def[1], nssSuccess) || nssAction(def[1], nssNotFound) {
		t.Fatalf("default actions = %#v", def)
	}
}

// The hosts line as glibc's nss_database.c and nss_action_parse.c read it.
func TestParseNSSwitchHostsGlibcRules(t *testing.T) {
	names := func(srcs []nssSource) string {
		var out []string
		for _, s := range srcs {
			out = append(out, s.name)
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct {
		conf, want string
	}{
		// The last hosts line wins.
		{"hosts: files\nhosts: dns files\n", "dns files"},
		// The database name ends at a space or a colon; colons and
		// spaces after it are skipped, so the colon is optional.
		{"  hosts files dns", "files dns"},
		{"hosts :: dns", "dns"},
		// A source name ends at '['.
		{"hosts: files[NOTFOUND=return] dns", "files dns"},
		// A line of a database glibc does not know is skipped, even when
		// its list would not parse.
		{"sudoers: files [BOGUS=x]\nhosts: files", "files"},
		// A name without a list after it is a syntax error glibc skips.
		{"hosts\nhosts: dns", "dns"},
		// "hosts:" alone has no sources.
		{"hosts:", ""},
		// A list that does not parse fails the whole file: no sources.
		{"passwd: files [FOO=return]\nhosts: files dns", ""},
		{"hosts: files [NOTFOUND=return dns", ""},
		{"hosts: files [NOTFOUND]", ""},
		// Comments end lines.
		{"hosts: files # dns", "files"},
	} {
		if got := names(parseNSSwitchHosts(tc.conf)); got != tc.want {
			t.Errorf("%q: sources %q, want %q", tc.conf, got, tc.want)
		}
	}

	// Criteria set the actions in order over the defaults, spaces may
	// surround '=', and case does not matter. "!S=a" sets every status but
	// S to a, which a later criterion may override.
	srcs := parseNSSwitchHosts("hosts: files [ notfound = Return !UNAVAIL=continue TRYAGAIN=return ] dns")
	if len(srcs) != 2 {
		t.Fatalf("sources = %#v", srcs)
	}
	files := srcs[0]
	want := map[int]bool{nssSuccess: false, nssNotFound: false, nssUnavail: false, nssTryAgain: true}
	for status, ret := range want {
		if nssAction(files, status) != ret {
			t.Errorf("files status %d returns %v, want %v", status, nssAction(files, status), ret)
		}
	}
	if !nssAction(srcs[1], nssSuccess) || nssAction(srcs[1], nssNotFound) {
		t.Errorf("dns has the default actions: %#v", srcs[1])
	}
	// MERGE parses and continues.
	merge := parseNSSwitchHosts("hosts: files [SUCCESS=merge] dns")
	if len(merge) != 2 || nssAction(merge[0], nssSuccess) {
		t.Errorf("merge = %#v", merge)
	}
}

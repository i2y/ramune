package ramune

import (
	"net"
	"testing"
)

func TestAddrConfigDecision(t *testing.T) {
	for _, tc := range []struct {
		name            string
		family          int
		seen4, seen6    bool
		wantFamily      int
		wantUnavailable bool
	}{
		{"unspec neither", 0, false, false, 0, false},
		{"unspec both", 0, true, true, 0, false},
		{"unspec only v4", 0, true, false, 4, false},
		{"unspec only v6", 0, false, true, 6, false},
		{"inet available", 4, true, false, 4, false},
		{"inet unavailable", 4, false, true, 4, true},
		{"inet6 available", 6, false, true, 6, false},
		{"inet6 unavailable", 6, true, false, 6, true},
	} {
		family, unavailable := addrConfigDecision(tc.family, netgoAIAddrConfig, tc.seen4, tc.seen6)
		if family != tc.wantFamily || unavailable != tc.wantUnavailable {
			t.Errorf("%s = %d %v, want %d %v", tc.name, family, unavailable, tc.wantFamily, tc.wantUnavailable)
		}
	}
	family, unavailable := addrConfigDecision(4, netgoAIAddrConfig|netgoAIV4Mapped, false, true)
	if family != 4 || !unavailable {
		t.Fatalf("explicit IPv4 with V4MAPPED = %d %v, want immediate unavailable", family, unavailable)
	}
	family, unavailable = addrConfigDecision(6, netgoAIAddrConfig|netgoAIV4Mapped, true, false)
	if family != 6 || !unavailable {
		t.Fatalf("explicit IPv6 with V4MAPPED = %d %v, want immediate unavailable", family, unavailable)
	}
	family, unavailable = addrConfigDecision(4, 0, false, false)
	if family != 4 || unavailable {
		t.Fatalf("without ADDRCONFIG = %d %v, want unchanged available", family, unavailable)
	}
}

func ipnetFixture(ip string) net.Addr {
	return &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(8, 128)}
}

func TestAddrConfigFamiliesExactLoopbacks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ips          []net.Addr
		want4, want6 bool
	}{
		{"none", nil, false, false},
		{"only loopback v4", []net.Addr{ipnetFixture("127.0.0.1")}, false, false},
		{"other loopback v4", []net.Addr{ipnetFixture("127.0.0.2")}, true, false},
		{"only loopback v6", []net.Addr{ipnetFixture("::1")}, false, false},
		{"link local v6", []net.Addr{ipnetFixture("fe80::1")}, false, true},
	} {
		got4, got6 := addrConfigFamilies(tc.ips)
		if got4 != tc.want4 || got6 != tc.want6 {
			t.Errorf("%s = %v %v, want %v %v", tc.name, got4, got6, tc.want4, tc.want6)
		}
	}
}

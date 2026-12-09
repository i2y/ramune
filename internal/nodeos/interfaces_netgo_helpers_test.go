package nodeos

import (
	"net"
	"testing"
)

func TestHardwareMACString(t *testing.T) {
	if got := hardwareMACString(nil); got != "00:00:00:00:00:00" {
		t.Fatalf("nil mac = %q", got)
	}
	if got := hardwareMACString(net.HardwareAddr{1, 2, 3, 4, 5, 6, 7, 8}); got != "01:02:03:04:05:06" {
		t.Fatalf("long mac = %q", got)
	}
}

func TestIPv6ScopeID(t *testing.T) {
	if got := ipv6ScopeID(7, net.ParseIP("fe80::1")); got != 7 {
		t.Fatalf("link-local scope = %d", got)
	}
	if got := ipv6ScopeID(7, net.ParseIP("2001:db8::1")); got != 0 {
		t.Fatalf("global scope = %d", got)
	}
	if got := ipv6ScopeID(7, net.ParseIP("ff02::1")); got != 7 {
		t.Fatalf("multicast link-local scope = %d", got)
	}
	if got := ipv6ScopeID(7, net.ParseIP("192.0.2.1")); got != 0 {
		t.Fatalf("IPv4 scope = %d", got)
	}
}

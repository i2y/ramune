// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package addrselect

import (
	"net/netip"
	"testing"
)

func TestCompareRFC6724Port(t *testing.T) {
	v6 := netip.MustParseAddr("2001:db8:1::1")
	v4 := netip.MustParseAddr("198.51.100.121")
	if compare(v6, netip.MustParseAddr("2001:db8:1::2"), attrOf(v6), attrOf(netip.MustParseAddr("2001:db8:1::2")), v4, netip.MustParseAddr("169.254.13.78"), attrOf(v4), attrOf(netip.MustParseAddr("169.254.13.78"))) >= 0 {
		t.Fatal("matching IPv6 scope was not preferred")
	}
	if compare(netip.MustParseAddr("fe80::1"), netip.MustParseAddr("fe80::2"), attrOf(netip.MustParseAddr("fe80::1")), attrOf(netip.MustParseAddr("fe80::2")), v6, netip.MustParseAddr("2001:db8:1::2"), attrOf(v6), attrOf(netip.MustParseAddr("2001:db8:1::2"))) >= 0 {
		t.Fatal("smaller scope was not preferred")
	}
}

func TestPolicyClassification(t *testing.T) {
	if got := attrOf(netip.MustParseAddr("::1")); got.precedence != 50 || got.label != 0 {
		t.Fatalf("loopback policy = %#v", got)
	}
	if got := attrOf(netip.MustParseAddr("::ffff:192.0.2.1")); got.precedence != 35 || got.label != 4 {
		t.Fatalf("mapped policy = %#v", got)
	}
	if got := attrOf(netip.MustParseAddr("2002::1")); got.precedence != 30 || got.label != 2 {
		t.Fatalf("6to4 policy = %#v", got)
	}
}

// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package addrselect is a netip.Addr port of Go 1.27.4's
// net/addrselect.go, minimal RFC 6724 address selection. The copied
// algorithm and policy table are Go's; IPAddr became netip.Addr so this
// internal package can be used outside package net.
package addrselect

import (
	"net"
	"net/netip"
	"slices"
)

func Sort(addrs []netip.Addr) {
	if len(addrs) < 2 {
		return
	}
	// The source address of each destination is the one a UDP socket
	// connected to it binds, as Go's srcAddrs finds it; connecting sends
	// nothing.
	srcs := make([]netip.Addr, len(addrs))
	for i, a := range addrs {
		c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IP(a.AsSlice()), Zone: a.Zone(), Port: 9})
		if err == nil {
			if u, ok := c.LocalAddr().(*net.UDPAddr); ok {
				srcs[i], _ = netip.AddrFromSlice(u.IP)
			}
			c.Close()
		}
	}
	type info struct {
		addr, src     netip.Addr
		attr, srcAttr ipAttr
	}
	infos := make([]info, len(addrs))
	for i, a := range addrs {
		infos[i] = info{addr: a, src: srcs[i], attr: attrOf(a), srcAttr: attrOf(srcs[i])}
	}
	slices.SortStableFunc(infos, func(x, y info) int {
		return compare(x.addr, x.src, x.attr, x.srcAttr, y.addr, y.src, y.attr, y.srcAttr)
	})
	for i := range infos {
		addrs[i] = infos[i].addr
	}
}

type ipAttr struct {
	scope      scope
	precedence uint8
	label      uint8
}

type policy struct {
	prefix            netip.Prefix
	precedence, label uint8
}

var policies = []policy{
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{15: 1}), 128), 50, 0},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{10: 0xff, 11: 0xff}), 96), 35, 4},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{}), 96), 1, 3},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0x20, 1: 0x01}), 32), 5, 5},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0x20, 1: 0x02}), 16), 30, 2},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0x3f, 1: 0xfe}), 16), 1, 12},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0xfe, 1: 0xc0}), 10), 1, 11},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{0: 0xfc}), 7), 3, 13},
	{netip.PrefixFrom(netip.AddrFrom16([16]byte{}), 0), 40, 1},
}

func attrOf(ip netip.Addr) ipAttr {
	if !ip.IsValid() {
		return ipAttr{}
	}
	p := policies[len(policies)-1]
	if ip.Is4() {
		ip = netip.AddrFrom16(ip.As16())
	}
	for _, ent := range policies {
		if ent.prefix.Contains(ip) {
			p = ent
			break
		}
	}
	return ipAttr{scope: classifyScope(ip), precedence: p.precedence, label: p.label}
}

type scope uint8

const (
	scopeLinkLocal scope = 0x2
	scopeSiteLocal scope = 0x5
	scopeGlobal    scope = 0xe
)

func classifyScope(ip netip.Addr) scope {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return scopeLinkLocal
	}
	b := ip.As16()
	v6 := ip.Is6() && !ip.Is4In6()
	if v6 && ip.IsMulticast() {
		return scope(b[1] & 0xf)
	}
	if v6 && b[0] == 0xfe && b[1]&0xc0 == 0xc0 {
		return scopeSiteLocal
	}
	return scopeGlobal
}

func compare(da, sda netip.Addr, ada, asda ipAttr, db, sdb netip.Addr, adb, asdb ipAttr) int {
	if !sda.IsValid() && !sdb.IsValid() {
		return 0
	}
	if !sdb.IsValid() {
		return -1
	}
	if !sda.IsValid() {
		return 1
	}
	if ada.scope == asda.scope && adb.scope != asdb.scope {
		return -1
	}
	if ada.scope != asda.scope && adb.scope == asdb.scope {
		return 1
	}
	if asda.label == ada.label && asdb.label != adb.label {
		return -1
	}
	if asda.label != ada.label && asdb.label == adb.label {
		return 1
	}
	if ada.precedence != adb.precedence {
		if ada.precedence > adb.precedence {
			return -1
		}
		return 1
	}
	if ada.scope != adb.scope {
		if ada.scope < adb.scope {
			return -1
		}
		return 1
	}
	if !da.Is4() && !db.Is4() {
		ca, cb := commonPrefixLen(sda, da), commonPrefixLen(sdb, db)
		if ca != cb {
			if ca > cb {
				return -1
			}
			return 1
		}
	}
	return 0
}

func commonPrefixLen(a, b netip.Addr) int {
	if a.Is4() != b.Is4() {
		return 0
	}
	as, bs := a.AsSlice(), b.AsSlice()
	if len(as) > 8 {
		as, bs = as[:8], bs[:8]
	}
	n := 0
	for i := range as {
		if as[i] == bs[i] {
			n += 8
			continue
		}
		for bit := 7; bit >= 0; bit-- {
			if as[i]&(1<<uint(bit)) == bs[i]&(1<<uint(bit)) {
				n++
			} else {
				return n
			}
		}
	}
	return n
}
